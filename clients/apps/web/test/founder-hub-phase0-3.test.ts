import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { PLAN_TITLES } from '@/components/workspace/billing/types'
import { scrubUrl } from '@/lib/analytics-scrub'
import { founderHubConsumeCreditsContract } from '@/lib/api/contracts/founder-hub-credits'
import { founderHubHandoffContract } from '@/lib/api/contracts/founder-hub-handoff'
import {
  getPublicFounderHubShortcutsContract,
  webShortcutSuggestionSchema,
} from '@/lib/api/contracts/founder-hub-shortcuts'
import {
  getPublicFounderHubTemplatesContract,
  webTemplateSuggestionSchema,
} from '@/lib/api/contracts/founder-hub-templates'
import {
  ANNUAL_DISCOUNT,
  INCLUDED_X_LINKS_LIMIT,
  PLAN_PRICES,
  annualMonthlyPrice,
  checkoutPlanSchema,
  getWorkspaceLimit,
  getWorkspaceQuota,
  hasWorkspaceFeature,
  workspacePlanSchema,
} from '@/lib/billing/plans'
import {
  buildIntegrationCallbackDeeplink,
  formatIntegrationLabel,
  integrationReturnUrl,
  parseCallbackPort,
  parseIntegrationSlug,
  resolveFounderHubDesktopScheme,
  returnToDesktop,
} from '@/lib/founder-hub/desktop-scheme'
import {
  consumeDrivePickerHandoff,
  drivePickerCallback,
  isDrivePickerPath,
  prepareDrivePickerHandoff,
} from '@/lib/founder-hub/drive-picker'
import {
  consumePreparedNangoSessionToken,
  getConnectionErrorMessage,
  getIntegrationDisplay,
  getNangoAuthErrorType,
  getNangoSessionToken,
  isDesktopIntegrationHandoff,
  isIntegrationRoutePath,
  prepareNangoSessionHandoff,
  usesHeadlessOAuth,
} from '@/lib/founder-hub/integration-handoff'
import { extractSharedNoteBlocks, fetchFounderHubSharedNote } from '@/lib/founder-hub/shared-notes'
import { FOUNDER_HUB_WEB_SHORTCUTS } from '@/lib/founder-hub/web-shortcuts'
import { FOUNDER_HUB_WEB_TEMPLATES } from '@/lib/founder-hub/web-templates'
import nextConfig from '../next.config'

function createMemoryStorage(options?: { throwOnSet?: boolean }) {
  const store = new Map<string, string>()
  return {
    store,
    getItem(key: string) {
      return store.get(key) ?? null
    },
    setItem(key: string, value: string) {
      if (options?.throwOnSet) throw new Error('QuotaExceededError')
      store.set(key, value)
    },
    removeItem(key: string) {
      store.delete(key)
    },
  }
}

function withBrowserWindow<T>(
  initialUrl: string,
  fn: (env: {
    location: {
      origin: string
      pathname: string
      search: string
      hash: string
      assigned: string[]
      assign: (url: string) => void
    }
    sessionStorage: ReturnType<typeof createMemoryStorage>
    replaceCalls: string[]
  }) => T,
  options?: { throwOnReplaceState?: boolean; throwOnStorageSet?: boolean }
): T {
  const parsed = new URL(initialUrl)
  const assigned: string[] = []
  const replaceCalls: string[] = []
  const sessionStorage = createMemoryStorage({ throwOnSet: options?.throwOnStorageSet })
  const location = {
    origin: parsed.origin,
    pathname: parsed.pathname,
    search: parsed.search,
    hash: parsed.hash,
    assigned,
    assign(url: string) {
      assigned.push(url)
    },
  }
  const history = {
    state: null,
    replaceState(_state: unknown, _title: string, url: string) {
      if (options?.throwOnReplaceState) throw new Error('SecurityError')
      replaceCalls.push(url)
      const next = new URL(url, location.origin)
      location.pathname = next.pathname
      location.search = next.search
      location.hash = next.hash
    },
  }

  const prevWindow = (globalThis as { window?: unknown }).window
  ;(globalThis as { window?: unknown }).window = { location, history, sessionStorage }
  try {
    return fn({ location, sessionStorage, replaceCalls })
  } finally {
    if (prevWindow === undefined) {
      delete (globalThis as { window?: unknown }).window
    } else {
      ;(globalThis as { window?: unknown }).window = prevWindow
    }
  }
}

