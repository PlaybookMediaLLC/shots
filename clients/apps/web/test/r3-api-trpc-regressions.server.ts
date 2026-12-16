import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { NextRequest } from 'next/server'
import { TRPCError } from '@trpc/server'
import { BackendSDKError } from 'screenshot-studio-backend-sdk'
import { z } from 'zod'
import type { OrganizationAccess } from '@/lib/auth/access'
import { auth } from '@/lib/auth/server'
import { createCallerFactory, publicProcedure, router } from '@/lib/trpc/init'
import { withWorkspaceQuota } from '@/lib/trpc/procedures'
import { campaignRouter } from '@/lib/trpc/routers/campaign'
import { onboardingRouter } from '@/lib/trpc/routers/onboarding'
import { getWorkspaceReadiness } from '@/lib/workspace/service'
import { GET as getPublicAnalytics } from '@/app/api/analytics/public/[token]/route'
import { POST as revokeAllSessions } from '@/app/api/v1/me/sessions/revoke-all/route'

const ACCESS: OrganizationAccess = {
  deniedPermissions: [],
  organizationId: 'org_test_1',
  principal: {
    display: 'a@example.com',
    kind: 'session',
    sessionId: 'sess_test_1',
    userId: 'user_test_1',
  },
  requestId: 'req_test_1',
  role: 'creator',
}

function withBackendEnv(
  t: test.TestContext,
  handler: (url: URL, init?: RequestInit) => Promise<Response> | Response
) {
  const prevUrl = process.env.PUBLISHING_API_URL
  const prevToken = process.env.PUBLISHING_SERVICE_TOKEN
  const prevDrafts = process.env.PLATFORM_CONTENT_DRAFTS
  process.env.PUBLISHING_API_URL = 'http://backend.test'
  process.env.PUBLISHING_SERVICE_TOKEN = 'svc_secret_token'
  process.env.PLATFORM_CONTENT_DRAFTS = 'enabled'
  const origFetch = globalThis.fetch
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(
      typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
    )
    return handler(url, init)
  }) as typeof fetch
  t.after(() => {
    globalThis.fetch = origFetch
    if (prevUrl === undefined) delete process.env.PUBLISHING_API_URL
    else process.env.PUBLISHING_API_URL = prevUrl
    if (prevToken === undefined) delete process.env.PUBLISHING_SERVICE_TOKEN
    else process.env.PUBLISHING_SERVICE_TOKEN = prevToken
    if (prevDrafts === undefined) delete process.env.PLATFORM_CONTENT_DRAFTS
    else process.env.PLATFORM_CONTENT_DRAFTS = prevDrafts
  })
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    headers: { 'content-type': 'application/json' },
    status,
  })
}

test('[R3-3] withWorkspaceQuota runs after input validation so invalid payloads never burn quota', async (t) => {
  let quotaCalls = 0
  withBackendEnv(t, (url) => {
    if (url.pathname.includes('/quotas/')) {
      quotaCalls += 1
      return jsonResponse({ remaining: 99 })
    }
    return jsonResponse({ error: 'unexpected' }, 500)
  })

  const guarded = router({
    remove: publicProcedure
      .use(({ ctx, next }) => next({ ctx: { ...ctx, tenant: ACCESS } }))
      .input(z.object({ assetId: z.string().uuid() }))
      .use(withWorkspaceQuota('api:write:minute'))
      .mutation(({ input }) => ({ deleted: input.assetId })),
  })
  const caller = createCallerFactory(guarded)({ headers: new Headers() })

  await assert.rejects(
    () => caller.remove({ assetId: 'not-a-uuid' }),
    (err: unknown) => err instanceof TRPCError && err.code === 'BAD_REQUEST'
  )
  assert.equal(quotaCalls, 0)

  const ok = await caller.remove({ assetId: '11111111-1111-4111-8111-111111111111' })
  assert.equal(ok.deleted, '11111111-1111-4111-8111-111111111111')
  assert.equal(quotaCalls, 1)
})

