-- +migrate no-transaction
-- atlas:txmode none
-- Drop strictly redundant non-unique indexes (covered by identical or leading-column
-- unique/primary/composite indexes) and add active-row composite indexes for hot queries.

-- Redundant non-unique single-column indexes covered by PK or leading-column UNIQUE indexes
DROP INDEX CONCURRENTLY IF EXISTS "ItemUser_userId_idx";
DROP INDEX CONCURRENTLY IF EXISTS "SocialMediaAgency_userId_idx";
DROP INDEX CONCURRENTLY IF EXISTS "SocialMediaAgency_id_idx";
DROP INDEX CONCURRENTLY IF EXISTS "Subscription_organizationId_idx";
DROP INDEX CONCURRENTLY IF EXISTS "Integration_organizationId_idx";
DROP INDEX CONCURRENTLY IF EXISTS "IntegrationsWebhooks_integrationId_idx";
DROP INDEX CONCURRENTLY IF EXISTS "ThirdParty_organizationId_idx";
DROP INDEX CONCURRENTLY IF EXISTS "OAuthApp_clientId_idx";
DROP INDEX CONCURRENTLY IF EXISTS "OAuthApp_organizationId_idx";
DROP INDEX CONCURRENTLY IF EXISTS "OAuthAuthorization_oauthAppId_idx";
DROP INDEX CONCURRENTLY IF EXISTS "idx_dataset_versions_dataset_version";
DROP INDEX CONCURRENTLY IF EXISTS "idx_dataset_items_dataset_validto";
DROP INDEX CONCURRENTLY IF EXISTS "idx_experiment_results_experimentid";

-- Exact duplicate public_mastra_* indexes duplicating mastra_* indexes
DROP INDEX CONCURRENTLY IF EXISTS "public_mastra_ai_spans_name_idx";
DROP INDEX CONCURRENTLY IF EXISTS "public_mastra_ai_spans_parentspanid_startedat_idx";
DROP INDEX CONCURRENTLY IF EXISTS "public_mastra_ai_spans_spantype_startedat_idx";
DROP INDEX CONCURRENTLY IF EXISTS "public_mastra_ai_spans_traceid_startedat_idx";
DROP INDEX CONCURRENTLY IF EXISTS "public_mastra_messages_thread_id_createdat_idx";
DROP INDEX CONCURRENTLY IF EXISTS "public_mastra_scores_trace_id_span_id_created_at_idx";
DROP INDEX CONCURRENTLY IF EXISTS "public_mastra_threads_resourceid_createdat_idx";

-- Active-row and lookup composite indexes for hot social queries
CREATE INDEX CONCURRENTLY IF NOT EXISTS "Integration_refresh_due_idx"
    ON "Integration" ("tokenExpiration" ASC)
    WHERE "deletedAt" IS NULL AND NOT "disabled" AND NOT "refreshNeeded" AND NOT "inBetweenSteps";

CREATE INDEX CONCURRENTLY IF NOT EXISTS "Integration_provider_internal_idx"
    ON "Integration" ("providerIdentifier", "internalId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "Integration_org_active_idx"
    ON "Integration" ("organizationId", "disabled", "inBetweenSteps")
    WHERE "deletedAt" IS NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "Post_org_state_publishDate_active_idx"
    ON "Post" ("organizationId", "state", "publishDate")
    WHERE "deletedAt" IS NULL;
