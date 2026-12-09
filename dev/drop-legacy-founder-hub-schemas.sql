-- Separate-DB Phase 4 final cleanup:
-- Shots no longer hosts Founder Hub's PostgreSQL schemas (`founder_hub`,
-- `founder_hub_private`, `founder_hub_identity`, `founder_hub_billing`).
-- Hub owns its own database and communicates with Shots strictly over HTTP.
DROP SCHEMA IF EXISTS founder_hub_billing CASCADE;
DROP SCHEMA IF EXISTS founder_hub_private CASCADE;
DROP SCHEMA IF EXISTS founder_hub CASCADE;
DROP SCHEMA IF EXISTS founder_hub_identity CASCADE;
