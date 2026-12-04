import {
  createEngagementTopicContract,
  listEngagementTopicsContract,
} from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List ICP engagement radar topics for the workspace. */
export const GET = route(listEngagementTopicsContract, {
  auth: organizationAccess('artifact:read'),
  handler: ({ access }) => backendSDK(access).listEngagementTopics(),
})

/** Create an ICP engagement radar topic watch. */
export const POST = route(createEngagementTopicContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, body }) => backendSDK(access).createEngagementTopic(body),
})
