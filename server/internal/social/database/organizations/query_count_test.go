package organizations

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	socialdatabase "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/dbtest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/dtos/settings"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/subscription"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/user"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/userorganization"
)

type sqlRecorder struct {
	mu      sync.Mutex
	queries []string
}

func (r *sqlRecorder) Log(args ...any) {
	msg := fmt.Sprint(args...)
	if !strings.Contains(msg, "query=") {
		return
	}
	r.mu.Lock()
	r.queries = append(r.queries, msg)
	r.mu.Unlock()
}

func (r *sqlRecorder) Reset() {
	r.mu.Lock()
	r.queries = nil
	r.mu.Unlock()
}

func (r *sqlRecorder) Snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.queries))
	copy(out, r.queries)
	return out
}

func openRecorded(t *testing.T) (*ent.Client, *sqlRecorder) {
	t.Helper()
	rec := &sqlRecorder{}
	client := dbtest.OpenWithOptions(t,
		socialdatabase.WithDebug(),
		socialdatabase.WithEntOptions(ent.Log(rec.Log)),
	)
	return client, rec
}

func TestGetAccountOverviewAggregatesInSQL(t *testing.T) {
	client, rec := openRecorded(t)
	ctx := dbtest.SystemContext("test:org-overview-sql")
	repo := NewRepository(client)

	t1 := time.Now().Add(-3 * time.Hour).Truncate(time.Millisecond)
	t2 := time.Now().Add(-1 * time.Hour).Truncate(time.Millisecond)
	owner := client.User.Create().SetEmail("owner@acme.io").SetProviderName(user.ProviderNameLOCAL).
		SetTimezone(0).SetActivated(true).SetLastOnline(t1).SetPassword("secret-hash").SaveX(ctx)
	member := client.User.Create().SetEmail("member@acme.io").SetProviderName(user.ProviderNameLOCAL).
		SetTimezone(0).SetActivated(false).SetLastOnline(t2).SetPassword("secret-hash-2").SaveX(ctx)
	org := client.Organization.Create().SetName("Acme").SaveX(ctx)
	client.Subscription.Create().SetOrganization(org).SetSubscriptionTier(subscription.SubscriptionTierPRO).
		SetPeriod(subscription.PeriodMONTHLY).SetTotalChannels(20).ExecX(ctx)
	client.UserOrganization.Create().SetOrganization(org).SetUser(owner).SetRole(userorganization.RoleSUPERADMIN).
		SetCreatedAt(t1).ExecX(ctx)
	client.UserOrganization.Create().SetOrganization(org).SetUser(member).SetRole(userorganization.RoleUSER).
		SetDisabled(true).SetCreatedAt(t2).ExecX(ctx)

	rec.Reset()
	overview, err := repo.GetAccountOverview(ctx, org.ID)
	if err != nil {
		t.Fatal(err)
	}
	queries := rec.Snapshot()
	// 1 Organization SELECT + 1 Subscription SELECT + 1 SQL aggregate + 1 Owner LIMIT 1 = 4 queries.
	if len(queries) != 4 {
		t.Fatalf("expected 4 SQL statements for GetAccountOverview, got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}
	for _, q := range queries {
		if strings.Contains(q, `"password"`) || strings.Contains(q, `"apiKey"`) {
			t.Fatalf("GetAccountOverview over-fetched sensitive columns: %s", q)
		}
	}
	if overview.Users.Total != 2 || overview.Users.Activated != 1 || overview.Users.Disabled != 1 ||
		overview.Users.LastOnlineMax == nil || !overview.Users.LastOnlineMax.Time.Equal(t2) {
		t.Fatalf("unexpected overview users: %+v", overview.Users)
	}
	if overview.Owner == nil || overview.Owner.ID != owner.ID || overview.Owner.Email != "owner@acme.io" {
		t.Fatalf("unexpected overview owner: %+v", overview.Owner)
	}

	// Empty org skips owner query completely (3 queries: org + subscription + aggregate).
	emptyOrg := client.Organization.Create().SetName("Empty").SaveX(ctx)
	rec.Reset()
	emptyOverview, err := repo.GetAccountOverview(ctx, emptyOrg.ID)
	if err != nil || emptyOverview.Users.Total != 0 || emptyOverview.Owner != nil || emptyOverview.Users.LastOnlineMax != nil {
		t.Fatalf("unexpected empty overview: %+v %v", emptyOverview, err)
	}
	if queries := rec.Snapshot(); len(queries) != 3 {
		t.Fatalf("expected 3 SQL statements for empty org overview, got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}
}

func TestAddAndDeleteTeamMemberDirectMembershipSQL(t *testing.T) {
	t.Setenv("STRIPE_PUBLISHABLE_KEY", "pk")
	client, rec := openRecorded(t)
	ctx := dbtest.SystemContext("test:org-member-sql")
	repo := NewRepository(client)
	service := NewService(repo, &fakeNotifier{})

	owner := newUser(t, client, "owner@acme.io")
	invitee := newUser(t, client, "invitee@acme.io")
	// Put invitee into 3 other orgs to ensure we never scan all their orgs/subscriptions.
	for i := range 3 {
		other := newOrg(t, client, fmt.Sprintf("Other-%d", i), invitee, userorganization.RoleUSER)
		client.Subscription.Create().SetOrganization(other).SetSubscriptionTier(subscription.SubscriptionTierPRO).
			SetPeriod(subscription.PeriodMONTHLY).SetTotalChannels(10).ExecX(ctx)
	}

	org := newOrg(t, client, "Acme", owner, userorganization.RoleSUPERADMIN)
	client.Subscription.Create().SetOrganization(org).SetSubscriptionTier(subscription.SubscriptionTierTEAM).
		SetPeriod(subscription.PeriodMONTHLY).SetTotalChannels(10).ExecX(ctx)
	loaded, err := repo.GetOrgByIDWithSubscription(ctx, org.ID)
	if err != nil {
		t.Fatal(err)
	}

	// AddTeamMemberByEmail when already a member: 1 GetUsersByEmail + 1 IsUserInOrg EXISTS = 2 queries (not 4+ with Subscription join).
	if _, err := service.AddTeamMemberByEmail(ctx, loaded, &settings.AdminAddTeamMemberDto{Email: ptr("invitee@acme.io"), Role: ptr("ADMIN")}); err != nil {
		t.Fatal(err)
	}
	rec.Reset()
	if _, err := service.AddTeamMemberByEmail(ctx, loaded, &settings.AdminAddTeamMemberDto{Email: ptr("invitee@acme.io"), Role: ptr("USER")}); !isHTTP(err, "User is already a member of this organization") {
		t.Fatalf("expected already-member error, got %v", err)
	}
	addQueries := rec.Snapshot()
	if len(addQueries) != 2 {
		t.Fatalf("expected 2 SQL statements for already-member check, got %d:\n%s", len(addQueries), strings.Join(addQueries, "\n"))
	}
	for _, q := range addQueries {
		if strings.Contains(q, `"Subscription"`) {
			t.Fatalf("AddTeamMemberByEmail unexpectedly queried Subscription: %s", q)
		}
	}

	// DeleteTeamMember: 1 GetUserOrgMember + 1 DELETE = 2 queries (down from 5 queries via GetOrgsByUserID + DeleteTeamMember).
	ownerView, err := repo.GetOrgsByUserID(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	rec.Reset()
	deleted, err := service.DeleteTeamMember(ctx, ownerView[0], invitee.ID)
	if err != nil || deleted.UserID != invitee.ID {
		t.Fatalf("DeleteTeamMember: %+v %v", deleted, err)
	}
	delQueries := rec.Snapshot()
	if len(delQueries) != 2 {
		t.Fatalf("expected 2 SQL statements for DeleteTeamMember, got %d:\n%s", len(delQueries), strings.Join(delQueries, "\n"))
	}
	for _, q := range delQueries {
		if strings.Contains(q, `"Subscription"`) {
			t.Fatalf("DeleteTeamMember unexpectedly queried Subscription: %s", q)
		}
	}
}

func TestGetImpersonateUserBoundedAndProjected(t *testing.T) {
	client, rec := openRecorded(t)
	ctx := dbtest.SystemContext("test:org-impersonate-sql")
	repo := NewRepository(client)

	u := client.User.Create().SetEmail("alice@acme.io").SetName("Alice").SetProviderName(user.ProviderNameLOCAL).
		SetTimezone(0).SetPassword("secret-hash").SaveX(ctx)
	org := client.Organization.Create().SetName("Acme").SetAPIKey("secret-api-key").SaveX(ctx)
	client.UserOrganization.Create().SetOrganization(org).SetUser(u).SetRole(userorganization.RoleSUPERADMIN).ExecX(ctx)

	rec.Reset()
	rows, err := repo.GetImpersonateUser(ctx, "alice")
	if err != nil || len(rows) != 1 || rows[0].User.Email != "alice@acme.io" {
		t.Fatalf("GetImpersonateUser: %+v %v", rows, err)
	}
	queries := rec.Snapshot()
	if len(queries) == 0 || !strings.Contains(queries[0], fmt.Sprintf("LIMIT %d", defaultImpersonateSearchLimit)) {
		t.Fatalf("expected bounded LIMIT %d, got:\n%s", defaultImpersonateSearchLimit, strings.Join(queries, "\n"))
	}
	for _, q := range queries {
		if strings.Contains(q, `"password"`) || strings.Contains(q, `"apiKey"`) {
			t.Fatalf("GetImpersonateUser over-fetched sensitive columns: %s", q)
		}
	}
}

func TestGetTeamAndGetAllUsersOrgsProjectedAndSingleRoot(t *testing.T) {
	client, rec := openRecorded(t)
	ctx := dbtest.SystemContext("test:org-team-sql")
	repo := NewRepository(client)

	owner := client.User.Create().SetEmail("owner@acme.io").SetProviderName(user.ProviderNameLOCAL).
		SetTimezone(0).SetPassword("secret-hash").SaveX(ctx)
	org := newOrg(t, client, "Acme", owner, userorganization.RoleSUPERADMIN)

	// Missing org returns nil in 1 query.
	rec.Reset()
	if missing, err := repo.GetTeam(ctx, "missing-org"); err != nil || missing != nil {
		t.Fatalf("missing team: %v %v", missing, err)
	}
	if queries := rec.Snapshot(); len(queries) != 1 {
		t.Fatalf("expected 1 query for missing org GetTeam, got %d", len(queries))
	}

	// Existing org projects only the 5 User columns (no password) and skips COUNT(*).
	rec.Reset()
	team, err := repo.GetTeam(ctx, org.ID)
	if err != nil || team == nil || len(team.Users) != 1 || team.Users[0].User.Email != "owner@acme.io" {
		t.Fatalf("GetTeam: %+v %v", team, err)
	}
	queries := rec.Snapshot()
	for _, q := range queries {
		if strings.Contains(q, `"password"`) || strings.Contains(strings.ToUpper(q), "COUNT(") {
			t.Fatalf("GetTeam ran redundant COUNT or over-fetched password: %s", q)
		}
	}

	// GetAllUsersOrgs returns empty non-nil slice when org exists with 0 members, and nil when org is missing.
	emptyOrg := client.Organization.Create().SetName("Empty").SaveX(ctx)
	if members, err := repo.GetAllUsersOrgs(ctx, emptyOrg.ID); err != nil || members == nil || len(members) != 0 {
		t.Fatalf("empty org GetAllUsersOrgs: %#v %v", members, err)
	}
	if missing, err := repo.GetAllUsersOrgs(ctx, "missing-org"); err != nil || missing != nil {
		t.Fatalf("missing org GetAllUsersOrgs: %#v %v", missing, err)
	}
}
