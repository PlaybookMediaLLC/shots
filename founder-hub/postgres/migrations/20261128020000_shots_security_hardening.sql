-- Phase 2 PostgreSQL security & concurrency hardening:
-- - BUG-061: Add RESTRICTIVE Shots RLS policies on nango_connections, transcription_jobs, sync_devices;
--   scope sync_devices policies explicitly TO cloud_member.
-- - BUG-062 & BUG-031: Fix upsert_nango_connection / delete_nango_connection grants,
--   guard unavailable owner in project_shots_authority, and replace global advisory lock
--   with sorted per-entity advisory locks + unchanged-revision fast path.
-- - BUG-070: Ignore soft-deleted workspace memberships in shots_share_allows.
-- - BUG-071: Enforce require_shots_permission in set_workspace_share_slug and emit
--   team.custom_subdomain for eligible Shots plans in workspace_capabilities.

-- BUG-061: Restrictive Shots permission boundary policies
DROP POLICY IF EXISTS shots_nango_connections_identity ON founder_hub.nango_connections;
CREATE POLICY shots_nango_connections_identity
  ON founder_hub.nango_connections
  AS RESTRICTIVE
  FOR ALL
  TO cloud_member
  USING (
    founder_hub_private.shots_allows(
      (SELECT founder_hub_identity.user_id()),
      (SELECT founder_hub_identity.user_id()),
      'workspace:read'
    )
  )
  WITH CHECK (
    founder_hub_private.shots_allows(
      (SELECT founder_hub_identity.user_id()),
      (SELECT founder_hub_identity.user_id()),
      'workspace:read'
    )
  );

DROP POLICY IF EXISTS shots_transcription_jobs_identity ON founder_hub.transcription_jobs;
CREATE POLICY shots_transcription_jobs_identity
  ON founder_hub.transcription_jobs
  AS RESTRICTIVE
  FOR ALL
  TO cloud_member
  USING (
    founder_hub_private.shots_allows(
      (SELECT founder_hub_identity.user_id()),
      (SELECT founder_hub_identity.user_id()),
      'workspace:read'
    )
  )
  WITH CHECK (
    founder_hub_private.shots_allows(
      (SELECT founder_hub_identity.user_id()),
      (SELECT founder_hub_identity.user_id()),
      'workspace:read'
    )
  );

DROP POLICY IF EXISTS "Users can view their own sync devices" ON founder_hub.sync_devices;
CREATE POLICY "Users can view their own sync devices"
  ON founder_hub.sync_devices
  FOR SELECT
  TO cloud_member
  USING ((SELECT founder_hub_identity.user_id()) = user_id);

DROP POLICY IF EXISTS "Users can remove their own sync devices" ON founder_hub.sync_devices;
CREATE POLICY "Users can remove their own sync devices"
  ON founder_hub.sync_devices
  FOR DELETE
  TO cloud_member
  USING ((SELECT founder_hub_identity.user_id()) = user_id);

DROP POLICY IF EXISTS shots_sync_devices_identity ON founder_hub.sync_devices;
CREATE POLICY shots_sync_devices_identity
  ON founder_hub.sync_devices
  AS RESTRICTIVE
  FOR ALL
  TO cloud_member
  USING (
    founder_hub_private.shots_allows(
      (SELECT founder_hub_identity.user_id()),
      (SELECT founder_hub_identity.user_id()),
      'workspace:read'
    )
  )
  WITH CHECK (
    founder_hub_private.shots_allows(
      (SELECT founder_hub_identity.user_id()),
      (SELECT founder_hub_identity.user_id()),
      'workspace:read'
    )
  );

-- BUG-070: Only active (non-deleted) workspace memberships cap guest/public share access
CREATE OR REPLACE FUNCTION founder_hub_private.shots_share_allows(
  p_user_id uuid,
  p_source_workspace_id uuid,
  p_general_workspace_id uuid,
  p_permission text
)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT founder_hub_private.shots_allows(p_user_id, p_user_id, 'workspace:read') AND NOT EXISTS (
    SELECT 1 FROM founder_hub_private.shots_workspaces AS workspace
    WHERE workspace.workspace_id = ANY(ARRAY[p_source_workspace_id, p_general_workspace_id])
      AND (
        EXISTS (
          SELECT 1 FROM founder_hub_private.shots_memberships AS member
          WHERE member.workspace_id = workspace.workspace_id
            AND member.user_id = p_user_id
        )
        OR EXISTS (
          SELECT 1 FROM founder_hub.workspace_memberships AS member
          WHERE member.workspace_id = workspace.workspace_id
            AND member.user_id = p_user_id
            AND member.deleted_at IS NULL
        )
      )
      AND NOT founder_hub_private.shots_allows(p_user_id, workspace.workspace_id, p_permission)
  );
