package agentclients

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/lucsky/cuid"

	platformdb "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/oauthapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

func TestRedirectURIs(t *testing.T) {
	for uri, want := range map[string]string{
		"https://claude.ai/cb":          "",
		"https://app.claude.ai/cb":      "",
		"http://localhost:3000/cb":      "",
		"http://[::1]:3000/cb":          "",
		"cursor://anysphere/oauth/cb":   "",
		"com.example.app:/oauth/cb":     "",
		"javascript:alert(1)":           `redirect_uri scheme "javascript:" is not allowed`,
		"ws://example.com/cb":           `redirect_uri scheme "ws:" is not allowed`,
		"wss://example.com/cb":          `redirect_uri scheme "wss:" is not allowed`,
		"ftp://example.com/cb":          `redirect_uri scheme "ftp:" is not allowed`,
		"evilcustom://cb":               `redirect_uri scheme "evilcustom:" is not allowed`,
		"http://evil.com/cb":            "redirect_uris must use https or a private-use scheme (http is allowed for loopback only)",
		"https://evilclaude.ai/cb":      `redirect_uri host "evilclaude.ai" is not a verified domain`,
		"https://claude.ai.evil.com/cb": `redirect_uri host "claude.ai.evil.com" is not a verified domain`,
		"not a url":                     "Invalid redirect_uri: not a url",
		"https:///cb":                   "Invalid redirect_uri: https:///cb",
		"://bad":                        "Invalid redirect_uri: ://bad",
		"http://example.com/\u007f":     "Invalid redirect_uri: http://example.com/\u007f",
		"http://[::1":                   "Invalid redirect_uri: http://[::1",
		"https://user:pass@claude.ai/c": "Invalid redirect_uri: https://user:pass@claude.ai/c",
	} {
		err := checkRedirectURI(uri, []string{"claude.ai"})
		var refused *RegistrationError
		if want == "" && err != nil || want != "" && (!errors.As(err, &refused) || refused.Code != "invalid_redirect_uri" || refused.Description != want) {
			t.Errorf("%s: %v", uri, err)
		}
	}
	t.Setenv("NODE_ENV", "test")
	if err := checkRedirectURI("https://anyone.example/cb", nil); err != nil {
		t.Fatalf("open registration refused a web callback outside production: %v", err)
	}
	t.Setenv("NODE_ENV", "production")
	if err := checkRedirectURI("https://anyone.example/cb", nil); err == nil {
		t.Fatal("production must fail closed when DCR_VERIFIED_DOMAINS is empty")
	}
	if err := checkRedirectURI("http://127.0.0.1:8080/cb", nil); err != nil {
		t.Fatalf("loopback callback must still work in production: %v", err)
	}
}

