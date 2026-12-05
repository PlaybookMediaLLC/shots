import { randomInt } from 'node:crypto'
import { expect, test, waitForHydration, type Page, type TestInfo } from './framework'

// Every assertion in this spec requires zero runtime errors, zero hydration
// mismatches, and zero same-origin 5xx responses.
test.use({ allowRuntimeErrors: false, allowServerErrors: false })

type RoutePerformanceBudget = {
  /** Cumulative Layout Shift upper bound (Core Web Vitals "good" is <= 0.1). */
  maxCls?: number
  /** DOMContentLoaded upper bound in ms. */
  maxDomContentLoadedMs: number
  /** First Contentful Paint upper bound in ms. */
  maxFcpMs: number
  /** Max total transferred JS bytes for same-origin scripts on this navigation. */
  maxJsTransferBytes: number
  /** Full load event upper bound in ms. */
  maxLoadMs: number
  /** Time to First Byte upper bound in ms. */
  maxTtfbMs: number
}

type RoutePerformanceReport = {
  cls: number
  domContentLoadedMs: number
  fcpMs: number
  finalPath: string
  jsTransferBytes: number
  loadMs: number
  path: string
  ttfbMs: number
}

type EndpointLatencyBudget = {
  maxMedianMs: number
  maxSingleMs: number
}

type EndpointLatencyReport = {
  maxMs: number
  medianMs: number
  name: string
  samplesMs: number[]
}

async function installWebVitalsObserver(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const win = window as unknown as { __shotsCls?: number }
    win.__shotsCls = 0
    if (typeof PerformanceObserver === 'undefined') return
    try {
      const observer = new PerformanceObserver((list) => {
        for (const entry of list.getEntries()) {
          const shift = entry as PerformanceEntry & {
            hadRecentInput?: boolean
            value?: number
          }
          if (!shift.hadRecentInput && typeof shift.value === 'number') {
            win.__shotsCls = (win.__shotsCls ?? 0) + shift.value
          }
        }
      })
      observer.observe({ buffered: true, type: 'layout-shift' })
    } catch {
      // Layout shift observer unsupported in older engines; leave CLS at 0.
    }
  })
}

