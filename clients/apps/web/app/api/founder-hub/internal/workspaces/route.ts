import { listFounderHubInternalWorkspacesContract } from '@/lib/api/contracts/founder-hub'
import { route } from '@/lib/api/route'
import { requireFounderHubService } from '@/lib/auth/founder-hub'
import { serviceBackend } from '@/lib/backend/sdk'

/** List mapped Founder Hub workspace UUIDs for nightly full reconciliation. */
export const GET = route(listFounderHubInternalWorkspacesContract, {
  auth: async ({ request }) => {
    requireFounderHubService(request.headers)
    return {}
  },
  handler: async ({ query }) => serviceBackend().listFounderHubWorkspaces(query.after, query.limit),
})
