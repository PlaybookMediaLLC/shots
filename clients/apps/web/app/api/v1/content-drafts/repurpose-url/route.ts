import { repurposeUrlContract } from '@/lib/api/contracts/audience-growth'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK, orNull } from '@/lib/backend/sdk'
import { aiUnavailable } from '@/lib/write/ai-route'
import { repurposeUrlToPosts, UrlRepurposeError } from '@/lib/write/audience-ai'

/** URL repurposing fetches the source page and runs a structured model call. */
export const maxDuration = 60

/** Fetch a public changelog or blog URL safely and repurpose it into channel-tailored drafts. */
export const POST = route(repurposeUrlContract, {
  auth: organizationAccess('artifact:edit'),
  handler: async ({ access, body }) => {
    const unavailable = await aiUnavailable(access)
    if (unavailable) return unavailable
    const primaryChannel = body.channels[0] ?? 'x'
    const context = body.socialSetId
      ? await orNull(
          backendSDK(access).getSocialSetWritingContext(body.socialSetId, primaryChannel)
        )
      : null
    try {
      return await repurposeUrlToPosts(access, { channels: body.channels, url: body.url }, context)
    } catch (cause) {
      if (cause instanceof UrlRepurposeError) {
        return errorResponse(cause.status, cause.message)
      }
      throw cause
    }
  },
})