// Registered clients authenticate at the token endpoint with the secret the
// social backend sealed, and the prune keeps clients a member approved.
func TestRegisterAuthenticateAndPrune(t *testing.T) {
	url := os.Getenv("PUBLISHING_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}
	t.Setenv("JWT_SECRET", "test-secret")
	t.Setenv("DCR_VERIFIED_DOMAINS", "")
	ctx := context.Background()
	db, err := platformdb.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := New(db.SQL)
	var clientIDs []string
	t.Cleanup(func() {
		cleanupCtx := tenantctx.WithSkipSoftDelete(tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{Reason: "test:agentclients-cleanup"}))
		r.client.OAuthApp.Delete().Where(oauthapp.ClientIDIn(clientIDs...)).ExecX(cleanupCtx)
	})

	name := "  Claude  "
	confidential, err := r.RegisterAgentClient(ctx, Registration{RedirectURIs: []string{" https://claude.ai/cb "}, ClientName: &name,
		TokenEndpointAuthMethod: "client_secret_basic"})
	if err != nil {
		t.Fatal(err)
	}
	public, err := r.RegisterAgentClient(ctx, Registration{RedirectURIs: []string{"cursor://anysphere/oauth/cb"}, TokenEndpointAuthMethod: "none"})
	if err != nil {
		t.Fatal(err)
	}
	clientIDs = append(clientIDs, confidential.ClientID, public.ClientID)
	if confidential.ClientName != "Claude" || !strings.HasPrefix(confidential.ClientID, "pcd_") || !strings.HasPrefix(confidential.ClientSecret, "pcs_") ||
		*confidential.ClientSecretExpiresAt != 0 || confidential.TokenEndpointAuthMethod != "client_secret_basic" ||
		!slices.Equal(confidential.RedirectURIs, []string{"https://claude.ai/cb"}) || confidential.ClientIDIssuedAt == 0 {
		t.Fatalf("confidential=%+v", confidential)
	}
	if public.ClientSecret != "" || public.ClientSecretExpiresAt != nil || public.ClientName != "MCP Client" {
		t.Fatalf("public=%+v", public)
	}
	if _, err := r.RegisterAgentClient(ctx, Registration{RedirectURIs: []string{"https://claude.ai/cb"}, GrantTypes: []string{"client_credentials"}}); err == nil {
		t.Fatal("a client without the authorization_code grant registered")
	}
	// A client the social backend registered: pcs_social-fixture sealed with
	// JWT_SECRET=test-secret.
	fixtureCtx := tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{Reason: "test:agentclients-legacy-fixture"})
	legacy := r.client.OAuthApp.Create().SetName("Legacy").SetRedirectURL("https://claude.ai/cb").SetRedirectUris(`["https://claude.ai/cb"]`).
		SetClientID("pcd_legacy_" + cuid.New()).SetClientSecret("a5ebe468d2d07dca0130db2c9ab29af095dbb2531195792c6d830c8be30ee369").
		SetTokenEndpointAuthMethod("client_secret_post").SetDynamic(true).SaveX(fixtureCtx)
	clientIDs = append(clientIDs, legacy.ClientID)

	for label, c := range map[string]struct {
		id, secret string
		want       bool
	}{
		"confidential":            {confidential.ClientID, confidential.ClientSecret, true},
		"wrong secret":            {confidential.ClientID, "pcs_wrong", false},
		"no secret":               {confidential.ClientID, "", false},
		"another client's secret": {confidential.ClientID, "pcs_social-fixture", false},
		"social registration":     {legacy.ClientID, "pcs_social-fixture", true},
		"public":                  {public.ClientID, "", true},
		"unknown":                 {"pcd_unknown", "pcs_social-fixture", false},
	} {
		if ok, err := r.AuthenticateAgentClient(ctx, c.id, c.secret); ok != c.want || err != nil {
			t.Errorf("%s: %v %v", label, ok, err)
		}
	}
	found, err := r.FindAgentClient(ctx, public.ClientID)
	if err != nil || found == nil || !found.Public || !found.Dynamic || !slices.Equal(found.RedirectURIs, public.RedirectURIs) {
		t.Fatalf("consent screen client=%+v %v", found, err)
	}

	org := "org_agentclients_" + cuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.SQL.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%v\n%s", err, query)
		}
	}
	exec(`INSERT INTO organization (id,name,slug,"createdAt") VALUES ($1,$1,$1,now())`, org)
	t.Cleanup(func() { _, _ = db.SQL.ExecContext(ctx, `DELETE FROM organization WHERE id=$1`, org) })
	exec(`INSERT INTO agent_authorization (id,"organizationId","userId","clientId","clientName","redirectUri","codeHash",scopes,"expiresAt")
		VALUES ($1,$2,'user',$3,'Claude','https://claude.ai/cb',$1,'[]',now())`, cuid.New(), org, confidential.ClientID)
	exec(`UPDATE "OAuthApp" SET "createdAt" = now() - interval '31 days' WHERE "clientId" = ANY($1)`, []string{confidential.ClientID, public.ClientID})
	if _, err := r.pruneAbandoned(ctx); err != nil {
		t.Fatal(err)
	}
	if kept, _ := r.FindAgentClient(ctx, confidential.ClientID); kept == nil {
		t.Fatal("the prune deleted a client a member approved")
	}
	if pruned, _ := r.FindAgentClient(ctx, public.ClientID); pruned != nil {
		t.Fatal("the prune kept an abandoned client")
	}
}

