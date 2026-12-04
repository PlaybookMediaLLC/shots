import { NextResponse } from 'next/server'
import { BackendSDKError } from 'screenshot-studio-backend-sdk'
import { getClientIdentifier } from '@/lib/api/client-identity'
import { recordPublicAttributionContract } from '@/lib/api/contracts/audience-growth'
import { PUBLIC_ATTRIBUTION_RATE_LIMIT } from '@/lib/api/rate-limit-policy'
import { errorResponse, route } from '@/lib/api/route'
import { publicAccess } from '@/lib/api/route-auth'
import { serviceBackend } from '@/lib/backend/sdk'
import { checkRateLimit } from '@/lib/rate-limit'

/** Public signup attribution endpoint backing the embeddable "Where did you hear about us?" widget. */
export const POST = route(recordPublicAttributionContract, {
  auth: publicAccess,
  handler: async ({ body, params, request }) => {
    const limit = await checkRateLimit(
      `${getClientIdentifier(request.headers)}:${params.orgId}`,
      PUBLIC_ATTRIBUTION_RATE_LIMIT
    )
    if (!limit.allowed) {
      return errorResponse(429, 'Too many attribution submissions. Try again later.')
    }
    try {
      const result = await serviceBackend().recordAttributionEvent(params.orgId, body)
      return NextResponse.json(result, {
        headers: {
          'Access-Control-Allow-Origin': '*',
          'Cache-Control': 'no-store',
        },
        status: 201,
      })
    } catch (cause) {
      if (cause instanceof BackendSDKError && (cause.status === 404 || cause.status === 400)) {
        return errorResponse(
          cause.status === 404 ? 404 : 400,
          cause.status === 404 ? 'Workspace not found.' : cause.message
        )
      }
      throw cause
    }
  },
})

/** CORS preflight for the embeddable signup attribution widget. */
export async function OPTIONS(): Promise<Response> {
  return new NextResponse(null, {
    headers: {
      'Access-Control-Allow-Headers': 'Content-Type',
      'Access-Control-Allow-Methods': 'POST, OPTIONS',
      'Access-Control-Allow-Origin': '*',
    },
    status: 204,
  })
}
