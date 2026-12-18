-- Replace the original inline check atomically. Existing rows satisfy the broader domain.
ALTER TABLE "content_draft"
  DROP CONSTRAINT "content_draft_kind_check",
  ADD CONSTRAINT "content_draft_kind_check"
    CHECK ("kind" IN ('standard', 'reply', 'quote', 'repurpose', 'article', 'substack')) NOT VALID,
  ADD CONSTRAINT "content_draft_substack_manual"
    CHECK ("kind" <> 'substack' OR ("channelConnectionIds" = '[]'::jsonb AND "status" IN ('draft', 'archived'))) NOT VALID;