test('[R3-8] getWorkspaceReadiness degrades only on 403 and propagates 5xx/authStore failures', async (t) => {
  const baseHandlers = (url: URL, overrides: Record<string, Response> = {}): Response => {
    const match = overrides[url.pathname]
    if (match) return match
    if (url.pathname === '/v1/workspace') {
      return jsonResponse({
        workspace: { id: 'org_test_1', name: 'Acme', workspaceSettings: null },
      })
    }
    if (url.pathname === '/v1/product-profile') return jsonResponse({ productProfile: null })
    if (url.pathname === '/v1/brand-profile') return jsonResponse({ error: 'forbidden' }, 403)
    if (url.pathname === '/v1/brand-kits') return jsonResponse({ brandKits: [] })
    if (url.pathname === '/v1/product-surfaces') return jsonResponse({ productSurfaces: [] })
    if (url.pathname === '/v1/campaigns') return jsonResponse({ campaigns: [] })
    if (url.pathname === '/v1/internal/auth-store') return jsonResponse({ rows: [] })
    return jsonResponse({ error: `unexpected ${url.pathname}` }, 500)
  }

  withBackendEnv(t, (url) => baseHandlers(url))
  const ok = await getWorkspaceReadiness(ACCESS)
  assert.equal(ok.completed, 0)
  assert.equal(ok.total, 4)

  // A 503 on a user-scoped product read must propagate, not masquerade as 0% readiness.
  withBackendEnv(t, (url) =>
    baseHandlers(url, { '/v1/campaigns': jsonResponse({ error: 'backend down' }, 503) })
  )
  await assert.rejects(
    () => getWorkspaceReadiness(ACCESS),
    (err: unknown) => err instanceof BackendSDKError && err.status === 503
  )

  // A 503 on serviceBackend().authStore must also propagate.
  withBackendEnv(t, (url) =>
    baseHandlers(url, {
      '/v1/internal/auth-store': jsonResponse({ error: 'auth store down' }, 503),
    })
  )
  await assert.rejects(
    () => getWorkspaceReadiness(ACCESS),
    (err: unknown) => err instanceof BackendSDKError && err.status === 503
  )
})

test('[R3-7] public analytics route returns 500 (not 400) on backend schema drift', async (t) => {
  t.mock.method(console, 'info', () => undefined)
  t.mock.method(console, 'error', () => undefined)
  withBackendEnv(t, () => jsonResponse({ drifted: true }))

  const token = 'a'.repeat(32)
  const req = new NextRequest(
    `https://studio.test/api/analytics/public/${token}?from=2026-01-01&to=2026-01-31&timeZone=UTC&grouping=daily`
  )
  const res = await getPublicAnalytics(req, {
    params: Promise.resolve({ token }),
  })
  assert.equal(res.status, 500)
  const body = (await res.json()) as { code?: string }
  assert.equal(body.code, 'internal_error')
})

test('[R3-7] revoke-all clears all 4 session cookies and returns 500 on backend schema drift', async (t) => {
  t.mock.method(console, 'info', () => undefined)
  t.mock.method(console, 'error', () => undefined)
  t.mock.method(
    auth.api,
    'getSession',
    async () =>
      ({
        session: {
          activeOrganizationId: 'org_test_1',
          createdAt: new Date(),
          expiresAt: new Date(Date.now() + 60_000),
          id: 'sess_test_1',
          token: 'tok_1',
          updatedAt: new Date(),
          userId: 'user_test_1',
        },
        user: {
          createdAt: new Date(),
          email: 'a@example.com',
          emailVerified: true,
          id: 'user_test_1',
          name: 'Alice',
          twoFactorEnabled: false,
          updatedAt: new Date(),
        },
      }) as unknown as Awaited<ReturnType<typeof auth.api.getSession>>
  )
  withBackendEnv(t, (url) => {
    if (url.pathname === '/v1/me/sessions/revoke-all') {
      return jsonResponse({ unexpectedShape: true })
    }
    return jsonResponse({ error: `unexpected ${url.pathname}` }, 500)
  })

  const req = new NextRequest('http://localhost:3000/api/v1/me/sessions/revoke-all', {
    headers: {
      cookie: 'better-auth.session_token=tok_1',
      origin: 'http://localhost:3000',
    },
    method: 'POST',
  })
  const res = await revokeAllSessions(req, { params: Promise.resolve({}) })
  assert.equal(res.status, 500)
  const setCookies = res.headers.getSetCookie().join('\n')
  for (const name of [
    'better-auth.session_token',
    '__Secure-better-auth.session_token',
    'better-auth.session_data',
    '__Secure-better-auth.session_data',
  ]) {
    assert.ok(setCookies.includes(`${name}=;`), `expected ${name} to be cleared`)
  }
})

