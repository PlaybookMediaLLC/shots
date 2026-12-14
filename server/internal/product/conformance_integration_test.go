package product

import (
	"errors"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaignpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

// TestConformanceGrantWorkspaceCreditsWritesAuditLogAndIsIdempotent verifies
// INV-09 / REG-09 against real PostgreSQL: a new grant persists credits AND a
// billing.credits_granted AuditLog, while a replay adds zero credits and zero
// duplicate audit records.
func TestConformanceGrantWorkspaceCreditsWritesAuditLogAndIsIdempotent(t *testing.T) {
	w := newTestWorkspace(t)

	first, err := w.repo.GrantWorkspaceCredits(w.ctx, CreditGrantInput{
		OrganizationID: w.org,
		Credits:        250,
		Provider:       "stripe",
		Reference:      "cs_conformance_001",
	})
	if err != nil {
		t.Fatalf("first GrantWorkspaceCredits: %v", err)
	}
	if first.Replayed || first.Balance != 250 {
		t.Fatalf("first grant = %+v, want balance=250 replayed=false", first)
	}

	replay, err := w.repo.GrantWorkspaceCredits(w.ctx, CreditGrantInput{
		OrganizationID: w.org,
		Credits:        250,
		Provider:       "stripe",
		Reference:      "cs_conformance_001",
	})
	if err != nil {
		t.Fatalf("replay GrantWorkspaceCredits: %v", err)
	}
	if !replay.Replayed || replay.Balance != 250 {
		t.Fatalf("replay grant = %+v, want balance=250 replayed=true", replay)
	}

	logs, err := w.repo.client.AuditLog.Query().
		Where(
			auditlog.OrganizationID(w.org),
			auditlog.Action("billing.credits_granted"),
		).
		All(testFixtureCtx(w.ctx))
	if err != nil {
		t.Fatalf("query audit logs: %v", err)
	}
	if len(logs) != 1 {
		t.Fatalf("expected exactly 1 billing.credits_granted audit log, got %d", len(logs))
	}
}

// TestConformanceRequestDeletionRefusesActiveOrProcessingDeletion verifies
// SPEC-04 / REG-08 against real PostgreSQL: a pending or processing workspace
// deletion cannot be silently overwritten by a second RequestDeletion call.
func TestConformanceRequestDeletionRefusesActiveOrProcessingDeletion(t *testing.T) {
	w := newTestWorkspace(t)

	del, err := w.repo.RequestDeletion(w.ctx, w.owner, "Workspace")
	if err != nil {
		t.Fatalf("first RequestDeletion: %v", err)
	}
	if del.Status != workspacedeletion.StatusPENDING {
		t.Fatalf("status = %s, want PENDING", del.Status)
	}

	// Second call while PENDING must be refused.
	if _, err := w.repo.RequestDeletion(w.ctx, w.owner, "Workspace"); !errors.Is(err, publishing.ErrConflict) {
		t.Fatalf("second RequestDeletion while PENDING = %v, want publishing.ErrConflict", err)
	}

	// Move to PROCESSING (point of no return) and verify RequestDeletion still refuses.
	if err := w.repo.client.WorkspaceDeletion.UpdateOneID(del.ID).
		SetStatus(workspacedeletion.StatusPROCESSING).
		Exec(testFixtureCtx(w.ctx)); err != nil {
		t.Fatalf("set PROCESSING: %v", err)
	}
	if _, err := w.repo.RequestDeletion(w.ctx, w.owner, "Workspace"); !errors.Is(err, publishing.ErrConflict) {
		t.Fatalf("RequestDeletion while PROCESSING = %v, want publishing.ErrConflict", err)
	}
}

// TestConformanceAgentCodeExchangeRedirectURIAndRoleCheck verifies SPEC-04 /
// REG-07 against real PostgreSQL: ExchangeAgentCode rejects omitted/mismatched
// redirect_uri AND rejects an authorization code whose consenter was demoted
// out of owner/admin before exchange.
func TestConformanceAgentCodeExchangeRedirectURIAndRoleCheck(t *testing.T) {
	w := newTestWorkspace(t)
	w.addMember(t, "admin-u", "admin")
	clients := fakeAgentClients{
		"pcd_claude": {
			ClientID:     "pcd_claude",
			Name:         "Claude",
			Dynamic:      true,
			Public:       true,
			RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"},
		},
	}
	w.repo.WithAgentClients(clients)
	s256 := "S256"
	req := AgentAuthorizationRequest{
		ClientID:            "pcd_claude",
		RedirectURI:         "https://claude.ai/api/mcp/auth_callback",
		CodeChallenge:       pkce("verifier-conformance-1"),
		CodeChallengeMethod: &s256,
		Scopes:              []string{"release:create"},
	}

	approved, err := w.repo.ApproveAgentAccess(w.ctx, w.actor("admin-u"), req)
	if err != nil {
		t.Fatalf("ApproveAgentAccess: %v", err)
	}

	// Empty redirect_uri must fail (cannot bypass redirect_uri matching).
	if _, err := w.repo.ExchangeAgentCode(w.ctx, "pcd_claude", approved.Code, "verifier-conformance-1", ""); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("empty redirect_uri = %v, want ErrInvalidGrant", err)
	}

	// Approve a fresh code and demote admin-u to viewer before exchange.
	approved2, err := w.repo.ApproveAgentAccess(w.ctx, w.actor("admin-u"), req)
	if err != nil {
		t.Fatalf("ApproveAgentAccess 2: %v", err)
	}
	w.exec(t, `UPDATE member SET role = 'viewer' WHERE "organizationId" = $1 AND "userId" = $2`, w.org, w.actor("admin-u").UserID)
	if _, err := w.repo.ExchangeAgentCode(w.ctx, "pcd_claude", approved2.Code, "verifier-conformance-1", req.RedirectURI); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("demoted consenter exchange = %v, want ErrInvalidGrant", err)
	}

	// SPEC-04: Owner approves a code, then requests workspace deletion before exchange -> ExchangeAgentCode must reject.
	approved3, err := w.repo.ApproveAgentAccess(w.ctx, w.owner, req)
	if err != nil {
		t.Fatalf("ApproveAgentAccess 3: %v", err)
	}
	if _, err := w.repo.RequestDeletion(w.ctx, w.owner, "Workspace"); err != nil {
		t.Fatalf("RequestDeletion: %v", err)
	}
	if _, err := w.repo.ExchangeAgentCode(w.ctx, "pcd_claude", approved3.Code, "verifier-conformance-1", req.RedirectURI); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("exchange during PENDING workspace deletion = %v, want ErrInvalidGrant", err)
	}
}

