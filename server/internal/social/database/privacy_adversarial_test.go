package database_test

import (
	"context"
	stdsql "database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/privacy"
	socialdatabase "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/dbtest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/integration"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/subscription"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/tags"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/user"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/userorganization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

type recordedStmt struct {
	query string
	args  []any
}

type noopRows struct{}

func (noopRows) Close() error                               { return nil }
func (noopRows) ColumnTypes() ([]*stdsql.ColumnType, error) { return nil, nil }
func (noopRows) Columns() ([]string, error)                 { return nil, nil }
func (noopRows) Err() error                                 { return nil }
func (noopRows) Next() bool                                 { return false }
func (noopRows) NextResultSet() bool                        { return false }
func (noopRows) Scan(...any) error                          { return nil }

type recordingDriver struct {
	queries []recordedStmt
	execs   []recordedStmt
}

func (d *recordingDriver) Dialect() string                        { return dialect.Postgres }
func (d *recordingDriver) Close() error                           { return nil }
func (d *recordingDriver) Tx(context.Context) (dialect.Tx, error) { return nil, nil }

type mockResult int64

func (r mockResult) LastInsertId() (int64, error) { return 0, nil }
func (r mockResult) RowsAffected() (int64, error) { return int64(r), nil }

func (d *recordingDriver) Exec(_ context.Context, query string, args, v any) error {
	a, _ := args.([]any)
	d.execs = append(d.execs, recordedStmt{query: query, args: append([]any(nil), a...)})
	if res, ok := v.(*stdsql.Result); ok {
		*res = mockResult(0)
	}
	return nil
}

func (d *recordingDriver) Query(_ context.Context, query string, args, v any) error {
	a, _ := args.([]any)
	d.queries = append(d.queries, recordedStmt{query: query, args: append([]any(nil), a...)})
	if target, ok := v.(*entsql.Rows); ok {
		target.ColumnScanner = noopRows{}
	}
	return nil
}

func (d *recordingDriver) reset() {
	d.queries = nil
	d.execs = nil
}

func assertPrivacyDeny(t *testing.T, err error, label string) {
	t.Helper()
	if !errors.Is(err, privacy.Deny) {
		t.Fatalf("%s: expected privacy.Deny, got %v", label, err)
	}
}

func tenantViewerCtx(platformOrg, socialOrg string) context.Context {
	return tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID:       platformOrg,
		SocialOrganizationID: socialOrg,
		UserID:               "user-adv-1",
		ActorKind:            tenantctx.ActorKindSession,
	})
}