$$;

-- BUG-031 & BUG-062: Per-entity advisory locks + fast path + unavailable owner guard
CREATE OR REPLACE FUNCTION founder_hub.project_shots_authority(p_snapshot jsonb)
RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_revision bigint := (p_snapshot->>'revision')::bigint;
  v_actor uuid := (p_snapshot->>'accountUserId')::uuid;
  v_workspace jsonb;
  v_member jsonb;
  v_workspace_id uuid;
  v_owner_id uuid;
  v_member_id uuid;
  v_permissions text[];
  v_members uuid[];
  v_active_members uuid[];
  v_workspaces uuid[] := ARRAY[]::uuid[];
  v_lock_id uuid;
  v_previous founder_hub_private.shots_workspaces;
  v_actor_account founder_hub_private.shots_accounts;
BEGIN
  IF v_revision IS NULL OR v_revision < 0 OR v_actor IS NULL OR jsonb_typeof(p_snapshot->'workspaces') <> 'array'
    OR (p_snapshot->>'expiresAt')::timestamptz <= now() THEN
    RAISE EXCEPTION 'Invalid Shots snapshot' USING ERRCODE = '22023';
  END IF;

  -- Collect and validate workspace IDs so we can acquire deterministic sorted per-entity locks
  -- instead of serializing all tenants behind a single global advisory lock.
  FOR v_workspace IN SELECT value FROM jsonb_array_elements(p_snapshot->'workspaces') LOOP
    v_workspace_id := (v_workspace->>'workspaceId')::uuid;
    IF v_workspace_id IS NULL OR v_workspace_id = v_actor OR v_workspace_id = ANY(v_workspaces) THEN
      RAISE EXCEPTION 'Invalid Shots workspace identity' USING ERRCODE = '22023';
    END IF;
    v_workspaces := array_append(v_workspaces, v_workspace_id);
  END LOOP;

  -- Fast path: if actor and every referenced workspace are already projected at this exact revision
  -- with no membership count mismatch, skip acquiring write locks.
  SELECT * INTO v_actor_account FROM founder_hub_private.shots_accounts WHERE user_id = v_actor;
  IF FOUND AND v_actor_account.revision = v_revision
    AND NOT EXISTS (
      SELECT 1 FROM unnest(v_workspaces) AS wid
      LEFT JOIN founder_hub_private.shots_workspaces AS sw ON sw.workspace_id = wid
      WHERE sw.workspace_id IS NULL OR sw.revision <> v_revision
    )
    AND NOT EXISTS (
      SELECT 1 FROM founder_hub_private.shots_memberships
      WHERE user_id = v_actor AND NOT workspace_id = ANY(v_workspaces)
    )
  THEN
    RETURN;
  END IF;

  FOR v_lock_id IN
    SELECT DISTINCT lock_uuid
    FROM unnest(array_append(v_workspaces, v_actor)) AS lock_uuid
    ORDER BY lock_uuid
  LOOP
    PERFORM pg_advisory_xact_lock(hashtextextended('shots_authority:' || v_lock_id::text, 0));
  END LOOP;

  PERFORM founder_hub_private.project_shots_user(p_snapshot, v_revision);
  FOR v_workspace IN SELECT value FROM jsonb_array_elements(p_snapshot->'workspaces') LOOP
    v_workspace_id := (v_workspace->>'workspaceId')::uuid;
    SELECT * INTO v_previous FROM founder_hub_private.shots_workspaces WHERE workspace_id = v_workspace_id;
    IF v_previous.workspace_id IS NOT NULL THEN
      IF v_previous.shots_organization_id <> v_workspace->>'organizationId' THEN
        RAISE EXCEPTION 'Shots workspace mismatch' USING ERRCODE = '42501';
      END IF;
      IF v_previous.revision > v_revision THEN
        RAISE EXCEPTION 'Stale Shots authority' USING ERRCODE = '40001';
      END IF;
    ELSIF EXISTS (SELECT 1 FROM founder_hub.workspaces WHERE id = v_workspace_id) THEN
      RAISE EXCEPTION 'Existing workspace requires an explicit Shots identity migration' USING ERRCODE = '42501';
    END IF;

    v_owner_id := (v_workspace->>'ownerUserId')::uuid;
    IF v_owner_id <> (v_workspace->'owner'->>'accountUserId')::uuid THEN
      RAISE EXCEPTION 'Invalid Shots workspace owner' USING ERRCODE = '22023';
    END IF;

    IF founder_hub_private.shots_account_available(v_owner_id) THEN
      PERFORM founder_hub_private.project_shots_user(v_workspace->'owner', v_revision);
      INSERT INTO founder_hub.workspaces (id, owner_user_id, kind, name)
      VALUES (v_workspace_id, v_owner_id, 'shared', v_workspace->>'name')
      ON CONFLICT (id) DO UPDATE SET
        owner_user_id = EXCLUDED.owner_user_id,
        name = EXCLUDED.name,
        deleted_at = NULL,
        updated_at = now()
      WHERE founder_hub.workspaces.owner_user_id IS DISTINCT FROM EXCLUDED.owner_user_id
        OR founder_hub.workspaces.name IS DISTINCT FROM EXCLUDED.name
        OR founder_hub.workspaces.deleted_at IS NOT NULL;
    ELSIF NOT EXISTS (SELECT 1 FROM founder_hub.workspaces WHERE id = v_workspace_id) THEN
      -- Owner is unavailable/deleting and workspace does not exist locally; skip projecting this workspace.
      CONTINUE;
    ELSE
      UPDATE founder_hub.workspaces
      SET name = v_workspace->>'name', deleted_at = NULL, updated_at = now()
      WHERE id = v_workspace_id
        AND (name IS DISTINCT FROM (v_workspace->>'name') OR deleted_at IS NOT NULL);
    END IF;

    INSERT INTO founder_hub_private.shots_workspaces (workspace_id, shots_organization_id, features, revision)
    VALUES (v_workspace_id, v_workspace->>'organizationId', v_workspace->'features', v_revision)
    ON CONFLICT (workspace_id) DO UPDATE SET
      features = EXCLUDED.features,
      revision = EXCLUDED.revision
    WHERE founder_hub_private.shots_workspaces.features IS DISTINCT FROM EXCLUDED.features
      OR founder_hub_private.shots_workspaces.revision IS DISTINCT FROM EXCLUDED.revision;

    v_members := ARRAY[]::uuid[];
    v_active_members := ARRAY[]::uuid[];
    FOR v_member IN SELECT value FROM jsonb_array_elements(v_workspace->'members') LOOP
      -- A pre-deletion snapshot may still contain a departing teammate.
      CONTINUE WHEN NOT founder_hub_private.shots_account_available((v_member->>'accountUserId')::uuid);
      PERFORM founder_hub_private.project_shots_user(v_member, v_revision);
      v_member_id := (v_member->>'accountUserId')::uuid;
      SELECT COALESCE(array_agg(value), ARRAY[]::text[]) INTO v_permissions
      FROM jsonb_array_elements_text(v_member->'permissions');
      IF v_member_id = ANY(v_members) THEN
        RAISE EXCEPTION 'Duplicate Shots member' USING ERRCODE = '22023';
      END IF;
      v_members := array_append(v_members, v_member_id);
      INSERT INTO founder_hub_private.shots_memberships (workspace_id, user_id, permissions)
      VALUES (v_workspace_id, v_member_id, v_permissions)
      ON CONFLICT (workspace_id, user_id) DO UPDATE SET permissions = EXCLUDED.permissions
      WHERE founder_hub_private.shots_memberships.permissions IS DISTINCT FROM EXCLUDED.permissions;
      IF NOT 'workspace:read' = ANY(v_permissions) THEN CONTINUE; END IF;
      v_active_members := array_append(v_active_members, v_member_id);
      INSERT INTO founder_hub.workspace_memberships (workspace_id, user_id, role)
      VALUES (
        v_workspace_id,
        v_member_id,
        CASE WHEN v_member->>'role' IN ('owner', 'admin') THEN v_member->>'role' ELSE 'member' END
      )
      ON CONFLICT (workspace_id, user_id) DO UPDATE SET
        role = EXCLUDED.role,
        deleted_at = NULL,
        updated_at = now()
      WHERE founder_hub.workspace_memberships.role IS DISTINCT FROM EXCLUDED.role
        OR founder_hub.workspace_memberships.deleted_at IS NOT NULL;
    END LOOP;
    IF NOT v_actor = ANY(v_members) THEN
      RAISE EXCEPTION 'Actor missing from Shots roster' USING ERRCODE = '42501';
    END IF;
    UPDATE founder_hub.workspace_memberships SET deleted_at = now(), updated_at = now()
    WHERE workspace_id = v_workspace_id AND NOT user_id = ANY(v_active_members) AND deleted_at IS NULL;
    DELETE FROM founder_hub_private.shots_memberships
    WHERE workspace_id = v_workspace_id AND NOT user_id = ANY(v_members);
  END LOOP;

  UPDATE founder_hub.workspace_memberships SET deleted_at = now(), updated_at = now()
  WHERE user_id = v_actor
    AND workspace_id IN (SELECT workspace_id FROM founder_hub_private.shots_workspaces)
    AND NOT workspace_id = ANY(v_workspaces)
    AND deleted_at IS NULL;
  DELETE FROM founder_hub_private.shots_memberships
  WHERE user_id = v_actor AND NOT workspace_id = ANY(v_workspaces);
