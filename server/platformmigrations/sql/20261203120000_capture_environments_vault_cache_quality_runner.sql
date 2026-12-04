-- Foolproof end-to-end authenticated release-to-marketing pipeline (Phases 1-3):
-- - Unified environment profiles (origin-scoped headers, ephemeral preview globs, runtime provider)
-- - Per-tenant AWS KMS envelope-encrypted staging credential vault
-- - Action cache & single-step self-healing compiled locators
-- - Two-stage capture quality report (pixel blank/dHash/baseline diff + 6-check binary VLM rubric + PII flags)
-- - Outbound-only enterprise VPC private runner registration
-- - Feature flag rollout webhook intake (LaunchDarkly / PostHog)

CREATE TABLE "platform_environment_profile" (
  "id" TEXT NOT NULL,
  "organizationId" TEXT NOT NULL,
  "sourceAppId" TEXT,
  "slug" TEXT NOT NULL,
  "name" TEXT NOT NULL,
  "runtimeProvider" TEXT NOT NULL DEFAULT 'cloudflare',
  "allowEphemeralPreviews" BOOLEAN NOT NULL DEFAULT false,
  "previewHostPatterns" JSONB NOT NULL DEFAULT '[]',
  "accessHeadersCiphertext" TEXT,
  "headerHostScopes" JSONB NOT NULL DEFAULT '[]',
  "wafBypassHeaderName" TEXT,
  "privateRunnerId" TEXT,
  "createdByUserId" TEXT NOT NULL,
  "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  CONSTRAINT "platform_environment_profile_pkey" PRIMARY KEY ("id"),
  CONSTRAINT "platform_environment_profile_runtime_check" CHECK ("runtimeProvider" IN ('cloudflare', 'browserbase', 'private_runner'))
);
CREATE UNIQUE INDEX IF NOT EXISTS "platformenvironmentprofile_organization_id_slug" ON "platform_environment_profile"("organizationId", "slug");
CREATE INDEX IF NOT EXISTS "platformenvironmentprofile_organization_id_source_app_id" ON "platform_environment_profile"("organizationId", "sourceAppId");
ALTER TABLE "platform_environment_profile" ADD CONSTRAINT "platform_environment_profile_organizationId_fkey"
  FOREIGN KEY ("organizationId") REFERENCES "organization"("id") ON DELETE CASCADE ON UPDATE CASCADE;

ALTER TABLE "platform_app_connection" ADD COLUMN "environmentProfileId" TEXT;
ALTER TABLE "platform_app_connection" ADD COLUMN "runtimeProvider" TEXT NOT NULL DEFAULT 'cloudflare';
ALTER TABLE "platform_app_connection" ADD COLUMN "browserbaseContextId" TEXT;
ALTER TABLE "platform_app_connection" ADD COLUMN "accessHeadersCiphertext" TEXT;
ALTER TABLE "platform_app_connection" ADD COLUMN "authStrategy" TEXT NOT NULL DEFAULT 'live_view';
ALTER TABLE "platform_app_connection" ADD COLUMN "kmsKeyId" TEXT;

ALTER TABLE "capture" ADD COLUMN "clickPoints" JSONB;
ALTER TABLE "capture" ADD COLUMN "cacheHit" BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE "capture_job" ADD COLUMN "targetOriginOverride" TEXT;
ALTER TABLE "capture_job" ADD COLUMN "motionClipAssetId" TEXT;

ALTER TABLE "product_surface" ADD COLUMN "environmentProfileId" TEXT;
ALTER TABLE "product_surface" ADD COLUMN "codePathGlobs" JSONB;

ALTER TABLE "surface_capture" ADD COLUMN "phash" TEXT;
ALTER TABLE "surface_capture" ADD COLUMN "baselineDiffRatio" DOUBLE PRECISION;
ALTER TABLE "surface_capture" ADD COLUMN "baselineCaptureId" TEXT;

CREATE TABLE "platform_capture_secret" (
  "id" TEXT NOT NULL,
  "organizationId" TEXT NOT NULL,
  "connectionId" TEXT NOT NULL,
  "kind" TEXT NOT NULL,
  "label" TEXT NOT NULL,
  "kmsKeyId" TEXT,
  "ciphertext" TEXT NOT NULL,
  "loginRecipe" JSONB,
  "revision" INTEGER NOT NULL DEFAULT 1,
  "rotatedAt" TIMESTAMP(3),
  "revokedAt" TIMESTAMP(3),
  "createdByUserId" TEXT NOT NULL,
  "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  CONSTRAINT "platform_capture_secret_pkey" PRIMARY KEY ("id"),
  CONSTRAINT "platform_capture_secret_kind_check" CHECK ("kind" IN ('password_totp', 'clerk_token', 'supabase_admin'))
);
CREATE UNIQUE INDEX IF NOT EXISTS "platformcapturesecret_organization_id_connection_id_kind" ON "platform_capture_secret"("organizationId", "connectionId", "kind");
CREATE INDEX IF NOT EXISTS "platformcapturesecret_organization_id_connection_id" ON "platform_capture_secret"("organizationId", "connectionId");
ALTER TABLE "platform_capture_secret" ADD CONSTRAINT "platform_capture_secret_organizationId_fkey"
  FOREIGN KEY ("organizationId") REFERENCES "organization"("id") ON DELETE CASCADE ON UPDATE CASCADE;
ALTER TABLE "platform_capture_secret" ADD CONSTRAINT "platform_capture_secret_connectionId_fkey"
  FOREIGN KEY ("connectionId") REFERENCES "platform_app_connection"("id") ON DELETE CASCADE ON UPDATE CASCADE;

