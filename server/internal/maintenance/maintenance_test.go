package maintenance

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	_ "github.com/jackc/pgx/v5/stdlib"
)

type objects struct {
	deleted, aborted []string
	// ledger holds each deletion-ledger entry by its day prefix and ID.
	ledger    map[string]DeletionRecord
	ledgerErr error
}

func (o *objects) RecordDeletion(_ context.Context, requestedAt time.Time, id string, record []byte) error {
	if o.ledgerErr != nil {
		return o.ledgerErr
	}
	var entry DeletionRecord
	if err := json.Unmarshal(record, &entry); err != nil {
		return err
	}
	if o.ledger == nil {
		o.ledger = map[string]DeletionRecord{}
	}
	o.ledger[requestedAt.UTC().Format("2006/01/02")+"/"+id] = entry
	return nil
}

func (o *objects) AbortUpload(_ context.Context, org, key, uploadID string) error {
	o.aborted = append(o.aborted, org+"/"+key+"#"+uploadID)
	return nil
}

func (o *objects) Delete(_ context.Context, org, key string) error {
	if !strings.HasPrefix(key, "org/"+org+"/") {
		return fmt.Errorf("wrong tenant")
	}
	o.deleted = append(o.deleted, key)
	return nil
}
func setup(t *testing.T) (*Store, *objects) {
	t.Helper()
	dsn := os.Getenv("MAINTENANCE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MAINTENANCE_TEST_DATABASE_URL to an isolated migrated maintenance_test database")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Path != "/maintenance_test" {
		t.Fatal("maintenance integration tests require the maintenance_test database")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// This dedicated database is disposable. Never run against application data.
	exec(t, db, `TRUNCATE organization,"user" CASCADE`)
	for _, org := range []string{"a", "b"} {
		exec(t, db, `INSERT INTO organization(id,name,slug,"createdAt") VALUES($1,$1,$1,now())`, org)
	}
	exec(t, db, `INSERT INTO "user"(id,name,email,"updatedAt") VALUES('user','Test','fixture@example.invalid',now())`)
	o := &objects{}
	return &Store{DB: db, RetentionDB: db, Objects: o}, o
}
func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("query failed: %v\n%s", err, q)
	}
}
func expect(t *testing.T, db *sql.DB, want any, q string, args ...any) {
	t.Helper()
	var got string
	if err := db.QueryRow(q, args...).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != fmt.Sprint(want) {
		t.Fatalf("got %s want %v: %s", got, want, q)
	}
}
func run(t *testing.T, s *Store, job string) int {
	t.Helper()
	n, err := s.Run(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
func asset(t *testing.T, s *Store, id, org, status string) {
	exec(t, s.DB, `INSERT INTO asset(id,"organizationId","objectKey","mediaType",bytes,status,"updatedAt") VALUES($1,$2,$3,'image/png',1,$4::"AssetStatus",now())`, id, org, "org/"+org+"/"+id, status)
}

func TestAccountDeletionWaitsForHubCleanupAndPreservesOtherWorkspaceCiphertext(t *testing.T) {
	s, _ := setup(t)
	exec(t, s.DB, `INSERT INTO platform_founder_hub_revision(id) VALUES('authority') ON CONFLICT DO NOTHING`)
	exec(t, s.DB, `INSERT INTO "user"(id,name,email,"updatedAt") VALUES('retained','Retained','retained@example.invalid',now())`)
	exec(t, s.DB, `INSERT INTO member(id,"userId","organizationId",role,"createdAt") VALUES('departing','user','a','owner',now()),('remaining','retained','a','member',now())`)
	db, err := database.Open(context.Background(), os.Getenv("MAINTENANCE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	profiles := product.NewConfiguration(db.Client)
	initial, err := profiles.GetFounderHubProfile(context.Background(), "user")
	if err != nil {
		t.Fatal(err)
	}
	shared := initial.Workspaces[0].WorkspaceID.String()
	// Transfer in Shots without refreshing the Hub projection.
	exec(t, s.DB, `UPDATE member SET role=CASE WHEN "userId"='user' THEN 'member' ELSE 'owner' END WHERE "organizationId"='a'`)
	var owner string
	if err := s.DB.QueryRow(`SELECT "accountUserId" FROM platform_founder_hub_user WHERE "userId"='user'`).Scan(&owner); err != nil {
		t.Fatal(err)
	}

	const hubToken = "test-hub-internal-service-token-thirty-two-bytes"
	var hasBlocker atomic.Bool
	var hubComplete atomic.Bool
	hubServer := httptest.NewServer(http.HandlerFunc(func(wr http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-hub-internal-service") != hubToken {
			wr.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/internal/accounts/"+owner+"/deletion-blockers":
			if hasBlocker.Load() {
				_ = json.NewEncoder(wr).Encode(map[string]any{
					"blockers": []map[string]string{{"workspaceId": shared, "organizationId": "a"}},
				})
			} else {
				_, _ = wr.Write([]byte(`{"blockers":[]}`))
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/deletion-blockers"):
			_, _ = wr.Write([]byte(`{"blockers":[]}`))
		case (r.Method == http.MethodPost || r.Method == http.MethodGet) && r.URL.Path == "/internal/accounts/"+owner+"/deletion":
			state := "pending"
			if hubComplete.Load() {
				state = "complete"
			}
			_ = json.NewEncoder(wr).Encode(map[string]string{"state": state})
		case (r.Method == http.MethodPost || r.Method == http.MethodGet) && strings.HasSuffix(r.URL.Path, "/deletion"):
			_, _ = wr.Write([]byte(`{"state":"complete"}`))
		default:
			wr.WriteHeader(http.StatusNotFound)
		}
	}))
	defer hubServer.Close()
	hubClient, err := hubclient.New(hubServer.URL, hubToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.HubClient = hubClient
	profiles.WithFounderHubClient(hubClient)

	exec(t, s.DB, `INSERT INTO session(id,"userId",token,"expiresAt","updatedAt") VALUES('active','user','test-token',now()+interval '1 day',now())`)
	exec(t, s.DB, `INSERT INTO account_deletion_request(id,"userId","executeAfter") VALUES('delete-user','user',now()+interval '14 days')`)
	if n := run(t, s, "account-deletions"); n != 0 {
		t.Fatalf("deleted during grace: %d", n)
	}
	expect(t, s.DB, 1, `SELECT count(*) FROM session WHERE id='active'`)
	exec(t, s.DB, `UPDATE account_deletion_request SET "executeAfter"=now()-interval '1 day' WHERE id='delete-user'`)
	hasBlocker.Store(true)
	if n := run(t, s, "account-deletions"); n != 0 {
		t.Fatalf("deleted retained attachments: %d", n)
	}
	expect(t, s.DB, "REQUESTED", `SELECT status FROM account_deletion_request WHERE id='delete-user'`)
	expect(t, s.DB, 1, `SELECT count(*) FROM session WHERE id='active'`)
	blockers, err := profiles.GetAccountDeletion(context.Background(), product.Actor{OrganizationID: "a", UserID: "user", SessionID: "active"})
	if err != nil || len(blockers.Blockers) != 1 || blockers.Blockers[0].Code != "shared_attachments" || blockers.Blockers[0].WorkspaceID != "a" || blockers.Blockers[0].WorkspaceName != "a" {
		t.Fatalf("missing actionable attachment blocker: %+v %v", blockers, err)
	}
	exec(t, s.DB, `INSERT INTO "user"(id,name,email,"updatedAt") VALUES('next','Next','next@example.invalid',now())`)
	exec(t, s.DB, `INSERT INTO account_deletion_request(id,"userId","executeAfter") VALUES('next','next',now()-interval '1 hour')`)
	if n := run(t, s, "account-deletions"); n != 1 {
		t.Fatalf("attachment blocker starved a newer account: %d", n)
	}
	// Clear the blocker and verify PROCESSING waits until Hub reports deletion complete.
	hasBlocker.Store(false)
	if n := run(t, s, "account-deletions"); n != 0 {
		t.Fatalf("completed before Hub cleanup: %d", n)
	}
	expect(t, s.DB, "PROCESSING", `SELECT status FROM account_deletion_request WHERE id='delete-user'`)
	expect(t, s.DB, 0, `SELECT count(*) FROM session WHERE id='active'`)
	current, err := profiles.GetFounderHubProfile(context.Background(), "retained")
	if err != nil || len(current.Workspaces) != 1 || len(current.Workspaces[0].Members) != 1 {
		t.Fatalf("departing peer broke the retained member's snapshot: %+v %v", current, err)
	}
	for _, query := range []string{
		`INSERT INTO session(id,"userId",token,"expiresAt","updatedAt") VALUES('new','user','new-token',now()+interval '1 day',now())`,
		`INSERT INTO member(id,"userId","organizationId",role,"createdAt") VALUES('new','user','a','owner',now())`,
	} {
		if _, err := s.DB.Exec(query); err == nil {
			t.Fatalf("deleting account was admitted: %s", query)
		}
	}
	hubComplete.Store(true)
	if n := run(t, s, "account-deletions"); n != 1 {
		t.Fatalf("did not finish cleanup: %d", n)
	}
	expect(t, s.DB, "COMPLETED", `SELECT status FROM account_deletion_request WHERE id='delete-user'`)
	expect(t, s.DB, "deleted-user@deleted.invalid", `SELECT email FROM "user" WHERE id='user'`)
	if n := run(t, s, "account-deletions"); n != 0 {
		t.Fatalf("cleanup was not idempotent: %d", n)
	}
}

func TestAccountDeletionBacklogDoesNotStarveNewRequests(t *testing.T) {
	s, _ := setup(t)
	const hubToken = "test-hub-internal-service-token-thirty-two-bytes"
	exec(t, s.DB, `INSERT INTO "user"(id,name,email,"updatedAt") SELECT 'waiting-'||n,'Waiting','waiting-'||n||'@example.invalid',now() FROM generate_series(1,20) n`)
	waitingIDs := map[string]bool{}
	rows, err := s.DB.Query(`SELECT "accountUserId" FROM platform_founder_hub_user WHERE "userId" LIKE 'waiting-%'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		waitingIDs[id] = true
	}
	rows.Close()
	hubServer := httptest.NewServer(http.HandlerFunc(func(wr http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-hub-internal-service") != hubToken {
			wr.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/deletion-blockers") {
			_, _ = wr.Write([]byte(`{"blockers":[]}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/deletion") {
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			if len(parts) >= 3 && waitingIDs[parts[2]] {
				_, _ = wr.Write([]byte(`{"state":"pending"}`))
				return
			}
			_, _ = wr.Write([]byte(`{"state":"complete"}`))
			return
		}
		wr.WriteHeader(http.StatusNotFound)
	}))
	defer hubServer.Close()
	hubClient, err := hubclient.New(hubServer.URL, hubToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.HubClient = hubClient
	exec(t, s.DB, `INSERT INTO account_deletion_request(id,"userId","executeAfter") SELECT id,id,now()-interval '2 days' FROM "user" WHERE id LIKE 'waiting-%'`)
	if n := run(t, s, "account-deletions"); n != 0 {
		t.Fatalf("completed before cleanup: %d", n)
	}
	expect(t, s.DB, 20, `SELECT count(*) FROM account_deletion_request WHERE status='PROCESSING'`)
	exec(t, s.DB, `INSERT INTO account_deletion_request(id,"userId","executeAfter") VALUES('next','user',now()-interval '1 day')`)
	if n := run(t, s, "account-deletions"); n != 1 {
		t.Fatalf("waiting cleanups starved the next request: %d", n)
	}
	expect(t, s.DB, "COMPLETED", `SELECT status FROM account_deletion_request WHERE id='next'`)
}
func event(t *testing.T, s *Store, id, org, resource, kind string) {
	exec(t, s.DB, `INSERT INTO outbox_event(id,"organizationId",type,"aggregateType","aggregateId",payload,"idempotencyKey") VALUES($1,$2,$3,'asset',$4,'{}',$1)`, id, org, kind, resource)
}
func TestOutboxTenantClaimsDeadLettersAndPausedWorkspaces(t *testing.T) {
	s, o := setup(t)
	asset(t, s, "uploaded", "a", "UPLOADED")
	asset(t, s, "deleted", "b", "DELETED")
	asset(t, s, "paused", "b", "UPLOADED")
	exec(t, s.DB, `INSERT INTO workspace_deletion(id,"organizationId","requestedByUserId","scheduledFor","updatedAt") VALUES('deletion','b','user',now()+interval '14 days',now())`)
	event(t, s, "good", "a", "uploaded", "asset.uploaded")
	event(t, s, "wrong", "a", "paused", "asset.uploaded")
	event(t, s, "cleanup", "b", "deleted", "asset.deleted")
	event(t, s, "paused-event", "b", "paused", "asset.uploaded")
	event(t, s, "crashed", "a", "uploaded", "asset.uploaded")
	exec(t, s.DB, `UPDATE outbox_event SET attempts=8,"processingAt"=now()-interval '11 minutes' WHERE id='crashed'`)
	if n := run(t, s, "tenant-outbox"); n != 2 {
		t.Fatalf("completed %d", n)
	}
	expect(t, s.DB, 0, `SELECT attempts FROM outbox_event WHERE id='paused-event'`)
	expect(t, s.DB, "true", `SELECT "deliveredAt" IS NULL FROM outbox_event WHERE id='wrong'`)
	expect(t, s.DB, "true", `SELECT "deadLetteredAt" IS NOT NULL FROM outbox_event WHERE id='crashed'`)
	if len(o.deleted) != 1 || o.deleted[0] != "org/b/deleted" {
		t.Fatalf("deleted: %v", o.deleted)
	}
	for range 7 {
		run(t, s, "tenant-outbox")
	}
	expect(t, s.DB, "true", `SELECT "deadLetteredAt" IS NOT NULL FROM outbox_event WHERE id='wrong'`)
	expect(t, s.DB, 1, `SELECT count(*) FROM audit_log WHERE action='product.outbox_dead_lettered' AND "entityId"='wrong'`)
}

// Each asset deletion is written to the deletion ledger, under the day it was
// requested, before its bytes go. A ledger write that fails leaves the bytes
// and the event, which retries and dead-letters like any other failure.
func TestOutboxRecordsAssetDeletionsInTheLedgerFirst(t *testing.T) {
	s, o := setup(t)
	asset(t, s, "gone", "a", "DELETED")
	event(t, s, "delete-gone", "a", "gone", "asset.deleted")
	exec(t, s.DB, `UPDATE outbox_event SET "createdAt"='2026-11-10 23:59:00' WHERE id='delete-gone'`)
	o.ledgerErr = fmt.Errorf("storage unavailable")
	if n := run(t, s, "tenant-outbox"); n != 0 || len(o.deleted) != 0 {
		t.Fatalf("completed %d, deleted %v without a ledger entry", n, o.deleted)
	}
	expect(t, s.DB, "DISPATCH_FAILED", `SELECT "lastError" FROM outbox_event WHERE id='delete-gone' AND "deliveredAt" IS NULL`)
	o.ledgerErr = nil
	if n := run(t, s, "tenant-outbox"); n != 1 || len(o.deleted) != 1 || o.deleted[0] != "org/a/gone" {
		t.Fatalf("completed %d, deleted %v", n, o.deleted)
	}
	entry := o.ledger["2026/11/10/delete-gone"]
	requested := time.Date(2026, 11, 10, 23, 59, 0, 0, time.UTC)
	if !entry.RequestedAt.Equal(requested) || entry.Kind != "asset" || entry.OrganizationID != "a" || entry.ID != "gone" || entry.EventID != "delete-gone" {
		t.Fatalf("ledger: %#v", o.ledger)
	}
}

// Retention deletes delivered work events past 30 days, in batches. Recent,
// undelivered, dead-lettered and not yet fanned-out events stay, and so do
// activity and domain events, which notifications and idempotent intake read.
func TestOutboxRetentionDeletesOnlyOldDeliveredWorkEvents(t *testing.T) {
	s, _ := setup(t)
	row := func(id, kind string, delivered, deadLettered any, fanned bool) {
		exec(t, s.DB, `INSERT INTO outbox_event(id,"organizationId",type,"aggregateType","aggregateId",payload,"idempotencyKey","createdAt","deliveredAt","deadLetteredAt",notification_version,notification_fanned) VALUES($1,'a',$2,'test',$1,'{}',$1,now()-interval '60 days',now()-$3::interval,now()-$4::interval,1,$5)`, id, kind, delivered, deadLettered, fanned)
	}
	row("old-webhook", "webhook.post.published", "31 days", nil, true)
	row("old-observation", "github.observation", "40 days", nil, true)
	row("old-asset-deletion", "asset.deleted", "31 days", nil, true)
	row("recent-webhook", "webhook.post.published", "29 days", nil, true)
	row("undelivered", "capture_job.dispatch", nil, nil, true)
	row("dead-lettered", "release_automation.dispatch", nil, "40 days", true)
	row("unfanned", "webhook.post.published", "40 days", nil, false)
	row("activity", "activity.post.published", "40 days", nil, true)
	row("release", "release.ingested", "40 days", nil, true)
	exec(t, s.DB, `INSERT INTO outbox_event(id,"organizationId",type,"aggregateType","aggregateId",payload,"idempotencyKey","deliveredAt",notification_fanned) SELECT 'bulk-'||g,'a','webhook.post.published','test','bulk','{}','bulk-'||g,now()-interval '35 days',true FROM generate_series(1,1001) g`)
	if n := run(t, s, "outbox-retention"); n != 1004 {
		t.Fatalf("deleted %d", n)
	}
	expect(t, s.DB, "activity,dead-lettered,recent-webhook,release,undelivered,unfanned", `SELECT string_agg(id, ',' ORDER BY id) FROM outbox_event`)
	if n := run(t, s, "outbox-retention"); n != 0 {
		t.Fatalf("second run deleted %d", n)
	}
}

// A restore brings back records deleted after its restore point. Replaying
// the ledger deletes each again once, through the outbox, in its own
// workspace only; earlier, missing and already deleted records are left.
func TestReplayDeletionsDeletesAgainWhatARestoreBroughtBack(t *testing.T) {
	s, o := setup(t)
	ctx := context.Background()
	restoredTo := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	asset(t, s, "restored", "a", "UPLOADED")
	asset(t, s, "before", "a", "UPLOADED")
	asset(t, s, "already", "b", "DELETED")
	records := []DeletionRecord{
		{Kind: "asset", OrganizationID: "a", ID: "restored", EventID: "e1", RequestedAt: restoredTo.Add(time.Minute)},
		{Kind: "asset", OrganizationID: "a", ID: "before", EventID: "e2", RequestedAt: restoredTo},
		{Kind: "asset", OrganizationID: "b", ID: "already", EventID: "e3", RequestedAt: restoredTo.Add(time.Hour)},
		{Kind: "asset", OrganizationID: "a", ID: "never-restored", EventID: "e4", RequestedAt: restoredTo.Add(time.Hour)},
		{Kind: "asset", OrganizationID: "b", ID: "before", EventID: "e5", RequestedAt: restoredTo.Add(time.Hour)},
	}
	for attempt, want := range []int{1, 0} {
		if n, err := s.ReplayDeletions(ctx, records, restoredTo); err != nil || n != want {
			t.Fatalf("replay %d: replayed %d err=%v", attempt, n, err)
		}
	}
	expect(t, s.DB, "before:UPLOADED,restored:DELETED", `SELECT string_agg(id||':'||status, ',' ORDER BY id) FROM asset WHERE "organizationId"='a'`)
	expect(t, s.DB, 1, `SELECT count(*) FROM outbox_event WHERE type='asset.deleted' AND "aggregateId"='restored'`)
	expect(t, s.DB, 1, `SELECT count(*) FROM audit_log WHERE action='product.asset_deletion_replayed' AND "entityId"='restored'`)
	if n := run(t, s, "tenant-outbox"); n != 1 || len(o.deleted) != 1 || o.deleted[0] != "org/a/restored" || len(o.ledger) != 1 {
		t.Fatalf("outbox completed %d, deleted %v, ledger %v", n, o.deleted, o.ledger)
	}
	if _, err := s.ReplayDeletions(ctx, []DeletionRecord{{Kind: "unknown", RequestedAt: restoredTo.Add(time.Hour)}}, restoredTo); err == nil {
		t.Fatal("an unknown ledger kind was skipped silently")
	}
}

func TestRetentionHonorsLegalHoldAndDefaultPolicy(t *testing.T) {
	s, _ := setup(t)
	exec(t, s.DB, `DO $$ BEGIN CREATE ROLE maintenance_retention_test LOGIN PASSWORD 'local-test-only'; EXCEPTION WHEN duplicate_object THEN NULL; END $$`)
	exec(t, s.DB, `GRANT USAGE ON SCHEMA public TO maintenance_retention_test`)
	exec(t, s.DB, `GRANT SELECT ON organization,audit_retention_policy,audit_drain TO maintenance_retention_test`)
	exec(t, s.DB, `GRANT SELECT,INSERT,DELETE ON audit_log TO maintenance_retention_test`)
	exec(t, s.DB, `GRANT SELECT,INSERT ON audit_outbox,audit_drain_delivery TO maintenance_retention_test`)
	retentionURL, _ := url.Parse(os.Getenv("MAINTENANCE_TEST_DATABASE_URL"))
	retentionURL.User = url.UserPassword("maintenance_retention_test", "local-test-only")
	limited, err := sql.Open("pgx", retentionURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { limited.Close() })
	s.RetentionDB = limited
	exec(t, s.DB, `INSERT INTO audit_drain(id,"organizationId",name,endpoint,"encryptedSigningSecret","updatedAt") VALUES('retention-drain','a','test','https://example.invalid','unused',now())`)

	exec(t, s.DB, `INSERT INTO audit_retention_policy("organizationId","legalHold","updatedAt") VALUES('b',true,now())`)
	exec(t, s.DB, `INSERT INTO audit_log(id,"organizationId","requestId","actorType",action,"entityType","createdAt") VALUES('old-a','a','r','SERVICE','test','test',now()-interval '91 days'),('new-a','a','r','SERVICE','test','test',now()-interval '1 day'),('old-b','b','r','SERVICE','test','test',now()-interval '365 days')`)
	if n := run(t, s, "audit-retention"); n != 1 {
		t.Fatalf("deleted %d", n)
	}
	expect(t, s.DB, 1, `SELECT count(*) FROM audit_log WHERE id='old-b'`)
	expect(t, s.DB, 1, `SELECT count(*) FROM audit_log WHERE id='new-a'`)
	expect(t, s.DB, 1, `SELECT count(*) FROM audit_log WHERE action='product.audit_retention_purged'`)
	if n := run(t, s, "audit-retention"); n != 0 {
		t.Fatalf("repeated deletion %d", n)
	}
}

// Notifications and their delivery records go 90 days after creation, read or
// not. A legal hold keeps a workspace's, and a delivery a sender holds waits.
func TestNotificationRetentionHonorsLegalHold(t *testing.T) {
	s, _ := setup(t)
	exec(t, s.DB, `INSERT INTO "user"(id,name,email,"updatedAt") VALUES('reader','Reader','reader@example.invalid',now())`)
	exec(t, s.DB, `INSERT INTO audit_retention_policy("organizationId","legalHold","updatedAt") VALUES('b',true,now())`)
	for _, row := range []struct {
		id, org, age string
		read         bool
	}{{"old-unread", "a", "91 days", false}, {"old-read", "a", "120 days", true}, {"recent", "a", "89 days", false}, {"held", "b", "365 days", false}} {
		exec(t, s.DB, `INSERT INTO platform_notification_inbox(id,"organizationId","userId",event_id,kind,resource_type,resource_id,description,href,created_at,read_at) VALUES($1,$2,'reader',$1,'test','test',$1,'d','',now()-$3::interval,CASE WHEN $4 THEN now() END)`, row.id, row.org, row.age, row.read)
		exec(t, s.DB, `INSERT INTO platform_notification_delivery(id,"organizationId",event_id,kind,channel,destination,status,created_at) VALUES($1,$2,$1,'test','email','reader','SUCCEEDED',now()-$3::interval)`, row.id, row.org, row.age)
	}
	exec(t, s.DB, `INSERT INTO platform_notification_delivery(id,"organizationId",event_id,kind,channel,destination,status,created_at) VALUES('sending','a','sending','test','email','reader','CLAIMED',now()-interval '100 days')`)
	// More than one batch of each, so the purge keeps going after a full batch.
	exec(t, s.DB, `INSERT INTO platform_notification_inbox(id,"organizationId","userId",event_id,kind,resource_type,resource_id,description,href,created_at) SELECT 'bulk-'||g,'a','reader','bulk-'||g,'test','test','bulk','d','',now()-interval '200 days' FROM generate_series(1,1001) g`)
	exec(t, s.DB, `INSERT INTO platform_notification_delivery(id,"organizationId",event_id,kind,channel,destination,status,created_at) SELECT 'bulk-'||g,'a','bulk-'||g,'test','in_app','reader','SUCCEEDED',now()-interval '200 days' FROM generate_series(1,1001) g`)
	if n := run(t, s, "notification-retention"); n != 4+2*1001 {
		t.Fatalf("deleted %d", n)
	}
	expect(t, s.DB, "held,recent", `SELECT string_agg(id, ',' ORDER BY id) FROM platform_notification_inbox`)
	expect(t, s.DB, "held,recent,sending", `SELECT string_agg(id, ',' ORDER BY id) FROM platform_notification_delivery`)
	if n := run(t, s, "notification-retention"); n != 0 {
		t.Fatalf("second run deleted %d", n)
	}
	// Lifting the hold lets the next run purge the workspace's old notifications.
	exec(t, s.DB, `UPDATE audit_retention_policy SET "legalHold"=false WHERE "organizationId"='b'`)
	if n := run(t, s, "notification-retention"); n != 2 {
		t.Fatalf("after the hold deleted %d", n)
	}
}

func TestEphemeralRetentionHonorsLegalHoldAndBounds(t *testing.T) {
	s, _ := setup(t)
	exec(t, s.DB, `TRUNCATE verification, platform_slack_installation CASCADE`)
	exec(t, s.DB, `INSERT INTO audit_retention_policy("organizationId","legalHold","updatedAt") VALUES('b',true,now())`)
	exec(t, s.DB, `INSERT INTO session(id,"userId",token,"expiresAt","updatedAt") VALUES
		('sess-old','user','tok-old',now()-interval '10 days',now()),
		('sess-recent','user','tok-recent',now()-interval '3 days',now()),
		('sess-live','user','tok-live',now()+interval '1 day',now())`)
	exec(t, s.DB, `INSERT INTO verification(id,identifier,value,"expiresAt","updatedAt") VALUES
		('ver-old','a@example.invalid','1',now()-interval '10 days',now()),
		('ver-recent','b@example.invalid','2',now()-interval '3 days',now())`)
	exec(t, s.DB, `INSERT INTO github_install_start(state,"organizationId","userId","sessionId","expiresAt") VALUES
		('gh-old','a','user','sess-live',now()-interval '48 hours'),
		('gh-recent','a','user','sess-live',now()-interval '6 hours')`)
	exec(t, s.DB, `INSERT INTO platform_slack_installation(id,app_id,team_id,team_name,encrypted_credentials) VALUES('inst','A1','T1','Team','enc')`)
	exec(t, s.DB, `INSERT INTO platform_slack_pacing(id,installation_id,channel_id,next_at) VALUES
		('pace-old','inst','C1',now()-interval '48 hours'),
		('pace-recent','inst','C2',now()-interval '1 hour')`)
	exec(t, s.DB, `INSERT INTO calendar_mutation(id,"organizationId","actorId","inputHash",result,"createdAt") VALUES
		('cm-old','a','user','h1','{}',now()-interval '45 days'),
		('cm-recent','a','user','h2','{}',now()-interval '5 days')`)
	exec(t, s.DB, `INSERT INTO webhook_subscription(id,"organizationId",name,url,events,"encryptedSecret","createdByUserId","updatedAt") VALUES
		('sub-a','a','Sub A','https://a.example.invalid','["release.published"]','enc','user',now()),
		('sub-b','b','Sub B','https://b.example.invalid','["release.published"]','enc','user',now())`)
	exec(t, s.DB, `INSERT INTO webhook_delivery(id,"organizationId","subscriptionId","eventId","eventType",body,status,"createdAt","updatedAt") VALUES
		('wd-old-ok','a','sub-a','e1','release.published','{}','SUCCEEDED',now()-interval '100 days',now()),
		('wd-old-dead','a','sub-a','e2','release.published','{}','DEAD',now()-interval '100 days',now()),
		('wd-old-pending','a','sub-a','e3','release.published','{}','PENDING',now()-interval '100 days',now()),
		('wd-recent-ok','a','sub-a','e4','release.published','{}','SUCCEEDED',now()-interval '10 days',now()),
		('wd-held-ok','b','sub-b','e5','release.published','{}','SUCCEEDED',now()-interval '100 days',now())`)
	exec(t, s.DB, `INSERT INTO webhook_delivery_attempt(id,"organizationId","deliveryId","attemptNumber","startedAt","durationMs",outcome) VALUES
		('wda-1','a','wd-old-ok',1,now()-interval '100 days',12,'SUCCEEDED'),
		('wda-2','b','wd-held-ok',1,now()-interval '100 days',12,'SUCCEEDED')`)

	if n := run(t, s, "ephemeral-retention"); n != 7 {
		t.Fatalf("ephemeral retention deleted %d, want 7", n)
	}
	expect(t, s.DB, 2, `SELECT count(*) FROM session`)
	expect(t, s.DB, 1, `SELECT count(*) FROM verification`)
	expect(t, s.DB, 1, `SELECT count(*) FROM github_install_start`)
	expect(t, s.DB, 1, `SELECT count(*) FROM platform_slack_pacing`)
	expect(t, s.DB, 1, `SELECT count(*) FROM calendar_mutation`)
	expect(t, s.DB, 3, `SELECT count(*) FROM webhook_delivery`)
	expect(t, s.DB, 1, `SELECT count(*) FROM webhook_delivery_attempt`)
	if n := run(t, s, "ephemeral-retention"); n != 0 {
		t.Fatalf("ephemeral retention not idempotent: %d", n)
	}
	exec(t, s.DB, `UPDATE audit_retention_policy SET "legalHold"=false WHERE "organizationId"='b'`)
	if n := run(t, s, "ephemeral-retention"); n != 1 {
		t.Fatalf("released %d, want 1", n)
	}
	expect(t, s.DB, 0, `SELECT count(*) FROM webhook_delivery WHERE "organizationId"='b'`)
	expect(t, s.DB, 0, `SELECT count(*) FROM webhook_delivery_attempt WHERE "organizationId"='b'`)
}

func TestAuditLogIsAppendOnly(t *testing.T) {
	s, _ := setup(t)
	exec(t, s.DB, `INSERT INTO audit_log(id,"organizationId","requestId","actorType",action,"entityType") VALUES('kept','a','r','SERVICE','test','test')`)
	for _, statement := range []string{`UPDATE audit_log SET action='rewritten' WHERE id='kept'`, `DELETE FROM audit_log WHERE id='kept'`} {
		if _, err := s.DB.ExecContext(context.Background(), statement); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Fatalf("%s: err=%v", statement, err)
		}
	}
	err := transaction(context.Background(), s.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(context.Background(), `SET LOCAL shots.audit_retention = 'on'`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(context.Background(), `UPDATE audit_log SET action='rewritten' WHERE id='kept'`); err == nil {
			t.Fatal("a retention transaction rewrote an audit row")
		}
		return nil
	})
	if err == nil {
		t.Fatal("the refused update did not abort the transaction")
	}
	err = transaction(context.Background(), s.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(context.Background(), `SET LOCAL shots.audit_retention = 'on'`); err != nil {
			return err
		}
		_, err := tx.ExecContext(context.Background(), `DELETE FROM audit_log WHERE id='kept'`)
		return err
	})
	if err != nil {
		t.Fatalf("retention delete: %v", err)
	}
	expect(t, s.DB, 0, `SELECT count(*) FROM audit_log WHERE id='kept'`)

	// Deleting a user may only clear "actorUserId"; nothing else may change.
	exec(t, s.DB, `INSERT INTO "user"(id,name,email,"emailVerified","createdAt","updatedAt") VALUES('actor','Actor','actor@example.test',false,now(),now())`)
	exec(t, s.DB, `INSERT INTO audit_log(id,"organizationId","requestId","actorType","actorUserId",action,"entityType") VALUES('by-user','a','r','USER','actor','test','test')`)
	if _, err := s.DB.ExecContext(context.Background(), `UPDATE audit_log SET "actorUserId"=NULL, action='rewritten' WHERE id='by-user'`); err == nil {
		t.Fatal("clearing the actor also rewrote the action")
	}
	exec(t, s.DB, `DELETE FROM "user" WHERE id='actor'`)
	expect(t, s.DB, 1, `SELECT count(*) FROM audit_log WHERE id='by-user' AND "actorUserId" IS NULL AND action='test'`)
}
func TestWorkspaceCleanupKeepsAuditAndOtherTenants(t *testing.T) {
	s, o := setup(t)
	asset(t, s, "asset-a", "a", "UPLOADED")
	asset(t, s, "asset-b", "b", "UPLOADED")
	exec(t, s.DB, `INSERT INTO design(id,"organizationId",name,document,"updatedAt") VALUES('design-a','a','test','{}',now()),('design-b','b','test','{}',now())`)
	exec(t, s.DB, `INSERT INTO workspace_deletion(id,"organizationId","requestedByUserId","scheduledFor","updatedAt") VALUES('due','a','user',now()-interval '1 day',now()),('future','b','user',now()+interval '14 days',now())`)
	exec(t, s.DB, `INSERT INTO audit_log(id,"organizationId","requestId","actorType",action,"entityType") VALUES('evidence','a','r','SERVICE','test','test')`)
	for _, org := range []string{"a", "b"} {
		exec(t, s.DB, `INSERT INTO release(id,"organizationId",title,"benefitStatement","updatedAt") VALUES($1,$2,'Retained facts','Benefit',now())`, "release-"+org, org)
		exec(t, s.DB, `INSERT INTO platform_release_qualification(id,"organizationId","releaseId",version,"aggregateRevision",rollout,"sourceUrls",requirements,"authorKind","authorId") VALUES($1,$2,$3,1,1,'UNKNOWN','[]','[]','session','user')`, "facts-"+org, org, "release-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_qualification(id,"organizationId","releaseId",version,"aggregateRevision","parentRevisionId",rollout,"sourceUrls",requirements,"authorKind","authorId") VALUES($1,$2,$3,2,3,$4,'UNKNOWN','[]','[]','session','user')`, "facts-next-"+org, org, "release-"+org, "facts-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_readiness(id,"organizationId","releaseId","qualificationRevisionId","headRevision") VALUES($1,$2,$3,$4,3)`, "readiness-"+org, org, "release-"+org, "facts-next-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_qualification_decision(id,"organizationId","releaseId","qualificationRevisionId",decision,"humanUserId","sessionId",reason) VALUES($1,$2,$3,$4,'DEFERRED','user','historical-session','Awaiting facts')`, "decision-"+org, org, "release-"+org, "facts-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_qualification_asset(id,"organizationId","releaseId","qualificationRevisionId","assetId") VALUES($1,$2,$3,$4,$5)`, "evidence-"+org, org, "release-"+org, "facts-"+org, "asset-"+org)
		exec(t, s.DB, `INSERT INTO platform_readiness_command_receipt(id,"organizationId","releaseId","actorKind","actorId",operation,"commandKey","requestSha256","responseRef") VALUES($1,$2,$3,'session','user','qualification.revise','facts',repeat('a',64),'{}')`, "receipt-"+org, org, "release-"+org)
		exec(t, s.DB, `INSERT INTO source_app(id,"organizationId",name,provider,"allowedHosts","updatedAt") VALUES($1,$2,'Source','github','[]',now())`, "source-"+org, org)
		exec(t, s.DB, `INSERT INTO platform_release_source_binding(id,"organizationId","sourceAppId",provider,"objectKind","repositoryId","providerObjectId","canonicalReleaseId") VALUES($1,$2,$3,'github','PULL_REQUEST','1001','10',$4)`, "binding-"+org, org, "source-"+org, "release-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_source_observation(id,"organizationId","sourceAppId","bindingId","eventKey",sequence,"bodySha256","occurredAt",origin,snapshot) VALUES($1,$2,$3,$4,'delivery',1,repeat('a',64),now(),'LIVE','{}')`, "observation-"+org, org, "source-"+org, "binding-"+org)
		exec(t, s.DB, `UPDATE platform_release_source_binding SET "currentObservationId"=$1,"selectedObservationId"=$1,"lastEventSequence"=1,"changeSequence"=1,"selectedChangeSequence"=1 WHERE id=$2`, "observation-"+org, "binding-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_qualification_source(id,"organizationId","releaseId","qualificationRevisionId","bindingId","observationId") VALUES($1,$2,$3,$4,$5,$6)`, "source-evidence-"+org, org, "release-"+org, "facts-"+org, "binding-"+org, "observation-"+org)
		exec(t, s.DB, `INSERT INTO release(id,"organizationId",title,"benefitStatement","updatedAt") VALUES($1,$2,'Grouped release','Grouped benefit',now())`, "destination-"+org, org)
		exec(t, s.DB, `INSERT INTO platform_release_lineage(id,"organizationId",operation,"sourceReleaseId","destinationReleaseId","sourceRevision","destinationRevision",reason,"humanUserId","sessionId") VALUES($1,$2,'MERGE',$3,$4,1,1,'One release','user','historical-session')`, "lineage-"+org, org, "release-"+org, "destination-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_lineage_binding(id,"organizationId","lineageId","bindingId") VALUES($1,$2,$3,$4)`, "moved-"+org, org, "lineage-"+org, "binding-"+org)
		exec(t, s.DB, `INSERT INTO platform_evidence_source(id,"organizationId",kind,"identitySha256","sourceBindingId") VALUES($1,$2,'RELEASE_SOURCE',repeat('a',64),$3)`, "evidence-source-"+org, org, "binding-"+org)
		exec(t, s.DB, `INSERT INTO platform_evidence_version(id,"organizationId","sourceId",version,format,origin,"rawSha256","normalizedSha256","normalizationVersion","normalizedText","observedAt","authorId") VALUES($1,$2,$3,1,'TEXT','HUMAN',repeat('a',64),repeat('a',64),'text-v1','Private retained text',now(),'user')`, "evidence-version-"+org, org, "evidence-source-"+org)
		exec(t, s.DB, `UPDATE platform_evidence_source SET "currentVersionId"=$1,"changeSequence"=2 WHERE id=$2`, "evidence-version-"+org, "evidence-source-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_evidence(id,"organizationId","releaseId","evidenceVersionId",purpose,"attachedByUserId") VALUES($1,$2,$3,$4,'Product facts','user')`, "evidence-link-"+org, org, "release-"+org, "evidence-version-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_claim(id,"organizationId","releaseId") VALUES($1,$2,$3)`, "claim-"+org, org, "release-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_claim_version(id,"organizationId","releaseId","claimId",version,text,qualifiers,"contentSha256",origin,"authorId") VALUES($1,$2,$3,$4,1,'Exact claim','{}',repeat('a',64),'HUMAN','user')`, "claim-version-"+org, org, "release-"+org, "claim-"+org)
		exec(t, s.DB, `UPDATE platform_release_claim SET "currentVersionId"=$1 WHERE id=$2`, "claim-version-"+org, "claim-"+org)

		exec(t, s.DB, `INSERT INTO platform_release_kit(id,"organizationId","releaseId") VALUES($1,$2,$3)`, "kit-"+org, org, "release-"+org)
		exec(t, s.DB, `INSERT INTO platform_release_kit_revision(id,"organizationId","releaseId","kitId",version,"qualificationRevisionId","approverUserId","requestedByUserId",manifest) VALUES($1,$2,$3,$4,1,$5,'user','user','{}')`, "kit-revision-"+org, org, "release-"+org, "kit-"+org, "facts-"+org)
		exec(t, s.DB, `UPDATE platform_release_kit SET "currentRevisionId"=$1,"approvedRevisionId"=$1 WHERE id=$2`, "kit-revision-"+org, "kit-"+org)
		exec(t, s.DB, `INSERT INTO platform_kit_artifact_revision(id,"organizationId","releaseId",kind,"audienceId",classification,snapshot,"snapshotSha256","claimLinks","claimMapSha256","outputKey","outputSha256","outputBytes") VALUES($1,$2,$3,'FACT_SHEET','sales','INTERNAL_MATERIAL','{}',repeat('a',64),'[]',repeat('b',64),$4,repeat('c',64),5)`, "kit-artifact-"+org, org, "release-"+org, "org/"+org+"/kit-artifact")
		exec(t, s.DB, `INSERT INTO platform_kit_member(id,"organizationId","releaseId","kitRevisionId","artifactRevisionId","audienceId","requirementId","displayOrder") VALUES($1,$2,$3,$4,$5,'sales','sales:FACT_SHEET',0)`, "kit-member-"+org, org, "release-"+org, "kit-revision-"+org, "kit-artifact-"+org)
		exec(t, s.DB, `INSERT INTO platform_kit_artifact_claim(id,"organizationId","releaseId","artifactRevisionId","nodeId","claimId","claimVersionId") VALUES($1,$2,$3,$4,'fact',$5,$6)`, "kit-claim-"+org, org, "release-"+org, "kit-artifact-"+org, "claim-"+org, "claim-version-"+org)
		exec(t, s.DB, `INSERT INTO platform_kit_source_pin(id,"organizationId","releaseId","kitRevisionId","sourceId","acknowledgedSequence","evidenceVersionIds") VALUES($1,$2,$3,$4,$5,2,jsonb_build_array($6::text))`, "kit-pin-"+org, org, "release-"+org, "kit-revision-"+org, "evidence-source-"+org, "evidence-version-"+org)
		exec(t, s.DB, `INSERT INTO platform_kit_review_decision(id,"organizationId","releaseId","kitRevisionId","reviewType",decision,"manifestSha256","dependencyToken","policyVersion","humanUserId","sessionId",reason) VALUES($1,$2,$3,$4,'CONTENT_COVERAGE','REJECT',repeat('a',64),repeat('b',64),1,'user','session','Retained review')`, "kit-review-"+org, org, "release-"+org, "kit-revision-"+org)
		exec(t, s.DB, `INSERT INTO platform_kit_export(id,"organizationId","releaseId","kitRevisionId","audienceIds","audienceScope","requestedByUserId","objectKey",sha256,bytes,"fileIndex") VALUES($1,$2,$3,$4,'["sales"]',repeat('a',64),'user',$5,repeat('b',64),5,'{}')`, "kit-export-"+org, org, "release-"+org, "kit-revision-"+org, "org/"+org+"/kit-export")
		exec(t, s.DB, `INSERT INTO launch_run(id,"organizationId",kind) VALUES($1,$2,'agent')`, "run-"+org, org)
		exec(t, s.DB, `INSERT INTO launch_run_step(id,"organizationId","runId","index",kind,status) VALUES($1,$2,$3,0,'model','SUCCEEDED')`, "step-"+org, org, "run-"+org)
		exec(t, s.DB, `INSERT INTO conversation(id,"organizationId",title) VALUES($1,$2,'Launch')`, "conversation-"+org, org)
		exec(t, s.DB, `INSERT INTO conversation_message(id,"organizationId","conversationId",role,kind,content,"launchRunId") VALUES($1,$2,$3,'user','text','Market it',$4)`,
			"message-"+org, org, "conversation-"+org, "run-"+org)
		exec(t, s.DB, `INSERT INTO onboarding_run(id,"organizationId",url,"idempotencyKey","workflowId","deadlineAt") VALUES($1,$2,'https://acme.test','key',$3,now())`,
			"onboarding-"+org, org, "onboarding-"+org)
		exec(t, s.DB, `INSERT INTO page_knowledge(id,"organizationId","runId",url,"contentHash","fetchedAt") VALUES($1,$2,$3,'https://acme.test/pricing','hash',now())`,
			"page-"+org, org, "onboarding-"+org)
		exec(t, s.DB, `INSERT INTO ideal_customer_profile(id,"organizationId") VALUES($1,$2)`, "icp-"+org, org)
		exec(t, s.DB, `INSERT INTO enrichment_record(id,"organizationId",domain,provider,field,value,"fetchedAt","expiresAt") VALUES($1,$2,'acme.test','site','brand','{}',now(),now())`,
			"enrichment-"+org, org)
		exec(t, s.DB, `INSERT INTO assistant_thread(id,"organizationId","userId",title,entries) VALUES($1,$2,'user','Private chat','[]')`,
			"thread-"+org, org)
		exec(t, s.DB, `INSERT INTO platform_environment_profile(id,"organizationId",slug,name,"createdByUserId") VALUES($1,$2,'staging','Staging','user')`,
			"env-"+org, org)
		exec(t, s.DB, `INSERT INTO platform_app_connection(id,"organizationId","sourceAppId",name,environment,origin,"protectedPath","identitySelector","expectedAccount","createdByUserId") VALUES($1,$2,$3,'Staging app','staging','https://app.acme.test','/dashboard','#user','dev@acme.test','user')`,
			"conn-"+org, org, "source-"+org)
		exec(t, s.DB, `INSERT INTO platform_capture_secret(id,"organizationId","connectionId",kind,label,ciphertext,"createdByUserId") VALUES($1,$2,$3,'password_totp','Staging login','enc:secret','user')`,
			"secret-"+org, org, "conn-"+org)
		exec(t, s.DB, `INSERT INTO project(id,"organizationId",name,document,"documentVersion") VALUES($1,$2,'Landing','{}',1)`,
			"project-"+org, org)
		exec(t, s.DB, `INSERT INTO project_version(id,"projectId","organizationId",revision,kind,document) VALUES($1,$2,$3,1,'autosave','{}')`,
			"project-ver-"+org, "project-"+org, org)
		exec(t, s.DB, `INSERT INTO share_link(id,"organizationId",token,"assetId","projectId",title) VALUES($1,$2,$3,$4,$5,'Shared')`,
			"share-"+org, org, "tok-"+org, "asset-"+org, "project-"+org)
		exec(t, s.DB, `INSERT INTO platform_creative_set(id,"organizationId",name,document,"documentVersion") VALUES($1,$2,'Story','{}',1)`,
			"cset-"+org, org)
		exec(t, s.DB, `INSERT INTO platform_creative_set_version(id,"creativeSetId","organizationId",revision,kind,document) VALUES($1,$2,$3,1,'autosave','{}')`,
			"cset-ver-"+org, "cset-"+org, org)
	}
	cancelled := &onboardingCancels{}
	s.Onboarding = cancelled
	if n := run(t, s, "workspace-cleanup"); n != 1 {
		t.Fatalf("purged %d", n)
	}
	if len(cancelled.organizations) != 1 || cancelled.organizations[0] != "a" {
		t.Fatalf("onboarding cancelled for %v", cancelled.organizations)
	}
	expect(t, s.DB, "PURGED", `SELECT status FROM workspace_deletion WHERE id='due'`)
	expect(t, s.DB, 1, `SELECT count(*) FROM audit_log WHERE id='evidence'`)
	expect(t, s.DB, 0, `SELECT count(*) FROM design WHERE "organizationId"='a'`)
	expect(t, s.DB, 1, `SELECT count(*) FROM design WHERE "organizationId"='b'`)
	for _, table := range []string{"launch_run", "launch_run_step", "conversation", "conversation_message", "onboarding_run", "page_knowledge", "ideal_customer_profile", "enrichment_record", "assistant_thread", "platform_environment_profile", "platform_app_connection", "platform_capture_secret", "project", "project_version", "share_link", "platform_creative_set", "platform_creative_set_version"} {
		expect(t, s.DB, 0, `SELECT count(*) FROM "`+table+`" WHERE "organizationId"='a'`)
		expect(t, s.DB, 1, `SELECT count(*) FROM "`+table+`" WHERE "organizationId"='b'`)
	}
	for _, table := range []string{"platform_release_kit", "platform_release_kit_revision", "platform_kit_member", "platform_kit_artifact_revision", "platform_kit_artifact_claim", "platform_kit_source_pin", "platform_kit_review_decision", "platform_kit_export", "platform_evidence_source", "platform_evidence_version", "platform_release_evidence", "platform_release_claim", "platform_release_claim_version"} {
		expect(t, s.DB, 0, `SELECT count(*) FROM "`+table+`" WHERE "organizationId"='a'`)
		expect(t, s.DB, 1, `SELECT count(*) FROM "`+table+`" WHERE "organizationId"='b'`)
	}
	for _, table := range []string{"platform_release_lineage_binding", "platform_release_lineage", "platform_release_qualification_source", "platform_release_source_observation", "platform_release_source_binding", "platform_release_readiness", "platform_readiness_command_receipt", "platform_release_qualification_decision", "platform_release_qualification_asset", "platform_release_qualification"} {
		expect(t, s.DB, 0, `SELECT count(*) FROM "`+table+`" WHERE "organizationId"='a'`)
		want := 1
		if table == "platform_release_qualification" {
			want = 2
		}
		expect(t, s.DB, want, `SELECT count(*) FROM "`+table+`" WHERE "organizationId"='b'`)
	}
	if len(o.deleted) != 3 || !slices.Contains(o.deleted, "org/a/asset-a") || !slices.Contains(o.deleted, "org/a/kit-artifact") || !slices.Contains(o.deleted, "org/a/kit-export") {
		t.Fatalf("deleted: %v", o.deleted)
	}
}
func communication(t *testing.T, s *Store) {
	exec(t, s.DB, `INSERT INTO release(id,"organizationId",title,"benefitStatement","updatedAt") VALUES('r','a','Title','Benefit',now())`)
	exec(t, s.DB, `INSERT INTO release_document(id,"organizationId","releaseId",revision,"frontMatter","bodyMarkdown","updatedAt") VALUES('doc','a','r',1,'{}','<script>unsafe</script>',now())`)
	exec(t, s.DB, `INSERT INTO customer_communication(id,"organizationId","releaseDocumentId",channel,status,"scheduledFor","idempotencyKey","updatedAt") VALUES('comm','a','doc','EMAIL','SCHEDULED',now(),'test',now())`)
	for _, v := range [][3]string{{"one", "a", "one@example.invalid"}, {"two", "a", "two@example.invalid"}, {"foreign", "b", "foreign@example.invalid"}} {
		exec(t, s.DB, `INSERT INTO audience_subscriber(id,"organizationId",email,"updatedAt") VALUES($1,$2,$3,now())`, v[0], v[1], v[2])
	}
}
func TestCommunicationPartialRetryRespectsConsentAndTenant(t *testing.T) {
	s, _ := setup(t)
	communication(t, s)
	calls := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			To      []string          `json:"to"`
			HTML    string            `json:"html"`
			Headers map[string]string `json:"headers"`
		}
		json.NewDecoder(r.Body).Decode(&payload)
		email := payload.To[0]
		calls[email]++
		if !strings.Contains(payload.Headers["List-Unsubscribe"], "/api/unsubscribe?token=") || strings.Contains(payload.HTML, "<script>") {
			t.Error("unsafe email or missing unsubscribe")
		}
		if r.Header.Get("Idempotency-Key") == "" {
			t.Error("missing idempotency key")
		}
		if email == "two@example.invalid" {
			w.WriteHeader(429)
			return
		}
		io.WriteString(w, `{"id":"provider-id"}`)
	}))
	defer server.Close()
	s.Mail = &Mailer{APIKey: "test", From: "test@example.invalid", BaseURL: "https://app.example", SigningSecret: "secret", Endpoint: server.URL}
	if n := run(t, s, "communications"); n != 1 {
		t.Fatalf("delivered %d", n)
	}
	expect(t, s.DB, "SCHEDULED", `SELECT status FROM customer_communication WHERE id='comm'`)
	exec(t, s.DB, `UPDATE audience_subscriber SET "unsubscribedAt"=now() WHERE id='two'`)
	run(t, s, "communications")
	expect(t, s.DB, "DELIVERED", `SELECT status FROM customer_communication WHERE id='comm'`)
	if calls["one@example.invalid"] != 1 || calls["two@example.invalid"] != 1 || calls["foreign@example.invalid"] != 0 {
		t.Fatalf("mail calls: %v", calls)
	}
}
func TestUnknownEmailOutcomeIsNotAutomaticallyRetried(t *testing.T) {
	s, _ := setup(t)
	communication(t, s)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(503) }))
	defer server.Close()
	s.Mail = &Mailer{APIKey: "test", From: "test@example.invalid", BaseURL: "https://app.example", SigningSecret: "secret", Endpoint: server.URL}
	run(t, s, "communications")
	run(t, s, "communications")
	expect(t, s.DB, "FAILED", `SELECT status FROM customer_communication WHERE id='comm'`)
	expect(t, s.DB, "UNKNOWN_DELIVERY", `SELECT "failureCode" FROM communication_attempt WHERE "customerCommunicationId"='comm'`)
	if calls != 1 {
		t.Fatalf("ambiguous send retried: %d", calls)
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func encrypted(key []byte, secret string) string {
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	sealed := gcm.Seal(nil, nonce, []byte(secret), nil)
	tag := sealed[len(sealed)-16:]
	ciphertext := sealed[:len(sealed)-16]
	return base64.RawURLEncoding.EncodeToString(nonce) + "." + base64.RawURLEncoding.EncodeToString(tag) + "." + base64.RawURLEncoding.EncodeToString(ciphertext)
}
func TestAuditDrainsWireFormatAndRetryCeiling(t *testing.T) {
	s, _ := setup(t)
	key := bytes.Repeat([]byte{1}, 32)
	secret := encrypted(key, "drain-secret")
	calls := 0
	exec(t, s.DB, `INSERT INTO audit_drain(id,"organizationId",name,endpoint,"encryptedSigningSecret","updatedAt") VALUES('drain','a','test','https://logs.example/ingest',$1,now())`, secret)
	if err := transaction(context.Background(), s.DB, func(tx *sql.Tx) error {
		return audit(context.Background(), tx, "a", "test", "test", "entity", "SUCCEEDED", nil)
	}); err != nil {
		t.Fatal(err)
	}
	s.Drains = &DrainSender{Key: key, HTTP: &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("x-shots-signature") == "" {
			t.Error("missing signature")
		}
		var payload map[string]any
		json.NewDecoder(r.Body).Decode(&payload)
		if payload["specversion"] != "1.0" {
			t.Error("wrong CloudEvents format")
		}
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
	})}}
	for range 9 {
		// timestamp(3) rounds now() up to half a millisecond into the future.
		exec(t, s.DB, `UPDATE audit_drain_delivery SET "nextAttemptAt"=now()-interval '1 second'`)
		run(t, s, "audit-drains")
	}
	if calls != 8 {
		t.Fatalf("attempt count %d", calls)
	}
	expect(t, s.DB, "FAILED", `SELECT status FROM audit_drain_delivery`)
}
func TestUnsubscribeAndSecretCompatibility(t *testing.T) {
	// Produced independently with Node crypto, matching lib/tenant/unsubscribe-token.ts.
	want := "YTp0ZXN0QGV4YW1wbGUuY29t.XXJ-mSztt2m5K8iEGtD32ZCNf6m5fxoVq4gGk1cy3Fk"

	token := unsubscribeToken("a", "test@example.com", "secret")
	if token != want {
		t.Fatalf("incompatible unsubscribe token: %s", token)
	}
	key := bytes.Repeat([]byte{1}, 32)
	wire := "AAAAAAAAAAAAAAAA.j--kku_fCDphvBshA5qzzw.20f5tRsWcNrwC_cx"
	if secret, err := decryptSecret(key, wire); err != nil || secret != "drain-secret" {
		t.Fatalf("decrypt %q %v", secret, err)
	}
	if _, err := decryptSecret(key, "AA.AA.AA"); err == nil {
		t.Fatal("short nonce accepted")
	}
}
func TestDrainRejectsPrivateAddresses(t *testing.T) {
	sender := NewDrainSender(bytes.Repeat([]byte{1}, 32))
	for _, endpoint := range []string{"http://example.com", "https://127.0.0.1", "https://169.254.169.254", "https://[::1]"} {
		if _, err := sender.send(context.Background(), endpoint, "GENERIC", encrypted(sender.Key, "secret"), []byte(`{}`)); err == nil {
			t.Fatalf("allowed %s", endpoint)
		}
	}
}

