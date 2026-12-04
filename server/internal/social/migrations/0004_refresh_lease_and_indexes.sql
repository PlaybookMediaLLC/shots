-- Lease table replaces idle-in-transaction advisory locks during external OAuth
-- token refreshes, keeping DB connections free across HTTP I/O and compatible
-- with PgBouncer transaction pooling.
CREATE TABLE IF NOT EXISTS "SocialRefreshLease" (
  "leaseKey" text PRIMARY KEY,
  "ownerToken" text NOT NULL,
  "expiresAt" timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS "SocialRefreshLease_expiresAt_idx"
  ON "SocialRefreshLease" ("expiresAt");
