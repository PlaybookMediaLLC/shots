'use client'

import Nango, { type ConnectUI } from '@nangohq/frontend'
import Link from 'next/link'
import { useCallback, useEffect, useRef, useState } from 'react'
import { CircleNotch } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { buildIntegrationCallbackDeeplink } from '@/lib/founder-hub/desktop-scheme'
import {
  consumePreparedNangoSessionToken,
  getConnectionErrorMessage,
  getIntegrationDisplay,
  getNangoAuthErrorType,
  prepareNangoSessionHandoff,
  usesHeadlessOAuth,
} from '@/lib/founder-hub/integration-handoff'
import {
  DesktopReturnActions,
  FounderHubHandoffCard,
  useDesktopReturn,
} from './HandoffCard'

type DesktopIntegrationClientProps = {
  integrationId: string | null
  displayLabel: string
  action: 'connect' | 'reconnect' | 'disconnect'
  flow: 'desktop' | 'web'
  isDesktopNangoHandoff: boolean
  safeScheme: string
  callbackPort?: number
  returnTo?: string
}

type FlowStatus = 'idle' | 'loading' | 'connecting' | 'success' | 'error'

/**
 * Interactive Nango OAuth / Connect UI handoff for Shots Founder Hub Desktop
 * (`/app/integration`), with a clean workspace fallback for direct browser visits.
 */
