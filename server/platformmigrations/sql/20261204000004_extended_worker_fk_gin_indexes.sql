-- +migrate no-transaction
-- atlas:txmode none
-- Extended worker/sweep indexes, missing FK & workspace-purge organizationId
-- indexes, trigram/JSONB GIN search indexes, and removal of strictly superseded
-- non-partial legacy indexes.

-- 1. Worker, sweep, and hot query indexes
CREATE INDEX CONCURRENTLY IF NOT EXISTS "customer_communication_processing_updatedAt_idx"
    ON "customer_communication" ("updatedAt")
    WHERE status = 'PROCESSING'::"CustomerCommunicationStatus";

CREATE INDEX CONCURRENTLY IF NOT EXISTS "social_oauth_start_completed_idx"
    ON "social_oauth_start" ("completedAt")
    WHERE "exchangeStatus" = 'COMPLETED';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "organization_createdAt_id_idx"
    ON "organization" ("createdAt", id);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "frontend_source_enabled_updatedAt_id_idx"
    ON "frontend_source" ("updatedAt", id)
    WHERE enabled;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "frontend_activation_org_source_deployment_idx"
    ON "frontend_activation" ("organizationId", "sourceId", (snapshot->>'deploymentId'));

CREATE INDEX CONCURRENTLY IF NOT EXISTS "frontend_activation_active_checks_idx"
    ON "frontend_activation" ("organizationId", "sourceId", id DESC)
    WHERE NOT historical
      AND COALESCE(decision->>'state', '') NOT IN ('matched', 'not_matched')
      AND snapshot->>'production' = 'active';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "analytics_post_org_conn_nextCheckAt_active_idx"
    ON "analytics_post" ("organizationId", "connectionId", "nextCheckAt")
    WHERE availability <> 'deleted';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "analytics_snapshot_org_conn_collected_observed_idx"
    ON "analytics_snapshot" ("organizationId", "connectionId", "collectedAt", "observedAt");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "screenshot_cache_url_idx"
    ON "screenshot_cache" (url);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "page_knowledge_organizationId_fetchedAt_idx"
    ON "page_knowledge" ("organizationId", "fetchedAt" DESC);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "campaign_revision_org_status_decidedAt_idx"
    ON "campaign_revision" ("organizationId", status, "decidedAt" DESC);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "github_observation_org_sourceAppId_id_idx"
    ON "github_observation" ("organizationId", "sourceAppId", id DESC);

-- Ephemeral retention indexes
CREATE INDEX CONCURRENTLY IF NOT EXISTS "session_expiresAt_idx"
    ON "session" ("expiresAt");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "verification_expiresAt_idx"
    ON "verification" ("expiresAt");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_slack_pacing_next_at_idx"
    ON "platform_slack_pacing" (next_at);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "calendar_mutation_createdAt_idx"
    ON "calendar_mutation" ("createdAt");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "webhook_delivery_terminal_createdAt_idx"
    ON "webhook_delivery" ("createdAt", id)
    WHERE status IN ('SUCCEEDED', 'DEAD');

-- 2. Missing FK and workspace-purge organizationId indexes
CREATE INDEX CONCURRENTLY IF NOT EXISTS "analytics_post_scheduledPostId_idx"
    ON "analytics_post" ("scheduledPostId")
    WHERE "scheduledPostId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_social_observation_connectionId_idx"
    ON "platform_social_observation" ("connectionId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_social_observation_org_conn_subject_idx"
    ON "platform_social_observation" ("organizationId", "connectionId", "subjectId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_draft_import_org_draftId_idx"
    ON "platform_draft_import" ("organizationId", "draftId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "scheduled_post_variantId_idx"
    ON "scheduled_post" ("variantId")
    WHERE "variantId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "share_link_projectId_idx"
    ON "share_link" ("projectId")
    WHERE "projectId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "source_change_releaseId_idx"
    ON "source_change" ("releaseId")
    WHERE "releaseId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "communication_recipient_subscriberId_idx"
    ON "communication_recipient" ("subscriberId")
    WHERE "subscriberId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "webhook_delivery_attempt_organizationId_idx"
    ON "webhook_delivery_attempt" ("organizationId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "content_draft_revision_organizationId_idx"
    ON "content_draft_revision" ("organizationId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "user_automation_email_log_organizationId_idx"
    ON "user_automation_email_log" ("organizationId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "social_oauth_start_organizationId_idx"
    ON "social_oauth_start" ("organizationId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "github_install_start_organizationId_idx"
    ON "github_install_start" ("organizationId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "social_set_writing_sample_organizationId_idx"
    ON "social_set_writing_sample" ("organizationId");

-- 3. Trigram GIN and JSONB GIN indexes for ILIKE / @> / ? search filters
-- (project.name is intentionally left unindexed as the negative control in
-- query_performance_integration_test.go.)
CREATE INDEX CONCURRENTLY IF NOT EXISTS "content_draft_title_trgm_idx"
    ON "content_draft" USING gin (title gin_trgm_ops);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "content_draft_plainText_trgm_idx"
    ON "content_draft" USING gin ("plainText" gin_trgm_ops);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "content_draft_scratchpad_trgm_idx"
    ON "content_draft" USING gin (scratchpad gin_trgm_ops);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "content_draft_tagIds_gin_idx"
    ON "content_draft" USING gin ("tagIds");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_creative_set_name_trgm_idx"
    ON "platform_creative_set" USING gin (name gin_trgm_ops);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "release_title_trgm_idx"
    ON "release" USING gin (title gin_trgm_ops);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "campaign_name_trgm_idx"
    ON "campaign" USING gin (name gin_trgm_ops);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_social_mention_label_trgm_idx"
    ON "platform_social_mention" USING gin (label gin_trgm_ops);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_social_mention_providerId_trgm_idx"
    ON "platform_social_mention" USING gin ("providerId" gin_trgm_ops);

-- 4. Drop legacy full-table indexes strictly superseded by narrower partial indexes
DROP INDEX CONCURRENTLY IF EXISTS "outbox_event_deliveredAt_createdAt_idx";
DROP INDEX CONCURRENTLY IF EXISTS "scheduled_post_status_updatedAt_idx";
DROP INDEX CONCURRENTLY IF EXISTS "platform_notification_delivery_due";
DROP INDEX CONCURRENTLY IF EXISTS "webhook_delivery_due_idx";
DROP INDEX CONCURRENTLY IF EXISTS "analytics_post_due";
