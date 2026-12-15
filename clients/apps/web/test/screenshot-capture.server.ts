import assert from 'node:assert/strict'
import { test, type TestContext } from 'node:test'
import sharp from 'sharp'
import type { OrganizationAccess } from '../lib/auth/access'
import { getDesignTemplate } from '../lib/design/templates'
import {
  captureScreenshot,
  getScreenshotFailure,
  type ScreenshotCaptureOptions,
} from '../lib/screenshot-service'
import { readRenderedHead } from '../lib/link-preview/fetch'
import {
  captureProductSurface,
  isCaptureAssetKey,
  queueSignedInCaptureAt,
  resolveSignedInCaptureAt,
} from '../lib/tenant/product-surfaces'
import {
  buildFocusAnnotation,
  buildFocusElements,
  workflowRenderRequestSchema,
} from '../lib/workflows/render'

const input = {
  colorScheme: 'light',
  deviceType: 'desktop',
  forceRefresh: false,
  url: 'https://example.com',
} as const

function blank(): Promise<Buffer> {
  return sharp({ create: { background: '#000', channels: 3, height: 36, width: 64 } })
    .png()
    .toBuffer()
}

function rendered(): Promise<Buffer> {
  const pixels = Buffer.alloc(64 * 36 * 3, 0).map((_, index) => index % 251)
  return sharp(pixels, { raw: { channels: 3, height: 36, width: 64 } })
    .png()
    .toBuffer()
}

const publicResolve: NonNullable<ScreenshotCaptureOptions['resolve']> = async () => [
  { address: '93.184.216.34', family: 4 },
]

function bufferBody(bytes: Buffer): AsyncIterable<Buffer> {
  return {
    async *[Symbol.asyncIterator]() {
      yield bytes
    },
  }
}

/** Serves each capture in turn and records the capture-service requests. */
function stubCaptures(
  t: TestContext,
  images: Buffer[]
): { options: ScreenshotCaptureOptions; requests: string[] } {
  const requests: string[] = []
  t.mock.method(globalThis, 'fetch', async (url: string | URL) => {
    if (String(url).includes('screenshot=true')) {
      requests.push(String(url))
      const screenshot = { url: `https://cdn.example.com/${requests.length}.png` }
      return Response.json({ data: { screenshot }, status: 'success' })
    }
    throw new Error(`unexpected global fetch to ${String(url)}`)
  })
  const options: ScreenshotCaptureOptions = {
    resolve: publicResolve,
    transport: async () => ({
      body: bufferBody(images.shift()!),
      destroy: () => undefined,
      headers: { 'content-type': 'image/png' },
      status: 200,
    }),
  }
  return { options, requests }
}

test('a blank capture is retried once after the page settles', async (t) => {
  const page = await rendered()
  const { options, requests } = stubCaptures(t, [await blank(), page])
  const capture = await captureScreenshot(input, options)
  assert.equal(capture.screenshot, page.toString('base64'))
  assert.equal(requests.length, 2)
  assert.doesNotMatch(requests[0]!, /waitForTimeout/)
  assert.match(requests[1]!, /waitForTimeout=4000/)
})

test('a page that stays blank fails as a 502 without caching anything', async (t) => {
  const { options } = stubCaptures(t, [await blank(), await blank()])
  const error = await captureScreenshot(input, options).catch((caught: unknown) => caught)
  assert.equal(getScreenshotFailure(error).status, 502)
})

test('a rendered page is captured once', async (t) => {
  const { options, requests } = stubCaptures(t, [await rendered()])
  await captureScreenshot(input, options)
  assert.equal(requests.length, 1)
})

test('every caller is refused a private page before the service is asked', async (t) => {
  const { options, requests } = stubCaptures(t, [])
  for (const url of [
    'http://127.0.0.1/admin',
    'https://10.1.2.3/',
    'http://169.254.169.254/latest',
    'https://metadata.google.internal/computeMetadata/v1/',
    'http://host.docker.internal:5678/internal',
  ]) {
    const error = await captureScreenshot({ ...input, url }, options).catch(
      (caught: unknown) => caught
    )
    assert.equal(getScreenshotFailure(error).status, 400)
  }
  assert.equal(requests.length, 0)
})

