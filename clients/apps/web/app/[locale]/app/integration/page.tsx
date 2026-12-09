import type { Metadata } from 'next'
import { DesktopIntegrationClient } from '@/components/founder-hub/DesktopIntegrationClient'
import {
  firstSearchParam,
  formatIntegrationLabel,
  parseCallbackPort,
  parseIntegrationSlug,
  resolveFounderHubDesktopScheme,
} from '@/lib/founder-hub/desktop-scheme'
import { isDesktopIntegrationHandoff } from '@/lib/founder-hub/integration-handoff'

export const metadata: Metadata = {
  title: 'Connect Integration · Founder Hub',
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
}

type IntegrationHandoffProps = {
  searchParams: Promise<{
    integration_id?: string | string[]
    provider?: string | string[]
    scheme?: string | string[]
    action?: string | string[]
    flow?: string | string[]
    handoff?: string | string[]
    callback_port?: string | string[]
    return_to?: string | string[]
  }>
}

const RETURN_TO_PATTERN = /^[a-zA-Z0-9_.:/%-]{1,2048}$/

/**
 * Desktop Nango OAuth / Connect UI handoff route (`/app/integration`) opened by
 * Shots Founder Hub Desktop when connecting Calendar, Google Drive, Slack, Notion, Linear, or CRMs.
 * Kept free of server-side redirects so `#session_token=` is scrubbed client-side without leaking.
 */
export default async function DesktopIntegrationHandoffPage({
  searchParams,
}: IntegrationHandoffProps) {
  const query = await searchParams
  const rawIntegrationId =
    firstSearchParam(query.integration_id) ?? firstSearchParam(query.provider)
  const integrationId = parseIntegrationSlug(rawIntegrationId)
  const displayLabel = formatIntegrationLabel(rawIntegrationId)
  const safeScheme = resolveFounderHubDesktopScheme(query.scheme)
  const callbackPort = parseCallbackPort(query.callback_port)
  const rawAction = firstSearchParam(query.action)
  const action: 'connect' | 'reconnect' | 'disconnect' =
    rawAction === 'reconnect' || rawAction === 'disconnect' ? rawAction : 'connect'
  const rawFlow = firstSearchParam(query.flow)
  const flow: 'desktop' | 'web' = rawFlow === 'web' ? 'web' : 'desktop'
  const isNangoHandoff = isDesktopIntegrationHandoff({
    pathname: '/app/integration',
    search: {
      flow: rawFlow,
      handoff: firstSearchParam(query.handoff),
      action,
    },
  })
  const rawReturnTo = firstSearchParam(query.return_to)?.trim()
  const returnTo = rawReturnTo && RETURN_TO_PATTERN.test(rawReturnTo) ? rawReturnTo : undefined

  return (
    <DesktopIntegrationClient
      integrationId={integrationId}
      displayLabel={displayLabel}
      action={action}
      flow={flow}
      isDesktopNangoHandoff={isNangoHandoff}
      safeScheme={safeScheme}
      callbackPort={callbackPort}
      returnTo={returnTo}
    />
  )
}
