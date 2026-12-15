import { isCampaignStudioConfigured } from '@/lib/ai/agents/campaign-studio'
import { getWorkspaceAiInstructions } from '@/lib/ai/assistant/product-context'
import { withAiCredits } from '@/lib/ai/metering'
import { TranslationResultError, translateStrings } from '@/lib/ai/store-screenshots/translate'
import { storeTranslateContract } from '@/lib/api/contracts/store-screenshots'
import { EDITOR_AI_RATE_LIMIT } from '@/lib/api/rate-limit-policy'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { checkRateLimit } from '@/lib/rate-limit'
import { isAiEnabled } from '@/lib/trpc/routers/launch'

/** Translation batches can take a little while on slower models. */
export const maxDuration = 60

/** Translate store screenshot strings into one locale, charged to AI credits. */
export const POST = route(storeTranslateContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body }) => {
    if (!isCampaignStudioConfigured())
      return errorResponse(503, 'AI translation is not configured on this server.')
    if (!(await isAiEnabled(access)))
      return errorResponse(403, 'AI is turned off for this workspace.')
    const limit = await checkRateLimit(`editor-ai:${access.organizationId}`, EDITOR_AI_RATE_LIMIT)
    if (!limit.allowed)
      return errorResponse(429, 'Too many AI requests. Wait a minute and try again.')
    if (body.sourceLocale === body.targetLocale)
      return errorResponse(400, 'Choose a different target language.')
    const aiInstructions = await getWorkspaceAiInstructions(access)
    try {
      const translations = await withAiCredits(access, () => translateStrings(body, aiInstructions))
      return { translations }
    } catch (cause) {
      if (cause instanceof TranslationResultError) return errorResponse(503, cause.message)
      throw cause
    }
  },
})