test('captureScreenshot and readRenderedHead reject domains whose DNS resolves to private IPs', async (t) => {
  const { requests } = stubCaptures(t, [])
  const privateResolve: NonNullable<ScreenshotCaptureOptions['resolve']> = async () => [
    { address: '169.254.169.254', family: 4 },
  ]
  const captureError = await captureScreenshot(
    { ...input, url: 'https://169-254-169-254.nip.io/latest/meta-data/' },
    { resolve: privateResolve }
  ).catch((caught: unknown) => caught)
  assert.ok(captureError instanceof Error && captureError.message === 'unsafe_capture_url')
  assert.equal(getScreenshotFailure(captureError).status, 400)
  assert.equal(requests.length, 0)

  const renderedResult = await readRenderedHead('https://127-0-0-1.nip.io/admin', {
    resolve: async () => [{ address: '127.0.0.1', family: 4 }],
  })
  assert.equal(renderedResult.ok, false)
  if (!renderedResult.ok) {
    assert.equal(renderedResult.status, 'blocked')
  }
  assert.equal(requests.length, 0)
})

test('screenshot download blocks DNS-rebound private CDN hosts via safeFetchBytes', async (t) => {
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json({
      data: { screenshot: { url: 'https://rebound.evil.example/image.png' } },
      status: 'success',
    })
  )
  let transportCalls = 0
  const error = await captureScreenshot(input, {
    resolve: async (hostname) =>
      hostname === 'rebound.evil.example'
        ? [{ address: '10.0.0.5', family: 4 }]
        : [{ address: '93.184.216.34', family: 4 }],
    transport: async () => {
      transportCalls += 1
      throw new Error('transport must not be reached for private IP')
    },
  }).catch((caught: unknown) => caught)
  assert.ok(error instanceof Error && error.message === 'unsafe_screenshot_download')
  assert.equal(getScreenshotFailure(error).status, 500)
  assert.equal(transportCalls, 0)
})

test('non-JSON upstream gateway errors never surface as SyntaxError or 400 invalid_request', async (t) => {
  const cases = [
    { body: '<html>502 Bad Gateway</html>', expectedStatus: 503, status: 502 },
    { body: '<html>503 Service Unavailable</html>', expectedStatus: 503, status: 503 },
    { body: '<html>504 Gateway Timeout</html>', expectedStatus: 408, status: 504 },
    { body: '<html>unexpected html</html>', expectedStatus: 500, status: 200 },
  ]
  for (const tc of cases) {
    t.mock.restoreAll()
    t.mock.method(
      globalThis,
      'fetch',
      async () =>
        new Response(tc.body, {
          headers: { 'content-type': 'text/html' },
          status: tc.status,
        })
    )
    const error = await captureScreenshot(input, { resolve: publicResolve }).catch(
      (caught: unknown) => caught
    )
    assert.ok(error instanceof Error)
    assert.equal(
      error instanceof SyntaxError,
      false,
      `HTTP ${tc.status} must not throw SyntaxError`
    )
    assert.equal(getScreenshotFailure(error).status, tc.expectedStatus)
  }

  t.mock.restoreAll()
  t.mock.method(globalThis, 'fetch', async () => {
    throw new DOMException('The operation was aborted due to timeout', 'TimeoutError')
  })
  const timeoutError = await captureScreenshot(input, { resolve: publicResolve }).catch(
    (caught: unknown) => caught
  )
  assert.equal(getScreenshotFailure(timeoutError).status, 408)
})

