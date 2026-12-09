import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { after, afterEach, before, test } from 'node:test'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { jsx } from 'react/jsx-runtime'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { TRPCClient } from '@trpc/client'
import type { AppRouter } from '../lib/trpc/router'

const { JSDOM } = createRequire(import.meta.url)('jsdom')
const dom = new JSDOM('<!doctype html><html><body></body></html>', {
  url: 'http://localhost:3011/library?view=brand',
})
const pendingTimers = new Set<ReturnType<typeof setTimeout>>()
const scheduleTimer = (fn: () => void): number => {
  const id = setTimeout(() => {
    pendingTimers.delete(id)
    fn()
  }, 0)
  pendingTimers.add(id)
  return id as unknown as number
}
const cancelTimer = (id: number) => {
  const handle = id as unknown as ReturnType<typeof setTimeout>
  clearTimeout(handle)
  pendingTimers.delete(handle)
}

dom.window.requestIdleCallback = (callback: () => void) => scheduleTimer(callback)
dom.window.cancelIdleCallback = cancelTimer

const browser: Record<string, unknown> = {
  window: dom.window,
  self: dom.window,
  document: dom.window.document,
  fetch: async () =>
    new Response(JSON.stringify(null), {
      status: 200,
      headers: { 'content-type': 'application/json' },
    }),
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  HTMLButtonElement: dom.window.HTMLButtonElement,
  SVGElement: dom.window.SVGElement,
  Node: dom.window.Node,
  NodeFilter: dom.window.NodeFilter,
  Event: dom.window.Event,
  CustomEvent: dom.window.CustomEvent,
  FocusEvent: dom.window.FocusEvent,
  MouseEvent: dom.window.MouseEvent,
  KeyboardEvent: dom.window.KeyboardEvent,
  MutationObserver: dom.window.MutationObserver,
  DOMRect: dom.window.DOMRect,
  ResizeObserver: class ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  },
  getComputedStyle: dom.window.getComputedStyle.bind(dom.window),
  requestAnimationFrame: (callback: FrameRequestCallback) =>
    scheduleTimer(() => callback(Date.now())),
  cancelAnimationFrame: cancelTimer,
  requestIdleCallback: (callback: () => void) => scheduleTimer(callback),
  cancelIdleCallback: cancelTimer,
  IS_REACT_ACT_ENVIRONMENT: true,
}
const originals: Record<string, PropertyDescriptor | undefined> = {}
for (const [key, value] of Object.entries(browser)) {
  originals[key] = Object.getOwnPropertyDescriptor(globalThis, key)
  Object.defineProperty(globalThis, key, { configurable: true, writable: true, value })
}

let ui: {
  BrandAssets: typeof import('../components/platform-hub/BrandAssets').BrandAssets
  TRPCProvider: typeof import('../lib/trpc/react').TRPCProvider
  useBrandKits: typeof import('../lib/brand/library').useBrandKits
}

const roots: { container: HTMLDivElement; root: Root }[] = []

function sampleKit(id: string, name: string) {
  return {
    id,
    name,
    status: 'PUBLISHED',
    version: 2,
    publishedAt: new Date('2026-12-01T00:00:00Z'),
    definition: {
      colors: {
        background: '#0b1020',
        foreground: '#f8fafc',
        accent: '#6d5dfc',
        palette: ['#22d3ee'],
      },
      fonts: { heading: 'Inter', body: 'Inter' },
      logos: [],
    },
  }
}

function makeTrpcClient(handlers: {
  archive?: (input: { id: string }) => Promise<unknown>
  list: () => Promise<{ brandKits: ReturnType<typeof sampleKit>[]; canManage: boolean }>
}): TRPCClient<AppRouter> {
  return {
    brandKit: {
      list: { query: handlers.list },
      archive: {
        mutate: handlers.archive ?? (async () => ({ ok: true })),
      },
    },
  } as unknown as TRPCClient<AppRouter>
}

function mountBrandAssets(client: TRPCClient<AppRouter>) {
  const container = dom.window.document.createElement('div')
  dom.window.document.body.appendChild(container)
  const root = createRoot(container)
  roots.push({ container, root })
  const queryClient = new QueryClient()
  act(() => {
    root.render(
      jsx(QueryClientProvider, {
        client: queryClient,
        children: jsx(ui.TRPCProvider, {
          queryClient,
          trpcClient: client,
          children: jsx(ui.BrandAssets, {}),
        }),
      })
    )
  })
  return container
}

before(async () => {
  const [brandAssets, trpc, brandLibrary] = await Promise.all([
    import('../components/platform-hub/BrandAssets'),
    import('../lib/trpc/react'),
    import('../lib/brand/library'),
  ])
  ui = {
    BrandAssets: brandAssets.BrandAssets,
    TRPCProvider: trpc.TRPCProvider,
    useBrandKits: brandLibrary.useBrandKits,
  }
})

afterEach(() => {
  while (roots.length > 0) {
    const entry = roots.pop()!
    act(() => entry.root.unmount())
    entry.container.remove()
  }
  for (const timer of pendingTimers) clearTimeout(timer)
  pendingTimers.clear()
  ui.useBrandKits.setState({ canManage: false, error: null, kits: [], loading: false })
})

after(() => {
  for (const key of Object.keys(browser)) {
    if (key in originals && originals[key]) Object.defineProperty(globalThis, key, originals[key]!)
    else delete (globalThis as Record<string, unknown>)[key]
  }
  dom.window.close()
})

