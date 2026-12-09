import type { Metadata } from 'next'
import { redirect } from 'next/navigation'
import { DesktopCallbackClient } from '@/components/founder-hub/DesktopCallbackClient'
import { getLocalizedPath } from '@/lib/auth/page-access'
import {
  buildIntegrationCallbackDeeplink,
  firstSearchParam,
  formatIntegrationLabel,
  parseCallbackPort,
  resolveFounderHubDesktopScheme,
} from '@/lib/founder-hub/desktop-scheme'

export const metadata: Metadata = {
  title: 'Integration Callback · Founder Hub',
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
}

const CONNECTION_ID_PATTERN = /^[a-zA-Z0-9_-]{1,128}$/
const RETURN_TO_PATTERN = /^[a-zA-Z0-9_.:/%-]{1,2048}$/

type IntegrationCallbackPageProps = {
  params: Promise<{ locale: string }>
  searchParams: Promise<{
    flow?: string | string[]
    scheme?: string | string[]
    callback_port?: string | string[]
    integration_id?: string | string[]
    status?: string | string[]
    disconnected_connection_id?: string | string[]
    return_to?: string | string[]
  }>
}

/**
 * Callback handoff route (`/callback/integration`) returning integration status
 * to Shots Founder Hub Desktop or redirecting browser flows to Shots Integrations.
 */
export default async function FounderHubIntegrationCallbackPage({
  params,
  searchParams,
}: IntegrationCallbackPageProps) {
  const [{ locale }, query] = await Promise.all([params, searchParams])
  const flow = firstSearchParam(query.flow) === 'web' ? 'web' : 'desktop'

  if (flow === 'web') {
    redirect(getLocalizedPath(locale, '/settings/integrations'))
  }

  const integrationId = formatIntegrationLabel(query.integration_id)
  const rawStatus = firstSearchParam(query.status)
  const status = rawStatus === 'success' || rawStatus === 'cancelled' ? rawStatus : 'error'
  const rawDisconnectedId = firstSearchParam(query.disconnected_connection_id)?.trim()
  const disconnectedConnectionId =
    rawDisconnectedId && CONNECTION_ID_PATTERN.test(rawDisconnectedId)
      ? rawDisconnectedId
      : undefined
  const rawReturnTo = firstSearchParam(query.return_to)?.trim()
  const returnTo = rawReturnTo && RETURN_TO_PATTERN.test(rawReturnTo) ? rawReturnTo : undefined
  const safeScheme = resolveFounderHubDesktopScheme(query.scheme)
  const callbackPort = parseCallbackPort(query.callback_port)

  const deeplink = buildIntegrationCallbackDeeplink({
    scheme: safeScheme,
    integrationId,
    status,
    disconnectedConnectionId,
    returnTo,
  })

  const isSuccess = status === 'success'
  const title = isSuccess
    ? disconnectedConnectionId
      ? 'Integration disconnected'
      : 'Integration connected'
    : 'Integration could not be updated'
  const description = isSuccess
    ? 'Click the button below if Shots Founder Hub does not open automatically.'
    : 'Close this window and try again from Shots Founder Hub.'

  return (
    <DesktopCallbackClient
      eyebrow="Shots Founder Hub · Integrations"
      title={title}
      description={description}
      deeplink={deeplink}
      callbackPort={callbackPort}
      autoDeliver={isSuccess && callbackPort === undefined}
      showActions={isSuccess}
    />
  )
}
