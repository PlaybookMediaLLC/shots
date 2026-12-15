'use client'

import { useEffect, useRef } from 'react'
import { trackFunnelEvent } from '@/lib/analytics'

/** Emits `plan_viewed` once when a user lands on `/onboarding/plan`. */
export function OnboardingPlanTracker({ location = 'onboarding_plan' }: { location?: string }) {
  const firedRef = useRef(false)

  useEffect(() => {
    if (firedRef.current) return
    firedRef.current = true
    trackFunnelEvent('plan_viewed', { location })
  }, [location])

  return null
}