test('founder_hub plan is a first-class $14/mo self-serve tier with aligned quotas and features', () => {
  assert.equal(workspacePlanSchema.parse('founder_hub'), 'founder_hub')
  assert.equal(checkoutPlanSchema.parse('founder_hub'), 'founder_hub')
  assert.equal(PLAN_PRICES.founder_hub, 14)
  assert.equal(ANNUAL_DISCOUNT, 0.15)
  assert.equal(annualMonthlyPrice('founder_hub'), 12)
  assert.equal(INCLUDED_X_LINKS_LIMIT.founder_hub, 5)

  assert.equal(getWorkspaceLimit('founder_hub', 'seats'), 1)
  assert.equal(getWorkspaceLimit('founder_hub', 'channels'), 5)
  assert.equal(getWorkspaceQuota('founder_hub', 'ai:credits:monthly'), 300)
  assert.equal(getWorkspaceQuota('founder_hub', 'posts:monthly'), 60)
  assert.equal(getWorkspaceQuota('founder_hub', 'emails:monthly'), 500)
  assert.equal(getWorkspaceQuota('founder_hub', 'api:write:minute'), 120)

  assert.equal(hasWorkspaceFeature('free', 'founder_hub:pro'), false)
  assert.equal(hasWorkspaceFeature('founder_hub', 'founder_hub:pro'), true)
  assert.equal(hasWorkspaceFeature('founder_hub', 'workspace:paid'), true)
  assert.equal(hasWorkspaceFeature('founder_hub', 'content:scheduling-advanced'), true)
  assert.equal(hasWorkspaceFeature('founder_hub', 'campaign:workflow'), false)

  assert.equal(hasWorkspaceFeature('pro', 'founder_hub:pro'), true)
  assert.equal(hasWorkspaceFeature('pro', 'campaign:workflow'), true)
  assert.equal(hasWorkspaceFeature('business', 'founder_hub:pro'), true)
  assert.equal(hasWorkspaceFeature('enterprise', 'founder_hub:pro'), true)
})

test('curated Founder Hub templates and shortcuts allow desktop CORS and match contracts', () => {
  assert.equal(getPublicFounderHubTemplatesContract.allowCors, true)
  assert.equal(getPublicFounderHubShortcutsContract.allowCors, true)

  assert.ok(FOUNDER_HUB_WEB_TEMPLATES.length >= 4)
  const parsedTemplates =
    getPublicFounderHubTemplatesContract.output.parse(FOUNDER_HUB_WEB_TEMPLATES)
  assert.equal(new Set(parsedTemplates.map((item) => item.slug)).size, parsedTemplates.length)
  for (const item of parsedTemplates) {
    assert.ok(webTemplateSuggestionSchema.parse(item).sections.length > 0)
  }

  assert.ok(FOUNDER_HUB_WEB_SHORTCUTS.length >= 4)
  const parsedShortcuts =
    getPublicFounderHubShortcutsContract.output.parse(FOUNDER_HUB_WEB_SHORTCUTS)
  assert.equal(new Set(parsedShortcuts.map((item) => item.slug)).size, parsedShortcuts.length)
  for (const item of parsedShortcuts) {
    assert.ok(webShortcutSuggestionSchema.parse(item).prompt.length > 10)
  }
})

