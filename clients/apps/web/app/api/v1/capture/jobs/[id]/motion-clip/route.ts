import { requestCaptureMotionClipContract } from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Queue server-side branded MP4 launch clip rendering from a completed capture job. */
export const POST = route(requestCaptureMotionClipContract, {
  auth: tenantAccess(requestCaptureMotionClipContract.access),
  handler: ({ access, params }) => backendSDK(access).requestCaptureMotionClip(params.id),
})
