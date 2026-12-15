import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { runInNewContext } from 'node:vm'
import { setImmediate } from 'node:timers/promises'
import { ModuleKind, ScriptTarget, transpileModule } from 'typescript'
import { z } from 'zod'
import {
  containsSensitivePiiValue,
  FORBIDDEN_PII_KEYS,
  isPseudonymousId,
  sanitizeAnalyticsProperties,
  UX_FUNNEL_EVENT_NAMES,
  UX_FUNNEL_EVENT_SCHEMAS,
  uxFunnelEventNameSchema,
  validateFunnelEvent,
} from '@/lib/analytics'
import { POST_MANAGEMENT_USED, scrubEvent, scrubUrl } from '@/lib/analytics-scrub'
import { adsAllowed, CONSENT_CHANGE_EVENT, type Consent } from '@/lib/consent'
import { ONBOARDING_EVENT_PAYLOAD_SCHEMAS, onboardingEventSchema } from '@/lib/onboarding/funnel'

const WEB_ROOT = process.cwd()

test('share, review, invitation and reset secrets never reach analytics', () => {
  assert.equal(
    scrubUrl('https://shots.example/s/abc123/embed?x=1'),
    'https://shots.example/s/[redacted]/embed?x=1'
  )
  assert.equal(
    scrubUrl('/en/review/tok_9?invitationId=inv1&ok=1'),
    '/en/review/[redacted]?invitationId=[redacted]&ok=1'
  )
  assert.equal(scrubUrl('/reset-password?token=secret#top'), '/reset-password?token=[redacted]#top')
  assert.equal(scrubUrl('/sign-in?callbackURL=%2Fs%2Fabc'), '/sign-in?callbackURL=[redacted]')
  assert.equal(
    scrubUrl('/editor?start=new&ask=a+private+brief'),
    '/editor?start=new&ask=[redacted]'
  )
  assert.equal(scrubUrl('/settings/security'), '/settings/security')

  const event = scrubEvent({
    properties: { $current_url: '/s/abc', count: 2 },
    $set: { $referrer: '/review/x' },
  })
  assert.deepEqual(event, {
    properties: { $current_url: '/s/[redacted]', count: 2 },
    $set: { $referrer: '/review/[redacted]' },
  })
})

test('a post-management use event carries its workspace and feature, never filter values', () => {
  const page = 'https://shots.example/publish?set=s1&account=acc1&from=2026-11-04&to=2026-11-04#top'
  assert.deepEqual(
    scrubEvent({
      event: POST_MANAGEMENT_USED,
      properties: { $current_url: page, feature: 'library_filter', workspace_id: 'org_1' },
      $set: { $referrer: '/s/abc?q=Launch%20title' },
    }),
    {
      event: POST_MANAGEMENT_USED,
      properties: {
        $current_url: 'https://shots.example/publish',
        feature: 'library_filter',
        workspace_id: 'org_1',
      },
      $set: { $referrer: '/s/[redacted]' },
    }
  )
  // Other events keep their query; only its secrets go.
  assert.deepEqual(scrubEvent({ event: '$pageview', properties: { $current_url: page } }), {
    event: '$pageview',
    properties: { $current_url: page },
  })
})

test('ads load only after an explicit yes', () => {
  assert.equal(adsAllowed(null), false)
  assert.equal(adsAllowed({ analytics: true, ads: false }), false)
  assert.equal(adsAllowed({ analytics: false, ads: true }), true)
})

function runAnalyticsSource(
  path: string,
  modules: Record<string, unknown>,
  globals: Record<string, unknown>
): void {
  const source = readFileSync(new URL(path, import.meta.url), 'utf8')
  const { outputText } = transpileModule(source, {
    compilerOptions: { module: ModuleKind.CommonJS, target: ScriptTarget.ES2022 },
  })
  runInNewContext(outputText, {
    exports: {},
    process: { env: { NEXT_PUBLIC_POSTHOG_KEY: 'test-key' } },
    console,
    require: (name: string): unknown => {
      assert.ok(name in modules, `Unexpected analytics import: ${name}`)
      return modules[name]
    },
    ...globals,
  })
}

