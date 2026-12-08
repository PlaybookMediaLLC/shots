'use client'

import { useEffect, useRef } from 'react'
import {
  DesktopReturnActions,
  FounderHubHandoffCard,
  useDesktopReturn,
} from './HandoffCard'

type DesktopCallbackClientProps = {
  eyebrow: string
  title: string
  description: string
  deeplink: string
  callbackPort?: number
  autoDeliver?: boolean
  showActions?: boolean
}

/**
 * Shared client handoff view for `/callback/integration` and `/callback/billing`
 * that delivers a deep link (or loopback dev callback) back to Shots Founder Hub.
 */
export function DesktopCallbackClient({
  eyebrow,
  title,
  description,
  deeplink,
  callbackPort,
  autoDeliver = true,
  showActions = true,
}: DesktopCallbackClientProps) {
  const autoTimerRef = useRef<number | null>(null)
  const { delivering, delivered, deliveryError, copied, deliver, copyLink } = useDesktopReturn(
    'Could not reach Shots Founder Hub. Keep the app open and click the button below or copy the link.'
  )

  useEffect(() => {
    if (autoDeliver && showActions) {
      autoTimerRef.current = window.setTimeout(() => {
        autoTimerRef.current = null
        void deliver(deeplink, callbackPort)
      }, 250)
      return () => {
        if (autoTimerRef.current !== null) {
          window.clearTimeout(autoTimerRef.current)
          autoTimerRef.current = null
        }
      }
    }
    return undefined
  }, [autoDeliver, callbackPort, deeplink, deliver, showActions])

  const handleManualDeliver = () => {
    if (autoTimerRef.current !== null) {
      window.clearTimeout(autoTimerRef.current)
      autoTimerRef.current = null
    }
    void deliver(deeplink, callbackPort)
  }

  return (
    <FounderHubHandoffCard eyebrow={eyebrow} title={title}>
      <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">{description}</p>

      {showActions ? (
        <DesktopReturnActions
          primaryLabel="Open Shots Founder Hub"
          deliveredLabel="Done — return to Founder Hub"
          deliveringLabel="Opening Shots Founder Hub…"
          delivering={delivering}
          delivered={delivered}
          copied={copied}
          hasLoopbackPort={callbackPort !== undefined}
          onDeliver={handleManualDeliver}
          onCopy={() => void copyLink(deeplink)}
        />
      ) : null}

      {deliveryError ? (
        <p
          role="alert"
          className="mt-4 rounded-lg border border-red-500/30 bg-red-500/10 px-3.5 py-2.5 text-sm text-red-200"
        >
          {deliveryError}
        </p>
      ) : null}
    </FounderHubHandoffCard>
  )
}
