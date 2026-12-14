import 'server-only'

import { z } from 'zod'
import { getAuditRequestMetadata } from '@/lib/audit/request'
import { backendSDK, serviceBackend } from '@/lib/backend/sdk'
import { testHooksAllowed } from '@/lib/e2e-hooks'
import {
  AuthorizationError,
  requireActiveOrganizationPermission,
  requireEnterpriseFeature,
  requireOrganizationPermission,
  requireSensitiveOrganizationPermission,
  type OrganizationAccess,
} from './access'
import {
  ENTERPRISE_ROUTES,
  ORGANIZATION_GET_PERMISSIONS,
  type EnterpriseAction,
  type EnterpriseEntityType,
  type EnterpriseFeature,
  type EnterpriseRoute,
  type OrganizationTarget,
} from './guard-policy'
import type { Permission } from './permissions'
import { extractSsoProviderUrls, parseSafeSsoUrl } from './sso-url'

type EnterpriseAuthRequest = {
  access: OrganizationAccess
  action: EnterpriseAction
  entityType: EnterpriseEntityType
}

const requestBodySchema = z.object({
  keyId: z.string().min(1).optional(),
  organizationId: z.string().min(1).optional(),
  organizationSlug: z.string().min(1).optional(),
  providerId: z.string().min(1).optional(),
  referenceId: z.string().min(1).optional(),
})

export type AuthGuardDependencies = {
  findApiKeyOrganizationId: (keyId: string) => Promise<string | undefined>
  findOrganizationIdBySlug: (slug: string) => Promise<string | undefined>
  findProviderOrganizationId: (
    providerId: string,
    feature: EnterpriseFeature
  ) => Promise<string | undefined>
  requireActivePermission: typeof requireActiveOrganizationPermission
  requireEnterprise: typeof requireEnterpriseFeature
  requirePermission: typeof requireOrganizationPermission
  requireSensitivePermission: typeof requireSensitiveOrganizationPermission
}

async function lookupAuthStoreString(
  model: string,
  field: string,
  value: string,
  selectField: string
): Promise<string | undefined> {
  const { row } = await serviceBackend().authStore({
    model,
    op: 'findOne',
    select: [selectField],
    where: [{ field, value }],
  })
  const found = row?.[selectField]
  return typeof found === 'string' && found.length > 0 ? found : undefined
}

