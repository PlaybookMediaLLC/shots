import { NextResponse } from 'next/server'
import { getPublicFounderHubShortcutsContract } from '@/lib/api/contracts/founder-hub-shortcuts'
import { route } from '@/lib/api/route'
import { FOUNDER_HUB_WEB_SHORTCUTS } from '@/lib/founder-hub/web-shortcuts'

/** Public curated AI prompt shortcuts consumed by Shots Founder Hub Desktop. */
export const GET = route(getPublicFounderHubShortcutsContract, {
  auth: async () => null,
  handler: async () =>
    NextResponse.json(FOUNDER_HUB_WEB_SHORTCUTS, {
      headers: {
        'cache-control': 'public, max-age=3600, s-maxage=86400, stale-while-revalidate=86400',
      },
    }),
})
