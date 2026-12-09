import { getFounderHubInternalAccountContract } from '@/lib/api/contracts/founder-hub'
import { route } from '@/lib/api/route'
import { requireFounderHubService } from '@/lib/auth/founder-hub'
import { serviceBackend } from '@/lib/backend/sdk'

/** Resolve an internal account snapshot for Founder Hub Separate-DB reconciliation. */
export const GET = route(getFounderHubInternalAccountContract, {
  auth: async ({ request }) => {
    requireFounderHubService(request.headers)
    return {}
  },
  handler: async ({ params }) =>
    serviceBackend().getFounderHubAccountSnapshot(params.accountUserId),
})
