-- Audience Growth Engine (Phases 1–4): public profile hub fields, content pillars,
-- weekly proof-of-work digests, compliant engagement radar & reply inbox, cross-account
-- launch quote chains, short links & signup attribution, weekly growth briefs, and swipe file.

ALTER TABLE "social_set"
  ADD COLUMN IF NOT EXISTS "publicBio" text,
  ADD COLUMN IF NOT EXISTS "publicWebsiteUrl" text,
  ADD COLUMN IF NOT EXISTS "publicEmailCapture" boolean NOT NULL DEFAULT false,
  ADD COLUMN IF NOT EXISTS "publicIndexable" boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS "content_pillar" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "socialSetId" text REFERENCES "social_set"("id") ON DELETE CASCADE,
  "name" text NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "targetSharePct" integer NOT NULL DEFAULT 25,
  "requiresProof" boolean NOT NULL DEFAULT false,
  "exampleAngles" jsonb NOT NULL DEFAULT '[]'::jsonb,
  "active" boolean NOT NULL DEFAULT true,
  "sortOrder" integer NOT NULL DEFAULT 0,
  "createdAt" timestamptz NOT NULL DEFAULT now(),
  "updatedAt" timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS "contentpillar_organization_id_social_set_id_sort_order"
  ON "content_pillar" ("organizationId", "socialSetId", "sortOrder");

CREATE TABLE IF NOT EXISTS "weekly_digest_config" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "socialSetId" text NOT NULL REFERENCES "social_set"("id") ON DELETE CASCADE,
  "enabled" boolean NOT NULL DEFAULT false,
  "dayOfWeek" integer NOT NULL DEFAULT 0,
  "localTime" text NOT NULL DEFAULT '18:00',
  "timeZone" text NOT NULL DEFAULT 'UTC',
  "postsPerWeek" integer NOT NULL DEFAULT 5,
  "channels" jsonb NOT NULL DEFAULT '[]'::jsonb,
  "includeGithubPrs" boolean NOT NULL DEFAULT true,
  "includeVoiceNotes" boolean NOT NULL DEFAULT true,
  "includeReleases" boolean NOT NULL DEFAULT true,
  "pausedUntil" timestamptz,
  "lastRunAt" timestamptz,
  "nextRunAt" timestamptz,
  "createdAt" timestamptz NOT NULL DEFAULT now(),
  "updatedAt" timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS "weeklydigestconfig_organization_id_social_set_id"
  ON "weekly_digest_config" ("organizationId", "socialSetId");
CREATE INDEX IF NOT EXISTS "weeklydigestconfig_enabled_next_run_at"
  ON "weekly_digest_config" ("enabled", "nextRunAt");

CREATE TABLE IF NOT EXISTS "weekly_digest_run" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "socialSetId" text NOT NULL REFERENCES "social_set"("id") ON DELETE CASCADE,
  "isoYear" integer NOT NULL,
  "isoWeek" integer NOT NULL,
  "status" text NOT NULL DEFAULT 'RUNNING',
  "signalCount" integer NOT NULL DEFAULT 0,
  "draftIds" jsonb NOT NULL DEFAULT '[]'::jsonb,
  "pillarBreakdown" jsonb NOT NULL DEFAULT '{}'::jsonb,
  "summary" text NOT NULL DEFAULT '',
  "errorMessage" text,
  "createdAt" timestamptz NOT NULL DEFAULT now(),
  "updatedAt" timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS "weeklydigestrun_organization_id_social_set_id_iso_year_iso_week"
  ON "weekly_digest_run" ("organizationId", "socialSetId", "isoYear", "isoWeek");
CREATE INDEX IF NOT EXISTS "weeklydigestrun_organization_id_social_set_id_created_at"
  ON "weekly_digest_run" ("organizationId", "socialSetId", "createdAt");

CREATE TABLE IF NOT EXISTS "engagement_topic" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "socialSetId" text REFERENCES "social_set"("id") ON DELETE CASCADE,
  "query" text NOT NULL,
  "sources" jsonb NOT NULL DEFAULT '["hn","bluesky","reddit"]'::jsonb,
  "active" boolean NOT NULL DEFAULT true,
  "lastPolledAt" timestamptz,
  "createdAt" timestamptz NOT NULL DEFAULT now(),
  "updatedAt" timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS "engagementtopic_organization_id_active"
  ON "engagement_topic" ("organizationId", "active");