END;
$$;

-- BUG-062: Align upsert_nango_connection / delete_nango_connection permissions with Shots boundary
CREATE OR REPLACE FUNCTION founder_hub.upsert_nango_connection(
  p_user_id uuid,
  p_integration_id text,
  p_connection_id text,
  p_provider text
)
RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_claims jsonb := founder_hub_identity.claims();
  v_is_service boolean := (v_claims->>'role') = 'cloud_service';
BEGIN
  IF NOT v_is_service THEN
    IF founder_hub_identity.user_id() IS NULL
      OR founder_hub_identity.user_id() <> p_user_id
      OR NOT founder_hub_private.shots_allows(p_user_id, p_user_id, 'workspace:read')
    THEN
      RAISE EXCEPTION 'Not authorized to write this Nango connection' USING ERRCODE = '42501';
    END IF;
  END IF;
  IF p_integration_id NOT IN ('hubspot', 'attio', 'salesforce', 'pipedrive', 'close')
    OR p_connection_id IS NULL OR length(p_connection_id) NOT BETWEEN 1 AND 200
    OR p_provider IS NULL OR length(p_provider) NOT BETWEEN 1 AND 200 THEN
    RAISE EXCEPTION 'Invalid Nango connection' USING ERRCODE = '22023';
  END IF;
  INSERT INTO founder_hub.nango_connections(user_id, integration_id, connection_id, provider, status)
    VALUES (p_user_id, p_integration_id, p_connection_id, p_provider, 'connected')
  ON CONFLICT (integration_id, connection_id) DO UPDATE SET
    provider = EXCLUDED.provider,
    status = 'connected',
    last_error_type = NULL,
    last_error_description = NULL,
    last_error_at = NULL,
    updated_at = now()
  WHERE founder_hub.nango_connections.user_id = EXCLUDED.user_id;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'Nango connection already belongs to another account' USING ERRCODE = '42501';
  END IF;