type noopDriverConnector struct {
	lastExec string
}

func (c *noopDriverConnector) Connect(context.Context) (sqldriver.Conn, error) {
	return &noopDriverConn{parent: c}, nil
}
func (c *noopDriverConnector) Driver() sqldriver.Driver { return nil }

type noopDriverConn struct{ parent *noopDriverConnector }

func (c *noopDriverConn) Prepare(string) (sqldriver.Stmt, error) { return nil, errors.New("unused") }
func (c *noopDriverConn) Close() error                           { return nil }
func (c *noopDriverConn) Begin() (sqldriver.Tx, error)           { return noopDriverTx{}, nil }
func (c *noopDriverConn) BeginTx(context.Context, sqldriver.TxOptions) (sqldriver.Tx, error) {
	return noopDriverTx{}, nil
}
func (c *noopDriverConn) ExecContext(_ context.Context, query string, _ []sqldriver.NamedValue) (sqldriver.Result, error) {
	c.parent.lastExec = query
	return sqldriver.RowsAffected(0), nil
}
func (c *noopDriverConn) QueryContext(_ context.Context, _ string, _ []sqldriver.NamedValue) (sqldriver.Rows, error) {
	return noopDriverRows{}, nil
}

type noopDriverTx struct{}

func (noopDriverTx) Commit() error   { return nil }
func (noopDriverTx) Rollback() error { return nil }

type noopDriverRows struct{}

func (noopDriverRows) Columns() []string            { return []string{"id"} }
func (noopDriverRows) Close() error                 { return nil }
func (noopDriverRows) Next([]sqldriver.Value) error { return io.EOF }

func TestRegistryAttachesSystemViewerUnderFailClosedPrivacy(t *testing.T) {
	conn := &noopDriverConnector{}
	db := sql.OpenDB(conn)
	t.Cleanup(func() { _ = db.Close() })

	r := New(db)
	ctx := context.Background()

	// Verify the underlying client enforces fail-closed social privacy when called without a viewer.
	if _, err := r.client.OAuthApp.Query().First(ctx); !errors.Is(err, privacy.Deny) {
		t.Fatalf("expected raw OAuthApp query without viewer to return privacy.Deny, got %v", err)
	}

	// FindAgentClient and AuthenticateAgentClient must attach SystemViewer and reach the DB (not privacy.Deny).
	if found, err := r.FindAgentClient(ctx, "pcd_missing"); err != nil || found != nil {
		t.Fatalf("FindAgentClient(missing) = (%+v, %v), want (nil, nil)", found, err)
	}
	if ok, err := r.AuthenticateAgentClient(ctx, "pcd_missing", "secret"); err != nil || ok {
		t.Fatalf("AuthenticateAgentClient(missing) = (%v, %v), want (false, nil)", ok, err)
	}

	// pruneAbandoned must attach SystemViewer + SkipSoftDelete (emitting hard DELETE, not soft-delete UPDATE).
	if _, err := r.pruneAbandoned(ctx); err != nil {
		t.Fatalf("pruneAbandoned failed: %v", err)
	}
	if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(conn.lastExec)), "DELETE FROM") {
		t.Fatalf("expected pruneAbandoned to emit hard DELETE with SkipSoftDelete, got %q", conn.lastExec)
	}

	// Preserve correlation RequestID when upgrading a request context to SystemViewer.
	reqCtx := tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{OrganizationID: "org_1", RequestID: "req_xyz"})
	sysCtx := withOAuthAppSystemViewer(reqCtx, "agentclients:test")
	v, ok := tenantctx.FromContext(sysCtx)
	if !ok || !v.IsSystem() || v.Reason() != "agentclients:test" || v.RequestID() != "req_xyz" {
		t.Fatalf("unexpected upgraded SystemViewer: %+v ok=%v", v, ok)
	}
}
