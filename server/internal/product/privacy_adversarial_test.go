package product

import (
	"context"
	stdsql "database/sql"
	sqldriver "database/sql/driver"
	"encoding/json"
	"errors"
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
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/voicenote"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/voicetranscriptrevision"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacesettings"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/hooks"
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

	// 4. API key cannot approve/reject Approval rows (human-only approval decision).
	if _, err := client.Approval.UpdateOneID("app_1").SetStatus(approval.StatusAPPROVED).Save(ctxAPIKeyA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("API key Approval APPROVED update: expected privacy.Deny, got %v", err)
	}

	// 5. SystemOnlyPolicy (PlatformOAuthJWK) denies TenantViewer.
	if _, err := client.PlatformOAuthJWK.Query().All(ctxOrgA); !errors.Is(err, privacy.Deny) {
		t.Fatalf("TenantViewer PlatformOAuthJWK query: expected privacy.Deny, got %v", err)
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
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM doc_sync_item WHERE organization_id IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM doc_sync_binding WHERE organization_id IN ($1,$2)`, orgA, orgB)
		_, _ = db.SQL.ExecContext(baseCtx, `DELETE FROM doc_source_connection WHERE organization_id IN ($1,$2)`, orgA, orgB)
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
