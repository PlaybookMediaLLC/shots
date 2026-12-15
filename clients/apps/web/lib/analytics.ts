/**
 * Analytics utility — PostHog only
 *
 * PostHog is initialized in instrumentation-client.ts with defaults: '2026-01-30'.
 * Pageviews, clicks, and interactions are captured automatically only after
 * explicit analytics consent (`readConsent()?.analytics === true`).
 */

import type { PostHog } from 'posthog-js'
import { z } from 'zod'
import { scrubUrl } from '@/lib/analytics-scrub'
import { readConsent } from '@/lib/consent'

let posthog: PostHog | null = null

/** Keys that must never leave the browser in analytics payloads. */
export const FORBIDDEN_PII_KEYS: ReadonlySet<string> = new Set([
  'access_token',
  'address',
  'api_key',
  'apikey',
  'authorization',
  'cookie',
  'display_name',
  'e_mail',
  'email',
  'first_name',
  'full_name',
  'fullname',
  'id_token',
  'ip',
  'ip_address',
  'last_name',
  'mail',
  'name',
  'password',
  'phone',
  'phone_number',
  'refresh_token',
  'secret',
  'session_token',
  'ssn',
  'street',
  'token',
  'user_email',
  'user_name',
  'username',
])

const EMAIL_VALUE_PATTERN = /[A-Z0-9._%+-]+@[A-Z0-9.-]+\.[A-Z]{2,}/i
const BEARER_VALUE_PATTERN = /^Bearer\s+\S+/i
const JWT_VALUE_PATTERN = /^eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}$/
const SECRET_PREFIX_PATTERN = /\b(?:sk_live|sk_test|pk_live|ghp|gho|github_pat|xoxb|xoxp)_[A-Za-z0-9_-]{8,}/i

/** True when a string value looks like an email address, bearer token, JWT, or API secret. */
export function containsSensitivePiiValue(value: string): boolean {
  const trimmed = value.trim()
  return (
    EMAIL_VALUE_PATTERN.test(trimmed) ||
    BEARER_VALUE_PATTERN.test(trimmed) ||
    JWT_VALUE_PATTERN.test(trimmed) ||
    SECRET_PREFIX_PATTERN.test(trimmed)
  )
}

/**
 * True when an identifier is an opaque pseudonymous ID (never an email, name
 * with spaces, bearer header, or JWT).
 */
export function isPseudonymousId(value: string): boolean {
  const trimmed = value.trim()
  if (trimmed.length === 0 || trimmed.length > 128) return false
  if (/\s/.test(trimmed) || trimmed.includes('@')) return false
  return !containsSensitivePiiValue(trimmed)
}

export type AnalyticsProperties = Record<string, string | number | boolean>

/**
 * Removes forbidden PII keys and sensitive string values, scrubs capability
 * tokens from URLs, and bounds string length before any payload reaches PostHog.
 */
export function sanitizeAnalyticsProperties(
  properties?: Record<string, string | number | boolean | undefined>
): AnalyticsProperties {
  if (!properties) return {}
  const clean: AnalyticsProperties = {}
  for (const [key, value] of Object.entries(properties)) {
    if (value === undefined) continue
    if (FORBIDDEN_PII_KEYS.has(key.trim().toLowerCase())) continue
    if (typeof value === 'number') {
      if (Number.isFinite(value)) clean[key] = value
      continue
    }
    if (typeof value === 'boolean') {
      clean[key] = value
      continue
    }
    if (containsSensitivePiiValue(value)) continue
    clean[key] = scrubUrl(value).slice(0, 200)
  }
  return clean
}

/**
 * Typed Zod schemas for every UX activation funnel event across the four core
 * journeys (Onboarding, Editor, Publishing, and Guidance Friction).
 */
