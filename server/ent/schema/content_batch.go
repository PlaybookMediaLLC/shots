package schema

import (
	"encoding/json"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema/entmeta"
)

// ContentBatch is a set of separate posts prepared together (RFC 042 bulk
// scheduling): up to 100 items in one social set, which survive a refresh or a
// closed tab. Each item becomes its own content draft, so review, scheduling
// and publication status stay on the draft and its scheduled posts.
type ContentBatch struct{ ent.Schema }

func (ContentBatch) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "content_batch"}}
}

func (ContentBatch) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Immutable(),
		field.String("created_by_user_id").StorageKey("createdByUserId").Optional().Nillable().Immutable(),
		field.String("title"),
		field.Time("archived_at").StorageKey("archivedAt").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ContentBatch) Indexes() []ent.Index {
	return []ent.Index{index.Fields("organization_id", "created_at")}
}

// BatchMedia is one attachment of a batch item, in order: an uploaded asset,
// or a selected file that has not finished uploading (FileName, and the
// asset reserved for it once its upload starts).
type BatchMedia struct {
	AssetID       string `json:"assetId,omitempty"`
	FileName      string `json:"fileName,omitempty"`
	Bytes         int    `json:"bytes,omitempty"`
	UploadAssetID string `json:"uploadAssetId,omitempty"`
}

// BatchGridSlot is one cell of a grid video: its label and image.
type BatchGridSlot struct {
	Topic   string `json:"topic"`
	AssetID string `json:"assetId,omitempty"`
}

// BatchGrid is a template video concept. Kind "" is the 2x2 grid (a headline
// above four labelled images); "single" is one image fading in under a headline;
// "ugc" is the workspace's own clip with overlay text and an optional closing
// clip after it. Slots hold the images, or for "ugc" the clip. Music is optional
// and plays from MusicStartMs. The rendered video becomes the item's media.
type BatchGrid struct {
	Kind           string          `json:"kind,omitempty"`
	Headline       string          `json:"headline"`
	HideHeadline   bool            `json:"hideHeadline,omitempty"`
	TextPosition   string          `json:"textPosition,omitempty"`
	Slots          []BatchGridSlot `json:"slots"`
	ClosingAssetID string          `json:"closingAssetId,omitempty"`
	MusicAssetID   string          `json:"musicAssetId,omitempty"`
	MusicStartMs   int             `json:"musicStartMs,omitempty"`
}

// BatchTiming is when an item is meant to go out: a local time in an IANA zone
// (Disambiguation picks a repeated hour), or the queue at a previewed slot.
type BatchTiming struct {
	Mode              string     `json:"mode,omitempty"`
	LocalTime         string     `json:"localTime,omitempty"`
	TimeZone          string     `json:"timeZone,omitempty"`
	Disambiguation    string     `json:"disambiguation,omitempty"`
	ExpectedQueueSlot *time.Time `json:"expectedQueueSlot,omitempty"`
}

// ContentBatchItem is one post of a batch. Its caption, media and accounts are
// staged here until its draft exists; after that the draft is the source of
// truth and the item keeps only its intended time and order.
type ContentBatchItem struct{ ent.Schema }

func (ContentBatchItem) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "content_batch_item"},
		entmeta.TenantIndexExempt("child batch items are indexed by (batchId, importKey), (batchId, position), and unique draftId"),
	}
}

func (ContentBatchItem) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("batch_id").StorageKey("batchId").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		// ImportKey is the client's retry key for the item and its draft.
		field.String("import_key").StorageKey("importKey").Immutable(),
		// Fingerprint is the creation input's digest: a reused key must match it.
		field.String("fingerprint").Immutable(),
		// SourceKey is the file or folder name the item came from, for caption CSVs.
		field.String("source_key").StorageKey("sourceKey").Default("").Immutable(),
		field.Int("position"),
		field.String("caption").Default(""),
		field.JSON("media", []BatchMedia{}).StorageKey("media"),
		field.JSON("channel_connection_ids", []string{}).StorageKey("channelConnectionIds"),
		field.JSON("timing", BatchTiming{}).StorageKey("timing"),
		field.JSON("grid", &BatchGrid{}).StorageKey("grid").Optional(),
		field.String("draft_id").StorageKey("draftId").Optional().Nillable(),
		field.Bool("process_videos_on_server").StorageKey("processVideosOnServer").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ContentBatchItem) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("batch_id", "import_key").Unique(),
		index.Fields("batch_id", "position"),
		index.Fields("draft_id").Unique(),
	}
}

// BatchRunItem is one item of a run: what was frozen for it and what happened.
// Status is PENDING, DONE, FAILED, or UNCONFIRMED when no answer came back.
type BatchRunItem struct {
	ItemID  string   `json:"itemId"`
	Status  string   `json:"status"`
	Error   string   `json:"error,omitempty"`
	AssetID string   `json:"assetId,omitempty"`
	DraftID string   `json:"draftId,omitempty"`
	PostIDs []string `json:"postIds,omitempty"`
	// Grid is the concept a render froze; Schedule the request a submit froze.
	Grid     *BatchGrid      `json:"grid,omitempty"`
	Schedule json.RawMessage `json:"schedule,omitempty"`
}

// ContentBatchRun is one pass over a batch: scheduling its items, or rendering
// its grid concepts. Posts and assets remain the record of what exists.
type ContentBatchRun struct{ ent.Schema }

func (ContentBatchRun) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "content_batch_run"},
		entmeta.TenantIndexExempt("child batch runs are indexed by (batchId, requestKey) and (batchId, kind, createdAt)"),
	}
}

func (ContentBatchRun) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("batch_id").StorageKey("batchId").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("kind").Immutable(),
		field.String("request_key").StorageKey("requestKey").Immutable(),
		field.String("fingerprint").Immutable(),
		field.String("status"),
		field.JSON("items", []BatchRunItem{}).StorageKey("items"),
		field.String("created_by_user_id").StorageKey("createdByUserId").Optional().Nillable().Immutable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ContentBatchRun) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("batch_id", "request_key").Unique(),
		index.Fields("batch_id", "kind", "created_at"),
	}
}