func TestSocialPrivacyAdversarial_All41SchemasDenyMissingViewer(t *testing.T) {
	t.Parallel()
	drv := &recordingDriver{}
	// WithoutDefaultMiddleware ensures the schema Policy() alone enforces fail-closed denial.
	client := socialdatabase.NewClient(drv, socialdatabase.WithoutDefaultMiddleware())
	ctx := context.Background()

	checks := []struct {
		name string
		run  func() error
	}{
		{"Announcement", func() error { _, err := client.Announcement.Query().All(ctx); return err }},
		{"AutoPost", func() error { _, err := client.AutoPost.Query().All(ctx); return err }},
		{"Clipping", func() error { _, err := client.Clipping.Query().All(ctx); return err }},
		{"ClippingClip", func() error { _, err := client.ClippingClip.Query().All(ctx); return err }},
		{"Comments", func() error { _, err := client.Comments.Query().All(ctx); return err }},
		{"Credits", func() error { _, err := client.Credits.Query().All(ctx); return err }},
		{"Customer", func() error { _, err := client.Customer.Query().All(ctx); return err }},
		{"Errors", func() error { _, err := client.Errors.Query().All(ctx); return err }},
		{"ExisingPlugData", func() error { _, err := client.ExisingPlugData.Query().All(ctx); return err }},
		{"GitHub", func() error { _, err := client.GitHub.Query().All(ctx); return err }},
		{"Integration", func() error { _, err := client.Integration.Query().All(ctx); return err }},
		{"IntegrationsWebhooks", func() error { _, err := client.IntegrationsWebhooks.Query().All(ctx); return err }},
		{"ItemUser", func() error { _, err := client.ItemUser.Query().All(ctx); return err }},
		{"Media", func() error { _, err := client.Media.Query().All(ctx); return err }},
		{"Messages", func() error { _, err := client.Messages.Query().All(ctx); return err }},
		{"MessagesGroup", func() error { _, err := client.MessagesGroup.Query().All(ctx); return err }},
		{"Notifications", func() error { _, err := client.Notifications.Query().All(ctx); return err }},
		{"OAuthApp", func() error { _, err := client.OAuthApp.Query().All(ctx); return err }},
		{"OAuthAuthorization", func() error { _, err := client.OAuthAuthorization.Query().All(ctx); return err }},
		{"OAuthSelfHostedAuthorization", func() error { _, err := client.OAuthSelfHostedAuthorization.Query().All(ctx); return err }},
		{"OrderItems", func() error { _, err := client.OrderItems.Query().All(ctx); return err }},
		{"Orders", func() error { _, err := client.Orders.Query().All(ctx); return err }},
		{"Organization", func() error { _, err := client.Organization.Query().All(ctx); return err }},
		{"PayoutProblems", func() error { _, err := client.PayoutProblems.Query().All(ctx); return err }},
		{"Plugs", func() error { _, err := client.Plugs.Query().All(ctx); return err }},
		{"PopularPosts", func() error { _, err := client.PopularPosts.Query().All(ctx); return err }},
		{"Post", func() error { _, err := client.Post.Query().All(ctx); return err }},
		{"Sets", func() error { _, err := client.Sets.Query().All(ctx); return err }},
		{"Signatures", func() error { _, err := client.Signatures.Query().All(ctx); return err }},
		{"SocialMediaAgency", func() error { _, err := client.SocialMediaAgency.Query().All(ctx); return err }},
		{"Star", func() error { _, err := client.Star.Query().All(ctx); return err }},
		{"Subscription", func() error { _, err := client.Subscription.Query().All(ctx); return err }},
		{"Tags", func() error { _, err := client.Tags.Query().All(ctx); return err }},
		{"TagsPosts", func() error { _, err := client.TagsPosts.Query().All(ctx); return err }},
		{"ThirdParty", func() error { _, err := client.ThirdParty.Query().All(ctx); return err }},
		{"Trending", func() error { _, err := client.Trending.Query().All(ctx); return err }},
		{"TrendingLog", func() error { _, err := client.TrendingLog.Query().All(ctx); return err }},
		{"UsedCodes", func() error { _, err := client.UsedCodes.Query().All(ctx); return err }},
		{"User", func() error { _, err := client.User.Query().All(ctx); return err }},
		{"UserOrganization", func() error { _, err := client.UserOrganization.Query().All(ctx); return err }},
		{"Webhooks", func() error { _, err := client.Webhooks.Query().All(ctx); return err }},
	}
	if len(checks) != 41 {
		t.Fatalf("expected 41 social schemas, got %d", len(checks))
	}
	for _, tc := range checks {
		assertPrivacyDeny(t, tc.run(), "missing viewer on "+tc.name)
	}
	if len(drv.queries) != 0 || len(drv.execs) != 0 {
		t.Fatalf("missing viewer must fail closed before SQL; queries=%d execs=%d", len(drv.queries), len(drv.execs))
	}
}

