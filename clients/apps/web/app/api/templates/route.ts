import { NextResponse } from 'next/server'
import { getPublicFounderHubTemplatesContract } from '@/lib/api/contracts/founder-hub-templates'
import { route } from '@/lib/api/route'
import { FOUNDER_HUB_WEB_TEMPLATES } from '@/lib/founder-hub/web-templates'

/** Public curated meeting templates consumed by Shots Founder Hub Desktop. */
export const GET = route(getPublicFounderHubTemplatesContract, {
  auth: async () => null,
  handler: async () =>
    NextResponse.json(FOUNDER_HUB_WEB_TEMPLATES, {
      headers: {
        'cache-control': 'public, max-age=3600, s-maxage=86400, stale-while-revalidate=86400',
      },
    }),
})
