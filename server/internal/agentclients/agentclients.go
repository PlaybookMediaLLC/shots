// Package agentclients is the client registry of the MCP authorization server
// (RFC 026): the social backend's OAuthApp table, which the agent consent
// screen reads and the product API's /oauth endpoints register and
// authenticate against. Both backends share the database.
package agentclients

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/agentauthorization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	socialdatabase "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database"
	social "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/oauthapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/helpers"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ids"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

const (
	maxRegisteredRedirectURIs   = 20
	maxRegisteredRedirectURILen = 2000
	pruneAbandonedInterval      = time.Hour
	pruneAbandonedTimeout       = 5 * time.Second
)

// Registry implements product.AgentClients.
type Registry struct {
	client     *social.Client
	pruneMu    sync.Mutex
	pruning    bool
	lastPruned time.Time
}

// New reads clients through db, the shared PostgreSQL database, using the
// canonical socialdatabase.NewClient factory so runtime hooks, interceptors,
// and fail-closed privacy policies apply consistently.
func New(db *sql.DB) *Registry {
	return &Registry{client: socialdatabase.NewClient(entsql.OpenDB(dialect.Postgres, db))}
}

// withOAuthAppSystemViewer attaches an explicit audited SystemViewer for
// global dynamic OAuthApp operations (which have organizationId = NULL and
// precede workspace consent), preserving any correlation RequestID from ctx.
func withOAuthAppSystemViewer(ctx context.Context, reason string) context.Context {
	var requestID string
	if v, ok := tenantctx.FromContext(ctx); ok {
		requestID = v.RequestID()
	}
	return tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
		Reason:    reason,
		RequestID: requestID,
		Source:    "agentclients",
	})
}

// FindAgentClient returns the live client with clientID, or nil.
func (r *Registry) FindAgentClient(ctx context.Context, clientID string) (*product.AgentClient, error) {
	sysCtx := withOAuthAppSystemViewer(ctx, "agentclients:oauth-app-lookup")
	app, err := r.client.OAuthApp.Query().Where(oauthapp.ClientID(clientID), oauthapp.DeletedAtIsNil()).First(sysCtx)
	if social.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var redirects []string
	if app.RedirectUris != nil && *app.RedirectUris != "" {
		if err := json.Unmarshal([]byte(*app.RedirectUris), &redirects); err != nil {
			return nil, err
		}
	}
	public := app.Dynamic && app.TokenEndpointAuthMethod != nil && *app.TokenEndpointAuthMethod == "none"
	return &product.AgentClient{ClientID: app.ClientID, Name: app.Name, RedirectURIs: redirects,
		RedirectURL: app.RedirectURL, Dynamic: app.Dynamic, Public: public}, nil
}

// Registration is an RFC 7591 dynamic client registration request. Other
// metadata a client sends is ignored.
type Registration struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              *string  `json:"client_name,omitempty"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
	GrantTypes              []string `json:"grant_types,omitempty"`
}

// RegisteredClient is the RFC 7591 registration response. ClientSecret is
// returned only here; the table keeps it encrypted.
type RegisteredClient struct {
	ClientID                string   `json:"client_id"`
	ClientSecret            string   `json:"client_secret,omitempty"`
	ClientSecretExpiresAt   *int     `json:"client_secret_expires_at,omitempty"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	Scope                   string   `json:"scope"`
}

// RegistrationError is a refused registration; Code is the RFC 7591 error.
type RegistrationError struct{ Code, Description string }

func (e *RegistrationError) Error() string { return e.Description }

func invalidRedirect(description string) error {
	return &RegistrationError{Code: "invalid_redirect_uri", Description: description}
}

// reverseDNSScheme matches RFC 8252 §7.1 private-use reverse-DNS URI schemes
// (e.g. com.example.app), requiring at least two dot-separated labels.
var reverseDNSScheme = regexp.MustCompile(`^[a-z][a-z0-9-]*(?:\.[a-z0-9-]+)+$`)

// knownDesktopClientSchemes are established MCP desktop IDE/client callback
// schemes that predate strict reverse-DNS naming.
var knownDesktopClientSchemes = []string{"cursor", "vscode", "vscode-insiders", "windsurf", "claude", "zed"}

// verifiedDomains is DCR_VERIFIED_DOMAINS: the hosts web callbacks may use.
// Empty fails closed for https:// callbacks in production.
func verifiedDomains() []string {
	var out []string
	for _, domain := range strings.Split(os.Getenv("DCR_VERIFIED_DOMAINS"), ",") {
		if d := strings.ToLower(strings.TrimSpace(domain)); d != "" {
			out = append(out, d)
		}
	}
	return out
}