type blockingObjects struct{ started, release chan struct{} }

func (o *blockingObjects) RecordDeletion(context.Context, time.Time, string, []byte) error {
	return nil
}

func (o *blockingObjects) Delete(ctx context.Context, org, key string) error {
	close(o.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-o.release:
		return nil
	}
}
func TestConcurrentWorkersDoNotDuplicateOutboxSideEffects(t *testing.T) {
	s, _ := setup(t)
	asset(t, s, "deleted", "a", "DELETED")
	event(t, s, "cleanup", "a", "deleted", "asset.deleted")
	object := &blockingObjects{started: make(chan struct{}), release: make(chan struct{})}
	s.Objects = object
	result := make(chan error, 1)
	go func() { _, err := s.Run(context.Background(), "tenant-outbox"); result <- err }()
	<-object.started
	if n, err := s.Run(context.Background(), "tenant-outbox"); err != nil || n != 0 {
		t.Fatalf("overlapping run: count=%d error=%v", n, err)
	}
	close(object.release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	expect(t, s.DB, 1, `SELECT count(*) FROM audit_log WHERE action='product.outbox_dispatched'`)
}

func TestWithLockWaitAcquiresAfterReleaseAndRespectsCancel(t *testing.T) {
	s, _ := setup(t)
	held := make(chan struct{})
	release := make(chan struct{})
	holderDone := make(chan error, 1)
	go func() {
		_, err := s.WithLock(context.Background(), "wait-test", func(context.Context) (int, error) {
			close(held)
			<-release
			return 1, nil
		})
		holderDone <- err
	}()
	<-held

	cancelCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	calledOnCancel := false
	if _, err := s.WithLockWait(cancelCtx, "wait-test", func(context.Context) (int, error) {
		calledOnCancel = true
		return 1, nil
	}); !errors.Is(err, context.DeadlineExceeded) || calledOnCancel {
		t.Fatalf("cancelled wait: err=%v called=%v", err, calledOnCancel)
	}

	waited := make(chan int, 1)
	go func() {
		n, err := s.WithLockWait(context.Background(), "wait-test", func(context.Context) (int, error) {
			return 42, nil
		})
		if err != nil {
			t.Errorf("WithLockWait failed: %v", err)
		}
		waited <- n
	}()
	time.Sleep(120 * time.Millisecond)
	close(release)
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}
	if got := <-waited; got != 42 {
		t.Fatalf("WithLockWait returned %d, want 42", got)
	}
}
func TestStaleCommunicationsRequireReviewOnlyAfterAttempt(t *testing.T) {
	s, _ := setup(t)
	communication(t, s)
	exec(t, s.DB, `UPDATE customer_communication SET status='PROCESSING',"updatedAt"=now()-interval '16 minutes' WHERE id='comm'`)
	if err := s.recoverCommunications(context.Background()); err != nil {
		t.Fatal(err)
	}
	expect(t, s.DB, "SCHEDULED", `SELECT status FROM customer_communication WHERE id='comm'`)
	exec(t, s.DB, `UPDATE customer_communication SET status='PROCESSING',"updatedAt"=now()-interval '16 minutes' WHERE id='comm'`)
	exec(t, s.DB, `INSERT INTO communication_attempt(id,"organizationId","customerCommunicationId","attemptNumber") VALUES('attempt','a','comm',1)`)
	if err := s.recoverCommunications(context.Background()); err != nil {
		t.Fatal(err)
	}
	expect(t, s.DB, "FAILED", `SELECT status FROM customer_communication WHERE id='comm'`)
	expect(t, s.DB, "UNKNOWN_DELIVERY", `SELECT "failureCode" FROM communication_attempt WHERE id='attempt'`)
}

