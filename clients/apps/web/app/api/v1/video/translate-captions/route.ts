import { videoTranslateCaptionsContract } from '@/lib/api/contracts/video-studio'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { isCampaignStudioConfigured } from '@/lib/ai/agents/campaign-studio'
import { isAiEnabled } from '@/lib/trpc/routers/launch'
import { translateCaptionCues } from '@/lib/video-studio/ai-server'

/** Metered, reviewable caption translation retaining source timings and transcript. */
export const POST = route(videoTranslateCaptionsContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body }) => {
    if (!isCampaignStudioConfigured()) {
      return errorResponse(503, 'AI subtitle translation is not configured in this environment.')
    }
    if (!(await isAiEnabled(access))) {
      return errorResponse(403, 'AI is disabled for this workspace.')
    }
    return translateCaptionCues(access, body.items, body.targetLanguage, body.targetLanguageLabel)
  },
})
