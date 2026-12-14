import assert from 'node:assert/strict'
import { test } from 'node:test'
import { AuthorizationError, type OrganizationAccess } from '../lib/auth/access'
import {
  assertSafeSsoProviderPayload,
  authorizeAuthEndpointPermission,
  authorizeEnterpriseAuthRequest,
  resolveRequestedOrganizationTarget,
  type AuthGuardDependencies,
} from '../lib/auth/enterprise-guard'
import { agentConsentFormSchema } from '../lib/tenant/agent-access'

function makeAccess(organizationId: string): OrganizationAccess {
  return {
    deniedPermissions: [],
    memberId: 'member_1',
    organizationId,
    principal: { display: 'ada', kind: 'session', sessionId: 'sess_1', userId: 'user_1' },
    requestId: 'req_1',
    role: 'owner',
    sessionCreatedAt: new Date(),
    twoFactorEnabled: true,
    userId: 'user_1',
  } as unknown as OrganizationAccess
}

function makeGuardDeps(overrides: Partial<AuthGuardDependencies> = {}) {
  const calls: Array<{ fn: string; orgId?: string; permission: string }> = []
  const deps: AuthGuardDependencies = {
    findApiKeyOrganizationId: async (keyId) => (keyId === 'key_victim' ? 'org_victim' : undefined),
    findOrganizationIdBySlug: async (slug) =>
      slug === 'victim-slug' ? 'org_victim' : slug === 'attacker-slug' ? 'org_attacker' : undefined,
    findProviderOrganizationId: async (providerId) =>
      providerId === 'sso_victim' || providerId === 'scim_victim' ? 'org_victim' : undefined,
    requireActivePermission: async (_headers, permission) => {
      calls.push({ fn: 'active', permission })
      return makeAccess('org_active')
    },
    requireEnterprise: async () => undefined,
    requirePermission: async (_headers, orgId, permission) => {
      calls.push({ fn: 'org', orgId, permission })
      return makeAccess(orgId)
    },
    requireSensitivePermission: async (_headers, orgId, permission) => {
      calls.push({ fn: 'sensitive', orgId, permission })
      return makeAccess(orgId)
    },
    ...overrides,
  }
  return { calls, deps }
}

test('[R1-2] enterprise guard resolves provider-keyed routes exclusively from providerId and fails closed', async () => {
  const { calls, deps } = makeGuardDeps()

  await assert.rejects(
    () =>
      authorizeEnterpriseAuthRequest(
        new Request('https://shots.test/api/auth/sso/delete-provider', {
          body: JSON.stringify({ organizationId: 'org_attacker', providerId: 'sso_victim' }),
          headers: { 'content-type': 'application/json' },
          method: 'POST',
        }),
        deps
      ),
    (err: unknown) => err instanceof AuthorizationError && err.status === 403
  )
  assert.equal(calls.length, 0)

  await authorizeEnterpriseAuthRequest(
    new Request('https://shots.test/api/auth/sso/delete-provider', {
      body: JSON.stringify({ providerId: 'sso_victim' }),
      headers: { 'content-type': 'application/json' },
      method: 'POST',
    }),
    deps
  )
  assert.deepEqual(calls, [{ fn: 'sensitive', orgId: 'org_victim', permission: 'identity:manage' }])

  await assert.rejects(
    () =>
      authorizeEnterpriseAuthRequest(
        new Request('https://shots.test/api/auth/scim/delete-provider-connection', {
          body: JSON.stringify({ organizationId: 'org_attacker' }),
          headers: { 'content-type': 'application/json' },
          method: 'POST',
        }),
        deps
      ),
    (err: unknown) => err instanceof AuthorizationError && err.status === 403
  )

  await assert.rejects(
    () =>
      authorizeEnterpriseAuthRequest(
        new Request('https://shots.test/api/auth/sso/register', {
          body: '{not-json',
          headers: { 'content-type': 'application/json' },
          method: 'POST',
        }),
        deps
      ),
    (err: unknown) => err instanceof AuthorizationError && err.status === 403
  )

  await assert.rejects(
    () =>
      authorizeEnterpriseAuthRequest(
        new Request('https://shots.test/api/auth/sso/register', {
          body: JSON.stringify({ providerId: 'new-sso' }),
          headers: { 'content-type': 'application/json' },
          method: 'POST',
        }),
        deps
      ),
    (err: unknown) => err instanceof AuthorizationError && err.status === 403
  )
})

