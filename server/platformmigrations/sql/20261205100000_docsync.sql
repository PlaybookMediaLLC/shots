-- Two-way Notion & Google Drive/Docs sync for Dante for Creators.
-- Per-user ownership scoped strictly to (organization_id, owner_user_id) joined to live member.

INSERT INTO "oauthClient" (
  "id", "clientId", "name", "redirectUris", "scopes", "grantTypes", "responseTypes",
  "tokenEndpointAuthMethod", "public", "requirePKCE", "skipConsent", "disabled"
) VALUES (
  'platform-dante-creator-studio',
  'dante-creator-studio',
  'Dante for Creators',
  '["dante://auth/callback","dante-dev://auth/callback","http://127.0.0.1/auth/callback"]',
  '["openid","profile","email","offline_access","docsync"]',
  '["authorization_code","refresh_token"]',
  '["code"]',
  'none',
  true,
  true,
  true,
  false
) ON CONFLICT ("clientId") DO NOTHING;

CREATE SEQUENCE IF NOT EXISTS "doc_sync_revision_seq" AS bigint START WITH 1 INCREMENT BY 1;

CREATE TABLE IF NOT EXISTS "doc_source_connection" (
  "id" text PRIMARY KEY,
  "organization_id" text NOT NULL REFERENCES "organization"("id"),
  "owner_user_id" text NOT NULL REFERENCES "user"("id"),
  -- SET NULL on member removal so DELETE FROM member is never blocked while
  -- queries joining member immediately lose access and docsync-cleanup revokes
  -- external tokens, stops Drive watches, purges R2 blobs, and hard-deletes rows.
  "member_id" text REFERENCES "member"("id") ON DELETE SET NULL,
  "provider" text NOT NULL CHECK ("provider" IN ('NOTION', 'GOOGLE_DRIVE')),
  "external_account_id" text NOT NULL,
  "external_email_or_workspace" text NOT NULL DEFAULT '',
  "display_name" text NOT NULL DEFAULT '',
  "encrypted_credentials" text NOT NULL,
  "credential_generation" integer NOT NULL DEFAULT 1 CHECK ("credential_generation" > 0),
  "scopes" jsonb NOT NULL DEFAULT '[]'::jsonb,
  "token_expires_at" timestamptz,
  "health" text NOT NULL DEFAULT 'CONNECTED' CHECK ("health" IN ('CONNECTED', 'NEEDS_RECONNECT', 'ERROR')),
  "last_error_code" text,
  "drive_start_page_token" text,
  "drive_watch_channel_id" text,
  "drive_watch_resource_id" text,
  "drive_watch_token_hmac" text,
  "drive_watch_expires_at" timestamptz,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "updated_at" timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS "doc_source_connection_org_owner_provider_account_uidx"
  ON "doc_source_connection" ("organization_id", "owner_user_id", "provider", "external_account_id");
CREATE INDEX IF NOT EXISTS "doc_source_connection_org_owner_idx"
  ON "doc_source_connection" ("organization_id", "owner_user_id");
CREATE INDEX IF NOT EXISTS "doc_source_connection_member_id_idx"
  ON "doc_source_connection" ("member_id")
  WHERE "member_id" IS NOT NULL;
CREATE INDEX IF NOT EXISTS "doc_source_connection_provider_account_prefix_idx"
  ON "doc_source_connection" ("provider", "external_account_id" text_pattern_ops);
CREATE UNIQUE INDEX IF NOT EXISTS "doc_source_connection_drive_watch_channel_uidx"
  ON "doc_source_connection" ("drive_watch_channel_id")
  WHERE "drive_watch_channel_id" IS NOT NULL;
CREATE INDEX IF NOT EXISTS "doc_source_connection_drive_watch_expires_idx"
  ON "doc_source_connection" ("drive_watch_expires_at")
  WHERE "provider" = 'GOOGLE_DRIVE' AND "health" = 'CONNECTED';
CREATE INDEX IF NOT EXISTS "doc_source_connection_member_orphaned_idx"
  ON "doc_source_connection" ("id")
  WHERE "member_id" IS NULL;

CREATE TABLE IF NOT EXISTS "doc_sync_binding" (
  "id" text PRIMARY KEY,
  "organization_id" text NOT NULL REFERENCES "organization"("id"),
  "owner_user_id" text NOT NULL REFERENCES "user"("id"),
  "connection_id" text NOT NULL REFERENCES "doc_source_connection"("id") ON DELETE CASCADE,
  "provider" text NOT NULL CHECK ("provider" IN ('NOTION', 'GOOGLE_DRIVE')),
  "external_container_id" text NOT NULL,
  "container_kind" text NOT NULL CHECK ("container_kind" IN (
    'GDRIVE_FOLDER',
    'GDRIVE_SHARED_DRIVE',
    'GDRIVE_FILE',
    'NOTION_DATABASE',
    'NOTION_PAGE'
  )),
  "display_name" text NOT NULL DEFAULT '',
  "dante_folder_id" text NOT NULL,
  "include_subfolders" boolean NOT NULL DEFAULT true,
  "subfolder_strategy" text NOT NULL DEFAULT 'SEPARATE_FOLDERS' CHECK ("subfolder_strategy" IN ('FLATTEN_WITH_PREFIX', 'SEPARATE_FOLDERS')),
  "write_back_enabled" boolean NOT NULL DEFAULT true,
  "default_drive_new_doc_format" text NOT NULL DEFAULT 'MARKDOWN' CHECK ("default_drive_new_doc_format" IN ('MARKDOWN', 'GOOGLE_DOC')),
  "status" text NOT NULL DEFAULT 'ACTIVE' CHECK ("status" IN ('ACTIVE', 'PAUSED', 'ERROR')),
  "last_synced_at" timestamptz,
  "last_error_code" text,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "updated_at" timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS "doc_sync_binding_org_owner_conn_container_uidx"
  ON "doc_sync_binding" ("organization_id", "owner_user_id", "connection_id", "external_container_id");
CREATE INDEX IF NOT EXISTS "doc_sync_binding_org_owner_idx"
  ON "doc_sync_binding" ("organization_id", "owner_user_id");
CREATE INDEX IF NOT EXISTS "doc_sync_binding_connection_id_idx"
  ON "doc_sync_binding" ("connection_id");
CREATE INDEX IF NOT EXISTS "doc_sync_binding_provider_container_idx"
  ON "doc_sync_binding" ("provider", "external_container_id")
  WHERE "status" IN ('ACTIVE', 'ERROR');
CREATE INDEX IF NOT EXISTS "doc_sync_binding_active_reconcile_idx"
  ON "doc_sync_binding" ("last_synced_at" ASC NULLS FIRST)
  WHERE "status" IN ('ACTIVE', 'ERROR');

CREATE TABLE IF NOT EXISTS "doc_sync_item" (
  "id" text PRIMARY KEY,
  "organization_id" text NOT NULL REFERENCES "organization"("id"),
  "owner_user_id" text NOT NULL REFERENCES "user"("id"),
  "binding_id" text NOT NULL REFERENCES "doc_sync_binding"("id") ON DELETE CASCADE,
  "connection_id" text NOT NULL REFERENCES "doc_source_connection"("id") ON DELETE CASCADE,
  "provider" text NOT NULL CHECK ("provider" IN ('NOTION', 'GOOGLE_DRIVE')),
  "external_item_id" text NOT NULL,
  "external_parent_id" text,
  "external_url" text,
  "mime_type" text NOT NULL DEFAULT 'text/markdown',
  "writable" boolean NOT NULL DEFAULT true,
  "read_only_reason" text,
  "dante_script_id" text NOT NULL,
  "dante_folder_id" text NOT NULL,
  "subfolder_name" text NOT NULL DEFAULT '',
  "title" text NOT NULL DEFAULT '',
  "base_markdown" text NOT NULL DEFAULT '',
  "base_object_key" text,
  "base_sha256" text NOT NULL DEFAULT '',
  "base_remote_version" text NOT NULL DEFAULT '',
  "remote_markdown" text NOT NULL DEFAULT '',
  "remote_object_key" text,
  "remote_sha256" text NOT NULL DEFAULT '',
  "remote_version" text NOT NULL DEFAULT '',
  "remote_updated_at" timestamptz,
  "last_pushed_sha256" text,
  "last_pushed_remote_version" text,
  "sync_state" text NOT NULL DEFAULT 'SYNCED' CHECK ("sync_state" IN ('SYNCED', 'CONFLICT', 'READ_ONLY', 'REMOTE_DELETED', 'ERROR')),
  "revision" bigint NOT NULL DEFAULT nextval('doc_sync_revision_seq'),
  "deleted_at" timestamptz,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "updated_at" timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS "doc_sync_item_binding_external_uidx"
  ON "doc_sync_item" ("binding_id", "external_item_id");
CREATE INDEX IF NOT EXISTS "doc_sync_item_org_owner_revision_idx"
  ON "doc_sync_item" ("organization_id", "owner_user_id", "revision");
CREATE INDEX IF NOT EXISTS "doc_sync_item_connection_external_idx"
  ON "doc_sync_item" ("connection_id", "external_item_id");
CREATE INDEX IF NOT EXISTS "doc_sync_item_provider_external_idx"
  ON "doc_sync_item" ("provider", "external_item_id");

CREATE TABLE IF NOT EXISTS "doc_sync_conflict" (
  "id" text PRIMARY KEY,
  "organization_id" text NOT NULL REFERENCES "organization"("id"),
  "owner_user_id" text NOT NULL REFERENCES "user"("id"),
  "item_id" text NOT NULL REFERENCES "doc_sync_item"("id") ON DELETE CASCADE,
  "base_markdown" text NOT NULL DEFAULT '',
  "base_object_key" text,
  "base_sha256" text NOT NULL DEFAULT '',
  "local_markdown" text NOT NULL DEFAULT '',
  "local_object_key" text,
  "local_sha256" text NOT NULL DEFAULT '',
  "remote_markdown" text NOT NULL DEFAULT '',
  "remote_object_key" text,
  "remote_sha256" text NOT NULL DEFAULT '',
  "remote_version" text NOT NULL DEFAULT '',
  "remote_updated_at" timestamptz,
  "auto_merge_available" boolean NOT NULL DEFAULT false,
  "auto_merged_markdown" text,
  "auto_merged_object_key" text,
  "detected_at" timestamptz NOT NULL DEFAULT now(),
  "resolved_at" timestamptz,
  "resolution_strategy" text CHECK ("resolution_strategy" IS NULL OR "resolution_strategy" IN ('keep_local', 'keep_remote', 'apply_merged', 'remote_deleted'))
);

CREATE INDEX IF NOT EXISTS "doc_sync_conflict_item_id_idx"
  ON "doc_sync_conflict" ("item_id");
CREATE UNIQUE INDEX IF NOT EXISTS "doc_sync_conflict_item_open_uidx"
  ON "doc_sync_conflict" ("item_id")
  WHERE "resolved_at" IS NULL;
CREATE INDEX IF NOT EXISTS "doc_sync_conflict_org_owner_open_idx"
  ON "doc_sync_conflict" ("organization_id", "owner_user_id")
  WHERE "resolved_at" IS NULL;

CREATE TABLE IF NOT EXISTS "doc_sync_idempotency" (
  "id" text PRIMARY KEY,
  "organization_id" text NOT NULL REFERENCES "organization"("id"),
  "owner_user_id" text NOT NULL REFERENCES "user"("id"),
  "idempotency_key" text NOT NULL,
  "operation" text NOT NULL,
  "target_id" text NOT NULL,
  "request_sha256" text NOT NULL,
  "status_code" integer NOT NULL,
  "response_json" text NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "created_at" timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS "doc_sync_idempotency_org_owner_key_uidx"
  ON "doc_sync_idempotency" ("organization_id", "owner_user_id", "idempotency_key");
CREATE INDEX IF NOT EXISTS "doc_sync_idempotency_expires_at_idx"
  ON "doc_sync_idempotency" ("expires_at");