test('provider downloads from host.docker.internal require active E2E hooks and still block private redirects', async (t) => {
  const env = process.env as Record<string, string | undefined>
  const previous = {
    BETTER_AUTH_URL: env.BETTER_AUTH_URL,
    NODE_ENV: env.NODE_ENV,
    PLATFORM_E2E_HOOKS: env.PLATFORM_E2E_HOOKS,
    SCREENSHOT_E2E_ALLOWED_DOWNLOAD_HOSTS: env.SCREENSHOT_E2E_ALLOWED_DOWNLOAD_HOSTS,
  }
  t.after(() => {
    for (const [key, value] of Object.entries(previous)) {
      if (value === undefined) delete env[key]
      else env[key] = value
    }
  })

  const fetched: string[] = []
  t.mock.method(globalThis, 'fetch', async (url: string | URL) => {
    const target = String(url)
    fetched.push(target)
    if (target.includes('screenshot=true')) {
      return Response.json({
        data: { screenshot: { url: 'http://host.docker.internal:59999/redirect-private' } },
        status: 'success',
      })
    }
    throw new Error(`unexpected fetch to ${target}`)
  })

  const downloadOptions: ScreenshotCaptureOptions = {
    resolve: async (hostname) =>
      hostname === 'host.docker.internal'
        ? [{ address: '127.0.0.1', family: 4 }]
        : [{ address: '93.184.216.34', family: 4 }],
    transport: async ({ url }) => {
      fetched.push(url.toString())
      if (url.toString() === 'http://host.docker.internal:59999/redirect-private') {
        return {
          body: bufferBody(Buffer.alloc(0)),
          destroy: () => undefined,
          headers: { location: 'http://127.0.0.1/private-image' },
          status: 302,
        }
      }
      throw new Error(`unexpected transport to ${url.toString()}`)
    },
  }

  // Deployed production blocks host.docker.internal even if both env vars are set.
  env.NODE_ENV = 'production'
  env.PLATFORM_E2E_HOOKS = '1'
  env.BETTER_AUTH_URL = 'https://shots.playbookmedia.io'
  env.SCREENSHOT_E2E_ALLOWED_DOWNLOAD_HOSTS = 'screenshot-mock,host.docker.internal'

  const prodError = await captureScreenshot(input, downloadOptions).catch(
    (caught: unknown) => caught
  )
  assert.ok(prodError instanceof Error && prodError.message === 'unsafe_screenshot_download')
  assert.equal(getScreenshotFailure(prodError).status, 500)
  assert.equal(fetched.length, 1, 'only the provider API request should be issued')
  assert.equal(
    fetched.filter((u) => u.includes('host.docker.internal')).length,
    0,
    'production must refuse host.docker.internal before fetching'
  )

  // E2E hooks on loopback allow the host mock download, yet still reject its 302 redirect to 127.0.0.1.
  fetched.length = 0
  env.NODE_ENV = 'production'
  env.PLATFORM_E2E_HOOKS = '1'
  env.BETTER_AUTH_URL = 'http://localhost:3000'
  env.SCREENSHOT_E2E_ALLOWED_DOWNLOAD_HOSTS = 'screenshot-mock,host.docker.internal'

  const e2eError = await captureScreenshot(input, downloadOptions).catch(
    (caught: unknown) => caught
  )
  assert.ok(e2eError instanceof Error && e2eError.message === 'unsafe_screenshot_download')
  assert.equal(getScreenshotFailure(e2eError).status, 500)
  assert.equal(fetched.filter((u) => u.includes('host.docker.internal')).length, 1)
  assert.equal(fetched.filter((u) => u.includes('127.0.0.1')).length, 0)
})

const access = {
  organizationId: 'org_test',
  principal: { display: 'ada', kind: 'session', sessionId: 'session_test', userId: 'user_test' },
  requestId: 'request_test',
} as OrganizationAccess

