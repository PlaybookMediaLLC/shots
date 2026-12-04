import { seedContentPillarsContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Seed the 4 default developer/founder content pillars for a social set. */
export const POST = route(seedContentPillarsContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, params }) => backendSDK(access).seedContentPillars(params.id),
})
