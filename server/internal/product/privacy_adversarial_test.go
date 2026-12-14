package product

import (
	"context"
	stdsql "database/sql"
	sqldriver "database/sql/driver"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/apikey"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/approval"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/assistantthread"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/docsourceconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/docsyncbinding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/docsyncitem"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformoauthaccesstoken"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformoauthclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformoauthconsent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformoauthrefreshtoken"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/voiceaudiorun"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/voicenote"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/voicetranscriptrevision"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacesettings"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/lucsky/cuid"
)

// denyOnlyDriver fails the test immediately if any SQL statement reaches the
// driver when a privacy policy should have denied the operation in memory.
type denyOnlyDriver struct {
	t     *testing.T
	calls int
}

type denyOnlyConn struct{ drv *denyOnlyDriver }

func (d *denyOnlyDriver) Open(string) (sqldriver.Conn, error) { return &denyOnlyConn{drv: d}, nil }
func (c *denyOnlyConn) Prepare(string) (sqldriver.Stmt, error) {
	return nil, errors.New("unexpected Prepare")
}
func (c *denyOnlyConn) Close() error                 { return nil }
func (c *denyOnlyConn) Begin() (sqldriver.Tx, error) { return nil, errors.New("unexpected Begin") }
func (c *denyOnlyConn) QueryContext(_ context.Context, query string, _ []sqldriver.NamedValue) (sqldriver.Rows, error) {
	c.drv.calls++
	return nil, errors.New("unexpected SQL query reached driver: " + query)
}
func (c *denyOnlyConn) ExecContext(_ context.Context, query string, _ []sqldriver.NamedValue) (sqldriver.Result, error) {
	c.drv.calls++
	return nil, errors.New("unexpected SQL exec reached driver: " + query)
}

var _ sqldriver.QueryerContext = (*denyOnlyConn)(nil)
var _ sqldriver.ExecerContext = (*denyOnlyConn)(nil)

type denyOnlyConnector struct{ drv *denyOnlyDriver }

func (c denyOnlyConnector) Connect(context.Context) (sqldriver.Conn, error) {
	return &denyOnlyConn{drv: c.drv}, nil
}
func (c denyOnlyConnector) Driver() sqldriver.Driver { return c.drv }

func newDenyOnlyEntClient(t *testing.T, withRuntimeMiddleware bool) (*ent.Client, *denyOnlyDriver) {
	t.Helper()
	drv := &denyOnlyDriver{t: t}
	sqlDB := stdsql.OpenDB(denyOnlyConnector{drv: drv})
	t.Cleanup(func() { _ = sqlDB.Close() })
	entDrv := entsql.OpenDB(dialect.Postgres, sqlDB)
	if withRuntimeMiddleware {
		return database.NewClient(entDrv), drv
	}
	return ent.NewClient(ent.Driver(entDrv)), drv
}

// TestPlatformPrivacyAll208SchemasFailClosedWithoutViewer reflects over EVERY
// generated entity client field on *ent.Client (all 208 platform schemas) and
// proves that querying without a Viewer OR with an empty-reason SystemViewer
// fails closed with privacy.Deny BEFORE any SQL reaches the database driver.
func TestPlatformPrivacyAll208SchemasFailClosedWithoutViewer(t *testing.T) {
	client, drv := newDenyOnlyEntClient(t, false)
	clientVal := reflect.ValueOf(client).Elem()
	clientType := clientVal.Type()

	emptySysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "   "})
	contexts := []struct {
		label string
		ctx   context.Context
	}{
		{"missing viewer", context.Background()},
		{"empty SystemViewer reason", emptySysCtx},
	}

	tested := 0
	for i := 0; i < clientVal.NumField(); i++ {
		fieldInfo := clientType.Field(i)
		if !fieldInfo.IsExported() {
			continue
		}
		entityClient := clientVal.Field(i)
		if entityClient.Kind() != reflect.Ptr || entityClient.IsNil() {
			continue
		}
		queryMethod := entityClient.MethodByName("Query")
		if !queryMethod.IsValid() || queryMethod.Type().NumIn() != 0 || queryMethod.Type().NumOut() != 1 {
			continue
		}
		for _, tc := range contexts {
			q := queryMethod.Call(nil)[0]
			res := q.MethodByName("All").Call([]reflect.Value{reflect.ValueOf(tc.ctx)})
			errVal, _ := res[1].Interface().(error)
			if !errors.Is(errVal, privacy.Deny) {
				t.Fatalf("schema %s (%s): expected privacy.Deny, got %v", fieldInfo.Name, tc.label, errVal)
			}
		}
		tested++
	}
	if tested != 208 {
		t.Fatalf("expected all 208 platform entity clients to be tested, got %d", tested)
	}
	if drv.calls != 0 {
		t.Fatalf("expected 0 SQL driver calls on denied queries, got %d", drv.calls)
	}
	t.Logf("verified %d/208 platform Ent schemas fail closed with privacy.Deny before reaching SQL", tested)
}

