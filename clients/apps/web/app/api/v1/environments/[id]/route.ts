import {
  deleteEnvironmentContract,
  updateEnvironmentContract,
} from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { memberAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Update an existing workspace environment profile in place. */
export const PATCH = route(updateEnvironmentContract, {
  auth: memberAccess(updateEnvironmentContract.access),
  handler: ({ access, params, body }) =>
    backendSDK(access).updateEnvironmentProfile(params.id, body),
})

/** Delete a workspace environment profile and clear its encrypted access headers. */
export const DELETE = route(deleteEnvironmentContract, {
  auth: memberAccess(deleteEnvironmentContract.access),
  handler: ({ access, params }) => backendSDK(access).deleteEnvironmentProfile(params.id),
})