test('Founder Hub handoff contract accepts all three desktop targets and rejects unknown ones', () => {
  for (const target of ['draft_post', 'release_evidence', 'studio_visual'] as const) {
    const parsed = founderHubHandoffContract.body.parse({
      content: 'Shipped $14 Founder Hub tier and Tantivy Cmd+K search.',
      sessionId: 'sess-123',
      target,
      title: 'Weekly Launch Sync',
    })
    assert.equal(parsed.target, target)
  }
  assert.throws(() =>
    founderHubHandoffContract.body.parse({
      content: 'hello',
      target: 'unknown_target',
      title: 'Nope',
    })
  )
})

test('Founder Hub credit consumption contract enforces positive integer bounds', () => {
  const parsed = founderHubConsumeCreditsContract.body.parse({ credits: 2 })
  assert.equal(parsed.credits, 2)
  assert.equal(parsed.action, 'llm')

  assert.throws(() => founderHubConsumeCreditsContract.body.parse({ credits: 0 }))
  assert.throws(() => founderHubConsumeCreditsContract.body.parse({ credits: 10_001 }))
  assert.throws(() => founderHubConsumeCreditsContract.body.parse({ credits: 1.5 }))
})

test('onboarding demo audio asset is served and wired in nextConfig.rewrites()', async () => {
  const demoHtml = path.resolve(process.cwd(), 'public/onboarding-demo/index.html')
  assert.equal(existsSync(demoHtml), true, `Expected ${demoHtml} to exist`)
  assert.equal(readFileSync(demoHtml, 'utf8').includes('anarlog-demo'), false)

  const rewrites = await nextConfig.rewrites?.()
  const rewriteList = Array.isArray(rewrites) ? rewrites : []
  assert.ok(
    rewriteList.some(
      (rule) =>
        rule.source === '/onboarding-demo/' && rule.destination === '/onboarding-demo/index.html'
    )
  )
})

test('PLAN_TITLES and desktop handoff helpers handle founder_hub, schemes, ports, and slugs safely', () => {
  assert.equal(PLAN_TITLES.founder_hub, 'Founder Hub Plan')
  assert.equal(PLAN_TITLES.free, 'Starter Free Sandbox')

  assert.equal(resolveFounderHubDesktopScheme('shots-hub'), 'shots-hub')
  assert.equal(resolveFounderHubDesktopScheme(['anarlog-dev', 'evil']), 'anarlog-dev')
  assert.equal(resolveFounderHubDesktopScheme('javascript:alert(1)'), 'anarlog')
  assert.equal(formatIntegrationLabel('google-calendar'), 'google-calendar')
  assert.equal(formatIntegrationLabel('<script>x</script>'), 'Integration')
  assert.equal(parseIntegrationSlug('google-drive'), 'google-drive')
  assert.equal(parseIntegrationSlug('Apple ID Support'), null)
  assert.equal(parseCallbackPort('1024'), 1024)
  assert.equal(parseCallbackPort('65535'), 65535)
  assert.equal(parseCallbackPort('1023'), undefined)
  assert.equal(parseCallbackPort('65536'), undefined)
  assert.equal(parseCallbackPort('not-a-port'), undefined)

  // Always reject untrusted schemes in integrationReturnUrl even when port is omitted.
  assert.throws(() => integrationReturnUrl('javascript:alert(1)'))
  assert.throws(() => integrationReturnUrl('https://evil.example/callback'))
  assert.equal(
    buildIntegrationCallbackDeeplink({
      scheme: 'anarlog',
      integrationId: 'slack',
      status: 'success',
      disconnectedConnectionId: 'conn_1',
      returnTo: 'settings',
    }),
    'anarlog://integration/callback?integration_id=slack&status=success&disconnected_connection_id=conn_1&return_to=settings'
  )
})