// checkRedirectURI strictly allowlists https, loopback http, RFC 8252 §7.1
// reverse-DNS private-use schemes, and known MCP desktop client schemes.
// Web https:// callbacks require DCR_VERIFIED_DOMAINS in production.
func checkRedirectURI(uri string, verified []string) error {
	u, err := url.Parse(uri)
	if err != nil || u == nil {
		return invalidRedirect("Invalid redirect_uri: " + uri)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "" || u.User != nil {
		return invalidRedirect("Invalid redirect_uri: " + uri)
	}
	switch scheme {
	case "https":
		if u.Host == "" {
			return invalidRedirect("Invalid redirect_uri: " + uri)
		}
		host := strings.ToLower(u.Hostname())
		if len(verified) == 0 {
			if strings.EqualFold(strings.TrimSpace(os.Getenv("NODE_ENV")), "production") {
				return invalidRedirect("https redirect_uris require DCR_VERIFIED_DOMAINS to be configured")
			}
			return nil
		}
		for _, domain := range verified {
			if host == domain || strings.HasSuffix(host, "."+domain) {
				return nil
			}
		}
		return invalidRedirect(fmt.Sprintf(`redirect_uri host "%s" is not a verified domain`, host))
	case "http":
		if u.Host == "" {
			return invalidRedirect("Invalid redirect_uri: " + uri)
		}
		host := strings.ToLower(u.Hostname())
		if slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, host) {
			return nil
		}
		return invalidRedirect("redirect_uris must use https or a private-use scheme (http is allowed for loopback only)")
	default:
		if reverseDNSScheme.MatchString(scheme) || slices.Contains(knownDesktopClientSchemes, scheme) {
			return nil
		}
		return invalidRedirect(fmt.Sprintf(`redirect_uri scheme "%s:" is not allowed`, scheme))
	}
}

const clientSecretHashPrefix = "s256."

// sealClientSecret hashes a high-entropy generated OAuth client secret with a
// random 16-byte salt using SHA-256. Unlike legacy static-IV AES-CBC
// FixedEncryption, client secrets are never decrypted and each secret gets a
// unique salt.
func sealClientSecret(secret string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := sha256.Sum256(append(salt, []byte(secret)...))
	return clientSecretHashPrefix + hex.EncodeToString(salt) + "." + hex.EncodeToString(sum[:]), nil
}

func verifyClientSecret(stored, secret string) (bool, error) {
	if rest, ok := strings.CutPrefix(stored, clientSecretHashPrefix); ok {
		saltHex, digestHex, hasDot := strings.Cut(rest, ".")
		if !hasDot {
			return false, nil
		}
		salt, err := hex.DecodeString(saltHex)
		if err != nil || len(salt) != 16 {
			return false, nil
		}
		want, err := hex.DecodeString(digestHex)
		if err != nil || len(want) != sha256.Size {
			return false, nil
		}
		got := sha256.Sum256(append(salt, []byte(secret)...))
		return subtle.ConstantTimeCompare(want, got[:]) == 1, nil
	}
	// Legacy rows registered before salted SHA-256 used FixedEncryption.
	encrypted, err := helpers.FixedEncryption(secret)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare([]byte(stored), []byte(encrypted)) == 1, nil
}