test('BrandAssets shows loading before initial settle, hides edit controls for viewers, and exposes disambiguated Edit/Delete for managers', async () => {
  let resolveList!: (val: { brandKits: ReturnType<typeof sampleKit>[]; canManage: boolean }) => void
  const listPromise = new Promise<{
    brandKits: ReturnType<typeof sampleKit>[]
    canManage: boolean
  }>((resolve) => {
    resolveList = resolve
  })
  const container = mountBrandAssets(makeTrpcClient({ list: () => listPromise }))

  // Cold load shows loading status instead of flashing EmptyState.
  assert.match(container.textContent ?? '', /Loading brand kits/)
  assert.doesNotMatch(container.textContent ?? '', /No brand kits yet/)

  await act(async () => {
    resolveList({
      brandKits: [sampleKit('k1', 'Acme Light'), sampleKit('k2', 'Acme Dark')],
      canManage: false,
    })
    await Promise.resolve()
  })

  // Read-only viewer sees kits and Brand settings, never New/Edit/Delete buttons.
  assert.match(container.textContent ?? '', /Acme Light/)
  assert.match(container.textContent ?? '', /Acme Dark/)
  assert.equal(container.querySelector('button[aria-label="Edit Acme Light"]'), null)
  assert.equal(container.querySelector('button[aria-label="Delete Acme Light"]'), null)
  assert.doesNotMatch(container.textContent ?? '', /New brand kit/)

  // Manager sees disambiguated Edit/Delete labels for each kit.
  act(() => {
    ui.useBrandKits.setState({ canManage: true })
  })
  assert.ok(container.querySelector('button[aria-label="Edit Acme Light"]'))
  assert.ok(container.querySelector('button[aria-label="Delete Acme Light"]'))
  assert.ok(container.querySelector('button[aria-label="Edit Acme Dark"]'))
  assert.ok(container.querySelector('button[aria-label="Delete Acme Dark"]'))
})

test('BrandAssets guards delete against double-click, closes dialog on archive success even if reload fails, and clears dialog on canManage revocation', async () => {
  let archiveCalls = 0
  let resolveArchive!: () => void
  let failNextList = false
  const client = makeTrpcClient({
    list: async () => {
      if (failNextList) throw new Error('Network hiccup')
      return {
        brandKits: [sampleKit('k1', 'Acme Brand')],
        canManage: true,
      }
    },
    archive: () => {
      archiveCalls += 1
      return new Promise<void>((resolve) => {
        resolveArchive = resolve
      })
    },
  })

  const container = mountBrandAssets(client)
  await act(async () => {
    await Promise.resolve()
  })

  // Open delete dialog -> revoke canManage -> re-grant canManage: old dialog must NOT resurrect.
  const deleteTrigger = container.querySelector(
    'button[aria-label="Delete Acme Brand"]'
  ) as HTMLButtonElement | null
  assert.ok(deleteTrigger)
  act(() => {
    deleteTrigger.click()
  })
  assert.match(dom.window.document.body.textContent ?? '', /Delete Acme Brand\?/)

  act(() => {
    ui.useBrandKits.setState({ canManage: false })
  })
  assert.doesNotMatch(dom.window.document.body.textContent ?? '', /Delete Acme Brand\?/)

  act(() => {
    ui.useBrandKits.setState({ canManage: true })
  })
  assert.doesNotMatch(dom.window.document.body.textContent ?? '', /Delete Acme Brand\?/)

  // Re-open delete dialog and trigger two synchronous clicks before archive resolves.
  const deleteAgain = container.querySelector(
    'button[aria-label="Delete Acme Brand"]'
  ) as HTMLButtonElement | null
  assert.ok(deleteAgain)
  act(() => {
    deleteAgain.click()
  })
  const confirmButton = Array.from(
    dom.window.document.body.querySelectorAll('button') as NodeListOf<HTMLButtonElement>
  ).find((btn) => btn.textContent?.trim() === 'Delete brand kit')
  assert.ok(confirmButton)

  failNextList = true
  act(() => {
    confirmButton.click()
    confirmButton.click()
  })
  assert.equal(archiveCalls, 1)

  await act(async () => {
    resolveArchive()
    await Promise.resolve()
    await Promise.resolve()
  })

  // Dialog closes cleanly and deleted kit is removed even though background reload threw.
  assert.doesNotMatch(dom.window.document.body.textContent ?? '', /Delete Acme Brand\?/)
  assert.equal(ui.useBrandKits.getState().kits.length, 0)
})

test('BrandAssets renders alert banner with working Retry button when initial load fails', async () => {
  let attempts = 0
  const client = makeTrpcClient({
    list: async () => {
      attempts += 1
      if (attempts === 1) throw new Error('Brand API unavailable')
      return { brandKits: [sampleKit('k1', 'Recovered Kit')], canManage: true }
    },
  })

  const container = mountBrandAssets(client)
  await act(async () => {
    await Promise.resolve()
    await Promise.resolve()
  })

  const alertEl = container.querySelector('[role="alert"]')
  assert.ok(alertEl)
  assert.match(alertEl.textContent ?? '', /Brand API unavailable/)
  const retryBtn = alertEl.querySelector('button')
  assert.ok(retryBtn)

  await act(async () => {
    retryBtn.click()
    await Promise.resolve()
    await Promise.resolve()
  })

  assert.match(container.textContent ?? '', /Recovered Kit/)
})