// TestConformanceArchivedAndCancelledReleaseRejectsUpdate verifies REG-10
// against real PostgreSQL: UpdateRelease refuses edits on both ARCHIVED and
// CANCELLED releases.
func TestConformanceArchivedReleaseRejectsUpdate(t *testing.T) {
	w := newTestWorkspace(t)
	created, err := w.repo.CreateRelease(w.ctx, w.owner, CreateReleaseInput{
		Title:            "Conformance Release",
		BenefitStatement: "Verifies archived and cancelled releases cannot be mutated.",
		IdempotencyKey:   "conformance-rel-1",
	})
	if err != nil {
		t.Fatalf("CreateRelease: %v", err)
	}
	for _, status := range []release.Status{release.StatusARCHIVED, release.StatusCANCELLED} {
		if err := w.repo.client.Release.UpdateOneID(created.Release.ID).
			SetStatus(status).
			Exec(testFixtureCtx(w.ctx)); err != nil {
			t.Fatalf("set release status %s: %v", status, err)
		}
		mutated := "Mutated After " + string(status)
		if _, err := w.repo.UpdateRelease(w.ctx, w.owner, created.Release.ID, UpdateReleaseInput{
			Title: OptionalValue[string]{Set: true, Value: &mutated},
		}); !errors.Is(err, publishing.ErrConflict) {
			t.Fatalf("UpdateRelease on %s release = %v, want publishing.ErrConflict", status, err)
		}
	}
}

