package publishing

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/publicationattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/lucsky/cuid"
)

func openPublishingGraphTestDB(t *testing.T) (*database.Database, string, string) {
	t.Helper()
	url := os.Getenv("PUBLISHING_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var databaseName string
	if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&databaseName); err != nil || !strings.Contains(databaseName, "test") {
		t.Fatalf("refusing database %q: %v", databaseName, err)
	}
	id := cuid.New()
	org, user := "pgraph_org_"+id, "pgraph_user_"+id
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO "user" (id,name,email,"emailVerified","createdAt","updatedAt") VALUES ($1,'Graph',$2,true,now(),now())`, user, id+"@example.test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.SQL.ExecContext(ctx, `DELETE FROM "user" WHERE id=$1`, user) })
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO organization (id,name,slug,"createdAt") VALUES ($1,'Graph',$2,now())`, org, "pgraph-"+id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.SQL.ExecContext(ctx, `DELETE FROM organization WHERE id=$1`, org) })
	return db, org, user
}

func TestPublishingNamedAttemptsAndForUpdateReleaseStalled(t *testing.T) {
	db, org, user := openPublishingGraphTestDB(t)
	ctx := context.Background()
	sysCtx := tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{Reason: "test:publishing-graph-eager"})
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.SQL.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}

	connID := cuid.New()
	draftID := cuid.New()
	postRequeueID := cuid.New()
	postUnknownID := cuid.New()
	exec(`INSERT INTO channel_connection (id,"organizationId",provider,"externalAccountId",platform,"providerSettings","secretReference",status,"createdByUserId","createdAt","updatedAt") VALUES ($1,$2,'social','ext-stall','x','{}'::jsonb,'SOCIAL_API_KEY','ACTIVE',$3,now(),now())`, connID, org, user)
	exec(`INSERT INTO content_draft (id,"organizationId",title,body,"plainText","assetIds","channelConnectionIds","createdAt","updatedAt") VALUES ($1,$2,'D','[]'::jsonb,'hello','[]'::jsonb,'[]'::jsonb,now(),now())`, draftID, org)
	exec(`INSERT INTO scheduled_post (id,"organizationId","contentDraftId","channelConnectionId","scheduledFor",status,caption,"idempotencyKey","triggerRunId","createdAt","updatedAt") VALUES ($1,$2,$3,$4,now(),'PROCESSING','requeue me',$5,'run-requeue',now(),now())`, postRequeueID, org, draftID, connID, "idem-"+postRequeueID)
	exec(`INSERT INTO scheduled_post (id,"organizationId","contentDraftId","channelConnectionId","scheduledFor",status,caption,"idempotencyKey","triggerRunId","createdAt","updatedAt") VALUES ($1,$2,$3,$4,now(),'PROCESSING','unknown me',$5,'run-unknown',now(),now())`, postUnknownID, org, draftID, connID, "idem-"+postUnknownID)

	// Seed 1 completed FAILED attempt + 1 open attempt on postUnknownID.
	failedAttID := cuid.New()
	openAttID := cuid.New()
	exec(`INSERT INTO publication_attempt (id,"organizationId","scheduledPostId","attemptNumber","startedAt","completedAt",outcome,"failureCode") VALUES ($1,$2,$3,1,now()-interval '2 minutes',now()-interval '1 minute','FAILED','429')`, failedAttID, org, postUnknownID)
	exec(`INSERT INTO publication_attempt (id,"organizationId","scheduledPostId","attemptNumber","startedAt") VALUES ($1,$2,$3,2,now())`, openAttID, org, postUnknownID)

	// Verify WithNamedAttempts loads distinct filtered slices in a single query.
	loaded, err := db.Client.ScheduledPost.Query().
		Where(scheduledpost.ID(postUnknownID)).
		WithNamedAttempts("failed", func(q *ent.PublicationAttemptQuery) {
			q.Where(publicationattempt.OutcomeEQ(publicationattempt.OutcomeFAILED))
		}).
		WithNamedAttempts("open", func(q *ent.PublicationAttemptQuery) {
			q.Where(publicationattempt.CompletedAtIsNil())
		}).
		Only(sysCtx)
	if err != nil {
		t.Fatalf("WithNamedAttempts query: %v", err)
	}
	failedSlice, err := loaded.NamedAttempts("failed")
	if err != nil || len(failedSlice) != 1 || failedSlice[0].ID != failedAttID {
		t.Fatalf("named failed attempts = %+v err=%v", failedSlice, err)
	}
	openSlice, err := loaded.NamedAttempts("open")
	if err != nil || len(openSlice) != 1 || openSlice[0].ID != openAttID {
		t.Fatalf("named open attempts = %+v err=%v", openSlice, err)
	}

	repo := NewRepository(db.Client)

	// ReleaseStalled with no open attempt -> requeued via native ForUpdate + WithNamedAttempts.
	outcome, err := repo.ReleaseStalled(ctx, postRequeueID, "run-requeue")
	if err != nil || outcome != "requeued" {
		t.Fatalf("ReleaseStalled(requeue) = %q, %v", outcome, err)
	}
	requeuedPost, err := db.Client.ScheduledPost.Get(sysCtx, postRequeueID)
	if err != nil || requeuedPost.Status != scheduledpost.StatusSCHEDULED || requeuedPost.TriggerRunID != nil {
		t.Fatalf("requeued post state = %+v err=%v", requeuedPost, err)
	}

	// ReleaseStalled with an open attempt -> unknown_delivery and open attempt closed.
	outcome, err = repo.ReleaseStalled(ctx, postUnknownID, "run-unknown")
	if err != nil || outcome != "unknown_delivery" {
		t.Fatalf("ReleaseStalled(unknown) = %q, %v", outcome, err)
	}
	unknownPost, err := db.Client.ScheduledPost.Get(sysCtx, postUnknownID)
	if err != nil || unknownPost.Status != scheduledpost.StatusUNKNOWN_DELIVERY {
		t.Fatalf("unknown post state = %+v err=%v", unknownPost, err)
	}
	closedAttempt, err := db.Client.PublicationAttempt.Get(sysCtx, openAttID)
	if err != nil || closedAttempt.CompletedAt == nil || closedAttempt.Outcome == nil || *closedAttempt.Outcome != publicationattempt.OutcomeFAILED {
		t.Fatalf("open attempt not closed: %+v err=%v", closedAttempt, err)
	}
}

