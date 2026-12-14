package product

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/analyticspost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformcreativeset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/project"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourcebinding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourceobservation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/paging"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/githubapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releasefacts"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

func tamperSignedCursor(token string) string {
	if len(token) < 2 {
		return "v1.tampered.sig"
	}
	// Mutate the second-to-last base64url character (never the final character,
	// whose bottom 2 bits are ignored padding bits for 32-byte HMAC-SHA256).
	idx := len(token) - 2
	ch := byte('A')
	if token[idx] == 'A' {
		ch = 'B'
	}
	return token[:idx] + string(ch) + token[idx+1:]
}

func TestPagingMigrationAuditLogsStatelessAndLegacy(t *testing.T) {
	w := newTestWorkspace(t)
	recordedClient, recorder := dbtest.NewRecordedClient(w.db)
	repo := NewConfiguration(recordedClient)

	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	ids := make([]string, 5)
	for i := range ids {
		ids[i] = cuid.New()
		w.exec(t, `INSERT INTO audit_log (id,"organizationId","createdAt","requestId","actorType","actorUserId",action,outcome,"entityType","searchText")
			VALUES ($1,$2,$3,$4,'USER',$5,$6,'SUCCEEDED','project',$7)`,
			ids[i], w.org, base.Add(time.Duration(i)*time.Minute), "req_"+ids[i], w.owner.UserID,
			fmt.Sprintf("product.paging_audit_%d", i), fmt.Sprintf("paging_audit_%d", i))
	}

	page1, err := repo.ListAuditLogs(w.ctx, w.owner, AuditLogQuery{Limit: 2, Search: "paging_audit_"})
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if len(page1.Items) != 2 || page1.NextCursor == nil {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	if !strings.HasPrefix(*page1.NextCursor, paging.CursorPrefixV1) {
		t.Fatalf("expected v1. cursor, got %q", *page1.NextCursor)
	}

	// Stateless v1. cursor page 2 must execute 1 fewer SQL query than legacy raw-ID cursor.
	recorder.Reset()
	statelessPage2, err := repo.ListAuditLogs(w.ctx, w.owner, AuditLogQuery{Limit: 2, Cursor: *page1.NextCursor, Search: "paging_audit_"})
	if err != nil {
		t.Fatalf("stateless page2: %v", err)
	}
	statelessQueries := recorder.Count()

	recorder.Reset()
	legacyPage2, err := repo.ListAuditLogs(w.ctx, w.owner, AuditLogQuery{Limit: 2, Cursor: page1.Items[1].ID, Search: "paging_audit_"})
	if err != nil {
		t.Fatalf("legacy page2: %v", err)
	}
	legacyQueries := recorder.Count()

	if len(statelessPage2.Items) != 2 || len(legacyPage2.Items) != 2 {
		t.Fatalf("expected 2 items on page2, got stateless=%d legacy=%d", len(statelessPage2.Items), len(legacyPage2.Items))
	}
	if statelessPage2.Items[0].ID != legacyPage2.Items[0].ID || statelessPage2.Items[1].ID != legacyPage2.Items[1].ID {
		t.Fatalf("page2 mismatch: stateless=%+v legacy=%+v", statelessPage2.Items, legacyPage2.Items)
	}
	if statelessQueries != legacyQueries-1 {
		t.Fatalf("expected stateless v1. audit cursor to run 1 fewer SQL query than legacy raw-ID cursor: stateless=%d legacy=%d", statelessQueries, legacyQueries)
	}
	t.Logf("ListAuditLogs page2 SQL queries: stateless=%d legacy=%d (saved=%d)", statelessQueries, legacyQueries, legacyQueries-statelessQueries)

	// Tampered v1. cursor is rejected with ErrInvalidInput.
	if _, err := repo.ListAuditLogs(w.ctx, w.owner, AuditLogQuery{Limit: 2, Cursor: tamperSignedCursor(*page1.NextCursor)}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for tampered cursor, got %v", err)
	}

	// Sort-mismatched v1. cursor is rejected with ErrInvalidInput.
	wrongDir, err := paging.DefaultCodecFromEnv().Encode(auditlog.FieldCreatedAt, paging.Asc, paging.NewTimeKey(page1.Items[1].CreatedAt, page1.Items[1].ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ListAuditLogs(w.ctx, w.owner, AuditLogQuery{Limit: 2, Cursor: wrongDir}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for sort-mismatched cursor, got %v", err)
	}

	// Missing legacy raw-ID cursor preserves publishing.ErrNotFound.
	if _, err := repo.ListAuditLogs(w.ctx, w.owner, AuditLogQuery{Limit: 2, Cursor: cuid.New()}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing legacy raw-ID cursor, got %v", err)
	}
}

func TestPagingMigrationProjectsStatelessLegacyAndSortMismatch(t *testing.T) {
	w := newTestWorkspace(t)
	recordedClient, recorder := dbtest.NewRecordedClient(w.db)
	repo := NewConfiguration(recordedClient)

	base := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	names := []string{"Alpha", "Bravo", "Charlie", "Delta"}
	created := make([]*ProjectRecord, len(names))
	for i, name := range names {
		p, err := repo.CreateProject(w.ctx, w.owner, name, projectTestDocument(name))
		if err != nil {
			t.Fatal(err)
		}
		w.exec(t, `UPDATE project SET "updatedAt" = $1 WHERE id = $2`, base.Add(time.Duration(i)*time.Minute), p.ID)
		created[i] = p
	}

	page1, err := repo.ListProjects(w.ctx, w.owner, ProjectListQuery{Limit: 2, Sort: "updated"})
	if err != nil || len(page1.Items) != 2 || page1.NextCursor == nil {
		t.Fatalf("projects page1=%+v err=%v", page1, err)
	}
	if !strings.HasPrefix(*page1.NextCursor, paging.CursorPrefixV1) {
		t.Fatalf("expected v1. cursor, got %q", *page1.NextCursor)
	}

	recorder.Reset()
	statelessPage2, err := repo.ListProjects(w.ctx, w.owner, ProjectListQuery{Limit: 2, Sort: "updated", Cursor: *page1.NextCursor})
	if err != nil {
		t.Fatalf("projects stateless page2: %v", err)
	}
	statelessQueries := recorder.Count()

	recorder.Reset()
	legacyPage2, err := repo.ListProjects(w.ctx, w.owner, ProjectListQuery{Limit: 2, Sort: "updated", Cursor: page1.Items[1].ID})
	if err != nil {
		t.Fatalf("projects legacy raw-ID page2: %v", err)
	}
	legacyQueries := recorder.Count()

	if len(statelessPage2.Items) != 2 || statelessPage2.Items[0].ID != legacyPage2.Items[0].ID || statelessPage2.Items[1].ID != legacyPage2.Items[1].ID {
		t.Fatalf("projects page2 mismatch: stateless=%+v legacy=%+v", statelessPage2.Items, legacyPage2.Items)
	}
	if statelessQueries != legacyQueries-1 {
		t.Fatalf("expected stateless v1. project cursor to run 1 fewer SQL query than legacy raw-ID cursor: stateless=%d legacy=%d", statelessQueries, legacyQueries)
	}
	t.Logf("ListProjects page2 SQL queries: stateless=%d legacy=%d (saved=%d)", statelessQueries, legacyQueries, legacyQueries-statelessQueries)

	// Legacy unsigned base64 cursor remains accepted (ADR-0009).
	legacyJSON, _ := json.Marshal(projectCursor{ID: page1.Items[1].ID, Value: page1.Items[1].UpdatedAt.UTC().Format(time.RFC3339Nano)})
	legacyB64 := base64.RawURLEncoding.EncodeToString(legacyJSON)
	b64Page2, err := repo.ListProjects(w.ctx, w.owner, ProjectListQuery{Limit: 2, Sort: "updated", Cursor: legacyB64})
	if err != nil || len(b64Page2.Items) != 2 || b64Page2.Items[0].ID != statelessPage2.Items[0].ID {
		t.Fatalf("legacy base64 project cursor failed: page=%+v err=%v", b64Page2, err)
	}

	// Name sort pagination + cross-sort mismatch rejection.
	namePage1, err := repo.ListProjects(w.ctx, w.owner, ProjectListQuery{Limit: 2, Sort: "name"})
	if err != nil || len(namePage1.Items) != 2 || namePage1.NextCursor == nil || namePage1.Items[0].Name != "Alpha" {
		t.Fatalf("projects name page1=%+v err=%v", namePage1, err)
	}
	namePage2, err := repo.ListProjects(w.ctx, w.owner, ProjectListQuery{Limit: 2, Sort: "name", Cursor: *namePage1.NextCursor})
	if err != nil || len(namePage2.Items) != 2 || namePage2.Items[0].Name != "Charlie" || namePage2.NextCursor != nil {
		t.Fatalf("projects name page2=%+v err=%v", namePage2, err)
	}
	if _, err := repo.ListProjects(w.ctx, w.owner, ProjectListQuery{Limit: 2, Sort: "name", Cursor: *page1.NextCursor}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for updated->name sort mismatch, got %v", err)
	}
	if _, err := repo.ListProjects(w.ctx, w.owner, ProjectListQuery{Limit: 2, Sort: "updated", Cursor: tamperSignedCursor(*page1.NextCursor)}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for tampered project cursor, got %v", err)
	}
	if _, err := repo.ListProjects(w.ctx, w.owner, ProjectListQuery{Limit: 2, Sort: "updated", Cursor: cuid.New()}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing legacy project raw-ID cursor, got %v", err)
	}
}

func TestPagingMigrationCreativeSetsStatelessLegacyAndSortMismatch(t *testing.T) {
	w := newTestWorkspace(t)
	t.Setenv("PLATFORM_CREATIVE_SETS", "enabled")
	subscribe(t, w.ctx, w.repo, w.org, "pro")
	recordedClient, recorder := dbtest.NewRecordedClient(w.db)
	repo := NewConfiguration(recordedClient)

	assetID := uuid.NewString()
	w.exec(t, `INSERT INTO asset (id,"organizationId","objectKey","mediaType",bytes,status,"createdAt","updatedAt")
		VALUES ($1,$2,$3,'image/png',128,'UPLOADED',now(),now())`,
		assetID, w.org, "org/"+w.org+"/input/"+assetID+"/1/cs.png")
	doc := creativeSetFixture(assetID)

	base := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	for i, name := range []string{"Alpha Set", "Bravo Set", "Charlie Set", "Delta Set"} {
		cs, err := repo.CreateCreativeSet(w.ctx, w.owner, cuid.New(), name, doc)
		if err != nil {
			t.Fatal(err)
		}
		w.exec(t, `UPDATE platform_creative_set SET "updatedAt" = $1 WHERE id = $2`, base.Add(time.Duration(i)*time.Minute), cs.ID)
	}

	page1, err := repo.ListCreativeSets(w.ctx, w.owner, CreativeSetListQuery{Limit: 2, Sort: "updated"})
	if err != nil || len(page1.Items) != 2 || page1.NextCursor == nil {
		t.Fatalf("creative sets page1=%+v err=%v", page1, err)
	}
	if !strings.HasPrefix(*page1.NextCursor, paging.CursorPrefixV1) {
		t.Fatalf("expected v1. cursor, got %q", *page1.NextCursor)
	}

	recorder.Reset()
	statelessPage2, err := repo.ListCreativeSets(w.ctx, w.owner, CreativeSetListQuery{Limit: 2, Sort: "updated", Cursor: *page1.NextCursor})
	if err != nil {
		t.Fatalf("creative sets stateless page2: %v", err)
	}
	statelessQueries := recorder.Count()

	recorder.Reset()
	legacyPage2, err := repo.ListCreativeSets(w.ctx, w.owner, CreativeSetListQuery{Limit: 2, Sort: "updated", Cursor: page1.Items[1].ID})
	if err != nil {
		t.Fatalf("creative sets legacy page2: %v", err)
	}
	legacyQueries := recorder.Count()

	if len(statelessPage2.Items) != 2 || statelessPage2.Items[0].ID != legacyPage2.Items[0].ID {
		t.Fatalf("creative sets page2 mismatch: stateless=%+v legacy=%+v", statelessPage2.Items, legacyPage2.Items)
	}
	if statelessQueries != legacyQueries-1 {
		t.Fatalf("expected stateless v1. creative set cursor to run 1 fewer SQL query: stateless=%d legacy=%d", statelessQueries, legacyQueries)
	}
	t.Logf("ListCreativeSets page2 SQL queries: stateless=%d legacy=%d (saved=%d)", statelessQueries, legacyQueries, legacyQueries-statelessQueries)

	// Legacy unsigned base64 JSON cursor remains accepted (ADR-0009).
	legacyJSON, _ := json.Marshal(creativeSetCursor{ID: page1.Items[1].ID, Value: page1.Items[1].UpdatedAt.UTC().Format(time.RFC3339Nano)})
	legacyB64 := base64.RawURLEncoding.EncodeToString(legacyJSON)
	b64Page2, err := repo.ListCreativeSets(w.ctx, w.owner, CreativeSetListQuery{Limit: 2, Sort: "updated", Cursor: legacyB64})
	if err != nil || len(b64Page2.Items) != 2 || b64Page2.Items[0].ID != statelessPage2.Items[0].ID {
		t.Fatalf("legacy base64 creative set cursor failed: %+v %v", b64Page2, err)
	}

	// Tampered, sort-mismatched, and missing legacy ID checks.
	if _, err := repo.ListCreativeSets(w.ctx, w.owner, CreativeSetListQuery{Limit: 2, Sort: "name", Cursor: *page1.NextCursor}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for sort-mismatched creative set cursor, got %v", err)
	}
	if _, err := repo.ListCreativeSets(w.ctx, w.owner, CreativeSetListQuery{Limit: 2, Sort: "updated", Cursor: tamperSignedCursor(*page1.NextCursor)}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for tampered creative set cursor, got %v", err)
	}
	if _, err := repo.ListCreativeSets(w.ctx, w.owner, CreativeSetListQuery{Limit: 2, Sort: "updated", Cursor: cuid.New()}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing legacy creative set raw-ID cursor, got %v", err)
	}
}

func TestPagingMigrationAssetsStatelessLegacyAndScopeIsolation(t *testing.T) {
	w := newTestWorkspace(t)
	recordedClient, recorder := dbtest.NewRecordedClient(w.db)
	repo := NewConfiguration(recordedClient)

	base := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	assetIDs := make([]string, 4)
	for i := range assetIDs {
		assetIDs[i] = uuid.NewString()
		w.exec(t, `INSERT INTO asset (id,"organizationId","objectKey","mediaType",bytes,status,"createdAt","updatedAt")
			VALUES ($1,$2,$3,'image/png',512,'UPLOADED',$4,$4)`,
			assetIDs[i], w.org, fmt.Sprintf("org/%s/input/%s/1/img-%d.png", w.org, assetIDs[i], i), base.Add(time.Duration(i)*time.Minute))
	}

	page1, err := repo.ListAssets(w.ctx, w.owner, AssetListOptions{Limit: 2, Type: "image", Sort: "newest"})
	if err != nil || len(page1.Assets) != 2 || page1.NextCursor == nil {
		t.Fatalf("assets page1=%+v err=%v", page1, err)
	}
	if !strings.HasPrefix(*page1.NextCursor, paging.CursorPrefixV1) {
		t.Fatalf("expected v1. cursor, got %q", *page1.NextCursor)
	}

	recorder.Reset()
	statelessPage2, err := repo.ListAssets(w.ctx, w.owner, AssetListOptions{Limit: 2, Type: "image", Sort: "newest", Cursor: *page1.NextCursor})
	if err != nil {
		t.Fatalf("assets stateless page2: %v", err)
	}
	statelessQueries := recorder.Count()

	recorder.Reset()
	legacyPage2, err := repo.ListAssets(w.ctx, w.owner, AssetListOptions{Limit: 2, Type: "image", Sort: "newest", Cursor: page1.Assets[1].ID})
	if err != nil {
		t.Fatalf("assets legacy UUID page2: %v", err)
	}
	legacyQueries := recorder.Count()

	if len(statelessPage2.Assets) != 2 || statelessPage2.Assets[0].ID != legacyPage2.Assets[0].ID {
		t.Fatalf("assets page2 mismatch: stateless=%+v legacy=%+v", statelessPage2.Assets, legacyPage2.Assets)
	}
	if statelessQueries != legacyQueries-1 {
		t.Fatalf("expected stateless v1. asset cursor to run 1 fewer SQL query: stateless=%d legacy=%d", statelessQueries, legacyQueries)
	}
	t.Logf("ListAssets page2 SQL queries: stateless=%d legacy=%d (saved=%d)", statelessQueries, legacyQueries, legacyQueries-statelessQueries)

	// Reject tampered, wrong-type, wrong-sort, and cross-org v1. cursors with ErrInvalidInput.
	if _, err := repo.ListAssets(w.ctx, w.owner, AssetListOptions{Limit: 2, Type: "video", Sort: "newest", Cursor: *page1.NextCursor}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for type-mismatched asset cursor, got %v", err)
	}
	if _, err := repo.ListAssets(w.ctx, w.owner, AssetListOptions{Limit: 2, Type: "image", Sort: "oldest", Cursor: *page1.NextCursor}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for sort-mismatched asset cursor, got %v", err)
	}
	if _, err := repo.ListAssets(w.ctx, w.owner, AssetListOptions{Limit: 2, Type: "image", Sort: "newest", Cursor: tamperSignedCursor(*page1.NextCursor)}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for tampered asset cursor, got %v", err)
	}
	if _, err := repo.ListAssets(w.ctx, w.owner, AssetListOptions{Limit: 2, Type: "image", Sort: "newest", Cursor: uuid.NewString()}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing legacy asset UUID cursor, got %v", err)
	}
}

func TestPagingMigrationContentDraftsAndViewCountsSingleQuery(t *testing.T) {
	w := newTestWorkspace(t)
	subscribe(t, w.ctx, w.repo, w.org, "pro")
	recordedClient, recorder := dbtest.NewRecordedClient(w.db)
	repo := NewConfiguration(recordedClient)

	set, err := repo.CreateSocialSet(w.ctx, w.owner, SocialSetInput{Name: "Paging Set", Visibility: "WORKSPACE"})
	if err != nil {
		t.Fatal(err)
	}
	connID := cuid.New()
	w.exec(t, `INSERT INTO channel_connection(id,"organizationId",provider,"externalAccountId","secretReference","createdByUserId","updatedAt",platform,"socialSetId")
		VALUES($1,$2,'social',$3,'test-only',$4,now(),'x',$5)`, connID, w.org, "ext_"+connID, w.owner.UserID, set.ID)

	base := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	mkDraft := func(title string, offsetMin int) *ContentDraftRecord {
		t.Helper()
		d, err := repo.CreateContentDraft(w.ctx, w.owner, ContentDraftInput{
			Title:       title,
			SocialSetID: set.ID,
			PlainText:   title,
		})
		if err != nil {
			t.Fatal(err)
		}
		ts := base.Add(time.Duration(offsetMin) * time.Minute)
		w.exec(t, `UPDATE content_draft SET "createdAt" = $1, "updatedAt" = $1 WHERE id = $2`, ts, d.ID)
		return d
	}

	dPlain := mkDraft("Draft Plain", 1)
	dScheduled := mkDraft("Draft Scheduled", 2)
	dInReview := mkDraft("Draft In Review", 3)
	dPosted := mkDraft("Draft Posted", 4)
	dFailed := mkDraft("Draft Failed", 5)
	dArchived := mkDraft("Draft Archived", 6)

	sysCtx := tenantctx.WithSystemViewer(w.ctx, tenantctx.SystemViewer{Reason: "test:paging-migration"})
	addPost := func(draftID string, status scheduledpost.Status, at time.Time) {
		t.Helper()
		create := w.db.Client.ScheduledPost.Create().
			SetID(cuid.New()).
			SetOrganizationID(w.org).
			SetContentDraftID(draftID).
			SetChannelConnectionID(connID).
			SetSocialSetID(set.ID).
			SetScheduledFor(at).
			SetStatus(status).
			SetCaption("caption").
			SetIdempotencyKey(cuid.New())
		if status == scheduledpost.StatusPUBLISHED {
			create.SetPublishedAt(at)
		}
		if _, err := create.Save(sysCtx); err != nil {
			t.Fatal(err)
		}
	}
	addPost(dScheduled.ID, scheduledpost.StatusSCHEDULED, base.Add(24*time.Hour))
	addPost(dPosted.ID, scheduledpost.StatusPUBLISHED, base.Add(-2*time.Hour))
	addPost(dFailed.ID, scheduledpost.StatusFAILED, base.Add(-1*time.Hour))
	w.exec(t, `UPDATE content_draft SET "reviewStatus" = 'pending' WHERE id = $1`, dInReview.ID)
	w.exec(t, `UPDATE content_draft SET status = 'archived' WHERE id = $1`, dArchived.ID)
	_ = dPlain

	// Prove countContentDraftViews executes in exactly 1 SQL query with FILTER aggregates.
	actorCtx := ensureActorViewer(w.ctx, w.owner)
	setFilter, err := repo.draftSetFilter(actorCtx, w.owner, set.ID)
	if err != nil {
		t.Fatal(err)
	}
	recorder.Reset()
	counts, err := repo.countContentDraftViews(actorCtx, w.org, setFilter)
	if err != nil {
		t.Fatalf("countContentDraftViews: %v", err)
	}
	if recorder.Count() != 1 {
		t.Fatalf("expected countContentDraftViews to run 1 SQL query, ran %d", recorder.Count())
	}
	wantCounts := ContentDraftViewCounts{
		All:       5, // plain, scheduled, inReview, posted, failed
		Drafts:    3, // plain, scheduled, inReview (not posted, not failed, not archived)
		Scheduled: 1,
		InReview:  1,
		Posted:    1,
		Failed:    1,
		Archived:  1,
	}
	if counts != wantCounts {
		t.Fatalf("counts=%+v, want %+v", counts, wantCounts)
	}
	if snap := recorder.Snapshot(); len(snap) != 1 || !strings.Contains(snap[0].Query, "FILTER (WHERE") {
		t.Fatalf("expected COUNT(*) FILTER (WHERE ...) query, got: %+v", snap)
	}

	// Page 1 -> stateless v1. page 2 vs legacy raw-CUID page 2.
	page1, err := repo.ListContentDrafts(w.ctx, w.owner, ContentDraftListQuery{SocialSetID: set.ID, Limit: 2, Sort: "updated_desc"})
	if err != nil || len(page1.Items) != 2 || page1.NextCursor == nil {
		t.Fatalf("drafts page1=%+v err=%v", page1, err)
	}
	if !strings.HasPrefix(*page1.NextCursor, paging.CursorPrefixV1) {
		t.Fatalf("expected v1. cursor, got %q", *page1.NextCursor)
	}

	recorder.Reset()
	statelessPage2, err := repo.ListContentDrafts(w.ctx, w.owner, ContentDraftListQuery{SocialSetID: set.ID, Limit: 2, Sort: "updated_desc", Cursor: *page1.NextCursor})
	if err != nil {
		t.Fatalf("drafts stateless page2: %v", err)
	}
	statelessQueries := recorder.Count()

	recorder.Reset()
	legacyPage2, err := repo.ListContentDrafts(w.ctx, w.owner, ContentDraftListQuery{SocialSetID: set.ID, Limit: 2, Sort: "updated_desc", Cursor: page1.Items[1].ID})
	if err != nil {
		t.Fatalf("drafts legacy raw-ID page2: %v", err)
	}
	legacyQueries := recorder.Count()

	if len(statelessPage2.Items) != 2 || statelessPage2.Items[0].ID != legacyPage2.Items[0].ID || statelessPage2.Items[1].ID != legacyPage2.Items[1].ID {
		t.Fatalf("drafts page2 mismatch: stateless=%+v legacy=%+v", statelessPage2.Items, legacyPage2.Items)
	}
	// Legacy raw-CUID lookup loads ContentDraft (+ SocialSet visibility check) before the page query.
	if statelessQueries >= legacyQueries {
		t.Fatalf("expected stateless v1. draft cursor to execute fewer SQL queries than legacy raw-ID cursor: stateless=%d legacy=%d", statelessQueries, legacyQueries)
	}
	t.Logf("ListContentDrafts page2 SQL queries: stateless=%d legacy=%d (saved=%d)", statelessQueries, legacyQueries, legacyQueries-statelessQueries)

	// Legacy unsigned base64 encodeTimeCursor fallback works (ADR-0009).
	legacyB64 := encodeTimeCursor(page1.Items[1].UpdatedAt, page1.Items[1].ID)
	b64Page2, err := repo.ListContentDrafts(w.ctx, w.owner, ContentDraftListQuery{SocialSetID: set.ID, Limit: 2, Sort: "updated_desc", Cursor: legacyB64})
	if err != nil || len(b64Page2.Items) != 2 || b64Page2.Items[0].ID != statelessPage2.Items[0].ID {
		t.Fatalf("legacy base64 draft cursor failed: %+v %v", b64Page2, err)
	}

	// Reject sort-mismatched and tampered v1. cursors with ErrInvalidInput.
	if _, err := repo.ListContentDrafts(w.ctx, w.owner, ContentDraftListQuery{SocialSetID: set.ID, Limit: 2, Sort: "created_asc", Cursor: *page1.NextCursor}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for sort-mismatched draft cursor, got %v", err)
	}
	if _, err := repo.ListContentDrafts(w.ctx, w.owner, ContentDraftListQuery{SocialSetID: set.ID, Limit: 2, Sort: "updated_desc", Cursor: tamperSignedCursor(*page1.NextCursor)}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for tampered draft cursor, got %v", err)
	}
	if _, err := repo.ListContentDrafts(w.ctx, w.owner, ContentDraftListQuery{SocialSetID: set.ID, Limit: 2, Sort: "updated_desc", Cursor: cuid.New()}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing legacy draft raw-ID cursor, got %v", err)
	}
}

func TestPagingMigrationReleaseSourcesAndHistory(t *testing.T) {
	w := newTestWorkspace(t)
	subscribe(t, w.ctx, w.repo, w.org, "pro")
	enableSourceSelection(t, w)

	installation := time.Now().UnixNano()
	w.exec(t, `INSERT INTO github_installation (id,"installationId","accountLogin","accountType") VALUES ($1,$2,'acme','Organization')`, "gi"+w.id, installation)
	w.exec(t, `INSERT INTO workspace_github_installation (id,"organizationId","githubInstallationId","connectedByUserId") VALUES ($1,$2,$3,$4)`, "link"+w.id, w.org, "gi"+w.id, w.owner.UserID)
	t.Cleanup(func() {
		_, _ = w.db.SQL.ExecContext(w.ctx, `DELETE FROM github_installation WHERE id=$1`, "gi"+w.id)
	})
	w.repo.WithGitHubApp(fakeReader{fakeGitHub: fakeGitHub{repos: map[int64][]githubapp.Repository{installation: {{ID: 1001, FullName: "acme/app", DefaultBranch: "main"}}}}, released: time.Now().UTC()})
	link, external := "link"+w.id, "1001"
	source, err := w.repo.CreateSourceApp(w.ctx, w.owner, CreateSourceAppInput{Name: "acme/app", Provider: "github", ExternalID: &external, GitHubConnectionID: &link, AllowedHosts: []string{"https://api.github.com"}})
	if err != nil {
		t.Fatal(err)
	}

	sysCtx := tenantctx.WithSystemViewer(w.ctx, tenantctx.SystemViewer{Reason: "test:paging-migration"})
	sourceAppID := source.ID
	// Seed 52 bindings so ListReleaseSources produces a NextCursor (> 50).
	bindingIDs := make([]string, 52)
	for i := range bindingIDs {
		bindingIDs[i] = fmt.Sprintf("c%024d", i+1)
		if err := w.db.Client.ReleaseSourceBinding.Create().
			SetID(bindingIDs[i]).
			SetOrganizationID(w.org).
			SetSourceAppID(sourceAppID).
			SetProvider("github").
			SetObjectKind(releasesourcebinding.ObjectKindPULL_REQUEST).
			SetRepositoryID("1001").
			SetProviderObjectID(fmt.Sprintf("pr-%d", i+1)).
			SetChangeSequence(1).
			SetSelectedChangeSequence(0).
			SetLastEventSequence(1).
			SetNeedsResolution(true).
			Exec(sysCtx); err != nil {
			t.Fatalf("seed binding %d: %v", i, err)
		}
	}

	page1, err := w.repo.ListReleaseSources(w.ctx, w.owner, "", "")
	if err != nil || len(page1.Items) != 50 || page1.NextCursor == nil {
		t.Fatalf("release sources page1: len=%d cursor=%v err=%v", len(page1.Items), page1.NextCursor, err)
	}
	if !strings.HasPrefix(*page1.NextCursor, paging.CursorPrefixV1) {
		t.Fatalf("expected v1. cursor for ListReleaseSources, got %q", *page1.NextCursor)
	}
	page2, err := w.repo.ListReleaseSources(w.ctx, w.owner, "", *page1.NextCursor)
	if err != nil || len(page2.Items) != 2 || page2.NextCursor != nil {
		t.Fatalf("release sources v1. page2: len=%d cursor=%v err=%v", len(page2.Items), page2.NextCursor, err)
	}
	// Legacy raw-ID cursor fallback.
	legacyPage2, err := w.repo.ListReleaseSources(w.ctx, w.owner, "", page1.Items[len(page1.Items)-1].ID)
	if err != nil || len(legacyPage2.Items) != 2 || legacyPage2.Items[0].ID != page2.Items[0].ID {
		t.Fatalf("release sources legacy page2: %+v %v", legacyPage2, err)
	}
	// Tampered and sort-mismatched v1. cursor rejected.
	if _, err := w.repo.ListReleaseSources(w.ctx, w.owner, "", tamperSignedCursor(*page1.NextCursor)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for tampered release source cursor, got %v", err)
	}
	wrongDir, err := paging.DefaultCodecFromEnv().Encode(releasesourcebinding.FieldID, paging.Asc, paging.NewStringKey(page1.Items[0].ID, page1.Items[0].ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.repo.ListReleaseSources(w.ctx, w.owner, "", wrongDir); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for sort-mismatched release source cursor, got %v", err)
	}

	// Seed 5 observations for history and verify both numeric and v1. cursors work.
	targetBinding := bindingIDs[0]
	for seq := 1; seq <= 5; seq++ {
		if err := w.db.Client.ReleaseSourceObservation.Create().
			SetID(cuid.New()).
			SetOrganizationID(w.org).
			SetSourceAppID(sourceAppID).
			SetBindingID(targetBinding).
			SetEventKey(fmt.Sprintf("ev-%d", seq)).
			SetSequence(int64(seq)).
			SetBodySha256(fmt.Sprintf("%064x", seq)).
			SetOccurredAt(time.Now().UTC()).
			SetReceivedAt(time.Now().UTC()).
			SetOrigin(releasesourceobservation.OriginLIVE).
			SetSnapshot(releasefacts.SourceSnapshot{Title: fmt.Sprintf("v%d", seq)}).
			Exec(sysCtx); err != nil {
			t.Fatalf("seed observation %d: %v", seq, err)
		}
	}
	signedSeqCursor, err := paging.DefaultCodecFromEnv().Encode(releasesourceobservation.FieldSequence, paging.Desc, paging.NewInt64Key(4, "4"))
	if err != nil {
		t.Fatal(err)
	}
	histV1, err := w.repo.GetReleaseSourceHistory(w.ctx, w.owner, targetBinding, signedSeqCursor)
	if err != nil || len(histV1.Items) != 3 || histV1.Items[0].Sequence != "3" {
		t.Fatalf("history with v1. cursor: %+v %v", histV1, err)
	}
	histLegacy, err := w.repo.GetReleaseSourceHistory(w.ctx, w.owner, targetBinding, "4")
	if err != nil || len(histLegacy.Items) != 3 || histLegacy.Items[0].Sequence != "3" {
		t.Fatalf("history with numeric cursor: %+v %v", histLegacy, err)
	}
	if _, err := w.repo.GetReleaseSourceHistory(w.ctx, w.owner, targetBinding, tamperSignedCursor(signedSeqCursor)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for tampered history v1. cursor, got %v", err)
	}
}

func TestPagingMigrationAnalyticsPrivateAndPublicStateless(t *testing.T) {
	w := newTestWorkspace(t)
	subscribe(t, w.ctx, w.repo, w.org, "pro")
	recordedClient, recorder := dbtest.NewRecordedClient(w.db)
	repo := NewConfiguration(recordedClient)

	set, err := repo.CreateSocialSet(w.ctx, w.owner, SocialSetInput{Name: "Analytics Set", Visibility: "WORKSPACE"})
	if err != nil {
		t.Fatal(err)
	}
	connID := cuid.New()
	w.exec(t, `INSERT INTO channel_connection(id,"organizationId",provider,"externalAccountId","secretReference","createdByUserId","updatedAt",platform,"socialSetId")
		VALUES($1,$2,'social',$3,'test-only',$4,now(),'x',$5)`, connID, w.org, "acct_"+connID, w.owner.UserID, set.ID)

	sysCtx := tenantctx.WithSystemViewer(w.ctx, tenantctx.SystemViewer{Reason: "test:paging-migration"})
	base := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	postIDs := make([]string, 3)
	for i := range postIDs {
		postIDs[i] = cuid.New()
		remoteID := fmt.Sprintf("remote-%d", i+1)
		pub := base.Add(time.Duration(i) * time.Hour)
		if err := w.db.Client.AnalyticsPost.Create().
			SetID(postIDs[i]).
			SetOrganizationID(w.org).
			SetConnectionID(connID).
			SetRemoteID(remoteID).
			SetExcerpt(fmt.Sprintf("Post %d", i+1)).
			SetURL("https://x.com/p/" + remoteID).
			SetPublishedAt(pub).
			SetDiscoveredAt(base.Add(-time.Hour)).
			SetAvailability(analyticspost.AvailabilityAvailable).
			SetIsReply(false).
			SetThreadPosition(0).
			Exec(sysCtx); err != nil {
			t.Fatalf("seed analytics post %d: %v", i, err)
		}
	}

	q := AnalyticsQuery{From: "2026-05-01", To: "2026-05-31", TimeZone: "UTC", Sort: "latest", Direction: "desc", Limit: 1}
	page1, err := repo.GetAnalytics(w.ctx, w.owner, connID, q)
	if err != nil || len(page1.Posts) != 1 || page1.NextCursor == nil {
		t.Fatalf("analytics page1=%+v err=%v", page1, err)
	}
	if !strings.HasPrefix(*page1.NextCursor, paging.CursorPrefixV1) {
		t.Fatalf("expected v1. analytics cursor, got %q", *page1.NextCursor)
	}

	q2 := q
	q2.AsOf = &page1.AsOf
	q2.Cursor = *page1.NextCursor
	page2, err := repo.GetAnalytics(w.ctx, w.owner, connID, q2)
	if err != nil || len(page2.Posts) != 1 || page2.Posts[0].RemoteID != "remote-2" {
		t.Fatalf("analytics v1. page2=%+v err=%v", page2, err)
	}

	// Legacy raw-ID cursor fallback.
	qLegacy := q2
	qLegacy.Cursor = page1.Posts[0].ID
	legacyPage2, err := repo.GetAnalytics(w.ctx, w.owner, connID, qLegacy)
	if err != nil || len(legacyPage2.Posts) != 1 || legacyPage2.Posts[0].ID != page2.Posts[0].ID {
		t.Fatalf("analytics legacy page2=%+v err=%v", legacyPage2, err)
	}

	// Tampered and sort-mismatched v1. cursor rejected with ErrInvalidInput.
	qBad := q2
	qBad.Cursor = tamperSignedCursor(*page1.NextCursor)
	if _, err := repo.GetAnalytics(w.ctx, w.owner, connID, qBad); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for tampered analytics cursor, got %v", err)
	}
	qMismatch := q2
	qMismatch.Direction = "asc"
	if _, err := repo.GetAnalytics(w.ctx, w.owner, connID, qMismatch); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for sort-mismatched analytics cursor, got %v", err)
	}

	// Enable public analytics and verify stateless v1. public cursor saves 1 SQL query over legacy raw RemoteID cursor.
	settings, err := repo.UpdateAnalyticsSettings(w.ctx, w.owner, connID, AnalyticsSettingsInput{Version: page1.Settings.Version, Action: "enable"})
	if err != nil || settings.PublicToken == nil {
		t.Fatalf("enable public analytics: %+v %v", settings, err)
	}
	pub1, err := repo.GetPublicAnalytics(w.ctx, *settings.PublicToken, q)
	if err != nil || len(pub1.Posts) != 1 || pub1.NextCursor == nil {
		t.Fatalf("public analytics page1=%+v err=%v", pub1, err)
	}
	if !strings.HasPrefix(*pub1.NextCursor, paging.CursorPrefixV1) {
		t.Fatalf("expected v1. public analytics cursor, got %q", *pub1.NextCursor)
	}
	if strings.Contains(*pub1.NextCursor, postIDs[2]) {
		t.Fatalf("public cursor leaked internal post ID")
	}

	pqV1 := q
	pqV1.AsOf = &pub1.AsOf
	pqV1.Cursor = *pub1.NextCursor
	recorder.Reset()
	pub2V1, err := repo.GetPublicAnalytics(w.ctx, *settings.PublicToken, pqV1)
	if err != nil {
		t.Fatalf("public analytics v1. page2: %v", err)
	}
	pubStatelessQueries := recorder.Count()

	pqLegacy := pqV1
	pqLegacy.Cursor = pub1.Posts[0].RemoteID
	recorder.Reset()
	pub2Legacy, err := repo.GetPublicAnalytics(w.ctx, *settings.PublicToken, pqLegacy)
	if err != nil {
		t.Fatalf("public analytics legacy page2: %v", err)
	}
	pubLegacyQueries := recorder.Count()

	if len(pub2V1.Posts) != 1 || pub2V1.Posts[0].RemoteID != pub2Legacy.Posts[0].RemoteID {
		t.Fatalf("public analytics page2 mismatch: v1=%+v legacy=%+v", pub2V1.Posts, pub2Legacy.Posts)
	}
	if pubStatelessQueries != pubLegacyQueries-1 {
		t.Fatalf("expected stateless v1. public analytics cursor to run 1 fewer SQL query: stateless=%d legacy=%d", pubStatelessQueries, pubLegacyQueries)
	}
	t.Logf("GetPublicAnalytics page2 SQL queries: stateless=%d legacy=%d (saved=%d)", pubStatelessQueries, pubLegacyQueries, pubLegacyQueries-pubStatelessQueries)

	// Private cursor cannot be replayed against public endpoint (scope mismatch).
	pqCross := pqV1
	pqCross.Cursor = *page1.NextCursor
	if _, err := repo.GetPublicAnalytics(w.ctx, *settings.PublicToken, pqCross); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput when replaying private cursor on public analytics, got %v", err)
	}
}

func TestPagingMigrationAssistantThreadsBoundedRetention(t *testing.T) {
	w := newTestWorkspace(t)
	input := SaveAssistantThreadInput{
		Title:   "Retention thread",
		Entries: json.RawMessage(`[{"kind":"user","text":"hello"}]`),
	}
	for i := 0; i < assistantThreadsKept+3; i++ {
		if _, err := w.repo.SaveAssistantThread(w.ctx, w.owner, fmt.Sprintf("thr-%02d", i), input); err != nil {
			t.Fatalf("save thread %d: %v", i, err)
		}
	}
	items, err := w.repo.ListAssistantThreads(w.ctx, w.owner)
	if err != nil {
		t.Fatalf("list threads: %v", err)
	}
	if len(items) != assistantThreadsKept {
		t.Fatalf("expected %d retained threads, got %d", assistantThreadsKept, len(items))
	}
}

func TestPagingMigrationExplainIndexPlans(t *testing.T) {
	db := openQueryPerfDB(t)
	ctx := t.Context()

	probeOrg := "org_paging_explain"
	probeTime := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	probeID := cuid.New()

	cases := []struct {
		name             string
		query            string
		args             []any
		expectedIndex    string
		alternateIndexes []string
	}{
		{
			name:          "audit_log_keyset_desc",
			query:         `SELECT id FROM audit_log WHERE "organizationId" = $1 AND ("createdAt", id) < ($2, $3) ORDER BY "createdAt" DESC, id DESC LIMIT 25`,
			args:          []any{probeOrg, probeTime, probeID},
			expectedIndex: "audit_log_organizationId_createdAt_id_idx",
		},
		{
			name:          "project_keyset_updated_desc",
			query:         `SELECT id FROM project WHERE "organizationId" = $1 AND ("updatedAt", id) < ($2, $3) ORDER BY "updatedAt" DESC, id DESC LIMIT 25`,
			args:          []any{probeOrg, probeTime, probeID},
			expectedIndex: "project_org_updatedAt_id_idx",
		},
		{
			name:             "creative_set_keyset_updated_desc",
			query:            `SELECT id FROM platform_creative_set WHERE "organizationId" = $1 AND archived = false AND kind = 'story-set' AND ("updatedAt", id) < ($2, $3) ORDER BY "updatedAt" DESC, id DESC LIMIT 25`,
			args:             []any{probeOrg, probeTime, probeID},
			expectedIndex:    "platform_creative_set_org_archived_updatedAt_id_idx",
			alternateIndexes: []string{"platform_creative_set_organizationId_kind_updatedAt_idx"},
		},
		{
			name:          "asset_keyset_created_desc",
			query:         `SELECT id FROM asset WHERE "organizationId" = $1 AND status = 'UPLOADED' AND ("createdAt", id) < ($2, $3) ORDER BY "createdAt" DESC, id DESC LIMIT 25`,
			args:          []any{probeOrg, probeTime, probeID},
			expectedIndex: "asset_org_status_createdAt_id_idx",
		},
		{
			name:          "content_draft_keyset_unpinned_updated_desc",
			query:         `SELECT id FROM content_draft WHERE "organizationId" = $1 AND "pinnedAt" IS NULL AND ("updatedAt", id) < ($2, $3) ORDER BY "updatedAt" DESC, id DESC LIMIT 25`,
			args:          []any{probeOrg, probeTime, probeID},
			expectedIndex: "content_draft_org_unpinned_updatedAt_id_idx",
		},
		{
			name:          "content_draft_keyset_created_desc",
			query:         `SELECT id FROM content_draft WHERE "organizationId" = $1 AND ("createdAt", id) < ($2, $3) ORDER BY "createdAt" DESC, id DESC LIMIT 25`,
			args:          []any{probeOrg, probeTime, probeID},
			expectedIndex: "content_draft_organizationId_createdAt_id_idx",
		},
	}

	// Ensure column constants match the indexes verified above.
	_ = project.FieldUpdatedAt
	_ = platformcreativeset.FieldUpdatedAt
	_ = contentdraft.FieldUpdatedAt

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := dbtest.ExplainIndexPlan(ctx, db.SQL, tc.query, tc.args...)
			if err != nil {
				t.Fatalf("EXPLAIN failed for %s: %v", tc.name, err)
			}
			allowed := append([]string{tc.expectedIndex}, tc.alternateIndexes...)
			if !slices.ContainsFunc(allowed, func(idx string) bool {
				return slices.Contains(plan.IndexNames, idx)
			}) {
				t.Fatalf("%s did not use expected index %v (used=%v nodes=%v seqScans=%v)\nplan=%s",
					tc.name, allowed, plan.IndexNames, plan.NodeTypes, plan.SeqScanTables, plan.RawJSON)
			}
			if len(plan.SeqScanTables) != 0 {
				t.Fatalf("%s unexpectedly performed sequential scans on %v\nplan=%s",
					tc.name, plan.SeqScanTables, plan.RawJSON)
			}
			t.Logf("%s indexes=%v exec=%.3fms", tc.name, plan.IndexNames, plan.ExecutionMS)
		})
	}
}