export function DesktopIntegrationClient({
  integrationId,
  displayLabel,
  action,
  flow,
  isDesktopNangoHandoff,
  safeScheme,
  callbackPort,
  returnTo,
}: DesktopIntegrationClientProps) {
  const effectiveId = integrationId ?? displayLabel
  const display = getIntegrationDisplay(effectiveId)
  const isGoogleCalendar = integrationId === 'google-calendar'
  const isOutlookCalendar = integrationId === 'outlook'
  const isConnectedCalendar = isGoogleCalendar || isOutlookCalendar
  const skipConnectUI = integrationId ? usesHeadlessOAuth(integrationId) : false

  const [sessionToken, setSessionToken] = useState<string | null | undefined>(
    isDesktopNangoHandoff ? undefined : null
  )
  const [status, setStatus] = useState<FlowStatus>('idle')
  const [connectionError, setConnectionError] = useState<string | null>(null)

  const statusRef = useRef<FlowStatus>('idle')
  const inFlightRef = useRef(false)
  const attemptRef = useRef(0)
  const nangoRef = useRef<Nango | null>(null)
  const connectUIRef = useRef<ConnectUI | null>(null)
  const disposedRef = useRef(false)
  const capturedRef = useRef(false)

  const { delivering, delivered, deliveryError, copied, deliver, copyLink } = useDesktopReturn(
    'Could not reach Shots Founder Hub automatically. Click "Open Shots Founder Hub" or copy the link below.'
  )

  const updateStatus = useCallback((next: FlowStatus) => {
    statusRef.current = next
    setStatus(next)
  }, [])

  const teardownNango = useCallback(() => {
    const nango = nangoRef.current
    const connect = connectUIRef.current
    nangoRef.current = null
    connectUIRef.current = null
    try {
      nango?.clear()
    } catch {
      // Ignore cleanup errors from partially initialized SDK instances.
    }
    try {
      connect?.close()
    } catch {
      // Ignore cleanup errors from closed Connect UI frames.
    }
  }, [])

  const successDeeplink = buildIntegrationCallbackDeeplink({
    scheme: safeScheme,
    integrationId: effectiveId,
    status: 'success',
    returnTo,
  })

  const cancelledDeeplink = buildIntegrationCallbackDeeplink({
    scheme: safeScheme,
    integrationId: effectiveId,
    status: 'cancelled',
    returnTo,
  })

  useEffect(() => {
    disposedRef.current = false
    if (!capturedRef.current) {
      capturedRef.current = true
      // Always scrub any stray #session_token fragment even if this is not a valid Nango handoff.
      prepareNangoSessionHandoff()
      if (
        isDesktopNangoHandoff &&
        integrationId &&
        (action === 'connect' || action === 'reconnect')
      ) {
        setSessionToken(consumePreparedNangoSessionToken({ integrationId, action }))
      } else if (isDesktopNangoHandoff) {
        setSessionToken(null)
      }
    }
    return () => {
      disposedRef.current = true
      inFlightRef.current = false
      attemptRef.current += 1
      teardownNango()
    }
  }, [action, integrationId, isDesktopNangoHandoff, teardownNango])

  const finishWithAuthError = useCallback(
    (attemptId: number, error: unknown) => {
      if (disposedRef.current || attemptRef.current !== attemptId) return
      const errorType = getNangoAuthErrorType(error)
      inFlightRef.current = false
      teardownNango()
      setConnectionError(getConnectionErrorMessage(errorType, display.name, integrationId ?? undefined))
      updateStatus('error')
    },
    [display.name, integrationId, teardownNango, updateStatus]
  )

  const finishWithSuccess = useCallback(
    (attemptId: number) => {
      if (disposedRef.current || attemptRef.current !== attemptId) return
      inFlightRef.current = false
      teardownNango()
      updateStatus('success')
      void deliver(successDeeplink, callbackPort)
    },
    [callbackPort, deliver, successDeeplink, teardownNango, updateStatus]
  )

  const handleCancelConnecting = () => {
    attemptRef.current += 1
    inFlightRef.current = false
    teardownNango()
    setConnectionError(null)
    updateStatus('idle')
  }

  const handleConnect = () => {
    if (inFlightRef.current || !sessionToken || !integrationId) return

    teardownNango()
    const attemptId = ++attemptRef.current
    inFlightRef.current = true
    setConnectionError(null)
    updateStatus('loading')

    try {
      if (skipConnectUI) {
        // nango.auth() opens the provider popup synchronously; keep it directly inside the click handler.
        const nango = new Nango({ connectSessionToken: sessionToken })
        nangoRef.current = nango
        const authPromise = nango.auth(integrationId, {
          detectClosedAuthWindow: true,
        })
        updateStatus('connecting')
        void authPromise
          .then(() => finishWithSuccess(attemptId))
          .catch((error: unknown) => finishWithAuthError(attemptId, error))
        return
      }

      const nango = new Nango()
      nangoRef.current = nango
      const connect = nango.openConnectUI({
        detectClosedAuthWindow: true,
        onEvent: (event) => {
          if (disposedRef.current || attemptRef.current !== attemptId) return
          if (event.type === 'close') {
            if (statusRef.current !== 'success' && statusRef.current !== 'error') {
              inFlightRef.current = false
              teardownNango()
              updateStatus('idle')
            }
          } else if (event.type === 'error') {
            finishWithAuthError(attemptId, { type: event.payload.errorType })
          } else if (event.type === 'connect') {
            finishWithSuccess(attemptId)
          }
        },
      })
      connectUIRef.current = connect
      updateStatus('connecting')
      connect.setSessionToken(sessionToken)
    } catch (error: unknown) {
      finishWithAuthError(attemptId, error)
    }
  }

  if (isDesktopNangoHandoff) {
    if (sessionToken === undefined) {
      return (
        <FounderHubHandoffCard eyebrow="Shots Founder Hub · Integrations">
          <p className="mt-4 text-sm text-neutral-400">Preparing connection handoff…</p>
        </FounderHubHandoffCard>
      )
    }

    if (!sessionToken || !integrationId) {
      return (
        <FounderHubHandoffCard
          eyebrow="Shots Founder Hub · Integrations"
          title="Connection link expired"
        >
          <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">
            This {display.name} connection link is invalid or expired. Return to Shots Founder Hub
            and start connecting again.
          </p>
          <div className="mt-6 flex flex-wrap items-center gap-3">
            <Button asChild>
              <Link href="/settings/integrations">Open Shots Integrations</Link>
            </Button>
          </div>
        </FounderHubHandoffCard>
      )
    }

    const consentProvider = isGoogleCalendar ? 'Google' : 'Microsoft'
    const isConnecting = status === 'connecting'
    const isLoading = status === 'loading'

    return (
      <FounderHubHandoffCard
        eyebrow={`Shots Founder Hub · ${action === 'reconnect' ? 'Reconnect' : 'Connect'} Integration`}
        title={status === 'success' ? `${display.name} connected` : `Connect ${display.name}`}
      >
        <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">
          {status === 'success'
            ? 'Your integration is ready. Return to Shots Founder Hub to finish syncing.'
            : isConnecting
              ? display.connectingHint
              : display.description}
        </p>

        {isConnectedCalendar && !isConnecting && status !== 'success' ? (
          <ul className="mt-4 list-disc space-y-1.5 pl-5 text-sm text-neutral-400">
            <li>
              Read-only access — Shots Founder Hub cannot create, edit, or delete calendar events.
            </li>
            <li>
              Data passes through Nango&apos;s encrypted proxy and stays local on your device.
            </li>
            <li>Event context is only included if you sync, share, or run AI on a note.</li>
          </ul>
        ) : null}

        {status === 'idle' || isLoading ? (
          <div className="mt-6 flex flex-wrap items-center gap-3">
            <Button type="button" disabled={isLoading} onClick={handleConnect}>
              {isLoading ? (
                <>
                  <CircleNotch className="mr-1.5 size-4 animate-spin" aria-hidden="true" />
                  Connecting…
                </>
              ) : isConnectedCalendar ? (
                `Continue to ${consentProvider}`
              ) : (
                `Connect ${display.name}`
              )}
            </Button>
          </div>
        ) : null}

        {isConnecting ? (
          <div className="mt-6 flex flex-wrap items-center gap-3">
            <Button type="button" variant="outline" onClick={handleCancelConnecting}>
              Cancel and try again
            </Button>
          </div>
        ) : null}

        {status === 'success' ? (
          <DesktopReturnActions
            primaryLabel="Open Shots Founder Hub"
            deliveredLabel="Connected — return to Founder Hub"
            deliveringLabel="Returning to Founder Hub…"
            delivering={delivering}
            delivered={delivered}
            copied={copied}
            hasLoopbackPort={callbackPort !== undefined}
            onDeliver={() => void deliver(successDeeplink, callbackPort)}
            onCopy={() => void copyLink(successDeeplink)}
          />
        ) : null}

        {status === 'error' ? (
          <div className="mt-5 space-y-4">
            <p
              role="alert"
              className="rounded-lg border border-red-500/30 bg-red-500/10 px-3.5 py-2.5 text-sm text-red-200"
            >
              {connectionError ?? 'Something went wrong. Please try again.'}
            </p>
            <Button
              type="button"
              onClick={() => {
                setConnectionError(null)
                updateStatus('idle')
                handleConnect()
              }}
            >
              Try again
            </Button>
          </div>
        ) : null}

        {deliveryError ? (
          <p
            role="alert"
            className="mt-4 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3.5 py-2.5 text-sm text-amber-200"
          >
            {deliveryError}
          </p>
        ) : null}

        {isConnectedCalendar && !isConnecting && status !== 'success' ? (
          <p className="mt-5 text-xs text-neutral-500">
            Read our{' '}
            <Link className="underline hover:text-neutral-300" href="/privacy-policy">
              Privacy Policy
            </Link>{' '}
            and{' '}
            <Link className="underline hover:text-neutral-300" href="/docs">
              calendar data instructions
            </Link>
            .
          </p>
        ) : null}
      </FounderHubHandoffCard>
    )
  }

  return (
    <FounderHubHandoffCard
      eyebrow="Shots Founder Hub · Integrations"
      title={action === 'disconnect' ? `Disconnect ${display.name}` : `Connect ${display.name}`}
    >
      <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">
        Manage your connected accounts in your Shots workspace settings. Once updated, return to
        Shots Founder Hub and your integration status syncs automatically.
      </p>
      <div className="mt-6 flex flex-wrap items-center gap-3">
        <Button asChild>
          <Link href="/settings/integrations">Open Shots Integrations</Link>
        </Button>
        {flow === 'desktop' ? (
          <Button
            type="button"
            variant="outline"
            disabled={delivering}
            onClick={() => void deliver(cancelledDeeplink, callbackPort)}
          >
            {delivering ? 'Returning to Founder Hub…' : 'Return to Founder Hub'}
          </Button>
        ) : null}
      </div>
      {deliveryError ? (
        <p
          role="alert"
          className="mt-4 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3.5 py-2.5 text-sm text-amber-200"
        >
          {deliveryError}
        </p>
      ) : null}
    </FounderHubHandoffCard>
  )
}
