import { generateHooksContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK, orNull } from '@/lib/backend/sdk'
import { aiUnavailable, writingContext } from '@/lib/write/ai-route'
import { generateHookAngles } from '@/lib/write/audience-ai'

/** Hook generation runs a single structured model call. */
export const maxDuration = 60

/** Generate 4 distinct audience-growth hooks (story, proof, contrast, tactical) in the set's voice. */
export const POST = route(generateHooksContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body }) => {
    const unavailable = await aiUnavailable(access)
    if (unavailable) return unavailable
    const context = body.draftId
      ? await writingContext(access, body.draftId, body.channel)
      : body.socialSetId
        ? await orNull(
            backendSDK(access).getSocialSetWritingContext(body.socialSetId, body.channel)
          )
        : null
    return generateHookAngles(access, { channel: body.channel, topic: body.topic }, context)
  },
})
