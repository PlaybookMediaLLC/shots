-- Allow confirmation before a post exists. Old scheduled links stay valid.
ALTER TABLE "cross_account_quote"
  ADD COLUMN IF NOT EXISTS "rootDraftId" text,
  ADD COLUMN IF NOT EXISTS "rootChannelConnectionId" text,
  ADD COLUMN IF NOT EXISTS "confirmedByUserId" text,
  ALTER COLUMN "rootScheduledPostId" DROP NOT NULL;

-- Existing scheduled links have no proof of who authorized the destination.
-- Preserve the source account for campaign posts that have no draft.
UPDATE "cross_account_quote" AS q
SET "rootDraftId" = d.id, "rootChannelConnectionId" = c.id
FROM "scheduled_post" AS p
LEFT JOIN "content_draft" AS d ON d.id = p."contentDraftId" AND d."organizationId" = p."organizationId"
JOIN "channel_connection" AS c ON c.id = p."channelConnectionId" AND c."organizationId" = p."organizationId"
WHERE q."organizationId" = p."organizationId" AND q."rootScheduledPostId" = p.id
  AND (p."contentDraftId" IS NULL OR d.id IS NOT NULL)
  AND q."rootDraftId" IS NULL AND q."rootChannelConnectionId" IS NULL;

ALTER TABLE "cross_account_quote" ADD CONSTRAINT "crossaccountquote_parent"
  CHECK ("rootScheduledPostId" IS NOT NULL OR
    ("rootDraftId" IS NOT NULL AND "rootChannelConnectionId" IS NOT NULL AND
      ("confirmedByUserId" IS NOT NULL OR (status IN ('PENDING','CANCELLED') AND "childScheduledPostId" IS NULL)))) NOT VALID;
ALTER TABLE "cross_account_quote" ADD CONSTRAINT "crossaccountquote_source_draft"
  FOREIGN KEY ("rootDraftId") REFERENCES "content_draft" ("id") ON DELETE CASCADE NOT VALID;
ALTER TABLE "cross_account_quote" ADD CONSTRAINT "crossaccountquote_source_connection"
  FOREIGN KEY ("rootChannelConnectionId") REFERENCES "channel_connection" ("id") ON DELETE CASCADE NOT VALID;
