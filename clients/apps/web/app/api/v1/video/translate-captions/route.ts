import { isCampaignStudioConfigured } from '@/lib/ai/agents/campaign-studio'
import { videoTranslateCaptionsContract } from '@/lib/api/contracts/video-studio'
import { EDITOR_AI_RATE_LIMIT } from '@/lib/api/rate-limit-policy'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { checkRateLimit } from '@/lib/rate-limit'
import { isAiEnabled } from '@/lib/trpc/routers/launch'
import { translateCaptionCues } from '@/lib/video-studio/ai-server'

/** Multi-batch caption translation can take up to two minutes on long tracks. */
export const maxDuration = 120

/** Metered, reviewable caption translation retaining source timings and transcript. */
export const POST = route(videoTranslateCaptionsContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body, request }) => {
    if (!isCampaignStudioConfigured()) {
      return errorResponse(503, 'AI subtitle translation is not configured in this environment.')
    }
    if (!(await isAiEnabled(access))) {
      return errorResponse(403, 'AI is disabled for this workspace.')
    }
    const limit = await checkRateLimit(`editor-ai:${access.organizationId}`, EDITOR_AI_RATE_LIMIT)
    if (!limit.allowed) {
      return errorResponse(429, 'Too many AI requests. Wait a minute and try again.')
    }
    return translateCaptionCues(
      access,
      body.items,
      body.targetLanguage,
      body.targetLanguageLabel,
      request.signal
    )
  },
})
