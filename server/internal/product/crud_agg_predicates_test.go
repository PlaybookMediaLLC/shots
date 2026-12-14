package product

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/evidenceclearance"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/evidencesource"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/evidenceversion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourcebinding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourceobservation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/modifiers"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releasefacts"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/workspaceplan"
	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

func seedCrudAggOrg(t *testing.T, db *database.Database, prefix string) (orgID, userID, sessionID string, actor Actor) {
	t.Helper()
	ctx := context.Background()
	id := cuid.New()
	userID = prefix + "_user_" + id
	orgID = prefix + "_org_" + id
	sessionID = prefix + "_sess_" + id

	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO "user" (id,name,email,"emailVerified","createdAt","updatedAt") VALUES ($1,$2,$3,true,now(),now())`, []any{userID, prefix + " Owner", prefix + "-" + id + "@example.test"}},
		{`INSERT INTO organization (id,name,slug,"createdAt") VALUES ($1,$2,$3,now())`, []any{orgID, prefix + " Workspace", prefix + "-" + id}},
		{`INSERT INTO session (id,"expiresAt",token,"createdAt","updatedAt","userId","activeOrganizationId") VALUES ($1,now()+interval '1 hour',$2,now(),now(),$3,$4)`, []any{sessionID, prefix + "_tok_" + id, userID, orgID}},
		{`INSERT INTO member (id,"organizationId","userId",role,"createdAt") VALUES ($1,$2,$3,'owner',now())`, []any{prefix + "_mem_" + id, orgID, userID}},
	} {
		if _, err := db.SQL.ExecContext(ctx, stmt.q, stmt.args...); err != nil {
			t.Fatalf("seed %s: %v", prefix, err)
		}
	}
	t.Cleanup(func() {
		_, _ = db.SQL.ExecContext(context.Background(), `DELETE FROM organization WHERE id=$1`, orgID)
		_, _ = db.SQL.ExecContext(context.Background(), `DELETE FROM "user" WHERE id=$1`, userID)
	})
	actor = Actor{
		OrganizationID: orgID,
		UserID:         userID,
		SessionID:      sessionID,
		RequestID:      prefix + "_req_" + id,
	}
	return orgID, userID, sessionID, actor
}

func TestEntQLFilterCompilerLiveDB(t *testing.T) {
	db := openQueryPerfDB(t)
	ctx := context.Background()

	orgA, userA, _, actorA := seedCrudAggOrg(t, db, "entqla")
	orgB, _, _, actorB := seedCrudAggOrg(t, db, "entqlb")

	repo := NewConfiguration(db.Client)
	subscribe(t, ctx, repo, orgA, "pro")
	subscribe(t, ctx, repo, orgB, "pro")

	ctxA := ensureActorViewer(ctx, actorA)
	ctxB := ensureActorViewer(ctx, actorB)

	// Seed Release, Campaign, ContentDraft, AuditLog in both orgA and orgB.
	relA1, err := repo.CreateRelease(ctx, actorA, CreateReleaseInput{
		Title:            "Alpha Launch v1.0",
		BenefitStatement: "Delivers native Ent filtering.",
		IdempotencyKey:   "entql-rel-a1-" + cuid.New(),
	})
	if err != nil {
		t.Fatalf("CreateRelease A1: %v", err)
	}
	relA2, err := repo.CreateRelease(ctx, actorA, CreateReleaseInput{
		Title:            "Beta Archive v2.0",
		BenefitStatement: "Archived release.",
		IdempotencyKey:   "entql-rel-a2-" + cuid.New(),
	})
	if err != nil {
		t.Fatalf("CreateRelease A2: %v", err)
	}
	if err := db.Client.Release.UpdateOneID(relA2.Release.ID).SetStatus(release.StatusARCHIVED).Exec(ctxA); err != nil {
		t.Fatalf("archive relA2: %v", err)
	}
	if _, err := repo.CreateRelease(ctx, actorB, CreateReleaseInput{
		Title:            "Alpha Launch v1.0",
		BenefitStatement: "Cross-tenant release must never leak.",
		IdempotencyKey:   "entql-rel-b1-" + cuid.New(),
	}); err != nil {
		t.Fatalf("CreateRelease B1: %v", err)
	}

	campA, err := repo.CreateCampaign(ctx, actorA, CreateCampaignInput{
		Name:      "Alpha Launch Campaign",
		Objective: "Promote v1.0 launch.",
		ReleaseID: &relA1.Release.ID,
	})
	if err != nil {
		t.Fatalf("CreateCampaign A: %v", err)
	}
	if _, err := repo.CreateCampaign(ctx, actorB, CreateCampaignInput{
		Name:      "Alpha Launch Campaign",
		Objective: "Other tenant campaign.",
	}); err != nil {
		t.Fatalf("CreateCampaign B: %v", err)
	}

	// Seed ContentDraft in orgA and orgB.
	draftA, err := db.Client.ContentDraft.Create().
		SetID(cuid.New()).
		SetOrganizationID(orgA).
		SetTitle("Alpha Draft Title").
		SetBody([]any{}).
		SetPlainText("Alpha draft body text").
		SetAssetIds([]string{}).
		SetChannelConnectionIds([]string{}).
		SetCampaignID(campA.ID).
		Save(ctxA)
	if err != nil {
		t.Fatalf("create draftA: %v", err)
	}
	if _, err := db.Client.ContentDraft.Create().
		SetID(cuid.New()).
		SetOrganizationID(orgB).
		SetTitle("Alpha Draft Title").
		SetBody([]any{}).
		SetPlainText("Cross-tenant draft").
		SetAssetIds([]string{}).
		SetChannelConnectionIds([]string{}).
		Save(ctxB); err != nil {
		t.Fatalf("create draftB: %v", err)
	}

	// 1. Release EntQL filter + active composable predicate (orgA only).
	relQuery := db.Client.Release.Query().Where(ReleaseActive())
	if err := ApplyEntQLFilter(relQuery.Filter(), FilterEntityRelease, []FilterRule{
		{Field: "status", Op: FilterOpEQ, Value: "DRAFT"},
		{Field: "title", Op: FilterOpContainsFold, Value: "alpha launch"},
	}); err != nil {
		t.Fatalf("ApplyEntQLFilter release: %v", err)
	}
	gotRels, err := relQuery.All(ctxA)
	if err != nil {
		t.Fatalf("query releases: %v", err)
	}
	if len(gotRels) != 1 || gotRels[0].ID != relA1.Release.ID || gotRels[0].OrganizationID != orgA {
		t.Fatalf("got releases %+v, want only %s in %s", gotRels, relA1.Release.ID, orgA)
	}

	// 2. Campaign EntQL filter (orgA only).
	campQuery := db.Client.Campaign.Query().Where(CampaignActive())
	if err := ApplyEntQLFilter(campQuery.Filter(), FilterEntityCampaign, []FilterRule{
		{Field: "release_id", Op: FilterOpEQ, Value: relA1.Release.ID},
		{Field: "name", Op: FilterOpContainsFold, Value: "alpha"},
	}); err != nil {
		t.Fatalf("ApplyEntQLFilter campaign: %v", err)
	}
	gotCamps, err := campQuery.All(ctxA)
	if err != nil {
		t.Fatalf("query campaigns: %v", err)
	}
	if len(gotCamps) != 1 || gotCamps[0].ID != campA.ID || gotCamps[0].OrganizationID != orgA {
		t.Fatalf("got campaigns %+v, want only %s", gotCamps, campA.ID)
	}

	// 3. ContentDraft EntQL filter (orgA only).
	draftQuery := db.Client.ContentDraft.Query().Where(ContentDraftActive())
	if err := ApplyEntQLFilter(draftQuery.Filter(), FilterEntityContentDraft, []FilterRule{
		{Field: "campaign_id", Op: FilterOpEQ, Value: campA.ID},
		{Field: "title", Op: FilterOpContainsFold, Value: "alpha draft"},
	}); err != nil {
		t.Fatalf("ApplyEntQLFilter content_draft: %v", err)
	}
	gotDrafts, err := draftQuery.All(ctxA)
	if err != nil {
		t.Fatalf("query drafts: %v", err)
	}
	if len(gotDrafts) != 1 || gotDrafts[0].ID != draftA.ID || gotDrafts[0].OrganizationID != orgA {
		t.Fatalf("got drafts %+v, want only %s", gotDrafts, draftA.ID)
	}

	// 4. AuditLog EntQL filter + date range predicate (orgA only).
	start := time.Now().UTC().Add(-10 * time.Minute)
	end := time.Now().UTC().Add(10 * time.Minute)
	rangePred, ok, err := AuditLogCreatedBetween(DateRange{Start: &start, End: &end})
	if err != nil || !ok {
		t.Fatalf("AuditLogCreatedBetween: ok=%v err=%v", ok, err)
	}
	auditQuery := db.Client.AuditLog.Query().Where(rangePred, AuditLogSucceeded())
	if err := ApplyEntQLFilter(auditQuery.Filter(), FilterEntityAuditLog, []FilterRule{
		{Field: "action", Op: FilterOpEQ, Value: "product.release_created"},
		{Field: "actor_user_id", Op: FilterOpEQ, Value: userA},
	}); err != nil {
		t.Fatalf("ApplyEntQLFilter audit_log: %v", err)
	}
	gotAudits, err := auditQuery.All(ctxA)
	if err != nil {
		t.Fatalf("query audit logs: %v", err)
	}
	if len(gotAudits) != 2 {
		t.Fatalf("got %d audit logs for orgA release creations, want 2", len(gotAudits))
	}
	for _, a := range gotAudits {
		if a.OrganizationID != orgA {
			t.Fatalf("cross-tenant audit log leaked: got org %s, want %s", a.OrganizationID, orgA)
		}
	}
}

func TestRefactoredCRUDAggregationsAndLocksLiveDB(t *testing.T) {
	db := openQueryPerfDB(t)
	ctx := context.Background()

	orgID, userID, _, actor := seedCrudAggOrg(t, db, "crudagg")
	repo := NewConfiguration(db.Client)
	subscribe(t, ctx, repo, orgID, "pro")
	actorCtx := ensureActorViewer(ctx, actor)

	// 1. workspaceplan.LockWorkspace (native Ent ForUpdate).
	if err := database.WithTx(actorCtx, db.Client, func(tx *ent.Tx) error {
		found, err := workspaceplan.LockWorkspace(actorCtx, tx, orgID)
		if err != nil {
			return err
		}
		if !found {
			t.Fatalf("LockWorkspace(%s) = false, want true", orgID)
		}
		missing, err := workspaceplan.LockWorkspace(withSystemViewer(ctx, "test:lock-missing"), tx, "org_does_not_exist_"+cuid.New())
		if err != nil {
			return err
		}
		if missing {
			t.Fatalf("LockWorkspace(missing) = true, want false")
		}
		return nil
	}); err != nil {
		t.Fatalf("LockWorkspace tx: %v", err)
	}

	// 2. SetWorkspaceExperiment (native Ent OnConflictColumns DoNothing + ForUpdate).
	if _, err := repo.SetWorkspaceExperiment(ctx, actor, ExperimentDraftTags, true); err != nil {
		t.Fatalf("SetWorkspaceExperiment disable (fresh insert): %v", err)
	}
	states, err := repo.SetWorkspaceExperiment(ctx, actor, ExperimentDraftTags, false)
	if err != nil {
		t.Fatalf("SetWorkspaceExperiment re-enable (conflict do nothing): %v", err)
	}
	if len(states) == 0 {
		t.Fatal("expected non-empty experiment states")
	}

	// 3. Credits: GrantWorkspaceCredits (WithTx + replay), creditBalance (CoalesceSum), drawCredits (ForUpdate Select Scan).
	sysCtx := withSystemViewer(ctx, "test:credits")
	emptyBal, err := repo.creditBalance(sysCtx, orgID)
	if err != nil || emptyBal != 0 {
		t.Fatalf("initial creditBalance = (%d, %v), want (0, nil)", emptyBal, err)
	}
	grant1, err := repo.GrantWorkspaceCredits(ctx, CreditGrantInput{
		OrganizationID: orgID, Provider: "stripe", Reference: "cs_1_" + cuid.New(), Credits: 100,
	})
	if err != nil || grant1.Balance != 100 || grant1.Replayed {
		t.Fatalf("grant1 = (%+v, %v), want balance=100 replayed=false", grant1, err)
	}
	grant2Ref := "cs_2_" + cuid.New()
	grant2, err := repo.GrantWorkspaceCredits(ctx, CreditGrantInput{
		OrganizationID: orgID, Provider: "stripe", Reference: grant2Ref, Credits: 50,
	})
	if err != nil || grant2.Balance != 150 || grant2.Replayed {
		t.Fatalf("grant2 = (%+v, %v), want balance=150 replayed=false", grant2, err)
	}
	replay, err := repo.GrantWorkspaceCredits(ctx, CreditGrantInput{
		OrganizationID: orgID, Provider: "stripe", Reference: grant2Ref, Credits: 50,
	})
	if err != nil || replay.Balance != 150 || !replay.Replayed {
		t.Fatalf("replay = (%+v, %v), want balance=150 replayed=true", replay, err)
	}
	taken, rem, err := repo.drawCredits(sysCtx, orgID, 120)
	if err != nil || taken != 120 || rem != 30 {
		t.Fatalf("drawCredits(120) = (%d, %d, %v), want (120, 30, nil)", taken, rem, err)
	}
	balAfter, err := repo.creditBalance(sysCtx, orgID)
	if err != nil || balAfter != 30 {
		t.Fatalf("creditBalance after draw = (%d, %v), want (30, nil)", balAfter, err)
	}
	taken2, rem2, err := repo.drawCredits(sysCtx, orgID, 999)
	if err != nil || taken2 != 30 || rem2 != 0 {
		t.Fatalf("drawCredits(999 overrun) = (%d, %d, %v), want (30, 0, nil)", taken2, rem2, err)
	}

	// 4. ContentBatch item counts via native Ent GroupBy + Count.
	set, err := repo.CreateSocialSet(ctx, actor, SocialSetInput{Name: "Batch Set"})
	if err != nil {
		t.Fatalf("CreateSocialSet: %v", err)
	}
	batch1, err := repo.CreateContentBatch(ctx, actor, ContentBatchInput{SocialSetID: set.ID, Title: "Batch 1"})
	if err != nil {
		t.Fatalf("CreateContentBatch 1: %v", err)
	}
	batch2, err := repo.CreateContentBatch(ctx, actor, ContentBatchInput{SocialSetID: set.ID, Title: "Batch 2 Empty"})
	if err != nil {
		t.Fatalf("CreateContentBatch 2: %v", err)
	}
	if _, err := repo.AddContentBatchItems(ctx, actor, batch1.ID, []ContentBatchItemInput{
		{ImportKey: "import_key_one_123456", Caption: "Item 1"},
		{ImportKey: "import_key_two_123456", Caption: "Item 2"},
	}); err != nil {
		t.Fatalf("AddContentBatchItems: %v", err)
	}
	batches, err := repo.ListContentBatches(ctx, actor)
	if err != nil {
		t.Fatalf("ListContentBatches: %v", err)
	}
	gotBatchCounts := map[string]int{}
	for _, b := range batches {
		gotBatchCounts[b.ID] = b.ItemCount
	}
	if gotBatchCounts[batch1.ID] != 2 || gotBatchCounts[batch2.ID] != 0 {
		t.Fatalf("batch counts = %v, want batch1=2 batch2=0", gotBatchCounts)
	}

	// 5. AttributionEvent GroupBy(source) + Count in GetAttributionSummary.
	for i, src := range []string{"x", "x", "linkedin"} {
		if _, err := db.Client.AttributionEvent.Create().
			SetID(cuid.New()).
			SetOrganizationID(orgID).
			SetSource(src).
			SetExternalUserRef("ext_" + cuid.New() + "_" + string(rune('a'+i))).
			Save(actorCtx); err != nil {
			t.Fatalf("create attribution event %d: %v", i, err)
		}
	}
	attrSummary, err := repo.GetAttributionSummary(ctx, actor, 30)
	if err != nil {
		t.Fatalf("GetAttributionSummary: %v", err)
	}
	if attrSummary.AttributedSignups != 3 || attrSummary.SignupsBySource["x"] != 2 || attrSummary.SignupsBySource["linkedin"] != 1 {
		t.Fatalf("GetAttributionSummary = %+v, want total=3 x=2 linkedin=1", attrSummary)
	}

	// 6. EvidenceClearance DistinctOn + WhereTextArrayAny.
	relCreated, err := repo.CreateRelease(ctx, actor, CreateReleaseInput{
		Title:            "Clearance Release",
		BenefitStatement: "Tests DistinctOn evidence clearance lookup.",
		IdempotencyKey:   "crudagg-rel-" + cuid.New(),
	})
	if err != nil {
		t.Fatalf("CreateRelease: %v", err)
	}
	evSrcID := cuid.New()
	evVerID := cuid.New()
	if _, err := db.Client.EvidenceSource.Create().
		SetID(evSrcID).
		SetOrganizationID(orgID).
		SetKind(evidencesource.KindTEXT).
		SetIdentitySha256(strings.Repeat("a", 64)).
		Save(actorCtx); err != nil {
		t.Fatalf("create EvidenceSource: %v", err)
	}
	if _, err := db.Client.EvidenceVersion.Create().
		SetID(evVerID).
		SetOrganizationID(orgID).
		SetSourceID(evSrcID).
		SetVersion(1).
		SetFormat(evidenceversion.FormatTEXT).
		SetOrigin(evidenceversion.OriginHUMAN).
		SetRawSha256(strings.Repeat("b", 64)).
		SetNormalizedSha256(strings.Repeat("c", 64)).
		SetNormalizationVersion("v1").
		SetNormalizedText("Ships cleanly").
		SetObservedAt(time.Now().UTC()).
		SetAuthorID(userID).
		Save(actorCtx); err != nil {
		t.Fatalf("create EvidenceVersion: %v", err)
	}
	olderAt := time.Now().UTC().Add(-2 * time.Minute)
	newerAt := time.Now().UTC().Add(-1 * time.Minute)
	oldClr, err := db.Client.EvidenceClearance.Create().
		SetID(cuid.New()).
		SetOrganizationID(orgID).
		SetEvidenceVersionID(evVerID).
		SetAudienceIds([]string{"public"}).
		SetHumanUserID(userID).
		SetSessionID(actor.SessionID).
		SetReason("old").
		SetCreatedAt(olderAt).
		Save(actorCtx)
	if err != nil {
		t.Fatalf("create older clearance: %v", err)
	}
	newClr, err := db.Client.EvidenceClearance.Create().
		SetID(cuid.New()).
		SetOrganizationID(orgID).
		SetEvidenceVersionID(evVerID).
		SetAudienceIds([]string{"public"}).
		SetHumanUserID(userID).
		SetSessionID(actor.SessionID).
		SetReason("new").
		SetCreatedAt(newerAt).
		Save(actorCtx)
	if err != nil {
		t.Fatalf("create newer clearance: %v", err)
	}
	distinctIDs, err := db.Client.EvidenceClearance.Query().
		Where(evidenceclearance.OrganizationID(orgID)).
		Order(
			ent.Asc(evidenceclearance.FieldEvidenceVersionID),
			ent.Desc(evidenceclearance.FieldCreatedAt),
			ent.Desc(evidenceclearance.FieldID),
		).
		Select(evidenceclearance.FieldID).
		Modify(
			modifiers.WhereTextArrayAny(evidenceclearance.FieldEvidenceVersionID, []string{evVerID}),
			modifiers.DistinctOn(evidenceclearance.FieldEvidenceVersionID),
		).
		Strings(actorCtx)
	if err != nil {
		t.Fatalf("DistinctOn clearance query: %v", err)
	}
	if len(distinctIDs) != 1 || distinctIDs[0] != newClr.ID || distinctIDs[0] == oldClr.ID {
		t.Fatalf("DistinctOn clearance IDs = %v, want [%s] (not %s)", distinctIDs, newClr.ID, oldClr.ID)
	}

	// 7. UpdateRelease + mutableReleaseCampaigns (ForKeyShare, ForUpdate, ForNoKeyUpdate).
	linkedCamp, err := repo.CreateCampaign(ctx, actor, CreateCampaignInput{
		Name:      "Linked Release Campaign",
		Objective: "Verify mutableReleaseCampaigns ForNoKeyUpdate.",
		ReleaseID: &relCreated.Release.ID,
	})
	if err != nil {
		t.Fatalf("CreateCampaign: %v", err)
	}
	newTitle := "Clearance Release Updated"
	updatedRel, err := repo.UpdateRelease(ctx, actor, relCreated.Release.ID, UpdateReleaseInput{
		Title: OptionalValue[string]{Set: true, Value: &newTitle},
	})
	if err != nil || updatedRel.Title != newTitle {
		t.Fatalf("UpdateRelease = (%+v, %v), want title %q", updatedRel, err, newTitle)
	}

	// 8. Launch specs, plans, and runs (ForUpdate, ForKeyShare, WithTx, withClient).
	spec, err := repo.SaveLaunchSpec(ctx, actor, relCreated.Release.ID, SaveLaunchSpecInput{
		Origin:        "human",
		Content:       json.RawMessage(`{"summary":"Launch spec v1"}`),
		ChangeSummary: "initial spec",
	})
	if err != nil {
		t.Fatalf("SaveLaunchSpec: %v", err)
	}
	approvedSpec, err := repo.ApproveLaunchSpec(ctx, actor, spec.ID)
	if err != nil || approvedSpec.Status != "APPROVED" {
		t.Fatalf("ApproveLaunchSpec = (%+v, %v), want APPROVED", approvedSpec, err)
	}
	plan, err := repo.SaveLaunchPlan(ctx, actor, linkedCamp.ID, SaveLaunchPlanInput{
		Origin:        "human",
		Content:       json.RawMessage(`{"channels":["x"]}`),
		SpecID:        &spec.ID,
		ChangeSummary: "initial plan",
	})
	if err != nil {
		t.Fatalf("SaveLaunchPlan: %v", err)
	}
	approvedPlan, err := repo.ApproveLaunchPlan(ctx, actor, plan.ID)
	if err != nil || approvedPlan.Status != "APPROVED" {
		t.Fatalf("ApproveLaunchPlan = (%+v, %v), want APPROVED", approvedPlan, err)
	}
	run, err := repo.StartLaunchRun(ctx, actor, linkedCamp.ID, "spec")
	if err != nil {
		t.Fatalf("StartLaunchRun: %v", err)
	}
	if err := repo.FinishLaunchRun(ctx, actor, run.ID, FinishLaunchRunInput{Status: "SUCCEEDED"}); err != nil {
		t.Fatalf("FinishLaunchRun: %v", err)
	}
	// Finishing an already-finished run exercises withClient(tx.Client()).launchRunExists.
	if err := repo.FinishLaunchRun(ctx, actor, run.ID, FinishLaunchRunInput{Status: "SUCCEEDED"}); err != nil {
		t.Fatalf("FinishLaunchRun idempotent check: %v", err)
	}

	// 9. Creative template creation (WithTx).
	tpl, err := repo.CreateCreativeTemplate(ctx, actor, CreateCreativeTemplateInput{
		Name:       "CrudAgg Template",
		Definition: map[string]any{"layout": "single"},
	})
	if err != nil || tpl.Version != 1 {
		t.Fatalf("CreateCreativeTemplate = (%+v, %v), want version 1", tpl, err)
	}

	// 10. ReleaseQualification (WithTxOptions RepeatableRead ReadOnly + SetLocalLockTimeout + ForUpdate).
	if err := db.Client.WorkspaceSettings.UpdateOneID(orgID).SetReleaseReadinessEnabled(true).Exec(actorCtx); err != nil {
		t.Fatalf("enable release readiness: %v", err)
	}
	qualDetail, err := repo.GetReleaseQualification(ctx, actor, relCreated.Release.ID)
	if err != nil || !qualDetail.Enabled {
		t.Fatalf("GetReleaseQualification = (%+v, %v), want Enabled=true", qualDetail, err)
	}
	qualRes, err := repo.CreateQualificationRevision(ctx, actor, relCreated.Release.ID, "qual_cmd_"+cuid.New(), CreateQualificationInput{
		ExpectedRevision: qualDetail.Revision,
		Facts: releasefacts.Facts{
			OwnerUserID: &userID,
			Rollout:     "GENERAL",
		},
	})
	if err != nil || !qualRes.Created {
		t.Fatalf("CreateQualificationRevision = (%+v, %v), want Created=true", qualRes, err)
	}

	// 11. AgentAccess (WithTx, ForShare on Organization/Member/WorkspaceDeletion, ForUpdate on AgentAuthorization, replay revocation).
	agentRepo := repo.WithAgentClients(staticAgentClients{
		client: AgentClient{
			ClientID:     "crudagg-agent-client",
			Name:         "CrudAgg Test Agent",
			RedirectURL:  "https://agent.example.test/cb",
			RedirectURIs: []string{"https://agent.example.test/cb"},
		},
	})
	authCode, err := agentRepo.ApproveAgentAccess(ctx, actor, AgentAuthorizationRequest{
		ClientID:    "crudagg-agent-client",
		RedirectURI: "https://agent.example.test/cb",
		Scopes:      []string{"artifact:read"},
	})
	if err != nil || authCode.Code == "" {
		t.Fatalf("ApproveAgentAccess = (%+v, %v)", authCode, err)
	}
	agentToken, err := agentRepo.ExchangeAgentCode(ctx, "crudagg-agent-client", authCode.Code, "", "https://agent.example.test/cb")
	if err != nil || agentToken.AccessToken == "" {
		t.Fatalf("ExchangeAgentCode = (%+v, %v)", agentToken, err)
	}
	// Replaying the exchanged code must commit API key disablement and return ErrInvalidGrant.
	if _, err := agentRepo.ExchangeAgentCode(ctx, "crudagg-agent-client", authCode.Code, "", "https://agent.example.test/cb"); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("replayed ExchangeAgentCode err = %v, want ErrInvalidGrant", err)
	}

	// 12. ReleaseSourceBinding native Ent Upsert DoNothing + ForUpdate.
	sourceApp, err := db.Client.SourceApp.Create().
		SetID(cuid.New()).
		SetOrganizationID(orgID).
		SetName("Test Repo").
		SetProvider("github").
		SetExternalID("repo_1").
		SetAllowedHosts([]string{}).
		SetPlatformOwnerUserID(userID).
		Save(actorCtx)
	if err != nil {
		t.Fatalf("create SourceApp: %v", err)
	}
	if err := database.WithTx(actorCtx, db.Client, func(tx *ent.Tx) error {
		obs := sourceObservationInput{
			Kind:         releasesourcebinding.ObjectKindPULL_REQUEST,
			RepositoryID: "repo_1",
			ObjectID:     "pr_42",
			EventKey:     "evt_1_" + uuid.NewString(),
			OccurredAt:   time.Now().UTC(),
			Origin:       releasesourceobservation.OriginLIVE,
		}
		if err := retainReleaseSourceObservation(actorCtx, tx, sourceApp, obs); err != nil {
			return err
		}
		// Second observation on the same binding exercises ON CONFLICT DO NOTHING + ForUpdate.
		obs.EventKey = "evt_2_" + uuid.NewString()
		return retainReleaseSourceObservation(actorCtx, tx, sourceApp, obs)
	}); err != nil {
		t.Fatalf("retainReleaseSourceObservation upsert+lock: %v", err)
	}

	// 13. Founder Hub templates CoalesceSum + User ForUpdate (PlatformFounderHubUser is trigger-provisioned on user insert).
	tplPage, err := repo.ListFounderHubTemplates(ctx, actor, "", false, "")
	if err != nil || tplPage.Revision == "" {
		t.Fatalf("ListFounderHubTemplates = (%+v, %v), want non-empty revision", tplPage, err)
	}
}

type staticAgentClients struct {
	client AgentClient
}

func (s staticAgentClients) FindAgentClient(_ context.Context, clientID string) (*AgentClient, error) {
	if clientID != s.client.ClientID {
		return nil, nil
	}
	c := s.client
	return &c, nil
}

func TestRefactoredPredicatesAndAggregationsUseIndexes(t *testing.T) {
	db := openQueryPerfDB(t)
	ctx := context.Background()
	orgID := "idx_org_" + cuid.New()
	now := time.Now().UTC()

	cases := []struct {
		name  string
		query string
		args  []any
	}{
		{
			name:  "audit_log action and createdAt filter",
			query: `SELECT "id" FROM "audit_log" WHERE "organizationId" = $1 AND "action" = $2 AND "createdAt" >= $3 ORDER BY "createdAt" DESC`,
			args:  []any{orgID, "product.release_created", now.Add(-time.Hour)},
		},
		{
			name:  "release status and updatedAt filter",
			query: `SELECT "id" FROM "release" WHERE "organizationId" = $1 AND "status" = $2 ORDER BY "updatedAt" DESC`,
			args:  []any{orgID, "DRAFT"},
		},
		{
			name:  "campaign releaseId filter",
			query: `SELECT "id" FROM "campaign" WHERE "organizationId" = $1 AND "releaseId" = $2`,
			args:  []any{orgID, "rel_1"},
		},
		{
			name:  "content_draft updatedAt range filter",
			query: `SELECT "id" FROM "content_draft" WHERE "organizationId" = $1 AND "updatedAt" >= $2 ORDER BY "updatedAt" DESC`,
			args:  []any{orgID, now.Add(-time.Hour)},
		},
		{
			name:  "content_batch_item GroupBy batchId count",
			query: `SELECT "batchId", COUNT(*) FROM "content_batch_item" WHERE "organizationId" = $1 AND "batchId" IN ($2, $3) GROUP BY "batchId"`,
			args:  []any{orgID, "batch_1", "batch_2"},
		},
		{
			name:  "attribution_event GroupBy source count",
			query: `SELECT "source", COUNT(*) FROM "attribution_event" WHERE "organizationId" = $1 AND "createdAt" >= $2 GROUP BY "source"`,
			args:  []any{orgID, now.Add(-24 * time.Hour)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary, err := dbtest.ExplainIndexPlan(ctx, db.SQL, tc.query, tc.args...)
			if err != nil {
				t.Fatalf("ExplainIndexPlan(%s): %v", tc.name, err)
			}
			if len(summary.SeqScanTables) > 0 {
				t.Fatalf("%s performed Seq Scan on %v (indexes=%v):\n%s", tc.name, summary.SeqScanTables, summary.IndexNames, summary.RawJSON)
			}
			if len(summary.IndexNames) == 0 {
				t.Fatalf("%s used no indexes (nodes=%v):\n%s", tc.name, summary.NodeTypes, summary.RawJSON)
			}
			for _, idx := range summary.IndexNames {
				if strings.TrimSpace(idx) == "" {
					t.Fatalf("empty index name in %v", summary.IndexNames)
				}
			}
		})
	}
}
