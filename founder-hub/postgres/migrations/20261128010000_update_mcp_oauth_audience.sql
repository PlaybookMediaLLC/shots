-- Update the OAuth MCP resource audience from legacy api.anarlog.so to
-- founder-hub-api.shots.playbookmedia.io.
CREATE OR REPLACE FUNCTION founder_hub.custom_access_token_hook_before_referrals(event jsonb)
RETURNS jsonb
LANGUAGE plpgsql
STABLE
SET search_path = ''
AS $$
DECLARE
  claims jsonb;
BEGIN
  event := founder_hub.custom_access_token_hook_base(event);
  claims := event->'claims';

  IF NULLIF(claims->>'client_id', '') IS NOT NULL THEN
    claims := jsonb_set(
      claims,
      '{aud}',
      '["https://founder-hub-api.shots.playbookmedia.io/mcp"]'::jsonb
    );
    event := jsonb_set(event, '{claims}', claims);
  END IF;

  RETURN event;
END;
$$;

GRANT EXECUTE ON FUNCTION founder_hub.custom_access_token_hook_before_referrals(jsonb)
  TO cloud_identity_admin;
REVOKE EXECUTE ON FUNCTION founder_hub.custom_access_token_hook_before_referrals(jsonb)
  FROM cloud_member, cloud_anonymous, public;
