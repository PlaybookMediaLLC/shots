import type { Metadata } from 'next'
import { redirect } from 'next/navigation'
import { getLocalizedPath } from '@/lib/auth/page-access'

export const metadata: Metadata = {
  title: 'Account · Founder Hub',
  robots: { index: false, follow: false },
}

type LegacyAppIndexProps = {
  params: Promise<{ locale: string }>
}

/** Legacy `/app` route migrated from `founder-hub/apps/web` to the dedicated Founder Hub experience. */
export default async function LegacyFounderHubAppIndexPage({ params }: LegacyAppIndexProps) {
  const { locale } = await params
  redirect(getLocalizedPath(locale, '/hub'))
}
