import { probeCaptureUrlContract } from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { memberAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Probe a staging or app URL to detect protection headers, WAF, or private VPC routing. */
export const POST = route(probeCaptureUrlContract, {
  auth: memberAccess(probeCaptureUrlContract.access),
  handler: ({ access, body }) => backendSDK(access).probeCaptureUrl(body.url),
})
