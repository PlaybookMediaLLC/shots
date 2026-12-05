import { applyGrowthInsightContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Apply one growth brief insight directly to the social set's Voice Memory rules. */
export const POST = route(applyGrowthInsightContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, params }) =>
    backendSDK(access).applyGrowthInsight(params.id, params.briefId, params.insightId),
})