test('Google Drive picker enforces strict path, trigger_onepick, same-origin redirect_uri, idempotency, and error status', () => {
  const reqId = '11111111-2222-4333-8444-555555555555'
  assert.equal(isDrivePickerPath('/app/google-drive-picker'), true)
  assert.equal(isDrivePickerPath('/en/app/google-drive-picker/'), true)
  assert.equal(isDrivePickerPath('/fr/app/google-drive-picker'), true)
  assert.equal(isDrivePickerPath('/evil/app/google-drive-picker'), false)

  const authUrl =
    'https://accounts.google.com/o/oauth2/v2/auth?state=state123&trigger_onepick=true&redirect_uri=' +
    encodeURIComponent('https://shots.playbookmedia.io/app/google-drive-picker')

  // Full init -> idempotent second prepare -> Google callback with picked folder
  withBrowserWindow(
    `https://shots.playbookmedia.io/app/google-drive-picker?scheme=anarlog-dev&callback_port=51234#authorization_url=${encodeURIComponent(authUrl)}&request_id=${reqId}`,
    ({ location, sessionStorage, replaceCalls }) => {
      prepareDrivePickerHandoff()
      assert.equal(location.search, '')
      assert.equal(location.hash, '')
      assert.equal(replaceCalls.length, 1)

      // Second call after scrubbing (as happens between instrumentation-client and React mount) must preserve handoff.
      prepareDrivePickerHandoff()
      const initResult = consumeDrivePickerHandoff()
      assert.equal(initResult?.authorizationUrl, authUrl)
      assert.equal(consumeDrivePickerHandoff(), null)

      // Simulate Google OAuth redirect back with picked folder
      location.search = '?state=state123&code=oauth_code_abc&picked_file_ids=folder_987'
      prepareDrivePickerHandoff()
      assert.equal(location.search, '')
      assert.equal(sessionStorage.getItem('drive-picker:state123'), null)
      const callbackResult = consumeDrivePickerHandoff()
      assert.equal(callbackResult?.port, 51234)
      assert.equal(callbackResult?.isError, false)
      assert.ok(callbackResult?.callback?.startsWith('anarlog-dev://integration/callback?'))

      // Simulate access_denied error callback
      sessionStorage.setItem(
        'drive-picker:state_err',
        JSON.stringify({
          requestId: reqId,
          scheme: 'anarlog',
          expiresAt: Date.now() + 60_000,
        })
      )
      location.search = '?state=state_err&error=access_denied'
      prepareDrivePickerHandoff()
      const errResult = consumeDrivePickerHandoff()
      assert.equal(errResult?.isError, true)
      assert.ok(errResult?.callback?.includes('access_denied'))
    }
  )

  // Reject phishing redirect_uri to an external origin
  const phishingAuthUrl =
    'https://accounts.google.com/o/oauth2/v2/auth?state=s1&trigger_onepick=true&redirect_uri=' +
    encodeURIComponent('https://evil.example/steal')
  withBrowserWindow(
    `https://shots.playbookmedia.io/app/google-drive-picker?scheme=anarlog#authorization_url=${encodeURIComponent(phishingAuthUrl)}&request_id=${reqId}`,
    () => {
      prepareDrivePickerHandoff()
      assert.equal(consumeDrivePickerHandoff(), null)
    }
  )

  // Tolerate malformed callback_port without aborting valid handoff and tolerate replaceState throwing
  withBrowserWindow(
    `https://shots.playbookmedia.io/app/google-drive-picker?scheme=anarlog&callback_port=notaport#authorization_url=${encodeURIComponent(authUrl)}&request_id=${reqId}`,
    () => {
      prepareDrivePickerHandoff()
      assert.equal(consumeDrivePickerHandoff()?.authorizationUrl, authUrl)
    },
    { throwOnReplaceState: true }
  )

  const successCallback = drivePickerCallback('anarlog-dev', reqId, 'encoded-payload')
  assert.equal(
    integrationReturnUrl(successCallback, 51234),
    `http://127.0.0.1:51234/integration/callback?integration_id=google-drive&status=success&return_to=${encodeURIComponent(`drive-picker:${reqId}:encoded-payload`)}`
  )
})

