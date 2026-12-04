import { extractVoiceDnaContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Extract Voice DNA traits from published posts and writing samples for a social set. */
export const POST = route(extractVoiceDnaContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, body, params }) =>
    backendSDK(access).extractVoiceDNA(params.id, body?.apply ?? false),
})
