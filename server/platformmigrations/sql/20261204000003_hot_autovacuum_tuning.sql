-- Tune fillfactor (enabling PostgreSQL Heap-Only Tuple / HOT updates) and
-- aggressive autovacuum/autoanalyze thresholds on high-churn queue, lease,
-- draft, and analytics tables to prevent bloat and stale planner statistics.
-- ALTER TABLE ... SET (...) takes only ShareUpdateExclusiveLock (non-blocking
-- for concurrent reads and writes).

ALTER TABLE "outbox_event" SET (
  fillfactor = 85,
  autovacuum_vacuum_scale_factor = 0.02,
  autovacuum_analyze_scale_factor = 0.01
);

ALTER TABLE "scheduled_post" SET (
  fillfactor = 85,
  autovacuum_vacuum_scale_factor = 0.02,
  autovacuum_analyze_scale_factor = 0.01
);

ALTER TABLE "content_draft" SET (
  fillfactor = 85,
  autovacuum_vacuum_scale_factor = 0.05,
  autovacuum_analyze_scale_factor = 0.02
);

ALTER TABLE "analytics_account" SET (
  fillfactor = 85,
  autovacuum_vacuum_scale_factor = 0.02,
  autovacuum_analyze_scale_factor = 0.01
);

ALTER TABLE "analytics_post" SET (
  fillfactor = 85,
  autovacuum_vacuum_scale_factor = 0.02,
  autovacuum_analyze_scale_factor = 0.01
);

ALTER TABLE "webhook_delivery" SET (
  fillfactor = 85,
  autovacuum_vacuum_scale_factor = 0.02,
  autovacuum_analyze_scale_factor = 0.01
);

ALTER TABLE "platform_notification_delivery" SET (
  fillfactor = 85,
  autovacuum_vacuum_scale_factor = 0.02,
  autovacuum_analyze_scale_factor = 0.01
);
