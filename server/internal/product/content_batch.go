package product

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentbatch"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentbatchitem"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/brand"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/modifiers"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialidentity"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/thread"
	"github.com/lucsky/cuid"
)

// Bulk scheduling (RFC 042): a batch holds up to contentBatchItemLimit
// separate posts in one social set, durably, so a refresh, a closed tab or
// another device reopens it. An item stages its caption, ordered media,
// accounts and intended time until its draft exists; the draft then owns the
// content, review and scheduled posts, and the item keeps its time and order.
// Scheduling uses the ordinary per-draft schedule, so idempotency, approval,
// quota and publication status stay in one place.

const contentBatchItemLimit = 100

const (
	batchGridSlots         = 4
	batchGridHeadlineLimit = 60
	batchGridTopicLimit    = 100
	// The single-image and UGC templates (Content Studio).
	batchTemplateSingle  = "single"
	batchTemplateUGC     = "ugc"
	batchUGCTextLimit    = 150
	batchMusicStartLimit = 10 * 60 * 1000
)

// Template media by type. Clips are the probed video types (probedVideo), so their length is known.
var (
	batchTemplateImageTypes = []string{"image/jpeg", "image/png", "image/webp"}
	batchTemplateAudioTypes = []string{"audio/aac", "audio/mp4", "audio/mpeg", "audio/ogg", "audio/wav", "audio/webm"}
)

// ContentBatchInput starts a batch in a social set (the default set when empty).
type ContentBatchInput struct {
	SocialSetID string `json:"socialSetId"`
	Title       string `json:"title"`
}

