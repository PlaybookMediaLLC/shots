import type { Permission } from './permissions'

export type EnterpriseFeature = 'scimEnabled' | 'ssoEnabled'

export type EnterpriseAction =
  | 'identity.scim_connection_removed'
  | 'identity.scim_token_created'
  | 'identity.sso_configured'
  | 'identity.sso_removed'

export type EnterpriseEntityType = 'scim_provider' | 'sso_provider'

export type EnterpriseRoute = {
  action: EnterpriseAction
  entityType: EnterpriseEntityType
  feature: EnterpriseFeature
  scopeMode: 'create' | 'provider'
  validateSsoPayload?: boolean
}

export type OrganizationTarget =
  { kind: 'active' } | { kind: 'organization'; organizationId: string }

const makeRoute = (
  feature: EnterpriseFeature,
  action: EnterpriseAction,
  scopeMode: 'create' | 'provider',
  validateSsoPayload = false
): EnterpriseRoute => ({
  action,
  entityType: feature === 'ssoEnabled' ? 'sso_provider' : 'scim_provider',
  feature,
  scopeMode,
  validateSsoPayload,
})

export const ENTERPRISE_ROUTES: Readonly<Record<string, EnterpriseRoute>> = {
  '/api/auth/scim/delete-provider-connection': makeRoute(
    'scimEnabled',
    'identity.scim_connection_removed',
    'provider'
  ),
  '/api/auth/scim/generate-token': makeRoute(
    'scimEnabled',
    'identity.scim_token_created',
    'create'
  ),
  '/api/auth/sso/delete-provider': makeRoute('ssoEnabled', 'identity.sso_removed', 'provider'),
  '/api/auth/sso/register': makeRoute('ssoEnabled', 'identity.sso_configured', 'create', true),
  '/api/auth/sso/request-domain-verification': makeRoute(
    'ssoEnabled',
    'identity.sso_configured',
    'provider'
  ),
  '/api/auth/sso/update-provider': makeRoute(
    'ssoEnabled',
    'identity.sso_configured',
    'provider',
    true
  ),
  '/api/auth/sso/verify-domain': makeRoute('ssoEnabled', 'identity.sso_configured', 'provider'),
}

export const ORGANIZATION_GET_PERMISSIONS: Readonly<Record<string, readonly Permission[]>> = {
  '/api/auth/organization/get-full-organization': ['member:read', 'invitation:read'],
  '/api/auth/organization/list-invitations': ['invitation:read'],
  '/api/auth/organization/list-members': ['member:read'],
}
