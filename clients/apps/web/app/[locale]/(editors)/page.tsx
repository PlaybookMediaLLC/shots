import { headers } from 'next/headers'
import { redirect } from 'next/navigation'
import { getLocalizedPath, getPageAccess } from '@/lib/auth/page-access'
import { signedInRootTarget } from '@/lib/platform/navigation'

type RootPageProps = {
  params: Promise<{ locale: string }>
  searchParams: Promise<Record<string, string | string[] | undefined>>
}

/**
 * Signed-in `/` lands on `/home` so the root address and the brand logo agree.
 * Legacy editor bookmarks (`?project=`, `?editor=`, `?storeProject=`, `?asset=`,
 * `?design=`, `?template=`, `?start=`) keep redirecting to `/editor` with their
 * query string intact; signed-out visitors open sign-in directly.
 */
export default async function RootPage({ params, searchParams }: RootPageProps) {
  const [{ locale }, requestHeaders] = await Promise.all([params, headers()])
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(await searchParams))
    for (const item of [value ?? []].flat()) query.append(key, item)
  const search = query.size ? `?${query}` : ''
  const access = await getPageAccess(requestHeaders)
  redirect(getLocalizedPath(locale, access ? signedInRootTarget(query) : `/sign-in${search}`))
}