// ContentBatchRecord is a batch; Items is set when one batch is read.
type ContentBatchRecord struct {
	ArchivedAt *time.Time               `json:"archivedAt"`
	CreatedAt  time.Time                `json:"createdAt"`
	ID         string                   `json:"id"`
	ItemCount  int                      `json:"itemCount"`
	Items      []ContentBatchItemRecord `json:"items,omitempty"`
	// Render and Submission are the latest of each run, when one batch is read.
	Render      *BatchRunRecord `json:"render,omitempty"`
	SocialSetID string          `json:"socialSetId"`
	Submission  *BatchRunRecord `json:"submission,omitempty"`
	TimeZone    string          `json:"timeZone"`
	Title       string          `json:"title"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

// BatchMediaRecord is an attachment and what its asset holds now. Status is
// the asset's (UPLOADED, PENDING, FAILED, DELETED), "missing", or "local" for
// a selected file whose upload has not started.
type BatchMediaRecord struct {
	schema.BatchMedia
	Bytes      int    `json:"bytes,omitempty"`
	DurationMs *int   `json:"durationMs"`
	Height     *int   `json:"height"`
	MediaType  string `json:"mediaType,omitempty"`
	Status     string `json:"status"`
	Width      *int   `json:"width"`
}

// BatchDraftSummary is what a batch shows of an item's draft.
type BatchDraftSummary struct {
	ApprovedVersion      *int     `json:"approvedVersion"`
	AssetIDs             []string `json:"assetIds"`
	ChannelConnectionIDs []string `json:"channelConnectionIds"`
	PlainText            string   `json:"plainText"`
	ReviewStatus         string   `json:"reviewStatus"`
	Status               string   `json:"status"`
	Title                string   `json:"title"`
	Version              int      `json:"version"`
}

// ContentBatchItemRecord is one item with its draft and scheduled posts, the
// single record of what was scheduled and what was published.
type ContentBatchItemRecord struct {
	Caption              string             `json:"caption"`
	ChannelConnectionIDs []string           `json:"channelConnectionIds"`
	Draft                *BatchDraftSummary `json:"draft"`
	DraftID              *string            `json:"draftId"`
	Grid                 *schema.BatchGrid  `json:"grid,omitempty"`
	ID                   string             `json:"id"`
	ImportKey            string             `json:"importKey"`
	Media                []BatchMediaRecord `json:"media"`
	Position             int                `json:"position"`
	Posts                []ContentDraftPost `json:"posts"`
	SourceKey            string             `json:"sourceKey,omitempty"`
	Timing               schema.BatchTiming `json:"timing"`
}

// ContentBatchItemInput stages one post. ImportKey makes a retry idempotent.
type ContentBatchItemInput struct {
	Caption              string              `json:"caption"`
	ChannelConnectionIDs []string            `json:"channelConnectionIds"`
	Grid                 *schema.BatchGrid   `json:"grid,omitempty"`
	ImportKey            string              `json:"importKey"`
	Media                []schema.BatchMedia `json:"media"`
	SourceKey            string              `json:"sourceKey,omitempty"`
	Timing               schema.BatchTiming  `json:"timing"`
}

// ContentBatchItemUpdate changes what is set. Once an item has a draft only its
// time and position change here; its content is edited in Write.
type ContentBatchItemUpdate struct {
	Caption              *string              `json:"caption"`
	ChannelConnectionIDs *[]string            `json:"channelConnectionIds"`
	Grid                 *schema.BatchGrid    `json:"grid"`
	Media                *[]schema.BatchMedia `json:"media"`
	Position             *int                 `json:"position"`
	Timing               *schema.BatchTiming  `json:"timing"`
}

func batchRecord(row *ent.ContentBatch, set *ent.SocialSet, count int) ContentBatchRecord {
	record := ContentBatchRecord{ArchivedAt: row.ArchivedAt, CreatedAt: row.CreatedAt, ID: row.ID, ItemCount: count,
		SocialSetID: row.SocialSetID, Title: row.Title, UpdatedAt: row.UpdatedAt}
	if set != nil {
		record.TimeZone = set.TimeZone
	}
	return record
}

// CreateContentBatch starts a batch in a set the actor may write to.
func (c *Configuration) CreateContentBatch(ctx context.Context, actor Actor, input ContentBatchInput) (*ContentBatchRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(input.Title)
	if title == "" || utf8.RuneCountInString(title) > 200 {
		return nil, invalid("Name the batch in 1 to 200 characters.")
	}
	set, err := c.resolveSocialSet(ctx, actor, input.SocialSetID)
	if err != nil {
		return nil, err
	}
	row, err := c.client.ContentBatch.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetSocialSetID(set.ID).
		SetTitle(title).SetNillableCreatedByUserID(projectActor(actor)).Save(ctx)
	if err != nil {
		return nil, err
	}
	record := batchRecord(row, set, 0)
	record.Items = []ContentBatchItemRecord{}
	return &record, nil
}

// ListContentBatches lists the open batches in sets the actor may see.
func (c *Configuration) ListContentBatches(ctx context.Context, actor Actor) ([]ContentBatchRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	sets, err := c.visibleSocialSets(ctx, c.client, actor)
	if err != nil {
		return nil, err
	}
	bySet := map[string]*ent.SocialSet{}
	ids := make([]string, 0, len(sets))
	for _, set := range sets {
		bySet[set.ID] = set
		ids = append(ids, set.ID)
	}
	rows, err := c.client.ContentBatch.Query().Where(contentbatch.OrganizationID(actor.OrganizationID), contentbatch.ArchivedAtIsNil(),
		contentbatch.SocialSetIDIn(ids...)).Order(ent.Desc(contentbatch.FieldCreatedAt), ent.Desc(contentbatch.FieldID)).Limit(50).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []ContentBatchRecord{}, nil
	}
	batchIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		batchIDs = append(batchIDs, row.ID)
	}
	counts := make(map[string]int, len(rows))
	var countRows []struct {
		BatchID string `sql:"batchId"`
		Count   int    `sql:"count"`
	}
	if err := c.client.ContentBatchItem.Query().
		Where(
			contentbatchitem.OrganizationID(actor.OrganizationID),
			contentbatchitem.BatchIDIn(batchIDs...),
		).
		GroupBy(contentbatchitem.FieldBatchID).
		Aggregate(ent.Count()).
		Scan(ctx, &countRows); err != nil {
		return nil, err
	}
	for _, row := range countRows {
		counts[row.BatchID] = row.Count
	}
	records := make([]ContentBatchRecord, 0, len(rows))
	for _, row := range rows {
		records = append(records, batchRecord(row, bySet[row.SocialSetID], counts[row.ID]))
	}
	return records, nil
}

// visibleBatch loads a batch of the workspace in a set the actor may see.
func visibleBatch(ctx context.Context, client *ent.Client, actor Actor, id string) (*ent.ContentBatch, *ent.SocialSet, error) {
	if !contentDraftRefPattern.MatchString(id) {
		return nil, nil, notFound("Batch not found.")
	}
	row, err := client.ContentBatch.Query().Where(contentbatch.ID(id), contentbatch.OrganizationID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil, notFound("Batch not found.")
	}
	if err != nil {
		return nil, nil, err
	}
	set, err := visibleSocialSet(ctx, client, actor, row.SocialSetID)
	if err != nil {
		return nil, nil, notFound("Batch not found.")
	}
	return row, set, nil
}

// GetContentBatch reads a batch with every item, its media, its draft and the
// draft's scheduled posts.
func (c *Configuration) GetContentBatch(ctx context.Context, actor Actor, id string) (*ContentBatchRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	row, set, err := visibleBatch(ctx, c.client, actor, id)
	if err != nil {
		return nil, err
	}
	record, err := c.batchWithItems(ctx, actor, row, set)
	if err != nil {
		return nil, err
	}
	if record.Submission, err = c.latestBatchRun(ctx, row.ID, batchRunSubmit); err != nil {
		return nil, err
	}
	if record.Render, err = c.latestBatchRun(ctx, row.ID, batchRunRender); err != nil {
		return nil, err
	}
	return record, nil
}

// batchWithItems reads a batch's items, or only those named by only, with their
// media, drafts and scheduled posts. Saving one item reads just that item, so
// uploading a whole batch stays linear in its size.
func (c *Configuration) batchWithItems(ctx context.Context, actor Actor, row *ent.ContentBatch, set *ent.SocialSet, only ...string) (*ContentBatchRecord, error) {
	query := c.client.ContentBatchItem.Query().Where(contentbatchitem.BatchID(row.ID), contentbatchitem.OrganizationID(actor.OrganizationID))
	if len(only) > 0 {
		query = query.Where(contentbatchitem.IDIn(only...))
	}
	items, err := query.Order(ent.Asc(contentbatchitem.FieldPosition), ent.Asc(contentbatchitem.FieldCreatedAt), ent.Asc(contentbatchitem.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var draftIDs []string
	seenDrafts := map[string]struct{}{}
	for _, item := range items {
		if item.DraftID != nil && *item.DraftID != "" {
			if _, ok := seenDrafts[*item.DraftID]; !ok {
				seenDrafts[*item.DraftID] = struct{}{}
				draftIDs = append(draftIDs, *item.DraftID)
			}
		}
	}
	draftsByID := map[string]*ent.ContentDraft{}
	if len(draftIDs) > 0 {
		drafts, err := c.client.ContentDraft.Query().
			Where(contentdraft.OrganizationID(actor.OrganizationID), contentdraft.IDIn(draftIDs...)).
			Select(
				contentdraft.FieldID,
				contentdraft.FieldApprovedVersion,
				contentdraft.FieldAssetIds,
				contentdraft.FieldChannelConnectionIds,
				contentdraft.FieldPlainText,
				contentdraft.FieldReviewStatus,
				contentdraft.FieldStatus,
				contentdraft.FieldTitle,
				contentdraft.FieldVersion,
			).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, draft := range drafts {
			draftsByID[draft.ID] = draft
		}
	}
	var assetIDs []string
	seenAssets := map[string]struct{}{}
	addAssetID := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seenAssets[id]; !ok {
			seenAssets[id] = struct{}{}
			assetIDs = append(assetIDs, id)
		}
	}
	for _, item := range items {
		// Once drafted, the draft's attachments are the item's: the composer may have changed them.
		if item.DraftID != nil && draftsByID[*item.DraftID] != nil {
			item.Media = draftMedia(item.Media, draftsByID[*item.DraftID].AssetIds)
		}
		for _, media := range item.Media {
			addAssetID(media.AssetID)
			addAssetID(media.UploadAssetID)
		}
	}
	assetsByID := map[string]*ent.Asset{}
	if len(assetIDs) > 0 {
		assets, err := readMediaAssets(ctx, c.client.Asset.Query().
			Where(asset.OrganizationID(actor.OrganizationID), asset.IDIn(assetIDs...)).
			Select(
				asset.FieldID,
				asset.FieldStatus,
				asset.FieldMediaType,
				asset.FieldBytes,
				asset.FieldWidth,
				asset.FieldHeight,
				asset.FieldDurationMs,
			).AssetQuery)
		if err != nil {
			return nil, err
		}
		for _, row := range assets {
			assetsByID[row.ID] = row
		}
	}
	postsByDraft := map[string][]ContentDraftPost{}
	if len(draftIDs) > 0 {
		posts, err := c.client.ScheduledPost.Query().Where(scheduledpost.OrganizationID(actor.OrganizationID), scheduledpost.ContentDraftIDIn(draftIDs...)).
			WithChannelConnection().Order(ent.Asc(scheduledpost.FieldCreatedAt), ent.Asc(scheduledpost.FieldID)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, post := range posts {
			postsByDraft[*post.ContentDraftID] = append(postsByDraft[*post.ContentDraftID], contentDraftPost(post, post.Edges.ChannelConnection.Platform))
		}
	}
	record := batchRecord(row, set, len(items))
	record.Items = make([]ContentBatchItemRecord, 0, len(items))
	for _, item := range items {
		entry := ContentBatchItemRecord{Caption: item.Caption, ChannelConnectionIDs: item.ChannelConnectionIds, DraftID: item.DraftID, Grid: item.Grid, ID: item.ID,
			ImportKey: item.ImportKey, Position: item.Position, Posts: []ContentDraftPost{}, SourceKey: item.SourceKey, Timing: item.Timing, Media: make([]BatchMediaRecord, 0, len(item.Media))}
		for _, media := range item.Media {
			// A file not uploaded yet keeps its own size, so the item can be saved back as it is.
			view := BatchMediaRecord{BatchMedia: media, Bytes: media.Bytes, Status: "local"}
			id := media.AssetID
			if id == "" {
				id = media.UploadAssetID
			}
			if id != "" {
				view.Status = "missing"
				if found := assetsByID[id]; found != nil {
					view.Status, view.MediaType, view.Bytes = string(found.Status), found.MediaType, found.Bytes
					view.Width, view.Height, view.DurationMs = found.Width, found.Height, found.DurationMs
				}
			}
			entry.Media = append(entry.Media, view)
		}
		if item.DraftID != nil {
			if draft := draftsByID[*item.DraftID]; draft != nil {
				entry.Draft = &BatchDraftSummary{ApprovedVersion: draft.ApprovedVersion, AssetIDs: draft.AssetIds, ChannelConnectionIDs: draft.ChannelConnectionIds,
					PlainText: draft.PlainText, ReviewStatus: string(draft.ReviewStatus), Status: string(draft.Status), Title: draft.Title, Version: draft.Version}
			}
			if found := postsByDraft[*item.DraftID]; found != nil {
				entry.Posts = found
			}
		}
		record.Items = append(record.Items, entry)
	}
	return &record, nil
}

// draftMedia lists a draft's attachments, keeping the file names they were staged with.
func draftMedia(staged []schema.BatchMedia, assetIDs []string) []schema.BatchMedia {
	names := map[string]string{}
	for _, media := range staged {
		names[media.AssetID] = media.FileName
	}
	media := make([]schema.BatchMedia, len(assetIDs))
	for i, id := range assetIDs {
		media[i] = schema.BatchMedia{AssetID: id, FileName: names[id]}
	}
	return media
}

// checkBatchTiming checks an intended time without resolving the queue.
func checkBatchTiming(timing schema.BatchTiming) error {
	switch timing.Mode {
	case "":
		if timing != (schema.BatchTiming{}) {
			return invalid("Choose a time or the queue for each item.")
		}
	case "time":
		if _, err := time.Parse("2006-01-02T15:04", timing.LocalTime); err != nil {
			return invalid("Give each item's time as YYYY-MM-DDTHH:MM.")
		}
		if _, err := time.LoadLocation(timing.TimeZone); timing.TimeZone == "" || err != nil {
			return invalid("Give each item's time in an IANA time zone, such as Europe/Paris.")
		}
		if timing.Disambiguation != "" && timing.Disambiguation != "earlier" && timing.Disambiguation != "later" {
			return invalid("A repeated local time is the earlier or the later one.")
		}
		if timing.ExpectedQueueSlot != nil {
			return invalid("An item goes at a time or in the queue, not both.")
		}
	case "queue":
		if timing.LocalTime != "" || timing.TimeZone != "" || timing.Disambiguation != "" {
			return invalid("A queued item takes the queue's next free slot.")
		}
	default:
		return invalid("Choose a time or the queue for each item.")
	}
	return nil
}

// checkBatchMedia checks an item's attachments: at most a post's worth, each
// an asset of this workspace or a selected file waiting to upload.
func checkBatchMedia(ctx context.Context, client *ent.Client, organizationID string, media []schema.BatchMedia, staged bool) error {
	if len(media) > contentDraftAssetLimit {
		return invalid(fmt.Sprintf("An item takes up to %d attachments.", contentDraftAssetLimit))
	}
	uploaded := []string{}
	stagedUploads := []string{}
	for _, entry := range media {
		switch {
		case entry.AssetID != "":
			if entry.FileName != "" && !validAssetSegment(entry.FileName) || entry.UploadAssetID != "" || !contentDraftRefPattern.MatchString(entry.AssetID) {
				return invalid("Each attachment is an uploaded asset or a selected file.")
			}
			uploaded = append(uploaded, entry.AssetID)
		case staged && entry.FileName != "":
			if !validAssetSegment(entry.FileName) || len(entry.FileName) > 128 || entry.Bytes < 1 ||
				entry.UploadAssetID != "" && !contentDraftRefPattern.MatchString(entry.UploadAssetID) {
				return invalid("Each selected file needs a plain name and a size.")
			}
			if entry.UploadAssetID != "" {
				stagedUploads = append(stagedUploads, entry.UploadAssetID)
			}
		default:
			return invalid("Each attachment is an uploaded asset or a selected file.")
		}
	}
	if len(stagedUploads) > 0 {
		stagedCount, err := client.Asset.Query().Where(asset.IDIn(stagedUploads...), asset.OrganizationID(organizationID)).Count(ctx)
		if err != nil {
			return err
		}
		if stagedCount != distinctAssetCount(stagedUploads) {
			return invalid("A selected file's upload is not in this workspace.")
		}
	}
	if len(uploaded) == 0 {
		return nil
	}
	count, err := client.Asset.Query().Where(asset.IDIn(uploaded...), asset.OrganizationID(organizationID), asset.StatusEQ(asset.StatusUPLOADED)).Count(ctx)
	if err != nil {
		return err
	}
	if count != distinctAssetCount(uploaded) {
		return invalid("Every attachment must be an uploaded asset of this workspace.")
	}
	return nil
}

// checkBatchGrid checks a template video concept: its text fits what renders,
// it holds only its kind's fields, and its media are uploaded assets of this
// workspace of the right type, with clips of an accepted length.
func checkBatchGrid(ctx context.Context, client *ent.Client, organizationID string, grid *schema.BatchGrid) error {
	headline := utf8.RuneCountInString(strings.TrimSpace(grid.Headline))
	slots, headlineLimit := batchGridSlots, batchGridHeadlineLimit
	switch grid.Kind {
	case "":
		if grid.HideHeadline || grid.TextPosition != "" || grid.ClosingAssetID != "" {
			return invalid("A grid video has no image-only mode, text position or closing clip.")
		}
	case batchTemplateSingle:
		slots = 1
		if grid.TextPosition != "" || grid.ClosingAssetID != "" {
			return invalid("A fade-in video has no text position or closing clip.")
		}
	case batchTemplateUGC:
		slots, headlineLimit = 1, batchUGCTextLimit
		if grid.HideHeadline || !slices.Contains([]string{"", "top", "middle", "bottom"}, grid.TextPosition) {
			return invalid("A UGC video's text is at the top, middle or bottom.")
		}
	default:
		return invalid("Choose a grid, fade-in or UGC video.")
	}
	// Image only keeps the headline, which may then be empty.
	if headline > headlineLimit || headline == 0 && !grid.HideHeadline {
		return invalid(fmt.Sprintf("A video needs text of 1 to %d characters.", headlineLimit))
	}
	if len(grid.Slots) != slots {
		return invalid(fmt.Sprintf("This video takes %d images or clips.", slots))
	}
	if grid.MusicStartMs < 0 || grid.MusicStartMs > batchMusicStartLimit || grid.MusicStartMs > 0 && grid.MusicAssetID == "" {
		return invalid("Music starts within its first 10 minutes.")
	}
	assets := []schema.BatchMedia{}
	for _, slot := range grid.Slots {
		if utf8.RuneCountInString(slot.Topic) > batchGridTopicLimit {
			return invalid(fmt.Sprintf("A grid label is at most %d characters.", batchGridTopicLimit))
		}
		if slot.AssetID != "" {
			assets = append(assets, schema.BatchMedia{AssetID: slot.AssetID})
		}
	}
	if grid.MusicAssetID != "" {
		assets = append(assets, schema.BatchMedia{AssetID: grid.MusicAssetID})
	}
	if grid.ClosingAssetID != "" {
		assets = append(assets, schema.BatchMedia{AssetID: grid.ClosingAssetID})
	}
	if err := checkBatchMedia(ctx, client, organizationID, assets, false); err != nil {
		return err
	}
	if grid.MusicAssetID != "" {
		if err := checkTemplateAsset(ctx, client, organizationID, grid.MusicAssetID, batchTemplateAudioTypes, 0, 0, "Music must be an MP3, M4A, AAC, WAV, Ogg or WebM audio file."); err != nil {
			return err
		}
	}
	media := grid.Slots[0].AssetID
	switch {
	case media == "":
	case grid.Kind == batchTemplateSingle:
		if err := checkTemplateAsset(ctx, client, organizationID, media, batchTemplateImageTypes, 0, 0, "The image must be a JPEG, PNG or WebP file."); err != nil {
			return err
		}
	case grid.Kind == batchTemplateUGC:
		if err := checkTemplateAsset(ctx, client, organizationID, media, nil, 3000, 60000, "The clip must be an MP4 or MOV video of 3 to 60 seconds."); err != nil {
			return err
		}
	}
	if grid.ClosingAssetID != "" {
		return checkTemplateAsset(ctx, client, organizationID, grid.ClosingAssetID, nil, 3000, 15000, "The closing clip must be an MP4 or MOV video of 3 to 15 seconds.")
	}
	return nil
}

// checkTemplateAsset checks an uploaded asset's type (a clip: a probed video
// type, nil types) and, with maxMs, its length, rounded to the tenth of a
// second so an encoder's few extra milliseconds pass.
func checkTemplateAsset(ctx context.Context, client *ent.Client, organizationID, id string, types []string, minMs, maxMs int, problem string) error {
	row, err := client.Asset.Query().Where(asset.ID(id), asset.OrganizationID(organizationID)).Only(ctx)
	if err != nil {
		return err
	}
	if types == nil && !probedVideo[row.MediaType] || types != nil && !slices.Contains(types, row.MediaType) {
		return invalid(problem)
	}
	if maxMs > 0 {
		if row.DurationMs == nil {
			return invalid(problem)
		}
		if length := (*row.DurationMs + 50) / 100 * 100; length < minMs || length > maxMs {
			return invalid(problem)
		}
	}
	return nil
}

func batchItemFingerprint(input ContentBatchItemInput) string {
	encoded, _ := json.Marshal(input)
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}

// batchItemPreload holds workspace assets and social-set channels prefetched
// once for a multi-item batch add or bulk update.
type batchItemPreload struct {
	assetsByID    map[string]*ent.Asset
	setChannelIDs map[string]bool
}

func collectBatchAssetIDs(media []schema.BatchMedia, grid *schema.BatchGrid, dst *[]string, seen map[string]struct{}) {
	add := func(id string) {
		if id == "" || !contentDraftRefPattern.MatchString(id) {
			return
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			*dst = append(*dst, id)
		}
	}
	for _, entry := range media {
		add(entry.AssetID)
		add(entry.UploadAssetID)
	}
	if grid != nil {
		for _, slot := range grid.Slots {
			add(slot.AssetID)
		}
		add(grid.MusicAssetID)
		add(grid.ClosingAssetID)
	}
}

func loadBatchItemPreload(ctx context.Context, client *ent.Client, organizationID, setID string, assetIDs, channelIDs []string) (*batchItemPreload, error) {
	p := &batchItemPreload{
		assetsByID:    make(map[string]*ent.Asset, len(assetIDs)),
		setChannelIDs: make(map[string]bool, len(channelIDs)),
	}
	if len(assetIDs) > 0 {
		rows, err := readMediaAssets(ctx, client.Asset.Query().Where(asset.IDIn(assetIDs...), asset.OrganizationID(organizationID)))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			p.assetsByID[row.ID] = row
		}
	}
	if len(channelIDs) > 0 {
		rows, err := client.ChannelConnection.Query().
			Where(channelconnection.IDIn(channelIDs...), channelconnection.OrganizationID(organizationID), channelconnection.SocialSetID(setID)).
			Select(channelconnection.FieldID).Strings(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range rows {
			p.setChannelIDs[id] = true
		}
	}
	return p, nil
}

func checkBatchMediaPreloaded(p *batchItemPreload, media []schema.BatchMedia, staged bool) error {
	if len(media) > contentDraftAssetLimit {
		return invalid(fmt.Sprintf("An item takes up to %d attachments.", contentDraftAssetLimit))
	}
	for _, entry := range media {
		switch {
		case entry.AssetID != "":
			if entry.FileName != "" && !validAssetSegment(entry.FileName) || entry.UploadAssetID != "" || !contentDraftRefPattern.MatchString(entry.AssetID) {
				return invalid("Each attachment is an uploaded asset or a selected file.")
			}
			row := p.assetsByID[entry.AssetID]
			if row == nil || row.Status != asset.StatusUPLOADED {
				return invalid("Every attachment must be an uploaded asset of this workspace.")
			}
		case staged && entry.FileName != "":
			if !validAssetSegment(entry.FileName) || len(entry.FileName) > 128 || entry.Bytes < 1 ||
				entry.UploadAssetID != "" && !contentDraftRefPattern.MatchString(entry.UploadAssetID) {
				return invalid("Each selected file needs a plain name and a size.")
			}
			if entry.UploadAssetID != "" && p.assetsByID[entry.UploadAssetID] == nil {
				return invalid("A selected file's upload is not in this workspace.")
			}
		default:
			return invalid("Each attachment is an uploaded asset or a selected file.")
		}
	}
	return nil
}

func checkTemplateAssetPreloaded(p *batchItemPreload, id string, types []string, minMs, maxMs int, problem string) error {
	row := p.assetsByID[id]
	if row == nil {
		return invalid("Every attachment must be an uploaded asset of this workspace.")
	}
	if types == nil && !probedVideo[row.MediaType] || types != nil && !slices.Contains(types, row.MediaType) {
		return invalid(problem)
	}
	if maxMs > 0 {
		if row.DurationMs == nil {
			return invalid(problem)
		}
		if length := (*row.DurationMs + 50) / 100 * 100; length < minMs || length > maxMs {
			return invalid(problem)
		}
	}
	return nil
}

func checkBatchGridPreloaded(p *batchItemPreload, grid *schema.BatchGrid) error {
	headline := utf8.RuneCountInString(strings.TrimSpace(grid.Headline))
	slots, headlineLimit := batchGridSlots, batchGridHeadlineLimit
	switch grid.Kind {
	case "":
		if grid.HideHeadline || grid.TextPosition != "" || grid.ClosingAssetID != "" {
			return invalid("A grid video has no image-only mode, text position or closing clip.")
		}
	case batchTemplateSingle:
		slots = 1
		if grid.TextPosition != "" || grid.ClosingAssetID != "" {
			return invalid("A fade-in video has no text position or closing clip.")
		}
	case batchTemplateUGC:
		slots, headlineLimit = 1, batchUGCTextLimit
		if grid.HideHeadline || !slices.Contains([]string{"", "top", "middle", "bottom"}, grid.TextPosition) {
			return invalid("A UGC video's text is at the top, middle or bottom.")
		}
	default:
		return invalid("Choose a grid, fade-in or UGC video.")
	}
	if headline > headlineLimit || headline == 0 && !grid.HideHeadline {
		return invalid(fmt.Sprintf("A video needs text of 1 to %d characters.", headlineLimit))
	}
	if len(grid.Slots) != slots {
		return invalid(fmt.Sprintf("This video takes %d images or clips.", slots))
	}
	if grid.MusicStartMs < 0 || grid.MusicStartMs > batchMusicStartLimit || grid.MusicStartMs > 0 && grid.MusicAssetID == "" {
		return invalid("Music starts within its first 10 minutes.")
	}
	assets := []schema.BatchMedia{}
	for _, slot := range grid.Slots {
		if utf8.RuneCountInString(slot.Topic) > batchGridTopicLimit {
			return invalid(fmt.Sprintf("A grid label is at most %d characters.", batchGridTopicLimit))
		}
		if slot.AssetID != "" {
			assets = append(assets, schema.BatchMedia{AssetID: slot.AssetID})
		}
	}
	if grid.MusicAssetID != "" {
		assets = append(assets, schema.BatchMedia{AssetID: grid.MusicAssetID})
	}
	if grid.ClosingAssetID != "" {
		assets = append(assets, schema.BatchMedia{AssetID: grid.ClosingAssetID})
	}
	if err := checkBatchMediaPreloaded(p, assets, false); err != nil {
		return err
	}
	if grid.MusicAssetID != "" {
		if err := checkTemplateAssetPreloaded(p, grid.MusicAssetID, batchTemplateAudioTypes, 0, 0, "Music must be an MP3, M4A, AAC, WAV, Ogg or WebM audio file."); err != nil {
			return err
		}
	}
	media := grid.Slots[0].AssetID
	switch {
	case media == "":
	case grid.Kind == batchTemplateSingle:
		if err := checkTemplateAssetPreloaded(p, media, batchTemplateImageTypes, 0, 0, "The image must be a JPEG, PNG or WebP file."); err != nil {
			return err
		}
	case grid.Kind == batchTemplateUGC:
		if err := checkTemplateAssetPreloaded(p, media, nil, 3000, 60000, "The clip must be an MP4 or MOV video of 3 to 60 seconds."); err != nil {
			return err
		}
	}
	if grid.ClosingAssetID != "" {
		return checkTemplateAssetPreloaded(p, grid.ClosingAssetID, nil, 3000, 15000, "The closing clip must be an MP4 or MOV video of 3 to 15 seconds.")
	}
	return nil
}

func checkBatchChannelsPreloaded(p *batchItemPreload, ids []string) ([]string, error) {
	unique, err := uniqueIDs(ids, contentDraftChannelLimit, "channel")
	if err != nil || len(unique) == 0 {
		return unique, err
	}
	for _, id := range unique {
		if !p.setChannelIDs[id] {
			return nil, invalid("Every channel must be an account of the draft's social set.")
		}
	}
	return unique, nil
}

// AddContentBatchItems stages items at the end of a batch. A retried item
// (same import key and content) returns as it is; the same key with other
// content is refused. A batch holds at most contentBatchItemLimit items.
func (c *Configuration) AddContentBatchItems(ctx context.Context, actor Actor, batchID string, items []ContentBatchItemInput) (*ContentBatchRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	if len(items) == 0 || len(items) > contentBatchItemLimit {
		return nil, invalid(fmt.Sprintf("Add 1 to %d items.", contentBatchItemLimit))
	}
	var lockedBatchID string
	err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		row, set, err := visibleBatch(ctx, tx.Client(), actor, batchID)
		if err != nil {
			return err
		}
		if row.ArchivedAt != nil {
			return conflict("This batch is closed. Start a new batch.")
		}
		// Item writers take turns on the batch so the count and positions hold.
		if _, err := tx.ContentBatch.Query().
			Where(contentbatch.ID(row.ID), contentbatch.OrganizationID(actor.OrganizationID)).
			ForUpdate().
			IDs(ctx); err != nil {
			return err
		}
		existing, err := tx.ContentBatchItem.Query().Where(contentbatchitem.BatchID(row.ID)).All(ctx)
		if err != nil {
			return err
		}
		byKey := map[string]*ent.ContentBatchItem{}
		position := 0
		for _, item := range existing {
			byKey[item.ImportKey] = item
			position = max(position, item.Position+1)
		}
		var (
			assetIDs   []string
			channelIDs []string
			seenAsset  = map[string]struct{}{}
			seenChan   = map[string]struct{}{}
		)
		for _, input := range items {
			collectBatchAssetIDs(input.Media, input.Grid, &assetIDs, seenAsset)
			for _, chID := range input.ChannelConnectionIDs {
				if contentDraftRefPattern.MatchString(chID) {
					if _, ok := seenChan[chID]; !ok {
						seenChan[chID] = struct{}{}
						channelIDs = append(channelIDs, chID)
					}
				}
			}
		}
		preload, err := loadBatchItemPreload(ctx, tx.Client(), actor.OrganizationID, set.ID, assetIDs, channelIDs)
		if err != nil {
			return err
		}
		builders := make([]*ent.ContentBatchItemCreate, 0, len(items))
		addedFingerprints := make(map[string]string, len(items))
		for _, input := range items {
			if len(input.ImportKey) < 16 || len(input.ImportKey) > 128 || strings.TrimSpace(input.ImportKey) != input.ImportKey {
				return invalid("Each item needs an import key of 16 to 128 characters.")
			}
			fingerprint := batchItemFingerprint(input)
			if found := byKey[input.ImportKey]; found != nil {
				if found.Fingerprint != fingerprint {
					return conflict("An item key was already used for a different item. Reload the batch.")
				}
				continue
			}
			if prevFP, dup := addedFingerprints[input.ImportKey]; dup {
				if prevFP != fingerprint {
					return conflict("An item key was already used for a different item. Reload the batch.")
				}
				continue
			}
			if utf8.RuneCountInString(input.SourceKey) > 255 || !utf8.ValidString(input.SourceKey) {
				return invalid("Each item's source name is at most 255 characters.")
			}
			if _, err := contentDraftText(input.Caption); err != nil {
				return err
			}
			if err := checkBatchMediaPreloaded(preload, input.Media, true); err != nil {
				return err
			}
			if err := checkBatchTiming(input.Timing); err != nil {
				return err
			}
			if input.Grid != nil {
				if err := checkBatchGridPreloaded(preload, input.Grid); err != nil {
					return err
				}
			}
			channels := []string{}
			if len(input.ChannelConnectionIDs) > 0 {
				if channels, err = checkBatchChannelsPreloaded(preload, input.ChannelConnectionIDs); err != nil {
					return err
				}
			}
			media := input.Media
			if media == nil {
				media = []schema.BatchMedia{}
			}
			create := tx.ContentBatchItem.Create().SetID(cuid.New()).SetBatchID(row.ID).SetOrganizationID(actor.OrganizationID).
				SetImportKey(input.ImportKey).SetFingerprint(fingerprint).SetSourceKey(input.SourceKey).SetPosition(position).SetCaption(input.Caption).
				SetMedia(media).SetChannelConnectionIds(channels).SetTiming(input.Timing)
			if input.Grid != nil {
				create.SetGrid(input.Grid)
			}
			builders = append(builders, create)
			addedFingerprints[input.ImportKey] = fingerprint
			position++
		}
		if len(existing)+len(builders) > contentBatchItemLimit {
			return invalid(fmt.Sprintf("A batch holds up to %d posts. Start another batch for the rest.", contentBatchItemLimit))
		}
		if len(builders) > 0 {
			if _, err := tx.ContentBatchItem.CreateBulk(builders...).Save(ctx); err != nil {
				return err
			}
			if err := tx.ContentBatch.UpdateOneID(row.ID).Exec(ctx); err != nil {
				return err
			}
		}
		lockedBatchID = row.ID
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.GetContentBatch(ctx, actor, lockedBatchID)
}

// batchItem loads an item of a batch the actor may see, for writing.
func (c *Configuration) batchItem(ctx context.Context, tx *ent.Tx, actor Actor, batchID, itemID string) (*ent.ContentBatch, *ent.SocialSet, *ent.ContentBatchItem, error) {
	row, set, err := visibleBatch(ctx, tx.Client(), actor, batchID)
	if err != nil {
		return nil, nil, nil, err
	}
	if _, err := tx.ContentBatch.Query().
		Where(contentbatch.ID(row.ID), contentbatch.OrganizationID(actor.OrganizationID)).
		ForUpdate().
		IDs(ctx); err != nil {
		return nil, nil, nil, err
	}
	row, set, err = visibleBatch(ctx, tx.Client(), actor, row.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	if row.ArchivedAt != nil {
		return nil, nil, nil, conflict("This batch is closed. Start a new batch.")
	}
	item, err := lockedBatchItem(ctx, tx, actor, row.ID, itemID)
	return row, set, item, err
}

// lockedBatchItem loads an item of a batch under its row lock.
func lockedBatchItem(ctx context.Context, tx *ent.Tx, actor Actor, batchID, itemID string) (*ent.ContentBatchItem, error) {
	if !contentDraftRefPattern.MatchString(itemID) {
		return nil, notFound("Item not found.")
	}
	item, err := tx.ContentBatchItem.Query().
		Where(
			contentbatchitem.ID(itemID),
			contentbatchitem.BatchID(batchID),
			contentbatchitem.OrganizationID(actor.OrganizationID),
		).
		ForUpdate().
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, notFound("Item not found.")
	}
	return item, err
}

// lockedBatchItems locks and loads multiple items of a batch in sorted ID order
// in a single FOR UPDATE statement instead of 2*N sequential queries.
func lockedBatchItems(ctx context.Context, tx *ent.Tx, actor Actor, batchID string, sortedIDs []string) (map[string]*ent.ContentBatchItem, error) {
	for _, id := range sortedIDs {
		if !contentDraftRefPattern.MatchString(id) {
			return nil, notFound("Item not found.")
		}
	}
	if len(sortedIDs) == 0 {
		return map[string]*ent.ContentBatchItem{}, nil
	}
	rows, err := tx.ContentBatchItem.Query().
		Where(
			contentbatchitem.IDIn(sortedIDs...),
			contentbatchitem.BatchID(batchID),
			contentbatchitem.OrganizationID(actor.OrganizationID),
		).
		Order(ent.Asc(contentbatchitem.FieldID)).
		ForUpdate().
		All(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*ent.ContentBatchItem, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	if len(byID) != len(sortedIDs) {
		return nil, notFound("Item not found.")
	}
	return byID, nil
}

// UpdateContentBatchItem changes a staged item, or a drafted item's time and order.
func (c *Configuration) UpdateContentBatchItem(ctx context.Context, actor Actor, batchID, itemID string, input ContentBatchItemUpdate) (*ContentBatchItemRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	if err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		row, set, item, err := c.batchItem(ctx, tx, actor, batchID, itemID)
		if err != nil {
			return err
		}
		if err := applyBatchItemUpdate(ctx, tx, actor, set, item, input, nil); err != nil {
			return err
		}
		return tx.ContentBatch.UpdateOneID(row.ID).Exec(ctx)
	}); err != nil {
		return nil, err
	}
	return c.batchItemRecord(ctx, actor, batchID, itemID)
}

// applyBatchItemUpdate checks and writes one item's changes inside a transaction.
func applyBatchItemUpdate(ctx context.Context, tx *ent.Tx, actor Actor, set *ent.SocialSet, item *ent.ContentBatchItem, input ContentBatchItemUpdate, preload *batchItemPreload) error {
	update := tx.ContentBatchItem.UpdateOneID(item.ID)
	if item.DraftID != nil && (input.Caption != nil || input.Media != nil || input.ChannelConnectionIDs != nil || input.Grid != nil) {
		return conflict("This item is a draft now. Edit its content in its draft.")
	}
	if input.Grid != nil {
		if item.Grid == nil {
			return conflict("This item is not a grid video.")
		}
		var err error
		if preload != nil {
			err = checkBatchGridPreloaded(preload, input.Grid)
		} else {
			err = checkBatchGrid(ctx, tx.Client(), actor.OrganizationID, input.Grid)
		}
		if err != nil {
			return err
		}
		if item.Grid.Kind != input.Grid.Kind {
			return conflict("A video keeps its template. Make a new one instead.")
		}
		update.SetGrid(input.Grid)
		// A rendered video no longer shows a concept that changed, so it must render again.
		if input.Media == nil && !reflect.DeepEqual(item.Grid, input.Grid) {
			update.SetMedia([]schema.BatchMedia{})
		}
	}
	if input.Caption != nil {
		if _, err := contentDraftText(*input.Caption); err != nil {
			return err
		}
		update.SetCaption(*input.Caption)
	}
	if input.Media != nil {
		var err error
		if preload != nil {
			err = checkBatchMediaPreloaded(preload, *input.Media, true)
		} else {
			err = checkBatchMedia(ctx, tx.Client(), actor.OrganizationID, *input.Media, true)
		}
		if err != nil {
			return err
		}
		update.SetMedia(*input.Media)
	}
	if input.ChannelConnectionIDs != nil {
		channels := []string{}
		if len(*input.ChannelConnectionIDs) > 0 {
			var err error
			if preload != nil {
				channels, err = checkBatchChannelsPreloaded(preload, *input.ChannelConnectionIDs)
			} else {
				channels, err = contentDraftChannels(ctx, tx, actor.OrganizationID, &set.ID, *input.ChannelConnectionIDs)
			}
			if err != nil {
				return err
			}
		}
		update.SetChannelConnectionIds(channels)
	}
	if input.Timing != nil {
		if err := checkBatchTiming(*input.Timing); err != nil {
			return err
		}
		update.SetTiming(*input.Timing)
	}
	if input.Position != nil {
		if *input.Position < 0 || *input.Position > 10*contentBatchItemLimit {
			return invalid("Choose a position in the batch.")
		}
		update.SetPosition(*input.Position)
	}
	return update.Exec(ctx)
}

// ContentBatchItemPatch is one item's changes in a bulk update.
type ContentBatchItemPatch struct {
	ItemID string `json:"itemId"`
	ContentBatchItemUpdate
}

// UpdateContentBatchItems applies a bulk caption, account or time change as one
// operation: any refused item refuses them all, so no item is left half applied.
func (c *Configuration) UpdateContentBatchItems(ctx context.Context, actor Actor, batchID string, patches []ContentBatchItemPatch) (*ContentBatchRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	if len(patches) == 0 || len(patches) > contentBatchItemLimit {
		return nil, invalid(fmt.Sprintf("Change 1 to %d items.", contentBatchItemLimit))
	}
	// Locks are taken in ID order so two bulk updates of a batch cannot deadlock.
	ordered := slices.SortedFunc(slices.Values(patches), func(a, b ContentBatchItemPatch) int { return strings.Compare(a.ItemID, b.ItemID) })
	sortedIDs := make([]string, len(ordered))
	var (
		assetIDs   []string
		channelIDs []string
		seenAsset  = map[string]struct{}{}
		seenChan   = map[string]struct{}{}
	)
	for i, patch := range ordered {
		if i > 0 && ordered[i-1].ItemID == patch.ItemID {
			return nil, invalid("Change each item once.")
		}
		sortedIDs[i] = patch.ItemID
		var media []schema.BatchMedia
		if patch.Media != nil {
			media = *patch.Media
		}
		collectBatchAssetIDs(media, patch.Grid, &assetIDs, seenAsset)
		if patch.ChannelConnectionIDs != nil {
			for _, chID := range *patch.ChannelConnectionIDs {
				if contentDraftRefPattern.MatchString(chID) {
					if _, ok := seenChan[chID]; !ok {
						seenChan[chID] = struct{}{}
						channelIDs = append(channelIDs, chID)
					}
				}
			}
		}
	}
	var lockedBatchID string
	if err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		row, _, err := visibleBatch(ctx, tx.Client(), actor, batchID)
		if err != nil {
			return err
		}
		if _, err := tx.ContentBatch.Query().
			Where(contentbatch.ID(row.ID), contentbatch.OrganizationID(actor.OrganizationID)).
			ForUpdate().
			IDs(ctx); err != nil {
			return err
		}
		row, set, err := visibleBatch(ctx, tx.Client(), actor, row.ID)
		if err != nil {
			return err
		}
		if row.ArchivedAt != nil {
			return conflict("This batch is closed. Start a new batch.")
		}
		itemsByID, err := lockedBatchItems(ctx, tx, actor, row.ID, sortedIDs)
		if err != nil {
			return err
		}
		preload, err := loadBatchItemPreload(ctx, tx.Client(), actor.OrganizationID, set.ID, assetIDs, channelIDs)
		if err != nil {
			return err
		}
		for _, patch := range ordered {
			if err := applyBatchItemUpdate(ctx, tx, actor, set, itemsByID[patch.ItemID], patch.ContentBatchItemUpdate, preload); err != nil {
				return err
			}
		}
		if err := tx.ContentBatch.UpdateOneID(row.ID).Exec(ctx); err != nil {
			return err
		}
		lockedBatchID = row.ID
		return nil
	}); err != nil {
		return nil, err
	}
	return c.GetContentBatch(ctx, actor, lockedBatchID)
}

func (c *Configuration) batchItemRecord(ctx context.Context, actor Actor, batchID, itemID string) (*ContentBatchItemRecord, error) {
	row, set, err := visibleBatch(ctx, c.client, actor, batchID)
	if err != nil {
		return nil, err
	}
	batch, err := c.batchWithItems(ctx, actor, row, set, itemID)
	if err != nil {
		return nil, err
	}
	if len(batch.Items) == 0 {
		return nil, notFound("Item not found.")
	}
	return &batch.Items[0], nil
}

// RemoveContentBatchItem takes an item out of its batch. A draft it made stays in Write.
func (c *Configuration) RemoveContentBatchItem(ctx context.Context, actor Actor, batchID, itemID string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return err
	}
	return database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		row, _, item, err := c.batchItem(ctx, tx, actor, batchID, itemID)
		if err != nil {
			return err
		}
		if err := tx.ContentBatchItem.DeleteOneID(item.ID).Exec(ctx); err != nil {
			return err
		}
		return tx.ContentBatch.UpdateOneID(row.ID).Exec(ctx)
	})
}

// ArchiveContentBatch closes a batch; its drafts and posts are unaffected.
func (c *Configuration) ArchiveContentBatch(ctx context.Context, actor Actor, batchID string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return err
	}
	row, _, err := visibleBatch(ctx, c.client, actor, batchID)
	if err != nil {
		return err
	}
	return c.client.ContentBatch.UpdateOneID(row.ID).Where(contentbatch.ArchivedAtIsNil()).SetArchivedAt(time.Now()).Exec(ctx)
}

// CreateContentBatchItemDraft turns a staged item into its draft: the ordinary
// draft creation in the batch's set, with the item's media and accounts. The
// caller supplies the editor body for the item's caption and media.
//
// The draft is created and linked under the item's lock, the one staged edits
// take: a second save waits and returns the first one's draft, and an edit
// either lands before the save reads the item or waits and finds the draft.
// The item is its own receipt, so once its draft is deleted it can be saved again.
func (c *Configuration) CreateContentBatchItemDraft(ctx context.Context, actor Actor, batchID, itemID string, input ContentDraftInput) (*ContentBatchItemRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	if err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		if input.ReleaseID != "" {
			if _, err := tx.Organization.Query().
				Where(organization.ID(actor.OrganizationID)).
				Select(organization.FieldID).
				Modify(modifiers.ForKeyShare()).
				Strings(ctx); err != nil {
				return err
			}
		}
		row, _, item, err := c.batchItem(ctx, tx, actor, batchID, itemID)
		if err != nil {
			return err
		}
		if item.DraftID == nil {
			if item.Grid != nil && len(item.Media) == 0 {
				return conflict("Render this video before saving it as a draft.")
			}
			assets := []string{}
			for _, media := range item.Media {
				if media.AssetID == "" {
					return conflict("Finish uploading this item's files, or select them again, before saving it as a draft.")
				}
				assets = append(assets, media.AssetID)
			}
			if err := checkBatchMedia(ctx, tx.Client(), actor.OrganizationID, item.Media, false); err != nil {
				return err
			}
			if input.AssetIDs != nil && !slices.Equal(input.AssetIDs, assets) {
				return invalid("The draft's attachments must be the item's, in order.")
			}
			if input.PlainText != item.Caption {
				return conflict("This item changed while it was being saved. Reload the batch and save it again.")
			}
			input.ImportKey, input.RequestKey, input.SocialSetID, input.AssetIDs = "", "", row.SocialSetID, assets
			input.ChannelConnectionIDs = item.ChannelConnectionIds
			draft, err := c.createContentDraft(ctx, tx, actor, input)
			if err != nil {
				return err
			}
			if err := tx.ContentBatchItem.UpdateOneID(item.ID).SetDraftID(draft.ID).Exec(ctx); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return c.batchItemRecord(ctx, actor, batchID, itemID)
}

// BatchValidationRow asks whether one item's draft, at Version, can go to
// each target at the item's intended time.
type BatchValidationRow struct {
	ItemID  string                       `json:"itemId"`
	Targets []ContentDraftScheduleTarget `json:"targets"`
	Version int                          `json:"version"`
}

// BatchValidationResult is one item and account: whether it can be scheduled
// now, and if not, what to fix.
type BatchValidationResult struct {
	ChannelConnectionID string     `json:"channelConnectionId"`
	Error               string     `json:"error,omitempty"`
	ItemID              string     `json:"itemId"`
	ScheduledFor        *time.Time `json:"scheduledFor"`
	TimeZone            string     `json:"timeZone"`
	Valid               bool       `json:"valid"`
}

// ValidateContentBatch checks every item and account apart, with the gates
// scheduling applies, without charging quota or reserving anything. A time is
// resolved in its zone so a skipped or repeated hour is named per item; the
// queue's slots are rechecked when each item is scheduled.
func (c *Configuration) ValidateContentBatch(ctx context.Context, actor Actor, batchID string, rows []BatchValidationRow) ([]BatchValidationResult, error) {
	ctx = ensureActorViewer(ctx, actor)
	ctx = withDraftCountBudget(ctx) // one check for each target of each row
	if err := c.authorizeDecision(ctx, actor, "owner", "admin", "publisher"); err != nil {
		return nil, err
	}
	if err := c.requireWorkspaceFeature(ctx, actor.OrganizationID, contentDraftFeature); err != nil {
		return nil, err
	}
	if len(rows) > contentBatchItemLimit {
		return nil, invalid(fmt.Sprintf("Check up to %d items at a time.", contentBatchItemLimit))
	}
	batch, err := c.GetContentBatch(ctx, actor, batchID)
	if err != nil {
		return nil, err
	}
	items := make(map[string]ContentBatchItemRecord, len(batch.Items))
	for _, item := range batch.Items {
		items[item.ID] = item
	}

	type resolvedRow struct {
		item      ContentBatchItemRecord
		at        *time.Time
		zone      string
		timingErr string
		targets   []ContentDraftScheduleTarget
		version   int
	}
	resolvedRows := make([]resolvedRow, 0, len(rows))
	draftIDs := make([]string, 0, len(rows))
	seenDraft := make(map[string]struct{}, len(rows))
	allTargets := make([]ContentDraftScheduleTarget, 0, len(rows))
	connIDSet := map[string]struct{}{}
	connIDs := []string{}
	now := time.Now()
	for _, row := range rows {
		item, ok := items[row.ItemID]
		if !ok {
			return nil, notFound("Item not found.")
		}
		var at *time.Time
		zone := batch.TimeZone
		timingErr := ""
		switch item.Timing.Mode {
		case "time":
			zone = item.Timing.TimeZone
			resolved, err := resolveLocalTime(item.Timing.LocalTime, zone, item.Timing.Disambiguation)
			switch {
			case err != nil:
				timingErr = err.Error()
			case !resolved.After(now.Add(time.Minute)):
				timingErr = "Pick a time in the future."
			default:
				at = &resolved
			}
		case "queue":
			at = item.Timing.ExpectedQueueSlot
			if at == nil {
				timingErr = "Preview the queue to give this item a slot."
			}
		default:
			timingErr = "Choose a time or the queue for this item."
		}
		clonedTargets := slices.Clone(row.Targets)
		for i := range clonedTargets {
			clonedTargets[i].AssetIDs = slices.Clone(clonedTargets[i].AssetIDs)
			clonedTargets[i].Replies = slices.Clone(clonedTargets[i].Replies)
			for j := range clonedTargets[i].Replies {
				clonedTargets[i].Replies[j].AssetIDs = slices.Clone(clonedTargets[i].Replies[j].AssetIDs)
			}
		}
		resolvedRows = append(resolvedRows, resolvedRow{
			item: item, at: at, zone: zone, timingErr: timingErr, targets: clonedTargets, version: row.Version,
		})
		if item.DraftID != nil && timingErr == "" {
			if _, ok := seenDraft[*item.DraftID]; !ok {
				seenDraft[*item.DraftID] = struct{}{}
				draftIDs = append(draftIDs, *item.DraftID)
			}
			for _, t := range clonedTargets {
				allTargets = append(allTargets, t)
				if contentDraftRefPattern.MatchString(t.ChannelConnectionID) {
					if _, ok := connIDSet[t.ChannelConnectionID]; !ok {
						connIDSet[t.ChannelConnectionID] = struct{}{}
						connIDs = append(connIDs, t.ChannelConnectionID)
					}
				}
			}
		}
	}

	// Preload drafts (only validation fields, excluding collabState/body blobs),
	// prepare provider image derivatives & video probes, and prefetch external
	// account standings once for the batch.
	batchDraftFields := []string{
		contentdraft.FieldID,
		contentdraft.FieldOrganizationID,
		contentdraft.FieldAssetIds,
		contentdraft.FieldStatus,
		contentdraft.FieldReviewStatus,
		contentdraft.FieldApprovedVersion,
		contentdraft.FieldVersion,
		contentdraft.FieldSocialSetID,
		contentdraft.FieldKind,
	}
	draftsByID := make(map[string]*ent.ContentDraft, len(draftIDs))
	if len(draftIDs) > 0 {
		loadedDrafts, err := c.client.ContentDraft.Query().
			Where(contentdraft.IDIn(draftIDs...), contentdraft.OrganizationID(actor.OrganizationID)).
			Select(batchDraftFields...).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range loadedDrafts {
			draftsByID[d.ID] = d
		}
	}

	// Check actor visibility before touching S3 derivatives or external APIs so
	// invisible/private-set or archived drafts never trigger side effects.
	visibleSetsSlice, err := c.visibleSocialSetIDs(ctx, actor)
	if err != nil {
		return nil, err
	}
	preVisibleSets := make(map[string]bool, len(visibleSetsSlice))
	for _, setID := range visibleSetsSlice {
		preVisibleSets[setID] = true
	}

	// Prepare derivatives per target only when visible, non-archived, version
	// matches, and target passes basic shape validation, sharing
	// prepareDraftImages's S3/asset batching.
	prepErrByKey := map[[2]int]error{}
	var targetsToPrepare []ContentDraftScheduleTarget
	type prepRef struct {
		rowIdx    int
		targetIdx int
	}
	var prepRefs []prepRef
	cloneTarget := func(src ContentDraftScheduleTarget) ContentDraftScheduleTarget {
		dst := src
		if src.AssetIDs != nil {
			dst.AssetIDs = slices.Clone(src.AssetIDs)
		}
		if len(src.Replies) > 0 {
			dst.Replies = make([]thread.Reply, len(src.Replies))
			for i, reply := range src.Replies {
				replyCopy := reply
				if reply.AssetIDs != nil {
					replyCopy.AssetIDs = slices.Clone(reply.AssetIDs)
				}
				dst.Replies[i] = replyCopy
			}
		}
		return dst
	}
	for rIdx := range resolvedRows {
		r := &resolvedRows[rIdx]
		if r.item.DraftID == nil || r.timingErr != "" {
			continue
		}
		d := draftsByID[*r.item.DraftID]
		if d == nil || d.Status == contentdraft.StatusArchived || d.Version != r.version {
			continue
		}
		if d.SocialSetID != nil && !preVisibleSets[*d.SocialSetID] {
			continue
		}
		for tIdx := range r.targets {
			input := ScheduleContentDraftInput{Version: r.version, Targets: []ContentDraftScheduleTarget{r.targets[tIdx]}, ScheduledFor: *r.at}
			if err := validateDraftTargets(input); err != nil {
				prepErrByKey[[2]int{rIdx, tIdx}] = err
				continue
			}
			t := cloneTarget(r.targets[tIdx])
			if t.AssetIDs == nil {
				t.AssetIDs = slices.Clone(d.AssetIds)
			}
			targetsToPrepare = append(targetsToPrepare, t)
			prepRefs = append(prepRefs, prepRef{rowIdx: rIdx, targetIdx: tIdx})
		}
	}
	if len(targetsToPrepare) > 0 {
		// Try batch preparation first; if any target fails (e.g., missing asset
		// or unknown connection), fall back per target so one bad row never hides
		// valid results for other rows.
		batchPrepared := make([]ContentDraftScheduleTarget, len(targetsToPrepare))
		for i, t := range targetsToPrepare {
			batchPrepared[i] = cloneTarget(t)
		}
		if err := c.prepareDraftImages(ctx, actor, batchPrepared, nil); err == nil {
			if probeErr := c.probeDraftVideos(ctx, actor.OrganizationID, batchPrepared, nil); probeErr == nil {
				for idx, ref := range prepRefs {
					resolvedRows[ref.rowIdx].targets[ref.targetIdx] = batchPrepared[idx]
				}
			} else {
				for idx, ref := range prepRefs {
					single := []ContentDraftScheduleTarget{cloneTarget(batchPrepared[idx])}
					if err := c.probeDraftVideos(ctx, actor.OrganizationID, single, nil); err != nil {
						prepErrByKey[[2]int{ref.rowIdx, ref.targetIdx}] = err
					} else {
						resolvedRows[ref.rowIdx].targets[ref.targetIdx] = single[0]
					}
				}
			}
		} else {
			for _, ref := range prepRefs {
				r := &resolvedRows[ref.rowIdx]
				d := draftsByID[*r.item.DraftID]
				input := ScheduleContentDraftInput{Version: r.version, Targets: []ContentDraftScheduleTarget{cloneTarget(r.targets[ref.targetIdx])}, ScheduledFor: *r.at}
				if err := c.prepareDraftMedia(ctx, actor, &input, d.AssetIds); err != nil {
					prepErrByKey[[2]int{ref.rowIdx, ref.targetIdx}] = err
				} else {
					resolvedRows[ref.rowIdx].targets[ref.targetIdx] = input.Targets[0]
				}
			}
		}
	}

	var standingTargets []ContentDraftScheduleTarget
	for rIdx := range resolvedRows {
		r := &resolvedRows[rIdx]
		if r.item.DraftID == nil || r.timingErr != "" {
			continue
		}
		d := draftsByID[*r.item.DraftID]
		if d == nil || d.Status == contentdraft.StatusArchived || d.Version != r.version {
			continue
		}
		if d.SocialSetID != nil && !preVisibleSets[*d.SocialSetID] {
			continue
		}
		for tIdx, t := range r.targets {
			if prepErrByKey[[2]int{rIdx, tIdx}] != nil {
				continue
			}
			if t.AssetIDs == nil {
				t.AssetIDs = d.AssetIds
			}
			standingTargets = append(standingTargets, t)
		}
	}
	standings := c.prefetchAccountStandings(ctx, actor, nil, standingTargets, nil)

	// Open ONE read-only rolled-back transaction to validate every (item, target)
	// against a shared preloaded cache of drafts, connections, assets, health,
	// approval settings, and prohibited terms.
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	txDrafts := make(map[string]*ent.ContentDraft, len(draftIDs))
	allAssetIDs := []string{}
	seenAsset := map[string]struct{}{}
	addAssets := func(ids []string) {
		for _, id := range ids {
			if id == "" {
				continue
			}
			if _, ok := seenAsset[id]; !ok {
				seenAsset[id] = struct{}{}
				allAssetIDs = append(allAssetIDs, id)
			}
		}
	}
	if len(draftIDs) > 0 {
		rows, err := tx.ContentDraft.Query().
			Where(contentdraft.IDIn(draftIDs...), contentdraft.OrganizationID(actor.OrganizationID)).
			Select(batchDraftFields...).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range rows {
			txDrafts[d.ID] = d
			addAssets(d.AssetIds)
		}
	}
	for _, r := range resolvedRows {
		for _, t := range r.targets {
			addAssets(collectTargetAssetIDs([]ContentDraftScheduleTarget{t}, nil))
		}
	}

	connsByID := make(map[string]*ent.ChannelConnection, len(connIDs))
	loadedConns := make([]*ent.ChannelConnection, 0, len(connIDs))
	if len(connIDs) > 0 {
		connRows, err := tx.ChannelConnection.Query().
			Where(channelconnection.IDIn(connIDs...), channelconnection.OrganizationID(actor.OrganizationID)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, conn := range connRows {
			connsByID[conn.ID] = conn
			loadedConns = append(loadedConns, conn)
		}
	}
	uploadedAssets, err := loadDraftAssetsMap(ctx, tx.Client(), actor.OrganizationID, allAssetIDs)
	if err != nil {
		return nil, err
	}
	healthByID, err := connectionHealth(ctx, tx.Client(), actor.OrganizationID, loadedConns)
	if err != nil {
		return nil, err
	}
	targetCache := &draftTargetCache{
		connections:  connsByID,
		assets:       uploadedAssets,
		health:       healthByID,
		xCaps:        map[string]*socialidentity.XCapabilities{},
		blueskyCaps:  map[string]*socialidentity.BlueskyCapabilities{},
		mastodonCaps: map[string]mastodonCapabilities{},
	}

	bound := c.withClient(tx.Client())
	draftSettings, err := bound.draftSettings(ctx, actor.OrganizationID)
	if err != nil {
		return nil, err
	}
	baseTerms, err := loadWorkspaceProhibitedTerms(ctx, tx.Client(), actor.OrganizationID)
	if err != nil {
		return nil, err
	}
	termsBySet := map[string][]brand.ProhibitedTerm{}
	visibleSetCache := map[string]bool{}
	isDraftVisible := func(d *ent.ContentDraft) (bool, error) {
		if d.SocialSetID == nil {
			return true, nil
		}
		if ok, cached := visibleSetCache[*d.SocialSetID]; cached {
			return ok, nil
		}
		ok, err := contentDraftVisible(ctx, tx.Client(), actor, d)
		if err != nil {
			return false, err
		}
		visibleSetCache[*d.SocialSetID] = ok
		return ok, nil
	}
	termsForSet := func(setID *string) ([]brand.ProhibitedTerm, error) {
		if setID == nil || *setID == "" {
			return baseTerms, nil
		}
		if cached, ok := termsBySet[*setID]; ok {
			return cached, nil
		}
		terms, err := appendSocialSetProhibitedTerms(ctx, tx.Client(), actor.OrganizationID, baseTerms, setID)
		if err != nil {
			return nil, err
		}
		termsBySet[*setID] = terms
		return terms, nil
	}

	results := make([]BatchValidationResult, 0, len(allTargets))
	for rIdx, r := range resolvedRows {
		for tIdx, target := range r.targets {
			result := BatchValidationResult{ChannelConnectionID: target.ChannelConnectionID, ItemID: r.item.ID, ScheduledFor: r.at, TimeZone: r.zone}
			switch {
			case r.item.DraftID == nil:
				result.Error = "Save this item as a draft first."
			case r.timingErr != "":
				result.Error = r.timingErr
			default:
				if err := prepErrByKey[[2]int{rIdx, tIdx}]; err != nil {
					result.Error = err.Error()
				} else {
					input := ScheduleContentDraftInput{Version: r.version, Targets: []ContentDraftScheduleTarget{target}, ScheduledFor: *r.at}
					if err := validateDraftTargets(input); err != nil {
						result.Error = err.Error()
					} else if err := func() error {
						draft := txDrafts[*r.item.DraftID]
						if draft == nil {
							return notFound("Draft not found.")
						}
						visible, err := isDraftVisible(draft)
						if err != nil {
							return err
						}
						if !visible {
							return notFound("Draft not found.")
						}
						if draft.Status == contentdraft.StatusArchived {
							return conflict("Restore this draft before scheduling.")
						}
						if draft.Version != r.version {
							return &ContentDraftVersionConflictError{Current: draft.Version}
						}
						if draftSettings.RequireApproval {
							approved := draft.ReviewStatus == contentdraft.ReviewStatusApproved &&
								draft.ApprovedVersion != nil && *draft.ApprovedVersion == draft.Version
							if !approved {
								return conflict("This workspace approves drafts before they are scheduled. Ask for review, then schedule once it is approved.")
							}
						}
						if _, _, err := bound.draftTargetConnectionsWithCache(ctx, tx, draft, input.Targets, draft.AssetIds, standings, targetCache); err != nil {
							return err
						}
						captions := make([]string, 0, 1+len(target.Replies))
						captions = append(captions, target.Caption)
						for _, reply := range target.Replies {
							captions = append(captions, reply.Caption)
						}
						terms, err := termsForSet(draft.SocialSetID)
						if err != nil {
							return err
						}
						return requireAllowedCopyTerms(terms, captions...)
					}(); err != nil {
						result.Error = err.Error()
					}
				}
			}
			result.Valid = result.Error == ""
			results = append(results, result)
		}
	}
	return results, nil
}