export const UX_FUNNEL_EVENT_SCHEMAS = {
  // Onboarding funnel
  signup_completed: z.strictObject({
    method: z.enum(['email', 'oauth', 'sso']).default('email'),
  }),
  workspace_created: z.strictObject({
    custom_slug: z.boolean().optional(),
    has_attribution: z.boolean().optional(),
  }),
  plan_viewed: z.strictObject({
    location: z.string().min(1).max(64),
  }),
  plan_selected: z.strictObject({
    interval: z.enum(['monthly', 'annual']),
    location: z.string().min(1).max(64),
    plan: z.string().min(1).max(64),
  }),
  onboarding_path_chosen: z.strictObject({
    mode: z.enum(['studio', 'launches']).optional(),
    path: z.enum(['audience', 'releases', 'skip']),
  }),
  onboarding_campaign_ready: z.strictObject({
    duration_ms: z.number().int().nonnegative().optional(),
    source: z.string().min(1).max(64).optional(),
  }),
  first_value_reached: z.strictObject({
    milestone: z.enum([
      'export',
      'publish_handoff',
      'post_scheduled',
      'post_published',
      'campaign_ready',
    ]),
  }),

  // Editor funnel
  editor_opened: z.strictObject({
    has_project: z.boolean().optional(),
    surface: z.string().min(1).max(64).optional(),
  }),
  media_added: z.strictObject({
    count: z.number().int().positive().optional(),
    source: z.enum(['file', 'paste', 'drop', 'url', 'template']),
    target: z.enum(['main', 'template-media', 'layers']).optional(),
  }),
  first_export_completed: z.strictObject({
    format: z.string().min(1).max(32),
    kind: z.enum(['still', 'video']),
    scale: z.number().positive().optional(),
  }),
  publish_handoff_started: z.strictObject({
    destination: z.enum(['new', 'draft']),
    direct: z.boolean().optional(),
    kind: z.enum(['image', 'slides', 'video', 'gif']),
  }),
  publish_handoff_completed: z.strictObject({
    item_count: z.number().int().positive(),
    kind: z.string().min(1).max(32).optional(),
  }),

  // Publishing funnel
  social_account_connect_started: z.strictObject({
    provider: z.string().min(1).max(32),
    surface: z.enum(['composer', 'settings', 'onboarding']),
  }),
  social_account_connect_completed: z.strictObject({
    provider: z.string().min(1).max(32),
    surface: z.enum(['oauth_completion', 'bluesky_form', 'oauth_return']),
  }),
  draft_created: z.strictObject({
    source: z.enum(['editor_publish', 'composer', 'new_menu', 'import']),
  }),
  post_scheduled_or_published: z.strictObject({
    channel_count: z.number().int().positive(),
    inline_confirm: z.boolean().optional(),
    mode: z.enum(['scheduled', 'queued', 'published_now']),
  }),

  // Guidance friction
  tour_started: z.strictObject({
    tour_id: z.string().min(1).max(64),
    trigger: z.enum(['manual', 'auto', 'next_tour']),
  }),
  tour_dismissed_at_step: z.strictObject({
    reason: z.enum(['skip', 'escape', 'outside']),
    step_id: z.string().min(1).max(64),
    step_index: z.number().int().nonnegative(),
    total_steps: z.number().int().positive(),
    tour_id: z.string().min(1).max(64),
  }),
  readiness_card_dismissed: z.strictObject({
    completed_steps: z.number().int().nonnegative(),
    total_steps: z.number().int().positive(),
  }),
  command_palette_used: z.strictObject({
    result_kind: z.enum(['open', 'context', 'command', 'destination', 'page', 'work']).optional(),
    trigger: z.enum(['shortcut', 'button']),
  }),
  command_palette_zero_results: z.strictObject({
    query_length: z.number().int().positive(),
    searches_work: z.boolean(),
  }),
} as const

export type UxFunnelEventName = keyof typeof UX_FUNNEL_EVENT_SCHEMAS

export type UxFunnelPayload<K extends UxFunnelEventName> = z.input<
  (typeof UX_FUNNEL_EVENT_SCHEMAS)[K]
>

export const UX_FUNNEL_EVENT_NAMES = Object.keys(
  UX_FUNNEL_EVENT_SCHEMAS
) as readonly UxFunnelEventName[]

