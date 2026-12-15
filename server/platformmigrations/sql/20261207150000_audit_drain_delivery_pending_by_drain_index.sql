-- +migrate no-transaction
-- atlas:txmode none
-- Partial index backing maintenance.Store.AuditDrains CROSS JOIN LATERAL top-N
-- per-drain lookup so a backed-up or dead SIEM never triggers full-table scans.

CREATE INDEX CONCURRENTLY IF NOT EXISTS "audit_drain_delivery_pending_by_drain_idx"
    ON "audit_drain_delivery" ("drainId", "nextAttemptAt", "createdAt", "id")
    WHERE "status" = 'PENDING'::"AuditDrainDeliveryStatus" AND "attemptCount" < 8;