// RegisterAgentClient registers a dynamic client in the OAuthApp table. A
// confidential client gets a secret hashed with salted SHA-256; clients
// registered before this upgrade continue authenticating via legacy fallback.
func (r *Registry) RegisterAgentClient(ctx context.Context, request Registration) (*RegisteredClient, error) {
	if len(request.RedirectURIs) == 0 {
		return nil, &RegistrationError{Code: "invalid_client_metadata", Description: "redirect_uris is required"}
	}
	if len(request.RedirectURIs) > maxRegisteredRedirectURIs {
		return nil, &RegistrationError{Code: "invalid_client_metadata", Description: fmt.Sprintf("At most %d redirect_uris are allowed", maxRegisteredRedirectURIs)}
	}
	verified := verifiedDomains()
	redirectURIs := make([]string, 0, len(request.RedirectURIs))
	for _, uri := range request.RedirectURIs {
		uri = strings.TrimSpace(uri)
		if len(uri) > maxRegisteredRedirectURILen {
			return nil, &RegistrationError{Code: "invalid_redirect_uri", Description: "redirect_uri is too long"}
		}
		if err := checkRedirectURI(uri, verified); err != nil {
			return nil, err
		}
		redirectURIs = append(redirectURIs, uri)
	}
	if len(request.GrantTypes) > 0 && !slices.Contains(request.GrantTypes, "authorization_code") {
		return nil, &RegistrationError{Code: "invalid_client_metadata", Description: "Only the authorization_code grant type is supported"}
	}
	r.maybePruneAbandoned(ctx)

	method := "client_secret_post"
	if request.TokenEndpointAuthMethod == "none" || request.TokenEndpointAuthMethod == "client_secret_basic" {
		method = request.TokenEndpointAuthMethod
	}
	out := &RegisteredClient{ClientID: "pcd_" + ids.Secure(32), ClientName: "MCP Client", RedirectURIs: redirectURIs,
		TokenEndpointAuthMethod: method, GrantTypes: []string{"authorization_code"}, ResponseTypes: []string{"code"},
		Scope: strings.Join(product.APIKeyScopes, " ")}
	if request.ClientName != nil {
		if name := []rune(strings.TrimSpace(*request.ClientName)); len(name) > 0 {
			out.ClientName = string(name[:min(len(name), 100)])
		}
	}
	var sealed *string
	if method != "none" {
		out.ClientSecret, out.ClientSecretExpiresAt = "pcs_"+ids.Secure(48), new(int)
		hashed, err := sealClientSecret(out.ClientSecret)
		if err != nil {
			return nil, err
		}
		sealed = &hashed
	}
	redirects, err := json.Marshal(redirectURIs)
	if err != nil {
		return nil, err
	}
	sysCtx := withOAuthAppSystemViewer(ctx, "agentclients:oauth-app-register")
	app, err := r.client.OAuthApp.Create().SetName(out.ClientName).SetRedirectURL(redirectURIs[0]).SetRedirectUris(string(redirects)).
		SetClientID(out.ClientID).SetNillableClientSecret(sealed).SetTokenEndpointAuthMethod(method).SetDynamic(true).Save(sysCtx)
	if err != nil {
		return nil, err
	}
	out.ClientIDIssuedAt = app.CreatedAt.Unix()
	return out, nil
}

// maybePruneAbandoned runs pruneAbandoned at most once per hour, single-flight,
// with a bounded timeout so public registration bursts cannot exhaust the DB pool.
func (r *Registry) maybePruneAbandoned(ctx context.Context) {
	now := time.Now()
	r.pruneMu.Lock()
	if r.pruning || (!r.lastPruned.IsZero() && now.Sub(r.lastPruned) < pruneAbandonedInterval) {
		r.pruneMu.Unlock()
		return
	}
	r.pruning = true
	r.lastPruned = now
	r.pruneMu.Unlock()

	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("agentclients prune goroutine panicked", "panic", rec, "stack", string(debug.Stack()))
			}
			r.pruneMu.Lock()
			r.pruning = false
			r.pruneMu.Unlock()
		}()
		pruneCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pruneAbandonedTimeout)
		defer cancel()
		_, _ = r.pruneAbandoned(pruneCtx)
	}()
}

// pruneAbandoned deletes dynamic clients nobody authorized within 30 days:
// registration precedes consent, so abandoned flows leave clients behind.
// The web consent page records its grants in agent_authorization, which the
// social backend's prune did not check.
func (r *Registry) pruneAbandoned(ctx context.Context) (int, error) {
	notConsented := func(s *entsql.Selector) {
		t := entsql.Table(agentauthorization.Table)
		s.Where(entsql.NotExists(entsql.Select(t.C(agentauthorization.FieldID)).From(t).
			Where(entsql.ColumnsEQ(t.C(agentauthorization.FieldClientID), s.C(oauthapp.FieldClientID)))))
	}
	sysCtx := tenantctx.WithSkipSoftDelete(withOAuthAppSystemViewer(ctx, "agentclients:oauth-app-prune"))
	return r.client.OAuthApp.Delete().Where(oauthapp.Dynamic(true), oauthapp.CreatedAtLT(time.Now().Add(-30*24*time.Hour)),
		oauthapp.Not(oauthapp.HasAuthorizations()), oauthapp.Not(oauthapp.HasSelfHostedAuthorizations()), notConsented).Exec(sysCtx)
}

// AuthenticateAgentClient reports whether secret authenticates clientID at
// the token endpoint. A public client proves itself with PKCE instead.
func (r *Registry) AuthenticateAgentClient(ctx context.Context, clientID, secret string) (bool, error) {
	sysCtx := withOAuthAppSystemViewer(ctx, "agentclients:oauth-app-auth")
	app, err := r.client.OAuthApp.Query().Where(oauthapp.ClientID(clientID), oauthapp.DeletedAtIsNil()).First(sysCtx)
	if social.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if app.Dynamic && app.TokenEndpointAuthMethod != nil && *app.TokenEndpointAuthMethod == "none" {
		return true, nil
	}
	if secret == "" || app.ClientSecret == nil || *app.ClientSecret == "" {
		return false, nil
	}
	return verifyClientSecret(*app.ClientSecret, secret)
}