CREATE TABLE IF NOT EXISTS "engagement_opportunity" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "socialSetId" text REFERENCES "social_set"("id") ON DELETE SET NULL,
  "topicId" text REFERENCES "engagement_topic"("id") ON DELETE SET NULL,
  "source" text NOT NULL,
  "externalId" text NOT NULL,
  "url" text NOT NULL,
  "authorHandle" text NOT NULL DEFAULT '',
  "title" text NOT NULL DEFAULT '',
  "excerpt" text NOT NULL DEFAULT '',
  "relevanceScore" integer NOT NULL DEFAULT 50,
  "status" text NOT NULL DEFAULT 'NEW',
  "draftedReply" text,
  "discoveredAt" timestamptz NOT NULL DEFAULT now(),
  "updatedAt" timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS "engagementopportunity_organization_id_source_external_id"
  ON "engagement_opportunity" ("organizationId", "source", "externalId");
CREATE INDEX IF NOT EXISTS "engagementopportunity_organization_id_status_discovered_at"
  ON "engagement_opportunity" ("organizationId", "status", "discoveredAt");

CREATE TABLE IF NOT EXISTS "social_inbox_reply" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "socialSetId" text REFERENCES "social_set"("id") ON DELETE SET NULL,
  "scheduledPostId" text REFERENCES "scheduled_post"("id") ON DELETE SET NULL,
  "channelConnectionId" text NOT NULL,
  "platform" text NOT NULL,
  "remoteCommentId" text NOT NULL,
  "parentRemotePostId" text NOT NULL DEFAULT '',
  "authorHandle" text NOT NULL DEFAULT '',
  "authorName" text NOT NULL DEFAULT '',
  "body" text NOT NULL,
  "remoteUrl" text,
  "status" text NOT NULL DEFAULT 'UNREAD',
  "repliedAt" timestamptz,
  "createdAt" timestamptz NOT NULL DEFAULT now(),
  "updatedAt" timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS "socialinboxreply_organization_id_platform_remote_comment_id"
  ON "social_inbox_reply" ("organizationId", "platform", "remoteCommentId");
CREATE INDEX IF NOT EXISTS "socialinboxreply_organization_id_status_created_at"
  ON "social_inbox_reply" ("organizationId", "status", "createdAt");

CREATE TABLE IF NOT EXISTS "cross_account_quote" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "rootScheduledPostId" text NOT NULL REFERENCES "scheduled_post"("id") ON DELETE CASCADE,
  "quoteSocialSetId" text NOT NULL REFERENCES "social_set"("id") ON DELETE CASCADE,
  "quoteChannelConnectionId" text NOT NULL REFERENCES "channel_connection"("id") ON DELETE CASCADE,
  "platform" text NOT NULL,
  "caption" text NOT NULL,
  "delayMinutes" integer NOT NULL DEFAULT 20,
  "status" text NOT NULL DEFAULT 'PENDING',
  "childScheduledPostId" text REFERENCES "scheduled_post"("id") ON DELETE SET NULL,
  "failureMessage" text,
  "createdAt" timestamptz NOT NULL DEFAULT now(),
  "updatedAt" timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS "crossaccountquote_organization_id_root_scheduled_post_id"
  ON "cross_account_quote" ("organizationId", "rootScheduledPostId");
CREATE INDEX IF NOT EXISTS "crossaccountquote_status_created_at"
  ON "cross_account_quote" ("status", "createdAt");

CREATE TABLE IF NOT EXISTS "short_link" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "code" text NOT NULL,
  "destinationUrl" text NOT NULL,
  "draftId" text REFERENCES "content_draft"("id") ON DELETE SET NULL,
  "scheduledPostId" text REFERENCES "scheduled_post"("id") ON DELETE SET NULL,
  "platform" text,
  "utmSource" text,
  "utmMedium" text,
  "utmCampaign" text,
  "clickCount" integer NOT NULL DEFAULT 0,
  "lastClickedAt" timestamptz,
  "createdAt" timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS "shortlink_code"
  ON "short_link" ("code");
