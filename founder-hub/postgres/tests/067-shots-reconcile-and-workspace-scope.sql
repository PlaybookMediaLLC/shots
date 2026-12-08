BEGIN;
SELECT plan(20);

-- 1. Legacy domain capture workspace to prove reconciled Shots users never auto-join it.
INSERT INTO founder_hub_identity.users (id, email, email_confirmed_at, raw_app_meta_data, created_at, updated_at)
VALUES ('10000000-0000-4000-8000-000000000001', 'legacy-domain@unrelated.test', now(), '{"provider":"email"}', now(), now());
INSERT INTO stripe.customers (id) VALUES ('cus_fh_reconcile_legacy');
INSERT INTO founder_hub.workspaces (id, owner_user_id, kind, name, stripe_customer_id, seat_limit)
VALUES ('10000000-0000-4000-8000-000000000002', '10000000-0000-4000-8000-000000000001', 'shared', 'Legacy Domain', 'cus_fh_reconcile_legacy', 50);
INSERT INTO stripe.subscriptions (id, customer, status) VALUES ('sub_fh_reconcile_legacy', 'cus_fh_reconcile_legacy', 'active');
INSERT INTO stripe.active_entitlements (id, customer, lookup_key) VALUES ('ent_fh_reconcile_legacy', 'cus_fh_reconcile_legacy', 'hyprnote_enterprise');
INSERT INTO founder_hub.workspace_verified_domains (workspace_id, domain)
VALUES ('10000000-0000-4000-8000-000000000002', 'reconcile.test');

-- 2. Reconcile active Shots account & advance sync cursor.
SELECT lives_ok($$
  SELECT founder_hub.project_shots_account(
    jsonb_build_object(
      'accountUserId', '20000000-0000-4000-8000-000000000001',
      'status', 'active',
      'revision', '10',
      'emailVerified', true,
      'createdAt', now(),
      'user', jsonb_build_object('id', 'shots-rec-owner', 'email', 'owner@reconcile.test', 'name', 'Owner', 'image', NULL)
    ),
    42
  );
$$, 'project_shots_account projects an active Shots user via project_shots_user');

SELECT is(founder_hub.get_shots_sync_cursor(), 42::bigint, 'Sync cursor advances monotonically');
SELECT is(
  (SELECT count(*) FROM founder_hub.workspace_memberships WHERE workspace_id = '10000000-0000-4000-8000-000000000002' AND user_id = '20000000-0000-4000-8000-000000000001'),
  0::bigint,
  'Reconciled Shots account never triggers legacy email-domain auto-join'
);

-- 3. Reconcile shared workspace with owner + admin + reader + denied member.
SELECT lives_ok($$
  SELECT founder_hub.project_shots_workspace(
    jsonb_build_object(
      'workspaceId', '30000000-0000-4000-8000-000000000001',
      'organizationId', 'org-reconcile-1',
      'name', 'Shots Reconcile Team',
      'ownerUserId', '20000000-0000-4000-8000-000000000001',
      'deleted', false,
      'validUntil', now() + interval '30 days',
      'revision', '11',
      'features', jsonb_build_object('founder_hub:pro', true),
      'owner', jsonb_build_object(
        'accountUserId', '20000000-0000-4000-8000-000000000001',
        'createdAt', now(), 'emailVerified', true,
        'user', jsonb_build_object('id', 'shots-rec-owner', 'email', 'owner@reconcile.test', 'name', 'Owner', 'image', NULL),
        'role', 'owner',
        'permissions', jsonb_build_array('workspace:read', 'artifact:read', 'connection:manage')
      ),
      'members', jsonb_build_array(
        jsonb_build_object(
          'accountUserId', '20000000-0000-4000-8000-000000000001',
          'createdAt', now(), 'emailVerified', true,
          'user', jsonb_build_object('id', 'shots-rec-owner', 'email', 'owner@reconcile.test', 'name', 'Owner', 'image', NULL),
          'role', 'owner',
          'permissions', jsonb_build_array('workspace:read', 'artifact:read', 'connection:manage')
        ),
        jsonb_build_object(
          'accountUserId', '20000000-0000-4000-8000-000000000002',
          'createdAt', now(), 'emailVerified', true,
          'user', jsonb_build_object('id', 'shots-rec-admin', 'email', 'admin@reconcile.test', 'name', 'Admin', 'image', NULL),
          'role', 'admin',
          'permissions', jsonb_build_array('workspace:read', 'artifact:read', 'connection:manage')
        ),
        jsonb_build_object(
          'accountUserId', '20000000-0000-4000-8000-000000000003',
          'createdAt', now(), 'emailVerified', true,
          'user', jsonb_build_object('id', 'shots-rec-reader', 'email', 'reader@reconcile.test', 'name', 'Reader', 'image', NULL),
          'role', 'member',
          'permissions', jsonb_build_array('workspace:read', 'artifact:read')
        ),
        jsonb_build_object(
          'accountUserId', '20000000-0000-4000-8000-000000000004',
          'createdAt', now(), 'emailVerified', true,
          'user', jsonb_build_object('id', 'shots-rec-denied', 'email', 'denied@reconcile.test', 'name', 'Denied', 'image', NULL),
          'role', 'member',
          'permissions', jsonb_build_array()
        )
      )
    ),
    45
  );
$$, 'project_shots_workspace creates shared workspace and projects unprojected teammates');

