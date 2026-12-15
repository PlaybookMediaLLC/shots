package graphql_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/approval"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/brandkit"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/creativetemplate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/creativevariant"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/publicationattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	internalgraphql "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/graphql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/httpapi"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalpublishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/lucsky/cuid"
)

func gqlTestSystemCtx() context.Context {
	return tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{
		Reason: "graphql:integration_test",
		Source: "graphql_test",
	})
}

func TestMain(m *testing.M) {
	code := m.Run()
	if err := dbtest.CleanupTemplates(); err != nil {
		fmt.Fprintf(os.Stderr, "dbtest.CleanupTemplates: %v\n", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func requireTestDB(t *testing.T) *database.Database {
	t.Helper()
	dsn := os.Getenv("PUBLISHING_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}
	return dbtest.OpenTemplateCloned(t, dsn)
}

type seededTenant struct {
	orgID        string
	owner        product.Actor
	viewer       product.Actor
	readOnlyKey  product.Actor
	scheduleKey  product.Actor
	connectionID string
	brandKitID   string
	templateID   string
	releaseID    string
	campaignID   string
	assetID      string
	variantID    string
	approvalID   string
	postIDs      []string
	attemptIDs   []string
}

func seedTenant(t *testing.T, db *database.Database, label string, postCount int) *seededTenant {
	t.Helper()
	ctx := gqlTestSystemCtx()
	id := label + "_" + cuid.New()
	orgID := "org_" + id

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.SQL.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("seed %s failed: %v\n%s", label, err, query)
		}
	}

	exec(`INSERT INTO organization (id, name, slug, "createdAt") VALUES ($1, $2, $3, now())`, orgID, "Org "+label, orgID)

	addMember := func(role string) product.Actor {
		userID := "user_" + role + "_" + id
		sessID := "sess_" + role + "_" + id
		exec(`INSERT INTO "user" (id, name, email, "emailVerified", "createdAt", "updatedAt") VALUES ($1, $2, $3, true, now(), now())`,
			userID, role+" "+label, userID+"@example.test")
		exec(`INSERT INTO session (id, "expiresAt", token, "createdAt", "updatedAt", "userId", "activeOrganizationId") VALUES ($1, now() + interval '1 hour', $1, now(), now(), $2, $3)`,
			sessID, userID, orgID)
		exec(`INSERT INTO member (id, "organizationId", "userId", role, "createdAt") VALUES ($1, $2, $3, $4, now())`,
			"member_"+role+"_"+id, orgID, userID, role)
		return product.Actor{
			OrganizationID: orgID,
			UserID:         userID,
			SessionID:      sessID,
			RequestID:      "req_" + role + "_" + id,
		}
	}

	owner := addMember("owner")
	viewer := addMember("viewer")

	readKeyID := "key_read_" + id
	exec(`INSERT INTO apikey (id, name, "referenceId", key, enabled, permissions, "createdAt", "updatedAt") VALUES ($1, 'Read key', $2, $1, true, '{"artifact":["read"]}', now(), now())`,
		readKeyID, orgID)
	readOnlyKey := product.Actor{
		OrganizationID: orgID,
		Kind:           "api_key",
		KeyID:          readKeyID,
		RequestID:      "req_read_key_" + id,
	}

	schedKeyID := "key_sched_" + id
	exec(`INSERT INTO apikey (id, name, "referenceId", key, enabled, permissions, "createdAt", "updatedAt") VALUES ($1, 'Schedule key', $2, $1, true, '{"artifact":["read"],"post":["schedule"]}', now(), now())`,
		schedKeyID, orgID)
	scheduleKey := product.Actor{
		OrganizationID: orgID,
		Kind:           "api_key",
		KeyID:          schedKeyID,
		RequestID:      "req_sched_key_" + id,
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	rel := db.Client.Release.Create().
		SetID("rel_" + id).
		SetOrganizationID(orgID).
		SetTitle("Release " + label).
		SetBenefitStatement("Faster launches for " + label).
		SetStatus(release.StatusREADY).
		SetCreatedByUserID(owner.UserID).
		SetCreatedAt(now).
		SetUpdatedAt(now).
		SaveX(ctx)

	cmp := db.Client.Campaign.Create().
		SetID("cmp_" + id).
		SetOrganizationID(orgID).
		SetName("Campaign " + label).
		SetObjective("Launch awareness " + label).
		SetStatus(campaign.StatusDRAFT).
		SetReleaseID(rel.ID).
		SetCreatedByUserID(owner.UserID).
		SetCreatedAt(now).
		SaveX(ctx)

	as := db.Client.Asset.Create().
		SetID("asset_" + id).
		SetOrganizationID(orgID).
		SetObjectKey("org/" + orgID + "/shot.png").
		SetMediaType("image/png").
		SetBytes(2048).
		SetStatus(asset.StatusUPLOADED).
		SetUploadID("upload_secret_" + id).
		SetCreatedAt(now).
		SaveX(ctx)

	bk := db.Client.BrandKit.Create().
		SetID("bk_" + id).
		SetOrganizationID(orgID).
		SetName("Brand " + label).
		SetVersion(1).
		SetDefinition(map[string]any{}).
		SetStatus(brandkit.StatusACTIVE).
		SetCreatedAt(now).
		SaveX(ctx)

	tpl := db.Client.CreativeTemplate.Create().
		SetID("tpl_" + id).
		SetOrganizationID(orgID).
		SetName("Template " + label).
		SetVersion(1).
		SetDefinition(map[string]any{}).
		SetStatus(creativetemplate.StatusACTIVE).
		SetCreatedAt(now).
		SaveX(ctx)

	variant := db.Client.CreativeVariant.Create().
		SetID("var_" + id).
		SetOrganizationID(orgID).
		SetSourceAssetID(as.ID).
		SetReleaseID(rel.ID).
		SetBrandKitID(bk.ID).
		SetBrandKitVersion(bk.Version).
		SetTemplateID(tpl.ID).
		SetTemplateVersion(tpl.Version).
		SetRevision(1).
		SetAspectRatio("16:9").
		SetStatus(creativevariant.StatusDRAFT).
		SetCreatedByUserID(owner.UserID).
		SetCreatedAt(now).
		SaveX(ctx)

	appr := db.Client.Approval.Create().
		SetID("appr_" + id).
		SetOrganizationID(orgID).
		SetVariantID(variant.ID).
		SetStatus(approval.StatusPENDING).
		SetCreatedAt(now).
		SaveX(ctx)

	conn := db.Client.ChannelConnection.Create().
		SetID("conn_" + id).
		SetOrganizationID(orgID).
		SetProvider("social").
		SetExternalAccountID("ext_" + id).
		SetPlatform("x").
		SetSecretReference("SOCIAL_API_KEY").
		SetProviderSettings(map[string]any{"internalToken": "must-not-leak"}).
		SetStatus(channelconnection.StatusACTIVE).
		SetDisplayName("Handle " + label).
		SetHandle("@" + label).
		SetCreatedByUserID(owner.UserID).
		SetCreatedAt(now).
		SaveX(ctx)

	st := &seededTenant{
		orgID:        orgID,
		owner:        owner,
		viewer:       viewer,
		readOnlyKey:  readOnlyKey,
		scheduleKey:  scheduleKey,
		connectionID: conn.ID,
		brandKitID:   bk.ID,
		templateID:   tpl.ID,
		releaseID:    rel.ID,
		campaignID:   cmp.ID,
		assetID:      as.ID,
		variantID:    variant.ID,
		approvalID:   appr.ID,
	}

	for i := 0; i < postCount; i++ {
		postStatus := scheduledpost.StatusSCHEDULED
		if i == postCount-1 && postCount >= 3 {
			postStatus = scheduledpost.StatusDRAFT
		}
		postID := fmt.Sprintf("post_%s_%02d", id, i)
		post := db.Client.ScheduledPost.Create().
			SetID(postID).
			SetOrganizationID(orgID).
			SetVariantID(variant.ID).
			SetChannelConnectionID(conn.ID).
			SetScheduledFor(now.Add(time.Duration(i+1) * time.Hour)).
			SetStatus(postStatus).
			SetCaption(fmt.Sprintf("%s post #%d", label, i+1)).
			SetIdempotencyKey(fmt.Sprintf("idem_%s_%02d", id, i)).
			SetTriggerRunID(fmt.Sprintf("run_%s_%02d", id, i)).
			SetScheduleMode(scheduledpost.ScheduleModeExplicit).
			SetCreatedAt(now.Add(time.Duration(i) * time.Minute)).
			SetUpdatedAt(now.Add(time.Duration(i) * time.Minute)).
			SaveX(ctx)
		st.postIDs = append(st.postIDs, post.ID)

		for attemptNum := 1; attemptNum <= 2; attemptNum++ {
			outcome := publicationattempt.OutcomeFAILED
			if attemptNum == 2 {
				outcome = publicationattempt.OutcomeSUCCEEDED
			}
			attID := fmt.Sprintf("att_%s_%02d_%d", id, i, attemptNum)
			att := db.Client.PublicationAttempt.Create().
				SetID(attID).
				SetOrganizationID(orgID).
				SetScheduledPostID(post.ID).
				SetAttemptNumber(attemptNum).
				SetStartedAt(now.Add(time.Duration(i*10+attemptNum) * time.Minute)).
				SetOutcome(outcome).
				SaveX(ctx)
			st.attemptIDs = append(st.attemptIDs, att.ID)
		}
	}

	return st
}

type graphQLResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message    string         `json:"message"`
		Extensions map[string]any `json:"extensions"`
	} `json:"errors"`
}

func doGraphQL(t *testing.T, handler http.Handler, actor *product.Actor, query string, vars map[string]any) graphQLResponse {
	t.Helper()
	body := map[string]any{"query": query}
	if vars != nil {
		body["variables"] = vars
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/graphql", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if actor != nil {
		req = req.WithContext(internalgraphql.WithPrincipal(req.Context(), *actor))
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var resp graphQLResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode graphql response (status=%d body=%s): %v", rec.Code, rec.Body.String(), err)
	}
	return resp
}

type spyScheduler struct {
	mu        sync.Mutex
	cancelled []string
	err       error
}

func (s *spyScheduler) Ping(context.Context) error { return nil }
func (s *spyScheduler) Start(context.Context, temporalpublishing.ScheduleInput) error {
	return nil
}
func (s *spyScheduler) Cancel(_ context.Context, postID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.cancelled = append(s.cancelled, postID)
	return nil
}

func TestGraphQLRelayNodeNodesPaginationOrderingWhereAndEnums(t *testing.T) {
	db := requireTestDB(t)
	tenant := seedTenant(t, db, "relay", 4)

	srv, err := internalgraphql.NewServer(internalgraphql.Config{SQL: db.SQL})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Forward cursor pagination + OrderField(SCHEDULED_FOR ASC) + WhereInput + Enums.
	page1Query := `query($first: Int, $after: Cursor, $where: ScheduledPostWhereInput) {
		scheduledPosts(
			first: $first
			after: $after
			orderBy: { field: SCHEDULED_FOR, direction: ASC }
			where: $where
		) {
			totalCount
			pageInfo { hasNextPage hasPreviousPage startCursor endCursor }
			edges {
				cursor
				node {
					id
					caption
					status
					scheduleMode
					channelConnection { id platform handle }
					attempts { id attemptNumber outcome }
				}
			}
		}
	}`
	resp1 := doGraphQL(t, srv, &tenant.owner, page1Query, map[string]any{
		"first": 2,
		"where": map[string]any{"statusIn": []string{"SCHEDULED", "DRAFT"}},
	})
	if len(resp1.Errors) != 0 {
		t.Fatalf("page1 errors: %+v", resp1.Errors)
	}
	var p1 struct {
		ScheduledPosts struct {
			TotalCount int `json:"totalCount"`
			PageInfo   struct {
				HasNextPage bool   `json:"hasNextPage"`
				EndCursor   string `json:"endCursor"`
			} `json:"pageInfo"`
			Edges []struct {
				Node struct {
					ID                string `json:"id"`
					Caption           string `json:"caption"`
					Status            string `json:"status"`
					ScheduleMode      string `json:"scheduleMode"`
					ChannelConnection struct {
						ID       string `json:"id"`
						Platform string `json:"platform"`
						Handle   string `json:"handle"`
					} `json:"channelConnection"`
					Attempts []struct {
						ID            string `json:"id"`
						AttemptNumber int    `json:"attemptNumber"`
						Outcome       string `json:"outcome"`
					} `json:"attempts"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"scheduledPosts"`
	}
	if err := json.Unmarshal(resp1.Data, &p1); err != nil {
		t.Fatal(err)
	}
	if p1.ScheduledPosts.TotalCount != 4 || len(p1.ScheduledPosts.Edges) != 2 || !p1.ScheduledPosts.PageInfo.HasNextPage {
		t.Fatalf("unexpected page1: %+v", p1.ScheduledPosts)
	}
	if p1.ScheduledPosts.Edges[0].Node.Caption != "relay post #1" || p1.ScheduledPosts.Edges[1].Node.Caption != "relay post #2" {
		t.Fatalf("wrong order: %+v", p1.ScheduledPosts.Edges)
	}
	if p1.ScheduledPosts.Edges[0].Node.ScheduleMode != "explicit" || len(p1.ScheduledPosts.Edges[0].Node.Attempts) != 2 {
		t.Fatalf("expected enum + attempts loaded: %+v", p1.ScheduledPosts.Edges[0].Node)
	}

	// Page 2 using endCursor.
	resp2 := doGraphQL(t, srv, &tenant.owner, page1Query, map[string]any{
		"first": 2,
		"after": p1.ScheduledPosts.PageInfo.EndCursor,
	})
	if len(resp2.Errors) != 0 {
		t.Fatalf("page2 errors: %+v", resp2.Errors)
	}
	var p2 struct {
		ScheduledPosts struct {
			PageInfo struct {
				HasNextPage     bool   `json:"hasNextPage"`
				HasPreviousPage bool   `json:"hasPreviousPage"`
				StartCursor     string `json:"startCursor"`
			} `json:"pageInfo"`
			Edges []struct {
				Node struct {
					Caption string `json:"caption"`
					Status  string `json:"status"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"scheduledPosts"`
	}
	if err := json.Unmarshal(resp2.Data, &p2); err != nil {
		t.Fatal(err)
	}
	if len(p2.ScheduledPosts.Edges) != 2 || p2.ScheduledPosts.PageInfo.HasNextPage || !p2.ScheduledPosts.PageInfo.HasPreviousPage {
		t.Fatalf("unexpected page2: %+v", p2.ScheduledPosts)
	}
	if p2.ScheduledPosts.Edges[0].Node.Caption != "relay post #3" || p2.ScheduledPosts.Edges[1].Node.Status != "DRAFT" {
		t.Fatalf("unexpected page2 edges: %+v", p2.ScheduledPosts.Edges)
	}

	// Backward pagination using last + before.
	backResp := doGraphQL(t, srv, &tenant.owner, `query($before: Cursor) {
		scheduledPosts(last: 1, before: $before, orderBy: { field: SCHEDULED_FOR, direction: ASC }) {
			edges { node { caption } }
		}
	}`, map[string]any{"before": p2.ScheduledPosts.PageInfo.StartCursor})
	if len(backResp.Errors) != 0 {
		t.Fatalf("backward pagination errors: %+v", backResp.Errors)
	}
	if !bytes.Contains(backResp.Data, []byte(`"relay post #2"`)) {
		t.Fatalf("expected relay post #2 before page 2 startCursor, got %s", string(backResp.Data))
	}

	// WhereInput status filter.
	draftOnly := doGraphQL(t, srv, &tenant.owner, `{
		scheduledPosts(first: 10, where: { status: DRAFT }) {
			totalCount
			edges { node { status } }
		}
	}`, nil)
	if len(draftOnly.Errors) != 0 || !bytes.Contains(draftOnly.Data, []byte(`"totalCount":1`)) {
		t.Fatalf("expected 1 DRAFT post, data=%s errors=%+v", string(draftOnly.Data), draftOnly.Errors)
	}

	// Pagination cap (>100 and <0) rejected.
	for _, bad := range []int{101, -1} {
		capResp := doGraphQL(t, srv, &tenant.owner, `query($first: Int) { scheduledPosts(first: $first) { totalCount } }`, map[string]any{"first": bad})
		if len(capResp.Errors) == 0 || capResp.Errors[0].Extensions["code"] != "BAD_USER_INPUT" {
			t.Fatalf("expected BAD_USER_INPUT for first=%d, got %+v", bad, capResp.Errors)
		}
	}

	// 2. Relay Node(id) over all 8 curated types.
	postGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeScheduledPost, tenant.postIDs[0])
	connGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeChannelConnection, tenant.connectionID)
	attGID := internalgraphql.EncodeGlobalID(internalgraphql.NodePublicationAttempt, tenant.attemptIDs[0])
	varGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeCreativeVariant, tenant.variantID)
	apprGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeApproval, tenant.approvalID)
	assetGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeAsset, tenant.assetID)
	cmpGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeCampaign, tenant.campaignID)
	relGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeRelease, tenant.releaseID)

	nodeResp := doGraphQL(t, srv, &tenant.owner, `query($id: ID!) {
		node(id: $id) {
			__typename
			id
			... on ScheduledPost {
				caption
				channelConnection { id handle }
			}
		}
	}`, map[string]any{"id": postGID})
	if len(nodeResp.Errors) != 0 {
		t.Fatalf("node(postGID) errors: %+v", nodeResp.Errors)
	}
	if !bytes.Contains(nodeResp.Data, []byte(`"ScheduledPost"`)) || !bytes.Contains(nodeResp.Data, []byte(postGID)) || !bytes.Contains(nodeResp.Data, []byte(`"@relay"`)) {
		t.Fatalf("unexpected node response: %s", string(nodeResp.Data))
	}

	// 3. Relay Nodes(ids) across multiple entity types + missing ID -> null slot without error.
	missingGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeCampaign, "cmp_does_not_exist")
	nodesResp := doGraphQL(t, srv, &tenant.owner, `query($ids: [ID!]!) {
		nodes(ids: $ids) {
			__typename
			id
		}
	}`, map[string]any{
		"ids": []string{postGID, connGID, attGID, varGID, apprGID, assetGID, cmpGID, relGID, missingGID},
	})
	if len(nodesResp.Errors) != 0 {
		t.Fatalf("nodes(ids) errors: %+v", nodesResp.Errors)
	}
	var nodesData struct {
		Nodes []*struct {
			TypeName string `json:"__typename"`
			ID       string `json:"id"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(nodesResp.Data, &nodesData); err != nil {
		t.Fatal(err)
	}
	if len(nodesData.Nodes) != 9 || nodesData.Nodes[0].TypeName != "ScheduledPost" || nodesData.Nodes[7].TypeName != "Release" || nodesData.Nodes[8] != nil {
		t.Fatalf("unexpected nodes result: %+v", nodesData.Nodes)
	}

	// 4. Reject unknown / non-opted-in entity type in Node(id).
	userGID := base64.RawURLEncoding.EncodeToString([]byte("User:" + tenant.owner.UserID))
	badNodeResp := doGraphQL(t, srv, &tenant.owner, `query($id: ID!) { node(id: $id) { id } }`, map[string]any{"id": userGID})
	if len(badNodeResp.Errors) == 0 || badNodeResp.Errors[0].Extensions["code"] != "BAD_USER_INPUT" {
		t.Fatalf("expected BAD_USER_INPUT for non-opted-in User global ID, got %+v", badNodeResp.Errors)
	}
}

func TestGraphQLAdversarialTenantIsolationAndHumanOnlyMutations(t *testing.T) {
	db := requireTestDB(t)
	tenantA := seedTenant(t, db, "alpha", 2)
	tenantB := seedTenant(t, db, "beta", 2)

	srv, err := internalgraphql.NewServer(internalgraphql.Config{SQL: db.SQL})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Tenant A CANNOT fetch any of Tenant B's 8 entity types via Node(id).
	tenantBNodes := []string{
		internalgraphql.EncodeGlobalID(internalgraphql.NodeScheduledPost, tenantB.postIDs[0]),
		internalgraphql.EncodeGlobalID(internalgraphql.NodeChannelConnection, tenantB.connectionID),
		internalgraphql.EncodeGlobalID(internalgraphql.NodePublicationAttempt, tenantB.attemptIDs[0]),
		internalgraphql.EncodeGlobalID(internalgraphql.NodeCreativeVariant, tenantB.variantID),
		internalgraphql.EncodeGlobalID(internalgraphql.NodeApproval, tenantB.approvalID),
		internalgraphql.EncodeGlobalID(internalgraphql.NodeAsset, tenantB.assetID),
		internalgraphql.EncodeGlobalID(internalgraphql.NodeCampaign, tenantB.campaignID),
		internalgraphql.EncodeGlobalID(internalgraphql.NodeRelease, tenantB.releaseID),
	}
	for _, foreignGID := range tenantBNodes {
		resp := doGraphQL(t, srv, &tenantA.owner, `query($id: ID!) { node(id: $id) { id } }`, map[string]any{"id": foreignGID})
		if len(resp.Errors) != 0 {
			t.Fatalf("foreign node lookup should return null without leaking existence, got errors: %+v", resp.Errors)
		}
		if string(resp.Data) != `{"node":null}` {
			t.Fatalf("TENANT ISOLATION BREACH: Tenant A fetched Tenant B node %s: %s", foreignGID, string(resp.Data))
		}
	}

	// 2. Tenant A calling Nodes(ids) with mix of Tenant A and Tenant B IDs only sees Tenant A.
	postAGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeScheduledPost, tenantA.postIDs[0])
	postBGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeScheduledPost, tenantB.postIDs[0])
	mixResp := doGraphQL(t, srv, &tenantA.owner, `query($ids: [ID!]!) { nodes(ids: $ids) { id } }`, map[string]any{
		"ids": []string{postAGID, postBGID},
	})
	if len(mixResp.Errors) != 0 {
		t.Fatalf("mixed nodes errors: %+v", mixResp.Errors)
	}
	var mix struct {
		Nodes []*struct {
			ID string `json:"id"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(mixResp.Data, &mix); err != nil {
		t.Fatal(err)
	}
	if len(mix.Nodes) != 2 || mix.Nodes[0] == nil || mix.Nodes[0].ID != postAGID || mix.Nodes[1] != nil {
		t.Fatalf("TENANT ISOLATION BREACH in nodes(): %+v", mix.Nodes)
	}

	// 3. Adversarial WhereInput trying to filter by Tenant B's organizationID returns 0 rows.
	for _, query := range []string{
		`query($org: String!) { scheduledPosts(first: 20, where: { organizationID: $org }) { totalCount edges { node { id } } } }`,
		`query($org: String!) { channelConnections(first: 20, where: { organizationID: $org }) { totalCount edges { node { id } } } }`,
		`query($org: String!) { publicationAttempts(first: 20, where: { organizationID: $org }) { totalCount edges { node { id } } } }`,
		`query($org: String!) { creativeVariants(first: 20, where: { organizationID: $org }) { totalCount edges { node { id } } } }`,
		`query($org: String!) { approvals(first: 20, where: { organizationID: $org }) { totalCount edges { node { id } } } }`,
		`query($org: String!) { assets(first: 20, where: { organizationID: $org }) { totalCount edges { node { id } } } }`,
		`query($org: String!) { campaigns(first: 20, where: { organizationID: $org }) { totalCount edges { node { id } } } }`,
		`query($org: String!) { releases(first: 20, where: { organizationID: $org }) { totalCount edges { node { id } } } }`,
	} {
		resp := doGraphQL(t, srv, &tenantA.owner, query, map[string]any{"org": tenantB.orgID})
		if len(resp.Errors) != 0 || !bytes.Contains(resp.Data, []byte(`"totalCount":0`)) {
			t.Fatalf("TENANT ISOLATION BREACH with adversarial organizationID filter: data=%s errors=%+v", string(resp.Data), resp.Errors)
		}
	}

	// 4. Nested edges from Tenant A NEVER include Tenant B rows.
	nestedResp := doGraphQL(t, srv, &tenantA.owner, `{
		channelConnections(first: 20) { edges { node { organizationID scheduledPosts { organizationID } } } }
		creativeVariants(first: 20) { edges { node { organizationID sourceAsset { organizationID } approval { organizationID } } } }
	}`, nil)
	if len(nestedResp.Errors) != 0 {
		t.Fatalf("nested edges errors: %+v", nestedResp.Errors)
	}
	if bytes.Contains(nestedResp.Data, []byte(tenantB.orgID)) {
		t.Fatalf("TENANT ISOLATION BREACH: Tenant B orgID appeared in nested edges: %s", string(nestedResp.Data))
	}

	// 5. Missing organization context fails closed on both queries and mutations.
	noOrgResp := doGraphQL(t, srv, nil, `{ scheduledPosts(first: 5) { totalCount } }`, nil)
	if len(noOrgResp.Errors) == 0 || noOrgResp.Errors[0].Extensions["code"] != "UNAUTHENTICATED" {
		t.Fatalf("expected UNAUTHENTICATED without principal, got %+v", noOrgResp.Errors)
	}
	noOrgMut := doGraphQL(t, srv, nil, `mutation($id: ID!) { cancelScheduledPost(id: $id) { id } }`, map[string]any{"id": postAGID})
	if len(noOrgMut.Errors) == 0 {
		t.Fatalf("expected mutation without principal to fail closed")
	}

	// 6. Cross-tenant mutation attempts fail closed and leave Tenant B untouched.
	crossCancel := doGraphQL(t, srv, &tenantA.owner, `mutation($id: ID!) { cancelScheduledPost(id: $id) { id status } }`, map[string]any{"id": postBGID})
	if len(crossCancel.Errors) == 0 || crossCancel.Errors[0].Extensions["code"] != "NOT_FOUND" {
		t.Fatalf("expected NOT_FOUND on cross-tenant cancelScheduledPost, got %+v", crossCancel.Errors)
	}
	postB := db.Client.ScheduledPost.GetX(gqlTestSystemCtx(), tenantB.postIDs[0])
	if postB.Status != scheduledpost.StatusSCHEDULED {
		t.Fatalf("cross-tenant cancel mutated Tenant B post: status=%s", postB.Status)
	}

	varBGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeCreativeVariant, tenantB.variantID)
	crossDecide := doGraphQL(t, srv, &tenantA.owner, `mutation($id: ID!) {
		decideCreativeVariant(id: $id, input: { status: APPROVED }) { approval { status } }
	}`, map[string]any{"id": varBGID})
	if len(crossDecide.Errors) == 0 || crossDecide.Errors[0].Extensions["code"] != "NOT_FOUND" {
		t.Fatalf("expected NOT_FOUND on cross-tenant decideCreativeVariant, got %+v", crossDecide.Errors)
	}

	// 7. Human-only mutation RBAC: API key is REJECTED on decideCreativeVariant!
	varAGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeCreativeVariant, tenantA.variantID)
	keyDecide := doGraphQL(t, srv, &tenantA.scheduleKey, `mutation($id: ID!) {
		decideCreativeVariant(id: $id, input: { status: APPROVED }) { approval { status } }
	}`, map[string]any{"id": varAGID})
	if len(keyDecide.Errors) == 0 || keyDecide.Errors[0].Extensions["code"] != "FORBIDDEN" {
		t.Fatalf("expected FORBIDDEN for API key on human-only decideCreativeVariant, got %+v", keyDecide.Errors)
	}

	// API key WITHOUT post:schedule scope is REJECTED on cancelScheduledPost.
	readKeyCancel := doGraphQL(t, srv, &tenantA.readOnlyKey, `mutation($id: ID!) {
		cancelScheduledPost(id: $id) { id status }
	}`, map[string]any{"id": postAGID})
	if len(readKeyCancel.Errors) == 0 || readKeyCancel.Errors[0].Extensions["code"] != "FORBIDDEN" {
		t.Fatalf("expected FORBIDDEN for read-only API key on cancelScheduledPost, got %+v", readKeyCancel.Errors)
	}

	// Viewer role is REJECTED on createCampaign.
	viewerCreate := doGraphQL(t, srv, &tenantA.viewer, `mutation {
		createCampaign(input: { name: "Viewer attempt", objective: "Should fail" }) {
			campaign { id }
		}
	}`, nil)
	if len(viewerCreate.Errors) == 0 || viewerCreate.Errors[0].Extensions["code"] != "FORBIDDEN" {
		t.Fatalf("expected FORBIDDEN for viewer on createCampaign, got %+v", viewerCreate.Errors)
	}
}

