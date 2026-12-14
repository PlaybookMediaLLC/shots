-- +migrate no-transaction
-- atlas:txmode none
-- Production-safe CONCURRENTLY indexes for hot auth/lookup predicates and
-- background worker / maintenance sweeps that previously scanned full tables.

-- Account deletion sweep (maintenance/accounts.go): covers both REQUESTED and
-- PROCESSING states ordered by ("executeAfter", "id").
CREATE INDEX CONCURRENTLY IF NOT EXISTS "account_deletion_request_active_due_idx"
  ON "account_deletion_request" ("executeAfter", "id")
  WHERE "status" IN ('REQUESTED', 'PROCESSING');

-- Case-insensitive user email and workspace slug lookups.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "user_lower_email_idx"
  ON "user" (lower("email"));

CREATE INDEX CONCURRENTLY IF NOT EXISTS "organization_lower_slug_idx"
  ON "organization" (lower("slug"));

-- Customer communication worker sweeps and workspace keyset listing.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "customer_communication_channel_status_scheduledFor_idx"
  ON "customer_communication" ("channel", "status", "scheduledFor");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "customer_communication_org_channel_createdAt_id_idx"
  ON "customer_communication" ("organizationId", "channel", "createdAt" DESC, "id" DESC);

CREATE INDEX CONCURRENTLY IF NOT EXISTS "communication_recipient_pending_idx"
  ON "communication_recipient" ("customerCommunicationId", "id")
  WHERE "deliveredAt" IS NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "communication_recipient_org_comm_idx"
  ON "communication_recipient" ("organizationId", "customerCommunicationId");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "communication_attempt_comm_outcome_idx"
  ON "communication_attempt" ("customerCommunicationId", "outcome");

-- Outbox undelivered sweep and workspace event-type lookups.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "outbox_event_undelivered_createdAt_id_idx"
  ON "outbox_event" ("createdAt", "id")
  WHERE "deliveredAt" IS NULL AND "deadLetteredAt" IS NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "outbox_event_organizationId_type_idx"
  ON "outbox_event" ("organizationId", "type");

-- Webhook dispatcher active-work partial indexes (excludes historical SUCCEEDED/DEAD rows).
CREATE INDEX CONCURRENTLY IF NOT EXISTS "webhook_delivery_subscription_sending_idx"
  ON "webhook_delivery" ("subscriptionId", "leaseUntil")
  WHERE "status" = 'SENDING';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "webhook_delivery_active_due_idx"
  ON "webhook_delivery" ("nextAttemptAt", "subscriptionId")
  WHERE "status" = 'PENDING';

-- Capture attempt lease expiry, capture job deadline, and app connection expiry sweeps.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "capture_running_startedAt_idx"
  ON "capture" ("startedAt")
  WHERE "status" = 'RUNNING';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "capture_job_active_deadline_idx"
  ON "capture_job" ("deadlineAt")
  WHERE "appConnectionId" IS NOT NULL AND "phase" NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED');

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_app_connection_connect_expiry_idx"
  ON "platform_app_connection" ("connectExpiresAt")
  WHERE "connectSessionId" IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_app_connection_lease_expiry_idx"
  ON "platform_app_connection" ("leaseExpiresAt")
  WHERE "leaseJobId" IS NOT NULL;

-- Notification delivery claim, stale-claim recovery, uncertain payload scrubbing,
-- and Slack installation health sweeps.
CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_notification_delivery_active_due_idx"
  ON "platform_notification_delivery" ("status", "next_attempt_at", "id")
  WHERE "status" IN ('PENDING', 'CLAIMED');

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_notification_delivery_claimed_at_idx"
  ON "platform_notification_delivery" ("claimed_at")
  WHERE "status" = 'CLAIMED';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_notification_delivery_uncertain_scrub_idx"
  ON "platform_notification_delivery" ("send_started_at")
  WHERE "status" = 'UNCERTAIN' AND "encrypted_payload" <> '';

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_slack_connection_installation_id_idx"
  ON "platform_slack_connection" ("installation_id");

CREATE INDEX CONCURRENTLY IF NOT EXISTS "platform_slack_installation_health_checked_idx"
  ON "platform_slack_installation" ("health", "checked_at" NULLS FIRST, "id");
