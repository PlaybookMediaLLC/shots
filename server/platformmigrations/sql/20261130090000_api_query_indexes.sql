-- +migrate no-transaction
-- atlas:txmode none
-- Indexes for API queries that scanned a whole workspace or table, found by
-- EXPLAIN ANALYZE against production-sized data.

-- The GitHub production page reads one outbox event per observation, and an
-- asset delete drops its undelivered events. Both filtered on
-- ("organizationId", createdAt) and then scanned every event of the workspace.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "outbox_event_organizationId_aggregateId_idx"
  ON "outbox_event" ("organizationId", "aggregateId");

-- The asset in-use check reads every creative set version of a workspace. No
-- index led with "organizationId", so it scanned the whole table.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_creative_set_version_organizationId_idx"
  ON "platform_creative_set_version" ("organizationId");

-- Deleting a product surface cascades to its capture jobs and checks the
-- RESTRICT key from its recipes. Both scanned the capture_job table.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "capture_job_surfaceId_idx"
  ON "capture_job" ("surfaceId")
  WHERE "surfaceId" IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS "capture_job_recipeId_idx"
  ON "capture_job" ("recipeId");

-- A deployment's capture receipts are read by deployment id alone. The receipt
-- key leads with "surfaceId", so the lookup walked the whole key.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "surface_capture_sourceId_idx"
  ON "surface_capture" ("sourceId")
  WHERE "sourceId" IS NOT NULL;
