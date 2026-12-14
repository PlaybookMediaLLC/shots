-- +migrate no-transaction
-- atlas:txmode none

CREATE INDEX CONCURRENTLY IF NOT EXISTS "scheduledpost_org_set_published"
  ON "scheduled_post" ("organizationId", "socialSetId", "publishedAt" DESC);
