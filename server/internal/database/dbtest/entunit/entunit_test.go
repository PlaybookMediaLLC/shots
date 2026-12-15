package entunit_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/enttest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/migrate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest/entunit"
	internalgraphql "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/graphql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	socialenttest "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/enttest"
	socialmigrate "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/migrate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

func entunitSystemCtx(ctx context.Context) context.Context {
	return tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
		Reason: "entunit:test",
		Source: "entunit_test",
	})
}

func TestEntunitOpenParallelIsolationAndForeignKeys(t *testing.T) {
	t.Parallel()

	for i := 0; i < 3; i++ {
		idx := i
		t.Run(fmt.Sprintf("worker_%d", idx), func(t *testing.T) {
			t.Parallel()
			u := entunit.OpenRecorded(t,
				entunit.WithNamePrefix(fmt.Sprintf("worker_%d", idx)),
				entunit.WithMigrateOptions(migrate.WithForeignKeys(true)),
			)
			ctx := entunitSystemCtx(t.Context())

			// Recorder is reset after schema migration so counts reflect only test queries.
			if got := u.Recorder.Count(); got != 0 {
				t.Fatalf("expected 0 recorded queries immediately after OpenRecorded, got %d", got)
			}

			// Verify PRAGMA foreign_keys = 1 is active.
			var fkEnabled int
			if err := u.SQL.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fkEnabled); err != nil {
				t.Fatalf("check PRAGMA foreign_keys: %v", err)
			}
			if fkEnabled != 1 {
				t.Fatalf("expected PRAGMA foreign_keys=1, got %d", fkEnabled)
			}

			orgID := fmt.Sprintf("org_entunit_%d", idx)
			if _, err := u.Client.Organization.Create().
				SetID(orgID).
				SetName(fmt.Sprintf("Worker %d", idx)).
				SetSlug(orgID).
				SetCreatedAt(time.Now().UTC()).
				Save(ctx); err != nil {
				t.Fatalf("create organization: %v", err)
			}

			count, err := u.Client.Organization.Query().Count(ctx)
			if err != nil {
				t.Fatalf("count organizations: %v", err)
			}
			if count != 1 {
				t.Fatalf("expected isolated in-memory DB with 1 organization, got %d", count)
			}
			if u.Recorder.Count() < 2 {
				t.Fatalf("expected QueryRecorder to record insert + count, got %d", u.Recorder.Count())
			}
		})
	}
}

func TestEntunitOpenWithEnttestOptionsAndHooks(t *testing.T) {
	t.Parallel()

	var hookCalls atomic.Int32
	client := entunit.OpenWithEnttest(t,
		enttest.WithMigrateOptions(migrate.WithForeignKeys(true)),
	)
	client.Organization.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			hookCalls.Add(1)
			return next.Mutate(ctx, m)
		})
	})

	ctx := entunitSystemCtx(t.Context())
	if _, err := client.Organization.Create().
		SetID("org_hook_1").
		SetName("Hooked Org").
		SetSlug("org-hook-1").
		SetCreatedAt(time.Now().UTC()).
		Save(ctx); err != nil {
		t.Fatalf("create organization with hook: %v", err)
	}
	if got := hookCalls.Load(); got != 1 {
		t.Fatalf("expected Organization mutation hook to run once, got %d", got)
	}
}

