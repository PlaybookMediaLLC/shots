package product

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/agentauthorization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/apikey"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/lucsky/cuid"
)

// AI agents reach a workspace through the MCP server with a workspace API
// key. A key the member pastes and a key minted by OAuth consent are the same
// credential (RFC 026): this file is the consent and the code exchange.

// APIKeyScopes mirrors apiKeyScopes in lib/auth/api-key-scopes.ts.
var APIKeyScopes = []string{"analytics:read", "artifact:read", "asset:write", "draft:comment", "draft:write", "onboarding:run", "post:delete", "post:publish", "post:schedule", "queue:write", "release:create", "source:write", "upload:sign"}

// ErrInvalidGrant is an authorization code that is unknown, expired, used,
// or presented by another client, redirect URI, or PKCE verifier.
var ErrInvalidGrant = errors.New("invalid_grant")

const (
	agentCodePrefix   = "shc_"
	agentCodeLifetime = 10 * time.Minute
)

// AgentClient is a registered OAuth client of the MCP authorization server.
type AgentClient struct {
	ClientID string
	Name     string
	// RedirectURIs are a dynamic client's registered redirect URIs.
	RedirectURIs []string
	// RedirectURL is a static client's one redirect URL.
	RedirectURL string
	Dynamic     bool
	// Public clients authenticate with PKCE instead of a secret.
	Public bool
}

// AgentClients finds OAuth clients; the social backend owns their registry.
type AgentClients interface {
	// FindAgentClient returns nil when no client has this ID.
	FindAgentClient(ctx context.Context, clientID string) (*AgentClient, error)
}

// WithAgentClients enables agent consent.
func (c *Configuration) WithAgentClients(clients AgentClients) *Configuration {
	c.agentClients = clients
	return c
}

// AgentAuthorizationRequest is an OAuth authorization request as the consent
// page received it, plus the scopes and key lifetime the member chose.
type AgentAuthorizationRequest struct {
	ClientID            string   `json:"clientId"`
	RedirectURI         string   `json:"redirectUri"`
	CodeChallenge       *string  `json:"codeChallenge"`
	CodeChallengeMethod *string  `json:"codeChallengeMethod"`
	Resource            *string  `json:"resource"`
	Scopes              []string `json:"scopes"`
	ExpiresInDays       *int     `json:"expiresInDays"`
}

// AgentConsent is what the consent page shows: the client and where the
// code will be sent.
type AgentConsent struct {
	ClientID     string `json:"clientId"`
	ClientName   string `json:"clientName"`
	RedirectURI  string `json:"redirectUri"`
	RedirectHost string `json:"redirectHost"`
}

// AgentAuthorizationCode is the single-use code and the redirect it goes to.
type AgentAuthorizationCode struct {
	Code        string `json:"code"`
	RedirectURI string `json:"redirectUri"`
}

// AgentToken is the token response: an agent-issued workspace API key.
type AgentToken struct {
	AccessToken string
	Scopes      []string
	ExpiresAt   *time.Time
}

// authorizeAgentConsent admits a signed-in owner or admin: connecting an
// agent mints an API key, which only they may create.
func (c *Configuration) authorizeAgentConsent(ctx context.Context, actor Actor) error {
	if !actor.IsSession() {
		return publishing.ErrForbidden
	}
	if err := c.Authorize(ctx, actor); err != nil {
		return err
	}
	return requireNotDenied(ctx, c.client, actor, "brand:manage")
}

// DescribeAgentClient validates an authorization request before consent: the
// client exists, the redirect URI is one it registered, and a public client
// sent an S256 PKCE challenge.
func (c *Configuration) DescribeAgentClient(ctx context.Context, actor Actor, request AgentAuthorizationRequest) (*AgentConsent, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAgentConsent(ctx, actor); err != nil {
		return nil, err
	}
	if c.agentClients == nil {
		return nil, ErrStorageUnavailable
	}
	if request.ClientID == "" || len(request.ClientID) > 200 || len(request.RedirectURI) > 2000 {
		return nil, invalid("The authorization request is incomplete.")
	}
	client, err := c.agentClients.FindAgentClient(ctx, request.ClientID)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, invalid("This application is not registered.")
	}
	redirect := client.RedirectURL
	if client.Dynamic {
		if !slices.Contains(client.RedirectURIs, request.RedirectURI) {
			return nil, invalid("The redirect URI is not one this application registered.")
		}
		redirect = request.RedirectURI
	} else if request.RedirectURI != "" && request.RedirectURI != client.RedirectURL {
		return nil, invalid("The redirect URI is not this application's.")
	}
	parsed, err := url.Parse(redirect)
	if err != nil || parsed.Scheme == "" || slices.Contains([]string{"javascript", "data", "blob", "file", "vbscript", "about"}, parsed.Scheme) {
		return nil, invalid("The redirect URI is not allowed.")
	}
	challenge := request.CodeChallenge != nil && *request.CodeChallenge != ""
	if client.Public && !challenge {
		return nil, invalid("This application must send a PKCE code challenge.")
	}
	if challenge && (request.CodeChallengeMethod == nil || *request.CodeChallengeMethod != "S256") {
		return nil, invalid("Only the S256 PKCE method is supported.")
	}
	host := parsed.Host
	if host == "" {
		host = parsed.Scheme + ":"
	}
	return &AgentConsent{ClientID: client.ClientID, ClientName: client.Name, RedirectURI: redirect, RedirectHost: host}, nil
}

