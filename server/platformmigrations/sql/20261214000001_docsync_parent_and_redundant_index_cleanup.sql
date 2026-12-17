-- +migrate no-transaction
-- atlas:txmode none
-- Add partial covering index for DocSync active subfolder parent lookups and
-- drop strictly redundant prefix indexes superseded by leading-column unique indexes.

-- Covers docsync/service_sync.go SELECT DISTINCT i.binding_id, i.external_parent_id
-- filtered by connection_id, organization_id, owner_user_id, and non-empty
-- external_parent_id as an index-only scan.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "doc_sync_item_conn_binding_parent_idx"
    ON "doc_sync_item" ("connection_id", "binding_id", "external_parent_id")
    INCLUDE ("organization_id", "owner_user_id")
    WHERE "external_parent_id" IS NOT NULL AND "external_parent_id" <> '';

-- Strictly redundant prefix indexes superseded by leading-column UNIQUE indexes
-- created in 20261203120000_capture_environments_vault_cache_quality_runner.sql:
-- - platformcapturesecret_organization_id_connection_id_kind ("organizationId", "connectionId", "kind")
-- - captureactioncache_organization_id_recipe_id_recipe_hash_objective_hash ("organizationId", "recipeId", "recipeHash", "objectiveHash")
DROP INDEX CONCURRENTLY IF EXISTS "platformcapturesecret_organization_id_connection_id";
DROP INDEX CONCURRENTLY IF EXISTS "captureactioncache_organization_id_recipe_id";
