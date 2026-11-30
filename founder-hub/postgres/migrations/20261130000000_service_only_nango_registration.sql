-- Registering or removing a Nango connection is a service operation: Shots
-- verifies the connection with Nango and calls these as the service role, and
-- the hub's Nango webhook writes as the service principal. 20261128020000
-- granted both to cloud_member again, which let a signed-in member register an
-- unverified connection for itself (Shots: founder_hub_crm_test.go) and drop a
-- row while its Nango connection stayed live. Tested in
-- postgres/tests/066-nango-registration-service-only.sql.
REVOKE EXECUTE ON FUNCTION founder_hub.upsert_nango_connection(uuid, text, text, text)
  FROM cloud_member;
REVOKE EXECUTE ON FUNCTION founder_hub.delete_nango_connection(text, text)
  FROM cloud_member;