// ApproveAgentAccess records a member's consent and returns a code the
// client exchanges, once and within ten minutes, for a workspace API key
// holding exactly the approved scopes.
func (c *Configuration) ApproveAgentAccess(ctx context.Context, actor Actor, request AgentAuthorizationRequest) (*AgentAuthorizationCode, error) {
	ctx = ensureActorViewer(ctx, actor)
	consent, err := c.DescribeAgentClient(ctx, actor, request)
	if err != nil {
		return nil, err
	}
	scopes := slices.Clone(request.Scopes)
	slices.Sort(scopes)
	scopes = slices.Compact(scopes)
	if len(scopes) == 0 {
		return nil, invalid("Choose at least one scope.")
	}
	for _, scope := range scopes {
		if !slices.Contains(APIKeyScopes, scope) {
			return nil, invalid(fmt.Sprintf("%s is not an API key scope.", scope))
		}
	}
	if request.ExpiresInDays != nil && (*request.ExpiresInDays < 1 || *request.ExpiresInDays > 365) {
		return nil, invalid("A key expires after 1 to 365 days.")
	}
	if request.Resource != nil && (len(*request.Resource) > 2000 || *request.Resource == "") {
		return nil, invalid("The resource indicator is invalid.")
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	code := agentCodePrefix + base64.RawURLEncoding.EncodeToString(random)
	if err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		id := cuid.New()
		if _, err := tx.AgentAuthorization.Create().SetID(id).SetOrganizationID(actor.OrganizationID).SetUserID(actor.UserID).
			SetClientID(consent.ClientID).SetClientName(truncateRunes(consent.ClientName, 120)).SetRedirectURI(consent.RedirectURI).
			SetCodeHash(hashAgentCode(code)).SetNillableCodeChallenge(request.CodeChallenge).
			SetNillableCodeChallengeMethod(request.CodeChallengeMethod).SetScopes(scopes).SetNillableResource(request.Resource).
			SetNillableKeyExpiresInDays(request.ExpiresInDays).SetExpiresAt(time.Now().UTC().Add(agentCodeLifetime)).
			Save(ctx); err != nil {
			return err
		}
		return appendConfigurationAudit(ctx, tx, actor, "product.agent_access_granted", "agent_authorization", id,
			map[string]any{"clientId": consent.ClientID, "clientName": consent.ClientName, "scopes": scopes})
	}); err != nil {
		return nil, err
	}
	return &AgentAuthorizationCode{Code: code, RedirectURI: consent.RedirectURI}, nil
}

