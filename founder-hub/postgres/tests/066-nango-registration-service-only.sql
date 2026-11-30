begin;
select plan(4);

-- Registering or removing a Nango connection is a service operation: Shots
-- verifies the connection with Nango first (founder_hub_crm.go). A member that
-- could call these would register an unverified connection for itself.
select ok(
  not has_function_privilege('shots_hub_authenticated', 'founder_hub.upsert_nango_connection(uuid,text,text,text)', 'EXECUTE')
    and not has_function_privilege('cloud_member', 'founder_hub.upsert_nango_connection(uuid,text,text,text)', 'EXECUTE'),
  'Members cannot register Nango connections'
);
select ok(
  not has_function_privilege('shots_hub_authenticated', 'founder_hub.delete_nango_connection(text,text)', 'EXECUTE')
    and not has_function_privilege('cloud_member', 'founder_hub.delete_nango_connection(text,text)', 'EXECUTE'),
  'Members cannot remove Nango connections'
);
select ok(
  has_function_privilege('shots_hub_service_role', 'founder_hub.upsert_nango_connection(uuid,text,text,text)', 'EXECUTE'),
  'The Shots service role registers verified Nango connections'
);
select ok(
  has_function_privilege('shots_hub_service_role', 'founder_hub.delete_nango_connection(text,text)', 'EXECUTE'),
  'The Shots service role removes Nango connections'
);

select * from finish();
rollback;
