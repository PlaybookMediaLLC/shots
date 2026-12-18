import { z } from 'zod'

/** AT Protocol clients are identified by a public, canonical metadata URL. */
export function GET(): Response {
  const configured = z.url({ protocol: /^https$/ }).safeParse(process.env.NEXT_PUBLIC_APP_URL)
  if (!configured.success) return new Response(null, { status: 404 })
  const url = new URL(configured.data)
  if (url.username || url.password || url.port || url.pathname !== '/' || url.search || url.hash)
    return new Response(null, { status: 404 })
  const { origin } = url
  return Response.json(
    {
      client_id: `${origin}/oauth-client-metadata.json`,
      client_name: 'Shots',
      client_uri: origin,
      application_type: 'web',
      grant_types: ['authorization_code', 'refresh_token'],
      response_types: ['code'],
      redirect_uris: [`${origin}/integrations/social/bluesky`],
      scope: 'atproto transition:generic',
      token_endpoint_auth_method: 'none',
      dpop_bound_access_tokens: true,
    },
    { headers: { 'Cache-Control': 'public, max-age=300' } }
  )
}