test('withdrawal during analytics loading cancels initialization and queued navigation capture', async () => {
  const calls: string[] = []
  const provider = {
    init: () => calls.push('init'),
    opt_in_capturing: () => calls.push('in'),
    opt_out_capturing: () => calls.push('out'),
    capture: () => calls.push('capture'),
  }
  let resolve: (value: typeof provider) => void = () => {}
  const loaded = new Promise<typeof provider>((done) => {
    resolve = done
  })
  const window = Object.assign(new EventTarget(), { location: { origin: 'https://shots.example' } })
  let consent: Consent = { analytics: false, ads: false }
  let observe: (list: { getEntries: () => object[] }) => void = () => {}
  let downloads = 0
  const bootOrder: string[] = []
  runAnalyticsSource(
    '../instrumentation-client.ts',
    {
      '@/lib/analytics': {
        loadPostHog: () => {
          bootOrder.push('loadPostHog')
          downloads++
          return loaded
        },
      },
      '@/lib/analytics-scrub': { scrubEvent },
      '@/lib/consent': {
        CONSENT_CHANGE_EVENT,
        readConsent: () => {
          bootOrder.push('readConsent')
          return consent
        },
      },
      '@/lib/canvas/navigation-diagnostics': {
        canvasNavigationFailure: () => ({ path: '/canvas' }),
      },
      '@/lib/founder-hub/drive-picker': {
        prepareDrivePickerHandoff: () => bootOrder.push('prepareDrivePickerHandoff'),
      },
      '@/lib/founder-hub/integration-handoff': {
        prepareNangoSessionHandoff: () => bootOrder.push('prepareNangoSessionHandoff'),
      },
    },
    {
      window,
      PerformanceObserver: class {
        static supportedEntryTypes = ['resource']
        constructor(callback: typeof observe) {
          observe = callback
        }
        observe(): void {}
      },
    }
  )
  assert.deepEqual(bootOrder.slice(0, 2), [
    'prepareDrivePickerHandoff',
    'prepareNangoSessionHandoff',
  ])
  const choose = (analytics: boolean) => {
    consent = { analytics, ads: false }
    window.dispatchEvent(new CustomEvent(CONSENT_CHANGE_EVENT, { detail: consent }))
  }
  assert.equal(downloads, 0)
  choose(true)
  observe({ getEntries: () => [{}] })
  choose(false)
  resolve(provider)
  await setImmediate()
  assert.deepEqual(calls.slice(), [])

  choose(true)
  await setImmediate()
  assert.deepEqual(calls.slice(), ['init'])
  choose(false)
  await setImmediate()
  assert.deepEqual(calls.slice(), ['init', 'out'])
  choose(true)
  choose(false)
  await setImmediate()
  assert.equal(calls.includes('in'), false)
  choose(true)
  await setImmediate()
  assert.equal(calls.at(-1), 'in')
  assert.equal(calls.filter((call) => call === 'init').length, 1)
})

