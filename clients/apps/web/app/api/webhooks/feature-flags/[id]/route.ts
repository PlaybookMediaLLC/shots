import { z } from 'zod'
import { featureFlagWebhookContract } from '@/lib/api/contracts/webhooks'
import { route } from '@/lib/api/route'
import { AuthorizationError } from '@/lib/auth/access'
import { serviceBackend } from '@/lib/backend/sdk'

/** Forward exact raw webhook bytes and HMAC signature header to Go for LaunchDarkly/PostHog verification. */
export const POST = route(featureFlagWebhookContract, {
  auth: async ({ request }) => {
    const signature =
      request.headers.get('x-ld-signature') ??
      request.headers.get('x-posthog-signature') ??
      request.headers.get('x-shots-signature')
    if (!signature) throw new AuthorizationError('Missing feature-flag webhook signature.', 401)
    return z.object({ signature: z.string().min(1).max(4096) }).parse({ signature })
  },
  handler: ({ access, params, body }) =>
    serviceBackend().acceptFeatureFlagWebhook(params.id, access.signature, body),
})