END;
$$;

CREATE OR REPLACE FUNCTION founder_hub.delete_nango_connection(
  p_integration_id text,
  p_connection_id text
)
RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_actor uuid := founder_hub_identity.user_id();
  v_claims jsonb := founder_hub_identity.claims();
  v_is_service boolean := (v_claims->>'role') = 'cloud_service';
BEGIN
  IF v_actor IS NULL THEN
    RAISE EXCEPTION 'Not authorized to delete Nango connection' USING ERRCODE = '42501';
  END IF;
  IF NOT v_is_service AND NOT founder_hub_private.shots_allows(v_actor, v_actor, 'workspace:read') THEN
    RAISE EXCEPTION 'Not authorized to delete Nango connection' USING ERRCODE = '42501';
  END IF;
  DELETE FROM founder_hub.nango_connections
    WHERE user_id = v_actor
      AND integration_id = p_integration_id
      AND connection_id = p_connection_id;
END;
$$;

REVOKE ALL ON FUNCTION founder_hub.upsert_nango_connection(uuid, text, text, text)
  FROM PUBLIC, cloud_anonymous;
GRANT EXECUTE ON FUNCTION founder_hub.upsert_nango_connection(uuid, text, text, text)
  TO cloud_member, cloud_service;
REVOKE ALL ON FUNCTION founder_hub.delete_nango_connection(text, text)
  FROM PUBLIC, cloud_anonymous;
GRANT EXECUTE ON FUNCTION founder_hub.delete_nango_connection(text, text)
  TO cloud_member, cloud_service;

-- BUG-071: Enforce Shots workspace:update permission in set_workspace_share_slug
-- and expose team.custom_subdomain for eligible Shots workspaces.
CREATE OR REPLACE FUNCTION founder_hub_private.workspace_capabilities(
  p_workspace_id uuid
)
RETURNS text[]
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_features jsonb;
  v_caps text[];
