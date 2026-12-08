import type { Metadata } from 'next'
import { redirect } from 'next/navigation'
import { DesktopCallbackClient } from '@/components/founder-hub/DesktopCallbackClient'
import { getLocalizedPath } from '@/lib/auth/page-access'
import {
  firstSearchParam,
  FOUNDER_HUB_CHECKOUT_SOURCES,
  resolveFounderHubDesktopScheme,
} from '@/lib/founder-hub/desktop-scheme'

export const metadata: Metadata = {
  title: 'Billing Callback · Founder Hub',
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
}

type BillingCallbackPageProps = {
  params: Promise<{ locale: string }>
  searchParams: Promise<{
    scheme?: string | string[]
    checkout?: string | string[]
    checkout_type?: string | string[]
    source?: string | string[]
  }>
}

const VALID_CHECKOUT = new Set(['trial', 'paid', 'canceled', 'failed'])
const VALID_CHECKOUT_TYPE = new Set(['trial', 'paid'])

/**
 * Billing refresh callback route (`/callback/billing`) returning desktop/mobile
 * checkout completion back to Shots Founder Hub via its registered URL scheme.
 */
export default async function FounderHubBillingCallbackPage({
  params,
  searchParams,
}: BillingCallbackPageProps) {
  const [{ locale }, query] = await Promise.all([params, searchParams])
  const rawScheme = firstSearchParam(query.scheme)?.trim()

  if (!rawScheme) {
    redirect(getLocalizedPath(locale, '/settings/billing'))
  }

  const safeScheme = resolveFounderHubDesktopScheme(rawScheme)
  const deeplinkParams = new URLSearchParams()
  const checkout = firstSearchParam(query.checkout)
  const checkoutType = firstSearchParam(query.checkout_type)
  const source = firstSearchParam(query.source)

  if (checkout && VALID_CHECKOUT.has(checkout)) {
    deeplinkParams.set('checkout', checkout)
  }
  if (checkoutType && VALID_CHECKOUT_TYPE.has(checkoutType)) {
    deeplinkParams.set('checkout_type', checkoutType)
  }
  if (source && FOUNDER_HUB_CHECKOUT_SOURCES.has(source)) {
    deeplinkParams.set('source', source)
  }

  const suffix = deeplinkParams.toString() ? `?${deeplinkParams.toString()}` : ''
  const deeplink = `${safeScheme}://billing/refresh${suffix}`

  return (
    <DesktopCallbackClient
      eyebrow="Shots Founder Hub · Billing"
      title="Returning to Shots Founder Hub"
      description="Click the button below if Shots Founder Hub does not open automatically to refresh your subscription."
      deeplink={deeplink}
      autoDeliver
      showActions
    />
  )
}
