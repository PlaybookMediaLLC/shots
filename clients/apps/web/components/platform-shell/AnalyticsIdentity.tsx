'use client'

import { useEffect, useRef } from 'react'
import { identifyUser, isPseudonymousId, trackFunnelEvent } from '@/lib/analytics'
import { CONSENT_CHANGE_EVENT, readConsent } from '@/lib/consent'

const SAFE_PROVIDER_PATTERN = /^[a-z0-9_-]{1,32}$/i

export interface AnalyticsIdentityProps {
  /** Bounded plan tier label (never a billing ID or customer email). */
  plan: 'paid' | 'free'
  /** Bounded workspace role string (e.g. owner, admin, member). */
  role?: string
  /** Opaque internal user identifier — NEVER an email address, name, or token. */
  userId: string
  /** Opaque internal workspace/organization identifier. */
  workspaceId?: string
}

/**
 * Stitches signed-in sessions to pseudonymous opaque user and workspace IDs in
 * PostHog once analytics consent is granted (`readConsent()?.analytics`).
 * Also records OAuth social-connection completion when returning with `?connected=<provider>`.
 */
export function AnalyticsIdentity({
  plan,
  role,
  userId,
  workspaceId,
}: AnalyticsIdentityProps) {
  const identifiedKeyRef = useRef<string | null>(null)
  const oauthTrackedRef = useRef<string | null>(null)

  useEffect(() => {
    if (!isPseudonymousId(userId)) return
    const key = `${userId}:${workspaceId ?? ''}:${role ?? ''}:${plan}`

    const syncIdentity = () => {
      if (!readConsent()?.analytics) {
        identifiedKeyRef.current = null
        return
      }
      if (identifiedKeyRef.current === key) return
      const properties: Record<string, string | number | boolean> = { plan }
      if (workspaceId && isPseudonymousId(workspaceId)) {
        properties.workspace_id = workspaceId
      }
      if (role) {
        properties.role = role
      }
      identifyUser(userId, properties)
      identifiedKeyRef.current = key
    }

    syncIdentity()
    window.addEventListener(CONSENT_CHANGE_EVENT, syncIdentity)
    return () => {
      window.removeEventListener(CONSENT_CHANGE_EVENT, syncIdentity)
    }
  }, [plan, role, userId, workspaceId])

  useEffect(() => {
    const provider = new URLSearchParams(window.location.search).get('connected')?.trim()
    if (!provider || !SAFE_PROVIDER_PATTERN.test(provider)) return
    const key = `${window.location.pathname}:${provider}`
    if (oauthTrackedRef.current === key) return
    oauthTrackedRef.current = key
    trackFunnelEvent('social_account_connect_completed', {
      provider: provider.toLowerCase(),
      surface: 'oauth_return',
    })
  }, [])

  return null
}