test('analytics helpers recheck consent after loading, reject PII, and stitch only pseudonymous IDs', async () => {
  const calls: { args: unknown[]; kind: string }[] = []
  let consent: Consent = { analytics: true, ads: false }
  const provider = {
    capture: (...args: unknown[]) => calls.push({ args, kind: 'capture' }),
    identify: (...args: unknown[]) => calls.push({ args, kind: 'identify' }),
    reset: () => calls.push({ args: [], kind: 'reset' }),
  }
  const exported: Record<string, unknown> = {}
  runAnalyticsSource(
    '../lib/analytics.ts',
    {
      '@/lib/analytics-scrub': { scrubUrl },
      '@/lib/consent': { readConsent: () => consent },
      'posthog-js': { default: provider },
      zod: { z },
    },
    { exports: exported, window: { location: { hostname: 'shots.example' } } }
  )
  const track = exported.trackEvent as (
    name: string,
    data?: Record<string, string | number | boolean>
  ) => void
  const trackFunnel = exported.trackFunnelEvent as (
    name: string,
    payload: Record<string, unknown>
  ) => boolean
  const identify = exported.identifyUser as (
    id: string,
    props?: Record<string, string | number | boolean>
  ) => void
  const reset = exported.resetUser as () => void

  // Withdrawal while PostHog is loading cancels pending capture.
  track('pending')
  consent = { analytics: false, ads: false }
  await setImmediate()
  assert.deepEqual(calls, [])

  // Without consent, track/identify/reset are no-ops.
  track('denied')
  identify('usr_opaque_123', { workspace_id: 'org_opaque_456' })
  reset()
  assert.deepEqual(calls, [])

  // With consent enabled:
  consent = { analytics: true, ads: false }
  track('allowed', {
    email: 'founder@acme.com',
    name: 'Alice Founder',
    safe_key: 'ok',
    secret_leak: 'Bearer super-secret-token',
    token: 'tok_12345',
  })
  assert.equal(calls.length, 1)
  assert.deepEqual(JSON.parse(JSON.stringify(calls[0])), {
    args: ['allowed', { safe_key: 'ok' }],
    kind: 'capture',
  })

  // identifyUser rejects emails, whitespace names, and JWTs, and strips PII properties.
  identify('alice@acme.com', { workspace_id: 'org_1' })
  identify('Alice Founder', { workspace_id: 'org_1' })
  identify('eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc123456789', {
    workspace_id: 'org_1',
  })
  assert.equal(calls.length, 1, 'Non-pseudonymous IDs must never reach PostHog identify')

  identify('usr_opaque_123', {
    email: 'alice@acme.com',
    name: 'Alice',
    plan: 'paid',
    role: 'owner',
    workspace_id: 'org_opaque_456',
  })
  assert.equal(calls.length, 2)
  assert.deepEqual(JSON.parse(JSON.stringify(calls[1])), {
    args: ['usr_opaque_123', { plan: 'paid', role: 'owner', workspace_id: 'org_opaque_456' }],
    kind: 'identify',
  })

  // Typed funnel events validate strictly and drop invalid payloads.
  assert.equal(trackFunnel('onboarding_path_chosen', { mode: 'studio', path: 'audience' }), true)
  assert.equal(
    trackFunnel('onboarding_path_chosen', { email: 'leak@acme.com', path: 'audience' }),
    false,
    'Strict funnel schemas must reject unknown/PII keys'
  )
  assert.equal(calls.length, 3)
  assert.deepEqual(JSON.parse(JSON.stringify(calls[2])), {
    args: ['onboarding_path_chosen', { mode: 'studio', path: 'audience' }],
    kind: 'capture',
  })
})