// TestPlatformPrivacyAdversarial_UnitWithRealEntClient verifies fail-closed
// Ent Policy() enforcement directly on bare *ent.Client (without runtime hooks
// masking policy errors) across all tenancy shapes: standard org, singleton,
// Apikey, CASA Tier 2 per-user private schemas, Approval, immutable tables,
// and system-only JWK keys.
func TestPlatformPrivacyAdversarial_UnitWithRealEntClient(t *testing.T) {
	client, drv := newDenyOnlyEntClient(t, false)

	ctxOrgA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		UserID:         "user_1",
		SessionID:      "sess_1",
		ActorKind:      tenantctx.ActorKindSession,
	})
	ctxAPIKeyA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		KeyID:          "key_1",
		ActorKind:      tenantctx.ActorKindAPIKey,
	})
	ctxSys := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{
		Reason: "test:adversarial-unit",
	})

	// 1. Cross-org creates denied by Policy() across standard, singleton, and Apikey schemas.
	if _, err := client.Campaign.Create().SetID("c1").SetOrganizationID("org_b").SetName("Leak").SetObjective("O").Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("cross-org Campaign create: expected privacy.Deny, got %v", err)
	}
	if _, err := client.WorkspaceSettings.Create().SetID("org_b").Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("cross-org WorkspaceSettings create: expected privacy.Deny, got %v", err)
	}
	if _, err := client.Apikey.Create().SetID("k1").SetReferenceID("org_b").SetKey("hash").Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("cross-org Apikey create: expected privacy.Deny, got %v", err)
	}

	// 2. API key viewer DENIED on ALL CASA Tier 2 per-user private schemas.
	if _, err := client.VoiceNote.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key VoiceNote query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.VoiceTranscriptRevision.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key VoiceTranscriptRevision query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.VoiceAudioRun.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key VoiceAudioRun query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.DocSourceConnection.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key DocSourceConnection query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.DocSyncBinding.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key DocSyncBinding query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.DocSyncItem.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key DocSyncItem query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.DocSyncConflict.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key DocSyncConflict query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.DocSyncIdempotency.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key DocSyncIdempotency query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.AssistantThread.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key AssistantThread query: expected privacy.Deny, got %v", err)
	}

	// 3. Cross-user creates denied on CASA Tier 2 schemas even within same org.
	if _, err := client.VoiceNote.Create().
		SetID("vn1").SetOrganizationID("org_a").SetOwnerUserID("user_2").
		SetClientNoteID("cn1").SetRecordedAt(time.Now().UTC()).SetRecordedTimeZone("UTC").
		Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("cross-user VoiceNote create: expected privacy.Deny, got %v", err)
	}
	if _, err := client.AssistantThread.Create().
		SetID("at1").SetOrganizationID("org_a").SetUserID("user_2").
		Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("cross-user AssistantThread create: expected privacy.Deny, got %v", err)
	}
	if _, err := client.VoiceAudioRun.Create().
		SetID("vr1").SetOrganizationID("org_b").SetNoteID("vn1").SetRunIndex(0).SetStartOffsetMs(0).
		SetContentType("audio/mp4").SetBytes(1024).SetSha256("abc").SetObjectKey("voice/k").
		Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("cross-org VoiceAudioRun create: expected privacy.Deny, got %v", err)
	}

	// 4. API key cannot approve/reject Approval rows (human-only approval decision).
	if _, err := client.Approval.UpdateOneID("app_1").SetStatus(approval.StatusAPPROVED).Save(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key Approval APPROVED update: expected privacy.Deny, got %v", err)
	}

	// 5. Hardened OAuth policies:
	//    - PlatformOAuthJWK & PlatformOAuthClient are SystemOnlyPolicy (deny all TenantViewers).
	//    - PlatformOAuthAccessToken, PlatformOAuthRefreshToken, PlatformOAuthConsent are UserScopedPolicy
	//      (deny API keys and deny cross-user creates).
	if _, err := client.PlatformOAuthJWK.Query().All(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("TenantViewer PlatformOAuthJWK query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.PlatformOAuthClient.Query().All(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("session TenantViewer PlatformOAuthClient query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.PlatformOAuthClient.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key PlatformOAuthClient query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.PlatformOAuthClient.Create().SetID("oc1").SetClientID("cid1").SetRedirectUris("[]").Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("session TenantViewer PlatformOAuthClient create: expected privacy.Deny, got %v", err)
	}
	if _, err := client.PlatformOAuthAccessToken.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key PlatformOAuthAccessToken query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.PlatformOAuthRefreshToken.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key PlatformOAuthRefreshToken query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.PlatformOAuthConsent.Query().All(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key PlatformOAuthConsent query: expected privacy.Deny, got %v", err)
	}
	if _, err := client.PlatformOAuthAccessToken.Create().SetID("oat1").SetToken("tok1").SetClientID("cid1").SetSessionID("s1").SetUserID("user_2").SetExpiresAt(time.Now().UTC()).SetCreatedAt(time.Now().UTC()).SetScopes("[]").Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("cross-user PlatformOAuthAccessToken create: expected privacy.Deny, got %v", err)
	}
	if _, err := client.PlatformOAuthRefreshToken.Create().SetID("ort1").SetToken("rtok1").SetClientID("cid1").SetSessionID("s1").SetUserID("user_2").SetExpiresAt(time.Now().UTC()).SetCreatedAt(time.Now().UTC()).SetScopes("[]").Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("cross-user PlatformOAuthRefreshToken create: expected privacy.Deny, got %v", err)
	}
	if _, err := client.PlatformOAuthConsent.Create().SetID("ocon1").SetClientID("cid1").SetUserID("user_2").SetScopes("[]").SetCreatedAt(time.Now().UTC()).SetUpdatedAt(time.Now().UTC()).Save(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("cross-user PlatformOAuthConsent create: expected privacy.Deny, got %v", err)
	}

	// 6. Immutable updates and non-retention AuditLog deletes denied EVEN for SystemViewer!
	if _, err := client.AuditLog.UpdateOneID("al_1").SetAction("tampered").Save(ctxSys); !errors.Is(err, privacy.Deny) {
		t.Fatalf("SystemViewer AuditLog update: expected privacy.Deny, got %v", err)
	}
	if _, err := client.AuditLog.Delete().Exec(ctxSys); !errors.Is(err, privacy.Deny) {
		t.Fatalf("SystemViewer AuditLog delete without retention: expected privacy.Deny, got %v", err)
	}
	if _, err := client.ReleaseEvidence.UpdateOneID("re_1").Save(ctxSys); !errors.Is(err, privacy.Deny) {
		t.Fatalf("SystemViewer ReleaseEvidence update: expected privacy.Deny, got %v", err)
	}

	if drv.calls != 0 {
		t.Fatalf("expected 0 SQL driver calls for all denied operations, got %d", drv.calls)
	}
}

