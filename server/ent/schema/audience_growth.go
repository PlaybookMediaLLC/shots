package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ContentPillar models a structured audience-growth content theme (RFC 037).
type ContentPillar struct{ ent.Schema }

func (ContentPillar) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "content_pillar"}}
}

func (ContentPillar) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Optional().Nillable(),
		field.String("name").StorageKey("name"),
		field.String("description").StorageKey("description").Default(""),
		field.Int("target_share_pct").StorageKey("targetSharePct").Default(25).Min(0).Max(100),
		field.Bool("requires_proof").StorageKey("requiresProof").Default(false),
		field.JSON("example_angles", []string{}).StorageKey("exampleAngles").Default([]string{}),
		field.Bool("active").StorageKey("active").Default(true),
		field.Int("sort_order").StorageKey("sortOrder").Default(0),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ContentPillar) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "social_set_id", "sort_order"),
	}
}

// WeeklyDigestConfig controls the 5-minute weekly proof-of-work review cycle (RFC 041).
type WeeklyDigestConfig struct{ ent.Schema }

func (WeeklyDigestConfig) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "weekly_digest_config"}}
}

func (WeeklyDigestConfig) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Immutable(),
		field.Bool("enabled").StorageKey("enabled").Default(false),
		field.Int("day_of_week").StorageKey("dayOfWeek").Default(0).Min(0).Max(6),
		field.String("local_time").StorageKey("localTime").Default("18:00"),
		field.String("time_zone").StorageKey("timeZone").Default("UTC"),
		field.Int("posts_per_week").StorageKey("postsPerWeek").Default(5).Min(1).Max(7),
		field.JSON("channels", []string{}).StorageKey("channels").Default([]string{}),
		field.Bool("include_github_prs").StorageKey("includeGithubPrs").Default(true),
		field.Bool("include_voice_notes").StorageKey("includeVoiceNotes").Default(true),
		field.Bool("include_releases").StorageKey("includeReleases").Default(true),
		field.Time("paused_until").StorageKey("pausedUntil").Optional().Nillable(),
		field.Time("last_run_at").StorageKey("lastRunAt").Optional().Nillable(),
		field.Time("next_run_at").StorageKey("nextRunAt").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (WeeklyDigestConfig) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "social_set_id").Unique(),
		index.Fields("enabled", "next_run_at"),
	}
}

// WeeklyDigestRun enforces exactly-once weekly generation per (org, set, isoYear, isoWeek).
type WeeklyDigestRun struct{ ent.Schema }

func (WeeklyDigestRun) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "weekly_digest_run"}}
}

func (WeeklyDigestRun) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Immutable(),
		field.Int("iso_year").StorageKey("isoYear").Immutable(),
		field.Int("iso_week").StorageKey("isoWeek").Immutable(),
		field.Enum("status").StorageKey("status").Values("RUNNING", "READY_FOR_REVIEW", "SKIPPED", "FAILED").Default("RUNNING"),
		field.Int("signal_count").StorageKey("signalCount").Default(0),
		field.JSON("draft_ids", []string{}).StorageKey("draftIds").Default([]string{}),
		field.JSON("pillar_breakdown", map[string]int{}).StorageKey("pillarBreakdown").Default(map[string]int{}),
		field.String("summary").StorageKey("summary").Default(""),
		field.String("error_message").StorageKey("errorMessage").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (WeeklyDigestRun) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "social_set_id", "iso_year", "iso_week").Unique(),
		index.Fields("organization_id", "social_set_id", "created_at"),
	}
}

// EngagementTopic defines one ICP pain-point keyword/topic watched by the compliant Engagement Radar.
type EngagementTopic struct{ ent.Schema }

func (EngagementTopic) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "engagement_topic"}}
}

func (EngagementTopic) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Optional().Nillable(),
		field.String("query").StorageKey("query"),
		field.JSON("sources", []string{}).StorageKey("sources").Default([]string{"hn", "bluesky", "reddit"}),
		field.Bool("active").StorageKey("active").Default(true),
		field.Time("last_polled_at").StorageKey("lastPolledAt").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (EngagementTopic) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "active"),
	}
}

