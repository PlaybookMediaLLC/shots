-- Registering a Nango connection is a service operation: Shots verifies the
-- connection with Nango and then calls this as the service role, and the hub's
-- Nango webhook writes as the service principal. 20261128020000 granted it to
-- cloud_member again, which let a signed-in member register an unverified
-- connection for themselves (Shots: founder_hub_crm_test.go). Disconnecting
-- stays available to members; it only removes their own rows.
REVOKE EXECUTE ON FUNCTION founder_hub.upsert_nango_connection(uuid, text, text, text)
  FROM cloud_member;