func TestSocialPrivacyAdversarial_MissingSocialOrgAndSystemReasonFailClosed(t *testing.T) {
	t.Setenv("PLATFORM_SOCIAL_ENCRYPTION_KEY", "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	drv := &recordingDriver{}
	client := socialdatabase.NewClient(drv, socialdatabase.WithoutDefaultMiddleware())

	// TenantViewer with platform OrganizationID populated but SocialOrganizationID empty MUST fail closed.
	emptySocialCtx := tenantViewerCtx("platform-org-123", "")
	assertPrivacyDeny(t, func() error { _, err := client.Integration.Query().All(emptySocialCtx); return err }(), "empty socialOrg query Integration")
	assertPrivacyDeny(t, func() error { _, err := client.Tags.Query().All(emptySocialCtx); return err }(), "empty socialOrg query Tags")
	assertPrivacyDeny(t, func() error { _, err := client.Organization.Query().All(emptySocialCtx); return err }(), "empty socialOrg query Organization")
	assertPrivacyDeny(t, func() error { _, err := client.ExisingPlugData.Query().All(emptySocialCtx); return err }(), "empty socialOrg query ExisingPlugData")
	assertPrivacyDeny(t, func() error {
		_, err := client.Integration.Create().
			SetOrganizationID("platform-org-123").
			SetInternalID("ext-1").SetName("X").SetProviderIdentifier("x").SetType("social").SetToken("tok").
			Save(emptySocialCtx)
		return err
	}(), "empty socialOrg create Integration")
	assertPrivacyDeny(t, func() error {
		_, err := client.Tags.Create().SetName("t").SetColor("#fff").SetOrgID("platform-org-123").Save(emptySocialCtx)
		return err
	}(), "empty socialOrg create Tags")

	// SystemViewer with empty or whitespace Reason MUST fail closed.
	for _, badReason := range []string{"", "   ", "\t\n"} {
		badSysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: badReason})
		assertPrivacyDeny(t, func() error { _, err := client.Integration.Query().All(badSysCtx); return err }(), "empty-reason SystemViewer query")
		assertPrivacyDeny(t, func() error { _, err := client.Announcement.Query().All(badSysCtx); return err }(), "empty-reason SystemViewer global query")
		assertPrivacyDeny(t, func() error {
			_, err := client.Organization.Create().SetName("Acme").Save(badSysCtx)
			return err
		}(), "empty-reason SystemViewer create")
	}

	if len(drv.queries) != 0 || len(drv.execs) != 0 {
		t.Fatalf("denied calls must never reach SQL driver: queries=%d execs=%d", len(drv.queries), len(drv.execs))
	}

	// Valid SystemViewer with non-empty Reason IS allowed.
	validSysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{
		Reason: "social:credential-backfill",
		Source: "adversarial_test",
	})
	if _, err := client.Integration.Query().All(validSysCtx); err != nil {
		t.Fatalf("valid SystemViewer query Integration failed: %v", err)
	}
	if _, err := client.Announcement.Query().All(validSysCtx); err != nil {
		t.Fatalf("valid SystemViewer query Announcement failed: %v", err)
	}
	if len(drv.queries) != 2 {
		t.Fatalf("expected 2 allowed system queries, got %d", len(drv.queries))
	}
}