SELECT is((SELECT kind FROM founder_hub.workspaces WHERE id = '30000000-0000-4000-8000-000000000001'), 'shared', 'Reconciled workspace sets kind = shared');
SELECT is((SELECT role FROM founder_hub.workspace_memberships WHERE workspace_id = '30000000-0000-4000-8000-000000000001' AND user_id = '20000000-0000-4000-8000-000000000002'), 'admin', 'Admin role is preserved on workspace_memberships');
SELECT is((SELECT count(*) FROM founder_hub.workspace_memberships WHERE workspace_id = '30000000-0000-4000-8000-000000000001' AND user_id = '20000000-0000-4000-8000-000000000004'), 0::bigint, 'Members lacking workspace:read are omitted from workspace_memberships');
SELECT ok(founder_hub_private.cloud_api_user_has_pro('20000000-0000-4000-8000-000000000002'), '$14/mo founder_hub:pro satisfies cloud_api_user_has_pro');

-- Missing permissions array must raise 22023 instead of silently wiping permissions.
SELECT throws_ok($$
  SELECT founder_hub.project_shots_workspace(
    jsonb_build_object(
      'workspaceId', '30000000-0000-4000-8000-000000000001',
      'organizationId', 'org-reconcile-1',
      'name', 'Shots Reconcile Team',
      'ownerUserId', '20000000-0000-4000-8000-000000000001',
      'deleted', false,
      'revision', '12',
      'features', jsonb_build_object('founder_hub:pro', true),
      'members', jsonb_build_array(
        jsonb_build_object('accountUserId', '20000000-0000-4000-8000-000000000001', 'role', 'owner')
      )
    ),
    46
  );
$$, '22023', 'member permissions array is required', 'project_shots_workspace rejects members missing permissions array');

-- 4. advance_shots_sync_cursor advances cleanly for 404 skips.
SELECT founder_hub.advance_shots_sync_cursor(50);
SELECT is(founder_hub.get_shots_sync_cursor(), 50::bigint, 'advance_shots_sync_cursor advances cursor');

-- 5. Workspace-managed Nango connections: fail-closed writes & cloud_member RLS reads.
SELECT lives_ok($$
  SELECT founder_hub.upsert_workspace_nango_connection(
    '20000000-0000-4000-8000-000000000002',
    '30000000-0000-4000-8000-000000000001',
    'hubspot',
    'conn-ws-1',
    'hubspot',
    false
  );
$$, 'Workspace admin with connection:manage can upsert a workspace Nango connection');

