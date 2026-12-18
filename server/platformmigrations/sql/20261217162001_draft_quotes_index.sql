-- +migrate no-transaction
-- atlas:txmode none

CREATE INDEX CONCURRENTLY IF NOT EXISTS "crossaccountquote_draft_destination"
  ON "cross_account_quote" ("organizationId", "rootDraftId", "rootChannelConnectionId");
