import { listEngagementOpportunitiesContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List surfaced public engagement opportunities for human-only replies. */
export const GET = route(listEngagementOpportunitiesContract, {
  auth: tenantAccess(listEngagementOpportunitiesContract.access),
  handler: ({ access, query }) =>
    backendSDK(access).listEngagementOpportunities(query.status ?? '', query.limit ?? 40),
})