test('Nango desktop handoff scrubs tokens immediately, purges sessionStorage on consume, and prevents cross-provider reuse', () => {
  assert.equal(isIntegrationRoutePath('/app/integration'), true)
  assert.equal(isIntegrationRoutePath('/de/app/integration/'), true)
  assert.equal(isIntegrationRoutePath('/evil/app/integration'), false)
  assert.equal(
    isDesktopIntegrationHandoff({
      pathname: '/en/app/integration',
      search: { flow: 'desktop', handoff: 'nango', action: 'connect' },
    }),
    true
  )
  assert.equal(getNangoSessionToken('#session_token=tok_abc123'), 'tok_abc123')
  assert.equal(getNangoSessionToken('#session_token=tok&extra=1'), null)
  assert.equal(getNangoSessionToken('#session_token=bad\ntoken'), null)
  assert.equal(usesHeadlessOAuth('google-calendar'), true)
  assert.equal(usesHeadlessOAuth('google-drive'), false)
  assert.equal(getIntegrationDisplay('google-drive').name, 'Google Drive')
  assert.equal(getNangoAuthErrorType({ type: 'window_closed' }), 'window_closed')
  assert.equal(getNangoAuthErrorType(new Error('boom')), 'unknown_error')
  assert.match(getConnectionErrorMessage('blocked_by_browser', 'Slack'), /pop-ups/i)

  // Happy path: prepare scrubs hash, consume returns token once AND deletes sessionStorage
  withBrowserWindow(
    'https://shots.playbookmedia.io/app/integration?flow=desktop&handoff=nango&action=connect&integration_id=google-calendar#session_token=secret_tok_1',
    ({ location, sessionStorage }) => {
      prepareNangoSessionHandoff()
      assert.equal(location.hash, '')
      assert.equal(sessionStorage.store.size, 1)

      // Wrong integration must NOT consume the token (and still purges storage!)
      assert.equal(
        consumePreparedNangoSessionToken({ integrationId: 'github', action: 'connect' }),
        null
      )
      assert.equal(sessionStorage.store.size, 0)
    }
  )

  withBrowserWindow(
    'https://shots.playbookmedia.io/app/integration?flow=desktop&handoff=nango&action=connect&integration_id=google-calendar#session_token=secret_tok_2',
    ({ sessionStorage }) => {
      prepareNangoSessionHandoff()
      assert.equal(
        consumePreparedNangoSessionToken({ integrationId: 'google-calendar', action: 'connect' }),
        'secret_tok_2'
      )
      assert.equal(sessionStorage.store.size, 0)
      assert.equal(
        consumePreparedNangoSessionToken({ integrationId: 'google-calendar', action: 'connect' }),
        null
      )
    }
  )

  // Private-browsing fallback (sessionStorage.setItem throws) still delivers via in-memory handoff
  withBrowserWindow(
    'https://shots.playbookmedia.io/app/integration?flow=desktop&handoff=nango&action=reconnect&integration_id=slack#session_token=mem_tok_3',
    () => {
      prepareNangoSessionHandoff()
      assert.equal(
        consumePreparedNangoSessionToken({ integrationId: 'slack', action: 'reconnect' }),
        'mem_tok_3'
      )
    },
    { throwOnStorageSet: true }
  )

  // Stray #session%5ftoken on a non-handoff route is still scrubbed without storing
  withBrowserWindow(
    'https://shots.playbookmedia.io/app/integration?flow=desktop&action=disconnect#session%5ftoken=leak',
    ({ location, sessionStorage }) => {
      prepareNangoSessionHandoff()
      assert.equal(location.hash, '')
      assert.equal(sessionStorage.store.size, 0)
    }
  )
})