type onboardingCancels struct{ organizations []string }

func (o *onboardingCancels) Cancel(_ context.Context, organizationID string) error {
	o.organizations = append(o.organizations, organizationID)
	return nil
}

// Abandoned uploads are retired through the asset.deleted outbox; originals
// and provider derivatives stay, even old and unreferenced by any post, since
// a creative may reuse a derivative where the in-use check cannot see it.
func TestAssetCleanupRetiresOnlyUnneededMedia(t *testing.T) {
	s, o := setup(t)
	ctx := context.Background()
	exec(t, s.DB, `INSERT INTO channel_connection (id,"organizationId",provider,"externalAccountId","secretReference","createdByUserId","updatedAt") VALUES ('conn','a','social','ext','KEY','user',now())`)
	exec(t, s.DB, `INSERT INTO content_draft (id,"organizationId",title,body,"plainText","assetIds","channelConnectionIds") VALUES ('draft','a','Draft','[]','','[]','[]')`)
	asset := func(id, status, key, age string) {
		exec(t, s.DB, `INSERT INTO asset (id,"organizationId","objectKey","mediaType",bytes,status,"createdAt","updatedAt") VALUES ($1,'a',$2,'image/png',10,$3::"AssetStatus",now()-$4::interval,now()-$4::interval)`, id, key, status, age)
	}
	post := func(id, status, assetID string) {
		exec(t, s.DB, `INSERT INTO scheduled_post (id,"organizationId","channelConnectionId","contentDraftId","scheduledFor",status,caption,"idempotencyKey","assetIds","updatedAt") VALUES ($1,'a','conn','draft',now(),$2::"ScheduledPostStatus",'c',$1,jsonb_build_array($3::text),now())`, id, status, assetID)
	}
	derived := "org/a/derived/provider-images/"
	asset("stale-pending", "PENDING", "org/a/input/stale-pending/1/a.png", "25 hours")
	asset("fresh-pending", "PENDING", "org/a/input/fresh-pending/1/a.png", "1 hour")
	asset("old-failed", "FAILED", "org/a/input/old-failed/1/a.png", "2 hours")
	// A large upload abandoned partway: its parts are discarded with it.
	exec(t, s.DB, `UPDATE asset SET "uploadId"='upload-1' WHERE id='stale-pending'`)
	asset("original", "UPLOADED", "org/a/input/original/1/a.png", "90 days")
	asset("unused-copy", "UPLOADED", derived+"unused/1/x.png", "31 days")
	asset("queued-copy", "UPLOADED", derived+"queued/1/x.png", "31 days")
	asset("published-copy", "UPLOADED", derived+"published/1/x.png", "31 days")
	asset("cancelled-copy", "UPLOADED", derived+"cancelled/1/x.png", "31 days")
	asset("batch-copy", "UPLOADED", derived+"batch/1/x.png", "31 days")
	post("p1", "SCHEDULED", "queued-copy")
	post("p2", "PUBLISHED", "published-copy")
	post("p3", "CANCELLED", "cancelled-copy")
	exec(t, s.DB, `INSERT INTO social_set (id,"organizationId",name,"publicSlug") VALUES ('set','a','Set','set-a')`)
	exec(t, s.DB, `INSERT INTO content_batch (id,"organizationId","socialSetId",title) VALUES ('batch','a','set','Batch')`)
	exec(t, s.DB, `INSERT INTO content_batch_item (id,"batchId","organizationId","importKey",fingerprint,position,media) VALUES ('item','batch','a','batch-item-import-key','f',0,'[{"assetId":"batch-copy"}]')`)
	if n, err := s.Run(ctx, "asset-cleanup"); err != nil || n != 2 {
		t.Fatalf("cleaned %d err=%v", n, err)
	}
	if n, err := s.Run(ctx, "asset-cleanup"); err != nil || n != 0 {
		t.Fatalf("second run cleaned %d err=%v", n, err)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM asset WHERE "organizationId"='a' AND status='DELETED' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var deleted []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		deleted = append(deleted, id)
	}
	rows.Close()
	if strings.Join(deleted, ",") != "old-failed,stale-pending" {
		t.Fatalf("deleted %v", deleted)
	}
	if _, err := s.Run(ctx, "tenant-outbox"); err != nil {
		t.Fatal(err)
	}
	if len(o.deleted) != 2 {
		t.Fatalf("objects deleted: %v", o.deleted)
	}
	if strings.Join(o.aborted, ",") != "a/org/a/input/stale-pending/1/a.png#upload-1" {
		t.Fatalf("uploads aborted: %v", o.aborted)
	}
}

