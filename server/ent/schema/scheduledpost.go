package schema

import (
	"time"

	"entgo.io/contrib/entgql"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema/mixin"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/thread"
)

// ScheduledPost is the durable queue and state machine shared by both services.
type ScheduledPost struct{ ent.Schema }

func (ScheduledPost) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "scheduled_post"},
		entgql.RelayConnection(),
		entgql.QueryField("scheduledPosts"),
	}
}

func (ScheduledPost) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.TenantMixin{},
	}
}

func (ScheduledPost) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		// A post comes from exactly one source: a campaign's creative variant or
		// a hand-written content draft (RFC 013). A check constraint enforces it.
		field.String("variant_id").StorageKey("variantId").Optional().Nillable().Immutable(),
		field.String("content_draft_id").StorageKey("contentDraftId").Optional().Nillable().Immutable(),
		// A draft post's media. Variant posts take theirs from the variant.
		field.String("asset_id").StorageKey("assetId").Optional().Nillable().Immutable(),
		// Every image of a draft post, in order; asset_id is the first. Posts
		// scheduled before this column have only asset_id.
		field.JSON("asset_ids", []string{}).StorageKey("assetIds").Optional().Immutable(),
		// A thread's later posts, posted as replies to the first (X only).
		field.JSON("replies", []thread.Reply{}).StorageKey("replies").Optional().Immutable().Annotations(entgql.Skip(entgql.SkipAll)),
		// The live post a resumed thread answers (a remote id); empty for a new post.
		field.String("reply_to").StorageKey("replyTo").Optional().Nillable().Immutable(),
		// After a post with replies goes out: how far the thread got.
		field.JSON("thread_progress", postoptions.ThreadProgress{}).StorageKey("threadProgress").Optional().Annotations(entgql.Skip(entgql.SkipAll)),
		// The post's id on its platform, once live.
		field.String("remote_post_id").StorageKey("remotePostId").Optional().Nillable(),
		// Engagement, as last read from the platform.
		field.JSON("metrics", postoptions.Metrics{}).StorageKey("metrics").Optional().Annotations(entgql.Skip(entgql.SkipAll)),
		field.Time("published_at").StorageKey("publishedAt").Optional().Nillable(),
		// When the live post was deleted from its platform through Shots; the
		// parts are receipted in post_deletion. The post stays PUBLISHED.
		field.Time("deleted_at").StorageKey("deletedAt").Optional().Nillable(),
		field.Time("metrics_at").StorageKey("metricsAt").Optional().Nillable(),
		// Follow-ups once the post is live (X: repost, plug, quote).
		field.JSON("auto_actions", postoptions.AutoActions{}).StorageKey("autoActions").Optional().Immutable().Annotations(entgql.Skip(entgql.SkipAll)),
		// A poll on the post (X, LinkedIn).
		field.JSON("poll", postoptions.Poll{}).StorageKey("poll").Optional().Immutable().Annotations(entgql.Skip(entgql.SkipAll)),
		// The post's settings beyond its text (RFC 025), as scheduled.
		field.JSON("publish_options", postoptions.PublishOptions{}).StorageKey("publishOptions").Optional().Immutable().Annotations(entgql.Skip(entgql.SkipAll)),
		field.String("channel_connection_id").StorageKey("channelConnectionId").Immutable(),
		field.Time("scheduled_for").StorageKey("scheduledFor").Annotations(entgql.OrderField("SCHEDULED_FOR")),
		field.Enum("status").StorageKey("status").Values("DRAFT", "SCHEDULED", "PROCESSING", "PUBLISHED", "FAILED", "CANCELLED", "UNKNOWN_DELIVERY", "SENT_TO_APP").Default("DRAFT"),
		field.String("caption").StorageKey("caption"),
		field.String("idempotency_key").StorageKey("idempotencyKey").NotEmpty().Immutable().Annotations(entgql.Skip(entgql.SkipAll)),
		field.String("trigger_run_id").StorageKey("triggerRunId").Optional().Nillable().Annotations(entgql.Skip(entgql.SkipAll)),
		// How a draft post's instant was chosen (RFC 024): its set, queue or an
		// explicit time, the instant before any natural offset, the offset, and
		// the time zone it was read in.
		field.String("social_set_id").StorageKey("socialSetId").Optional().Nillable().Immutable(),
		field.Enum("schedule_mode").StorageKey("scheduleMode").Values("queue", "explicit").Optional().Nillable().Immutable(),
		field.Time("slot_at").StorageKey("slotAt").Optional().Nillable().Immutable(),
		field.Int("natural_offset_seconds").StorageKey("naturalOffsetSeconds").Optional().Nillable().Immutable(),
		field.String("schedule_time_zone").StorageKey("scheduleTimeZone").Optional().Nillable().Immutable(),
		// A fingerprint of the schedule request's timing (RFC 013): a retry of
		// the same draft version replays only the same intent. Empty before it.
		field.String("schedule_intent").StorageKey("scheduleIntent").Optional().Nillable().Immutable(),
		// Shared identifier for sibling posts scheduled together from one draft,
		// used to emit one aggregated post.publish_summary once all siblings settle.
		field.String("publish_group_id").StorageKey("publishGroupId").Optional().Nillable().Immutable(),
		// Why the post did not publish, once it is FAILED, UNKNOWN_DELIVERY or
		// cancelled by the worker: a provider status or a code such as
		// MEDIA_UNAVAILABLE. Each attempt keeps its own failure code too.
		field.String("failure_code").StorageKey("failureCode").Optional().Nillable(),
		// Who queued the post (a member, or "api-key:<id>" for a key) and, for a
		// draft post, who approved the version it carries. Null before F7.
		field.String("scheduled_by_user_id").StorageKey("scheduledByUserId").Optional().Nillable().Immutable(),
		field.String("approved_by_user_id").StorageKey("approvedByUserId").Optional().Nillable().Immutable(),
		field.Int("approved_version").StorageKey("approvedVersion").Optional().Nillable().Immutable(),
		// Total links stripped when publishing to X without the x_links add-on.
		field.Int("x_links_stripped_count").StorageKey("xLinksStrippedCount").Default(0),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now).Annotations(entgql.OrderField("UPDATED_AT")),
	}
}

func (ScheduledPost) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("channel_connection", ChannelConnection.Type).
			Ref("scheduled_posts").
			Field("channel_connection_id").
			Unique().
			Required().
			Immutable().
			Annotations(entgql.Bind()),
		edge.From("social_set", SocialSet.Type).
			Ref("scheduled_posts").
			Field("social_set_id").
			Unique().
			Immutable(),
		edge.From("content_draft", ContentDraft.Type).
			Ref("scheduled_posts").
			Field("content_draft_id").
			Unique().
			Immutable(),
		edge.From("variant", CreativeVariant.Type).
			Ref("scheduled_posts").
			Field("variant_id").
			Unique().
			Immutable().
			Annotations(entgql.Skip(entgql.SkipAll)),
		edge.From("asset", Asset.Type).
			Ref("scheduled_posts").
			Field("asset_id").
			Unique().
			Immutable().
			Annotations(entgql.Skip(entgql.SkipAll)),
		edge.To("attempts", PublicationAttempt.Type).
			Annotations(entgql.Bind()),
		edge.To("campaign_post", CampaignPost.Type).Unique(),
	}
}

func (ScheduledPost) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("channel_connection_id", "idempotency_key").Unique(),
		index.Fields("organization_id", "status", "scheduled_for"),
		index.Fields("status", "updated_at"),
		index.Fields("content_draft_id"),
	}
}