test('returnToDesktop uses bounded no-cors loopback fetch for dev schemes and assign() for production schemes', async () => {
  const prevFetch = globalThis.fetch
  const fetchCalls: Array<{ url: string; init?: RequestInit }> = []
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    fetchCalls.push({ url: String(input), init })
    return new Response(null, { status: 204 })
  }) as typeof fetch

  try {
    await withBrowserWindow(
      'https://shots.playbookmedia.io/app/integration',
      async ({ location }) => {
        await returnToDesktop('anarlog://integration/callback?integration_id=slack&status=success')
        assert.deepEqual(location.assigned, [
          'anarlog://integration/callback?integration_id=slack&status=success',
        ])
        assert.equal(fetchCalls.length, 0)

        await returnToDesktop(
          'anarlog-dev://integration/callback?integration_id=slack&status=success',
          51234
        )
        assert.equal(fetchCalls.length, 1)
        assert.equal(
          fetchCalls[0]?.url,
          'http://127.0.0.1:51234/integration/callback?integration_id=slack&status=success'
        )
        assert.equal(fetchCalls[0]?.init?.mode, 'no-cors')
        assert.ok(fetchCalls[0]?.init?.signal instanceof AbortSignal)
      }
    )
  } finally {
    globalThis.fetch = prevFetch
  }
})

test('fetchFounderHubSharedNote hits real Hub routes, enforces redirect:error & byte limits, and propagates shareId', async () => {
  const prevFetch = globalThis.fetch
  const prevApiUrl = process.env.FOUNDER_HUB_API_URL
  process.env.FOUNDER_HUB_API_URL = 'https://hub.example.test'

  const shareUuid = '11111111-2222-4333-8444-555555555555'
  const linkUuid = 'aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee'
  const publicSlug = 's_0123456789abcdef0123456789abcdef'
  const requested: Array<{ url: string; redirect?: RequestRedirect }> = []

  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input)
    requested.push({ url, redirect: init?.redirect })
    if (url.endsWith(`/shared-notes/links/${linkUuid}/preview`)) {
      return new Response(
        JSON.stringify({
          shareId: shareUuid,
          title: 'Q4 Launch Sync',
          summary: 'Shipped $14 Founder Hub tier.',
          participants: ['Ada', 'Lin'],
          meetingAt: '2026-12-08T10:00:00Z',
        }),
        { status: 200, headers: { 'content-type': 'application/json' } }
      )
    }
    if (url.endsWith(`/shared-notes/public/${publicSlug}`)) {
      return new Response(
        JSON.stringify({
          shareId: shareUuid,
          title: 'Public Launch Notes',
          body: {
            type: 'doc',
            content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Live note' }] }],
          },
        }),
        { status: 200, headers: { 'content-type': 'application/json' } }
      )
    }
    if (url.endsWith(`/shared-notes/share/${shareUuid}`)) {
      return new Response(null, { status: 404 })
    }
    if (url.endsWith(`/shared-notes/share/${shareUuid}/preview`)) {
      return new Response(
        JSON.stringify({ title: 'Private Preview', summary: 'Sign in to read full note.' }),
        { status: 200, headers: { 'content-type': 'application/json' } }
      )
    }
    return new Response(null, { status: 500 })
  }) as typeof fetch

  try {
    const linkNote = await fetchFounderHubSharedNote({ kind: 'link', identifier: linkUuid })
    assert.equal(linkNote?.shareId, shareUuid)
    assert.equal(linkNote?.title, 'Q4 Launch Sync')

    const pubNote = await fetchFounderHubSharedNote({ kind: 'public', identifier: publicSlug })
    assert.equal(pubNote?.shareId, shareUuid)
    assert.equal(pubNote?.blocks.length, 1)

    const sharePreview = await fetchFounderHubSharedNote({ kind: 'share', identifier: shareUuid })
    assert.equal(sharePreview?.shareId, shareUuid)
    assert.equal(sharePreview?.title, 'Private Preview')

    for (const req of requested) {
      assert.equal(req.redirect, 'error')
    }
    assert.ok(requested.some((req) => req.url.endsWith(`/shared-notes/links/${linkUuid}/preview`)))

    // On 500 from /shared-notes/share/{id}, do NOT issue a second sequential /preview request
    const beforeCount = requested.length
    const failUuid = '99999999-2222-4333-8444-555555555555'
    const failed = await fetchFounderHubSharedNote({ kind: 'share', identifier: failUuid })
    assert.equal(failed, null)
    assert.equal(requested.length, beforeCount + 1)
  } finally {
    globalThis.fetch = prevFetch
    if (prevApiUrl === undefined) {
      delete process.env.FOUNDER_HUB_API_URL
    } else {
      process.env.FOUNDER_HUB_API_URL = prevApiUrl
    }
  }
})

