import { isCampaignStudioConfigured } from '@/lib/ai/agents/campaign-studio'
import { videoSuggestHighlightsContract } from '@/lib/api/contracts/video-studio'
import { EDITOR_AI_RATE_LIMIT } from '@/lib/api/rate-limit-policy'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { checkRateLimit } from '@/lib/rate-limit'
import { isAiEnabled } from '@/lib/trpc/routers/launch'
import { suggestVideoHighlights } from '@/lib/video-studio/ai-server'

/** Highlight extraction over full transcripts can take up to two minutes. */
export const maxDuration = 120

/** Metered highlight clip suggestions grounded in source transcript timestamps. */
export const POST = route(videoSuggestHighlightsContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body, request }) => {
    if (!isCampaignStudioConfigured()) {
      return errorResponse(503, 'AI highlight suggestions are not configured in this environment.')
    }
    if (!(await isAiEnabled(access))) {
      return errorResponse(403, 'AI is disabled for this workspace.')
    }
    const limit = await checkRateLimit(`editor-ai:${access.organizationId}`, EDITOR_AI_RATE_LIMIT)
    if (!limit.allowed) {
      return errorResponse(429, 'Too many AI requests. Wait a minute and try again.')
    }
    return suggestVideoHighlights(
      access,
      body.items,
      body.durationMs,
      body.targetCount,
      body.maxClipSeconds,
      request.signal
    )
  },
})
