import { z } from 'zod'
import {
  sanitizeAnalyticsProperties,
  trackEvent,
  trackFunnelEvent,
  UX_FUNNEL_EVENT_SCHEMAS,
} from '@/lib/analytics'

/**
 * The onboarding funnel (docs/rfcs/034-background-onboarding-agent.md & #819):
 * covers signup, workspace setup, plan selection, workflow path choice,
 * product-brief confirmation, campaign readiness, and first value reached.
 * Readiness requires separate human review; retries do not count as new campaigns.
 */
export const onboardingEventSchema = z.enum([
  'signup_completed',
  'workspace_created',
  'plan_viewed',
  'plan_selected',
  'onboarding_path_chosen',
  'onboarding_product_started',
  'onboarding_profile_confirmed',
  'onboarding_campaign_ready',
  'onboarding_campaign_created',
  'onboarding_campaign_resumed',
  'onboarding_campaign_failed',
  'first_value_reached',
])

/** One of {@link onboardingEventSchema}. */
export type OnboardingEvent = z.infer<typeof onboardingEventSchema>

const LEGACY_ONBOARDING_SCHEMAS = {
  onboarding_product_started: z.strictObject({
    path: z.enum(['url', 'manual']),
  }),
  onboarding_profile_confirmed: z.strictObject({
    extracted: z.boolean(),
  }),
  onboarding_campaign_created: z.strictObject({
    duration_ms: z.number().int().nonnegative().optional(),
  }),
  onboarding_campaign_resumed: z.strictObject({
    duration_ms: z.number().int().nonnegative().optional(),
  }),
  onboarding_campaign_failed: z.strictObject({
    duration_ms: z.number().int().nonnegative().optional(),
  }),
} as const

/** Strict payload validation map for every onboarding funnel event. */
export const ONBOARDING_EVENT_PAYLOAD_SCHEMAS = {
  signup_completed: UX_FUNNEL_EVENT_SCHEMAS.signup_completed,
  workspace_created: UX_FUNNEL_EVENT_SCHEMAS.workspace_created,
  plan_viewed: UX_FUNNEL_EVENT_SCHEMAS.plan_viewed,
  plan_selected: UX_FUNNEL_EVENT_SCHEMAS.plan_selected,
  onboarding_path_chosen: UX_FUNNEL_EVENT_SCHEMAS.onboarding_path_chosen,
  onboarding_campaign_ready: UX_FUNNEL_EVENT_SCHEMAS.onboarding_campaign_ready,
  first_value_reached: UX_FUNNEL_EVENT_SCHEMAS.first_value_reached,
  ...LEGACY_ONBOARDING_SCHEMAS,
} as const

/** Record an onboarding funnel step (Zod-validated, zero-PII, consent-gated). */
export function trackOnboarding(
  event: OnboardingEvent,
  data?: Record<string, string | number | boolean>
): void {
  const schema = ONBOARDING_EVENT_PAYLOAD_SCHEMAS[event]
  const parsed = schema.safeParse(data ?? {})
  if (!parsed.success) return
  if (event in UX_FUNNEL_EVENT_SCHEMAS) {
    trackFunnelEvent(
      event as keyof typeof UX_FUNNEL_EVENT_SCHEMAS,
      parsed.data as never
    )
    return
  }
  trackEvent(
    event,
    sanitizeAnalyticsProperties(
      parsed.data as Record<string, string | number | boolean | undefined>
    )
  )
}
