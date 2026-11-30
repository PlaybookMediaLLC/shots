import { videoSuggestHighlightsContract } from '@/lib/api/contracts/video-studio'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { isCampaignStudioConfigured } from '@/lib/ai/agents/campaign-studio'
import { isAiEnabled } from '@/lib/trpc/routers/launch'
import { suggestVideoHighlights } from '@/lib/video-studio/ai-server'

/** Metered highlight clip suggestions grounded in source transcript timestamps. */
export const POST = route(videoSuggestHighlightsContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body }) => {
    if (!isCampaignStudioConfigured()) {
      return errorResponse(503, 'AI highlight suggestions are not configured in this environment.')
    }
    if (!(await isAiEnabled(access))) {
      return errorResponse(403, 'AI is disabled for this workspace.')
    }
    return suggestVideoHighlights(
      access,
      body.items,
      body.durationMs,
      body.targetCount,
      body.maxClipSeconds
    )
  },
})
