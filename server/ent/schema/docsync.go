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

// DocSourceConnection stores one user's private Notion or Google Drive OAuth
// connection within an organization. Every access is strictly scoped to
// (organization_id, owner_user_id) joined to a live member row.
type DocSourceConnection struct{ ent.Schema }

func (DocSourceConnection) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "doc_source_connection"}}
}

func (DocSourceConnection) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("organization_id").Immutable(),
		field.String("owner_user_id").Immutable(),
		field.String("member_id").Optional().Nillable(),
		field.Enum("provider").Values("NOTION", "GOOGLE_DRIVE").Immutable(),
		field.String("external_account_id").Immutable(),
		field.String("external_email_or_workspace").Default(""),
		field.String("display_name").Default(""),
		field.Text("encrypted_credentials").Sensitive(),
		field.Int("credential_generation").Default(1).Positive(),
		field.JSON("scopes", []string{}).Default([]string{}),
		field.Time("token_expires_at").Optional().Nillable(),
		field.Enum("health").Values("CONNECTED", "NEEDS_RECONNECT", "ERROR").Default("CONNECTED"),
		field.String("last_error_code").Optional().Nillable(),
		field.String("drive_start_page_token").Optional().Nillable().Annotations(entmeta.ExemptSensitive("Google Drive change-feed pagination cursor, not a credential")),
		field.String("drive_watch_channel_id").Optional().Nillable(),
		field.String("drive_watch_resource_id").Optional().Nillable(),
		field.String("drive_watch_token_hmac").Optional().Nillable().Sensitive(),
		field.Time("drive_watch_expires_at").Optional().Nillable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (DocSourceConnection) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("bindings", DocSyncBinding.Type),
		edge.To("items", DocSyncItem.Type),
	}
}

func (DocSourceConnection) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "owner_user_id", "provider", "external_account_id").Unique(),
		index.Fields("organization_id", "owner_user_id"),
		index.Fields("member_id"),
		index.Fields("provider", "external_account_id"),
		index.Fields("drive_watch_channel_id"),
	}
}

// DocSyncBinding binds one Notion database/page or Google Drive folder/Shared
// Drive/file to a canonical Dante folder UUID for one user.
type DocSyncBinding struct{ ent.Schema }

func (DocSyncBinding) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "doc_sync_binding"}}
}

func (DocSyncBinding) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("organization_id").Immutable(),
		field.String("owner_user_id").Immutable(),
		field.String("connection_id").Immutable(),
		field.Enum("provider").Values("NOTION", "GOOGLE_DRIVE").Immutable(),
		field.String("external_container_id").Immutable(),
		field.Enum("container_kind").Values(
			"GDRIVE_FOLDER",
			"GDRIVE_SHARED_DRIVE",
			"GDRIVE_FILE",
			"NOTION_DATABASE",
			"NOTION_PAGE",
		).Immutable(),
		field.String("display_name").Default(""),
		field.String("dante_folder_id").Immutable(),
		field.Bool("include_subfolders").Default(true),
		field.Enum("subfolder_strategy").Values("FLATTEN_WITH_PREFIX", "SEPARATE_FOLDERS").Default("SEPARATE_FOLDERS"),
		field.Bool("write_back_enabled").Default(true),
		field.Enum("default_drive_new_doc_format").Values("MARKDOWN", "GOOGLE_DOC").Default("MARKDOWN"),
		field.Enum("status").Values("ACTIVE", "PAUSED", "ERROR").Default("ACTIVE"),
		field.Time("last_synced_at").Optional().Nillable(),
		field.String("last_error_code").Optional().Nillable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (DocSyncBinding) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("connection", DocSourceConnection.Type).Ref("bindings").Field("connection_id").Unique().Required().Immutable(),
		edge.To("items", DocSyncItem.Type),
	}
}

func (DocSyncBinding) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "owner_user_id", "connection_id", "external_container_id").Unique(),
		index.Fields("organization_id", "owner_user_id"),
		index.Fields("connection_id"),
		index.Fields("provider", "external_container_id"),
	}
}

// DocSyncItem tracks a single synchronized document and its 3-way BASE/REMOTE
// snapshots, echo-suppression hashes, and monotonic delta revision.
type DocSyncItem struct{ ent.Schema }

func (DocSyncItem) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "doc_sync_item"}}
}

