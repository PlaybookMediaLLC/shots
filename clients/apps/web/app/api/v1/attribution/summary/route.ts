import { getAttributionSummaryContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Read aggregated social attribution clicks and signups. */
export const GET = route(getAttributionSummaryContract, {
  auth: tenantAccess(getAttributionSummaryContract.access),
  handler: ({ access, query }) => backendSDK(access).getAttributionSummary(query.days ?? 30),
})