test('all 21 UX activation funnel events validate strictly with zero PII allowed', () => {
  const expectedEvents = [
    // Onboarding
    'signup_completed',
    'workspace_created',
    'plan_viewed',
    'plan_selected',
    'onboarding_path_chosen',
    'onboarding_campaign_ready',
    'first_value_reached',
    // Editor
    'editor_opened',
    'media_added',
    'first_export_completed',
    'publish_handoff_started',
    'publish_handoff_completed',
    // Publishing
    'social_account_connect_started',
    'social_account_connect_completed',
    'draft_created',
    'post_scheduled_or_published',
    // Guidance friction
    'tour_started',
    'tour_dismissed_at_step',
    'readiness_card_dismissed',
    'command_palette_used',
    'command_palette_zero_results',
  ] as const

  assert.deepEqual([...UX_FUNNEL_EVENT_NAMES].sort(), [...expectedEvents].sort())
  for (const name of expectedEvents) {
    assert.equal(uxFunnelEventNameSchema.safeParse(name).success, true, name)
    assert.ok(name in UX_FUNNEL_EVENT_SCHEMAS, `Missing schema for ${name}`)
  }

  // Verify valid sample payloads across all 4 journeys.
  assert.deepEqual(validateFunnelEvent('signup_completed', { method: 'email' }), {
    method: 'email',
  })
  assert.deepEqual(
    validateFunnelEvent('workspace_created', { custom_slug: false, has_attribution: true }),
    { custom_slug: false, has_attribution: true }
  )
  assert.deepEqual(validateFunnelEvent('plan_viewed', { location: 'onboarding_plan' }), {
    location: 'onboarding_plan',
  })
  assert.deepEqual(
    validateFunnelEvent('plan_selected', {
      interval: 'monthly',
      location: 'onboarding_plan_pro',
      plan: 'pro',
    }),
    { interval: 'monthly', location: 'onboarding_plan_pro', plan: 'pro' }
  )
  assert.deepEqual(
    validateFunnelEvent('onboarding_path_chosen', { mode: 'studio', path: 'skip' }),
    { mode: 'studio', path: 'skip' }
  )
  assert.deepEqual(
    validateFunnelEvent('onboarding_campaign_ready', {
      duration_ms: 420,
      source: 'onboarding_product',
    }),
    { duration_ms: 420, source: 'onboarding_product' }
  )
  assert.deepEqual(validateFunnelEvent('first_value_reached', { milestone: 'export' }), {
    milestone: 'export',
  })
  assert.deepEqual(
    validateFunnelEvent('publish_handoff_started', {
      destination: 'new',
      direct: true,
      kind: 'image',
    }),
    { destination: 'new', direct: true, kind: 'image' }
  )
  assert.deepEqual(
    validateFunnelEvent('post_scheduled_or_published', {
      channel_count: 2,
      inline_confirm: true,
      mode: 'scheduled',
    }),
    { channel_count: 2, inline_confirm: true, mode: 'scheduled' }
  )
  assert.deepEqual(
    validateFunnelEvent('tour_dismissed_at_step', {
      reason: 'skip',
      step_id: 'home',
      step_index: 0,
      total_steps: 4,
      tour_id: 'workspace',
    }),
    { reason: 'skip', step_id: 'home', step_index: 0, total_steps: 4, tour_id: 'workspace' }
  )
  assert.deepEqual(
    validateFunnelEvent('command_palette_zero_results', {
      query_length: 9,
      searches_work: true,
    }),
    { query_length: 9, searches_work: true }
  )

  // Verify PII keys and sensitive values are always rejected or stripped.
  assert.equal(isPseudonymousId('usr_01JABC123456'), true)
  assert.equal(isPseudonymousId('founder@example.com'), false)
  assert.equal(isPseudonymousId('Bearer secret'), false)
  assert.equal(containsSensitivePiiValue('contact dev@example.com'), true)
  assert.equal(containsSensitivePiiValue('sk_live_1234567890abcdef'), true)
  assert.equal(containsSensitivePiiValue('workspace_pro'), false)
  assert.ok(FORBIDDEN_PII_KEYS.has('email'))
  assert.ok(FORBIDDEN_PII_KEYS.has('token'))

  assert.deepEqual(
    sanitizeAnalyticsProperties({
      api_key: 'sk_live_abcdef123456789',
      email: 'alice@example.com',
      full_name: 'Alice Example',
      leaked_in_other_key: 'user@example.com',
      plan: 'pro',
      share_url: 'https://shots.example/s/secretToken123',
    }),
    {
      plan: 'pro',
      share_url: 'https://shots.example/s/[redacted]',
    }
  )

  // Verify onboarding funnel schema parity and active onboarding_campaign_ready emission.
  for (const onboardingEvent of [
    'signup_completed',
    'workspace_created',
    'plan_viewed',
    'plan_selected',
    'onboarding_path_chosen',
    'onboarding_campaign_ready',
    'first_value_reached',
  ]) {
    assert.equal(onboardingEventSchema.safeParse(onboardingEvent).success, true, onboardingEvent)
    assert.ok(onboardingEvent in ONBOARDING_EVENT_PAYLOAD_SCHEMAS, onboardingEvent)
  }

  const onboardingProductSource = readFileSync(
    resolve(WEB_ROOT, 'components/auth/OnboardingProduct.tsx'),
    'utf8'
  )
  assert.match(
    onboardingProductSource,
    /trackOnboarding\('onboarding_campaign_ready'/,
    'OnboardingProduct.tsx must actively emit onboarding_campaign_ready'
  )
})

test('AnalyticsIdentity is mounted in PlatformShell with opaque IDs only (zero email/name props)', () => {
  const shellSource = readFileSync(
    resolve(WEB_ROOT, 'components/platform-shell/PlatformShell.tsx'),
    'utf8'
  )
  assert.match(
    shellSource,
    /<AnalyticsIdentity\b/,
    'PlatformShell.tsx must mount AnalyticsIdentity'
  )
  const tagMatch = shellSource.match(/<AnalyticsIdentity[\s\S]*?\/>/)
  assert.ok(tagMatch, 'Expected self-closing <AnalyticsIdentity ... /> in PlatformShell.tsx')
  assert.ok(
    !tagMatch[0].includes('email') && !tagMatch[0].includes('.name'),
    `PlatformShell.tsx must never pass email or name to AnalyticsIdentity:\n${tagMatch[0]}`
  )

  const identitySource = readFileSync(
    resolve(WEB_ROOT, 'components/platform-shell/AnalyticsIdentity.tsx'),
    'utf8'
  )
  assert.match(identitySource, /readConsent\(\)\?\.analytics/)
  assert.match(identitySource, /CONSENT_CHANGE_EVENT/)
  assert.match(identitySource, /identifyUser\(/)
})
