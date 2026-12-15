import { NextResponse } from 'next/server'
import { z } from 'zod'
import {
  revokeAllSessionsContract,
  revokeAllSessionsResultSchema,
} from '@/lib/api/contracts/settings-platform'
import { failureForStatus, toErrorBody } from '@/lib/api/platform-errors'
import { route } from '@/lib/api/route'
import { sessionAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

const SESSION_COOKIE_NAMES = [
  'better-auth.session_token',
  '__Secure-better-auth.session_token',
  'better-auth.session_data',
  '__Secure-better-auth.session_data',
] as const

/** Sign out of every active browser session and revoke OAuth tokens atomically. */
export const POST = route(revokeAllSessionsContract, {
  auth: sessionAccess,
  handler: async ({ access, requestId }) => {
    const raw = await backendSDK({ ...access, organizationId: '' }).revokeAllSessions()
    const parsed = revokeAllSessionsResultSchema.safeParse(raw)
    let response: NextResponse
    if (parsed.success) {
      response = NextResponse.json(parsed.data, { status: 200 })
    } else {
      console.error(
        'Platform API route failed.',
        JSON.stringify({ requestId, route: revokeAllSessionsContract.path }),
        new Error(
          `The backend answered an unexpected revoke-all result: ${z.prettifyError(parsed.error)}`
        )
      )
      response = NextResponse.json(toErrorBody(failureForStatus(500, 'Internal server error.')), {
        status: 500,
      })
    }
    for (const name of SESSION_COOKIE_NAMES) {
      response.cookies.set(name, '', {
        httpOnly: true,
        maxAge: 0,
        path: '/',
        sameSite: 'lax',
        secure: name.startsWith('__Secure-'),
      })
    }
    return response
  },
})
