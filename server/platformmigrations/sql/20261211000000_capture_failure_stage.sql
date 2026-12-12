-- Older attempts have no reliable stage. Leave their value unknown.
ALTER TABLE "capture" ADD COLUMN IF NOT EXISTS "failureStage" text;
ALTER TABLE "capture" ADD CONSTRAINT capture_failure_stage_check
    CHECK ("failureStage" IN ('configuration', 'authentication', 'allocation', 'deployment',
        'navigation', 'capture', 'verification', 'storage', 'commit', 'worker')) NOT VALID;