// TestConformanceApprovalsExcludeArchivedCampaignsAndReviseResetsReview
// verifies REG-06 and REG-10 against real PostgreSQL:
//  1. ListPendingApprovals filters ARCHIVED campaigns before cursor pagination
//     so pages are never empty when active pending posts exist later in order.
//  2. revisePost resets READY_FOR_REVIEW posts back to DRAFT (never mutating
//     copy in place while awaiting approval).
func TestConformanceApprovalsExcludeArchivedCampaignsAndReviseResetsReview(t *testing.T) {
	w := newTestWorkspace(t)
	archivedCamp, err := w.repo.client.Campaign.Create().
		SetID("camp_arch_001").
		SetOrganizationID(w.org).
		SetName("Archived Campaign").
		SetObjective("Launch").
		SetStatus(campaign.StatusARCHIVED).
		Save(testFixtureCtx(w.ctx))
	if err != nil {
		t.Fatalf("create archived campaign: %v", err)
	}
	activeCamp, err := w.repo.client.Campaign.Create().
		SetID("camp_live_002").
		SetOrganizationID(w.org).
		SetName("Active Campaign").
		SetObjective("Launch").
		SetStatus(campaign.StatusDRAFT).
		Save(testFixtureCtx(w.ctx))
	if err != nil {
		t.Fatalf("create active campaign: %v", err)
	}
	// Create 2 pending posts in the ARCHIVED campaign with earlier IDs, then 1 in the active campaign.
	for _, id := range []string{"post_001_arch", "post_002_arch"} {
		if _, err := w.repo.client.CampaignPost.Create().
			SetID(id).
			SetOrganizationID(w.org).
			SetCampaignID(archivedCamp.ID).
			SetChannel("x").
			SetCopy("Archived copy").
			SetStatus(campaignpost.StatusREADY_FOR_REVIEW).
			Save(testFixtureCtx(w.ctx)); err != nil {
			t.Fatalf("create archived post %s: %v", id, err)
		}
	}
	activePost, err := w.repo.client.CampaignPost.Create().
		SetID("post_003_live").
		SetOrganizationID(w.org).
		SetCampaignID(activeCamp.ID).
		SetChannel("x").
		SetCopy("Original review copy").
		SetStatus(campaignpost.StatusREADY_FOR_REVIEW).
		Save(testFixtureCtx(w.ctx))
	if err != nil {
		t.Fatalf("create active post: %v", err)
	}

	// Page with limit=1 must return post_003_live immediately (not an empty page!) with NextCursor==nil.
	page, err := w.repo.ListPendingApprovals(w.ctx, w.owner, 1, "")
	if err != nil {
		t.Fatalf("ListPendingApprovals: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Post.ID != activePost.ID {
		t.Fatalf("expected 1 active pending post (%s), got %+v", activePost.ID, page.Items)
	}
	if page.NextCursor != nil {
		t.Fatalf("expected nil NextCursor after sole active pending post, got %q", *page.NextCursor)
	}

	// REG-06: Editing copy while READY_FOR_REVIEW must reset status to DRAFT.
	tx, err := w.repo.client.Tx(w.ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback()
	newCopy := "Updated post copy"
	if err := revisePost(testFixtureCtx(w.ctx), tx, activePost, "Original review copy", publishing.ErrConflict, postRevision{Copy: &newCopy}); err != nil {
		t.Fatalf("revisePost: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit revisePost: %v", err)
	}
	reloaded, err := w.repo.client.CampaignPost.Get(testFixtureCtx(w.ctx), activePost.ID)
	if err != nil {
		t.Fatalf("reload revised post: %v", err)
	}
	if reloaded.Status != campaignpost.StatusDRAFT {
		t.Fatalf("expected revised READY_FOR_REVIEW post status to reset to DRAFT, got %s", reloaded.Status)
	}
	if reloaded.Copy != newCopy {
		t.Fatalf("expected revised copy %q, got %q", newCopy, reloaded.Copy)
	}
}