func TestDrainRetryDelayBounds(t *testing.T) {
	cases := []struct {
		attempts int
		minSec   int
		maxSec   int
	}{
		{0, 22, 38},
		{1, 22, 38},
		{2, 45, 75},
		{8, 2700, 4500},
		{20, 2700, 4500},
	}
	for _, tc := range cases {
		seen := map[int]bool{}
		for range 50 {
			got := drainRetryDelay(tc.attempts)
			if got < tc.minSec || got > tc.maxSec {
				t.Fatalf("drainRetryDelay(%d) = %d, want [%d, %d]", tc.attempts, got, tc.minSec, tc.maxSec)
			}
			seen[got] = true
		}
		if len(seen) < 2 {
			t.Fatalf("drainRetryDelay(%d) produced no jitter spread", tc.attempts)
		}
	}
}

func TestSweepStaleLaunchRunsQueryInvariantsAndNilDB(t *testing.T) {
	var nilStore *Store
	if n, err := nilStore.SweepStaleLaunchRuns(context.Background()); err != nil || n != 0 {
		t.Fatalf("nil store: n=%d err=%v", n, err)
	}
	if n, err := (&Store{}).SweepStaleLaunchRuns(context.Background()); err != nil || n != 0 {
		t.Fatalf("nil db: n=%d err=%v", n, err)
	}

	cte, updateClause, ok := strings.Cut(sweepStaleLaunchRunsQuery, "UPDATE launch_run")
	if !ok {
		t.Fatalf("missing UPDATE launch_run clause in %s", sweepStaleLaunchRunsQuery)
	}
	if !strings.Contains(cte, "FOR UPDATE SKIP LOCKED") {
		t.Fatalf("CTE must lock candidates with FOR UPDATE SKIP LOCKED: %s", cte)
	}
	for _, want := range []string{
		`status = 'RUNNING'`,
		`"heartbeatAt" IS NOT NULL AND "heartbeatAt" < $1`,
		`"heartbeatAt" IS NULL AND "startedAt" < $2`,
	} {
		if !strings.Contains(cte, want) {
			t.Errorf("CTE missing predicate %q", want)
		}
		if !strings.Contains(updateClause, want) {
			t.Errorf("outer UPDATE WHERE missing predicate %q (needed to prevent clobbering concurrent HeartbeatLaunchRun)", want)
		}
	}
}