func TestGraphQLTransactionalMutationsAndRollback(t *testing.T) {
	db := requireTestDB(t)
	ctx := gqlTestSystemCtx()
	tenant := seedTenant(t, db, "tx", 2)

	sched := &spyScheduler{}
	srv, err := internalgraphql.NewServer(internalgraphql.Config{
		SQL:       db.SQL,
		Scheduler: sched,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. createCampaign succeeds atomically + idempotency key replay returns created=false.
	relGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeRelease, tenant.releaseID)
	createMut := `mutation($input: CreateCampaignInput!) {
		createCampaign(input: $input) {
			created
			campaign { id name objective status }
		}
	}`
	createVars := map[string]any{
		"input": map[string]any{
			"name":           "Spring Launch",
			"objective":      "Drive developer signups",
			"releaseId":      relGID,
			"idempotencyKey": "gql-idem-key-1",
			"angles":         []map[string]any{{"title": "Speed", "hook": "Ship 2x faster"}},
		},
	}
	createResp1 := doGraphQL(t, srv, &tenant.owner, createMut, createVars)
	if len(createResp1.Errors) != 0 {
		t.Fatalf("createCampaign #1 errors: %+v", createResp1.Errors)
	}
	var c1 struct {
		CreateCampaign struct {
			Created  bool `json:"created"`
			Campaign struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"campaign"`
		} `json:"createCampaign"`
	}
	if err := json.Unmarshal(createResp1.Data, &c1); err != nil {
		t.Fatal(err)
	}
	if !c1.CreateCampaign.Created || c1.CreateCampaign.Campaign.Name != "Spring Launch" {
		t.Fatalf("unexpected createCampaign #1: %+v", c1.CreateCampaign)
	}

	// Replay with same idempotencyKey returns same campaign with created=false.
	createResp2 := doGraphQL(t, srv, &tenant.owner, createMut, createVars)
	if len(createResp2.Errors) != 0 {
		t.Fatalf("createCampaign replay errors: %+v", createResp2.Errors)
	}
	var c2 struct {
		CreateCampaign struct {
			Created  bool `json:"created"`
			Campaign struct {
				ID string `json:"id"`
			} `json:"campaign"`
		} `json:"createCampaign"`
	}
	if err := json.Unmarshal(createResp2.Data, &c2); err != nil {
		t.Fatal(err)
	}
	if c2.CreateCampaign.Created || c2.CreateCampaign.Campaign.ID != c1.CreateCampaign.Campaign.ID {
		t.Fatalf("idempotency replay failed: first=%+v second=%+v", c1.CreateCampaign, c2.CreateCampaign)
	}

	// 2. decideCreativeVariant succeeds for human owner and updates both Approval and Variant.
	varGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeCreativeVariant, tenant.variantID)
	decideResp := doGraphQL(t, srv, &tenant.owner, `mutation($id: ID!) {
		decideCreativeVariant(id: $id, input: { status: APPROVED, reason: "Looks great" }) {
			approval { id status reason }
			variant { id status }
		}
	}`, map[string]any{"id": varGID})
	if len(decideResp.Errors) != 0 {
		t.Fatalf("decideCreativeVariant errors: %+v", decideResp.Errors)
	}
	if !bytes.Contains(decideResp.Data, []byte(`"APPROVED"`)) {
		t.Fatalf("expected APPROVED in decideCreativeVariant response: %s", string(decideResp.Data))
	}

	// 3. cancelScheduledPost succeeds, updates DB, writes AuditLog, and calls scheduler.Cancel.
	post0GID := internalgraphql.EncodeGlobalID(internalgraphql.NodeScheduledPost, tenant.postIDs[0])
	cancelResp := doGraphQL(t, srv, &tenant.owner, `mutation($id: ID!) {
		cancelScheduledPost(id: $id) {
			id
			status
			channelConnection { handle }
		}
	}`, map[string]any{"id": post0GID})
	if len(cancelResp.Errors) != 0 {
		t.Fatalf("cancelScheduledPost errors: %+v", cancelResp.Errors)
	}
	if !bytes.Contains(cancelResp.Data, []byte(`"CANCELLED"`)) || !bytes.Contains(cancelResp.Data, []byte(`"@tx"`)) {
		t.Fatalf("unexpected cancelScheduledPost response: %s", string(cancelResp.Data))
	}
	if db.Client.ScheduledPost.GetX(ctx, tenant.postIDs[0]).Status != scheduledpost.StatusCANCELLED {
		t.Fatal("expected post0 to be CANCELLED in DB")
	}
	if len(sched.cancelled) != 1 || sched.cancelled[0] != tenant.postIDs[0] {
		t.Fatalf("expected scheduler.Cancel(%s), got %v", tenant.postIDs[0], sched.cancelled)
	}

	// 4. Transactioner ROLLBACK proof #1: multi-mutation request where second fails
	// rolls back the first mutation (ZERO persisted Campaign or AuditLog rows).
	auditCountBefore := db.Client.AuditLog.Query().Where(auditlog.OrganizationID(tenant.orgID)).CountX(ctx)
	missingPostGID := internalgraphql.EncodeGlobalID(internalgraphql.NodeScheduledPost, "post_missing_rollback")
	multiFail := doGraphQL(t, srv, &tenant.owner, `mutation($missingId: ID!) {
		first: createCampaign(input: { name: "Must Roll Back", objective: "Atomic test" }) {
			campaign { id }
		}
		second: cancelScheduledPost(id: $missingId) {
			id
		}
	}`, map[string]any{"missingId": missingPostGID})
	if len(multiFail.Errors) == 0 {
		t.Fatal("expected second mutation error")
	}
	rolledBackExists := db.Client.Campaign.Query().
		Where(campaign.OrganizationID(tenant.orgID), campaign.Name("Must Roll Back")).
		ExistX(ctx)
	if rolledBackExists {
		t.Fatal("Transactioner rollback failed: Campaign from first mutation was committed despite second mutation error")
	}
	auditCountAfter := db.Client.AuditLog.Query().Where(auditlog.OrganizationID(tenant.orgID)).CountX(ctx)
	if auditCountAfter != auditCountBefore {
		t.Fatalf("Transactioner rollback failed: AuditLog count changed from %d to %d", auditCountBefore, auditCountAfter)
	}

	// 5. Transactioner ROLLBACK proof #2: scheduler.Cancel failure rolls back DB cancellation.
	sched.err = errors.New("temporal unavailable")
	post1GID := internalgraphql.EncodeGlobalID(internalgraphql.NodeScheduledPost, tenant.postIDs[1])
	schedFail := doGraphQL(t, srv, &tenant.owner, `mutation($id: ID!) {
		cancelScheduledPost(id: $id) { id status }
	}`, map[string]any{"id": post1GID})
	if len(schedFail.Errors) == 0 {
		t.Fatal("expected error when scheduler.Cancel fails")
	}
	if got := db.Client.ScheduledPost.GetX(ctx, tenant.postIDs[1]).Status; got != scheduledpost.StatusSCHEDULED {
		t.Fatalf("Transactioner rollback failed after scheduler error: post1 status = %s, want SCHEDULED", got)
	}
}

func TestGraphQLNestedQueryBudgetNoNPlusOne(t *testing.T) {
	db := requireTestDB(t)
	ctx := gqlTestSystemCtx()
	tenant := seedTenant(t, db, "budget", 2)

	// Add a second creative variant + asset + approval so initial N = 2 for both queries.
	seedVariants := func(startIdx, count int) {
		now := time.Now().UTC().Truncate(time.Millisecond)
		for i := startIdx; i < startIdx+count; i++ {
			suffix := fmt.Sprintf("extra_%02d_%s", i, cuid.New())
			as := db.Client.Asset.Create().
				SetID("asset_" + suffix).
				SetOrganizationID(tenant.orgID).
				SetObjectKey("org/" + tenant.orgID + "/" + suffix + ".png").
				SetMediaType("image/png").
				SetBytes(1024 + i).
				SetStatus(asset.StatusUPLOADED).
				SetCreatedAt(now.Add(time.Duration(i) * time.Minute)).
				SaveX(ctx)
			cv := db.Client.CreativeVariant.Create().
				SetID("var_" + suffix).
				SetOrganizationID(tenant.orgID).
				SetSourceAssetID(as.ID).
				SetReleaseID(tenant.releaseID).
				SetBrandKitID(tenant.brandKitID).
				SetBrandKitVersion(1).
				SetTemplateID(tenant.templateID).
				SetTemplateVersion(1).
				SetRevision(i + 2).
				SetAspectRatio("16:9").
				SetStatus(creativevariant.StatusDRAFT).
				SetCreatedByUserID(tenant.owner.UserID).
				SetCreatedAt(now.Add(time.Duration(i) * time.Minute)).
				SaveX(ctx)
			db.Client.Approval.Create().
				SetID("appr_" + suffix).
				SetOrganizationID(tenant.orgID).
				SetVariantID(cv.ID).
				SetStatus(approval.StatusPENDING).
				SetCreatedAt(now.Add(time.Duration(i) * time.Minute)).
				SaveX(ctx)
		}
	}
	seedVariants(0, 1) // total creative variants = 2

	seedPosts := func(startIdx, count int) {
		now := time.Now().UTC().Truncate(time.Millisecond)
		for i := startIdx; i < startIdx+count; i++ {
			suffix := fmt.Sprintf("extra_%02d_%s", i, cuid.New())
			post := db.Client.ScheduledPost.Create().
				SetID("post_" + suffix).
				SetOrganizationID(tenant.orgID).
				SetVariantID(tenant.variantID).
				SetChannelConnectionID(tenant.connectionID).
				SetScheduledFor(now.Add(time.Duration(i+10) * time.Hour)).
				SetStatus(scheduledpost.StatusSCHEDULED).
				SetCaption(fmt.Sprintf("extra post %d", i)).
				SetIdempotencyKey("idem_" + suffix).
				SetCreatedAt(now.Add(time.Duration(i) * time.Minute)).
				SetUpdatedAt(now.Add(time.Duration(i) * time.Minute)).
				SaveX(ctx)
			for a := 1; a <= 2; a++ {
				db.Client.PublicationAttempt.Create().
					SetID(fmt.Sprintf("att_%s_%d", suffix, a)).
					SetOrganizationID(tenant.orgID).
					SetScheduledPostID(post.ID).
					SetAttemptNumber(a).
					SetStartedAt(now.Add(time.Duration(i*5+a) * time.Minute)).
					SetOutcome(publicationattempt.OutcomeSUCCEEDED).
					SaveX(ctx)
			}
		}
	}

	baseDrv := entsql.OpenDB(dialect.Postgres, db.SQL)
	recDrv, recorder := dbtest.NewRecordingDriver(baseDrv)
	srv, err := internalgraphql.NewServer(internalgraphql.Config{
		Driver: recDrv,
	})
	if err != nil {
		t.Fatal(err)
	}

	postsQuery := `{
		scheduledPosts(first: 20, orderBy: { field: SCHEDULED_FOR, direction: ASC }) {
			edges {
				node {
					id
					caption
					status
					channelConnection { id platform handle }
					attempts { id attemptNumber outcome }
				}
			}
		}
	}`
	variantsQuery := `{
		creativeVariants(first: 20, orderBy: { field: CREATED_AT, direction: ASC }) {
			edges {
				node {
					id
					status
					sourceAsset { id mediaType bytes }
					approval { id status }
				}
			}
		}
	}`

	// Run with 2 records.
	recorder.Reset()
	respPosts2 := doGraphQL(t, srv, &tenant.owner, postsQuery, nil)
	if len(respPosts2.Errors) != 0 {
		t.Fatalf("posts(2) errors: %+v", respPosts2.Errors)
	}
	postsQueries2 := recorder.Count()
	recorder.AssertBudget(t, dbtest.QueryBudget{
		Name:          "scheduledPosts(2) -> channelConnection & attempts",
		MaxQueries:    4,
		MaxDuplicates: 1,
	})

	recorder.Reset()
	respVars2 := doGraphQL(t, srv, &tenant.owner, variantsQuery, nil)
	if len(respVars2.Errors) != 0 {
		t.Fatalf("variants(2) errors: %+v", respVars2.Errors)
	}
	varsQueries2 := recorder.Count()
	recorder.AssertBudget(t, dbtest.QueryBudget{
		Name:          "creativeVariants(2) -> sourceAsset & approval",
		MaxQueries:    4,
		MaxDuplicates: 1,
	})

	// Scale up from 2 -> 12 records for BOTH entities.
	seedPosts(0, 10)    // total scheduled posts = 12 (24 attempts)
	seedVariants(1, 10) // total creative variants = 12 (12 assets, 12 approvals)

	recorder.Reset()
	respPosts12 := doGraphQL(t, srv, &tenant.owner, postsQuery, nil)
	if len(respPosts12.Errors) != 0 {
		t.Fatalf("posts(12) errors: %+v", respPosts12.Errors)
	}
	postsQueries12 := recorder.Count()
	recorder.AssertBudget(t, dbtest.QueryBudget{
		Name:          "scheduledPosts(12) -> channelConnection & attempts",
		MaxQueries:    4,
		MaxDuplicates: 1,
	})
	if postsQueries12 != postsQueries2 {
		t.Fatalf("N+1 regression on scheduledPosts: 2 records ran %d SQL queries, 12 records ran %d SQL queries", postsQueries2, postsQueries12)
	}

	recorder.Reset()
	respVars12 := doGraphQL(t, srv, &tenant.owner, variantsQuery, nil)
	if len(respVars12.Errors) != 0 {
		t.Fatalf("variants(12) errors: %+v", respVars12.Errors)
	}
	varsQueries12 := recorder.Count()
	recorder.AssertBudget(t, dbtest.QueryBudget{
		Name:          "creativeVariants(12) -> sourceAsset & approval",
		MaxQueries:    4,
		MaxDuplicates: 1,
	})
	if varsQueries12 != varsQueries2 {
		t.Fatalf("N+1 regression on creativeVariants: 2 records ran %d SQL queries, 12 records ran %d SQL queries", varsQueries2, varsQueries12)
	}
}

func TestGraphQLThroughInternalHTTPAPI(t *testing.T) {
	db := requireTestDB(t)
	tenantA := seedTenant(t, db, "httpa", 1)
	tenantB := seedTenant(t, db, "httpb", 1)

	gqlSrv, err := internalgraphql.NewServer(internalgraphql.Config{SQL: db.SQL})
	if err != nil {
		t.Fatal(err)
	}
	store := publishing.NewRepository(db.Client)
	cfg := product.NewConfiguration(db.Client)
	handler := httpapi.NewWithGraphQL(store, &spyScheduler{}, nil, "svc-secret", cfg, nil, gqlSrv)

	req := httptest.NewRequest(http.MethodPost, "/v1/graphql", bytes.NewReader([]byte(`{"query":"{ campaigns(first: 10) { totalCount edges { node { name } } } }"}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer svc-secret")
	req.Header.Set("X-Organization-ID", tenantA.orgID)
	req.Header.Set("X-User-ID", tenantA.owner.UserID)
	req.Header.Set("X-Session-ID", tenantA.owner.SessionID)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/graphql status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"Campaign httpa"`)) || bytes.Contains(rec.Body.Bytes(), []byte(`"Campaign httpb"`)) {
		t.Fatalf("unexpected HTTP GraphQL body (possible tenant leak): %s", rec.Body.String())
	}
	_ = tenantB
}