async function measureRoutePerformance(
  page: Page,
  path: string,
  budget: RoutePerformanceBudget
): Promise<RoutePerformanceReport> {
  const response = await page.goto(path, { waitUntil: 'load' })
  expect(response?.status(), `${path} returned unexpected HTTP status`).toBeLessThan(400)
  await waitForHydration(page)

  // Verify the route landed on the intended page (allowing an optional locale prefix)
  // rather than silently redirecting to /sign-in or an error route.
  const finalPath = new URL(page.url()).pathname
  const normalizedPath = path.replace(/\/+$/, '') || '/'
  const matchesTarget =
    finalPath === normalizedPath ||
    new RegExp(
      `^/[a-z]{2}(?:-[A-Z]{2})?${normalizedPath.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`
    ).test(finalPath)
  expect(matchesTarget, `${path} unexpectedly redirected to ${finalPath}`).toBe(true)

  // Wait until both NavigationTiming.loadEventEnd and first-contentful-paint are populated.
  await page.waitForFunction(() => {
    const nav = performance.getEntriesByType('navigation')[0] as
      PerformanceNavigationTiming | undefined
    const fcp = performance
      .getEntriesByType('paint')
      .find((entry) => entry.name === 'first-contentful-paint')
    return Boolean(nav && nav.loadEventEnd > 0 && fcp)
  })

  const metrics = await page.evaluate(() => {
    const nav = performance.getEntriesByType('navigation')[0] as
      PerformanceNavigationTiming | undefined
    const fcpEntry = performance
      .getEntriesByType('paint')
      .find((entry) => entry.name === 'first-contentful-paint')
    const origin = window.location.origin
    const jsTransferBytes = (
      performance.getEntriesByType('resource') as PerformanceResourceTiming[]
    )
      .filter((entry) => {
        if (entry.initiatorType !== 'script' && !entry.name.endsWith('.js')) return false
        try {
          return new URL(entry.name).origin === origin
        } catch {
          return false
        }
      })
      .reduce((sum, entry) => sum + (entry.transferSize || entry.encodedBodySize || 0), 0)
    const win = window as unknown as { __shotsCls?: number }
    return {
      cls: Number((win.__shotsCls ?? 0).toFixed(4)),
      domContentLoadedMs: nav ? Math.round(nav.domContentLoadedEventEnd - nav.startTime) : -1,
      fcpMs: fcpEntry ? Math.round(fcpEntry.startTime) : -1,
      hasNav: Boolean(nav && nav.loadEventEnd > 0),
      jsTransferBytes,
      loadMs: nav ? Math.round(nav.loadEventEnd - nav.startTime) : -1,
      ttfbMs: nav ? Math.round(nav.responseStart - nav.startTime) : -1,
    }
  })

  expect(metrics.hasNav, `${path} missing completed NavigationTiming entry`).toBe(true)
  expect(metrics.loadMs, `${path} loadEventEnd must be positive`).toBeGreaterThan(0)
  expect(metrics.fcpMs, `${path} missing first-contentful-paint entry`).toBeGreaterThanOrEqual(0)

  const report: RoutePerformanceReport = {
    cls: metrics.cls,
    domContentLoadedMs: metrics.domContentLoadedMs,
    fcpMs: metrics.fcpMs,
    finalPath,
    jsTransferBytes: metrics.jsTransferBytes,
    loadMs: metrics.loadMs,
    path,
    ttfbMs: metrics.ttfbMs,
  }

  expect(
    report.ttfbMs,
    `${path} TTFB ${report.ttfbMs}ms > ${budget.maxTtfbMs}ms`
  ).toBeLessThanOrEqual(budget.maxTtfbMs)
  expect(
    report.domContentLoadedMs,
    `${path} DOMContentLoaded ${report.domContentLoadedMs}ms > ${budget.maxDomContentLoadedMs}ms`
  ).toBeLessThanOrEqual(budget.maxDomContentLoadedMs)
  expect(
    report.loadMs,
    `${path} load ${report.loadMs}ms > ${budget.maxLoadMs}ms`
  ).toBeLessThanOrEqual(budget.maxLoadMs)
  expect(report.fcpMs, `${path} FCP ${report.fcpMs}ms > ${budget.maxFcpMs}ms`).toBeLessThanOrEqual(
    budget.maxFcpMs
  )
  if (budget.maxCls !== undefined) {
    expect(report.cls, `${path} CLS ${report.cls} > ${budget.maxCls}`).toBeLessThanOrEqual(
      budget.maxCls
    )
  }
  expect(
    report.jsTransferBytes,
    `${path} must report positive same-origin JS transfer bytes`
  ).toBeGreaterThan(0)
  expect(
    report.jsTransferBytes,
    `${path} JS transfer ${report.jsTransferBytes}B > ${budget.maxJsTransferBytes}B`
  ).toBeLessThanOrEqual(budget.maxJsTransferBytes)

  return report
}

async function measureEndpointLatency(
  name: string,
  samples: number,
  budget: EndpointLatencyBudget,
  run: () => Promise<void>
): Promise<EndpointLatencyReport> {
  // Warm up connection / JIT / route cache before sampling.
  await run()
  const samplesMs: number[] = []
  for (let i = 0; i < samples; i++) {
    const start = performance.now()
    await run()
    samplesMs.push(Math.round(performance.now() - start))
  }
  const sorted = [...samplesMs].sort((a, b) => a - b)
  const medianMs = sorted[Math.floor(sorted.length / 2)] ?? 0
  const maxMs = sorted.at(-1) ?? 0
  const report: EndpointLatencyReport = { maxMs, medianMs, name, samplesMs }

  expect(
    report.medianMs,
    `${name} median ${report.medianMs}ms > ${budget.maxMedianMs}ms`
  ).toBeLessThanOrEqual(budget.maxMedianMs)
  expect(
    report.maxMs,
    `${name} max ${report.maxMs}ms > ${budget.maxSingleMs}ms`
  ).toBeLessThanOrEqual(budget.maxSingleMs)
  return report
}

async function attachPerformanceReport(
  testInfo: TestInfo,
  payload: Record<string, unknown>
): Promise<void> {
  await testInfo.attach('performance-budgets.json', {
    body: JSON.stringify(payload, null, 2),
    contentType: 'application/json',
  })
}

