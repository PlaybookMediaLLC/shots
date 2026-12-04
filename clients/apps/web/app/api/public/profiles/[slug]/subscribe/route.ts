import { BackendSDKError } from 'screenshot-studio-backend-sdk'
import { getClientIdentifier } from '@/lib/api/client-identity'
import { subscribePublicProfileContract } from '@/lib/api/contracts/audience-growth'
import { PUBLIC_PROFILE_SUBSCRIBE_RATE_LIMIT } from '@/lib/api/rate-limit-policy'
import { errorResponse, route } from '@/lib/api/route'
import { publicAccess } from '@/lib/api/route-auth'
import { serviceBackend } from '@/lib/backend/sdk'
import { checkRateLimit } from '@/lib/rate-limit'

/** Public email capture endpoint for a social set's public profile hub. */
export const POST = route(subscribePublicProfileContract, {
  auth: publicAccess,
  handler: async ({ body, params, request }) => {
    const limit = await checkRateLimit(
      `${getClientIdentifier(request.headers)}:${params.slug}`,
      PUBLIC_PROFILE_SUBSCRIBE_RATE_LIMIT
    )
    if (!limit.allowed) {
      return errorResponse(429, 'Too many subscription attempts. Try again in a few minutes.')
    }
    try {
      await serviceBackend().subscribePublicProfile(params.slug, body)
      // Return a uniform response so visitors cannot enumerate whether an email
      // address is already subscribed or previously unsubscribed.
      return { subscribed: true }
    } catch (cause) {
      if (cause instanceof BackendSDKError && (cause.status === 404 || cause.status === 400)) {
        return errorResponse(
          cause.status === 404 ? 404 : 400,
          cause.status === 404 ? 'Profile not found.' : cause.message
        )
      }
      throw cause
    }
  },
})
