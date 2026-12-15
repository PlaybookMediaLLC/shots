import { draftEngagementReplyContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK, orNull } from '@/lib/backend/sdk'
import { aiUnavailable } from '@/lib/write/ai-route'
import { draftHelpfulReply } from '@/lib/write/audience-ai'

/** Engagement reply drafting runs a single model call. */
export const maxDuration = 60

/** Draft a helpful, zero-pitch technical reply for human review before posting manually. */
export const POST = route(draftEngagementReplyContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body }) => {
    const unavailable = await aiUnavailable(access)
    if (unavailable) return unavailable
    const context = body.socialSetId
      ? await orNull(backendSDK(access).getSocialSetWritingContext(body.socialSetId, 'x'))
      : null
    return draftHelpfulReply(access, body, context)
  },
})
