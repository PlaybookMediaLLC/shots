import {
  createEnvironmentContract,
  listEnvironmentsContract,
} from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { memberAccess, tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List staging, production, and ephemeral preview environment profiles for the workspace. */
export const GET = route(listEnvironmentsContract, {
  auth: tenantAccess(listEnvironmentsContract.access),
  handler: ({ access }) => backendSDK(access).listEnvironmentProfiles(),
})

/** Create a reusable staging, production, or ephemeral preview environment profile. */
export const POST = route(createEnvironmentContract, {
  auth: memberAccess(createEnvironmentContract.access),
  handler: ({ access, body }) => backendSDK(access).createEnvironmentProfile(body),
})