func (DocSyncItem) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("organization_id").Immutable(),
		field.String("owner_user_id").Immutable(),
		field.String("binding_id").Immutable(),
		field.String("connection_id").Immutable(),
		field.Enum("provider").Values("NOTION", "GOOGLE_DRIVE").Immutable(),
		field.String("external_item_id").Immutable(),
		field.String("external_parent_id").Optional().Nillable(),
		field.String("external_url").Optional().Nillable(),
		field.String("mime_type").Default("text/markdown"),
		field.Bool("writable").Default(true),
		field.String("read_only_reason").Optional().Nillable(),
		field.String("dante_script_id").Immutable(),
		field.String("dante_folder_id"),
		field.String("subfolder_name").Default(""),
		field.String("title").Default(""),
		field.Text("base_markdown").Default(""),
		field.String("base_object_key").Optional().Nillable(),
		field.String("base_sha256").Default(""),
		field.String("base_remote_version").Default(""),
		field.Text("remote_markdown").Default(""),
		field.String("remote_object_key").Optional().Nillable(),
		field.String("remote_sha256").Default(""),
		field.String("remote_version").Default(""),
		field.Time("remote_updated_at").Optional().Nillable(),
		field.String("last_pushed_sha256").Optional().Nillable(),
		field.String("last_pushed_remote_version").Optional().Nillable(),
		field.Enum("sync_state").Values("SYNCED", "CONFLICT", "READ_ONLY", "REMOTE_DELETED", "ERROR").Default("SYNCED"),
		field.Int64("revision").Default(0),
		field.Time("deleted_at").Optional().Nillable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (DocSyncItem) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("binding", DocSyncBinding.Type).Ref("items").Field("binding_id").Unique().Required().Immutable(),
		edge.From("connection", DocSourceConnection.Type).Ref("items").Field("connection_id").Unique().Required().Immutable(),
		edge.To("conflicts", DocSyncConflict.Type),
	}
}

func (DocSyncItem) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("binding_id", "external_item_id").Unique(),
		index.Fields("organization_id", "owner_user_id", "revision"),
		index.Fields("connection_id", "external_item_id"),
		index.Fields("provider", "external_item_id"),
	}
}

// DocSyncConflict persists an open or resolved 3-way conflict snapshot for a
// synced document, including an optional server-computed diff3 merge preview.
type DocSyncConflict struct{ ent.Schema }

func (DocSyncConflict) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "doc_sync_conflict"}}
}

func (DocSyncConflict) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("organization_id").Immutable(),
		field.String("owner_user_id").Immutable(),
		field.String("item_id").Immutable(),
		field.Text("base_markdown").Default(""),
		field.String("base_object_key").Optional().Nillable(),
		field.String("base_sha256").Default(""),
		field.Text("local_markdown").Default(""),
		field.String("local_object_key").Optional().Nillable(),
		field.String("local_sha256").Default(""),
		field.Text("remote_markdown").Default(""),
		field.String("remote_object_key").Optional().Nillable(),
		field.String("remote_sha256").Default(""),
		field.String("remote_version").Default(""),
		field.Time("remote_updated_at").Optional().Nillable(),
		field.Bool("auto_merge_available").Default(false),
		field.Text("auto_merged_markdown").Optional().Nillable(),
		field.String("auto_merged_object_key").Optional().Nillable(),
		field.Time("detected_at").Default(time.Now).Immutable(),
		field.Time("resolved_at").Optional().Nillable(),
		field.String("resolution_strategy").Optional().Nillable(),
	}
}

func (DocSyncConflict) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("item", DocSyncItem.Type).Ref("conflicts").Field("item_id").Unique().Required().Immutable(),
	}
}

func (DocSyncConflict) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("item_id"),
		index.Fields("organization_id", "owner_user_id"),
	}
}

// DocSyncIdempotency records completed write-back and create requests keyed by
// (organization_id, owner_user_id, idempotency_key) so client retries never
// duplicate remote writes or trigger false 409 conflicts.
type DocSyncIdempotency struct{ ent.Schema }

func (DocSyncIdempotency) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "doc_sync_idempotency"}}
}

func (DocSyncIdempotency) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("organization_id").Immutable(),
		field.String("owner_user_id").Immutable(),
		field.String("idempotency_key").Immutable(),
		field.String("operation").Immutable(),
		field.String("target_id").Immutable(),
		field.String("request_sha256").Immutable(),
		field.Int("status_code"),
		field.Text("response_json"),
		field.Time("expires_at"),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (DocSyncIdempotency) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "owner_user_id", "idempotency_key").Unique(),
		index.Fields("expires_at"),
	}
}