CREATE TABLE "capture_action_cache" (
  "id" TEXT NOT NULL,
  "organizationId" TEXT NOT NULL,
  "recipeId" TEXT NOT NULL,
  "recipeHash" TEXT NOT NULL,
  "objectiveHash" TEXT NOT NULL,
  "compiledSteps" JSONB NOT NULL DEFAULT '[]',
  "hitCount" INTEGER NOT NULL DEFAULT 0,
  "healCount" INTEGER NOT NULL DEFAULT 0,
  "lastVerifiedAt" TIMESTAMP(3),
  "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  CONSTRAINT "capture_action_cache_pkey" PRIMARY KEY ("id")
);
CREATE UNIQUE INDEX IF NOT EXISTS "captureactioncache_organization_id_recipe_id_recipe_hash_objective_hash"
  ON "capture_action_cache"("organizationId", "recipeId", "recipeHash", "objectiveHash");
CREATE INDEX IF NOT EXISTS "captureactioncache_organization_id_recipe_id" ON "capture_action_cache"("organizationId", "recipeId");
ALTER TABLE "capture_action_cache" ADD CONSTRAINT "capture_action_cache_organizationId_fkey"
  FOREIGN KEY ("organizationId") REFERENCES "organization"("id") ON DELETE CASCADE ON UPDATE CASCADE;
ALTER TABLE "capture_action_cache" ADD CONSTRAINT "capture_action_cache_recipeId_fkey"
  FOREIGN KEY ("recipeId") REFERENCES "capture_recipe"("id") ON DELETE CASCADE ON UPDATE CASCADE;

CREATE TABLE "capture_quality_report" (
  "id" TEXT NOT NULL,
  "organizationId" TEXT NOT NULL,
  "captureAttemptId" TEXT NOT NULL,
  "pixelBlankPass" BOOLEAN NOT NULL DEFAULT true,
  "brokenImagesPass" BOOLEAN NOT NULL DEFAULT true,
  "httpErrorCount" INTEGER NOT NULL DEFAULT 0,
  "phashHex" TEXT NOT NULL DEFAULT '',
  "baselineDiffRatio" DOUBLE PRECISION,
  "baselineSurfaceCaptureId" TEXT,
  "vlmRubric" JSONB,
  "piiFindings" JSONB,
  "passed" BOOLEAN NOT NULL DEFAULT false,
  "failureReasons" JSONB,
  "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  CONSTRAINT "capture_quality_report_pkey" PRIMARY KEY ("id")
);
CREATE UNIQUE INDEX IF NOT EXISTS "capturequalityreport_capture_attempt_id" ON "capture_quality_report"("captureAttemptId");
CREATE INDEX IF NOT EXISTS "capturequalityreport_organization_id_created_at" ON "capture_quality_report"("organizationId", "createdAt");
ALTER TABLE "capture_quality_report" ADD CONSTRAINT "capture_quality_report_organizationId_fkey"
  FOREIGN KEY ("organizationId") REFERENCES "organization"("id") ON DELETE CASCADE ON UPDATE CASCADE;

CREATE TABLE "private_runner_node" (
  "id" TEXT NOT NULL,
  "organizationId" TEXT NOT NULL,
  "name" TEXT NOT NULL,
  "tokenHash" TEXT NOT NULL,
  "taskQueue" TEXT NOT NULL,
  "allowedHosts" JSONB NOT NULL DEFAULT '[]',
  "allowedCidrs" JSONB NOT NULL DEFAULT '[]',
  "status" TEXT NOT NULL DEFAULT 'OFFLINE',
  "version" TEXT,
  "lastHeartbeatAt" TIMESTAMP(3),
  "revokedAt" TIMESTAMP(3),
  "createdByUserId" TEXT NOT NULL,
  "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  CONSTRAINT "private_runner_node_pkey" PRIMARY KEY ("id"),
  CONSTRAINT "private_runner_node_status_check" CHECK ("status" IN ('ONLINE', 'OFFLINE', 'REVOKED'))
);
CREATE UNIQUE INDEX IF NOT EXISTS "privaterunnernode_organization_id_name" ON "private_runner_node"("organizationId", "name");
CREATE UNIQUE INDEX IF NOT EXISTS "privaterunnernode_task_queue" ON "private_runner_node"("taskQueue");
ALTER TABLE "private_runner_node" ADD CONSTRAINT "private_runner_node_organizationId_fkey"
  FOREIGN KEY ("organizationId") REFERENCES "organization"("id") ON DELETE CASCADE ON UPDATE CASCADE;

CREATE TABLE "feature_flag_source" (
  "id" TEXT NOT NULL,
  "organizationId" TEXT NOT NULL,
  "sourceAppId" TEXT,
  "provider" TEXT NOT NULL,
  "name" TEXT NOT NULL,
  "environment" TEXT NOT NULL DEFAULT 'production',
  "secretCiphertext" TEXT NOT NULL,
  "flagTagFilter" JSONB NOT NULL DEFAULT '[]',
  "enabled" BOOLEAN NOT NULL DEFAULT true,
  "createdByUserId" TEXT NOT NULL,
  "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  CONSTRAINT "feature_flag_source_pkey" PRIMARY KEY ("id"),
  CONSTRAINT "feature_flag_source_provider_check" CHECK ("provider" IN ('launchdarkly', 'posthog'))
);
CREATE UNIQUE INDEX IF NOT EXISTS "featureflagsource_organization_id_name" ON "feature_flag_source"("organizationId", "name");
CREATE INDEX IF NOT EXISTS "featureflagsource_organization_id_source_app_id" ON "feature_flag_source"("organizationId", "sourceAppId");
ALTER TABLE "feature_flag_source" ADD CONSTRAINT "feature_flag_source_organizationId_fkey"
  FOREIGN KEY ("organizationId") REFERENCES "organization"("id") ON DELETE CASCADE ON UPDATE CASCADE;
