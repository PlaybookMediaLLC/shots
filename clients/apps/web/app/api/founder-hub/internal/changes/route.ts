import { listFounderHubInternalChangesContract } from '@/lib/api/contracts/founder-hub'
import { route } from '@/lib/api/route'
import { requireFounderHubService } from '@/lib/auth/founder-hub'
import { serviceBackend } from '@/lib/backend/sdk'

/** Read ordered authority change-feed events for Founder Hub reconciliation. */
export const GET = route(listFounderHubInternalChangesContract, {
  auth: async ({ request }) => {
    requireFounderHubService(request.headers)
    return {}
  },
  handler: async ({ query }) => serviceBackend().listFounderHubChanges(query.after, query.limit),
})