test(
  'critical public and platform routes stay within load, Web Vitals, and JS transfer budgets',
  { tag: '@smoke' },
  async ({ page, startWorkspace }, testInfo) => {
    await installWebVitalsObserver(page)

    const reports: RoutePerformanceReport[] = []

    // 1. Public marketing landing page (before sign-in; measured baseline: 445 KB JS transfer).
    reports.push(
      await measureRoutePerformance(page, '/landing', {
        maxCls: 0.15,
        maxDomContentLoadedMs: 4_000,
        maxFcpMs: 3_500,
        maxJsTransferBytes: 750_000,
        maxLoadMs: 6_000,
        maxTtfbMs: 2_000,
      })
    )

    // 2. Authenticated platform workspace routes (measured baseline: 698 KB – 1,144 KB JS transfer).
    await startWorkspace({ plan: 'pro' })
    for (const path of ['/home', '/publish', '/library', '/settings']) {
      reports.push(
        await measureRoutePerformance(page, path, {
          maxCls: 0.15,
          maxDomContentLoadedMs: 4_500,
          maxFcpMs: 4_000,
          maxJsTransferBytes: 1_600_000,
          maxLoadMs: 7_000,
          maxTtfbMs: 2_500,
        })
      )
    }

    // 3. Screenshot editor route (measured baseline: 1,143 KB JS transfer;
    // client-hydrated canvas uses the Core Web Vitals non-poor CLS ceiling of 0.25).
    reports.push(
      await measureRoutePerformance(page, '/editor', {
        maxCls: 0.25,
        maxDomContentLoadedMs: 6_000,
        maxFcpMs: 5_000,
        maxJsTransferBytes: 1_800_000,
        maxLoadMs: 9_000,
        maxTtfbMs: 2_500,
      })
    )

    await attachPerformanceReport(testInfo, { routes: reports })
  }
)

test(
  'hot API and tRPC endpoints stay within median and peak latency budgets and reject bad inputs fast',
  { tag: '@smoke' },
  async ({ baseURL, page, playwright, startWorkspace }, testInfo) => {
    await startWorkspace({ plan: 'pro' })
    const reports: EndpointLatencyReport[] = []

    reports.push(
      await measureEndpointLatency(
        'GET /api/health',
        5,
        { maxMedianMs: 200, maxSingleMs: 500 },
        async () => {
          const res = await page.request.get('/api/health')
          expect(res.status()).toBe(200)
        }
      )
    )

    reports.push(
      await measureEndpointLatency(
        'GET /api/v1/bootstrap',
        5,
        { maxMedianMs: 700, maxSingleMs: 1_500 },
        async () => {
          const res = await page.request.get('/api/v1/bootstrap')
          expect(res.status()).toBe(200)
        }
      )
    )

    reports.push(
      await measureEndpointLatency(
        'tRPC workspace.listMine',
        5,
        { maxMedianMs: 700, maxSingleMs: 1_500 },
        async () => {
          const res = await page.request.get('/api/trpc/workspace.listMine')
          expect(res.status()).toBe(200)
        }
      )
    )

    const projectListInput = encodeURIComponent(JSON.stringify({ json: { limit: 24 } }))
    reports.push(
      await measureEndpointLatency(
        'tRPC project.list',
        5,
        { maxMedianMs: 700, maxSingleMs: 1_500 },
        async () => {
          const res = await page.request.get(`/api/trpc/project.list?input=${projectListInput}`)
          expect(res.status()).toBe(200)
        }
      )
    )

    // Negative control 1: unbounded limit fails fast at validation (400), never 500 or full-table scan.
    reports.push(
      await measureEndpointLatency(
        'GET /api/v1/content-drafts?limit=999999 (validation reject)',
        5,
        { maxMedianMs: 400, maxSingleMs: 1_000 },
        async () => {
          const res = await page.request.get('/api/v1/content-drafts?limit=999999')
          expect(res.status()).toBe(400)
        }
      )
    )

    // Negative control 2: unauthenticated API request fails fast with 401 and no stack trace.
    const anonRequest = await playwright.request.newContext({
      baseURL: baseURL ?? 'http://localhost:3000',
      extraHTTPHeaders: {
        'x-forwarded-for': `10.${randomInt(256)}.${randomInt(256)}.${randomInt(1, 255)}`,
      },
    })
    try {
      reports.push(
        await measureEndpointLatency(
          'GET /api/v1/bootstrap (unauthenticated)',
          5,
          { maxMedianMs: 350, maxSingleMs: 800 },
          async () => {
            const res = await anonRequest.get('/api/v1/bootstrap')
            expect(res.status()).toBe(401)
            const body = await res.text()
            expect(body).not.toMatch(/at\s+\w+\s+\(|stack/i)
          }
        )
      )
    } finally {
      await anonRequest.dispose()
    }

    await attachPerformanceReport(testInfo, { endpoints: reports })
  }
)