BEGIN
  SELECT features INTO v_features FROM founder_hub_private.shots_workspaces WHERE workspace_id = p_workspace_id;
  IF FOUND THEN
    IF NOT COALESCE((v_features->>'workspace:paid')::boolean, false) THEN
      RETURN ARRAY[]::text[];
    END IF;
    v_caps := ARRAY['team.shared_notes', 'team.shared_resources', 'team.manage_workspace', 'team.manage_members']::text[];
    IF COALESCE((v_features->>'workspace:enterprise')::boolean, false)
      OR COALESCE((v_features->>'workspace:custom_subdomain')::boolean, false)
      OR COALESCE((v_features->>'team.custom_subdomain')::boolean, false)
    THEN
      v_caps := array_append(v_caps, 'team.custom_subdomain');
    END IF;
    RETURN v_caps;
  END IF;
  RETURN (
  WITH paid_features AS (
    SELECT
      COALESCE(bool_or(entitlement.lookup_key IN ('hyprnote_pro', 'hyprnote_team')), false)
        AS has_pro,
      COALESCE(bool_or(entitlement.lookup_key = 'hyprnote_enterprise'), false)
        AS has_enterprise
    FROM founder_hub.workspaces AS workspace
    JOIN stripe.subscriptions AS subscription
      ON subscription.customer = workspace.stripe_customer_id
      AND subscription.status IN ('trialing', 'active')
    JOIN stripe.active_entitlements AS entitlement
      ON entitlement.customer = workspace.stripe_customer_id
    WHERE workspace.id = p_workspace_id
      AND workspace.kind = 'shared'
      AND workspace.deleted_at IS NULL
  )
  SELECT CASE
    WHEN paid_features.has_enterprise THEN ARRAY[
      'team.shared_notes',
      'team.shared_resources',
      'team.manage_workspace',
      'team.manage_members',
      'team.manage_policies',
      'team.view_usage',
      'team.custom_subdomain',
      'enterprise.sso',
      'enterprise.scim',
      'enterprise.retention',
      'enterprise.audit_logs',
      'enterprise.capture'
    ]::text[]
    WHEN paid_features.has_pro THEN ARRAY[
      'team.shared_notes',
      'team.shared_resources',
      'team.manage_workspace',
      'team.manage_members'
    ]::text[]
    ELSE ARRAY[]::text[]
  END
  FROM paid_features);
END;
$$;

CREATE OR REPLACE FUNCTION founder_hub_private.set_workspace_share_slug(
  p_workspace_id uuid,
  p_slug text
)
RETURNS TABLE (
  workspace_id uuid,
  workspace_share_slug text,
  share_base_url text
)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_actor_id uuid := founder_hub_identity.user_id();
  v_actor_role text;
  v_slug text := lower(btrim(p_slug));
BEGIN
  PERFORM founder_hub_private.require_shots_permission(
    v_actor_id,
    p_workspace_id,
    'workspace:update'
  );
  PERFORM founder_hub_private.require_workspace_capability(
    p_workspace_id,
    'team.custom_subdomain'
  );

  SELECT membership.role
  INTO v_actor_role
  FROM founder_hub.workspaces AS workspace
  JOIN founder_hub.workspace_memberships AS membership
    ON membership.workspace_id = workspace.id
  JOIN founder_hub_identity.users AS actor
    ON actor.id = membership.user_id
  WHERE workspace.id = p_workspace_id
    AND workspace.kind = 'shared'
    AND workspace.deleted_at IS NULL
    AND membership.user_id = v_actor_id
    AND membership.role IN ('owner', 'admin')
    AND membership.deleted_at IS NULL
    AND actor.email_confirmed_at IS NOT NULL
    AND COALESCE(actor.is_anonymous, false) = false
  FOR UPDATE OF workspace;

  IF v_actor_role IS NULL THEN
    RAISE EXCEPTION 'workspace subdomain operation not permitted'
      USING ERRCODE = '42501';
  END IF;

  IF v_slug IS NULL
    OR v_slug !~ '^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$'
    OR v_slug IN (
      'admin',
      'api',
      'app',
      'assets',
      'auth',
      'cdn',
      'desktop',
      'dev',
      'docs',
      'mail',
      'models',
      'staging',
      'static',
      'status',
      'support',
      'www'
    )
  THEN
    RAISE EXCEPTION 'invalid workspace subdomain'
      USING ERRCODE = '22023';
  END IF;

  BEGIN
    UPDATE founder_hub.workspaces
    SET
      share_slug = v_slug,
      updated_at = now()
    WHERE id = p_workspace_id;
  EXCEPTION
    WHEN unique_violation THEN
      RAISE EXCEPTION 'workspace subdomain is already taken'
        USING ERRCODE = '23505';
  END;

  RETURN QUERY
  SELECT
    p_workspace_id,
    v_slug,
    format('https://%s.shots.playbookmedia.io', v_slug);
END;
$$;
