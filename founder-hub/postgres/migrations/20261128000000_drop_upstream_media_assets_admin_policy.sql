-- Remove legacy upstream Fastrepl email-based RLS admin policy on media_assets.
-- Service-role (cloud_service) access remains intact.
DO $$
BEGIN
  IF to_regclass('founder_hub.media_assets') IS NOT NULL THEN
    DROP POLICY IF EXISTS media_assets_admin_all ON founder_hub.media_assets;
  END IF;
END;
$$;