export const uxFunnelEventNameSchema = z.enum(
  UX_FUNNEL_EVENT_NAMES as [UxFunnelEventName, ...UxFunnelEventName[]]
)

/** Validate and sanitize a UX activation funnel payload against its strict Zod schema. */
export function validateFunnelEvent<K extends UxFunnelEventName>(
  eventName: K,
  payload: UxFunnelPayload<K>
): AnalyticsProperties | null {
  const schema = UX_FUNNEL_EVENT_SCHEMAS[eventName]
  const parsed = schema.safeParse(payload)
  if (!parsed.success) return null
  return sanitizeAnalyticsProperties(
    parsed.data as Record<string, string | number | boolean | undefined>
  )
}

/**
 * PostHog, downloaded only once a visitor accepts analytics
 * (instrumentation-client.ts), so it stays out of every page's bundle.
 */
export async function loadPostHog(): Promise<PostHog> {
  posthog ??= (await import('posthog-js')).default
  return posthog
}

/**
 * Use PostHog now, or once it has loaded for a visitor who accepted analytics.
 * Without consent or a key it does nothing, as an uninitialized PostHog would.
 */
function withPostHog(apply: (instance: PostHog) => void, failure: string): void {
  const run = (instance: PostHog) => {
    if (!readConsent()?.analytics) return
    try {
      apply(instance)
    } catch (error) {
      console.warn(failure, error)
    }
  }
  if (posthog) return run(posthog)
  if (!process.env.NEXT_PUBLIC_POSTHOG_KEY || !readConsent()?.analytics) return
  loadPostHog().then(run, (error: unknown) => console.warn(failure, error))
}

// =============================================================================
// Core Tracking Functions
// =============================================================================

/**
 * Check if analytics should be enabled
 */
function shouldTrack(): boolean {
  if (typeof window === 'undefined') return false

  const hostname = window.location.hostname
  if (hostname === 'localhost' || hostname === '127.0.0.1' || hostname === '0.0.0.0') {
    return false
  }

  return true
}

/**
 * Safely track a custom event with PostHog (sanitized and strictly consent-gated).
 */
export function trackEvent(eventName: string, eventData?: AnalyticsProperties): void {
  if (!shouldTrack()) {
    return
  }

  const sanitized = eventData ? sanitizeAnalyticsProperties(eventData) : undefined
  withPostHog((instance) => instance.capture(eventName, sanitized), '[PostHog] Failed:')
}

/**
 * Validate against {@link UX_FUNNEL_EVENT_SCHEMAS} and emit a privacy-safe UX
 * activation funnel event. Invalid or PII-bearing payloads are dropped.
 */
export function trackFunnelEvent<K extends UxFunnelEventName>(
  eventName: K,
  payload: UxFunnelPayload<K>
): boolean {
  const validated = validateFunnelEvent(eventName, payload)
  if (!validated) return false
  trackEvent(eventName, validated)
  return true
}

const FIRST_EXPORT_KEY = 'shots:funnel:first-export-tracked'
const FIRST_VALUE_KEY = 'shots:funnel:first-value-tracked'

function claimOnce(storageKey: string): boolean {
  if (typeof window === 'undefined') return false
  try {
    if (window.localStorage.getItem(storageKey) === '1') return false
    window.localStorage.setItem(storageKey, '1')
    return true
  } catch {
    return true
  }
}

/** Emit `first_value_reached` once per browser profile. */
export function trackFirstValueReached(
  milestone: UxFunnelPayload<'first_value_reached'>['milestone']
): void {
  if (!claimOnce(FIRST_VALUE_KEY)) return
  trackFunnelEvent('first_value_reached', { milestone })
}

/** Emit `first_export_completed` (and `first_value_reached`) on the first export. */
export function trackFirstExportCompleted(
  payload: UxFunnelPayload<'first_export_completed'>
): void {
  if (claimOnce(FIRST_EXPORT_KEY)) {
    trackFunnelEvent('first_export_completed', payload)
  }
  trackFirstValueReached('export')
}

