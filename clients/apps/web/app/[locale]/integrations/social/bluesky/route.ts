import { blueskyConnectionCompleteSchema } from 'screenshot-studio-backend-sdk'
import { requireSessionAccess } from '@/lib/auth/access'
import { backendSDK } from '@/lib/backend/sdk'
import { socialOAuthErrorResponse } from '@/lib/tenant/social-oauth-start'

const headers = { 'Cache-Control': 'no-store', 'Referrer-Policy': 'no-referrer' }

/** Go resolves the original workspace using the initiating user, session and state. */
export async function GET(request: Request): Promise<Response> {
  const params = new URL(request.url).searchParams
  const body = blueskyConnectionCompleteSchema.safeParse({
    state: params.get('state'),
    callback: { code: params.get('code'), issuer: params.get('iss') },
  })
  if (
    !body.success ||
    params.has('error') ||
    ['code', 'state', 'iss'].some((key) => params.getAll(key).length !== 1)
  ) {
    return new Response('Bluesky sign-in was cancelled or incomplete. Start a new connection.', {
      status: 400,
      headers,
    })
  }
  try {
    const session = await requireSessionAccess(request.headers)
    const result = await backendSDK({ ...session, organizationId: '' }).completeBlueskyConnection(
      body.data
    )
    const path = result.returnPath || '/settings/publishing-brands'
    return new Response(null, {
      status: 303,
      headers: { ...headers, Location: `${path}?connected=bluesky` },
    })
  } catch (error) {
    const response = socialOAuthErrorResponse(error)
    return new Response(response.body, { status: response.status, headers })
  }
}
