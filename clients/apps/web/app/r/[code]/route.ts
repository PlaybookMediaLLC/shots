import { NextResponse } from 'next/server'
import { orNull, serviceBackend } from '@/lib/backend/sdk'

const CODE_RE = /^[A-Za-z0-9]{4,32}$/

/** Public short-link redirect tracker: increments click count and redirects to the validated destination. */
export async function GET(
  _request: Request,
  context: { params: Promise<{ code: string }> }
): Promise<Response> {
  const { code } = await context.params
  if (!CODE_RE.test(code)) {
    return NextResponse.json({ error: 'Short link not found.' }, { status: 404 })
  }
  const resolved = await orNull(serviceBackend().resolveShortLinkClick(code))
  if (!resolved?.destinationUrl) {
    return NextResponse.json({ error: 'Short link not found.' }, { status: 404 })
  }
  return NextResponse.redirect(resolved.destinationUrl, {
    headers: { 'Cache-Control': 'no-store' },
    status: 302,
  })
}