func TestSocialPrivacyAdversarial_CrossOrgMutationsAndZeroExtraRoundTrips(t *testing.T) {
	t.Setenv("PLATFORM_SOCIAL_ENCRYPTION_KEY", "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	drv := &recordingDriver{}
	// WithoutDefaultMiddleware proves the schema Policy() itself rejects cross-org writes
	// and injects EntQL predicates with zero extra DB round-trips.
	client := socialdatabase.NewClient(drv, socialdatabase.WithoutDefaultMiddleware())

	ctxA := tenantViewerCtx("platform-org-A", "social-org-A")

	// 1. Cross-org creates denied across organization_id, org_id, Organization, MessagesGroup, child/join, and system-only schemas.
	assertPrivacyDeny(t, func() error {
		_, err := client.Integration.Create().
			SetOrganizationID("social-org-B").
			SetInternalID("ext-b").SetName("B").SetProviderIdentifier("x").SetType("social").SetToken("tok").
			Save(ctxA)
		return err
	}(), "cross-org create Integration")

	assertPrivacyDeny(t, func() error {
		_, err := client.Tags.Create().SetName("b-tag").SetColor("#000").SetOrgID("social-org-B").Save(ctxA)
		return err
	}(), "cross-org create Tags (org_id)")

	assertPrivacyDeny(t, func() error {
		_, err := client.Customer.Create().SetName("Cust B").SetOrgID("social-org-B").Save(ctxA)
		return err
	}(), "cross-org create Customer (org_id)")

	assertPrivacyDeny(t, func() error {
		_, err := client.OAuthApp.Create().
			SetName("GlobalApp").SetRedirectURL("https://app.example.com/cb").SetClientID("cid").
			Save(ctxA)
		return err
	}(), "tenant create OAuthApp without organizationId")

	assertPrivacyDeny(t, func() error {
		_, err := client.Organization.Create().SetID("social-org-B").SetName("Org B").Save(ctxA)
		return err
	}(), "cross-org create Organization")

	assertPrivacyDeny(t, func() error {
		_, err := client.ExisingPlugData.Create().SetIntegrationID("int-b").SetMethodName("m").SetPlugValue("v").Save(ctxA)
		return err
	}(), "tenant create child ExisingPlugData without SystemViewer")

	assertPrivacyDeny(t, func() error {
		_, err := client.TagsPosts.Create().SetPostID("p-b").SetTagID("t-b").Save(ctxA)
		return err
	}(), "tenant create join TagsPosts without SystemViewer")

	assertPrivacyDeny(t, func() error {
		_, err := client.Announcement.Query().All(ctxA)
		return err
	}(), "tenant query SystemOnly Announcement")

	assertPrivacyDeny(t, func() error {
		_, err := client.User.Create().SetEmail("x@y.z").SetProviderName(user.ProviderNameLOCAL).SetTimezone(0).Save(ctxA)
		return err
	}(), "tenant create User")

	assertPrivacyDeny(t, func() error {
		return client.Integration.UpdateOneID("int-1").SetOrganizationID("social-org-B").Exec(ctxA)
	}(), "cross-org update reassignment Integration")

	assertPrivacyDeny(t, func() error {
		return client.OAuthApp.UpdateOneID("app-1").ClearOrganizationID().Exec(ctxA)
	}(), "clear organizationId on OAuthApp")

	if len(drv.queries) != 0 || len(drv.execs) != 0 {
		t.Fatalf("denied adversarial mutations must not touch SQL: queries=%d execs=%d", len(drv.queries), len(drv.execs))
	}

	// 2. Allowed scoped queries execute in exactly 1 SQL round-trip and inject SocialOrganizationID (never platform OrganizationID).
	scopedQueries := []struct {
		name      string
		wantToken string
		run       func() error
	}{
		{"Integration", `"organizationId"`, func() error { _, err := client.Integration.Query().All(ctxA); return err }},
		{"Tags", `"orgId"`, func() error { _, err := client.Tags.Query().All(ctxA); return err }},
		{"Organization", `"id"`, func() error { _, err := client.Organization.Query().All(ctxA); return err }},
		{"ExisingPlugData", `"organizationId"`, func() error { _, err := client.ExisingPlugData.Query().All(ctxA); return err }},
		{"TagsPosts", `"orgId"`, func() error { _, err := client.TagsPosts.Query().All(ctxA); return err }},
		{"User", `"organizationId"`, func() error { _, err := client.User.Query().All(ctxA); return err }},
	}
	for _, tc := range scopedQueries {
		drv.reset()
		if err := tc.run(); err != nil {
			t.Fatalf("scoped query %s failed: %v", tc.name, err)
		}
		if len(drv.queries) != 1 {
			t.Fatalf("%s executed %d queries, want exactly 1 (zero extra round-trips)", tc.name, len(drv.queries))
		}
		sqlText := drv.queries[0].query
		if !strings.Contains(sqlText, tc.wantToken) {
			t.Fatalf("%s SQL missing %s predicate: %s", tc.name, tc.wantToken, sqlText)
		}
		foundSocialA := false
		for _, arg := range drv.queries[0].args {
			if s, ok := arg.(string); ok {
				if s == "platform-org-A" {
					t.Fatalf("%s SQL leaked platform OrganizationID instead of SocialOrganizationID", tc.name)
				}
				if s == "social-org-A" {
					foundSocialA = true
				}
			}
		}
		if !foundSocialA {
			t.Fatalf("%s SQL args missing social-org-A: %v", tc.name, drv.queries[0].args)
		}
	}

	// 3. Scoped delete injects tenant WHERE filter into SQL.
	drv.reset()
	if _, err := client.Tags.Delete().Where(tags.ID("tag-b")).Exec(ctxA); err != nil {
		t.Fatalf("scoped delete Tags failed: %v", err)
	}
	if len(drv.execs) != 1 || !strings.Contains(drv.execs[0].query, `"orgId"`) {
		t.Fatalf("expected orgId predicate in Tags DELETE SQL, got: %+v", drv.execs)
	}
}

func TestSocialPrivacyAdversarial_PostgresEndToEnd(t *testing.T) {
	client := dbtest.Open(t)
	sysCtx := dbtest.SystemContext("test:privacy-adversarial-pg")

	// Seed two isolated social organizations via SystemViewer.
	orgA := client.Organization.Create().SetName("Social Org A").SaveX(sysCtx)
	orgB := client.Organization.Create().SetName("Social Org B").SaveX(sysCtx)

	userA := client.User.Create().SetEmail("a@example.com").SetProviderName(user.ProviderNameLOCAL).SetTimezone(0).SaveX(sysCtx)
	userB := client.User.Create().SetEmail("b@example.com").SetProviderName(user.ProviderNameLOCAL).SetTimezone(0).SaveX(sysCtx)
	client.UserOrganization.Create().SetOrganization(orgA).SetUser(userA).SetRole(userorganization.RoleSUPERADMIN).SaveX(sysCtx)
	client.UserOrganization.Create().SetOrganization(orgB).SetUser(userB).SetRole(userorganization.RoleSUPERADMIN).SaveX(sysCtx)

	intA := client.Integration.Create().SetOrganization(orgA).SetInternalID("int-a").SetName("Int A").
		SetProviderIdentifier("x").SetType("social").SetToken("tok-a").SaveX(sysCtx)
	intB := client.Integration.Create().SetOrganization(orgB).SetInternalID("int-b").SetName("Int B").
		SetProviderIdentifier("x").SetType("social").SetToken("tok-b").SaveX(sysCtx)

	tagA := client.Tags.Create().SetName("Tag A").SetColor("#111").SetOrgID(orgA.ID).SaveX(sysCtx)
	tagB := client.Tags.Create().SetName("Tag B").SetColor("#222").SetOrgID(orgB.ID).SaveX(sysCtx)

	custA := client.Customer.Create().SetName("Customer A").SetOrgID(orgA.ID).SaveX(sysCtx)
	custB := client.Customer.Create().SetName("Customer B").SetOrgID(orgB.ID).SaveX(sysCtx)

	postA := client.Post.Create().SetOrganization(orgA).SetIntegration(intA).SetContent("Post A").SetGroup("g-a").
		SetPublishDate(time.Now().UTC()).SaveX(sysCtx)
	postB := client.Post.Create().SetOrganization(orgB).SetIntegration(intB).SetContent("Post B").SetGroup("g-b").
		SetPublishDate(time.Now().UTC()).SaveX(sysCtx)

	plugDataA := client.ExisingPlugData.Create().SetIntegrationID(intA.ID).SetMethodName("repost").SetPlugValue("v-a").SaveX(sysCtx)
	plugDataB := client.ExisingPlugData.Create().SetIntegrationID(intB.ID).SetMethodName("repost").SetPlugValue("v-b").SaveX(sysCtx)

	client.TagsPosts.Create().SetPostID(postA.ID).SetTagID(tagA.ID).SaveX(sysCtx)
	client.TagsPosts.Create().SetPostID(postB.ID).SetTagID(tagB.ID).SaveX(sysCtx)

	client.Announcement.Create().SetTitle("Global").SetDescription("System-only").SaveX(sysCtx)

	// TenantViewer for OrgA (note platform OrganizationID intentionally differs from SocialOrganizationID!).
	ctxA := tenantViewerCtx("platform-org-A", orgA.ID)

	// 1. Missing viewer and empty SocialOrganizationID fail closed on real Postgres.
	assertPrivacyDeny(t, func() error { _, err := client.Integration.Query().All(context.Background()); return err }(), "pg missing viewer")
	assertPrivacyDeny(t, func() error {
		_, err := client.Integration.Query().All(tenantViewerCtx("platform-org-A", ""))
		return err
	}(), "pg empty social org")
	assertPrivacyDeny(t, func() error {
		_, err := client.Integration.Query().All(tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: ""}))
		return err
	}(), "pg empty system reason")

	// 2. Queries for OrgA return strictly OrgA rows across organization_id, org_id, Organization, parent-edge, join, and User.
	ints, err := client.Integration.Query().All(ctxA)
	if err != nil || len(ints) != 1 || ints[0].ID != intA.ID {
		t.Fatalf("Integration isolation failed: got %+v err=%v", ints, err)
	}
	if _, err := client.Integration.Get(ctxA, intB.ID); !ent.IsNotFound(err) {
		t.Fatalf("OrgA Get(OrgB Integration) expected NotFound, got %v", err)
	}

	gotTags, err := client.Tags.Query().All(ctxA)
	if err != nil || len(gotTags) != 1 || gotTags[0].ID != tagA.ID {
		t.Fatalf("Tags (org_id) isolation failed: got %+v err=%v", gotTags, err)
	}
	if _, err := client.Tags.Get(ctxA, tagB.ID); !ent.IsNotFound(err) {
		t.Fatalf("OrgA Get(OrgB Tag) expected NotFound, got %v", err)
	}

	gotCusts, err := client.Customer.Query().All(ctxA)
	if err != nil || len(gotCusts) != 1 || gotCusts[0].ID != custA.ID {
		t.Fatalf("Customer (org_id) isolation failed: got %+v err=%v", gotCusts, err)
	}

	gotOrgs, err := client.Organization.Query().All(ctxA)
	if err != nil || len(gotOrgs) != 1 || gotOrgs[0].ID != orgA.ID {
		t.Fatalf("Organization isolation failed: got %+v err=%v", gotOrgs, err)
	}

	gotPlugData, err := client.ExisingPlugData.Query().All(ctxA)
	if err != nil || len(gotPlugData) != 1 || gotPlugData[0].ID != plugDataA.ID || gotPlugData[0].ID == plugDataB.ID {
		t.Fatalf("ExisingPlugData parent-edge isolation failed: got %+v err=%v", gotPlugData, err)
	}

	gotTagsPosts, err := client.TagsPosts.Query().All(ctxA)
	if err != nil || len(gotTagsPosts) != 1 || gotTagsPosts[0].PostID != postA.ID || gotTagsPosts[0].TagID != tagA.ID {
		t.Fatalf("TagsPosts multi-parent isolation failed: got %+v err=%v", gotTagsPosts, err)
	}

	gotUsers, err := client.User.Query().All(ctxA)
	if err != nil || len(gotUsers) != 1 || gotUsers[0].ID != userA.ID {
		t.Fatalf("User org-membership isolation failed: got %+v err=%v", gotUsers, err)
	}

	assertPrivacyDeny(t, func() error { _, err := client.Announcement.Query().All(ctxA); return err }(), "OrgA query Announcement")

	// 3. Cross-org updates & deletes by OrgA cannot mutate OrgB rows (organization_id and org_id).
	if err := client.Integration.UpdateOneID(intB.ID).SetName("Hacked").Exec(ctxA); !ent.IsNotFound(err) {
		t.Fatalf("OrgA UpdateOneID(OrgB Integration) expected NotFound, got %v", err)
	}
	if n, err := client.Integration.Update().Where(integration.ID(intB.ID)).SetName("Hacked").Save(ctxA); err != nil || n != 0 {
		t.Fatalf("OrgA bulk Update(OrgB Integration) expected 0 rows, got n=%d err=%v", n, err)
	}
	if err := client.Integration.DeleteOneID(intB.ID).Exec(ctxA); !ent.IsNotFound(err) {
		t.Fatalf("OrgA DeleteOneID(OrgB Integration) expected NotFound, got %v", err)
	}
	if err := client.Tags.UpdateOneID(tagB.ID).SetName("Hacked").Exec(ctxA); !ent.IsNotFound(err) {
		t.Fatalf("OrgA UpdateOneID(OrgB Tag) expected NotFound, got %v", err)
	}
	if err := client.Tags.DeleteOneID(tagB.ID).Exec(ctxA); !ent.IsNotFound(err) {
		t.Fatalf("OrgA DeleteOneID(OrgB Tag) expected NotFound, got %v", err)
	}
	if err := client.Customer.DeleteOneID(custB.ID).Exec(ctxA); !ent.IsNotFound(err) {
		t.Fatalf("OrgA DeleteOneID(OrgB Customer) expected NotFound, got %v", err)
	}

	// Verify OrgB rows remain completely intact via SystemViewer.
	if got := client.Integration.GetX(sysCtx, intB.ID); got.Name != "Int B" || got.DeletedAt != nil {
		t.Fatalf("OrgB Integration was mutated: %+v", got)
	}
	if got := client.Tags.GetX(sysCtx, tagB.ID); got.Name != "Tag B" || got.DeletedAt != nil {
		t.Fatalf("OrgB Tag was mutated: %+v", got)
	}
	if got := client.Customer.GetX(sysCtx, custB.ID); got.Name != "Customer B" || got.DeletedAt != nil {
		t.Fatalf("OrgB Customer was mutated: %+v", got)
	}

	// 4. Cross-org creates by OrgA fail closed with privacy.Deny (or tenant hook).
	if _, err := client.Integration.Create().SetOrganizationID(orgB.ID).SetInternalID("evil").
		SetName("Evil").SetProviderIdentifier("x").SetType("social").SetToken("tok").Save(ctxA); err == nil {
		t.Fatal("OrgA created Integration for OrgB")
	}
	if _, err := client.Tags.Create().SetName("Evil").SetColor("#f00").SetOrgID(orgB.ID).Save(ctxA); err == nil {
		t.Fatal("OrgA created Tag for OrgB")
	}

	// 5. Soft-delete consistency for both TenantViewer and SystemViewer (Wave 2 #24 fix).
	subA := client.Subscription.Create().SetOrganization(orgA).SetSubscriptionTier(subscription.SubscriptionTierPRO).
		SetPeriod(subscription.PeriodMONTHLY).SetTotalChannels(5).SaveX(sysCtx)
	if err := client.Subscription.DeleteOneID(subA.ID).Exec(sysCtx); err != nil {
		t.Fatalf("SystemViewer soft-delete Subscription failed: %v", err)
	}
	if _, err := client.Subscription.Get(sysCtx, subA.ID); !ent.IsNotFound(err) {
		t.Fatalf("soft-deleted Subscription should be hidden from SystemViewer by default, got %v", err)
	}
	tombstone := client.Subscription.GetX(tenantctx.WithIncludeSoftDeleted(sysCtx), subA.ID)
	if tombstone.DeletedAt == nil {
		t.Fatal("expected SystemViewer delete on Subscription to set deletedAt (soft-delete)")
	}
	if err := client.Subscription.DeleteOneID(subA.ID).Exec(tenantctx.WithSkipSoftDelete(sysCtx)); err != nil {
		t.Fatalf("SystemViewer hard-delete Subscription with WithSkipSoftDelete failed: %v", err)
	}
	if _, err := client.Subscription.Get(tenantctx.WithIncludeSoftDeleted(sysCtx), subA.ID); !ent.IsNotFound(err) {
		t.Fatalf("expected hard-deleted Subscription to be gone even with WithIncludeSoftDeleted, got %v", err)
	}

	// Same soft-delete consistency on Integration with TenantViewer.
	if err := client.Integration.DeleteOneID(intA.ID).Exec(ctxA); err != nil {
		t.Fatalf("TenantViewer soft-delete Integration failed: %v", err)
	}
	if _, err := client.Integration.Get(ctxA, intA.ID); !ent.IsNotFound(err) {
		t.Fatalf("soft-deleted Integration should be hidden from TenantViewer by default, got %v", err)
	}
	if got := client.Integration.GetX(tenantctx.WithIncludeSoftDeleted(ctxA), intA.ID); got.DeletedAt == nil {
		t.Fatal("expected TenantViewer soft-delete to stamp deletedAt")
	}
}
