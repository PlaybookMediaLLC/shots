import { deleteEngagementTopicContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Delete an engagement topic watch. */
export const DELETE = route(deleteEngagementTopicContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, params }) => backendSDK(access).deleteEngagementTopic(params.topicId),
})
