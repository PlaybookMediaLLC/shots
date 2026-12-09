'use client'

import type { ReactNode } from 'react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { Check, Copy } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { returnToDesktop } from '@/lib/founder-hub/desktop-scheme'

type FounderHubHandoffCardProps = {
  eyebrow: string
  title?: string
  maxWidthClassName?: string
  children: ReactNode
}

/** Shared dark card shell for Shots Founder Hub handoff, callback, share, and invite pages. */
export function FounderHubHandoffCard({
  eyebrow,
  title,
  maxWidthClassName = 'max-w-lg',
  children,
}: FounderHubHandoffCardProps) {
  return (
    <main className="flex min-h-screen flex-col items-center justify-center bg-[#090909] px-6 py-16 text-white">
      <div
        className={`w-full ${maxWidthClassName} rounded-2xl border border-white/10 bg-[#111113] p-8 shadow-lg`}
      >
        <p className="font-mono text-xs uppercase tracking-[0.12em] text-neutral-400">{eyebrow}</p>
        {title ? (
          <h1 className="mt-3 text-2xl font-semibold tracking-tight text-white">{title}</h1>
        ) : null}
        {children}
      </div>
    </main>
  )
}

type UseDesktopReturnResult = {
  delivering: boolean
  delivered: boolean
  deliveryError: string | null
  copied: boolean
  deliver: (deeplink: string, port?: number) => Promise<void>
  copyLink: (deeplink: string) => Promise<void>
}

/**
 * Shared state machine for delivering a desktop callback (deep link or dev loopback fetch)
 * and copying the fallback URL with concurrency, timer, and unmount guards.
 */
export function useDesktopReturn(errorMessage: string): UseDesktopReturnResult {
  const [delivering, setDelivering] = useState(false)
  const [delivered, setDelivered] = useState(false)
  const [deliveryError, setDeliveryError] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)

  const mountedRef = useRef(true)
  const inFlightRef = useRef(false)
  const copyTimerRef = useRef<number | null>(null)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      inFlightRef.current = false
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current)
        copyTimerRef.current = null
      }
    }
  }, [])

  const deliver = useCallback(
    async (deeplink: string, port?: number) => {
      if (inFlightRef.current) return
      inFlightRef.current = true
      if (mountedRef.current) {
        setDelivering(true)
        setDeliveryError(null)
      }
      try {
        await returnToDesktop(deeplink, port)
        if (mountedRef.current) {
          setDelivered(true)
        }
      } catch {
        if (mountedRef.current) {
          setDeliveryError(errorMessage)
        }
      } finally {
        inFlightRef.current = false
        if (mountedRef.current) {
          setDelivering(false)
        }
      }
    },
    [errorMessage]
  )

  const copyLink = useCallback(async (deeplink: string) => {
    try {
      await navigator.clipboard.writeText(deeplink)
      if (!mountedRef.current) return
      setCopied(true)
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current)
      }
      copyTimerRef.current = window.setTimeout(() => {
        copyTimerRef.current = null
        if (mountedRef.current) {
          setCopied(false)
        }
      }, 2000)
    } catch {
      if (mountedRef.current) {
        setDeliveryError('Unable to copy callback link to clipboard.')
      }
    }
  }, [])

  return { delivering, delivered, deliveryError, copied, deliver, copyLink }
}

type DesktopReturnActionsProps = {
  primaryLabel: string
  deliveredLabel: string
  deliveringLabel: string
  copyLabel?: string
  delivering: boolean
  delivered: boolean
  copied: boolean
  hasLoopbackPort: boolean
  onDeliver: () => void
  onCopy: () => void
}

/** Shared primary desktop-return + copy-URL action bar for handoff and callback pages. */
export function DesktopReturnActions({
  primaryLabel,
  deliveredLabel,
  deliveringLabel,
  copyLabel = 'Copy URL',
  delivering,
  delivered,
  copied,
  hasLoopbackPort,
  onDeliver,
  onCopy,
}: DesktopReturnActionsProps) {
  return (
    <div className="mt-6 flex flex-wrap items-center gap-3">
      <Button
        type="button"
        disabled={delivering || (hasLoopbackPort && delivered)}
        onClick={onDeliver}
      >
        {hasLoopbackPort && delivered
          ? deliveredLabel
          : delivering
            ? deliveringLabel
            : primaryLabel}
      </Button>
      <Button type="button" variant="outline" onClick={onCopy}>
        {copied ? (
          <>
            <Check className="mr-1.5 size-4" aria-hidden="true" />
            Copied
          </>
        ) : (
          <>
            <Copy className="mr-1.5 size-4" aria-hidden="true" />
            {copyLabel}
          </>
        )}
      </Button>
    </div>
  )
}
