import { updateCaptureConnectionContract } from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { memberAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Update mutable settings on an existing authenticated capture connection. */
export const PATCH = route(updateCaptureConnectionContract, {
  auth: memberAccess(updateCaptureConnectionContract.access),
  handler: ({ access, params, body }) =>
    backendSDK(access).updateCaptureConnection(params.id, body),
})
