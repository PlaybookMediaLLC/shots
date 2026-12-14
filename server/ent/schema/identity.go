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

// These identity models project the existing Better Auth rows while the web
// sign-in implementation is moved behind the backend. The backend independently
// checks the session and membership for every publishing API request.
type User struct{ ent.Schema }

func (User) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "user"}}
}
func (User) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("name").StorageKey("name"),
		field.String("email").StorageKey("email"),
		field.String("image").StorageKey("image").Optional().Nillable(),
		field.Bool("email_verified").StorageKey("emailVerified").Default(false),
		field.Bool("two_factor_enabled").StorageKey("twoFactorEnabled").Optional().Nillable(),
		field.Bool("banned").StorageKey("banned").Optional().Nillable(),
		field.Time("ban_expires").StorageKey("banExpires").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}
func (User) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("memberships", Member.Type),
		edge.To("sessions", Session.Type),
		edge.To("sent_invitations", Invitation.Type),
	}
}
func (User) Indexes() []ent.Index { return []ent.Index{index.Fields("email").Unique()} }

type Session struct{ ent.Schema }

func (Session) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "session"}}
}
func (Session) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("user_id").StorageKey("userId").Immutable(),
		field.String("token").StorageKey("token").Sensitive(),
		field.Time("expires_at").StorageKey("expiresAt"),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.String("active_organization_id").StorageKey("activeOrganizationId").Optional().Nillable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}
func (Session) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("user", User.Type).Ref("sessions").Field("user_id").Unique().Required().Immutable(),
		edge.From("active_organization", Organization.Type).Ref("sessions").Field("active_organization_id").Unique(),
	}
}
func (Session) Indexes() []ent.Index {
	return []ent.Index{index.Fields("user_id"), index.Fields("token").Unique()}
}

type Organization struct{ ent.Schema }

func (Organization) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "organization"}}
}
func (Organization) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("name").StorageKey("name"),
		field.String("slug").StorageKey("slug"),
		field.String("logo").StorageKey("logo").Optional().Nillable(),
		field.String("metadata").StorageKey("metadata").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
	}
}
func (Organization) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("members", Member.Type),
		edge.To("sessions", Session.Type),
		edge.To("invitations", Invitation.Type),
	}
}
func (Organization) Indexes() []ent.Index { return []ent.Index{index.Fields("slug").Unique()} }

type Member struct{ ent.Schema }

func (Member) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "member"}}
}
func (Member) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("user_id").StorageKey("userId").Immutable(),
		field.String("role").StorageKey("role").Default("member"),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
	}
}
func (Member) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("organization", Organization.Type).Ref("members").Field("organization_id").Unique().Required().Immutable(),
		edge.From("user", User.Type).Ref("memberships").Field("user_id").Unique().Required().Immutable(),
	}
}
func (Member) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "user_id").Unique(),
		index.Fields("user_id"),
	}
}

type Invitation struct{ ent.Schema }

func (Invitation) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "invitation"}}
}
func (Invitation) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("email").StorageKey("email"),
		field.String("role").StorageKey("role").Optional().Nillable(),
		field.String("status").StorageKey("status").Default("pending"),
		field.Time("expires_at").StorageKey("expiresAt"),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.String("inviter_id").StorageKey("inviterId").Immutable(),
	}
}
func (Invitation) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("organization", Organization.Type).Ref("invitations").Field("organization_id").Unique().Required().Immutable(),
		edge.From("inviter", User.Type).Ref("sent_invitations").Field("inviter_id").Unique().Required().Immutable(),
	}
}
func (Invitation) Indexes() []ent.Index {
	return []ent.Index{index.Fields("email"), index.Fields("organization_id", "status", "created_at")}
}

type WorkspaceSettings struct{ ent.Schema }

func (WorkspaceSettings) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "workspace_settings"}}
}
func (WorkspaceSettings) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("organizationId").Immutable(),
		field.String("description").StorageKey("description").Optional().Nillable(),
		field.String("locale").StorageKey("locale").Default("en"),
		field.String("time_zone").StorageKey("timeZone").Default("UTC"),
		field.String("default_publish_time").StorageKey("defaultPublishTime").Default("09:00"),
		// The workspace AI agent kill switch (docs/rfcs/027-ai-sdk-marketing-tools.md).
		field.Bool("ai_agent_enabled").StorageKey("aiAgentEnabled").Default(true),
		// Per-surface model tier and reasoning effort defaults for Shots AI.
		field.JSON("ai_model_defaults", map[string]any{}).StorageKey("aiModelDefaults").Optional(),
		// Workspace-wide standing AI instructions layered alongside brand voice.
		field.Text("ai_instructions").StorageKey("aiInstructions").Optional().Nillable(),
		// AES-256-GCM sealed OpenRouter BYOK API key enabling Balanced/Deep model tiers.
		field.Text("ai_provider_key_encrypted").StorageKey("aiProviderKeyEncrypted").Optional().Nillable().Sensitive(),
		// Masked display hint for the saved BYOK key (e.g. "sk-or-…a9f2").
		field.String("ai_provider_key_hint").StorageKey("aiProviderKeyHint").Optional().Nillable().Annotations(entmeta.ExemptSensitive("masked display hint (e.g. sk-or-...a9f2), not raw key material")),
		// Manual release qualification is enabled explicitly for a workspace.
		field.Bool("release_readiness_enabled").StorageKey("releaseReadinessEnabled").Default(false),
		// Optional weekly post target (1..1000) for workspace publishing goals.
		field.Int("weekly_posting_goal").StorageKey("weeklyPostingGoal").Optional().Nillable(),
		// When true, new posts normalize/transcode videos server-side; when false, originals pass through untouched.
		field.Bool("process_videos_on_server").StorageKey("processVideosOnServer").Default(true),
		// Experiments an owner or admin turned off for everyone (RFC 024).
		field.JSON("disabled_experiments", []string{}).StorageKey("disabledExperiments").Default([]string{}),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}
