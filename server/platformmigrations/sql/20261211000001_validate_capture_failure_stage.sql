-- Release the exclusive ADD COLUMN lock before scanning historical attempts.
ALTER TABLE "capture" VALIDATE CONSTRAINT capture_failure_stage_check;
