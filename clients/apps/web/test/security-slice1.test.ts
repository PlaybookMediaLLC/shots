import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { buildPosthogUpstreamUrl, proxyPosthogRequest } from '../lib/analytics/posthog-proxy'
import { editorUtilityAccess } from '../lib/api/access-requirements'
import { renderCodeProjectContract } from '../lib/api/contracts/code-projects'
import { productPageRedirect } from '../lib/auth/sign-in-gate'
import { parseSsoRedirectUrl } from '../lib/auth/sso-url'
import nextConfig from '../next.config'

test('[R1-1] proxy runs productPageRedirect strictly before isStandaloneLocaleRewrite bypass', async () => {
  const proxySource = readFileSync(path.join(process.cwd(), 'proxy.ts'), 'utf8')
  const gateIndex = proxySource.indexOf('productPageRedirect(request, getPageAccess)')
  const rewriteIndex = proxySource.indexOf('if (isStandaloneLocaleRewrite(request))')
  assert.ok(gateIndex > 0, 'proxy.ts must call productPageRedirect')
  assert.ok(rewriteIndex > 0, 'proxy.ts must retain isStandaloneLocaleRewrite guard')
  assert.ok(
    gateIndex < rewriteIndex,
    'productPageRedirect must execute before isStandaloneLocaleRewrite to prevent x-next-intl-locale bypass'
  )

  const redirectUrl = await productPageRedirect(
    {
      headers: new Headers({ 'x-next-intl-locale': 'en' }),
      nextUrl: new URL('https://shots.playbookmedia.io/en/code'),
    },
    async () => null
  )
  assert.equal(redirectUrl?.pathname, '/en/sign-in')
  assert.equal(redirectUrl?.searchParams.get('callbackURL'), '/en/code')

  const publicResult = await productPageRedirect(
    {
      headers: new Headers({ 'x-next-intl-locale': 'en' }),
      nextUrl: new URL('https://shots.playbookmedia.io/en/pricing'),
    },
    async () => null
  )
  assert.equal(publicResult, null)
})

test('[R1-4] and [R7A-2] editorUtilityAccess requires paid plan and code project render requires write permissions', () => {
  assert.equal(editorUtilityAccess.feature, 'workspace:paid')
  assert.equal(editorUtilityAccess.apiKeyScope, 'artifact:read')
  assert.equal(editorUtilityAccess.permission, 'workspace:read')

  assert.equal(renderCodeProjectContract.access.apiKeyScope, 'asset:write')
  assert.equal(renderCodeProjectContract.access.permission, 'artifact:edit')
  assert.equal(renderCodeProjectContract.access.feature, 'workspace:paid')
})

test('[R2-1] and [R6-2] PostHog proxy strips cookies/auth headers and next.config allows self microphone with no /svc rewrite', async () => {
  assert.equal(
    buildPosthogUpstreamUrl(['static', 'array.js'], 'https://shots.test/svc/static/array.js')?.href,
    'https://us-assets.i.posthog.com/static/array.js'
  )
  assert.equal(
    buildPosthogUpstreamUrl(['e'], 'https://shots.test/svc/e/?ip=1')?.href,
    'https://us.i.posthog.com/e/?ip=1'
  )
  assert.equal(buildPosthogUpstreamUrl(['..', 'admin'], 'https://shots.test/svc/../admin'), null)
  assert.equal(buildPosthogUpstreamUrl(['%2e%2e', 'x'], 'https://shots.test/svc/x'), null)
  assert.equal(buildPosthogUpstreamUrl(['@evil.com'], 'https://shots.test/svc/x'), null)

  let capturedHeaders: Headers | null = null
  const proxied = await proxyPosthogRequest(
    new Request('https://shots.test/svc/e/?ip=1', {
      body: JSON.stringify({ event: 'page_view' }),
      headers: {
        authorization: 'Bearer secret-token',
        'content-type': 'application/json',
        cookie: 'better-auth.session_token=super-secret',
        'x-api-key': 'sk_live_secret',
        'x-shots-internal': '1',
      },
      method: 'POST',
    }),
    ['e'],
    async (_input, init) => {
      capturedHeaders = new Headers(init?.headers)
      return new Response('{"status":1}', {
        headers: {
          'content-type': 'application/json',
          'set-cookie': 'ph_session=evil; Path=/',
        },
        status: 200,
      })
    }
  )

  assert.equal(proxied.status, 200)
  assert.ok(capturedHeaders)
  assert.equal((capturedHeaders as Headers).get('cookie'), null)
  assert.equal((capturedHeaders as Headers).get('authorization'), null)
  assert.equal((capturedHeaders as Headers).get('x-api-key'), null)
  assert.equal((capturedHeaders as Headers).get('x-shots-internal'), null)
  assert.equal((capturedHeaders as Headers).get('content-type'), 'application/json')
  assert.equal(proxied.headers.get('set-cookie'), null)

  const headerRules = (await nextConfig.headers?.()) ?? []
  const permissionsPolicy = headerRules
    .flatMap((rule) => rule.headers)
    .find((header) => header.key === 'Permissions-Policy')
  assert.ok(permissionsPolicy)
  assert.match(permissionsPolicy.value, /microphone=\(self\)/)

  const rawRewrites = await nextConfig.rewrites?.()
  const rewrites = Array.isArray(rawRewrites)
    ? rawRewrites
    : [
        ...(rawRewrites?.beforeFiles ?? []),
        ...(rawRewrites?.afterFiles ?? []),
        ...(rawRewrites?.fallback ?? []),
      ]
  assert.equal(
    rewrites.some((rule) => rule.source.startsWith('/svc')),
    false,
    'next.config.ts must not expose raw /svc external rewrites'
  )
})

test('[R2-2] client SSO redirect parser blocks javascript:, data:, credentials, and non-HTTPS in production', () => {
  for (const bad of [
    { url: 'javascript:alert(1)' },
    { url: 'data:text/html,hi' },
    { url: 'http://idp.example.com/sso' },
    { url: 'https://user:pass@idp.example.com/sso' },
  ]) {
    assert.throws(() => parseSsoRedirectUrl(bad, false))
  }
  assert.equal(
    parseSsoRedirectUrl({ url: 'https://idp.example.com/sso?req=1' }, false),
    'https://idp.example.com/sso?req=1'
  )
})

test('client SSO redirect parser accepts HTTP only on a page served from loopback in a production build', () => {
  const env = process.env as Record<string, string | undefined>
  const scope = globalThis as { window?: unknown }
  const previousNodeEnv = env.NODE_ENV
  const previousWindow = scope.window
  const loopbackIdp = { url: 'http://localhost:5680/authorize?state=1' }
  try {
    env.NODE_ENV = 'production'
    scope.window = { location: { origin: 'http://localhost:3000' } }
    assert.equal(parseSsoRedirectUrl(loopbackIdp), loopbackIdp.url)
    assert.throws(() => parseSsoRedirectUrl({ url: 'javascript:alert(1)' }))

    scope.window = { location: { origin: 'https://shots.so' } }
    assert.throws(() => parseSsoRedirectUrl(loopbackIdp))

    delete scope.window
    assert.throws(() => parseSsoRedirectUrl(loopbackIdp))
  } finally {
    if (previousNodeEnv === undefined) delete env.NODE_ENV
    else env.NODE_ENV = previousNodeEnv
    if (previousWindow === undefined) delete scope.window
    else scope.window = previousWindow
  }
})