const defaultDeps: AuthGuardDependencies = {
  findApiKeyOrganizationId: (keyId) => lookupAuthStoreString('apikey', 'id', keyId, 'referenceId'),
  findOrganizationIdBySlug: (slug) => lookupAuthStoreString('organization', 'slug', slug, 'id'),
  findProviderOrganizationId: (providerId, feature) =>
    lookupAuthStoreString(
      feature === 'ssoEnabled' ? 'ssoProvider' : 'scimProvider',
      'providerId',
      providerId,
      'organizationId'
    ),
  requireActivePermission: requireActiveOrganizationPermission,
  requireEnterprise: requireEnterpriseFeature,
  requirePermission: requireOrganizationPermission,
  requireSensitivePermission: requireSensitiveOrganizationPermission,
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/**
 * Rejects SSO provider payloads containing non-HTTPS redirect endpoints. HTTP
 * is accepted only where e2e test hooks are (development, or a production build
 * serving loopback with PLATFORM_E2E_HOOKS=1), never on a deployed origin.
 */
export function assertSafeSsoProviderPayload(
  rawBody: unknown,
  allowHttp = testHooksAllowed()
): void {
  if (!isRecord(rawBody)) throw new AuthorizationError('Invalid request body.', 403)
  for (const candidate of extractSsoProviderUrls(rawBody)) {
    if (!parseSafeSsoUrl(candidate, allowHttp)) {
      throw new AuthorizationError('SSO identity provider URLs must use HTTPS.', 403)
    }
  }
}

async function readParsedJsonBody(
  request: Request
): Promise<{ body: z.infer<typeof requestBodySchema>; raw: Record<string, unknown> }> {
  let raw: unknown
  try {
    raw = await request.clone().json()
  } catch {
    throw new AuthorizationError('Invalid request body.', 403)
  }
  if (!isRecord(raw)) throw new AuthorizationError('Invalid request body.', 403)
  const parsed = requestBodySchema.safeParse(raw)
  if (!parsed.success) throw new AuthorizationError('Invalid request body.', 403)
  return { body: parsed.data, raw }
}

/**
 * Resolves the target organization for Better Auth organization endpoints.
 * Better Auth prioritizes `organizationSlug` over `organizationId`, so slug is
 * resolved first and any conflicting `organizationId` is rejected fail-closed.
 */
export async function resolveRequestedOrganizationTarget(
  input: { organizationId?: string; organizationSlug?: string },
  findOrganizationIdBySlug: (
    slug: string
  ) => Promise<string | undefined> = defaultDeps.findOrganizationIdBySlug
): Promise<OrganizationTarget> {
  const slug = input.organizationSlug?.trim()
  const orgId = input.organizationId?.trim()
  if (slug) {
    const resolvedBySlug = await findOrganizationIdBySlug(slug)
    if (!resolvedBySlug) throw new AuthorizationError('Organization not found.', 403)
    if (orgId && orgId !== resolvedBySlug) {
      throw new AuthorizationError('Organization identifier mismatch.', 403)
    }
    return { kind: 'organization', organizationId: resolvedBySlug }
  }
  return orgId ? { kind: 'organization', organizationId: orgId } : { kind: 'active' }
}

async function enforcePermissions(
  headers: Headers,
  target: OrganizationTarget,
  requiredPermissions: readonly Permission[],
  deps: AuthGuardDependencies
): Promise<void> {
  for (const permission of requiredPermissions) {
    await (target.kind === 'organization'
      ? deps.requirePermission(headers, target.organizationId, permission)
      : deps.requireActivePermission(headers, permission))
  }
}

function resolveOptionalOrgTarget(
  organizationId: string | undefined,
  referenceId: string | undefined
): OrganizationTarget {
  const org = organizationId?.trim() || undefined
  const ref = referenceId?.trim() || undefined
  if (org && ref && org !== ref) {
    throw new AuthorizationError('Organization identifier mismatch.', 403)
  }
  const resolved = org ?? ref
  return resolved ? { kind: 'organization', organizationId: resolved } : { kind: 'active' }
}

async function authorizeApiKeyById(
  headers: Headers,
  keyId: string | undefined,
  deps: AuthGuardDependencies
): Promise<void> {
  const normalized = keyId?.trim()
  if (!normalized) throw new AuthorizationError('A valid API key ID is required.', 403)
  const organizationId = await deps.findApiKeyOrganizationId(normalized)
  if (!organizationId) throw new AuthorizationError('API key not found.', 403)
  await deps.requirePermission(headers, organizationId, 'brand:manage')
}

async function authorizeGetAuthEndpoint(
  request: Request,
  url: URL,
  deps: AuthGuardDependencies
): Promise<void> {
  const orgPermissions = ORGANIZATION_GET_PERMISSIONS[url.pathname]
  if (orgPermissions) {
    const target = await resolveRequestedOrganizationTarget(
      {
        organizationId: url.searchParams.get('organizationId') ?? undefined,
        organizationSlug: url.searchParams.get('organizationSlug') ?? undefined,
      },
      deps.findOrganizationIdBySlug
    )
    await enforcePermissions(request.headers, target, orgPermissions, deps)
    return
  }
  if (url.pathname === '/api/auth/api-key/list') {
    const target = resolveOptionalOrgTarget(
      url.searchParams.get('organizationId') ?? undefined,
      url.searchParams.get('referenceId') ?? undefined
    )
    await enforcePermissions(request.headers, target, ['brand:manage'], deps)
    return
  }
  if (url.pathname === '/api/auth/api-key/get') {
    const keyId = url.searchParams.get('id') ?? url.searchParams.get('keyId') ?? undefined
    await authorizeApiKeyById(request.headers, keyId, deps)
  }
}

async function authorizePostAuthEndpoint(
  request: Request,
  pathname: string,
  deps: AuthGuardDependencies
): Promise<void> {
  if (pathname === '/api/auth/api-key/create') {
    const { body } = await readParsedJsonBody(request)
    const target = resolveOptionalOrgTarget(body.organizationId, body.referenceId)
    await enforcePermissions(request.headers, target, ['brand:manage'], deps)
    return
  }
  if (pathname === '/api/auth/api-key/delete' || pathname === '/api/auth/api-key/update') {
    const { body } = await readParsedJsonBody(request)
    await authorizeApiKeyById(request.headers, body.keyId, deps)
    return
  }
  if (pathname === '/api/auth/organization/update') {
    const { body } = await readParsedJsonBody(request)
    const target = await resolveRequestedOrganizationTarget(
      { organizationId: body.organizationId, organizationSlug: body.organizationSlug },
      deps.findOrganizationIdBySlug
    )
    await enforcePermissions(request.headers, target, ['workspace:update'], deps)
  }
}

/** Refuses direct Better Auth requests without the matching workspace permission. */
export async function authorizeAuthEndpointPermission(
  request: Request,
  deps: AuthGuardDependencies = defaultDeps
): Promise<void> {
  const url = new URL(request.url)
  if (request.method === 'GET') await authorizeGetAuthEndpoint(request, url, deps)
  else if (request.method === 'POST') await authorizePostAuthEndpoint(request, url.pathname, deps)
}

async function resolveEnterpriseOrganizationId(
  route: EnterpriseRoute,
  body: z.infer<typeof requestBodySchema>,
  deps: AuthGuardDependencies
): Promise<string> {
  if (route.scopeMode === 'create') {
    if (!body.organizationId) {
      throw new AuthorizationError('An explicit organizationId is required.', 403)
    }
    return body.organizationId
  }
  if (!body.providerId) throw new AuthorizationError('A valid providerId is required.', 403)
  const organizationId = await deps.findProviderOrganizationId(body.providerId, route.feature)
  if (!organizationId) throw new AuthorizationError('Enterprise identity provider not found.', 403)
  if (body.organizationId && body.organizationId !== organizationId) {
    throw new AuthorizationError('Organization mismatch for enterprise identity provider.', 403)
  }
  return organizationId
}

export async function authorizeEnterpriseAuthRequest(
  request: Request,
  deps: AuthGuardDependencies = defaultDeps
): Promise<EnterpriseAuthRequest | null> {
  const route = ENTERPRISE_ROUTES[new URL(request.url).pathname]
  if (!route || request.method !== 'POST') return null

  const { body, raw } = await readParsedJsonBody(request)
  if (route.validateSsoPayload) assertSafeSsoProviderPayload(raw)

  const organizationId = await resolveEnterpriseOrganizationId(route, body, deps)
  const access = await deps.requireSensitivePermission(
    request.headers,
    organizationId,
    'identity:manage'
  )
  await deps.requireEnterprise(access, route.feature)
  return { access, action: route.action, entityType: route.entityType }
}

export async function logEnterpriseAuthRequest(
  request: Request,
  enterpriseRequest: EnterpriseAuthRequest
): Promise<void> {
  await backendSDK(enterpriseRequest.access).appendAuditEvent({
    action: enterpriseRequest.action,
    entityType: enterpriseRequest.entityType,
    ...getAuditRequestMetadata(request.headers),
  })
}