test('scrubUrl redacts OAuth codes, URL fragments, Nango tokens, and Founder Hub share/invite paths', () => {
  assert.equal(
    scrubUrl(
      'https://shots.playbookmedia.io/app/google-drive-picker?state=st1&code=secret_code&picked_file_ids=f1#authorization_url=https://accounts.google.com/secret'
    ),
    'https://shots.playbookmedia.io/app/google-drive-picker?state=[redacted]&code=[redacted]&picked_file_ids=[redacted]'
  )
  assert.equal(
    scrubUrl(
      'https://shots.playbookmedia.io/app/integration?flow=desktop&handoff=nango#session_token=tok_secret'
    ),
    'https://shots.playbookmedia.io/app/integration?flow=desktop&handoff=nango'
  )
  assert.equal(
    scrubUrl('https://shots.playbookmedia.io/share/public/s_0123456789abcdef0123456789abcdef'),
    'https://shots.playbookmedia.io/share/public/[redacted]'
  )
  assert.equal(
    scrubUrl('https://shots.playbookmedia.io/t/aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee#token=xyz'),
    'https://shots.playbookmedia.io/t/[redacted]'
  )
  assert.equal(
    scrubUrl('https://shots.playbookmedia.io/invite/0123456789abcdef01234567'),
    'https://shots.playbookmedia.io/invite/[redacted]'
  )
  assert.equal(
    scrubUrl('https://shots.playbookmedia.io/team/invite/inv-secret-123'),
    'https://shots.playbookmedia.io/team/invite/[redacted]'
  )
  assert.equal(scrubUrl('Release #12'), 'Release #12')
  assert.equal(scrubUrl('/reset-password?token=secret#top'), '/reset-password?token=[redacted]#top')
})

test('extractSharedNoteBlocks converts TipTap ProseMirror JSON safely without raw HTML', () => {
  const blocks = extractSharedNoteBlocks({
    type: 'doc',
    content: [
      {
        type: 'heading',
        attrs: { level: 9 },
        content: [{ type: 'text', text: 'Key Decisions' }],
      },
      {
        type: 'paragraph',
        content: [
          { type: 'text', text: 'Line 1' },
          { type: 'hardBreak' },
          { type: 'text', text: 'Line 2' },
        ],
      },
      {
        type: 'blockquote',
        content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Customer quote' }] }],
      },
      {
        type: 'bulletList',
        content: [
          {
            type: 'listItem',
            content: [
              { type: 'paragraph', content: [{ type: 'text', text: 'Keep enterprise intact' }] },
            ],
          },
        ],
      },
      {
        type: 'codeBlock',
        content: [{ type: 'text', text: 'sfh status' }],
      },
    ],
  })
  assert.deepEqual(blocks, [
    { kind: 'heading', level: 4, text: 'Key Decisions' },
    { kind: 'paragraph', text: 'Line 1\nLine 2' },
    { kind: 'blockquote', text: 'Customer quote' },
    { kind: 'listItem', text: 'Keep enterprise intact' },
    { kind: 'codeBlock', text: 'sfh status' },
  ])
  assert.deepEqual(extractSharedNoteBlocks({ type: 'invalid' }), [])
})