// EngagementOpportunity stores one public conversation surfaced for human-only helpful engagement.
type EngagementOpportunity struct{ ent.Schema }

func (EngagementOpportunity) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "engagement_opportunity"}}
}

func (EngagementOpportunity) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Optional().Nillable(),
		field.String("topic_id").StorageKey("topicId").Optional().Nillable(),
		field.String("source").StorageKey("source"),
		field.String("external_id").StorageKey("externalId"),
		field.String("url").StorageKey("url"),
		field.String("author_handle").StorageKey("authorHandle").Default(""),
		field.String("title").StorageKey("title").Default(""),
		field.String("excerpt").StorageKey("excerpt").Default(""),
		field.Int("relevance_score").StorageKey("relevanceScore").Default(50),
		field.Enum("status").StorageKey("status").Values("NEW", "SAVED", "REPLIED", "DISMISSED").Default("NEW"),
		field.String("drafted_reply").StorageKey("draftedReply").Optional().Nillable(),
		field.Time("discovered_at").StorageKey("discoveredAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (EngagementOpportunity) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "source", "external_id").Unique(),
		index.Fields("organization_id", "status", "discovered_at"),
	}
}

// SocialInboxReply tracks incoming replies/comments on the workspace's own published posts.
type SocialInboxReply struct{ ent.Schema }

func (SocialInboxReply) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "social_inbox_reply"}}
}

func (SocialInboxReply) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Optional().Nillable(),
		field.String("scheduled_post_id").StorageKey("scheduledPostId").Optional().Nillable(),
		field.String("channel_connection_id").StorageKey("channelConnectionId"),
		field.String("platform").StorageKey("platform"),
		field.String("remote_comment_id").StorageKey("remoteCommentId"),
		field.String("parent_remote_post_id").StorageKey("parentRemotePostId").Default(""),
		field.String("author_handle").StorageKey("authorHandle").Default(""),
		field.String("author_name").StorageKey("authorName").Default(""),
		field.String("body").StorageKey("body"),
		field.String("remote_url").StorageKey("remoteUrl").Optional().Nillable(),
		field.Enum("status").StorageKey("status").Values("UNREAD", "REPLIED", "ARCHIVED").Default("UNREAD"),
		field.Time("replied_at").StorageKey("repliedAt").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (SocialInboxReply) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "platform", "remote_comment_id").Unique(),
		index.Fields("organization_id", "status", "created_at"),
	}
}

// CrossAccountQuote links a scheduled root announcement to a delayed quote post
// from another account/SocialSet in the same workspace (e.g., Founder quotes Brand).
type CrossAccountQuote struct{ ent.Schema }

func (CrossAccountQuote) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "cross_account_quote"}}
}

func (CrossAccountQuote) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		// A draft can collect quotes before its first scheduled post exists.
		field.String("root_scheduled_post_id").StorageKey("rootScheduledPostId").Optional(),
		field.String("root_draft_id").StorageKey("rootDraftId").Optional().Nillable(),
		field.String("root_channel_connection_id").StorageKey("rootChannelConnectionId").Optional().Nillable(),
		field.String("confirmed_by_user_id").StorageKey("confirmedByUserId").Optional().Nillable(),
		field.String("quote_social_set_id").StorageKey("quoteSocialSetId"),
		field.String("quote_channel_connection_id").StorageKey("quoteChannelConnectionId"),
		field.String("platform").StorageKey("platform"),
		field.String("caption").StorageKey("caption"),
		field.Int("delay_minutes").StorageKey("delayMinutes").Default(20).Min(1).Max(10_080),
		// Older workers publish PENDING without checking the confirming user.
		field.Enum("status").StorageKey("status").Values("WAITING", "SCHEDULED", "PUBLISHED", "CANCELLED", "FAILED").Default("WAITING"),
		field.String("child_scheduled_post_id").StorageKey("childScheduledPostId").Optional().Nillable(),
		field.String("failure_message").StorageKey("failureMessage").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (CrossAccountQuote) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "root_scheduled_post_id"),
		index.Fields("organization_id", "root_draft_id", "root_channel_connection_id").StorageKey("crossaccountquote_draft_destination"),
		index.Fields("status", "created_at"),
	}
}

