import 'server-only'

import type { TenantAccessRequirement } from '@/lib/api/access-requirements'
import {
  requireActiveOrganizationAccess,
  requireActiveOrganizationPermission,
  requireSessionAccess,
  requireSensitiveActiveOrganizationPermission,
  type OrganizationAccess,
  type TenantContext,
} from '@/lib/auth/access'
import type { Permission } from '@/lib/auth/permissions'
import type { WorkspaceFeature, WorkspaceQuota } from '@/lib/billing/plans'
import { requireTenantAccess } from '@/lib/tenant/access'
import { consumeWorkspaceQuota, requireWorkspaceFeatures } from '@/lib/tenant/entitlements'
import { middleware, publicProcedure } from './init'

export { publicProcedure }

/** A signed-in user action that does not require an active workspace. */
export const sessionProcedure = publicProcedure.use(async ({ ctx, next }) => {
  const access = await requireSessionAccess(ctx.headers)
  return next({ ctx: { ...ctx, sessionAccess: access } })
})

/**
 * Signed-in member of the active organization with the named role permission
 * and optional workspace feature entitlements. Mirrors
 * requireActiveOrganizationPermission / requireActiveOrganizationAccess on REST.
 */
export function organizationProcedure(
  permission: Permission,
  features?: readonly WorkspaceFeature[]
) {
  return publicProcedure.use(async ({ ctx, next }) => {
    const access: OrganizationAccess = features?.length
      ? await requireActiveOrganizationAccess(ctx.headers, permission, false, (context) =>
          requireWorkspaceFeatures(context, [...features])
        )
      : await requireActiveOrganizationPermission(ctx.headers, permission)
    return next({ ctx: { ...ctx, access } })
  })
}

/**
 * Same as organizationProcedure, but also requires a fresh two-factor
 * session. Used for publishing credentials and scheduling actions.
 */
export function sensitiveOrganizationProcedure(permission: Permission) {
  return publicProcedure.use(async ({ ctx, next }) => {
    const access: OrganizationAccess = await requireSensitiveActiveOrganizationPermission(
      ctx.headers,
      permission
    )
    return next({ ctx: { ...ctx, access } })
  })
}

/**
 * Session member with the named permission, or an organization API key with
 * the named product scope. Mirrors requireTenantAccess on the REST surface.
 * Metered quotas are omitted here so they are only charged post-input via
 * {@link withWorkspaceQuota}.
 */
export function tenantProcedure(requirement: Omit<TenantAccessRequirement, 'quota'>) {
  return publicProcedure.use(async ({ ctx, next }) => {
    const tenant: TenantContext = await requireTenantAccess(ctx.headers, requirement)
    return next({ ctx: { ...ctx, tenant } })
  })
}

/**
 * Consumes a metered workspace quota after `.input()` validation so malformed
 * requests fail with BAD_REQUEST without burning quota.
 */
export function withWorkspaceQuota(quota: WorkspaceQuota, amount = 1) {
  return middleware(async ({ ctx, next }) => {
    const scoped = ctx as { tenant?: TenantContext; access?: OrganizationAccess }
    const context = scoped.tenant ?? scoped.access
    if (!context) {
      throw new Error('withWorkspaceQuota requires a tenant or organization procedure.')
    }
    await consumeWorkspaceQuota(context, quota, amount)
    return next()
  })
}