/** Answers as the backend would for a surface with an active signed-in recipe. */
function stubSignedInSurface(t: TestContext, available: boolean, job: () => Response): string[] {
  process.env.PUBLISHING_API_URL = 'http://backend.test'
  process.env.PUBLISHING_SERVICE_TOKEN = 'private-test-token'
  t.after(() => {
    delete process.env.PUBLISHING_API_URL
    delete process.env.PUBLISHING_SERVICE_TOKEN
  })
  const requests: string[] = []
  t.mock.method(globalThis, 'fetch', async (url: string | URL, init?: RequestInit) => {
    const { pathname } = new URL(String(url))
    requests.push(`${init?.method} ${pathname} ${init?.body ?? ''}`.trim())
    if (pathname === '/v1/product-surfaces') {
      return Response.json({
        productSurfaces: [
          {
            createdAt: '2026-11-04T12:00:00Z',
            id: 'surface_1',
            updatedAt: '2026-11-04T12:00:00Z',
            url: 'https://app.example.com/dashboard',
          },
        ],
      })
    }
    if (pathname === '/v1/capture') {
      const recipes = [{ id: 'recipe_1', status: 'ACTIVE', surfaceId: 'surface_1' }]
      return Response.json({ available, connections: [], jobs: [], recipes })
    }
    return job()
  })
  return requests
}

test('a page behind a sign-in queues a capture job, never a public screenshot', async (t) => {
  const job = { id: 'job_1', phase: 'QUEUED' }
  const requests = stubSignedInSurface(t, true, () => Response.json({ job }, { status: 202 }))
  assert.deepEqual(await captureProductSurface(access, 'surface_1'), { job })
  assert.equal(
    requests.at(-1),
    'POST /v1/capture/recipes/recipe_1/jobs {"test":false,"source":"manual"}'
  )
  assert.equal(requests.length, 3)
})

test('an agent capture of a signed-in page keeps the run that asked for it', async (t) => {
  const job = { id: 'job_1', phase: 'QUEUED' }
  const requests = stubSignedInSurface(t, true, () => Response.json({ job }, { status: 202 }))
  await captureProductSurface(access, 'surface_1', { source: 'agent', sourceId: 'run_1' })
  assert.equal(
    requests.at(-1),
    'POST /v1/capture/recipes/recipe_1/jobs {"test":false,"source":"agent","sourceId":"run_1"}'
  )
})

test('a URL-based capture of a signed-in page queues a job instead of a screenshot', async (t) => {
  const url = 'https://app.example.com/dashboard'
  const job = { id: 'job_1', phase: 'QUEUED' }
  const requests = stubSignedInSurface(t, true, () => Response.json({ job }, { status: 202 }))
  assert.equal(await queueSignedInCaptureAt(access, url, 'run_1'), 'queued')
  assert.equal(
    requests.at(-1),
    'POST /v1/capture/recipes/recipe_1/jobs {"test":false,"source":"agent","sourceId":"run_1"}'
  )
  t.mock.restoreAll()

  // Another page is an ordinary public one, and no job starts.
  const other = stubSignedInSurface(t, true, () => Response.json({ job }, { status: 202 }))
  assert.equal(await queueSignedInCaptureAt(access, 'https://app.example.com/', 'run_1'), null)
  assert.equal(other.length, 2)
  t.mock.restoreAll()

  // A revoked or unconfigured sign-in reports that, and still takes no screenshot.
  const conflict = () => Response.json({ error: 'publishing resource' }, { status: 409 })
  stubSignedInSurface(t, true, conflict)
  assert.equal(await queueSignedInCaptureAt(access, url, 'run_1'), 'unavailable')
  t.mock.restoreAll()
  const off = stubSignedInSurface(t, false, conflict)
  assert.equal(await queueSignedInCaptureAt(access, url, 'run_1'), 'unavailable')
  assert.equal(off.length, 2)
})

test('a signed-in page fails plainly when it cannot queue, without a public screenshot', async (t) => {
  const job = () => Response.json({ error: 'publishing resource' }, { status: 409 })
  const requests = stubSignedInSurface(t, true, job)
  const revoked = await captureProductSurface(access, 'surface_1')
  assert.ok(revoked && 'failure' in revoked)
  assert.match(revoked.failure.message, /revoked/)
  assert.doesNotMatch(revoked.failure.message, /publishing resource/)
  assert.equal(requests.length, 3)
  t.mock.restoreAll()

  const off = stubSignedInSurface(t, false, job)
  const unavailable = await captureProductSurface(access, 'surface_1')
  assert.ok(unavailable && 'failure' in unavailable)
  assert.match(unavailable.failure.message, /not configured/)
  assert.equal(off.length, 2)
})