test('[R1-3] Better Auth api-key endpoints authorize against key referenceId across GET and POST', async () => {
  const { calls, deps } = makeGuardDeps()

  await authorizeAuthEndpointPermission(
    new Request('https://shots.test/api/auth/api-key/delete', {
      body: JSON.stringify({ keyId: 'key_victim', organizationId: 'org_attacker' }),
      headers: { 'content-type': 'application/json' },
      method: 'POST',
    }),
    deps
  )
  assert.deepEqual(calls.at(-1), { fn: 'org', orgId: 'org_victim', permission: 'brand:manage' })

  await authorizeAuthEndpointPermission(
    new Request('https://shots.test/api/auth/api-key/get?id=key_victim', { method: 'GET' }),
    deps
  )
  assert.deepEqual(calls.at(-1), { fn: 'org', orgId: 'org_victim', permission: 'brand:manage' })

  await authorizeAuthEndpointPermission(
    new Request('https://shots.test/api/auth/api-key/list?organizationId=org_victim', {
      method: 'GET',
    }),
    deps
  )
  assert.deepEqual(calls.at(-1), { fn: 'org', orgId: 'org_victim', permission: 'brand:manage' })

  await authorizeAuthEndpointPermission(
    new Request('https://shots.test/api/auth/api-key/list', { method: 'GET' }),
    deps
  )
  assert.deepEqual(calls.at(-1), { fn: 'active', permission: 'brand:manage' })

  await assert.rejects(
    () =>
      authorizeAuthEndpointPermission(
        new Request('https://shots.test/api/auth/api-key/update', {
          body: JSON.stringify({ keyId: 'key_missing' }),
          headers: { 'content-type': 'application/json' },
          method: 'POST',
        }),
        deps
      ),
    (err: unknown) => err instanceof AuthorizationError && err.status === 403
  )
})

test('[R1-5] Better Auth organization GET endpoints enforce RBAC and organizationSlug precedence', async () => {
  const { calls, deps } = makeGuardDeps()

  await authorizeAuthEndpointPermission(
    new Request(
      'https://shots.test/api/auth/organization/list-invitations?organizationSlug=victim-slug',
      { method: 'GET' }
    ),
    deps
  )
  assert.deepEqual(calls, [{ fn: 'org', orgId: 'org_victim', permission: 'invitation:read' }])

  calls.length = 0
  await authorizeAuthEndpointPermission(
    new Request('https://shots.test/api/auth/organization/list-members?organizationId=org_victim', {
      method: 'GET',
    }),
    deps
  )
  assert.deepEqual(calls, [{ fn: 'org', orgId: 'org_victim', permission: 'member:read' }])

  calls.length = 0
  await authorizeAuthEndpointPermission(
    new Request('https://shots.test/api/auth/organization/get-full-organization', {
      method: 'GET',
    }),
    deps
  )
  assert.deepEqual(calls, [
    { fn: 'active', permission: 'member:read' },
    { fn: 'active', permission: 'invitation:read' },
  ])

  await assert.rejects(
    () =>
      resolveRequestedOrganizationTarget(
        { organizationId: 'org_attacker', organizationSlug: 'victim-slug' },
        deps.findOrganizationIdBySlug
      ),
    (err: unknown) => err instanceof AuthorizationError && err.status === 403
  )

  await assert.rejects(
    () =>
      resolveRequestedOrganizationTarget(
        { organizationSlug: 'nonexistent-slug' },
        deps.findOrganizationIdBySlug
      ),
    (err: unknown) => err instanceof AuthorizationError && err.status === 403
  )
})