func TestEntunitTemplatesSensitiveRedactionAndTenantInterceptor(t *testing.T) {
	t.Parallel()

	u := entunit.OpenRecorded(t, entunit.WithMigrateOptions(migrate.WithForeignKeys(true)))
	ctx := entunitSystemCtx(t.Context())

	connA, err := u.Client.ChannelConnection.Create().
		SetID("conn_a").
		SetOrganizationID("org_a").
		SetExternalAccountID("ext_a").
		SetSecretReference("super-secret-vault-token-a").
		SetCreatedByUserID("user_a").
		Save(ctx)
	if err != nil {
		t.Fatalf("create connA: %v", err)
	}
	if _, err := u.Client.ChannelConnection.Create().
		SetID("conn_b").
		SetOrganizationID("org_b").
		SetExternalAccountID("ext_b").
		SetSecretReference("super-secret-vault-token-b").
		SetCreatedByUserID("user_b").
		Save(ctx); err != nil {
		t.Fatalf("create connB: %v", err)
	}

	// Generated GoString() must redact .Sensitive() fields.
	rendered := connA.GoString()
	if strings.Contains(rendered, "super-secret-vault-token-a") {
		t.Fatalf("GoString() leaked sensitive secret_reference: %s", rendered)
	}
	if !strings.Contains(rendered, "[REDACTED]") {
		t.Fatalf("GoString() missing [REDACTED] marker: %s", rendered)
	}

	// Generated ForOrganization helper scopes queries cleanly.
	orgAConns, err := u.Client.ChannelConnection.Query().ForOrganization("org_a").All(ctx)
	if err != nil {
		t.Fatalf("ForOrganization query: %v", err)
	}
	if len(orgAConns) != 1 || orgAConns[0].ID != "conn_a" {
		t.Fatalf("expected only conn_a for org_a, got %+v", orgAConns)
	}

	// Generated per-client Debug() works on SQLite client.
	if _, err := u.Client.ChannelConnection.Debug().Get(ctx, "conn_a"); err != nil {
		t.Fatalf("ChannelConnection.Debug().Get: %v", err)
	}

	// TenantReadInterceptor fails closed without principal and isolates by org with principal.
	scopedClient := ent.NewClient(ent.Driver(u.Driver))
	scopedClient.Intercept(internalgraphql.TenantReadInterceptor())

	if _, err := scopedClient.ChannelConnection.Query().All(ctx); !errors.Is(err, publishing.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized without principal, got %v", err)
	}

	orgACtx := internalgraphql.WithPrincipal(t.Context(), product.Actor{OrganizationID: "org_a", UserID: "user_a"})
	scopedConns, err := scopedClient.ChannelConnection.Query().All(orgACtx)
	if err != nil {
		t.Fatalf("scoped query for org_a: %v", err)
	}
	if len(scopedConns) != 1 || scopedConns[0].ID != "conn_a" {
		t.Fatalf("TenantReadInterceptor returned wrong rows: %+v", scopedConns)
	}
}

func TestEntunitGraphQLResolverExecution(t *testing.T) {
	t.Parallel()

	u := entunit.OpenRecorded(t, entunit.WithMigrateOptions(migrate.WithForeignKeys(true)))
	ctx := entunitSystemCtx(t.Context())

	now := time.Now().UTC().Truncate(time.Second)
	for _, seed := range []struct {
		orgID  string
		connID string
		postID string
	}{
		{orgID: "org_gql_a", connID: "conn_gql_a", postID: "post_gql_a"},
		{orgID: "org_gql_b", connID: "conn_gql_b", postID: "post_gql_b"},
	} {
		if _, err := u.Client.ChannelConnection.Create().
			SetID(seed.connID).
			SetOrganizationID(seed.orgID).
			SetExternalAccountID("ext_" + seed.orgID).
			SetSecretReference("vault://secret/" + seed.orgID).
			SetCreatedByUserID("user_" + seed.orgID).
			Save(ctx); err != nil {
			t.Fatalf("seed channel connection %s: %v", seed.connID, err)
		}
		if _, err := u.Client.ScheduledPost.Create().
			SetID(seed.postID).
			SetOrganizationID(seed.orgID).
			SetChannelConnectionID(seed.connID).
			SetScheduledFor(now.Add(time.Hour)).
			SetStatus(scheduledpost.StatusSCHEDULED).
			SetCaption("Caption for " + seed.orgID).
			SetIdempotencyKey("idem_" + seed.postID).
			Save(ctx); err != nil {
			t.Fatalf("seed scheduled post %s: %v", seed.postID, err)
		}
	}

	srv, err := internalgraphql.NewServer(internalgraphql.Config{
		Driver: u.Driver,
	})
	if err != nil {
		t.Fatalf("internalgraphql.NewServer: %v", err)
	}

	execGraphQL := func(actor product.Actor, query string, variables map[string]any) map[string]any {
		t.Helper()
		payload := map[string]any{"query": query}
		if variables != nil {
			payload["variables"] = variables
		}
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal GraphQL request: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/graphql", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(internalgraphql.WithPrincipal(t.Context(), actor))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var resp map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal GraphQL response: %v (body=%s)", err, rec.Body.String())
		}
		if errs, ok := resp["errors"]; ok && errs != nil {
			t.Fatalf("unexpected GraphQL errors: %v", errs)
		}
		data, _ := resp["data"].(map[string]any)
		return data
	}

	actorA := product.Actor{OrganizationID: "org_gql_a", UserID: "user_org_gql_a"}
	actorB := product.Actor{OrganizationID: "org_gql_b", UserID: "user_org_gql_b"}

	dataA := execGraphQL(actorA, `
		query {
			scheduledPosts(first: 10) {
				totalCount
				edges {
					node {
						id
						caption
						channelConnection {
							id
							platform
						}
					}
				}
			}
		}
	`, nil)
	connMap, _ := dataA["scheduledPosts"].(map[string]any)
	if got := connMap["totalCount"]; got != float64(1) {
		t.Fatalf("expected org_gql_a totalCount=1, got %v (data=%v)", got, dataA)
	}
	edges, _ := connMap["edges"].([]any)
	if len(edges) != 1 {
		t.Fatalf("expected 1 edge for org_gql_a, got %d", len(edges))
	}
	nodeMap, _ := edges[0].(map[string]any)["node"].(map[string]any)
	postAGlobalID, _ := nodeMap["id"].(string)
	if postAGlobalID == "" {
		t.Fatalf("expected non-empty Relay Global ID, got %+v", nodeMap)
	}
	if nodeMap["caption"] != "Caption for org_gql_a" {
		t.Fatalf("unexpected caption: %v", nodeMap["caption"])
	}

	// Tenant B must not resolve Tenant A's Relay Global ID via node(id: ...).
	nodeB := execGraphQL(actorB, `
		query($id: ID!) {
			node(id: $id) {
				id
			}
		}
	`, map[string]any{"id": postAGlobalID})
	if nodeB["node"] != nil {
		t.Fatalf("cross-tenant node lookup leaked org_gql_a entity to org_gql_b: %v", nodeB)
	}
}