test('a surface from another workspace is not captured at all', async (t) => {
  const requests = stubSignedInSurface(t, true, () => Response.json({}))
  assert.equal(await captureProductSurface(access, 'surface_other'), null)
  assert.equal(requests.length, 1)
})

test('resolveSignedInCaptureAt reuses fresh captures, attaches to open jobs, and honors AbortSignal', async (t) => {
  process.env.PUBLISHING_API_URL = 'http://backend.test'
  process.env.PUBLISHING_SERVICE_TOKEN = 'private-test-token'
  t.after(() => {
    delete process.env.PUBLISHING_API_URL
    delete process.env.PUBLISHING_SERVICE_TOKEN
  })
  const surface = { id: 'surface_1', url: 'https://app.example.com/dashboard' }
  const recipe = { id: 'recipe_1', status: 'ACTIVE', surfaceId: 'surface_1' }

  // 1. Fresh (< 24h) capture reused even when URL has trailing slash and hash fragment.
  t.mock.method(globalThis, 'fetch', async (target: string | URL | Request) => {
    const { pathname } = new URL(
      typeof target === 'string' ? target : target instanceof URL ? target.href : target.url
    )
    if (pathname === '/v1/capture') {
      return Response.json({ available: true, connections: [], jobs: [], recipes: [recipe] })
    }
    if (pathname === '/v1/product-surfaces') {
      return Response.json({ productSurfaces: [surface] })
    }
    if (pathname === '/v1/product-surfaces/surface_1/captures') {
      return Response.json({
        captures: [
          { assetId: 'asset_fresh', capturedAt: new Date().toISOString(), supersededAt: null },
        ],
      })
    }
    throw new Error(`Unexpected ${pathname}`)
  })
  assert.deepEqual(
    await resolveSignedInCaptureAt(access, 'https://app.example.com/dashboard/#top', 'run_1'),
    { assetId: 'asset_fresh', kind: 'existing' }
  )
  t.mock.restoreAll()

  // 2. Existing open RUNNING job is polled without queuing a duplicate job.
  const requests: string[] = []
  t.mock.method(globalThis, 'fetch', async (target: string | URL | Request, init?: RequestInit) => {
    const { pathname } = new URL(
      typeof target === 'string' ? target : target instanceof URL ? target.href : target.url
    )
    requests.push(`${init?.method ?? 'GET'} ${pathname}`)
    if (pathname === '/v1/capture') {
      return Response.json({
        available: true,
        connections: [],
        jobs: [{ id: 'job_open', phase: 'RUNNING', recipeId: 'recipe_1' }],
        recipes: [recipe],
      })
    }
    if (pathname === '/v1/product-surfaces') {
      return Response.json({ productSurfaces: [surface] })
    }
    if (pathname === '/v1/product-surfaces/surface_1/captures') {
      return Response.json({ captures: [] })
    }
    if (pathname === '/v1/capture/jobs/job_open') {
      return Response.json({ job: { assetId: 'asset_done', id: 'job_open', phase: 'SUCCEEDED' } })
    }
    throw new Error(`Unexpected ${pathname}`)
  })
  assert.deepEqual(
    await resolveSignedInCaptureAt(access, 'https://app.example.com/dashboard', 'run_1', {
      pollMs: 5_000,
    }),
    { assetId: 'asset_done', kind: 'captured' }
  )
  assert.ok(!requests.some((req) => req.startsWith('POST ')), `unexpected POST: ${requests}`)
  t.mock.restoreAll()

  // 3. AbortSignal throws AbortError rather than silently returning queued.
  t.mock.method(globalThis, 'fetch', async (target: string | URL | Request) => {
    const { pathname } = new URL(
      typeof target === 'string' ? target : target instanceof URL ? target.href : target.url
    )
    if (pathname === '/v1/capture') {
      return Response.json({
        available: true,
        connections: [],
        jobs: [{ id: 'job_open', phase: 'RUNNING', recipeId: 'recipe_1' }],
        recipes: [recipe],
      })
    }
    if (pathname === '/v1/product-surfaces') return Response.json({ productSurfaces: [surface] })
    if (pathname === '/v1/product-surfaces/surface_1/captures')
      return Response.json({ captures: [] })
    return Response.json({ job: { id: 'job_open', phase: 'RUNNING' } })
  })
  const controller = new AbortController()
  controller.abort(new Error('cancelled'))
  await assert.rejects(() =>
    resolveSignedInCaptureAt(access, 'https://app.example.com/dashboard', 'run_1', {
      pollMs: 5_000,
      signal: controller.signal,
    })
  )
})

