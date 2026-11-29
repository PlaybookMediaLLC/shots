import { videoTranscribeContract } from '@/lib/api/contracts/video-studio'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { isCampaignStudioConfigured } from '@/lib/ai/agents/campaign-studio'
import { isAiEnabled } from '@/lib/trpc/routers/launch'
import { transcribeVideoAudio } from '@/lib/video-studio/ai-server'
import { validateVoiceMemo } from '@/lib/write/voice-memo'

/** Metered, workspace-scoped video audio transcription returning editable timed cues. */
export const POST = route(videoTranscribeContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body }) => {
    if (!isCampaignStudioConfigured()) {
      return errorResponse(503, 'AI transcription is not configured in this environment.')
    }
    if (!(await isAiEnabled(access))) {
      return errorResponse(403, 'AI is disabled for this workspace.')
    }
    const audio = Buffer.from(body.audio, 'base64')
    try {
      validateVoiceMemo(audio, body.mediaType)
    } catch (error) {
      return errorResponse(422, error instanceof Error ? error.message : 'Invalid audio.')
    }
    return transcribeVideoAudio(access, audio, body.mediaType, body.durationMs)
  },
})
