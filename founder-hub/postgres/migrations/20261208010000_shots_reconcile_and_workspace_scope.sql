-- Separate-DB Phase 3 mirror/reconcile extensions + Phase 2C workspace-scoped
-- Cloud API, Cloud MCP, and workspace-managed Nango connections.

-- 1. Mirror state & indexes for Shots change-feed reconciler.
ALTER TABLE founder_hub_private.shots_accounts
  ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'
  CHECK (status IN ('active', 'deleting', 'deleted'));

ALTER TABLE founder_hub_private.shots_workspaces
  ADD COLUMN IF NOT EXISTS valid_until timestamptz NULL;

CREATE INDEX IF NOT EXISTS shots_memberships_user_workspace_idx
  ON founder_hub_private.shots_memberships (user_id, workspace_id)
  INCLUDE (permissions);

CREATE INDEX IF NOT EXISTS shots_cloud_snapshot_sources_user_workspace_idx
  ON founder_hub_private.shots_cloud_snapshot_sources (user_id, workspace_id, session_id);

CREATE TABLE IF NOT EXISTS founder_hub_private.shots_sync_state (
  id text PRIMARY KEY CHECK (id = 'default'),
  cursor bigint NOT NULL DEFAULT 0,
  last_full_refresh timestamptz NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO founder_hub_private.shots_sync_state (id, cursor)
VALUES ('default', 0)
ON CONFLICT (id) DO NOTHING;

-- Decouple shots_account_available from Shots' public schema while remaining
-- fail-closed on deleting/deleted accounts.
CREATE OR REPLACE FUNCTION founder_hub_private.shots_account_available(p_user_id uuid)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = founder_hub, founder_hub_private, founder_hub_identity, pg_catalog
AS $$
  SELECT NOT EXISTS (
    SELECT 1 FROM founder_hub_private.deleted_accounts d WHERE d.user_id = p_user_id
  )
  AND NOT EXISTS (
    SELECT 1 FROM founder_hub_private.account_deletion_jobs j WHERE j.owner_user_id = p_user_id
  )
  AND NOT EXISTS (
    SELECT 1 FROM founder_hub_private.shots_accounts a
    WHERE a.user_id = p_user_id AND a.status <> 'active'
  );
$$;

REVOKE ALL ON FUNCTION founder_hub_private.shots_account_available(uuid) FROM PUBLIC, cloud_anonymous;
GRANT EXECUTE ON FUNCTION founder_hub_private.shots_account_available(uuid) TO cloud_member, cloud_service;

-- Set-returning SECURITY DEFINER helper so cloud_member RLS policies can perform
-- an indexable semi-join over shots_memberships without direct table privileges.
CREATE OR REPLACE FUNCTION founder_hub_private.shots_readable_workspace_ids(p_user_id uuid)
RETURNS TABLE (workspace_id uuid)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = founder_hub_private, pg_catalog
AS $$
  SELECT sm.workspace_id
  FROM founder_hub_private.shots_memberships AS sm
  WHERE sm.user_id = p_user_id
    AND 'workspace:read' = ANY(sm.permissions);
$$;

REVOKE ALL ON FUNCTION founder_hub_private.shots_readable_workspace_ids(uuid) FROM PUBLIC, cloud_anonymous;
GRANT EXECUTE ON FUNCTION founder_hub_private.shots_readable_workspace_ids(uuid) TO cloud_member, cloud_service;

CREATE OR REPLACE FUNCTION founder_hub.get_shots_sync_cursor()
RETURNS bigint
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = founder_hub, founder_hub_private, pg_catalog
AS $$
  SELECT COALESCE((SELECT cursor FROM founder_hub_private.shots_sync_state WHERE id = 'default'), 0);
$$;

CREATE OR REPLACE FUNCTION founder_hub.advance_shots_sync_cursor(p_cursor bigint)
RETURNS void
LANGUAGE sql
SECURITY DEFINER
SET search_path = founder_hub, founder_hub_private, pg_catalog
AS $$
  UPDATE founder_hub_private.shots_sync_state
  SET cursor = GREATEST(cursor, p_cursor),
      updated_at = now()
  WHERE id = 'default';
$$;

-- Split account/workspace projection helpers for the 30s change-feed reconciler.
-- Shares the 'shots_authority:' advisory lock namespace with project_shots_authority
-- and reuses founder_hub_private.project_shots_user so Shots users never trigger
-- legacy email-domain auto-join or lose their shots_accounts / profiles records.
CREATE OR REPLACE FUNCTION founder_hub.project_shots_account(
  p_snapshot jsonb,
  p_cursor bigint DEFAULT NULL
)
RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = founder_hub, founder_hub_private, founder_hub_identity, pg_catalog
AS $$
DECLARE
  v_account_id uuid := (p_snapshot->>'accountUserId')::uuid;
  v_shots_user_id text := NULLIF(p_snapshot->'user'->>'id', '');
  v_status text := COALESCE(NULLIF(p_snapshot->>'status', ''), 'active');
  v_revision bigint := COALESCE(NULLIF(p_snapshot->>'revision', ''), '0')::bigint;
  v_existing_rev bigint;
BEGIN
  IF v_account_id IS NULL THEN
    RAISE EXCEPTION 'accountUserId is required' USING ERRCODE = '22023';
  END IF;
  IF v_status NOT IN ('active', 'deleting', 'deleted') THEN
    RAISE EXCEPTION 'Invalid account status' USING ERRCODE = '22023';
  END IF;

  PERFORM pg_advisory_xact_lock(hashtextextended('shots_authority:' || v_account_id::text, 0));

  IF v_status = 'active' THEN
    IF v_shots_user_id IS NULL THEN
      RAISE EXCEPTION 'user.id is required for active account projection' USING ERRCODE = '22023';
    END IF;
    IF founder_hub_private.shots_account_available(v_account_id) THEN
      SELECT revision INTO v_existing_rev
      FROM founder_hub_private.shots_accounts
      WHERE user_id = v_account_id;
      v_revision := GREATEST(COALESCE(v_existing_rev, 0), v_revision);

      PERFORM founder_hub_private.project_shots_user(p_snapshot, v_revision);

      UPDATE founder_hub_private.shots_accounts
      SET status = 'active'
      WHERE user_id = v_account_id AND status IS DISTINCT FROM 'active';
    END IF;
  ELSE
    UPDATE founder_hub_private.shots_accounts
    SET status = v_status,
        revision = GREATEST(revision, v_revision)
    WHERE user_id = v_account_id
      AND (status IS DISTINCT FROM v_status OR revision < v_revision);

    IF EXISTS (SELECT 1 FROM founder_hub_identity.users WHERE id = v_account_id) THEN
      PERFORM founder_hub.begin_account_deletion(v_account_id);
    END IF;
  END IF;

  IF p_cursor IS NOT NULL THEN
    UPDATE founder_hub_private.shots_sync_state
    SET cursor = GREATEST(cursor, p_cursor),
        updated_at = now()
    WHERE id = 'default';
  END IF;
END;
$$;

CREATE OR REPLACE FUNCTION founder_hub.project_shots_workspace(
  p_snapshot jsonb,
  p_cursor bigint DEFAULT NULL
)
RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = founder_hub, founder_hub_private, founder_hub_identity, pg_catalog
AS $$
DECLARE
  v_workspace_id uuid := (p_snapshot->>'workspaceId')::uuid;
  v_org_id text := p_snapshot->>'organizationId';
  v_name text := COALESCE(NULLIF(p_snapshot->>'name', ''), 'Workspace');
  v_owner_id uuid := NULLIF(p_snapshot->>'ownerUserId', '')::uuid;
  v_deleted boolean := COALESCE((p_snapshot->>'deleted')::boolean, false);
  v_valid_until timestamptz := NULLIF(p_snapshot->>'validUntil', '')::timestamptz;
  v_features jsonb := COALESCE(p_snapshot->'features', '{}'::jsonb);
  v_revision bigint := COALESCE(NULLIF(p_snapshot->>'revision', ''), '0')::bigint;
  v_existing_ws founder_hub_private.shots_workspaces;
  v_lock_id uuid;
  v_owner_json jsonb;
  v_member jsonb;
  v_member_id uuid;
  v_member_rev bigint;
  v_permissions text[];
  v_members uuid[] := ARRAY[]::uuid[];
  v_active_members uuid[] := ARRAY[]::uuid[];
BEGIN
  IF v_workspace_id IS NULL OR v_org_id IS NULL THEN
    RAISE EXCEPTION 'workspaceId and organizationId are required' USING ERRCODE = '22023';
  END IF;

  -- Lock workspace + owner + all referenced member UUIDs in sorted order to match
  -- project_shots_authority and prevent cross-transaction deadlocks.
  FOR v_lock_id IN
    SELECT DISTINCT lock_uuid
    FROM (
      SELECT v_workspace_id AS lock_uuid
      UNION ALL
      SELECT v_owner_id WHERE v_owner_id IS NOT NULL
      UNION ALL
      SELECT (m->>'accountUserId')::uuid
      FROM jsonb_array_elements(COALESCE(p_snapshot->'members', '[]'::jsonb)) AS m
      WHERE NULLIF(m->>'accountUserId', '') IS NOT NULL
    ) AS ids
    ORDER BY lock_uuid
  LOOP
    PERFORM pg_advisory_xact_lock(hashtextextended('shots_authority:' || v_lock_id::text, 0));
  END LOOP;

  IF v_deleted THEN
    UPDATE founder_hub.workspaces
    SET deleted_at = COALESCE(deleted_at, now()),
        updated_at = now()
    WHERE id = v_workspace_id AND deleted_at IS NULL;

    UPDATE founder_hub.workspace_memberships
    SET deleted_at = COALESCE(deleted_at, now()),
        updated_at = now()
    WHERE workspace_id = v_workspace_id AND deleted_at IS NULL;

    DELETE FROM founder_hub_private.shots_memberships
    WHERE workspace_id = v_workspace_id;
  ELSE
    IF jsonb_typeof(p_snapshot->'members') IS DISTINCT FROM 'array' THEN
      RAISE EXCEPTION 'members array is required for active workspace projection' USING ERRCODE = '22023';
    END IF;
    IF v_owner_id IS NULL OR v_workspace_id = v_owner_id THEN
      RAISE EXCEPTION 'valid shared workspace ownerUserId is required' USING ERRCODE = '22023';
    END IF;

    SELECT * INTO v_existing_ws
    FROM founder_hub_private.shots_workspaces
    WHERE workspace_id = v_workspace_id;
    IF v_existing_ws.workspace_id IS NOT NULL THEN
      IF v_existing_ws.shots_organization_id <> v_org_id THEN
        RAISE EXCEPTION 'Shots workspace mismatch' USING ERRCODE = '42501';
      END IF;
      v_revision := GREATEST(v_existing_ws.revision, v_revision);
    ELSIF EXISTS (SELECT 1 FROM founder_hub.workspaces WHERE id = v_workspace_id) THEN
      RAISE EXCEPTION 'Existing workspace requires an explicit Shots identity migration' USING ERRCODE = '42501';
    END IF;

    -- Resolve owner identity payload (explicit `owner` field or matching member entry).
    v_owner_json := p_snapshot->'owner';
    IF v_owner_json IS NULL OR jsonb_typeof(v_owner_json) <> 'object' THEN
      SELECT m INTO v_owner_json
      FROM jsonb_array_elements(p_snapshot->'members') AS m
      WHERE NULLIF(m->>'accountUserId', '')::uuid = v_owner_id
      LIMIT 1;
    END IF;

    IF founder_hub_private.shots_account_available(v_owner_id) THEN
      IF v_owner_json IS NOT NULL AND NULLIF(v_owner_json->'user'->>'id', '') IS NOT NULL THEN
        SELECT GREATEST(COALESCE(sa.revision, 0), v_revision) INTO v_member_rev
        FROM founder_hub_private.shots_accounts sa
        WHERE sa.user_id = v_owner_id;
        PERFORM founder_hub_private.project_shots_user(v_owner_json, COALESCE(v_member_rev, v_revision));
      ELSIF NOT EXISTS (SELECT 1 FROM founder_hub_private.shots_accounts WHERE user_id = v_owner_id) THEN
        RAISE EXCEPTION 'owner identity payload is required for new workspace projection' USING ERRCODE = '22023';
      END IF;

      INSERT INTO founder_hub.workspaces (id, owner_user_id, kind, name)
      VALUES (v_workspace_id, v_owner_id, 'shared', v_name)
      ON CONFLICT (id) DO UPDATE
        SET owner_user_id = EXCLUDED.owner_user_id,
            name = EXCLUDED.name,
            deleted_at = NULL,
            updated_at = now()
        WHERE founder_hub.workspaces.owner_user_id IS DISTINCT FROM EXCLUDED.owner_user_id
           OR founder_hub.workspaces.name IS DISTINCT FROM EXCLUDED.name
           OR founder_hub.workspaces.deleted_at IS NOT NULL;
    ELSIF NOT EXISTS (SELECT 1 FROM founder_hub.workspaces WHERE id = v_workspace_id) THEN
      -- Owner is unavailable/deleting and workspace does not exist locally; skip projecting it.
      IF p_cursor IS NOT NULL THEN
        UPDATE founder_hub_private.shots_sync_state
        SET cursor = GREATEST(cursor, p_cursor),
            updated_at = now()
        WHERE id = 'default';
      END IF;
      RETURN;
    ELSE
      UPDATE founder_hub.workspaces
      SET name = v_name, deleted_at = NULL, updated_at = now()
      WHERE id = v_workspace_id
        AND (name IS DISTINCT FROM v_name OR deleted_at IS NOT NULL);
    END IF;

    INSERT INTO founder_hub_private.shots_workspaces (
      workspace_id, shots_organization_id, features, revision, valid_until
    )
    VALUES (v_workspace_id, v_org_id, v_features, v_revision, v_valid_until)
    ON CONFLICT (workspace_id) DO UPDATE
      SET features = EXCLUDED.features,
          revision = GREATEST(founder_hub_private.shots_workspaces.revision, EXCLUDED.revision),
          valid_until = EXCLUDED.valid_until
      WHERE founder_hub_private.shots_workspaces.features IS DISTINCT FROM EXCLUDED.features
         OR founder_hub_private.shots_workspaces.revision < EXCLUDED.revision
         OR founder_hub_private.shots_workspaces.valid_until IS DISTINCT FROM EXCLUDED.valid_until;

    FOR v_member IN
      SELECT m
      FROM jsonb_array_elements(p_snapshot->'members') AS m
      WHERE NULLIF(m->>'accountUserId', '') IS NOT NULL
      ORDER BY (m->>'accountUserId')::uuid
    LOOP
      IF jsonb_typeof(v_member->'permissions') IS DISTINCT FROM 'array' THEN
        RAISE EXCEPTION 'member permissions array is required' USING ERRCODE = '22023';
      END IF;

      v_member_id := (v_member->>'accountUserId')::uuid;
      CONTINUE WHEN NOT founder_hub_private.shots_account_available(v_member_id);

      IF NULLIF(v_member->'user'->>'id', '') IS NOT NULL THEN
        SELECT GREATEST(COALESCE(sa.revision, 0), v_revision) INTO v_member_rev
        FROM founder_hub_private.shots_accounts sa
        WHERE sa.user_id = v_member_id;
        PERFORM founder_hub_private.project_shots_user(v_member, COALESCE(v_member_rev, v_revision));
      ELSIF NOT EXISTS (SELECT 1 FROM founder_hub_private.shots_accounts WHERE user_id = v_member_id) THEN
        RAISE EXCEPTION 'member user.id is required for unprojected user' USING ERRCODE = '22023';
      END IF;

      SELECT COALESCE(array_agg(value), ARRAY[]::text[]) INTO v_permissions
      FROM jsonb_array_elements_text(v_member->'permissions');

      IF v_member_id = ANY(v_members) THEN
        RAISE EXCEPTION 'Duplicate Shots member' USING ERRCODE = '22023';
      END IF;
      v_members := array_append(v_members, v_member_id);

      INSERT INTO founder_hub_private.shots_memberships (workspace_id, user_id, permissions)
      VALUES (v_workspace_id, v_member_id, v_permissions)
      ON CONFLICT (workspace_id, user_id) DO UPDATE
        SET permissions = EXCLUDED.permissions
        WHERE founder_hub_private.shots_memberships.permissions IS DISTINCT FROM EXCLUDED.permissions;

      IF 'workspace:read' = ANY(v_permissions) THEN
        v_active_members := array_append(v_active_members, v_member_id);
        INSERT INTO founder_hub.workspace_memberships (workspace_id, user_id, role)
        VALUES (
          v_workspace_id,
          v_member_id,
          CASE WHEN v_member->>'role' IN ('owner', 'admin') THEN v_member->>'role' ELSE 'member' END
        )
        ON CONFLICT (workspace_id, user_id) DO UPDATE
          SET role = EXCLUDED.role,
              deleted_at = NULL,
              updated_at = now()
          WHERE founder_hub.workspace_memberships.role IS DISTINCT FROM EXCLUDED.role
             OR founder_hub.workspace_memberships.deleted_at IS NOT NULL;
      END IF;
    END LOOP;

    DELETE FROM founder_hub_private.shots_memberships sm
    WHERE sm.workspace_id = v_workspace_id
      AND NOT (sm.user_id = ANY(v_members));

    UPDATE founder_hub.workspace_memberships wm
    SET deleted_at = now(),
        updated_at = now()
    WHERE wm.workspace_id = v_workspace_id
      AND wm.deleted_at IS NULL
      AND NOT (wm.user_id = ANY(v_active_members));
  END IF;

  IF p_cursor IS NOT NULL THEN
    UPDATE founder_hub_private.shots_sync_state
    SET cursor = GREATEST(cursor, p_cursor),
        updated_at = now()
    WHERE id = 'default';
  END IF;
END;
$$;

CREATE OR REPLACE FUNCTION founder_hub.list_account_deletion_blockers(p_account_user_id uuid)
RETURNS TABLE (workspace_id text, organization_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = founder_hub, founder_hub_private, pg_catalog
AS $$
  SELECT DISTINCT sw.workspace_id::text, sw.shots_organization_id
  FROM founder_hub.session_share_attachment_objects a
  JOIN founder_hub.session_shares s ON s.id = a.share_id
  JOIN founder_hub.workspaces w ON w.id = s.workspace_id
  JOIN founder_hub_private.shots_workspaces sw ON sw.workspace_id = w.id
  WHERE a.owner_user_id = p_account_user_id
    AND w.owner_user_id <> p_account_user_id
    AND a.state <> 'deleting';
$$;

REVOKE ALL ON FUNCTION
  founder_hub.get_shots_sync_cursor(),
  founder_hub.advance_shots_sync_cursor(bigint),
  founder_hub.project_shots_account(jsonb, bigint),
  founder_hub.project_shots_workspace(jsonb, bigint),
  founder_hub.list_account_deletion_blockers(uuid)
  FROM PUBLIC;
GRANT EXECUTE ON FUNCTION
  founder_hub.get_shots_sync_cursor(),
  founder_hub.advance_shots_sync_cursor(bigint),
  founder_hub.project_shots_account(jsonb, bigint),
  founder_hub.project_shots_workspace(jsonb, bigint),
  founder_hub.list_account_deletion_blockers(uuid)
  TO cloud_service;

-- 2. Workspace-scoped Cloud API keys.
ALTER TABLE founder_hub.api_keys
  ADD COLUMN IF NOT EXISTS workspace_id uuid NULL REFERENCES founder_hub.workspaces(id) ON DELETE CASCADE;

-- Partial index without revoked_at filter covers both active lookups and FK ON DELETE CASCADE.
CREATE INDEX IF NOT EXISTS api_keys_workspace_idx
  ON founder_hub.api_keys (workspace_id, created_at DESC)
  WHERE workspace_id IS NOT NULL;

-- 3. Workspace-managed Nango connections (NULL = personal, non-NULL = workspace-managed).
ALTER TABLE founder_hub.nango_connections
  ADD COLUMN IF NOT EXISTS workspace_id uuid NULL REFERENCES founder_hub.workspaces(id) ON DELETE CASCADE;

-- Allow workspace-managed connections to survive if the creating admin deletes their personal account.
ALTER TABLE founder_hub.nango_connections
  ALTER COLUMN user_id DROP NOT NULL;

DO $$
DECLARE
  v_constraint text;
BEGIN
  SELECT tc.constraint_name INTO v_constraint
  FROM information_schema.table_constraints tc
  JOIN information_schema.key_column_usage kcu
    ON tc.constraint_name = kcu.constraint_name
   AND tc.table_schema = kcu.table_schema
  WHERE tc.table_schema = 'founder_hub'
    AND tc.table_name = 'nango_connections'
    AND tc.constraint_type = 'FOREIGN KEY'
    AND kcu.column_name = 'user_id'
  LIMIT 1;
  IF v_constraint IS NOT NULL THEN
    EXECUTE format('ALTER TABLE founder_hub.nango_connections DROP CONSTRAINT %I', v_constraint);
    ALTER TABLE founder_hub.nango_connections
      ADD CONSTRAINT nango_connections_user_id_fkey
      FOREIGN KEY (user_id) REFERENCES founder_hub_identity.users(id) ON DELETE SET NULL;
  END IF;
END;
$$;

CREATE INDEX IF NOT EXISTS nango_connections_workspace_integration_idx
  ON founder_hub.nango_connections (workspace_id, integration_id)
  WHERE workspace_id IS NOT NULL;

DROP POLICY IF EXISTS nango_connections_select_owner ON founder_hub.nango_connections;
DROP POLICY IF EXISTS nango_connections_select_member ON founder_hub.nango_connections;
CREATE POLICY nango_connections_select_member
  ON founder_hub.nango_connections
  FOR SELECT
  TO cloud_member
  USING (
    (workspace_id IS NULL AND user_id = (SELECT founder_hub_identity.user_id()))
    OR (
      workspace_id IS NOT NULL
      AND workspace_id IN (
        SELECT w.workspace_id
        FROM founder_hub_private.shots_readable_workspace_ids((SELECT founder_hub_identity.user_id())) AS w
      )
    )
  );

DROP POLICY IF EXISTS shots_nango_connections_identity ON founder_hub.nango_connections;
CREATE POLICY shots_nango_connections_identity
  ON founder_hub.nango_connections
  AS RESTRICTIVE
  FOR ALL
  TO cloud_member
  USING (
    (SELECT founder_hub_private.shots_allows(
      (SELECT founder_hub_identity.user_id()),
      (SELECT founder_hub_identity.user_id()),
      'workspace:read'
    ))
  )
  WITH CHECK (
    (SELECT founder_hub_private.shots_allows(
      (SELECT founder_hub_identity.user_id()),
      (SELECT founder_hub_identity.user_id()),
      'workspace:read'
    ))
  );

CREATE OR REPLACE FUNCTION founder_hub.upsert_workspace_nango_connection(
  p_user_id uuid,
  p_workspace_id uuid,
  p_integration_id text,
  p_connection_id text,
  p_provider text,
  p_is_refresh boolean DEFAULT false
)
RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = founder_hub, founder_hub_private, founder_hub_identity, pg_catalog
AS $$
BEGIN
  IF p_workspace_id IS NOT NULL AND p_is_refresh THEN
    UPDATE founder_hub.nango_connections
    SET provider = p_provider,
        status = 'connected',
        last_error_type = NULL,
        last_error_description = NULL,
        last_error_at = NULL,
        updated_at = now()
    WHERE workspace_id = p_workspace_id
      AND integration_id = p_integration_id
      AND connection_id = p_connection_id;
    IF FOUND THEN
      RETURN;
    END IF;
  END IF;

  IF p_workspace_id IS NOT NULL THEN
    -- Explicit fail-closed membership check (never falls back to legacy non-Shots allow).
    IF NOT founder_hub_private.shots_account_available(p_user_id)
      OR NOT EXISTS (
        SELECT 1
        FROM founder_hub_private.shots_memberships sm
        WHERE sm.user_id = p_user_id
          AND sm.workspace_id = p_workspace_id
          AND 'workspace:read' = ANY(sm.permissions)
          AND 'connection:manage' = ANY(sm.permissions)
      )
    THEN
      RAISE EXCEPTION 'permission denied for workspace connection' USING ERRCODE = '42501';
    END IF;
  END IF;

  INSERT INTO founder_hub.nango_connections (
    user_id, workspace_id, integration_id, connection_id, provider, status, updated_at
  )
  VALUES (
    p_user_id, p_workspace_id, p_integration_id, p_connection_id, p_provider, 'connected', now()
  )
  ON CONFLICT (integration_id, connection_id) DO UPDATE
    SET provider = EXCLUDED.provider,
        status = 'connected',
        last_error_type = NULL,
        last_error_description = NULL,
        last_error_at = NULL,
        updated_at = now()
    WHERE founder_hub.nango_connections.workspace_id IS NOT DISTINCT FROM EXCLUDED.workspace_id
      AND (
        founder_hub.nango_connections.workspace_id IS NOT NULL
        OR founder_hub.nango_connections.user_id = EXCLUDED.user_id
      );

  IF NOT FOUND THEN
    RAISE EXCEPTION 'connection ownership conflict' USING ERRCODE = '42501';
  END IF;
END;
$$;

CREATE OR REPLACE FUNCTION founder_hub.delete_nango_connection_for_user(
  p_user_id uuid,
  p_workspace_id uuid,
  p_integration_id text,
  p_connection_id text
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = founder_hub, founder_hub_private, founder_hub_identity, pg_catalog
AS $$
DECLARE
  v_deleted integer;
BEGIN
  IF p_workspace_id IS NOT NULL THEN
    -- Explicit fail-closed membership check (never falls back to legacy non-Shots allow).
    IF NOT founder_hub_private.shots_account_available(p_user_id)
      OR NOT EXISTS (
        SELECT 1
        FROM founder_hub_private.shots_memberships sm
        WHERE sm.user_id = p_user_id
          AND sm.workspace_id = p_workspace_id
          AND 'workspace:read' = ANY(sm.permissions)
          AND 'connection:manage' = ANY(sm.permissions)
      )
    THEN
      RAISE EXCEPTION 'permission denied for workspace connection' USING ERRCODE = '42501';
    END IF;
    DELETE FROM founder_hub.nango_connections
    WHERE workspace_id = p_workspace_id
      AND integration_id = p_integration_id
      AND connection_id = p_connection_id;
  ELSE
    DELETE FROM founder_hub.nango_connections
    WHERE workspace_id IS NULL
      AND user_id = p_user_id
      AND integration_id = p_integration_id
      AND connection_id = p_connection_id;
  END IF;
  GET DIAGNOSTICS v_deleted = ROW_COUNT;
  RETURN v_deleted > 0;
END;
$$;

REVOKE ALL ON FUNCTION founder_hub.upsert_workspace_nango_connection(uuid, uuid, text, text, text, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION founder_hub.upsert_workspace_nango_connection(uuid, uuid, text, text, text, boolean) TO cloud_service;
REVOKE ALL ON FUNCTION founder_hub.delete_nango_connection_for_user(uuid, uuid, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION founder_hub.delete_nango_connection_for_user(uuid, uuid, text, text) TO cloud_service;

-- 4. Workspace-scoped Cloud API & Cloud MCP RPCs + $14/mo founder_hub:pro entitlement support.
-- Preserves the legacy Stripe fallback branch for non-Shots accounts so legacy pgTAP suites remain intact.
CREATE OR REPLACE FUNCTION founder_hub_private.cloud_api_user_has_pro(p_user_id uuid)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT CASE WHEN EXISTS (SELECT 1 FROM founder_hub_private.shots_accounts WHERE user_id = p_user_id)
  THEN EXISTS (
    SELECT 1 FROM founder_hub_private.shots_memberships AS membership
    JOIN founder_hub_private.shots_workspaces AS workspace ON workspace.workspace_id = membership.workspace_id
    WHERE membership.user_id = p_user_id
      AND 'workspace:read' = ANY(membership.permissions)
      AND (
        workspace.features->'founder_hub:pro' = 'true'::jsonb
        OR workspace.features->'workspace:paid' = 'true'::jsonb
      )
  ) ELSE (
    EXISTS (
      SELECT 1 FROM founder_hub.profiles AS profile
      JOIN stripe.active_entitlements AS entitlement ON entitlement.customer = profile.stripe_customer_id
      WHERE profile.id = p_user_id AND entitlement.lookup_key = 'hyprnote_pro'
    ) OR EXISTS (
      SELECT 1 FROM founder_hub.profiles AS profile
      JOIN stripe.subscriptions AS subscription ON subscription.customer = profile.stripe_customer_id
      WHERE profile.id = p_user_id AND subscription.status = 'trialing'
        AND (subscription.trial_end #>> '{}')::bigint > extract(epoch FROM now())::bigint
    ) OR EXISTS (
      SELECT 1 FROM founder_hub.workspace_memberships AS membership
      JOIN founder_hub.workspaces AS workspace ON workspace.id = membership.workspace_id
      JOIN stripe.active_entitlements AS entitlement ON entitlement.customer = workspace.stripe_customer_id
      WHERE membership.user_id = p_user_id AND membership.deleted_at IS NULL
        AND workspace.deleted_at IS NULL AND entitlement.lookup_key = 'hyprnote_pro'
    ) OR EXISTS (
      SELECT 1 FROM founder_hub.workspace_memberships AS membership
      JOIN founder_hub.workspaces AS workspace ON workspace.id = membership.workspace_id
      JOIN stripe.subscriptions AS subscription ON subscription.customer = workspace.stripe_customer_id
      WHERE membership.user_id = p_user_id AND membership.deleted_at IS NULL
        AND workspace.deleted_at IS NULL AND subscription.status = 'trialing'
        AND (subscription.trial_end #>> '{}')::bigint > extract(epoch FROM now())::bigint
    )
  ) END;
$$;

CREATE OR REPLACE FUNCTION founder_hub.create_workspace_shots_cloud_api_key(
  p_actor_user_id uuid,
  p_id uuid,
  p_name text,
  p_key_hash text,
  p_key_prefix text,
  p_shots_user_id text,
  p_shots_session_id text,
  p_workspace_id uuid DEFAULT NULL
)
RETURNS TABLE (
  id uuid,
  name text,
  key_prefix text,
  created_at timestamptz,
  last_used_at timestamptz,
  workspace_id uuid
)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
BEGIN
  IF p_workspace_id IS NOT NULL
    AND NOT founder_hub_private.shots_cloud_workspace_allows(p_actor_user_id, p_workspace_id, 'workspace:read') THEN
    RAISE EXCEPTION 'workspace permission required for API key' USING ERRCODE = '42501';
  END IF;

  PERFORM founder_hub.create_shots_cloud_api_key(
    p_actor_user_id, p_id, p_name, p_key_hash, p_key_prefix, p_shots_user_id, p_shots_session_id
  );

  IF p_workspace_id IS NOT NULL THEN
    UPDATE founder_hub.api_keys
    SET workspace_id = p_workspace_id
    WHERE founder_hub.api_keys.id = p_id AND founder_hub.api_keys.user_id = p_actor_user_id;
  END IF;

  RETURN QUERY
  SELECT k.id, k.name, k.key_prefix, k.created_at, k.last_used_at, k.workspace_id
  FROM founder_hub.api_keys AS k
  WHERE k.id = p_id;
END;
$$;

CREATE OR REPLACE FUNCTION founder_hub.list_workspace_cloud_api_keys(p_actor_user_id uuid)
RETURNS TABLE (
  id uuid,
  name text,
  key_prefix text,
  created_at timestamptz,
  last_used_at timestamptz,
  workspace_id uuid
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT k.id, k.name, k.key_prefix, k.created_at, k.last_used_at, k.workspace_id
  FROM founder_hub.api_keys AS k
  WHERE k.user_id = p_actor_user_id
    AND k.revoked_at IS NULL
  ORDER BY k.created_at DESC;
$$;

CREATE OR REPLACE FUNCTION founder_hub.lookup_shots_cloud_api_key_scoped(p_key_hash text)
RETURNS TABLE (
  user_id uuid,
  shots_user_id text,
  shots_session_id text,
  workspace_id uuid
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT key.user_id, binding.shots_user_id, binding.shots_session_id, key.workspace_id
  FROM founder_hub.api_keys AS key
  JOIN founder_hub_private.shots_api_key_bindings AS binding ON binding.key_id = key.id
  JOIN founder_hub_private.shots_accounts AS account
    ON account.user_id = key.user_id AND account.shots_user_id = binding.shots_user_id
  WHERE key.key_hash = p_key_hash AND key.revoked_at IS NULL;
$$;

CREATE OR REPLACE FUNCTION founder_hub.list_workspace_cloud_api_snapshots(
  p_user_id uuid,
  p_workspace_id uuid DEFAULT NULL,
  p_query text DEFAULT NULL,
  p_series_id text DEFAULT NULL,
  p_limit integer DEFAULT 21,
  p_offset integer DEFAULT 0
)
RETURNS TABLE (content_json jsonb)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT snapshot.content_json
  FROM founder_hub.api_session_snapshots AS snapshot
  JOIN founder_hub_private.shots_cloud_snapshot_sources AS source
    ON source.user_id = snapshot.user_id AND source.session_id = snapshot.session_id
  WHERE snapshot.user_id = p_user_id
    AND (p_workspace_id IS NULL OR source.workspace_id = p_workspace_id)
    AND (
      source.workspace_id = p_user_id
      OR source.workspace_id IN (
        SELECT m.workspace_id
        FROM founder_hub_private.shots_memberships AS m
        WHERE m.user_id = p_user_id
          AND 'workspace:read' = ANY(m.permissions)
          AND 'artifact:read' = ANY(m.permissions)
      )
    )
    AND (
      NULLIF(btrim(p_query), '') IS NULL
      OR strpos(lower(snapshot.title), lower(btrim(p_query))) > 0
      OR strpos(lower(snapshot.session_id), lower(btrim(p_query))) > 0
    )
    AND (NULLIF(btrim(p_series_id), '') IS NULL OR snapshot.series_id = btrim(p_series_id))
  ORDER BY COALESCE(NULLIF(snapshot.started_at, ''), NULLIF(snapshot.content_json ->> 'created_at', '')) DESC NULLS LAST,
    snapshot.created_at DESC, snapshot.session_id DESC
  LIMIT greatest(1, least(p_limit, 201)) OFFSET greatest(p_offset, 0);
$$;

CREATE OR REPLACE FUNCTION founder_hub.read_workspace_cloud_api_snapshot(
  p_user_id uuid,
  p_session_id text,
  p_workspace_id uuid DEFAULT NULL
)
RETURNS TABLE (content_json jsonb)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT snapshot.content_json
  FROM founder_hub.api_session_snapshots AS snapshot
  JOIN founder_hub_private.shots_cloud_snapshot_sources AS source
    ON source.user_id = snapshot.user_id AND source.session_id = snapshot.session_id
  WHERE snapshot.user_id = p_user_id
    AND snapshot.session_id = p_session_id
    AND (p_workspace_id IS NULL OR source.workspace_id = p_workspace_id)
    AND (
      source.workspace_id = p_user_id
      OR source.workspace_id IN (
        SELECT m.workspace_id
        FROM founder_hub_private.shots_memberships AS m
        WHERE m.user_id = p_user_id
          AND 'workspace:read' = ANY(m.permissions)
          AND 'artifact:read' = ANY(m.permissions)
      )
    );
$$;

REVOKE ALL ON FUNCTION
  founder_hub.create_workspace_shots_cloud_api_key(uuid, uuid, text, text, text, text, text, uuid),
  founder_hub.list_workspace_cloud_api_keys(uuid),
  founder_hub.lookup_shots_cloud_api_key_scoped(text),
  founder_hub.list_workspace_cloud_api_snapshots(uuid, uuid, text, text, integer, integer),
  founder_hub.read_workspace_cloud_api_snapshot(uuid, text, uuid)
  FROM PUBLIC;
GRANT EXECUTE ON FUNCTION
  founder_hub.create_workspace_shots_cloud_api_key(uuid, uuid, text, text, text, text, text, uuid),
  founder_hub.list_workspace_cloud_api_keys(uuid),
  founder_hub.lookup_shots_cloud_api_key_scoped(text),
  founder_hub.list_workspace_cloud_api_snapshots(uuid, uuid, text, text, integer, integer),
  founder_hub.read_workspace_cloud_api_snapshot(uuid, text, uuid)
  TO cloud_service;