CREATE INDEX IF NOT EXISTS "shortlink_organization_id_created_at"
  ON "short_link" ("organizationId", "createdAt");
CREATE INDEX IF NOT EXISTS "shortlink_organization_id_draft_id"
  ON "short_link" ("organizationId", "draftId");

CREATE TABLE IF NOT EXISTS "attribution_event" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "source" text NOT NULL,
  "utmSource" text,
  "utmMedium" text,
  "utmCampaign" text,
  "shortLinkCode" text,
  "detail" text,
  "externalUserRef" text,
  "createdAt" timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS "attributionevent_organization_id_created_at"
  ON "attribution_event" ("organizationId", "createdAt");
CREATE INDEX IF NOT EXISTS "attributionevent_organization_id_source_created_at"
  ON "attribution_event" ("organizationId", "source", "createdAt");

CREATE TABLE IF NOT EXISTS "growth_brief" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "socialSetId" text NOT NULL REFERENCES "social_set"("id") ON DELETE CASCADE,
  "periodStart" timestamptz NOT NULL,
  "periodEnd" timestamptz NOT NULL,
  "postsAnalyzed" integer NOT NULL DEFAULT 0,
  "totalEngagements" double precision NOT NULL DEFAULT 0,
  "totalClicks" integer NOT NULL DEFAULT 0,
  "attributedSignups" integer NOT NULL DEFAULT 0,
  "topFormat" text NOT NULL DEFAULT '',
  "topPillar" text NOT NULL DEFAULT '',
  "insights" jsonb NOT NULL DEFAULT '[]'::jsonb,
  "createdAt" timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS "growthbrief_organization_id_social_set_id_created_at"
  ON "growth_brief" ("organizationId", "socialSetId", "createdAt");

CREATE TABLE IF NOT EXISTS "swipe_item" (
  "id" text PRIMARY KEY,
  "organizationId" text NOT NULL REFERENCES "organization"("id") ON DELETE CASCADE,
  "socialSetId" text REFERENCES "social_set"("id") ON DELETE SET NULL,
  "title" text NOT NULL DEFAULT '',
  "body" text NOT NULL,
  "sourceUrl" text,
  "sourcePlatform" text,
  "authorHandle" text,
  "tags" jsonb NOT NULL DEFAULT '[]'::jsonb,
  "createdByUserId" text,
  "createdAt" timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS "swipeitem_organization_id_created_at"
  ON "swipe_item" ("organizationId", "createdAt");

-- Composite and FK indexes for audience-growth hot paths (Perf review)
CREATE INDEX IF NOT EXISTS "weeklydigestconfig_enabled_paused_next_run"
  ON "weekly_digest_config" ("enabled", "pausedUntil", "nextRunAt");
CREATE INDEX IF NOT EXISTS "engagementtopic_org_active_polled"
  ON "engagement_topic" ("organizationId", "active", "lastPolledAt" ASC NULLS FIRST, "createdAt" ASC);
CREATE INDEX IF NOT EXISTS "engagementopportunity_org_score_discovered"
  ON "engagement_opportunity" ("organizationId", "relevanceScore" DESC, "discoveredAt" DESC);
CREATE INDEX IF NOT EXISTS "engagementopportunity_org_status_score_discovered"
  ON "engagement_opportunity" ("organizationId", "status", "relevanceScore" DESC, "discoveredAt" DESC);
CREATE INDEX IF NOT EXISTS "engagementopportunity_topic_id"
  ON "engagement_opportunity" ("topicId");
CREATE INDEX IF NOT EXISTS "socialinboxreply_org_created"
  ON "social_inbox_reply" ("organizationId", "createdAt" DESC);
CREATE INDEX IF NOT EXISTS "shortlink_org_clicks_created"
  ON "short_link" ("organizationId", "clickCount" DESC, "createdAt" DESC);
CREATE INDEX IF NOT EXISTS "shortlink_scheduled_post_id"
  ON "short_link" ("scheduledPostId");
