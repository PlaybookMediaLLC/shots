-- +migrate no-transaction
-- atlas:txmode none
-- Partial indexes on capture for hot concurrency slot counting and browser
-- session reclaim scans, built CONCURRENTLY to avoid write locks.

CREATE INDEX CONCURRENTLY IF NOT EXISTS "captureattempt_status_started_at"
  ON "capture"("status", "startedAt")
  WHERE "status" = 'RUNNING';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "captureattempt_organization_id_status_started_at"
  ON "capture"("organizationId", "status", "startedAt")
  WHERE "status" = 'RUNNING';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "captureattempt_started_at"
  ON "capture"("startedAt")
  WHERE "browserSessionId" IS NOT NULL AND "browserClosedAt" IS NULL;
