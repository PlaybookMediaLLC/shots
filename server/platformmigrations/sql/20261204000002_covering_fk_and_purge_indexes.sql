-- +migrate no-transaction
-- atlas:txmode none
-- Covering index-only scans, keyset list indexes, missing foreign-key and
-- workspace-purge indexes, and duplicate index cleanup.

-- Index-only SUM(bytes) for workspace storage quota checks (status <> 'DELETED')
-- and filtered asset keyset pagination.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "asset_org_uploaded_bytes_idx"
  ON "asset" ("organizationId") INCLUDE ("bytes")
  WHERE "status" <> 'DELETED';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "asset_org_status_createdAt_id_idx"
  ON "asset" ("organizationId", "status", "createdAt" DESC, "id" DESC);

-- Keyset pagination indexes matching hot list ORDER BY clauses.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "content_draft_org_unpinned_updatedAt_id_idx"
  ON "content_draft" ("organizationId", "updatedAt" DESC, "id" DESC)
  WHERE "pinnedAt" IS NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "project_org_updatedAt_id_idx"
  ON "project" ("organizationId", "updatedAt" DESC, "id" DESC);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_creative_set_org_archived_updatedAt_id_idx"
  ON "platform_creative_set" ("organizationId", "archived", "updatedAt" DESC, "id" DESC);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "campaign_org_updatedAt_id_idx"
  ON "campaign" ("organizationId", "updatedAt" DESC, "id" DESC);

-- FIFO workspace credit grant consumption (only positive remaining balances).
CREATE INDEX CONCURRENTLY IF NOT EXISTS "workspace_credit_grant_active_fifo_idx"
  ON "workspace_credit_grant" ("organizationId", "createdAt", "id")
  WHERE "remaining" > 0;

-- Scheduled post stalled-processing sweep, remotePostId reconciliation, and per-channel analytics.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "scheduled_post_processing_updatedAt_idx"
  ON "scheduled_post" ("updatedAt")
  WHERE "status" = 'PROCESSING';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "scheduled_post_channel_remotePostId_idx"
  ON "scheduled_post" ("channelConnectionId", "remotePostId")
  WHERE "remotePostId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "scheduled_post_channel_status_updatedAt_idx"
  ON "scheduled_post" ("channelConnectionId", "status", "updatedAt");

-- Missing foreign-key, release-lineage, and workspace-purge indexes.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "content_draft_sourceDraftId_idx"
  ON "content_draft" ("sourceDraftId")
  WHERE "sourceDraftId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "content_draft_org_releaseId_idx"
  ON "content_draft" ("organizationId", "releaseId")
  WHERE "releaseId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "creative_variant_sourceAssetId_org_idx"
  ON "creative_variant" ("sourceAssetId", "organizationId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "creative_variant_org_releaseId_idx"
  ON "creative_variant" ("organizationId", "releaseId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_evidence_version_org_redactionAssetId_idx"
  ON "platform_evidence_version" ("organizationId", "redactionAssetId")
  WHERE "redactionAssetId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "channel_connection_org_socialSetId_idx"
  ON "channel_connection" ("organizationId", "socialSetId")
  WHERE "socialSetId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "voice_command_org_contentDraftId_idx"
  ON "voice_command" ("organizationId", "contentDraftId")
  WHERE "contentDraftId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "voice_command_transcriptRevisionId_idx"
  ON "voice_command" ("transcriptRevisionId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "release_spec_organizationId_idx"
  ON "release_spec" ("organizationId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_notification_delivery_org_created_idx"
  ON "platform_notification_delivery" ("organizationId", "created_at" DESC);

-- Exact duplicate of unique index screenshot_cache_urlHash_key on ("urlHash").
DROP INDEX CONCURRENTLY IF EXISTS "screenshot_cache_urlHash_idx";