// TestPlatformPrivacyAdversarial_LivePostgres executes end-to-end adversarial
// multi-tenant & per-user isolation proofs against real PostgreSQL when
// PUBLISHING_TEST_DATABASE_URL is set.
func TestPlatformPrivacyAdversarial_LivePostgres(t *testing.T) {
	databaseURL := os.Getenv("PUBLISHING_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}

	baseCtx := context.Background()
	db, err := database.Open(baseCtx, databaseURL)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var dbName string
	if err := db.SQL.QueryRowContext(baseCtx, `SELECT current_database()`).Scan(&dbName); err != nil || !strings.Contains(dbName, "test") {
		t.Fatalf("refusing non-test database %q: %v", dbName, err)
	}

	sysCtx := tenantctx.WithSystemViewer(baseCtx, tenantctx.SystemViewer{
		Reason: "test:privacy-adversarial-seed",
		Source: "test",
	})

	id := cuid.New()
	orgA, orgB := "priv_org_a_"+id, "priv_org_b_"+id
	user1, user2 := "priv_u1_"+id, "priv_u2_"+id
	sess1, sess2 := "priv_s1_"+id, "priv_s2_"+id
	mem1, mem2 := "priv_m1_"+id, "priv_m2_"+id

	// Seed two organizations and two users.
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO "user" (id,name,email,"emailVerified","createdAt","updatedAt") VALUES ($1,'User One',$2,true,now(),now())`, []any{user1, "priv-u1-" + id + "@example.test"}},
		{`INSERT INTO "user" (id,name,email,"emailVerified","createdAt","updatedAt") VALUES ($1,'User Two',$2,true,now(),now())`, []any{user2, "priv-u2-" + id + "@example.test"}},
		{`INSERT INTO organization (id,name,slug,"createdAt") VALUES ($1,'Org A',$2,now())`, []any{orgA, "priv-orga-" + id}},
		{`INSERT INTO organization (id,name,slug,"createdAt") VALUES ($1,'Org B',$2,now())`, []any{orgB, "priv-orgb-" + id}},
		{`INSERT INTO session (id,"expiresAt",token,"createdAt","updatedAt","userId","activeOrganizationId") VALUES ($1,now()+interval '1 hour',$2,now(),now(),$3,$4)`, []any{sess1, "priv_tok1_" + id, user1, orgA}},
		{`INSERT INTO session (id,"expiresAt",token,"createdAt","updatedAt","userId","activeOrganizationId") VALUES ($1,now()+interval '1 hour',$2,now(),now(),$3,$4)`, []any{sess2, "priv_tok2_" + id, user2, orgA}},
		{`INSERT INTO member (id,"organizationId","userId",role,"createdAt") VALUES ($1,$2,$3,'owner',now())`, []any{mem1, orgA, user1}},
		{`INSERT INTO member (id,"organizationId","userId",role,"createdAt") VALUES ($1,$2,$3,'member',now())`, []any{mem2, orgA, user2}},
	} {
		if _, err := db.SQL.ExecContext(baseCtx, stmt.q, stmt.args...); err != nil {
			t.Fatalf("seed fixture: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM "oauthAccessToken" WHERE "userId" IN ($1,$2)`, user1, user2)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM "oauthRefreshToken" WHERE "userId" IN ($1,$2)`, user1, user2)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM "oauthConsent" WHERE "userId" IN ($1,$2)`, user1, user2)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM "oauthClient" WHERE id = $1`, "priv_oc_"+id)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM doc_sync_item WHERE organization_id IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM doc_sync_binding WHERE organization_id IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM doc_source_connection WHERE organization_id IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM voice_audio_run WHERE "organizationId" IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM voice_transcript_revision WHERE "organizationId" IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM voice_note WHERE "organizationId" IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM assistant_thread WHERE "organizationId" IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM apikey WHERE "referenceId" IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM campaign WHERE "organizationId" IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM workspace_settings WHERE "organizationId" IN ($1,$2)`, orgA, orgB)
		if tx, err := db.SQL.BeginTx(baseCtx, nil); err == nil {
			_, _ = tx.ExecContext(baseCtx, `SET LOCAL shots.audit_retention = 'on'`)
			_, _ = tx.ExecContext(baseCtx, `DELETE FROM audit_log WHERE "organizationId" IN ($1,$2)`, orgA, orgB)
			_ = tx.Commit()
		}
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM organization WHERE id IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM "user" WHERE id IN ($1,$2)`, user1, user2)
	})

	c := db.Client
	now := time.Now().UTC()

	// Seed OrgA and OrgB records via SystemViewer.
	campA := c.Campaign.Create().SetID("priv_camp_a_" + id).SetOrganizationID(orgA).SetName("Camp A").SetObjective("Obj A").SaveX(sysCtx)
	campB := c.Campaign.Create().SetID("priv_camp_b_" + id).SetOrganizationID(orgB).SetName("Camp B").SetObjective("Obj B").SaveX(sysCtx)

	wsA := c.WorkspaceSettings.Create().SetID(orgA).SetLocale("en").SaveX(sysCtx)
	wsB := c.WorkspaceSettings.Create().SetID(orgB).SetLocale("fr").SaveX(sysCtx)

	keyA := c.Apikey.Create().SetID("priv_key_a_" + id).SetReferenceID(orgA).SetKey("hash_a_" + id).SetCreatedAt(now).SetUpdatedAt(now).SaveX(sysCtx)
	keyB := c.Apikey.Create().SetID("priv_key_b_" + id).SetReferenceID(orgB).SetKey("hash_b_" + id).SetCreatedAt(now).SetUpdatedAt(now).SaveX(sysCtx)

	// Seed CASA Tier 2 per-user private rows in OrgA for User1 and User2.
	noteU1 := c.VoiceNote.Create().SetID("priv_vn1_" + id).SetOrganizationID(orgA).SetOwnerUserID(user1).SetClientNoteID("cn1_" + id).SetTitle("U1 Private Note").SetRecordedAt(now).SetRecordedTimeZone("UTC").SaveX(sysCtx)
	noteU2 := c.VoiceNote.Create().SetID("priv_vn2_" + id).SetOrganizationID(orgA).SetOwnerUserID(user2).SetClientNoteID("cn2_" + id).SetTitle("U2 Private Note").SetRecordedAt(now).SetRecordedTimeZone("UTC").SaveX(sysCtx)

	revU1 := c.VoiceTranscriptRevision.Create().SetID("priv_vr1_" + id).SetOrganizationID(orgA).SetNoteID(noteU1.ID).SetClientRevisionID("cr1_" + id).SetOrigin(voicetranscriptrevision.OriginOnDevice).SetText("u1 transcript").SetCreatedByUserID(user1).SaveX(sysCtx)
	revU2 := c.VoiceTranscriptRevision.Create().SetID("priv_vr2_" + id).SetOrganizationID(orgA).SetNoteID(noteU2.ID).SetClientRevisionID("cr2_" + id).SetOrigin(voicetranscriptrevision.OriginOnDevice).SetText("u2 secret transcript").SetCreatedByUserID(user2).SaveX(sysCtx)

	runU1 := c.VoiceAudioRun.Create().SetID("priv_var1_" + id).SetOrganizationID(orgA).SetNoteID(noteU1.ID).SetRunIndex(0).SetStartOffsetMs(0).SetContentType("audio/mp4").SetBytes(1024).SetSha256(strings.Repeat("a", 64)).SetObjectKey("voice/priv1_" + id + ".m4a").SaveX(sysCtx)
	runU2 := c.VoiceAudioRun.Create().SetID("priv_var2_" + id).SetOrganizationID(orgA).SetNoteID(noteU2.ID).SetRunIndex(0).SetStartOffsetMs(0).SetContentType("audio/mp4").SetBytes(2048).SetSha256(strings.Repeat("b", 64)).SetObjectKey("voice/priv2_" + id + ".m4a").SaveX(sysCtx)

	oauthClient := c.PlatformOAuthClient.Create().SetID("priv_oc_" + id).SetClientID("priv_cid_" + id).SetClientSecret("super-secret-" + id).SetRedirectUris(`["https://example.test/cb"]`).SaveX(sysCtx)
	consentU1 := c.PlatformOAuthConsent.Create().SetID("priv_ocon1_" + id).SetClientID(oauthClient.ClientID).SetUserID(user1).SetScopes(`["founder-hub"]`).SetCreatedAt(now).SetUpdatedAt(now).SaveX(sysCtx)
	consentU2 := c.PlatformOAuthConsent.Create().SetID("priv_ocon2_" + id).SetClientID(oauthClient.ClientID).SetUserID(user2).SetScopes(`["founder-hub"]`).SetCreatedAt(now).SetUpdatedAt(now).SaveX(sysCtx)
	refreshU1 := c.PlatformOAuthRefreshToken.Create().SetID("priv_ort1_" + id).SetToken("priv_rt1_" + id).SetClientID(oauthClient.ClientID).SetSessionID(sess1).SetUserID(user1).SetExpiresAt(now.Add(time.Hour)).SetCreatedAt(now).SetScopes(`["offline_access"]`).SaveX(sysCtx)
	refreshU2 := c.PlatformOAuthRefreshToken.Create().SetID("priv_ort2_" + id).SetToken("priv_rt2_" + id).SetClientID(oauthClient.ClientID).SetSessionID(sess2).SetUserID(user2).SetExpiresAt(now.Add(time.Hour)).SetCreatedAt(now).SetScopes(`["offline_access"]`).SaveX(sysCtx)
	accessU1 := c.PlatformOAuthAccessToken.Create().SetID("priv_oat1_" + id).SetToken("priv_at1_" + id).SetClientID(oauthClient.ClientID).SetSessionID(sess1).SetUserID(user1).SetExpiresAt(now.Add(time.Hour)).SetCreatedAt(now).SetScopes(`["founder-hub"]`).SaveX(sysCtx)
	accessU2 := c.PlatformOAuthAccessToken.Create().SetID("priv_oat2_" + id).SetToken("priv_at2_" + id).SetClientID(oauthClient.ClientID).SetSessionID(sess2).SetUserID(user2).SetExpiresAt(now.Add(time.Hour)).SetCreatedAt(now).SetScopes(`["founder-hub"]`).SaveX(sysCtx)

	connU1 := c.DocSourceConnection.Create().SetID("priv_dc1_" + id).SetOrganizationID(orgA).SetOwnerUserID(user1).SetMemberID(mem1).SetProvider(docsourceconnection.ProviderNOTION).SetExternalAccountID("ext1_" + id).SetExternalEmailOrWorkspace("u1@ws").SetDisplayName("U1 Notion").SetEncryptedCredentials("sealed1").SaveX(sysCtx)
	connU2 := c.DocSourceConnection.Create().SetID("priv_dc2_" + id).SetOrganizationID(orgA).SetOwnerUserID(user2).SetMemberID(mem2).SetProvider(docsourceconnection.ProviderNOTION).SetExternalAccountID("ext2_" + id).SetExternalEmailOrWorkspace("u2@ws").SetDisplayName("U2 Notion").SetEncryptedCredentials("sealed2").SaveX(sysCtx)
	bindU1 := c.DocSyncBinding.Create().SetID("priv_db1_" + id).SetOrganizationID(orgA).SetOwnerUserID(user1).SetConnectionID(connU1.ID).SetProvider(docsyncbinding.ProviderNOTION).SetExternalContainerID("root1_" + id).SetContainerKind(docsyncbinding.ContainerKindNOTION_DATABASE).SetDanteFolderID("fld1_" + id).SaveX(sysCtx)
	bindU2 := c.DocSyncBinding.Create().SetID("priv_db2_" + id).SetOrganizationID(orgA).SetOwnerUserID(user2).SetConnectionID(connU2.ID).SetProvider(docsyncbinding.ProviderNOTION).SetExternalContainerID("root2_" + id).SetContainerKind(docsyncbinding.ContainerKindNOTION_DATABASE).SetDanteFolderID("fld2_" + id).SaveX(sysCtx)
	itemU1 := c.DocSyncItem.Create().SetID("priv_di1_" + id).SetOrganizationID(orgA).SetOwnerUserID(user1).SetBindingID(bindU1.ID).SetConnectionID(connU1.ID).SetProvider(docsyncitem.ProviderNOTION).SetExternalItemID("doc1_" + id).SetDanteScriptID("scr1_" + id).SetDanteFolderID("fld1_" + id).SetTitle("U1 Doc").SaveX(sysCtx)
	itemU2 := c.DocSyncItem.Create().SetID("priv_di2_" + id).SetOrganizationID(orgA).SetOwnerUserID(user2).SetBindingID(bindU2.ID).SetConnectionID(connU2.ID).SetProvider(docsyncitem.ProviderNOTION).SetExternalItemID("doc2_" + id).SetDanteScriptID("scr2_" + id).SetDanteFolderID("fld2_" + id).SetTitle("U2 Secret Doc").SaveX(sysCtx)

	threadU1 := c.AssistantThread.Create().SetID("priv_at1_" + id).SetOrganizationID(orgA).SetUserID(user1).SetTitle("U1 Thread").SetEntries(json.RawMessage("[]")).SaveX(sysCtx)
	threadU2 := c.AssistantThread.Create().SetID("priv_at2_" + id).SetOrganizationID(orgA).SetUserID(user2).SetTitle("U2 Secret Thread").SetEntries(json.RawMessage("[]")).SaveX(sysCtx)

	auditA := c.AuditLog.Create().SetID("priv_al_" + id).SetOrganizationID(orgA).SetRequestID("req_" + id).SetActorType(auditlog.ActorTypeUSER).SetAction("test.action").SetOutcome(auditlog.OutcomeSUCCEEDED).SetEntityType("campaign").SetEntityID(campA.ID).SetSearchText("test").SaveX(sysCtx)

	viewerOrgAUser1 := tenantctx.WithTenantViewer(baseCtx, tenantctx.TenantViewer{
		OrganizationID: orgA,
		UserID:         user1,
		SessionID:      sess1,
		ActorKind:      tenantctx.ActorKindSession,
	})
	viewerOrgAAPIKey := tenantctx.WithTenantViewer(baseCtx, tenantctx.TenantViewer{
		OrganizationID: orgA,
		KeyID:          keyA.ID,
		ActorKind:      tenantctx.ActorKindAPIKey,
	})
	viewerOrgBAPIKey := tenantctx.WithTenantViewer(baseCtx, tenantctx.TenantViewer{
		OrganizationID: orgB,
		KeyID:          keyB.ID,
		ActorKind:      tenantctx.ActorKindAPIKey,
	})
	emptySysCtx := tenantctx.WithSystemViewer(baseCtx, tenantctx.SystemViewer{Reason: ""})

	// --- Assertion 1: Missing viewer & empty SystemViewer reason fail closed ---
	if _, err := c.Campaign.Query().Where(campaign.IDIn(campA.ID, campB.ID)).All(baseCtx); !errors.Is(err, privacy.Deny) {
		t.Fatalf("missing viewer Campaign.Query: expected privacy.Deny, got %v", err)
	}
	if _, err := c.Campaign.Query().Where(campaign.IDIn(campA.ID, campB.ID)).All(emptySysCtx); !errors.Is(err, privacy.Deny) {
		t.Fatalf("empty-reason SystemViewer Campaign.Query: expected privacy.Deny, got %v", err)
	}

	// --- Assertion 2: Cross-org isolation on standard, singleton, and Apikey tables ---
	camps, err := c.Campaign.Query().Where(campaign.IDIn(campA.ID, campB.ID)).All(viewerOrgAUser1)
	if err != nil {
		t.Fatalf("OrgA Campaign.Query failed: %v", err)
	}
	if len(camps) != 1 || camps[0].ID != campA.ID {
		t.Fatalf("OrgA Campaign.Query leaked cross-org rows: %+v", camps)
	}
	if _, err := c.Campaign.Get(viewerOrgAUser1, campB.ID); !ent.IsNotFound(err) {
		t.Fatalf("OrgA Campaign.Get(OrgB): expected NotFound, got %v", err)
	}
	if _, err := c.Campaign.UpdateOneID(campB.ID).SetName("Hacked").Save(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("OrgA Campaign.UpdateOneID(OrgB): expected NotFound, got %v", err)
	}
	if err := c.Campaign.DeleteOneID(campB.ID).Exec(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("OrgA Campaign.DeleteOneID(OrgB): expected NotFound, got %v", err)
	}
	// Verify OrgB row persisted completely unchanged!
	stillB := c.Campaign.GetX(sysCtx, campB.ID)
	if stillB.Name != "Camp B" {
		t.Fatalf("OrgB Campaign was mutated! got name=%q", stillB.Name)
	}

	// Cross-org create blocked!
	if _, err := c.Campaign.Create().SetID("priv_bad_" + id).SetOrganizationID(orgB).SetName("Injected").SetObjective("O").Save(viewerOrgAUser1); err == nil || (!errors.Is(err, privacy.Deny) && !errors.Is(err, hooks.ErrTenantBoundary)) {
		t.Fatalf("OrgA creating OrgB Campaign: expected Deny/ErrTenantBoundary, got %v", err)
	}

	// Singleton table (WorkspaceSettings)
	wss, err := c.WorkspaceSettings.Query().Where(workspacesettings.IDIn(wsA.ID, wsB.ID)).All(viewerOrgAUser1)
	if err != nil || len(wss) != 1 || wss[0].ID != orgA {
		t.Fatalf("OrgA WorkspaceSettings query leaked: rows=%+v err=%v", wss, err)
	}
	if _, err := c.WorkspaceSettings.UpdateOneID(wsB.ID).SetLocale("de").Save(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("OrgA WorkspaceSettings.UpdateOneID(OrgB): expected NotFound, got %v", err)
	}

	// Apikey table (referenceId)
	keys, err := c.Apikey.Query().Where(apikey.IDIn(keyA.ID, keyB.ID)).All(viewerOrgAUser1)
	if err != nil || len(keys) != 1 || keys[0].ID != keyA.ID {
		t.Fatalf("OrgA Apikey query leaked: rows=%+v err=%v", keys, err)
	}
	if err := c.Apikey.DeleteOneID(keyB.ID).Exec(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("OrgA Apikey.DeleteOneID(OrgB): expected NotFound, got %v", err)
	}

	// --- Assertion 3: API key blocked on CASA Tier 2 per-user private schemas ---
	if _, err := c.VoiceNote.Query().Where(voicenote.ID(noteU1.ID)).All(viewerOrgAAPIKey); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key VoiceNote query: expected privacy.Deny, got %v", err)
	}
	if _, err := c.VoiceAudioRun.Query().Where(voiceaudiorun.ID(runU1.ID)).All(viewerOrgAAPIKey); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key VoiceAudioRun query: expected privacy.Deny, got %v", err)
	}
	if _, err := c.DocSyncItem.Query().Where(docsyncitem.ID(itemU1.ID)).All(viewerOrgAAPIKey); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key DocSyncItem query: expected privacy.Deny, got %v", err)
	}
	if _, err := c.AssistantThread.Query().Where(assistantthread.ID(threadU1.ID)).All(viewerOrgAAPIKey); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key AssistantThread query: expected privacy.Deny, got %v", err)
	}

	// --- Assertion 4: Same-org cross-user isolation on CASA Tier 2 schemas ---
	notes, err := c.VoiceNote.Query().Where(voicenote.IDIn(noteU1.ID, noteU2.ID)).All(viewerOrgAUser1)
	if err != nil || len(notes) != 1 || notes[0].ID != noteU1.ID {
		t.Fatalf("User1 VoiceNote query leaked User2 note: rows=%+v err=%v", notes, err)
	}
	if _, err := c.VoiceNote.UpdateOneID(noteU2.ID).SetTitle("Hijacked").Save(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("User1 updating User2 VoiceNote: expected NotFound, got %v", err)
	}
	if c.VoiceNote.GetX(sysCtx, noteU2.ID).Title != "U2 Private Note" {
		t.Fatalf("User2 VoiceNote was mutated!")
	}

	// VoiceAudioRun enforces per-user owner isolation via parent note edge!
	runs, err := c.VoiceAudioRun.Query().Where(voiceaudiorun.IDIn(runU1.ID, runU2.ID)).All(viewerOrgAUser1)
	if err != nil || len(runs) != 1 || runs[0].ID != runU1.ID {
		t.Fatalf("User1 VoiceAudioRun query leaked User2 audio run: rows=%+v err=%v", runs, err)
	}
	if _, err := c.VoiceAudioRun.Get(viewerOrgAUser1, runU2.ID); !ent.IsNotFound(err) {
		t.Fatalf("User1 VoiceAudioRun.Get(User2): expected NotFound, got %v", err)
	}
	if _, err := c.VoiceAudioRun.UpdateOneID(runU2.ID).SetStatus(voiceaudiorun.StatusFailed).Save(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("User1 updating User2 VoiceAudioRun: expected NotFound, got %v", err)
	}
	if err := c.VoiceAudioRun.DeleteOneID(runU2.ID).Exec(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("User1 deleting User2 VoiceAudioRun: expected NotFound, got %v", err)
	}
	if c.VoiceAudioRun.GetX(sysCtx, runU2.ID).Status != voiceaudiorun.StatusPending {
		t.Fatalf("User2 VoiceAudioRun was mutated!")
	}

	revs, err := c.VoiceTranscriptRevision.Query().Where(voicetranscriptrevision.IDIn(revU1.ID, revU2.ID)).All(viewerOrgAUser1)
	if err != nil || len(revs) != 1 || revs[0].ID != revU1.ID {
		t.Fatalf("User1 VoiceTranscriptRevision leaked User2 rev: rows=%+v err=%v", revs, err)
	}

	items, err := c.DocSyncItem.Query().Where(docsyncitem.IDIn(itemU1.ID, itemU2.ID)).All(viewerOrgAUser1)
	if err != nil || len(items) != 1 || items[0].ID != itemU1.ID {
		t.Fatalf("User1 DocSyncItem leaked User2 item: rows=%+v err=%v", items, err)
	}
	if _, err := c.DocSyncItem.UpdateOneID(itemU2.ID).SetTitle("Hijacked").Save(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("User1 updating User2 DocSyncItem: expected NotFound, got %v", err)
	}

	threads, err := c.AssistantThread.Query().Where(assistantthread.IDIn(threadU1.ID, threadU2.ID)).All(viewerOrgAUser1)
	if err != nil || len(threads) != 1 || threads[0].ID != threadU1.ID {
		t.Fatalf("User1 AssistantThread leaked User2 thread: rows=%+v err=%v", threads, err)
	}
	if err := c.AssistantThread.DeleteOneID(threadU2.ID).Exec(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("User1 deleting User2 AssistantThread: expected NotFound, got %v", err)
	}

	// --- Assertion 4b: Hardened OAuth tokens/consent (UserScopedPolicy) & client (SystemOnlyPolicy) ---
	// Cross-org API key (Org B) and same-org API key (Org A) are denied on ALL OAuth tables.
	for _, apiViewer := range []context.Context{viewerOrgAAPIKey, viewerOrgBAPIKey} {
		if _, err := c.PlatformOAuthAccessToken.Query().Where(platformoauthaccesstoken.ID(accessU1.ID)).All(apiViewer); !errors.Is(err, privacy.Deny) {
			t.Fatalf("API key PlatformOAuthAccessToken query: expected privacy.Deny, got %v", err)
		}
		if _, err := c.PlatformOAuthRefreshToken.Query().Where(platformoauthrefreshtoken.ID(refreshU1.ID)).All(apiViewer); !errors.Is(err, privacy.Deny) {
			t.Fatalf("API key PlatformOAuthRefreshToken query: expected privacy.Deny, got %v", err)
		}
		if _, err := c.PlatformOAuthConsent.Query().Where(platformoauthconsent.ID(consentU1.ID)).All(apiViewer); !errors.Is(err, privacy.Deny) {
			t.Fatalf("API key PlatformOAuthConsent query: expected privacy.Deny, got %v", err)
		}
		if _, err := c.PlatformOAuthClient.Query().Where(platformoauthclient.ID(oauthClient.ID)).All(apiViewer); !errors.Is(err, privacy.Deny) {
			t.Fatalf("API key PlatformOAuthClient query: expected privacy.Deny, got %v", err)
		}
		if err := c.PlatformOAuthAccessToken.DeleteOneID(accessU1.ID).Exec(apiViewer); !errors.Is(err, privacy.Deny) {
			t.Fatalf("API key PlatformOAuthAccessToken delete: expected privacy.Deny, got %v", err)
		}
	}
	// Human session User1 cannot read or mutate PlatformOAuthClient (SystemOnlyPolicy).
	if _, err := c.PlatformOAuthClient.Query().Where(platformoauthclient.ID(oauthClient.ID)).All(viewerOrgAUser1); !errors.Is(err, privacy.Deny) {
		t.Fatalf("session User1 PlatformOAuthClient query: expected privacy.Deny, got %v", err)
	}
	if _, err := c.PlatformOAuthClient.UpdateOneID(oauthClient.ID).SetDisabled(true).Save(viewerOrgAUser1); !errors.Is(err, privacy.Deny) {
		t.Fatalf("session User1 PlatformOAuthClient update: expected privacy.Deny, got %v", err)
	}
	// SystemViewer CAN read PlatformOAuthClient.
	if gotClient, err := c.PlatformOAuthClient.Get(sysCtx, oauthClient.ID); err != nil || gotClient.ClientID != oauthClient.ClientID {
		t.Fatalf("SystemViewer PlatformOAuthClient.Get failed: got=%+v err=%v", gotClient, err)
	}
	// Human session User1 sees ONLY their own OAuth tokens/consent and cannot mutate User2's rows.
	gotAccess, err := c.PlatformOAuthAccessToken.Query().Where(platformoauthaccesstoken.IDIn(accessU1.ID, accessU2.ID)).All(viewerOrgAUser1)
	if err != nil || len(gotAccess) != 1 || gotAccess[0].ID != accessU1.ID {
		t.Fatalf("User1 PlatformOAuthAccessToken leaked User2 token: rows=%+v err=%v", gotAccess, err)
	}
	if err := c.PlatformOAuthAccessToken.DeleteOneID(accessU2.ID).Exec(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("User1 deleting User2 PlatformOAuthAccessToken: expected NotFound, got %v", err)
	}
	gotRefresh, err := c.PlatformOAuthRefreshToken.Query().Where(platformoauthrefreshtoken.IDIn(refreshU1.ID, refreshU2.ID)).All(viewerOrgAUser1)
	if err != nil || len(gotRefresh) != 1 || gotRefresh[0].ID != refreshU1.ID {
		t.Fatalf("User1 PlatformOAuthRefreshToken leaked User2 token: rows=%+v err=%v", gotRefresh, err)
	}
	if _, err := c.PlatformOAuthRefreshToken.UpdateOneID(refreshU2.ID).SetRevoked(now).Save(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("User1 revoking User2 PlatformOAuthRefreshToken: expected NotFound, got %v", err)
	}
	if c.PlatformOAuthRefreshToken.GetX(sysCtx, refreshU2.ID).Revoked != nil {
		t.Fatalf("User2 PlatformOAuthRefreshToken was mutated!")
	}
	gotConsents, err := c.PlatformOAuthConsent.Query().Where(platformoauthconsent.IDIn(consentU1.ID, consentU2.ID)).All(viewerOrgAUser1)
	if err != nil || len(gotConsents) != 1 || gotConsents[0].ID != consentU1.ID {
		t.Fatalf("User1 PlatformOAuthConsent leaked User2 consent: rows=%+v err=%v", gotConsents, err)
	}
	if err := c.PlatformOAuthConsent.DeleteOneID(consentU2.ID).Exec(viewerOrgAUser1); !ent.IsNotFound(err) {
		t.Fatalf("User1 deleting User2 PlatformOAuthConsent: expected NotFound, got %v", err)
	}

	// --- Assertion 5: SystemViewer allowed across orgs, immutable AuditLog still protected ---
	allBoth, err := c.Campaign.Query().Where(campaign.IDIn(campA.ID, campB.ID)).All(sysCtx)
	if err != nil || len(allBoth) != 2 {
		t.Fatalf("SystemViewer Campaign query across orgs: expected 2 rows, got %d err=%v", len(allBoth), err)
	}
	if _, err := c.AuditLog.UpdateOneID(auditA.ID).SetAction("tampered").Save(sysCtx); err == nil {
		t.Fatalf("SystemViewer AuditLog update should be denied")
	}
	if err := c.AuditLog.DeleteOneID(auditA.ID).Exec(sysCtx); err == nil {
		t.Fatalf("SystemViewer AuditLog delete without retention should be denied")
	}
}

// TestPlatformPrivacyMultiWorkspaceAndZeroWorkspace_LivePostgres proves that
// RequestAccountDeletion, CancelAccountDeletion, and RevokeAllSessions work
// across multiple workspaces (recording audit entries in every org the user
// belongs to) AND for zero-workspace users (OrganizationID == "").
func TestPlatformPrivacyMultiWorkspaceAndZeroWorkspace_LivePostgres(t *testing.T) {
	databaseURL := os.Getenv("PUBLISHING_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}

	baseCtx := context.Background()
	db, err := database.Open(baseCtx, databaseURL)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var dbName string
	if err := db.SQL.QueryRowContext(baseCtx, `SELECT current_database()`).Scan(&dbName); err != nil || !strings.Contains(dbName, "test") {
		t.Fatalf("refusing non-test database %q: %v", dbName, err)
	}

	sysCtx := tenantctx.WithSystemViewer(baseCtx, tenantctx.SystemViewer{
		Reason: "test:multi-zero-workspace-seed",
		Source: "test",
	})
	id := cuid.New()
	orgA, orgB := "mw_org_a_"+id, "mw_org_b_"+id
	multiUser, zeroUser := "mw_multi_"+id, "mw_zero_"+id
	multiSess, zeroSess := "mw_msess_"+id, "mw_zsess_"+id
	multiEmail, zeroEmail := "mw-multi-"+id+"@example.test", "mw-zero-"+id+"@example.test"

	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO "user" (id,name,email,"emailVerified","createdAt","updatedAt") VALUES ($1,'Multi User',$2,true,now(),now())`, []any{multiUser, multiEmail}},
		{`INSERT INTO "user" (id,name,email,"emailVerified","createdAt","updatedAt") VALUES ($1,'Zero User',$2,true,now(),now())`, []any{zeroUser, zeroEmail}},
		{`INSERT INTO organization (id,name,slug,"createdAt") VALUES ($1,'MW Org A',$2,now())`, []any{orgA, "mw-orga-" + id}},
		{`INSERT INTO organization (id,name,slug,"createdAt") VALUES ($1,'MW Org B',$2,now())`, []any{orgB, "mw-orgb-" + id}},
		{`INSERT INTO session (id,"expiresAt",token,"createdAt","updatedAt","userId","activeOrganizationId") VALUES ($1,now()+interval '1 hour',$2,now(),now(),$3,$4)`, []any{multiSess, "mw_mtok_" + id, multiUser, orgA}},
		{`INSERT INTO session (id,"expiresAt",token,"createdAt","updatedAt","userId") VALUES ($1,now()+interval '1 hour',$2,now(),now(),$3)`, []any{zeroSess, "mw_ztok_" + id, zeroUser}},
		{`INSERT INTO member (id,"organizationId","userId",role,"createdAt") VALUES ($1,$2,$3,'member',now())`, []any{"mw_ma_" + id, orgA, multiUser}},
		{`INSERT INTO member (id,"organizationId","userId",role,"createdAt") VALUES ($1,$2,$3,'member',now())`, []any{"mw_mb_" + id, orgB, multiUser}},
	} {
		if _, err := db.SQL.ExecContext(baseCtx, stmt.q, stmt.args...); err != nil {
			t.Fatalf("seed fixture: %v", err)
		}
	}
	t.Cleanup(func() {
		if tx, err := db.SQL.BeginTx(baseCtx, nil); err == nil {
			_, _ = tx.ExecContext(baseCtx, `SET LOCAL shots.audit_retention = 'on'`)
			_, _ = tx.ExecContext(baseCtx, `DELETE FROM audit_log WHERE "organizationId" IN ($1,$2)`, orgA, orgB)
			_ = tx.Commit()
		}
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM workspace_deletion WHERE "organizationId" IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM account_deletion_request WHERE "userId" IN ($1,$2)`, multiUser, zeroUser)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM organization WHERE id IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM "user" WHERE id IN ($1,$2)`, multiUser, zeroUser)
	})

	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"blockers":[]}`))
	}))
	t.Cleanup(hubSrv.Close)
	hubClient, err := hubclient.New(hubSrv.URL, strings.Repeat("t", 32), nil)
	if err != nil {
		t.Fatalf("create hub client: %v", err)
	}
	repo := NewConfiguration(db.Client).WithFounderHubClient(hubClient)
	multiActor := Actor{Kind: "session", OrganizationID: orgA, UserID: multiUser, SessionID: multiSess}
	zeroActor := Actor{Kind: "session", OrganizationID: "", UserID: zeroUser, SessionID: zeroSess}

	// 1. Multi-workspace user: RequestAccountDeletion + CancelAccountDeletion + RevokeAllSessions
	//    must succeed and write audit entries in BOTH orgA and orgB.
	if _, err := repo.RequestAccountDeletion(baseCtx, multiActor, multiEmail); err != nil {
		t.Fatalf("multi-workspace RequestAccountDeletion: %v", err)
	}
	if _, err := repo.CancelAccountDeletion(baseCtx, multiActor); err != nil {
		t.Fatalf("multi-workspace CancelAccountDeletion: %v", err)
	}
	res, err := repo.RevokeAllSessions(baseCtx, multiActor)
	if err != nil {
		t.Fatalf("multi-workspace RevokeAllSessions: %v", err)
	}
	if res.RevokedSessions != 1 {
		t.Fatalf("expected 1 revoked session for multi-workspace user, got %+v", res)
	}
	for _, action := range []string{"product.account_deletion_requested", "product.account_deletion_cancelled", "product.sessions_revoked_all"} {
		for _, orgID := range []string{orgA, orgB} {
			count, err := db.Client.AuditLog.Query().Where(
				auditlog.OrganizationID(orgID),
				auditlog.Action(action),
			).Count(sysCtx)
			if err != nil || count < 1 {
				t.Fatalf("expected audit log %q in org %s, got count=%d err=%v", action, orgID, count, err)
			}
		}
	}

	// 2. Zero-workspace user (OrganizationID == ""): RequestAccountDeletion + CancelAccountDeletion + RevokeAllSessions
	//    must succeed cleanly without tenant policy errors.
	if _, err := repo.RequestAccountDeletion(baseCtx, zeroActor, zeroEmail); err != nil {
		t.Fatalf("zero-workspace RequestAccountDeletion: %v", err)
	}
	if _, err := repo.CancelAccountDeletion(baseCtx, zeroActor); err != nil {
		t.Fatalf("zero-workspace CancelAccountDeletion: %v", err)
	}
	zeroRes, err := repo.RevokeAllSessions(baseCtx, zeroActor)
	if err != nil {
		t.Fatalf("zero-workspace RevokeAllSessions: %v", err)
	}
	if zeroRes.RevokedSessions != 1 {
		t.Fatalf("expected 1 revoked session for zero-workspace user, got %+v", zeroRes)
	}

	// 3. CancelDeletion called via session-only middleware (actor.OrganizationID == "")
	//    must resolve ActiveOrganizationID from the session and re-scope the TenantViewer.
	restoreSess := "sess_restore_" + orgA
	if _, err := db.SQL.ExecContext(baseCtx,
		`INSERT INTO session (id, "expiresAt", token, "createdAt", "updatedAt", "userId", "activeOrganizationId")
		 VALUES ($1, now() + interval '1 hour', $1, now(), now(), $2, $3)`,
		restoreSess, multiUser, orgA); err != nil {
		t.Fatalf("seed restore session: %v", err)
	}
	if _, err := db.SQL.ExecContext(baseCtx,
		`INSERT INTO workspace_deletion (id, "organizationId", "requestedByUserId", status, "scheduledFor", "createdAt", "updatedAt")
		 VALUES ($1, $2, $3, 'PENDING', now() + interval '14 days', now(), now())`,
		"wd_"+orgA, orgA, multiUser); err != nil {
		t.Fatalf("seed workspace_deletion: %v", err)
	}
	cancelledDeletion, err := repo.CancelDeletion(baseCtx, Actor{Kind: "session", UserID: multiUser, SessionID: restoreSess})
	if err != nil {
		t.Fatalf("CancelDeletion with empty actor.OrganizationID failed: %v", err)
	}
	if cancelledDeletion.OrganizationID != orgA || cancelledDeletion.Status != "CANCELLED" {
		t.Fatalf("unexpected cancelled workspace deletion: %+v", cancelledDeletion)
	}
}
