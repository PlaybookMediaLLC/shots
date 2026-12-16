import { redirect } from 'next/navigation'
import { getLocalizedPath } from '@/lib/auth/page-access'
import { libraryRedirectHref } from '@/lib/platform/navigation'

/** Canonical Canvas library lives at `/library?type=canvas`; old links preserve query filters. */
export default async function CanvasPage({
  params,
  searchParams,
}: {
  params: Promise<{ locale: string }>
  searchParams: Promise<Record<string, string | string[] | undefined>>
}) {
  const [{ locale }, query] = await Promise.all([params, searchParams])
  redirect(getLocalizedPath(locale, libraryRedirectHref('canvas', query)))
}