SELECT throws_ok($$
  SELECT founder_hub.upsert_workspace_nango_connection(
    '20000000-0000-4000-8000-000000000003',
    '30000000-0000-4000-8000-000000000001',
    'hubspot',
    'conn-ws-unauth',
    'hubspot',
    false
  );
$$, '42501', 'permission denied for workspace connection', 'Member lacking connection:manage cannot upsert workspace Nango connection');

-- Unprojected user (absent from shots_accounts) MUST fail closed (never fall back to legacy allow).
SELECT throws_ok($$
  SELECT founder_hub.upsert_workspace_nango_connection(
    '99999999-9999-4999-8999-999999999999',
    '30000000-0000-4000-8000-000000000001',
    'hubspot',
    'conn-ws-ghost',
    'hubspot',
    false
  );
$$, '42501', 'permission denied for workspace connection', 'Unprojected user fails closed on workspace Nango upsert');

SELECT throws_ok($$
  SELECT founder_hub.delete_nango_connection_for_user(
    '99999999-9999-4999-8999-999999999999',
    '30000000-0000-4000-8000-000000000001',
    'hubspot',
    'conn-ws-1'
  );
$$, '42501', 'permission denied for workspace connection', 'Unprojected user fails closed on workspace Nango delete');

-- Verify cloud_member RLS read succeeds without 42501 permission denied on shots_memberships!
SELECT set_config('request.identity', '{"sub":"20000000-0000-4000-8000-000000000003","role":"cloud_member","shots_revision":"11","shots_session_id":"reader-session"}', true);
SET LOCAL ROLE cloud_member;
SELECT is(
  (SELECT count(*) FROM founder_hub.nango_connections WHERE connection_id = 'conn-ws-1'),
  1::bigint,
  'cloud_member with workspace:read reads workspace Nango connections via RLS'
);
RESET ROLE;

-- Denied member sees 0 rows under cloud_member RLS.
SELECT set_config('request.identity', '{"sub":"20000000-0000-4000-8000-000000000004","role":"cloud_member","shots_revision":"11","shots_session_id":"denied-session"}', true);
SET LOCAL ROLE cloud_member;
SELECT is(
  (SELECT count(*) FROM founder_hub.nango_connections WHERE connection_id = 'conn-ws-1'),
  0::bigint,
  'cloud_member without workspace:read sees zero workspace Nango connections'
);
RESET ROLE;

-- 6. Workspace-scoped Cloud API key & snapshot isolation.
SELECT set_config('request.identity', '{"role":"cloud_service"}', true);
SELECT * FROM founder_hub.set_cloud_api_enabled('20000000-0000-4000-8000-000000000002', true);
SELECT lives_ok($$
  SELECT * FROM founder_hub.create_workspace_shots_cloud_api_key(
    '20000000-0000-4000-8000-000000000002',
    '40000000-0000-4000-8000-000000000001',
    'Workspace Key',
    repeat('f', 64),
    'anl_ffffffff',
    'shots-rec-admin',
    'admin-session',
    '30000000-0000-4000-8000-000000000001'
  );
$$, 'create_workspace_shots_cloud_api_key pins key to authorized workspace');

SELECT is(
  (SELECT workspace_id FROM founder_hub.lookup_shots_cloud_api_key_scoped(repeat('f', 64))),
  '30000000-0000-4000-8000-000000000001'::uuid,
  'lookup_shots_cloud_api_key_scoped returns pinned workspace_id'
);

-- 7. Deleting account marks status = deleting and blocks shots_account_available.
SELECT lives_ok($$
  SELECT founder_hub.project_shots_account(
    jsonb_build_object(
      'accountUserId', '20000000-0000-4000-8000-000000000003',
      'status', 'deleting',
      'revision', '15'
    ),
    55
  );
$$, 'project_shots_account transitions deleting accounts and begins deletion');

SELECT ok(
  NOT founder_hub_private.shots_account_available('20000000-0000-4000-8000-000000000003'),
  'shots_account_available returns false for deleting account'
);

SELECT * FROM finish();
ROLLBACK;
