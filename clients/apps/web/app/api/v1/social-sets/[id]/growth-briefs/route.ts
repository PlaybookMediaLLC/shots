import { listGrowthBriefsContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List inspectable weekly growth briefs for a social set (RFC 040). */
export const GET = route(listGrowthBriefsContract, {
  auth: tenantAccess(listGrowthBriefsContract.access),
  handler: ({ access, params, query }) =>
    backendSDK(access).listGrowthBriefs(params.id, query.limit ?? 8),
})
