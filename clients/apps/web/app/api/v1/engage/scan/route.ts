import { scanEngagementTopicsContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Scan public Hacker News, Bluesky, and Reddit feeds for active ICP topics. */
export const POST = route(scanEngagementTopicsContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, body }) => backendSDK(access).scanEngagementTopics(body?.topicId),
})