func TestSocialEnttestOnSQLite(t *testing.T) {
	// Not t.Parallel because t.Setenv configures the social encryption key.
	t.Setenv("PLATFORM_SOCIAL_ENCRYPTION_KEY", "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")

	client := socialenttest.Open(t, dialect.SQLite, entunit.MemoryDSN("social"),
		socialenttest.WithMigrateOptions(socialmigrate.WithForeignKeys(true)),
	)
	t.Cleanup(func() { _ = client.Close() })

	ctx := entunitSystemCtx(t.Context())
	org, err := client.Organization.Create().SetName("Social SQLite Org").Save(ctx)
	if err != nil {
		t.Fatalf("create social org: %v", err)
	}
	integ, err := client.Integration.Create().
		SetOrganization(org).
		SetInternalID("acct_1").
		SetName("X Account").
		SetProviderIdentifier("x").
		SetType("social").
		SetToken("access-token-plaintext").
		Save(ctx)
	if err != nil {
		t.Fatalf("create social integration: %v", err)
	}
	loaded, err := client.Integration.Get(ctx, integ.ID)
	if err != nil {
		t.Fatalf("get social integration: %v", err)
	}
	if loaded.Token != "access-token-plaintext" {
		t.Fatalf("expected encrypted/decrypted token round-trip, got %q", loaded.Token)
	}
}

func TestCmdBinariesHaveZeroSQLiteImports(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to resolve caller path")
	}
	serverDir := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "..", ".."))
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "./cmd/...")
	cmd.Dir = serverDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./cmd/... failed: %v\n%s", err, string(out))
	}
	for _, line := range strings.Split(string(out), "\n") {
		pkg := strings.TrimSpace(line)
		if pkg == "" {
			continue
		}
		lower := strings.ToLower(pkg)
		// ariga.io/atlas/sql/sqlite is Atlas's pure-Go dialect AST package
		// pulled transitively by ent/migrate's schema types (not a SQLite driver).
		if pkg == "ariga.io/atlas/sql/sqlite" || strings.HasPrefix(pkg, "ariga.io/atlas/sql/sqlite/") {
			continue
		}
		if strings.Contains(lower, "sqlite") ||
			strings.HasPrefix(lower, "modernc.org/") ||
			strings.Contains(lower, "/dbtest/entunit") ||
			strings.HasSuffix(lower, "/enttest") {
			t.Fatalf("production cmd binary unexpectedly imports sqlite/entunit test dependency: %s", pkg)
		}
	}
}