func TestPublishingLoadPublishJobAndPlanAutomationsNativeEdges(t *testing.T) {
	db, org, user := openPublishingGraphTestDB(t)
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.SQL.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}

	setID := cuid.New()
	otherSetID := cuid.New()
	connID := cuid.New()
	draftID := cuid.New()
	postID := cuid.New()
	exec(`INSERT INTO social_set (id,"organizationId",name,"publicSlug","createdAt","updatedAt") VALUES ($1,$2,'Set A',$3,now(),now())`, setID, org, "seta-"+setID)
	exec(`INSERT INTO social_set (id,"organizationId",name,"publicSlug","createdAt","updatedAt") VALUES ($1,$2,'Set B',$3,now(),now())`, otherSetID, org, "setb-"+otherSetID)
	exec(`INSERT INTO channel_connection (id,"organizationId",provider,"externalAccountId",platform,"providerSettings","secretReference",status,"socialSetId","createdByUserId","createdAt","updatedAt") VALUES ($1,$2,'social','ext-job','x','{}'::jsonb,'SOCIAL_API_KEY','ACTIVE',$3,$4,now(),now())`, connID, org, setID, user)
	exec(`INSERT INTO content_draft_settings ("organizationId","postingSlots","requireApproval","updatedAt") VALUES ($1,'[]'::jsonb,true,now())`, org)
	exec(`INSERT INTO content_draft (id,"organizationId",title,body,"plainText","assetIds","channelConnectionIds","reviewStatus","socialSetId","createdAt","updatedAt") VALUES ($1,$2,'D','[]'::jsonb,'hello','[]'::jsonb,'[]'::jsonb,'approved',$3,now(),now())`, draftID, org, setID)
	exec(`INSERT INTO scheduled_post (id,"organizationId","contentDraftId","channelConnectionId","socialSetId","scheduledFor",status,caption,"idempotencyKey","triggerRunId","createdAt","updatedAt") VALUES ($1,$2,$3,$4,$5,now(),'PROCESSING','job caption',$6,'run-job',now(),now())`, postID, org, draftID, connID, setID, "idem-"+postID)

	recordedClient, recorder := dbtest.NewRecordedClient(db)
	repo := NewRepository(recordedClient)

	// LoadPublishJob eager-loads ChannelConnection + ContentDraft cleanly within budget.
	recorder.Reset()
	job, err := repo.LoadPublishJob(ctx, postID, "run-job")
	if err != nil {
		t.Fatalf("LoadPublishJob(approved): %v", err)
	}
	if !job.WorkspaceActive || job.Ineligible != "" || job.Connection == nil || job.Connection.ID != connID {
		t.Fatalf("unexpected publish job: %+v", job)
	}
	recorder.AssertBudget(t, dbtest.QueryBudget{
		Name:             "LoadPublishJobDraft",
		MaxQueries:       6,
		MaxDuplicates:    2,
		MaxTotalDuration: 500 * time.Millisecond,
		MaxSingleQuery:   200 * time.Millisecond,
	})

	// Sending draft back to changes_requested is detected via eager-loaded ContentDraft edge.
	exec(`UPDATE content_draft SET "reviewStatus"='changes_requested' WHERE id=$1`, draftID)
	jobSentBack, err := repo.LoadPublishJob(ctx, postID, "run-job")
	if err != nil {
		t.Fatalf("LoadPublishJob(changes_requested): %v", err)
	}
	if jobSentBack.WorkspaceActive || jobSentBack.Ineligible != FailureChangesRequested {
		t.Fatalf("expected FailureChangesRequested, got active=%v ineligible=%q", jobSentBack.WorkspaceActive, jobSentBack.Ineligible)
	}

	// PlanAutomations uses native ForUpdate traversal on ChannelConnection.
	due := time.Now().UTC().Add(10 * time.Minute)
	statuses, err := repo.PlanAutomations(ctx, org, postID, []AutomationReceipt{
		{Key: "retweet:1", Kind: "retweet", DueAt: due},
	})
	if err != nil || statuses["retweet:1"] != "pending" {
		t.Fatalf("PlanAutomations = %+v err=%v", statuses, err)
	}

	// Moving connection to another social set prevents acquiring new automations.
	exec(`UPDATE channel_connection SET "socialSetId"=$2 WHERE id=$1`, connID, otherSetID)
	movedStatuses, err := repo.PlanAutomations(ctx, org, postID, []AutomationReceipt{
		{Key: "plug:1", Kind: "plug", DueAt: due},
	})
	if err != nil || len(movedStatuses) != 0 {
		t.Fatalf("moved PlanAutomations = %+v err=%v", movedStatuses, err)
	}
}