// ExchangeAgentCode trades a consent code for its workspace API key. The
// token endpoint has already authenticated clientID. A code that was already
// exchanged disables the key it produced: a replayed code means it leaked.
func (c *Configuration) ExchangeAgentCode(ctx context.Context, clientID, code, codeVerifier, redirectURI string) (*AgentToken, error) {
	ctx = withSystemViewer(ctx, "auth:exchange-agent-code")
	if !strings.HasPrefix(code, agentCodePrefix) || len(code) > 128 {
		return nil, ErrInvalidGrant
	}
	var (
		token          *AgentToken
		replayDetected bool
	)
	err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		// Enforce canonical lock order (organization FOR SHARE -> agent_authorization FOR UPDATE ->
		// member/workspace_deletion FOR SHARE). FOR SHARE conflicts with RequestDeletion and
		// purgeWorkspace's FOR NO KEY UPDATE on organization, preventing both phantom-row races
		// and AB-BA deadlocks (SQLSTATE 40P01).
		codeHash := hashAgentCode(code)
		initialGrant, err := tx.AgentAuthorization.Query().Where(agentauthorization.CodeHash(codeHash)).Only(ctx)
		if ent.IsNotFound(err) {
			return ErrInvalidGrant
		}
		if err != nil {
			return err
		}
		if _, err := tx.Organization.Query().Where(organization.ID(initialGrant.OrganizationID)).ForShare().IDs(ctx); err != nil {
			return err
		}
		grant, err := tx.AgentAuthorization.Query().Where(agentauthorization.CodeHash(codeHash)).ForUpdate().Only(ctx)
		if ent.IsNotFound(err) {
			return ErrInvalidGrant
		}
		if err != nil {
			return err
		}
		if grant.ExchangedAt != nil {
			if grant.APIKeyID != nil {
				if err := tx.Apikey.Update().Where(apikey.ID(*grant.APIKeyID), apikey.ReferenceID(grant.OrganizationID)).
					SetEnabled(false).SetUpdatedAt(time.Now().UTC()).Exec(ctx); err != nil {
					return err
				}
				replayDetected = true
				return nil
			}
			return ErrInvalidGrant
		}
		if subtle.ConstantTimeCompare([]byte(grant.ClientID), []byte(clientID)) != 1 ||
			!time.Now().UTC().Before(grant.ExpiresAt) || (grant.RedirectURI != "" && redirectURI != grant.RedirectURI) ||
			!verifierMatches(grant.CodeChallenge, codeVerifier) {
			return ErrInvalidGrant
		}
		// The consenting member may have left or been demoted since: their consent leaves with their authority.
		// The row lock orders this exchange with a removal or demotion.
		current := false
		if err := tx.PlatformQuery(ctx, `SELECT id FROM member WHERE "organizationId"=$1 AND "userId"=$2 AND role IN ('owner', 'admin') FOR SHARE`, []any{grant.OrganizationID, grant.UserID},
			func(row entsql.ColumnScanner) error { current = true; var id string; return row.Scan(&id) }); err != nil {
			return err
		}
		if !current {
			return ErrInvalidGrant
		}
		// Do not mint new agent keys while workspace deletion is pending, processing, or purged,
		// or if the consenting member's brand:manage permission was subsequently denied.
		deletionIDs, err := tx.WorkspaceDeletion.Query().
			Where(workspacedeletion.OrganizationID(grant.OrganizationID), workspacedeletion.StatusNEQ(workspacedeletion.StatusCANCELLED)).
			ForShare().
			IDs(ctx)
		if err != nil {
			return err
		}
		if len(deletionIDs) > 0 {
			return ErrInvalidGrant
		}
		if err := requireNotDenied(ctx, tx.Client(), Actor{OrganizationID: grant.OrganizationID, UserID: grant.UserID}, "brand:manage"); err != nil {
			if errors.Is(err, publishing.ErrForbidden) {
				return ErrInvalidGrant
			}
			return err
		}
		var expiresAt *time.Time
		if grant.KeyExpiresInDays != nil {
			at := time.Now().UTC().AddDate(0, 0, *grant.KeyExpiresInDays)
			expiresAt = &at
		}
		key, row, err := mintAPIKey(ctx, tx, grant.OrganizationID, truncateRunes(grant.ClientName+" (AI agent)", 100), grant.Scopes,
			expiresAt, agentKeyMetadata{ClientID: grant.ClientID, ClientName: grant.ClientName, GrantID: grant.ID, Source: "agent"})
		if err != nil {
			return err
		}
		claimed, err := tx.AgentAuthorization.Update().Where(agentauthorization.ID(grant.ID), agentauthorization.ExchangedAtIsNil()).
			SetExchangedAt(time.Now().UTC()).SetAPIKeyID(row.ID).Save(ctx)
		if err != nil {
			return err
		}
		if claimed != 1 {
			return ErrInvalidGrant
		}
		// The member who consented is the actor of record for the key.
		consenter := Actor{OrganizationID: grant.OrganizationID, UserID: grant.UserID, Display: grant.ClientName}
		if err := appendConfigurationAudit(ctx, tx, consenter, "product.api_key_created", "api_key", row.ID,
			map[string]any{"clientId": grant.ClientID, "grantId": grant.ID, "scopes": grant.Scopes, "source": "agent"}); err != nil {
			return err
		}
		token = &AgentToken{AccessToken: key, Scopes: grant.Scopes, ExpiresAt: expiresAt}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if replayDetected {
		return nil, ErrInvalidGrant
	}
	return token, nil
}

func hashAgentCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// verifierMatches checks an S256 PKCE verifier. A grant without a challenge
// came from a confidential client, which proved itself with its secret.
func verifierMatches(challenge *string, verifier string) bool {
	if challenge == nil || *challenge == "" {
		return true
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier != "" && subtle.ConstantTimeCompare([]byte(computed), []byte(*challenge)) == 1
}

// RevokeAgentClientInput selects one OAuth agent client group whose sessions
// and pending consent codes should all be revoked in the caller's workspace.
type RevokeAgentClientInput struct {
	ClientID   string `json:"clientId"`
	ClientName string `json:"clientName"`
}

// RevokeAgentClientResult reports how many OAuth agent sessions were revoked.
type RevokeAgentClientResult struct {
	RevokedCount  int      `json:"revokedCount"`
	RevokedKeyIDs []string `json:"revokedKeyIds"`
}

// RevokeAgentClient atomically deletes every OAuth agent-issued workspace key
// and invalidates any unexchanged OAuth authorization codes belonging to the
// named client group in actor.OrganizationID, leaving manually created REST/CLI
// API keys and unrelated agent client groups untouched.
func (c *Configuration) RevokeAgentClient(ctx context.Context, actor Actor, input RevokeAgentClientInput) (*RevokeAgentClientResult, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAgentConsent(ctx, actor); err != nil {
		return nil, err
	}
	clientID := strings.TrimSpace(input.ClientID)
	clientName := strings.TrimSpace(input.ClientName)
	if (clientID == "" && clientName == "") || len(clientID) > 200 || len(clientName) > 200 {
		return nil, invalid("Specify the connected agent to revoke.")
	}
	var result *RevokeAgentClientResult
	err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		// Delete unexchanged OAuth authorization codes BEFORE querying/deleting
		// apikey rows so a concurrent ExchangeAgentCode either fails its conditional
		// claim or commits its new key before our READ COMMITTED apikey snapshot.
		var (
			revokedPending int
			err            error
		)
		if clientID != "" {
			revokedPending, err = tx.AgentAuthorization.Delete().Where(
				agentauthorization.OrganizationID(actor.OrganizationID),
				agentauthorization.ExchangedAtIsNil(),
				agentauthorization.ClientID(clientID),
			).Exec(ctx)
			if err != nil {
				return err
			}
		} else {
			pendingRows, qErr := tx.AgentAuthorization.Query().Where(
				agentauthorization.OrganizationID(actor.OrganizationID),
				agentauthorization.ExchangedAtIsNil(),
				agentauthorization.ClientID(""),
			).Select(agentauthorization.FieldID, agentauthorization.FieldClientName).All(ctx)
			if qErr != nil {
				return qErr
			}
			pendingIDs := make([]string, 0, len(pendingRows))
			for _, p := range pendingRows {
				name := strings.TrimSpace(p.ClientName)
				if name == "" {
					name = "AI agent"
				}
				if strings.EqualFold(name, clientName) {
					pendingIDs = append(pendingIDs, p.ID)
				}
			}
			if len(pendingIDs) > 0 {
				revokedPending, err = tx.AgentAuthorization.Delete().Where(
					agentauthorization.IDIn(pendingIDs...),
					agentauthorization.OrganizationID(actor.OrganizationID),
					agentauthorization.ExchangedAtIsNil(),
				).Exec(ctx)
				if err != nil {
					return err
				}
			}
		}

		rows, err := tx.Apikey.Query().
			Where(apikey.ReferenceID(actor.OrganizationID), apikey.MetadataNotNil()).
			Select(apikey.FieldID, apikey.FieldMetadata).
			All(ctx)
		if err != nil {
			return err
		}
		matched := []string{}
		resolvedName := clientName
		for _, row := range rows {
			if row.Metadata == nil || *row.Metadata == "" {
				continue
			}
			var meta agentKeyMetadata
			if unmarshalErr := json.Unmarshal([]byte(*row.Metadata), &meta); unmarshalErr != nil || meta.Source != "agent" {
				continue
			}
			metaClientID := strings.TrimSpace(meta.ClientID)
			metaClientName := strings.TrimSpace(meta.ClientName)
			normalizedName := metaClientName
			if normalizedName == "" {
				normalizedName = "AI agent"
			}
			var matches bool
			if clientID != "" {
				matches = metaClientID == clientID
			} else {
				matches = metaClientID == "" && strings.EqualFold(normalizedName, clientName)
			}
			if !matches {
				continue
			}
			matched = append(matched, row.ID)
			if resolvedName == "" {
				resolvedName = normalizedName
			}
		}

		deletedKeys := 0
		if len(matched) > 0 {
			n, delErr := tx.Apikey.Delete().
				Where(apikey.IDIn(matched...), apikey.ReferenceID(actor.OrganizationID)).
				Exec(ctx)
			if delErr != nil {
				return delErr
			}
			deletedKeys = n
		}

		if deletedKeys == 0 && revokedPending == 0 {
			result = &RevokeAgentClientResult{RevokedCount: 0, RevokedKeyIDs: []string{}}
			return nil
		}
		entityID := clientID
		if entityID == "" {
			entityID = resolvedName
		}
		reportedKeys := matched
		if deletedKeys == 0 {
			reportedKeys = []string{}
		}
		if err := appendConfigurationAudit(ctx, tx, actor, "product.agent_access_revoked", "agent_client", entityID,
			map[string]any{
				"clientId":       clientID,
				"clientName":     resolvedName,
				"revokedCount":   deletedKeys,
				"revokedPending": revokedPending,
				"revokedKeyIds":  reportedKeys,
			}); err != nil {
			return err
		}
		result = &RevokeAgentClientResult{RevokedCount: deletedKeys, RevokedKeyIDs: reportedKeys}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}
