import { updateEngagementOpportunityContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Update status or save a human-reviewed reply draft for an engagement opportunity. */
export const PATCH = route(updateEngagementOpportunityContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, body, params }) =>
    backendSDK(access).updateEngagementOpportunity(params.itemId, body),
})