test('[R3-1][R3-4] campaign/launch/onboarding routers gate campaign:workflow and guard revision AI critique', () => {
  const root = process.cwd()
  const campaignSrc = readFileSync(join(root, 'lib/trpc/routers/campaign.ts'), 'utf8')
  const launchSrc = readFileSync(join(root, 'lib/trpc/routers/launch.ts'), 'utf8')
  const onboardingSrc = readFileSync(join(root, 'lib/trpc/routers/onboarding.ts'), 'utf8')

  // Every organizationProcedure in campaign.ts and launch.ts must carry CAMPAIGN_FEATURES.
  assert.equal(
    campaignSrc.match(/organizationProcedure\([^,)]+\)/g),
    null,
    'campaign.ts has an organizationProcedure missing CAMPAIGN_FEATURES'
  )
  assert.equal(
    launchSrc.match(/organizationProcedure\([^,)]+\)/g),
    null,
    'launch.ts has an organizationProcedure missing CAMPAIGN_FEATURES'
  )
  assert.match(campaignSrc, /requireWorkspaceFeatures\(context, \[\.\.\.CAMPAIGN_FEATURES\]\)/)
  assert.match(
    onboardingSrc,
    /startCampaign:\s*organizationProcedure\('brand:manage',\s*\['workspace:use',\s*'campaign:workflow'\]\)/
  )
  // launch.revision.accept must check isAiEnabled before calling reviewRevisedRender.
  assert.match(
    launchSrc,
    /const aiEnabled = await isAiEnabled\(ctx\.access\)\.catch\(\(\) => false\)/
  )
  assert.match(launchSrc, /if \(!aiEnabled\) continue[\s\S]*?reviewRevisedRender\(/)
})

test('[R3-1] campaign.list and onboarding.startCampaign reject with FORBIDDEN when campaign:workflow is denied', async (t) => {
  t.mock.method(
    auth.api,
    'getSession',
    async () =>
      ({
        session: {
          activeOrganizationId: 'org_test_1',
          createdAt: new Date(),
          expiresAt: new Date(Date.now() + 60_000),
          id: 'sess_test_1',
          token: 'tok_1',
          updatedAt: new Date(),
          userId: 'user_test_1',
        },
        user: {
          createdAt: new Date(),
          email: 'a@example.com',
          emailVerified: true,
          id: 'user_test_1',
          name: 'Alice',
          twoFactorEnabled: false,
          updatedAt: new Date(),
        },
      }) as unknown as Awaited<ReturnType<typeof auth.api.getSession>>
  )
  let campaignCalls = 0
  withBackendEnv(t, (url) => {
    if (url.pathname === '/v1/access') {
      return jsonResponse({
        deniedPermissions: [],
        organizationId: 'org_test_1',
        role: 'owner',
      })
    }
    if (url.pathname === '/v1/entitlements/features:batchCheck') {
      return jsonResponse({
        decisions: {
          'campaign:workflow': { allowed: false, currentPlan: 'free', requiredPlan: 'pro' },
          'workspace:use': { allowed: true, currentPlan: 'free', requiredPlan: 'free' },
        },
      })
    }
    if (url.pathname.startsWith('/v1/campaigns')) {
      campaignCalls += 1
    }
    return jsonResponse({ error: `unexpected ${url.pathname}` }, 500)
  })

  const campaignCaller = createCallerFactory(campaignRouter)({
    headers: new Headers({ cookie: 'better-auth.session_token=tok_1' }),
  })
  await assert.rejects(
    () => campaignCaller.list(),
    (err: unknown) => err instanceof TRPCError && err.code === 'FORBIDDEN'
  )

  const onboardingCaller = createCallerFactory(onboardingRouter)({
    headers: new Headers({ cookie: 'better-auth.session_token=tok_1' }),
  })
  await assert.rejects(
    () => onboardingCaller.startCampaign({ pages: [] }),
    (err: unknown) => err instanceof TRPCError && err.code === 'FORBIDDEN'
  )
  assert.equal(campaignCalls, 0)
})
