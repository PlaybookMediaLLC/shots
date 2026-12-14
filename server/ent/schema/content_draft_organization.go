package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema/entmeta"
)

// ContentDraftTag labels drafts within one social set (RFC 025).
type ContentDraftTag struct{ ent.Schema }

func (ContentDraftTag) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "content_draft_tag"},
		entmeta.TenantIndexExempt("child tag rows are indexed by (socialSetId, createdAt) under a tenant-owned social set"),
	}
}

func (ContentDraftTag) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Immutable(),
		field.String("name").StorageKey("name"),
		field.String("color").StorageKey("color").Default("gray"),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
	}
}

func (ContentDraftTag) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("social_set", SocialSet.Type).Ref("draft_tags").Field("social_set_id").Unique().Required().Immutable(),
	}
}

func (ContentDraftTag) Indexes() []ent.Index {
	return []ent.Index{index.Fields("social_set_id", "created_at")}
}

// ContentDraftFinisher is a reusable closing post for a thread (RFC 025). With
// QuoteFirstPost, publishing quotes the thread's first post once it is live.
type ContentDraftFinisher struct{ ent.Schema }

func (ContentDraftFinisher) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "content_draft_finisher"},
		entmeta.TenantIndexExempt("child finisher rows are indexed by (socialSetId, createdAt) under a tenant-owned social set"),
	}
}

func (ContentDraftFinisher) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("social_set_id").StorageKey("socialSetId").Immutable(),
		field.String("name").StorageKey("name"),
		field.String("text").StorageKey("text"),
		field.Bool("quote_first_post").StorageKey("quoteFirstPost").Default(false),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ContentDraftFinisher) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("social_set", SocialSet.Type).Ref("draft_finishers").Field("social_set_id").Unique().Required().Immutable(),
	}
}

func (ContentDraftFinisher) Indexes() []ent.Index {
	return []ent.Index{index.Fields("social_set_id", "created_at")}
}
