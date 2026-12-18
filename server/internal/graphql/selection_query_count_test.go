package graphql_test

import (
	"encoding/json"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	internalgraphql "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/graphql"
)

func TestCreateCampaignAndDecideCreativeVariantSelectionSets(t *testing.T) {
	db := requireTestDB(t)
	tenant := seedTenant(t, db, "selset", 1)

	recDrv, rec := dbtest.NewRecordingDriver(entsql.OpenDB(dialect.Postgres, db.SQL))
	h, err := internalgraphql.NewServer(internalgraphql.Config{Driver: recDrv})
	if err != nil {
		t.Fatal(err)
	}

	// 1. CreateCampaign selecting ONLY `{ created }` skips the post-mutation Campaign SELECT completely.
	rec.Reset()
	const createdOnly = `mutation($input: CreateCampaignInput!) {
		createCampaign(input: $input) {
			created
		}
	}`
	variables := map[string]any{
		"input": map[string]any{
			"name":           "Skip Campaign Fetch",
			"objective":      "Verify selection set skip",
			"idempotencyKey": "sel-skip-1",
		},
	}
	resp := doGraphQL(t, h, &tenant.owner, createdOnly, variables)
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

	// A replay needs just the workspace-scoped idempotency lookup.
	rec.Reset()
	replay := doGraphQL(t, h, &tenant.owner, createdOnly, variables)
	if err := json.Unmarshal(replay.Data, &skipOut); err != nil || len(replay.Errors) != 0 || skipOut.CreateCampaign.Created {
		t.Fatalf("expected created=false on replay: %s (%v, %v)", replay.Data, replay.Errors, err)
	}
	lookups := 0
	for _, r := range rec.Snapshot() {
		if strings.Contains(r.Query, `INSERT INTO "campaign"`) {
			t.Fatal("replay attempted to insert a second campaign")
		}
		if strings.HasPrefix(r.Query, "SELECT") && strings.Contains(r.Query, `FROM "campaign"`) {
			lookups++
			if strings.Contains(r.Query, `"name"`) || strings.Contains(r.Query, `"objective"`) {
				t.Fatalf("replay loaded unrequested campaign fields: %s", r.Query)
			}
		}
	}
	if lookups != 1 {
		t.Fatalf("expected a single campaign ID lookup on replay, got %d", lookups)
	}

	// 2. CreateCampaign selecting `{ created campaign { id name release { id title } } }` projects only requested columns and eager-loads release.
	rec.Reset()
	resp = doGraphQL(t, h, &tenant.owner, `mutation($input: CreateCampaignInput!) {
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
	if !projOut.CreateCampaign.Created || projOut.CreateCampaign.Campaign.Name != "Projected Campaign" || projOut.CreateCampaign.Campaign.Release.ID != internalgraphql.EncodeGlobalID(internalgraphql.NodeRelease, tenant.releaseID) ||
		projOut.CreateCampaign.Campaign.Release.Title != "Release selset" {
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
			if campaignSelect != "" {
				t.Fatal("expected a single projected campaign query after creation")
			}
			campaignSelect = r.Query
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
	resp = doGraphQL(t, h, &tenant.owner, `mutation($id: ID!) {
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
	resp = doGraphQL(t, h, &tenant.owner, `mutation($id: ID!) {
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
}

func TestCampaignReleaseStaysInWorkspace(t *testing.T) {
	db := requireTestDB(t)
	own := seedTenant(t, db, "source", 1)
	other := seedTenant(t, db, "foreign", 1)
	// The FK checks the release ID alone. A stale link must not expose another workspace's release.
	db.Client.Campaign.UpdateOneID(own.campaignID).SetReleaseID(other.releaseID).ExecX(gqlTestSystemCtx())
	srv, err := internalgraphql.NewServer(internalgraphql.Config{SQL: db.SQL})
	if err != nil {
		t.Fatal(err)
	}
	id := internalgraphql.EncodeGlobalID(internalgraphql.NodeCampaign, own.campaignID)
	resp := doGraphQL(t, srv, &own.owner, `query($id: ID!) {
		node(id: $id) { id ... on Campaign { release { id title } } }
	}`, map[string]any{"id": id})
	if len(resp.Errors) != 0 {
		t.Fatalf("campaign release lookup: %+v", resp.Errors)
	}
	var result struct {
		Node struct {
			ID      string
			Release json.RawMessage
		}
	}
	if err := json.Unmarshal(resp.Data, &result); err != nil || result.Node.ID != id || string(result.Node.Release) != "null" {
		t.Fatalf("expected the local campaign without a foreign release: %s (%v)", resp.Data, err)
	}
}

func TestCampaignReleaseAliasesShareOneProjection(t *testing.T) {
	db := requireTestDB(t)
	tenant := seedTenant(t, db, "alias", 1)
	drv, rec := dbtest.NewRecordingDriver(entsql.OpenDB(dialect.Postgres, db.SQL))
	srv, err := internalgraphql.NewServer(internalgraphql.Config{Driver: drv})
	if err != nil {
		t.Fatal(err)
	}
	campaignID := internalgraphql.EncodeGlobalID(internalgraphql.NodeCampaign, tenant.campaignID)
	releaseID := internalgraphql.EncodeGlobalID(internalgraphql.NodeRelease, tenant.releaseID)
	for _, tc := range []struct {
		name, query string
		vars        map[string]any
	}{
		{"node", `query($id:ID!) { node(id:$id) { ... on Campaign { FIELDS } } }`, map[string]any{"id": campaignID}},
		{"batch", `query($ids:[ID!]!) { nodes(ids:$ids) { ... on Campaign { FIELDS } } }`, map[string]any{"ids": []string{campaignID, releaseID}}},
		{"page", `{ campaigns(first:10) { edges { node { FIELDS } } } }`, nil},
		{"create", `mutation($input:CreateCampaignInput!) { createCampaign(input:$input) { campaign { FIELDS } } }`,
			map[string]any{"input": map[string]any{"name": "Alias campaign", "objective": "Projection", "releaseId": releaseID, "idempotencyKey": "alias-replay"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, fields := range []string{`named: release { title } ref: release { id }`, `ref: release { id } ... on Campaign { named: release { title } }`} {
				rec.Reset()
				resp := doGraphQL(t, srv, &tenant.owner, strings.Replace(tc.query, "FIELDS", fields, 1), tc.vars)
				data := string(resp.Data)
				if len(resp.Errors) > 0 || !strings.Contains(data, `"named":{"title":"Release alias"}`) || !strings.Contains(data, `"ref":{"id":"`+releaseID+`"}`) {
					t.Errorf("lost release fields for %q: %s %v", fields, data, resp.Errors)
				}
				reads := 0
				for _, r := range rec.Snapshot() {
					if strings.Contains(r.Query, `FROM "release"`) && strings.Contains(r.Query, `"title"`) {
						reads++
						if strings.Contains(r.Query, `"benefitStatement"`) {
							t.Errorf("unrequested release fields: %s", r.Query)
						}
					}
				}
				if reads != 1 {
					t.Errorf("expected one projected release read per operation, got %d", reads)
				}
			}
		})
	}
}
