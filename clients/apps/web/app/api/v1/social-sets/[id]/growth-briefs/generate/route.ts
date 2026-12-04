import { generateGrowthBriefContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Generate a fresh inspectable weekly growth brief for a social set. */
export const POST = route(generateGrowthBriefContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, body, params }) =>
    backendSDK(access).generateGrowthBrief(params.id, body?.days ?? 30),
})