test('[R2-2] server SSO payload validation blocks javascript:, data:, and XML SingleSignOnService injections', () => {
  for (const malicious of [
    { oidcConfig: { authorizationEndpoint: 'javascript:alert(1)' } },
    {
      oidcConfig: JSON.stringify({
        authorizationEndpoint: 'data:text/html,<script>alert(1)</script>',
      }),
    },
    { samlConfig: { entryPoint: 'javascript:alert(document.cookie)' } },
    {
      samlConfig: {
        idpMetadata: {
          singleSignOnService: [{ Location: 'javascript:alert(1)' }],
        },
      },
    },
    {
      samlConfig: {
        idpMetadata: {
          metadata:
            '<md:EntityDescriptor><md:IDPSSODescriptor><md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="javascript:alert(1)"/></md:IDPSSODescriptor></md:EntityDescriptor>',
        },
      },
    },
    { oidcConfig: { authorizationEndpoint: 'http://idp.example.com/authorize' } },
  ]) {
    assert.throws(
      () => assertSafeSsoProviderPayload(malicious, false),
      (err: unknown) => err instanceof AuthorizationError && err.status === 403
    )
  }

  assert.doesNotThrow(() =>
    assertSafeSsoProviderPayload(
      {
        issuer: 'urn:example:idp',
        oidcConfig: { authorizationEndpoint: 'https://idp.example.com/oauth2/authorize' },
        samlConfig: {
          entryPoint: 'https://idp.example.com/saml/sso',
          idpMetadata: {
            metadata:
              '<md:SingleSignOnService Location="https://idp.example.com/saml/sso?tenant=acme&amp;v=1"/>',
          },
        },
      },
      false
    )
  )
})

test('[R7A-1] OAuth agent consent schema binds approval/denial to an explicit organizationId', () => {
  const base = {
    client_id: 'mcp-client-1',
    redirect_uri: 'http://127.0.0.1:4321/callback',
    response_type: 'code' as const,
    scopes: ['artifact:read'] as const,
  }
  assert.equal(agentConsentFormSchema.safeParse(base).success, false)
  assert.equal(agentConsentFormSchema.safeParse({ ...base, organizationId: '' }).success, false)
  const parsed = agentConsentFormSchema.safeParse({ ...base, organizationId: 'org_consent_1' })
  assert.equal(parsed.success, true)
  if (parsed.success) {
    assert.equal(parsed.data.organizationId, 'org_consent_1')
  }
})

test('SSO provider HTTP endpoints follow the e2e hook gate: loopback e2e builds only, never a deployed origin', () => {
  const env = process.env as Record<string, string | undefined>
  const keys = ['NODE_ENV', 'PLATFORM_E2E_HOOKS', 'BETTER_AUTH_URL', 'NEXT_PUBLIC_APP_URL'] as const
  const previous = Object.fromEntries(keys.map((key) => [key, env[key]]))
  const loopbackIdp = {
    issuer: 'http://localhost:5680',
    oidcConfig: {
      authorizationEndpoint: 'http://localhost:5680/authorize',
      tokenEndpoint: 'http://localhost:5680/token',
    },
  }
  const set = (values: Partial<Record<(typeof keys)[number], string | undefined>>) => {
    for (const key of keys) {
      const value = values[key]
      if (value === undefined) delete env[key]
      else env[key] = value
    }
  }
  try {
    set({
      NODE_ENV: 'production',
      PLATFORM_E2E_HOOKS: '1',
      BETTER_AUTH_URL: 'http://localhost:3000',
    })
    assert.doesNotThrow(() => assertSafeSsoProviderPayload(loopbackIdp))

    for (const deployed of [
      { NODE_ENV: 'production', PLATFORM_E2E_HOOKS: '1', BETTER_AUTH_URL: 'https://shots.so' },
      { NODE_ENV: 'production', BETTER_AUTH_URL: 'http://localhost:3000' },
    ]) {
      set(deployed)
      assert.throws(
        () => assertSafeSsoProviderPayload(loopbackIdp),
        (err: unknown) => err instanceof AuthorizationError && err.status === 403
      )
    }
  } finally {
    set(previous)
  }
})