// ShortLink is a workspace-scoped tracked redirect link connecting posts to clicks.
type ShortLink struct{ ent.Schema }

func (ShortLink) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "short_link"}}
}

func (ShortLink) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("code").StorageKey("code").Immutable(),
		field.String("destination_url").StorageKey("destinationUrl"),
		field.String("draft_id").StorageKey("draftId").Optional().Nillable(),
		field.String("scheduled_post_id").StorageKey("scheduledPostId").Optional().Nillable(),
		field.String("platform").StorageKey("platform").Optional().Nillable(),
		field.String("utm_source").StorageKey("utmSource").Optional().Nillable(),
		field.String("utm_medium").StorageKey("utmMedium").Optional().Nillable(),
		field.String("utm_campaign").StorageKey("utmCampaign").Optional().Nillable(),
		field.Int("click_count").StorageKey("clickCount").Default(0),
		field.Time("last_clicked_at").StorageKey("lastClickedAt").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
	}
}

func (ShortLink) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("code").Unique(),
		index.Fields("organization_id", "created_at"),
		index.Fields("organization_id", "draft_id"),
	}
}

// AttributionEvent records a signup/conversion signal from UTMs, short links,
// or the embeddable "Where did you hear about us?" widget.
type AttributionEvent struct{ ent.Schema }

func (AttributionEvent) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "attribution_event"}}
}

func (AttributionEvent) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("source").StorageKey("source"),
		field.String("utm_source").StorageKey("utmSource").Optional().Nillable(),
		field.String("utm_medium").StorageKey("utmMedium").Optional().Nillable(),
		field.String("utm_campaign").StorageKey("utmCampaign").Optional().Nillable(),
		field.String("short_link_code").StorageKey("shortLinkCode").Optional().Nillable(),
		field.String("detail").StorageKey("detail").Optional().Nillable(),
		field.String("external_user_ref").StorageKey("externalUserRef").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
	}
}

func (AttributionEvent) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "created_at"),
		index.Fields("organization_id", "source", "created_at"),
	}
}

// GrowthInsight is one evidence-backed recommendation inside a Weekly Growth Brief (RFC 040).
type GrowthInsight struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Evidence      string `json:"evidence"`
	SuggestedRule string `json:"suggestedRule,omitempty"`
	Applied       bool   `json:"applied"`
}

// GrowthBrief stores an inspectable weekly performance synthesis for one SocialSet (RFC 040).
type GrowthBrief struct{ ent.Schema }

func (GrowthBrief) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "growth_brief"}}
}

func (GrowthBrief) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Immutable(),
		field.Time("period_start").StorageKey("periodStart").Immutable(),
		field.Time("period_end").StorageKey("periodEnd").Immutable(),
		field.Int("posts_analyzed").StorageKey("postsAnalyzed").Default(0),
		field.Float("total_engagements").StorageKey("totalEngagements").Default(0),
		field.Int("total_clicks").StorageKey("totalClicks").Default(0),
		field.Int("attributed_signups").StorageKey("attributedSignups").Default(0),
		field.String("top_format").StorageKey("topFormat").Default(""),
		field.String("top_pillar").StorageKey("topPillar").Default(""),
		field.JSON("insights", []GrowthInsight{}).StorageKey("insights").Default([]GrowthInsight{}),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
	}
}

func (GrowthBrief) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "social_set_id", "created_at"),
	}
}

// SwipeItem is a saved inspiration snippet, hook, or bookmarked post (e.g. from Browser Clipper).
type SwipeItem struct{ ent.Schema }

func (SwipeItem) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "swipe_item"}}
}

func (SwipeItem) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Optional().Nillable(),
		field.String("title").StorageKey("title").Default(""),
		field.String("body").StorageKey("body"),
		field.String("source_url").StorageKey("sourceUrl").Optional().Nillable(),
		field.String("source_platform").StorageKey("sourcePlatform").Optional().Nillable(),
		field.String("author_handle").StorageKey("authorHandle").Optional().Nillable(),
		field.JSON("tags", []string{}).StorageKey("tags").Default([]string{}),
		field.String("created_by_user_id").StorageKey("createdByUserId").Optional().Nillable().Immutable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
	}
}

func (SwipeItem) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "created_at"),
	}
}
