import { isCampaignStudioConfigured } from '@/lib/ai/agents/campaign-studio'
import { videoTranscribeContract } from '@/lib/api/contracts/video-studio'
import { EDITOR_AI_RATE_LIMIT } from '@/lib/api/rate-limit-policy'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { checkRateLimit } from '@/lib/rate-limit'
import { isAiEnabled } from '@/lib/trpc/routers/launch'
import { transcribeVideoAudio } from '@/lib/video-studio/ai-server'
import { validateVoiceMemo } from '@/lib/write/voice-memo'

/** Video audio transcription can take up to two minutes on longer recordings. */
export const maxDuration = 120

/** Metered, workspace-scoped video audio transcription returning editable timed cues. */
export const POST = route(videoTranscribeContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body, request }) => {
    if (!isCampaignStudioConfigured()) {
      return errorResponse(503, 'AI transcription is not configured in this environment.')
    }
    if (!(await isAiEnabled(access))) {
      return errorResponse(403, 'AI is disabled for this workspace.')
    }
    const limit = await checkRateLimit(`editor-ai:${access.organizationId}`, EDITOR_AI_RATE_LIMIT)
    if (!limit.allowed) {
      return errorResponse(429, 'Too many AI requests. Wait a minute and try again.')
    }
    const audio = Buffer.from(body.audio, 'base64')
    try {
      validateVoiceMemo(audio, body.mediaType)
    } catch (error) {
      return errorResponse(422, error instanceof Error ? error.message : 'Invalid audio.')
    }
    return transcribeVideoAudio(access, audio, body.mediaType, body.durationMs, request.signal)
  },
})
