-- Older workers release every PENDING quote without checking the author.
-- Use a separate stored value while keeping PENDING in API responses.
ALTER TABLE "cross_account_quote"
  ALTER COLUMN status SET DEFAULT 'WAITING',
  DROP CONSTRAINT "crossaccountquote_parent",
  ADD CONSTRAINT "crossaccountquote_parent"
    CHECK ("rootScheduledPostId" IS NOT NULL OR
      ("rootDraftId" IS NOT NULL AND "rootChannelConnectionId" IS NOT NULL AND
        ("confirmedByUserId" IS NOT NULL OR (status IN ('WAITING','CANCELLED') AND "childScheduledPostId" IS NULL)))) NOT VALID;

-- An older API can still insert a scheduled link during rollout or rollback.
-- Recover its source within the same workspace, leaving consent unset.
CREATE FUNCTION platform_hold_legacy_quote() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  NEW.status := 'WAITING';
  IF NEW."rootChannelConnectionId" IS NULL AND NEW."rootScheduledPostId" IS NOT NULL THEN
    SELECT d.id, c.id INTO NEW."rootDraftId", NEW."rootChannelConnectionId"
    FROM "scheduled_post" p
    JOIN "channel_connection" c ON c.id = p."channelConnectionId" AND c."organizationId" = p."organizationId"
    LEFT JOIN "content_draft" d ON d.id = p."contentDraftId" AND d."organizationId" = p."organizationId"
    WHERE p.id = NEW."rootScheduledPostId" AND p."organizationId" = NEW."organizationId"
      AND (p."contentDraftId" IS NULL OR d.id IS NOT NULL);
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER platform_hold_legacy_quote
  BEFORE INSERT OR UPDATE OF status ON "cross_account_quote"
  FOR EACH ROW WHEN (NEW.status = 'PENDING')
  EXECUTE FUNCTION platform_hold_legacy_quote();

-- Run existing rows through the same gate, including any that arrived
-- after the draft reference backfill.
UPDATE "cross_account_quote" SET status = 'PENDING' WHERE status = 'PENDING';
