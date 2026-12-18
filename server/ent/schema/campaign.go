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
)

// Campaign is the canonical product campaign in the shared public schema.
type Campaign struct{ ent.Schema }

func (Campaign) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "campaign"},
		entgql.RelayConnection(),
		entgql.QueryField("campaigns"),
	}
}

func (Campaign) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.TenantMixin{},
	}
}

func (Campaign) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("name").StorageKey("name"),
		field.String("objective").StorageKey("objective"),
		field.String("audience").StorageKey("audience").Optional().Nillable(),
		field.String("feature").StorageKey("feature").Optional().Nillable(),
		field.String("messaging").StorageKey("messaging").Optional().Nillable(),
		field.Enum("status").StorageKey("status").Values("DRAFT", "READY_FOR_REVIEW", "APPROVED", "ARCHIVED").Default("DRAFT"),
		field.String("release_id").StorageKey("releaseId").Optional().Nillable(),
		field.String("product_surface_id").StorageKey("productSurfaceId").Optional().Nillable(),
		field.String("created_by_user_id").StorageKey("createdByUserId").Optional().Nillable(),
		// The caller's Idempotency-Key: a retried create returns this campaign.
		field.String("idempotency_key").StorageKey("idempotencyKey").Optional().Nillable().Immutable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable().Annotations(entgql.OrderField("CREATED_AT")),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Campaign) Edges() []ent.Edge {
	return []ent.Edge{
		// Allow a release selection without adding filters, mutation inputs or the reverse edge.
		edge.From("release", Release.Type).Ref("campaigns").Field("release_id").Unique().Annotations(entgql.Skip(^entgql.SkipType)),
		edge.From("product_surface", ProductSurface.Type).Ref("campaigns").Field("product_surface_id").Unique(),
		edge.To("angles", ContentAngle.Type),
		edge.To("posts", CampaignPost.Type),
		edge.To("assets", CampaignAsset.Type),
		edge.To("content_drafts", ContentDraft.Type),
	}
}

func (Campaign) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "idempotency_key").Unique(),
		index.Fields("organization_id", "created_at"),
		index.Fields("organization_id", "release_id"),
		index.Fields("organization_id", "product_surface_id"),
	}
}

type ContentAngle struct{ ent.Schema }

func (ContentAngle) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "content_angle"}}
}

func (ContentAngle) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("campaign_id").StorageKey("campaignId").Immutable(),
		field.String("title").StorageKey("title"),
		field.String("hook").StorageKey("hook"),
		field.Int("position").StorageKey("position"),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ContentAngle) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("campaign", Campaign.Type).Ref("angles").Field("campaign_id").Unique().Required().Immutable(),
		edge.To("posts", CampaignPost.Type),
	}
}

func (ContentAngle) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("campaign_id", "position").Unique(),
		index.Fields("organization_id", "created_at"),
	}
}

type CampaignAsset struct{ ent.Schema }

func (CampaignAsset) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "campaign_asset"}}
}

func (CampaignAsset) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("campaign_id").StorageKey("campaignId").Immutable(),
		field.String("asset_id").StorageKey("assetId").Immutable(),
		field.String("kind").StorageKey("kind"),
		field.String("caption").StorageKey("caption").Optional().Nillable(),
		field.String("plan_asset_key").StorageKey("planAssetKey").Optional().Nillable(),
		field.String("variant_label").StorageKey("variantLabel").Optional().Nillable(),
		field.Int("plan_version").StorageKey("planVersion").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
	}
}

func (CampaignAsset) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("campaign", Campaign.Type).Ref("assets").Field("campaign_id").Unique().Required().Immutable(),
		edge.From("asset", Asset.Type).Ref("campaign_assets").Field("asset_id").Unique().Required().Immutable(),
	}
}

func (CampaignAsset) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("campaign_id", "asset_id").Unique(),
		index.Fields("organization_id", "campaign_id", "created_at"),
	}
}
