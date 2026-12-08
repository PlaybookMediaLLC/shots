package product

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

// TestFormalConformanceCampaignTransitionTable verifies campaignTransitionRoles
// strictly conforms to verification/specs/CampaignApprovalLifecycle.tla.
func TestFormalConformanceCampaignTransitionTable(t *testing.T) {
	all := []campaign.Status{
		campaign.StatusDRAFT,
		campaign.StatusREADY_FOR_REVIEW,
		campaign.StatusAPPROVED,
		campaign.StatusARCHIVED,
	}
	allowed := map[[2]campaign.Status]bool{
		{campaign.StatusDRAFT, campaign.StatusREADY_FOR_REVIEW}:    true,
		{campaign.StatusDRAFT, campaign.StatusARCHIVED}:            true,
		{campaign.StatusREADY_FOR_REVIEW, campaign.StatusAPPROVED}: true,
		{campaign.StatusREADY_FOR_REVIEW, campaign.StatusDRAFT}:    true,
		{campaign.StatusREADY_FOR_REVIEW, campaign.StatusARCHIVED}: true,
		{campaign.StatusAPPROVED, campaign.StatusDRAFT}:            true,
		{campaign.StatusAPPROVED, campaign.StatusARCHIVED}:         true,
		{campaign.StatusARCHIVED, campaign.StatusDRAFT}:            true,
	}
	for _, from := range all {
		for _, to := range all {
			roles := campaignTransitionRoles(from, to)
			want := allowed[[2]campaign.Status{from, to}]
			if want && len(roles) == 0 {
				t.Fatalf("expected allowed transition %s -> %s", from, to)
			}
			if !want && len(roles) != 0 {
				t.Fatalf("forbidden transition %s -> %s unexpectedly allowed for roles %v", from, to, roles)
			}
		}
	}
	// Approval transition must NEVER be granted to creator/publisher/viewer.
	for _, role := range campaignTransitionRoles(campaign.StatusREADY_FOR_REVIEW, campaign.StatusAPPROVED) {
		if role == "creator" || role == "publisher" || role == "writer_publisher" || role == "viewer" {
			t.Fatalf("non-approver role %q granted approval transition", role)
		}
	}
}

// TestFormalConformanceApproveRefusesAPIKey verifies INV-02/INV-06: API keys cannot approve campaigns.
func TestFormalConformanceApproveRefusesAPIKey(t *testing.T) {
	cfg := NewConfiguration(nil)
	apiActor := Actor{OrganizationID: "org-1", KeyID: "key-1", Kind: "api_key"}
	if _, err := cfg.TransitionCampaign(context.Background(), apiActor, "cmp-1", string(campaign.StatusAPPROVED)); !errors.Is(err, publishing.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for API key approving campaign, got %v", err)
	}
}

// TestFormalConformanceAuditAndDeletionGuards verifies critical source-level invariants
// for REG-06, REG-07, REG-08, REG-09, and REG-10 are enforced in the canonical owners.
func TestFormalConformanceAuditAndDeletionGuards(t *testing.T) {
	// REG-06: revisePost must reset StatusREADY_FOR_REVIEW to StatusDRAFT
	launchSrc, err := os.ReadFile("launch.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(launchSrc), "campaignpost.StatusREADY_FOR_REVIEW") {
		t.Fatal("REG-06 regression: launch.go revisePost must handle StatusREADY_FOR_REVIEW")
	}

	// REG-07: ExchangeAgentCode must enforce grant.RedirectURI match and owner/admin role
	agentSrc, err := os.ReadFile("agent_access.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(agentSrc), "grant.RedirectURI != \"\" && redirectURI != grant.RedirectURI") {
		t.Fatal("REG-07 regression: agent_access.go must require redirect_uri match whenever registered on grant")
	}
	if !strings.Contains(string(agentSrc), "role IN ('owner', 'admin')") {
		t.Fatal("REG-07 regression: agent_access.go must verify consenter still holds owner/admin role")
	}

	// REG-08: RequestDeletion must refuse non-CANCELLED existing deletions under FOR UPDATE
	delSrc, err := os.ReadFile("deletion.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(delSrc), "current.Status != workspacedeletion.StatusCANCELLED") {
		t.Fatal("REG-08 regression: deletion.go RequestDeletion must reject overwriting PROCESSING/PURGED/PENDING deletions")
	}

	// REG-09: GrantWorkspaceCredits must record billing.credits_granted AuditLog
	creditsSrc, err := os.ReadFile("credits.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(creditsSrc), `"billing.credits_granted"`) {
		t.Fatal("REG-09 regression: credits.go GrantWorkspaceCredits must write billing.credits_granted audit log")
	}

	// REG-10: approvals.go must exclude ARCHIVED campaigns; releases.go must block archived/cancelled edits
	approvalsSrc, err := os.ReadFile("approvals.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(approvalsSrc), "campaign.StatusNEQ(campaign.StatusARCHIVED)") {
		t.Fatal("REG-10 regression: approvals.go must exclude ARCHIVED campaigns")
	}
	releasesSrc, err := os.ReadFile("releases.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(releasesSrc), "release.StatusARCHIVED") {
		t.Fatal("REG-10 regression: releases.go UpdateRelease must block ARCHIVED/CANCELLED releases")
	}
}

// TestFormalConformanceChargeMonthlyQuotaBounds verifies INV-05 input bounds on ChargeMonthlyQuota.
func TestFormalConformanceChargeMonthlyQuotaBounds(t *testing.T) {
	cfg := NewConfiguration(nil)
	badCases := []struct {
		name   string
		amount int
	}{
		{QuotaPosts, 0},
		{QuotaPosts, -5},
		{QuotaPosts, maxQuotaAmount(QuotaPosts) + 1},
		{QuotaAPIWriteMinute, 1}, // non-monthly quota
		{"unknown:quota", 1},
	}
	for _, tc := range badCases {
		if _, err := cfg.ChargeMonthlyQuota(context.Background(), "org-1", tc.name, tc.amount); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("ChargeMonthlyQuota(%q, %d) = %v, want ErrInvalidInput", tc.name, tc.amount, err)
		}
	}
}
