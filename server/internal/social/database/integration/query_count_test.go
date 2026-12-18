package integration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/credentialcipher"
	socialdatabase "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/dbtest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/hooks"
	plugsdto "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/dtos/plugs"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/integration"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/post"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/redis"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

type sqlRecorder struct {
	mu      sync.Mutex
	queries []string
}

func (r *sqlRecorder) Log(args ...any) {
	msg := fmt.Sprint(args...)
	// dialect.Debug logs driver.Query, driver.Exec, Tx(...).Query, Tx(...).Exec, Tx(...).Commit, etc.
	// Only record actual SQL statements (Query / Exec), ignoring Tx begin/commit/rollback lines.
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

func setupRecorded(t *testing.T, providerNames ...string) (*fixture, *sqlRecorder) {
	t.Helper()
	rec := &sqlRecorder{}
	client := dbtest.OpenWithOptions(t,
		socialdatabase.WithDebug(),
		socialdatabase.WithEntOptions(ent.Log(rec.Log)),
	)
	ctx := dbtest.SystemContext("test:integration-recorded")
	org := client.Organization.Create().SetName("RecordedOrg").SaveX(ctx)
	providers := map[string]*fakeProvider{}
	list := make([]integrations.Provider, 0, len(providerNames))
	for _, name := range providerNames {
		p := newFake(name)
		providers[name] = p
		list = append(list, p)
	}
	notifications := &fakeNotifications{}
	storage := &fakeUploader{}
	service := NewService(NewRepository(client, storage), nil, integrations.NewManager(list), notifications, nil, redis.NewMemory(), storage)
	return &fixture{
		client: client, service: service, org: org, ctx: ctx,
		providers: providers, notifications: notifications,
	}, rec
}

func TestDisableIntegrationsBatchedSQL(t *testing.T) {
	f, rec := setupRecorded(t, "x")
	for i := range 8 {
		f.connect(t, CreateOrUpdateIntegrationParams{
			Name: fmt.Sprintf("Ch-%d", i), InternalID: fmt.Sprintf("int-%d", i), Provider: "x", Token: "tok",
		})
	}

	// Zero or negative count must issue 0 SQL statements.
	rec.Reset()
	if err := f.service.DisableIntegrations(f.ctx, f.org.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := len(rec.Snapshot()); got != 0 {
		t.Fatalf("expected 0 SQL statements for totalChannels=0, got %d: %v", got, rec.Snapshot())
	}

	// Disabling 6 channels must issue exactly 2 SQL statements (1 SELECT IDs + 1 batch UPDATE), not 1 + 6.
	rec.Reset()
	if err := f.service.DisableIntegrations(f.ctx, f.org.ID, 6); err != nil {
		t.Fatal(err)
	}
	queries := rec.Snapshot()
	if len(queries) != 2 {
		t.Fatalf("expected 2 SQL statements for batched DisableIntegrations(6), got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}
	total, enabled, err := f.service.CountIntegrations(f.ctx, f.org.ID)
	if err != nil || total != 8 || enabled != 2 {
		t.Fatalf("after disable 6 of 8: total=%d enabled=%d err=%v", total, enabled, err)
	}
}

func TestDeleteIntegrationsForAccountAndForgetBatchedSQL(t *testing.T) {
	f, rec := setupRecorded(t, "threads")
	other := f.client.Organization.Create().SetName("Other").SaveX(f.ctx)
	for i := range 6 {
		refresh := fmt.Sprintf("refresh-%d", i)
		details := fmt.Sprintf(`{"url":"https://inst-%d.example"}`, i)
		f.client.Integration.Create().
			SetOrganizationID(f.org.ID).
			SetInternalID(fmt.Sprintf("acct-%d", i)).
			SetRootInternalID(fmt.Sprintf("root-%d", i)).
			SetName(fmt.Sprintf("User %d", i)).
			SetPicture("https://example.com/p.png").
			SetProfile(fmt.Sprintf("handle_%d", i)).
			SetProviderIdentifier("threads").
			SetType("social").
			SetToken(fmt.Sprintf("tok-%d", i)).
			SetRefreshToken(&refresh).
			SetCustomInstanceDetails(details).
			ExecX(f.ctx)
	}

	rec.Reset()
	if err := f.service.repo.DeleteIntegrationsForAccount(f.ctx, f.org.ID); err != nil {
		t.Fatal(err)
	}
	queries := rec.Snapshot()
	// 1 Post update + 1 Integration SELECT + 1 unnest UPDATE = 3 queries (down from 2 + 6 = 8).
	if len(queries) != 3 {
		t.Fatalf("expected 3 SQL statements for DeleteIntegrationsForAccount(6 rows), got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}
	// Verify tokens and refresh tokens remain sealed with credentialcipher on disk.
	rows, err := f.client.QueryContext(f.ctx, `SELECT token, "refreshToken", picture, "deletedAt" FROM "Integration" WHERE "organizationId" = $1`, f.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var tok string
		var ref, pic sql.NullString
		var del sql.NullTime
		if err := rows.Scan(&tok, &ref, &pic, &del); err != nil {
			t.Fatal(err)
		}
		count++
		if !credentialcipher.IsSealed(tok) || !ref.Valid || !credentialcipher.IsSealed(ref.String) {
			t.Fatalf("anonymized credentials were not sealed: tok=%q ref=%v", tok, ref)
		}
		if pic.Valid || !del.Valid {
			t.Fatalf("picture not cleared or deletedAt not set: pic=%v del=%v", pic, del)
		}
	}
	if count != 6 {
		t.Fatalf("expected 6 anonymized rows, got %d", count)
	}

	// ForgetProviderAccount across multiple organizations in 2 SQL statements (1 SELECT + 1 unnest UPDATE).
	for _, orgID := range []string{f.org.ID, other.ID} {
		refresh := "meta-ref"
		f.client.Integration.Create().
			SetOrganizationID(orgID).
			SetInternalID("meta-123").
			SetName("MetaUser").
			SetProviderIdentifier("threads").
			SetType("social").
			SetToken("meta-tok").
			SetRefreshToken(&refresh).
			ExecX(f.ctx)
	}
	rec.Reset()
	if err := f.service.ForgetProviderAccount(f.ctx, "threads", "meta-123"); err != nil {
		t.Fatal(err)
	}
	forgetQueries := rec.Snapshot()
	if len(forgetQueries) != 2 {
		t.Fatalf("expected 2 SQL statements for ForgetProviderAccount(2 orgs), got %d:\n%s", len(forgetQueries), strings.Join(forgetQueries, "\n"))
	}
}

func TestSaveRefreshLinkedAccountsBatchedSQL(t *testing.T) {
	f, rec := setupRecorded(t, "fake")
	f.providers["fake"].oneTimeToken = true
	root := f.connect(t, CreateOrUpdateIntegrationParams{
		Name: "Root", InternalID: "root", Provider: "fake", Token: "root-old", RefreshToken: "root-ref",
	})
	var unchanged []*ent.Integration
	for i := range 5 {
		refresh := fmt.Sprintf("child-ref-%d", i)
		child := f.client.Integration.Create().
			SetOrganizationID(f.org.ID).
			SetName(fmt.Sprintf("Child-%d", i)).
			SetType("social").
			SetProviderIdentifier("fake").
			SetInternalID(fmt.Sprintf("child-%d", i)).
			SetRootInternalID("root").
			SetToken("child-old").
			SetRefreshToken(&refresh).
			SaveX(f.ctx)
		unchanged = append(unchanged, child)
	}
	removed := unchanged[4]
	unchanged = unchanged[:4]

	snapshot, err := f.service.repo.prepareRefresh(f.ctx, root, true)
	if err != nil || len(snapshot.linked) != 5 {
		t.Fatalf("prepareRefresh: linked=%d err=%v", len(snapshot.linked), err)
	}
	// Mutate one sibling before saveRefresh to prove per-sibling guard still holds.
	f.client.Integration.UpdateOneID(removed.ID).SetDeletedAt(time.Now()).ExecX(f.ctx)

	rec.Reset()
	if err := f.service.repo.saveRefresh(f.ctx, snapshot, &integrations.AuthTokenDetails{
		AccessToken: "rotated-token",
		ExpiresIn:   3600,
	}); err != nil {
		t.Fatal(err)
	}
	queries := rec.Snapshot()
	// Expected inside saveRefresh tx:
	// 1. Organization FOR SHARE
	// 2. Root Integration FOR UPDATE
	// 3. Root Integration UPDATE
	// 4. Batch linked Integration FOR UPDATE (all 5 siblings in 1 query)
	// 5. Batch linked Integration UPDATE (all 4 valid siblings in 1 query)
	// Total = 5 SQL statements (down from 3 + 2*5 = 13).
	if len(queries) != 5 {
		t.Fatalf("expected 5 SQL statements for saveRefresh with 5 linked siblings, got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}
	for _, row := range unchanged {
		if got := f.client.Integration.GetX(f.ctx, row.ID); got.Token != "rotated-token" {
			t.Fatalf("sibling %s did not rotate: token=%q", row.ID, got.Token)
		}
	}
	if got := f.client.Integration.GetX(tenantctx.WithIncludeSoftDeleted(f.ctx), removed.ID); got.Token != "child-old" {
		t.Fatalf("removed sibling was overwritten: token=%q", got.Token)
	}
}

func TestChannelUpdateRetainsAuditIdentityAndRejectsWrongOrganization(t *testing.T) {
	f, _ := setupRecorded(t, "x")
	a := f.connect(t, CreateOrUpdateIntegrationParams{Name: "A", InternalID: "a", Provider: "x", Token: "t"})
	var events []hooks.SecurityAuditEvent
	f.client.Integration.Use(hooks.SecurityAuditHook(hooks.WithSecurityAuditSink(func(_ context.Context, event hooks.SecurityAuditEvent) {
		events = append(events, event)
	})))
	if err := f.service.repo.DisableChannel(f.ctx, f.org.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.service.repo.EnableChannel(f.ctx, "other-org", a.ID); !ent.IsNotFound(err) {
		t.Fatalf("wrong organization: %v", err)
	}
	if !f.client.Integration.GetX(f.ctx, a.ID).Disabled {
		t.Fatal("wrong organization enabled the channel")
	}
	if len(events) != 1 || events[0].EntityID != a.ID || events[0].Action != "integration.disable" {
		t.Fatalf("unexpected channel audit: %+v", events)
	}
}

func TestEnableChannelAndCountIntegrationsSQL(t *testing.T) {
	f, rec := setupRecorded(t, "x")
	a := f.connect(t, CreateOrUpdateIntegrationParams{Name: "A", InternalID: "a", Provider: "x", Token: "t"})
	f.connect(t, CreateOrUpdateIntegrationParams{Name: "B", InternalID: "b", Provider: "x", Token: "t"})
	if err := f.service.DisableChannel(f.ctx, f.org.ID, a.ID); err != nil {
		t.Fatal(err)
	}

	// Without STRIPE_PUBLISHABLE_KEY, EnableChannel skips count completely (1 UPDATE only).
	t.Setenv("STRIPE_PUBLISHABLE_KEY", "")
	rec.Reset()
	if err := f.service.EnableChannel(f.ctx, f.org.ID, 1, a.ID); err != nil {
		t.Fatal(err)
	}
	if queries := rec.Snapshot(); len(queries) != 1 {
		t.Fatalf("expected 1 SQL statement without STRIPE_PUBLISHABLE_KEY, got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}

	// With STRIPE_PUBLISHABLE_KEY, EnableChannel runs SELECT COUNT(*) only (no Customer join, no token fetch).
	if err := f.service.DisableChannel(f.ctx, f.org.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STRIPE_PUBLISHABLE_KEY", "pk_test")
	rec.Reset()
	if err := f.service.EnableChannel(f.ctx, f.org.ID, 2, a.ID); err != nil {
		t.Fatal(err)
	}
	queries := rec.Snapshot()
	if len(queries) != 2 {
		t.Fatalf("expected 2 SQL statements with STRIPE_PUBLISHABLE_KEY, got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}
	if !strings.Contains(strings.ToUpper(queries[0]), "COUNT(") {
		t.Fatalf("expected COUNT query first, got: %s", queries[0])
	}

	// CountIntegrations runs 1 query and enforces fail-closed privacy.
	rec.Reset()
	total, enabled, err := f.service.CountIntegrations(f.ctx, f.org.ID)
	if err != nil || total != 2 || enabled != 2 {
		t.Fatalf("CountIntegrations = (%d, %d, %v)", total, enabled, err)
	}
	if queries := rec.Snapshot(); len(queries) != 1 {
		t.Fatalf("expected 1 SQL statement for CountIntegrations, got %d", len(queries))
	}
	if _, _, err := f.service.CountIntegrations(context.Background(), f.org.ID); !errors.Is(err, privacy.Deny) {
		t.Fatalf("expected privacy.Deny for missing viewer, got %v", err)
	}
	if _, _, err := f.service.CountIntegrations(dbtest.TenantContext("other-org"), f.org.ID); !errors.Is(err, privacy.Deny) {
		t.Fatalf("expected privacy.Deny for cross-tenant viewer, got %v", err)
	}
}

func TestNeedsToBeRefreshedBoundedKeysetAndProjection(t *testing.T) {
	f, rec := setupRecorded(t, "x")
	base := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	for i := range 5 {
		exp := base.Add(time.Duration(i) * time.Minute)
		f.client.Integration.Create().
			SetOrganization(f.org).
			SetInternalID(fmt.Sprintf("exp-%d", i)).
			SetName(fmt.Sprintf("Exp %d", i)).
			SetProviderIdentifier("x").
			SetType("social").
			SetToken("tok").
			SetTokenExpiration(exp).
			SetAdditionalSettings(`[{"large":"payload"}]`).
			ExecX(f.ctx)
	}

	rec.Reset()
	list, err := f.service.repo.NeedsToBeRefreshed(f.ctx)
	if err != nil || len(list) != 5 {
		t.Fatalf("NeedsToBeRefreshed: len=%d err=%v", len(list), err)
	}
	queries := rec.Snapshot()
	if len(queries) != 1 {
		t.Fatalf("expected 1 SQL query for NeedsToBeRefreshed, got %d", len(queries))
	}
	if !strings.Contains(queries[0], "LIMIT 200") {
		t.Fatalf("expected bounded LIMIT 200, got: %s", queries[0])
	}
	if strings.Contains(queries[0], `"additionalSettings"`) || strings.Contains(queries[0], `"postingTimes"`) {
		t.Fatalf("expected projected columns without additionalSettings/postingTimes, got: %s", queries[0])
	}

	// Verify keyset batching drains all 5 rows in batches of 2 without duplicates.
	cutoff := time.Now().AddDate(0, 0, 1)
	var afterExp *time.Time
	afterID := ""
	seen := map[string]bool{}
	batches := 0
	for {
		batch, err := f.service.repo.needsToBeRefreshedBatch(f.ctx, cutoff, afterExp, afterID, 2)
		if err != nil {
			t.Fatal(err)
		}
		batches++
		for _, row := range batch {
			if seen[row.ID] {
				t.Fatalf("duplicate row %s across keyset batches", row.ID)
			}
			seen[row.ID] = true
		}
		if len(batch) < 2 {
			break
		}
		last := batch[len(batch)-1]
		exp := *last.TokenExpiration
		afterExp = &exp
		afterID = last.ID
	}
	if len(seen) != 5 || batches != 3 {
		t.Fatalf("keyset pagination: seen=%d batches=%d, want 5 and 3", len(seen), batches)
	}
}

func TestGetChannelHealthSinglePostQueryAndProjection(t *testing.T) {
	f, rec := setupRecorded(t, "x")
	// Empty org skips Post query completely.
	rec.Reset()
	empty, err := f.service.GetChannelHealth(f.ctx, f.org.ID, false)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty health: %v %v", empty, err)
	}
	if queries := rec.Snapshot(); len(queries) != 1 {
		t.Fatalf("expected 1 SQL statement for empty org GetChannelHealth, got %d", len(queries))
	}

	a := f.connect(t, CreateOrUpdateIntegrationParams{Name: "A", InternalID: "a", Provider: "x", Token: "secret-a"})
	b := f.connect(t, CreateOrUpdateIntegrationParams{Name: "B", InternalID: "b", Provider: "x", Token: "secret-b"})
	if _, err := f.service.UpdateOnCustomerName(f.ctx, f.org.ID, a.ID, "AcmeClient"); err != nil {
		t.Fatal(err)
	}
	t1 := time.Now().Add(-2 * time.Hour).Truncate(time.Millisecond)
	t2 := time.Now().Add(-1 * time.Hour).Truncate(time.Millisecond)
	older := f.client.Post.Create().SetOrganization(f.org).SetIntegration(a).SetContent("old").SetGroup("g1").
		SetState(post.StatePUBLISHED).SetPublishDate(t1).SetReleaseURL("https://example.com/old").SaveX(f.ctx)
	newest := f.client.Post.Create().SetOrganization(f.org).SetIntegration(a).SetContent("new").SetGroup("g2").
		SetState(post.StatePUBLISHED).SetPublishDate(t2).SetReleaseURL("https://example.com/new").SaveX(f.ctx)
	// Reply post with newer publishDate must be ignored (parentPostId IS NULL filter).
	f.client.Post.Create().SetOrganization(f.org).SetIntegration(a).SetContent("reply").SetGroup("g2").
		SetState(post.StatePUBLISHED).SetPublishDate(time.Now()).SetParentPostID(newest.ID).SetReleaseURL("https://example.com/reply").ExecX(f.ctx)
	// Error post on channel B.
	errPost := f.client.Post.Create().SetOrganization(f.org).SetIntegration(b).SetContent("fail").SetGroup("g3").
		SetState(post.StateERROR).SetPublishDate(t1).SetUpdatedAt(t2).SetError("rate limited").SaveX(f.ctx)
	_ = older

	rec.Reset()
	health, err := f.service.GetChannelHealth(f.ctx, f.org.ID, false)
	if err != nil || len(health) != 2 {
		t.Fatalf("health: len=%d err=%v", len(health), err)
	}
	queries := rec.Snapshot()
	// 1 Integration SELECT + 1 Customer SELECT + 1 UNION ALL DISTINCT ON Post SELECT = 3 queries (down from 6).
	if len(queries) != 3 {
		t.Fatalf("expected 3 SQL statements for GetChannelHealth, got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}
	if strings.Contains(queries[0], `"token"`) || strings.Contains(queries[0], `"refreshToken"`) || strings.Contains(queries[0], `"additionalSettings"`) {
		t.Fatalf("GetChannelHealth over-fetched sensitive/large columns: %s", queries[0])
	}
	if health[0].LastPublishedPostID == nil || *health[0].LastPublishedPostID != newest.ID ||
		health[0].LastPublishedURL == nil || *health[0].LastPublishedURL != "https://example.com/new" ||
		health[0].Customer == nil || health[0].Customer.Name != "AcmeClient" {
		t.Fatalf("channel A health mismatch: %+v", health[0])
	}
	if health[1].LastErrorPostID == nil || *health[1].LastErrorPostID != errPost.ID ||
		health[1].LastError == nil || *health[1].LastError != "rate limited" {
		t.Fatalf("channel B health mismatch: %+v", health[1])
	}
}

func TestCreateOrUpdateIntegrationAndPlugReducedSQL(t *testing.T) {
	f, rec := setupRecorded(t, "fake")
	root := f.connect(t, CreateOrUpdateIntegrationParams{
		Name: "Root", InternalID: "root-id", Provider: "fake", Token: "t0", RefreshToken: "r0",
	})
	child := f.client.Integration.Create().
		SetOrganization(f.org).
		SetInternalID("child-id").
		SetRootInternalID("root-id").
		SetName("Child").
		SetProviderIdentifier("fake").
		SetType("social").
		SetToken("old-child").
		SaveX(f.ctx)

	// Reconnect with OneTimeToken=true must NOT re-query Integration for RootInternalID (3 queries: upsert + Get + sibling update, down from 4).
	rec.Reset()
	updated, err := f.service.repo.CreateOrUpdateIntegration(f.ctx, CreateOrUpdateIntegrationParams{
		OneTimeToken: true,
		Org:          f.org.ID,
		Name:         "Root",
		Type:         "social",
		InternalID:   "root-id",
		Provider:     "fake",
		Token:        "t1",
		RefreshToken: "r1",
	})
	if err != nil || updated.ID != root.ID {
		t.Fatalf("upsert failed: %v %v", updated, err)
	}
	if queries := rec.Snapshot(); len(queries) != 3 {
		t.Fatalf("expected 3 SQL statements for OneTimeToken upsert (no redundant RootInternalID SELECT), got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}
	if got := f.client.Integration.GetX(f.ctx, child.ID); got.Token != "t1" {
		t.Fatalf("sibling not updated: token=%q", got.Token)
	}

	// CreateOrUpdatePlug executes 1 single SQL upsert for both insert and update.
	body := plugsdto.PlugDto{Func: "autoRepost", Fields: []plugsdto.FieldsDto{{Name: "min", Value: "10"}}}
	rec.Reset()
	activated, err := f.service.repo.CreateOrUpdatePlug(f.ctx, f.org.ID, root.ID, body)
	if err != nil || !activated {
		t.Fatalf("insert plug: activated=%v err=%v", activated, err)
	}
	if queries := rec.Snapshot(); len(queries) != 1 {
		t.Fatalf("expected 1 SQL statement for CreateOrUpdatePlug insert, got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}

	// Deactivate, then upsert again: must stay deactivated and run 1 query.
	plugsList, err := f.service.GetPlugsByIntegrationID(f.ctx, f.org.ID, root.ID)
	if err != nil || len(plugsList) != 1 {
		t.Fatalf("plugsList: %v %v", plugsList, err)
	}
	if _, err := f.service.ChangePlugActivation(f.ctx, f.org.ID, plugsList[0].ID, false); err != nil {
		t.Fatal(err)
	}
	body.Fields[0].Value = "20"
	rec.Reset()
	activated, err = f.service.repo.CreateOrUpdatePlug(f.ctx, f.org.ID, root.ID, body)
	if err != nil || activated {
		t.Fatalf("update plug: activated=%v err=%v", activated, err)
	}
	if queries := rec.Snapshot(); len(queries) != 1 {
		t.Fatalf("expected 1 SQL statement for CreateOrUpdatePlug update, got %d:\n%s", len(queries), strings.Join(queries, "\n"))
	}

	// Cross-org upsert on the same (plugFunction, integrationId) must fail closed.
	otherOrg := f.client.Organization.Create().SetName("Other").SaveX(f.ctx)
	if _, err := f.service.repo.CreateOrUpdatePlug(f.ctx, otherOrg.ID, root.ID, body); err == nil {
		t.Fatal("expected error when another org attempts to overwrite an existing plug")
	}
	// Missing viewer must fail closed with privacy.Deny.
	if _, err := f.service.repo.CreateOrUpdatePlug(context.Background(), f.org.ID, root.ID, body); !errors.Is(err, privacy.Deny) {
		t.Fatalf("expected privacy.Deny for missing viewer, got %v", err)
	}

	// Suppress unused import lint if integration package only used for compile check.
	_ = integration.FieldID
}
