package graphql_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	internalgraphql "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/graphql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
)

func TestCreateCampaignAndDecideCreativeVariantSelectionSets(t *testing.T) {
	db := requireTestDB(t)
	tenant := seedTenant(t, db, "selset", 1)

	recClient, rec := dbtest.NewRecordedClient(db)
	h := internalgraphql.NewHandler(internalgraphql.Config{
		ReadClient:  recClient,
		WriteClient: recClient,
	})

	execGQL := func(actor product.Actor, query string, vars map[string]any) gqlResp {
		t.Helper()
		return postGQL(t, h, actor, query, vars)
	}

	// 1. CreateCampaign selecting ONLY `{ created }` skips the post-mutation Campaign SELECT completely.
	rec.Reset()
	resp := execGQL(tenant.owner, `mutation($input: CreateCampaignInput!) {
		createCampaign(input: $input) {
			created
		}
	}`, map[string]any{
		"input": map[string]any{
			"name":           "Skip Campaign Fetch",
			"objective":      "Verify selection set skip",
			"idempotencyKey": "sel-skip-1",
		},
	})
	if len(resp.Errors) != 0 {
		t.Fatalf("createCampaign(created only) errors: %+v", resp.Errors)
	}
	var skipOut struct {
		CreateCampaign struct {
			Created bool `json:"created"`
		} `json:"createCampaign"`
	}
	if err := json.Unmarshal(resp.Data, &skipOut); err != nil || !skipOut.CreateCampaign.Created {
		t.Fatalf("unexpected createCampaign response: %s (%v)", string(resp.Data), err)
	}
	// Count SELECTs on campaign table after INSERT INTO "campaign" (the resolver would previously do an unconditional SELECT *).
	insertedCampaign := false
	postInsertCampaignSelects := 0
	for _, r := range rec.Snapshot() {
		q := r.Query
		if strings.Contains(q, `INSERT INTO "campaign"`) {
			insertedCampaign = true
			continue
		}
		if insertedCampaign && strings.HasPrefix(q, "SELECT") && strings.Contains(q, `FROM "campaign"`) {
			postInsertCampaignSelects++
		}
	}
	if !insertedCampaign {
		t.Fatal("expected INSERT INTO campaign")
	}
	if postInsertCampaignSelects != 0 {
		t.Fatalf("expected 0 post-insert campaign SELECTs when campaign field not selected, got %d", postInsertCampaignSelects)
	}

	// 2. CreateCampaign selecting `{ created campaign { id name release { id title } } }` projects only requested columns and eager-loads release.
	rec.Reset()
	resp = execGQL(tenant.owner, `mutation($input: CreateCampaignInput!) {
		createCampaign(input: $input) {
			created
			... on CreateCampaignPayload {
				campaign {
					id
					name
					release {
						id
						title
					}
				}
			}
		}
	}`, map[string]any{
		"input": map[string]any{
			"name":           "Projected Campaign",
			"objective":      "Verify projection",
			"audience":       "Devs",
			"messaging":      "Fast",
			"releaseId":      internalgraphql.EncodeGlobalID(internalgraphql.NodeRelease, tenant.releaseID),
			"idempotencyKey": "sel-proj-1",
		},
	})
	if len(resp.Errors) != 0 {
		t.Fatalf("createCampaign(projected) errors: %+v", resp.Errors)
	}
	var projOut struct {
		CreateCampaign struct {
			Created  bool `json:"created"`
			Campaign struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Release struct {
					ID    string `json:"id"`
					Title string `json:"title"`
				} `json:"release"`
			} `json:"campaign"`
		} `json:"createCampaign"`
	}
	if err := json.Unmarshal(resp.Data, &projOut); err != nil {
		t.Fatalf("unmarshal projected campaign: %v", err)
	}
	if !projOut.CreateCampaign.Created || projOut.CreateCampaign.Campaign.Name != "Projected Campaign" || projOut.CreateCampaign.Campaign.Release.ID == "" {
		t.Fatalf("unexpected projected campaign: %+v", projOut)
	}
	insertedCampaign = false
	var campaignSelect string
	for _, r := range rec.Snapshot() {
		if strings.Contains(r.Query, `INSERT INTO "campaign"`) {
			insertedCampaign = true
			continue
		}
		if insertedCampaign && strings.HasPrefix(r.Query, "SELECT") && strings.Contains(r.Query, `FROM "campaign"`) {
			campaignSelect = r.Query
			break
		}
	}
	if campaignSelect == "" {
		t.Fatal("expected post-insert campaign SELECT when campaign field selected")
	}
	if strings.Contains(campaignSelect, `"audience"`) || strings.Contains(campaignSelect, `"messaging"`) {
		t.Fatalf("CreateCampaign did not project selected fields on campaign: %s", campaignSelect)
	}

	// 3. DecideCreativeVariant selecting ONLY `{ approval { id status } }` skips the CreativeVariant re-query and projects Approval columns.
	variantGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeCreativeVariant, tenant.variantID)
	rec.Reset()
	resp = execGQL(tenant.owner, `mutation($id: ID!) {
		decideCreativeVariant(id: $id, input: { status: APPROVED, reason: "Ship it" }) {
			approval {
				id
				status
			}
		}
	}`, map[string]any{"id": variantGID})
	if len(resp.Errors) != 0 {
		t.Fatalf("decideCreativeVariant(approval only) errors: %+v", resp.Errors)
	}
	afterApprovalWrite := false
	postDecisionVariantSelects := 0
	var approvalSelect string
	for _, r := range rec.Snapshot() {
		if strings.Contains(r.Query, `INTO "audit_log"`) {
			afterApprovalWrite = true
			continue
		}
		if !afterApprovalWrite || !strings.HasPrefix(r.Query, "SELECT") {
			continue
		}
		if strings.Contains(r.Query, `FROM "creative_variant"`) {
			postDecisionVariantSelects++
		}
		if strings.Contains(r.Query, `FROM "approval"`) {
			approvalSelect = r.Query
		}
	}
	if postDecisionVariantSelects != 0 {
		t.Fatalf("expected 0 post-decision creative_variant SELECTs when variant not selected, got %d", postDecisionVariantSelects)
	}
	if approvalSelect == "" || strings.Contains(approvalSelect, `"reason"`) {
		t.Fatalf("expected projected approval SELECT without unselected reason column, got: %s", approvalSelect)
	}

	// 4. DecideCreativeVariant selecting ONLY `{ variant { id status } }` skips the Approval re-query and projects Variant columns.
	rec.Reset()
	resp = execGQL(tenant.owner, `mutation($id: ID!) {
		decideCreativeVariant(id: $id, input: { status: REJECTED, reason: "Needs polish" }) {
			variant {
				id
				status
			}
		}
	}`, map[string]any{"id": variantGID})
	if len(resp.Errors) != 0 {
		t.Fatalf("decideCreativeVariant(variant only) errors: %+v", resp.Errors)
	}
	afterApprovalWrite = false
	postDecisionApprovalSelects := 0
	var variantSelect string
	for _, r := range rec.Snapshot() {
		if strings.Contains(r.Query, `INTO "audit_log"`) {
			afterApprovalWrite = true
			continue
		}
		if !afterApprovalWrite || !strings.HasPrefix(r.Query, "SELECT") {
			continue
		}
		if strings.Contains(r.Query, `FROM "approval"`) {
			postDecisionApprovalSelects++
		}
		if strings.Contains(r.Query, `FROM "creative_variant"`) {
			variantSelect = r.Query
		}
	}
	if postDecisionApprovalSelects != 0 {
		t.Fatalf("expected 0 post-decision approval SELECTs when approval not selected, got %d", postDecisionApprovalSelects)
	}
	if variantSelect == "" || strings.Contains(variantSelect, `"content"`) {
		t.Fatalf("expected projected creative_variant SELECT without unselected content column, got: %s", variantSelect)
	}

	// Keep context import used if needed in future expansions.
	_ = context.Background()
}
