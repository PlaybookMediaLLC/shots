import type { Metadata } from 'next'
import { notFound, redirect } from 'next/navigation'
import { getLocalizedPath } from '@/lib/auth/page-access'
import {
  firstSearchParam,
  FOUNDER_HUB_CHECKOUT_SOURCES,
  resolveFounderHubDesktopScheme,
} from '@/lib/founder-hub/desktop-scheme'

export const metadata: Metadata = {
  title: 'Workspace · Founder Hub',
  robots: { index: false, follow: false },
}

const VALID_BILLING_PERIODS = new Set(['monthly', 'yearly'])

type LegacyAppSectionProps = {
  params: Promise<{ locale: string; section: string }>
  searchParams: Promise<{
    period?: string | string[]
    source?: string | string[]
    scheme?: string | string[]
  }>
}

/**
 * Legacy `/app/*` portal routes migrated from `founder-hub/apps/web` into Shots
 * (the dedicated `/hub/*` Founder Hub workspace and `/settings/billing`).
 * Static sibling routes (`/app/integration` and `/app/google-drive-picker`) handle their own
 * interactive desktop OAuth / Nango handoffs.
 */
export default async function LegacyFounderHubAppSectionPage({
  params,
  searchParams,
}: LegacyAppSectionProps) {
  const [{ locale, section }, query] = await Promise.all([params, searchParams])

  if (section === 'account') {
    redirect(getLocalizedPath(locale, '/hub/account'))
  }

  if (
    section === 'checkout' ||
    section === 'portal' ||
    section === 'switch-plan' ||
    section === 'team-checkout'
  ) {
    const forward = new URLSearchParams()
    if (section === 'checkout' || section === 'switch-plan') {
      forward.set('plan', 'founder_hub')
    }
    const period = firstSearchParam(query.period)
    if (period && VALID_BILLING_PERIODS.has(period)) {
      forward.set('period', period)
    }
    const source = firstSearchParam(query.source)
    if (source && FOUNDER_HUB_CHECKOUT_SOURCES.has(source)) {
      forward.set('source', source)
    }
    if (firstSearchParam(query.scheme)) {
      forward.set('scheme', resolveFounderHubDesktopScheme(query.scheme))
    }
    const suffix = forward.toString() ? `?${forward.toString()}` : ''
    redirect(getLocalizedPath(locale, `/settings/billing${suffix}`))
  }

  if (section === 'team') {
    redirect(getLocalizedPath(locale, '/hub/team'))
  }

  if (section === 'crm') {
    redirect(getLocalizedPath(locale, '/hub/crm'))
  }

  if (section === 'referrals') {
    redirect(getLocalizedPath(locale, '/hub/referrals'))
  }

  notFound()
}