func TestSweepStaleLaunchRuns(t *testing.T) {
	s, _ := setup(t)
	exec(t, s.DB, `INSERT INTO launch_run(id,"organizationId",kind,status,"startedAt","heartbeatAt") VALUES
		('stale-hb','a','agent','RUNNING',now()-interval '5 minutes',now()-interval '3 minutes'),
		('stale-no-hb','a','agent','RUNNING',now()-interval '25 minutes',NULL),
		('fresh-hb','a','agent','RUNNING',now()-interval '30 minutes',now()-interval '30 seconds'),
		('fresh-no-hb','a','agent','RUNNING',now()-interval '5 minutes',NULL),
		('already-done','a','agent','SUCCEEDED',now()-interval '1 hour',now()-interval '1 hour')`)
	if n := run(t, s, "launch-runs"); n != 2 {
		t.Fatalf("swept %d stale launch runs, want 2", n)
	}
	expect(t, s.DB, "FAILED", `SELECT status FROM launch_run WHERE id='stale-hb'`)
	expect(t, s.DB, "FAILED", `SELECT status FROM launch_run WHERE id='stale-no-hb'`)
	expect(t, s.DB, "RUNNING", `SELECT status FROM launch_run WHERE id='fresh-hb'`)
	expect(t, s.DB, "RUNNING", `SELECT status FROM launch_run WHERE id='fresh-no-hb'`)
	expect(t, s.DB, "SUCCEEDED", `SELECT status FROM launch_run WHERE id='already-done'`)
	if n := run(t, s, "launch-runs"); n != 0 {
		t.Fatalf("second sweep affected %d rows, want 0", n)
	}
}
