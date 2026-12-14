import { isCampaignStudioConfigured } from '@/lib/ai/agents/campaign-studio'
import { getWorkspaceAiInstructions } from '@/lib/ai/assistant/product-context'
import { withAiCredits } from '@/lib/ai/metering'
import { suggestCopy } from '@/lib/ai/store-screenshots/copy'
import { storeCopyContract } from '@/lib/api/contracts/store-screenshots'
import { EDITOR_AI_RATE_LIMIT } from '@/lib/api/rate-limit-policy'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { getWorkspaceVoice } from '@/lib/launch/store'
import { checkRateLimit } from '@/lib/rate-limit'
import { isAiEnabled } from '@/lib/trpc/routers/launch'

/** Copy generation runs one model call. */
export const maxDuration = 60

/** Suggest headlines grounded in the supplied product facts, charged to AI credits. */
export const POST = route(storeCopyContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body }) => {
    if (!isCampaignStudioConfigured())
      return errorResponse(503, 'AI copy is not configured on this server.')
    if (!(await isAiEnabled(access)))
      return errorResponse(403, 'AI is turned off for this workspace.')
    const limit = await checkRateLimit(`editor-ai:${access.organizationId}`, EDITOR_AI_RATE_LIMIT)
    if (!limit.allowed)
      return errorResponse(429, 'Too many AI requests. Wait a minute and try again.')
    const [voice, aiInstructions] = await Promise.all([
      getWorkspaceVoice(access),
      getWorkspaceAiInstructions(access),
    ])
    return withAiCredits(access, () => suggestCopy(body, voice, aiInstructions))
  },
})