test('buildFocusAnnotation transforms viewport boxes into screenshot canvas geometry and skips device templates', () => {
  const screenshot = 'asset:11111111-1111-4111-8111-111111111111'
  const spotlight = getDesignTemplate('layout-headline-spotlight')!
  const flatDoc = spotlight.build({ headline: 'New Analytics', screenshot })
  const focus = { h: 0.2, w: 0.3, x: 0.1, y: 0.1 }
  const rect = buildFocusAnnotation(flatDoc, focus, 16 / 9, '#10b981')
  assert.ok(rect)
  assert.equal(rect.type, 'rectangle')
  assert.equal(rect.strokeColor, '#10b981')
  // layout-headline-spotlight shifts the screenshot downward (offset.y: 0.1, scale: 86) under the headline,
  // so the transformed start.y must sit below the raw viewport y (0.1).
  assert.ok(rect.start.y > focus.y + 0.05, `expected transformed y > 0.15, got ${rect.start.y}`)
  assert.ok(rect.end.x - rect.start.x < focus.w, 'scaled screenshot shrinks box width on canvas')

  // Device mockups must not receive a flat canvas rectangle.
  const laptop = getDesignTemplate('layout-laptop-launch')!
  const deviceDoc = laptop.build({ headline: 'New Analytics', screenshot })
  assert.equal(buildFocusAnnotation(deviceDoc, focus, 16 / 9, '#10b981'), null)

  // Oversized / tiny focus boxes are skipped.
  assert.equal(
    buildFocusAnnotation(flatDoc, { h: 0.9, w: 0.9, x: 0.05, y: 0.05 }, 16 / 9, '#000'),
    null
  )
  assert.equal(
    buildFocusAnnotation(flatDoc, { h: 0.01, w: 0.01, x: 0.5, y: 0.5 }, 16 / 9, '#000'),
    null
  )
  assert.equal(isCaptureAssetKey('org/o1/capture/a1.png'), true)
  assert.equal(isCaptureAssetKey('org/o1/derived/a1.png'), false)
})

test('getCachedScreenshotBytes streams raw PNG when backend returns image/png and falls back to JSON base64', async (t) => {
  const { getCachedScreenshotBytes } = await import('../lib/screenshot-cache')
  process.env.PUBLISHING_API_URL = 'http://backend.test'
  process.env.PUBLISHING_SERVICE_TOKEN = 'private-test-token'
  t.after(() => {
    delete process.env.PUBLISHING_API_URL
    delete process.env.PUBLISHING_SERVICE_TOKEN
  })

  const pngBytes = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10, 1, 2, 3])
  let acceptHeader = ''
  let mode: 'raw' | 'json' = 'raw'
  t.mock.method(globalThis, 'fetch', async (url: string | URL, init?: RequestInit) => {
    const pathname = new URL(String(url)).pathname
    if (pathname.endsWith('/object')) {
      acceptHeader = new Headers(init?.headers).get('accept') ?? ''
      if (mode === 'raw') {
        return new Response(new Uint8Array(pngBytes), {
          headers: { 'content-type': 'image/png' },
          status: 200,
        })
      }
      return Response.json({ base64: pngBytes.toString('base64') })
    }
    return Response.json({
      cloudinaryPublicId: 'screenshots/test.png',
      cloudinaryUrl: 'screenshots/test.png',
      createdAt: new Date().toISOString(),
      url: 'https://example.com',
    })
  })

  const rawResult = await getCachedScreenshotBytes('https://example.com:desktop:light')
  assert.equal(acceptHeader, 'image/png')
  assert.ok(rawResult)
  assert.deepEqual(rawResult, pngBytes)

  mode = 'json'
  const jsonResult = await getCachedScreenshotBytes('https://example.com:desktop:light')
  assert.ok(jsonResult)
  assert.deepEqual(jsonResult, pngBytes)
})