/**
 * Identify a signed-in user with an opaque pseudonymous ID only. Rejects
 * emails, tokens, and PII properties, and stays strictly gated by analytics consent.
 */
export function identifyUser(userId: string, properties?: AnalyticsProperties): void {
  if (!shouldTrack()) return
  const opaqueId = userId.trim()
  if (!isPseudonymousId(opaqueId)) return
  const sanitized = sanitizeAnalyticsProperties(properties)
  withPostHog(
    (instance) => instance.identify(opaqueId, sanitized),
    '[PostHog] Identify failed:'
  )
}

/**
 * Reset user identity (call on logout)
 */
export function resetUser(): void {
  withPostHog((instance) => instance.reset(), '[PostHog] Reset failed:')
}

// =============================================================================
// Image Upload
// =============================================================================

export function trackImageUpload(source: 'file' | 'paste' | 'drop' | 'url', fileSize?: number): void {
  trackEvent('image_upload', {
    source,
    file_size_kb: fileSize ? Math.round(fileSize / 1024) : 0,
  })
}

// =============================================================================
// Export Events
// =============================================================================

export function trackExportStart(format: string, quality: string, scale: number): void {
  trackEvent('export_start', { format, quality, scale })
}

export function trackExportComplete(
  format: string,
  quality: string,
  scale: number,
  fileSizeKb: number,
  durationMs: number
): void {
  trackEvent('export_complete', {
    format,
    quality,
    scale,
    file_size_kb: fileSizeKb,
    duration_ms: durationMs,
  })
}

export function trackExportError(format: string, error: string): void {
  trackEvent('export_error', { format, error: error.substring(0, 100) })
}

export function trackCopyToClipboard(success: boolean): void {
  trackEvent('copy_to_clipboard', { success })
}

// =============================================================================
// Feature Usage — high-level actions that help understand what people use
// =============================================================================

export function trackBackgroundChange(
  type: 'gradient' | 'solid' | 'image' | 'transparent',
  value?: string
): void {
  trackEvent('background_change', { type, value: value?.substring(0, 50) || '' })
}

export function trackEffectApply(
  effectType: 'shadow' | 'border' | 'radius' | 'blur' | 'noise' | 'filter' | '3d_transform',
  value?: string | number
): void {
  trackEvent('effect_apply', {
    effect_type: effectType,
    value: String(value || '').substring(0, 50),
  })
}

export function trackFrameApply(frameType: string): void {
  trackEvent('frame_apply', { frame_type: frameType })
}

export function trackPresetApply(presetId: string, presetName: string): void {
  trackEvent('preset_apply', { preset_id: presetId, preset_name: presetName.substring(0, 50) })
}

export function trackOverlayAdd(overlayType: 'text' | 'image' | 'sticker'): void {
  trackEvent('overlay_add', { overlay_type: overlayType })
}

export function trackAspectRatioChange(ratio: string): void {
  trackEvent('aspect_ratio_change', { ratio })
}

export function trackAnimationClipAdd(
  presetId: string,
  presetName: string,
  duration: number
): void {
  trackEvent('animation_clip_add', {
    preset_id: presetId,
    preset_name: presetName.substring(0, 50),
    duration_ms: duration,
  })
}

// =============================================================================
// Session & Navigation
// =============================================================================

export function trackSessionStart(): void {
  trackEvent('session_start', {
    referrer:
      typeof document !== 'undefined' ? (document.referrer || 'direct').substring(0, 100) : 'unknown',
  })
}

export function trackEditorOpen(): void {
  trackEvent('editor_open', {})
}

export function trackCTAClick(location: string, label: string): void {
  trackEvent('cta_click', { location, label: label.substring(0, 50) })
}

// =============================================================================
// Errors
// =============================================================================

export function trackError(errorType: string, message: string): void {
  trackEvent('error', { error_type: errorType, message: message.substring(0, 200) })
}