test('buildFocusElements composes spotlight, 2x callout magnifier, cursor click-ring, and step badge', () => {
  const screenshot = 'asset:11111111-1111-4111-8111-111111111111'
  const spotlight = getDesignTemplate('layout-headline-spotlight')!
  const flatDoc = spotlight.build({ headline: 'New Analytics', screenshot })

  // Compact focus (< 0.22 area) + clickPoint produces spotlight, 2x callout, cursor, and step badge.
  const compactElements = buildFocusElements(
    flatDoc,
    { h: 0.18, w: 0.25, x: 0.12, y: 0.2 },
    16 / 9,
    '#10b981',
    { stepNumber: 2, x: 0.24, y: 0.29 }
  )
  assert.deepEqual(
    compactElements.map((el) => el.type),
    ['spotlight', 'callout', 'cursor', 'badge']
  )

  // Medium focus (>= 0.22 area) skips the 2x magnifier callout and keeps spotlight only.
  const mediumElements = buildFocusElements(
    flatDoc,
    { h: 0.5, w: 0.6, x: 0.15, y: 0.15 },
    16 / 9,
    '#10b981'
  )
  assert.deepEqual(
    mediumElements.map((el) => el.type),
    ['spotlight']
  )

  // Device mockup templates return no flat overlay elements.
  const laptop = getDesignTemplate('layout-laptop-launch')!
  const deviceDoc = laptop.build({ headline: 'New Analytics', screenshot })
  assert.deepEqual(
    buildFocusElements(deviceDoc, { h: 0.18, w: 0.25, x: 0.12, y: 0.2 }, 16 / 9, '#10b981'),
    []
  )
})

test('layout-before-after template and workflowRenderRequestSchema support multi-shot sequences and comparisons', () => {
  const beforeAfter = getDesignTemplate('layout-before-after')
  assert.ok(beforeAfter)
  const doc = beforeAfter.build({
    baselineScreenshot: 'asset:00000000-0000-4000-8000-000000000001',
    headline: 'Before & After Redesign',
    screenshot: 'asset:00000000-0000-4000-8000-000000000002',
  })
  assert.equal(doc.image.src, 'asset:00000000-0000-4000-8000-000000000002')
  assert.ok(
    doc.overlays.some(
      (overlay) =>
        overlay.id === 'before-baseline-inset' &&
        overlay.src === 'asset:00000000-0000-4000-8000-000000000001'
    ),
    'before-after template includes baseline comparison image overlay'
  )

  const parsed = workflowRenderRequestSchema.parse({
    baselineAssetId: 'asset_prev',
    campaignId: 'cmp_1',
    captureAssetId: 'asset_curr',
    clickPoint: { stepNumber: 3, x: 0.42, y: 0.55 },
    headline: 'Redesigned Billing',
    nodeId: 'render_1',
    organizationId: 'org_1',
    part: 5,
    runId: 'run_1',
    templateIds: ['layout-before-after'],
  })
  assert.equal(parsed.part, 5)
  assert.equal(parsed.baselineAssetId, 'asset_prev')
  assert.throws(() =>
    workflowRenderRequestSchema.parse({
      campaignId: 'cmp_1',
      captureAssetId: 'asset_curr',
      headline: 'Overflow',
      nodeId: 'render_1',
      organizationId: 'org_1',
      part: 12,
      runId: 'run_1',
      templateIds: ['layout-before-after'],
    })
  )
})
