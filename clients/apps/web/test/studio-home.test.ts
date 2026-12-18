import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createTRPCClient, httpBatchLink } from '@trpc/client'
import { NextIntlClientProvider } from 'next-intl'
import superjson from 'superjson'
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { after, afterEach, before, test } from 'node:test'
import { act, createElement, useEffect } from 'react'
import { jsx } from 'react/jsx-runtime'
import type { Root } from 'react-dom/client'
import { POST_COLUMN_MEASURE_PX } from '@/components/drafts/layout'
import { buildHomeStarterCards } from '@/components/platform-hub/StarterArt'
import { TRPCProvider } from '@/lib/trpc/react'
import type { AppRouter } from '@/lib/trpc/router'
import {
  consumePendingEditorImage,
  parseCaptureUrl,
  setPendingEditorImage,
} from '@/lib/platform/editor-handoff'
import {
  areaDefaultMode,
  parseWorkspaceMode,
  readWorkspaceMode,
  resetWorkspaceModeMemoryForTests,
  useWorkspaceMode,
  WORKSPACE_MODE_STORAGE_KEY,
  workspaceModeSchema,
  writeWorkspaceMode,
} from '@/lib/platform/workspace-mode'

const { JSDOM } = createRequire(import.meta.url)('jsdom')
const dom = new JSDOM('<!doctype html><html><body></body></html>', { url: 'http://localhost' })
const originals = Object.getOwnPropertyDescriptors(globalThis)
const browser = {
  window: dom.window,
  self: dom.window,
  location: dom.window.location,
  document: dom.window.document,
  navigator: dom.window.navigator,
  sessionStorage: dom.window.sessionStorage,
  getComputedStyle: dom.window.getComputedStyle.bind(dom.window),
  ResizeObserver: class ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  },
  requestAnimationFrame: (callback: (time: number) => void) =>
    setTimeout(() => callback(Date.now()), 0),
  cancelAnimationFrame: (id: ReturnType<typeof setTimeout>) => clearTimeout(id),
  ...Object.fromEntries(
    [
      'Element',
      'HTMLElement',
      'HTMLInputElement',
      'SVGElement',
      'Event',
      'CustomEvent',
      'FocusEvent',
      'KeyboardEvent',
      'MouseEvent',
      'StorageEvent',
      'Node',
      'NodeFilter',
      'DocumentFragment',
      'MutationObserver',
    ]
      .filter((name) => name in dom.window)
      .map((name) => [name, dom.window[name]])
  ),
  IS_REACT_ACT_ENVIRONMENT: true,
}

let createRootFn: typeof import('react-dom/client').createRoot
const roots: Array<{ container: HTMLDivElement; root: Root }> = []

before(async () => {
  Object.defineProperties(globalThis, Object.getOwnPropertyDescriptors(browser))
  createRootFn = (await import('react-dom/client')).createRoot
})

afterEach(() => {
  while (roots.length > 0) {
    const entry = roots.pop()!
    act(() => entry.root.unmount())
    entry.container.remove()
  }
  dom.window.localStorage.clear()
  resetWorkspaceModeMemoryForTests()
  setPendingEditorImage(null)
})

after(() => {
  for (const key of Object.keys(browser)) {
    if (key in originals) Object.defineProperty(globalThis, key, originals[key]!)
    else delete (globalThis as Record<string, unknown>)[key]
  }
  dom.window.close()
})

function memoryStorage(initial: Record<string, string> = {}) {
  const store = new Map(Object.entries(initial))
  return {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => {
      store.set(key, value)
    },
  }
}

test('workspaceModeSchema and parseWorkspaceMode only accept studio and launches', () => {
  assert.equal(workspaceModeSchema.parse('studio'), 'studio')
  assert.equal(workspaceModeSchema.parse('launches'), 'launches')
  assert.equal(workspaceModeSchema.safeParse('audience').success, false)
  assert.equal(parseWorkspaceMode('launches'), 'launches')
  assert.equal(parseWorkspaceMode('bogus'), 'studio')
  assert.equal(parseWorkspaceMode(undefined), 'studio')
})

test('areaDefaultMode maps mode-owned routes and preserves mode on shared routes', () => {
  assert.equal(areaDefaultMode('create'), 'studio')
  assert.equal(areaDefaultMode('library'), 'studio')
  assert.equal(areaDefaultMode('publish'), 'studio')
  assert.equal(areaDefaultMode('campaigns'), 'launches')
  assert.equal(areaDefaultMode('automate'), 'launches')
  assert.equal(areaDefaultMode('home'), null)
  assert.equal(areaDefaultMode('settings'), null)
  assert.equal(areaDefaultMode('activity'), null)
  assert.equal(areaDefaultMode(undefined), null)
})

test('readWorkspaceMode caches default storage, isolates custom storage, and tolerates errors', () => {
  const storage = memoryStorage()
  assert.equal(readWorkspaceMode(storage), null)

  writeWorkspaceMode('launches', storage)
  assert.equal(storage.getItem(WORKSPACE_MODE_STORAGE_KEY), 'launches')
  assert.equal(readWorkspaceMode(storage), 'launches')

  storage.setItem(WORKSPACE_MODE_STORAGE_KEY, 'corrupted')
  assert.equal(readWorkspaceMode(storage), null)

  // Setting default memoryMode must never leak into an explicit failing/null storage read.
  writeWorkspaceMode('launches')
  const throwing = {
    getItem: () => {
      throw new Error('SecurityError')
    },
    setItem: () => {
      throw new Error('QuotaExceededError')
    },
  }
  assert.equal(readWorkspaceMode(throwing), null)
  assert.equal(readWorkspaceMode(null), null)
  assert.doesNotThrow(() => writeWorkspaceMode('studio', throwing))
})

test('useWorkspaceMode reacts once per write, respects campaignsEnabled, and honors route ownership', () => {
  let commits = 0

  function Probe({
    area,
    campaignsEnabled,
    onCommit,
  }: {
    area?: 'home' | 'campaigns' | 'library'
    campaignsEnabled: boolean
    onCommit: () => void
  }) {
    const [mode, setMode] = useWorkspaceMode(campaignsEnabled, area)
    useEffect(() => {
      onCommit()
    })
    return createElement(
      'div',
      null,
      createElement('span', { 'data-mode': mode }, mode),
      createElement('button', { onClick: () => setMode('launches'), type: 'button' }, 'Launches')
    )
  }

  const container = document.createElement('div')
  document.body.appendChild(container)
  const root = createRootFn(container)
  roots.push({ container, root })
  const recordCommit = () => {
    commits += 1
  }

  act(() => {
    root.render(
      createElement(Probe, { area: 'home', campaignsEnabled: true, onCommit: recordCommit })
    )
  })
  const span = () => container.querySelector('span')?.getAttribute('data-mode')
  const launchesBtn = () => container.querySelector('button')!
  assert.equal(span(), 'studio')
  const beforeSwitch = commits

  // Switching to launches notifies once and updates immediately.
  act(() => {
    launchesBtn().click()
  })
  assert.equal(span(), 'launches')
  assert.equal(commits, beforeSwitch + 1)

  // No-op write does not trigger an extra render.
  act(() => {
    launchesBtn().click()
  })
  assert.equal(commits, beforeSwitch + 1)

  // A studio-owned route overrides stored launches mode.
  act(() => {
    root.render(
      createElement(Probe, { area: 'library', campaignsEnabled: true, onCommit: recordCommit })
    )
  })
  assert.equal(span(), 'studio')

  // When campaigns are disabled, mode is always forced to studio.
  act(() => {
    root.render(
      createElement(Probe, { area: 'home', campaignsEnabled: false, onCommit: recordCommit })
    )
  })
  assert.equal(span(), 'studio')
  act(() => {
    launchesBtn().click()
  })
  assert.equal(span(), 'studio')
})

test('pending editor File handoff requires matching nonce and clears stale entries', () => {
  assert.equal(consumePendingEditorImage('any'), null)
  const file = new File([new Uint8Array([137, 80, 78, 71])], 'hero.png', { type: 'image/png' })
  const id = setPendingEditorImage({ file, name: 'hero' })
  assert.ok(id)

  // Wrong nonce clears the stale image without returning it.
  assert.equal(consumePendingEditorImage('wrong-nonce'), null)
  assert.equal(consumePendingEditorImage(id), null)

  // Matching nonce consumes the File once and clears itself.
  const id2 = setPendingEditorImage({ file, name: 'hero' })
  const consumed = consumePendingEditorImage(id2)
  assert.ok(consumed)
  assert.equal(consumed.file, file)
  assert.equal(consumed.name, 'hero')
  assert.equal(consumePendingEditorImage(id2), null)
})

test('parseCaptureUrl handles public web URLs, query/hash bare domains, and rejects prompts, versions, files, credentials, and local hosts', () => {
  assert.equal(parseCaptureUrl('https://acme.com/pricing'), 'https://acme.com/pricing')
  assert.equal(parseCaptureUrl('http://example.org'), 'http://example.org/')
  assert.equal(parseCaptureUrl('shots.app/features'), 'https://shots.app/features')
  assert.equal(parseCaptureUrl('acme.com?tab=pricing'), 'https://acme.com/?tab=pricing')
  assert.equal(parseCaptureUrl('acme.com#hero'), 'https://acme.com/#hero')
  assert.equal(parseCaptureUrl('Make a dark hero shot for v2.4'), null)
  assert.equal(parseCaptureUrl('v2.4'), null)
  assert.equal(parseCaptureUrl('v2.4.0'), null)
  assert.equal(parseCaptureUrl('Next.js'), null)
  assert.equal(parseCaptureUrl('hero.png'), null)
  assert.equal(parseCaptureUrl('127.0.0.1'), null)
  assert.equal(parseCaptureUrl('https://user:pass@acme.com'), null)
  assert.equal(parseCaptureUrl('javascript:alert(1)'), null)
  assert.equal(parseCaptureUrl('ftp://files.example.com'), null)
  assert.equal(parseCaptureUrl('app.localhost'), null)
  assert.equal(parseCaptureUrl('   '), null)
})

test('buildHomeStarterCards orders Studio vs Launches starters, enforces RBAC, and gates free-plan routes', () => {
  const studioCards = buildHomeStarterCards({
    campaignsEnabled: true,
    canCreateRelease: true,
    canEdit: true,
    canManageWorkflows: true,
    draftsEnabled: true,
    mode: 'studio',
    paidPlan: true,
  })
  assert.deepEqual(
    studioCards.map((card) => card.title),
    [
      'Create a visual',
      'Write a post',
      'Plan a campaign',
      'Turn releases into campaigns',
      'Browse all templates',
    ]
  )
  assert.equal(studioCards.find((card) => card.key === 'post')?.startsPost, true)
  assert.equal(
    studioCards.some((card) => card.pro),
    false
  )

  const launchCards = buildHomeStarterCards({
    campaignsEnabled: true,
    canCreateRelease: true,
    canEdit: true,
    canManageWorkflows: true,
    draftsEnabled: true,
    mode: 'launches',
    paidPlan: true,
  })
  assert.deepEqual(
    launchCards.map((card) => card.title),
    [
      'Prepare a release',
      'Turn releases into campaigns',
      'Write a post',
      'Create a visual',
      'Browse all templates',
    ]
  )

  const viewerCards = buildHomeStarterCards({
    campaignsEnabled: true,
    canCreateRelease: false,
    canEdit: false,
    canManageWorkflows: false,
    draftsEnabled: true,
    mode: 'studio',
    paidPlan: true,
  })
  assert.deepEqual(
    viewerCards.map((card) => card.title),
    ['Browse all templates']
  )

  const freeCards = buildHomeStarterCards({
    campaignsEnabled: true,
    canCreateRelease: true,
    canEdit: true,
    canManageWorkflows: true,
    draftsEnabled: true,
    mode: 'studio',
    paidPlan: false,
  })
  assert.deepEqual(
    freeCards.map((card) => card.key),
    ['visual', 'post', 'campaign', 'automate']
  )
  assert.equal(freeCards.find((card) => card.key === 'visual')?.pro, true)
  assert.equal(freeCards.find((card) => card.key === 'visual')?.href, '/upgrade?from=%2Fcreate')
  assert.equal(freeCards.find((card) => card.key === 'post')?.pro, undefined)
  assert.equal(freeCards.find((card) => card.key === 'automate')?.pro, true)
  assert.equal(freeCards.find((card) => card.key === 'automate')?.href, '/workflows')

  const noDraftsOrCampaigns = buildHomeStarterCards({
    campaignsEnabled: false,
    canCreateRelease: true,
    canEdit: true,
    canManageWorkflows: false,
    draftsEnabled: false,
    mode: 'studio',
    paidPlan: true,
  })
  assert.deepEqual(
    noDraftsOrCampaigns.map((card) => card.key),
    ['visual', 'templates']
  )

  const freeViewer = buildHomeStarterCards({
    campaignsEnabled: true,
    canCreateRelease: false,
    canEdit: false,
    canManageWorkflows: false,
    draftsEnabled: true,
    mode: 'launches',
    paidPlan: false,
  })
  assert.deepEqual(freeViewer, [])
})

test('POST_COLUMN_MEASURE_PX matches the 48rem composer measure', () => {
  assert.equal(POST_COLUMN_MEASURE_PX, 768)
})

test('WorkspaceNav and AnalyzeNav stay visible without data-area-tabs and preserve ?set scope', async () => {
  const [{ AppRouterContext }, { PathnameContext }, { AnalyzeNav, WorkspaceNav }] =
    await Promise.all([
      import('next/dist/shared/lib/app-router-context.shared-runtime'),
      import('next/dist/shared/lib/hooks-client-context.shared-runtime'),
      import('@/components/plan/WorkspaceNav'),
    ])
  const router = {
    back() {},
    bfcacheId: '',
    forward() {},
    prefetch() {},
    push() {},
    refresh() {},
    replace() {},
  }
  const container = dom.window.document.createElement('div')
  dom.window.document.body.appendChild(container)
  const root = createRootFn(container)
  roots.push({ container, root })

  act(() => {
    root.render(
      createElement(
        AppRouterContext.Provider,
        { value: router },
        createElement(
          PathnameContext.Provider,
          { value: '/publish/batches' },
          createElement(
            'div',
            null,
            createElement(WorkspaceNav, { active: 'batches', scope: '?set=brand-1' }),
            createElement(AnalyzeNav, { active: 'Overview', scope: '?set=brand-1' })
          )
        )
      )
    )
  })

  const publishNav = container.querySelector('nav[aria-label="Publish"]')
  assert.ok(publishNav)
  assert.equal(publishNav.hasAttribute('data-area-tabs'), false)
  const publishLinks = Array.from(publishNav.querySelectorAll('a')) as HTMLAnchorElement[]
  assert.equal(publishLinks.length, 8)
  for (const link of publishLinks) {
    assert.ok(link.getAttribute('href')?.endsWith('?set=brand-1'))
  }
  const activeLinks = publishLinks.filter((link) => link.getAttribute('aria-current') === 'page')
  assert.equal(activeLinks.length, 1)
  assert.equal(activeLinks[0]?.textContent, 'Bulk tools')

  const analyzeNav = container.querySelector('nav[aria-label="Analyze"]')
  assert.ok(analyzeNav)
  const secondaryLinks = Array.from(analyzeNav.querySelectorAll('a')) as HTMLAnchorElement[]
  assert.ok(secondaryLinks.length >= 3)
  assert.ok(secondaryLinks.every((link) => link.hasAttribute('data-secondary')))
})

test('StudioHomeHero validates uploads, surfaces URL errors, respects viewer canEdit=false, and avoids duplicate Launches CTAs', async () => {
  const originalFetch = globalThis.fetch
  const Module = createRequire(import.meta.url)('node:module') as {
    _load: (request: string, parent: unknown, isMain: boolean) => unknown
  }
  const originalLoad = Module._load
  // Node's CJS loader cannot resolve the ESM-only `facehash` package pulled in by Avatar.
  Module._load = function patchedLoad(request: string, parent: unknown, isMain: boolean) {
    if (request === 'facehash' || request.endsWith('.css')) {
      return { Facehash: () => null }
    }
    return originalLoad.call(this, request, parent, isMain)
  }

  const pushed: string[] = []
  const router = {
    back() {},
    bfcacheId: '',
    forward() {},
    prefetch() {},
    push(href: string) {
      pushed.push(href)
    },
    refresh() {},
    replace() {},
  }
  let queryClient: QueryClient | null = null

  try {
    const [{ AppRouterContext }, { PathnameContext }, { TRPCProvider }, { StudioHomeHero }] =
      await Promise.all([
        import('next/dist/shared/lib/app-router-context.shared-runtime'),
        import('next/dist/shared/lib/hooks-client-context.shared-runtime'),
        import('@/lib/trpc/react'),
        import('@/components/platform-hub/StudioHomeHero'),
      ])
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    queryClient.setQueryData(['editor-ai', 'status'], { copilot: false })
    const trpcClient = {
      editorAi: {
        status: {
          query: async () => ({ copilot: false }),
        },
      },
    } as unknown as import('@trpc/client').TRPCClient<import('@/lib/trpc/router').AppRouter>

    const container = dom.window.document.createElement('div')
    dom.window.document.body.appendChild(container)
    const root = createRootFn(container)
    roots.push({ container, root })

    const renderHero = (props: Parameters<typeof StudioHomeHero>[0]) => {
      act(() => {
        root.render(
          createElement(
            QueryClientProvider,
            { client: queryClient! },
            jsx(TRPCProvider, {
              children: createElement(
                AppRouterContext.Provider,
                { value: router },
                createElement(
                  PathnameContext.Provider,
                  { value: '/home' },
                  createElement(StudioHomeHero, props)
                )
              ),
              queryClient: queryClient!,
              trpcClient,
            })
          )
        )
      })
    }

    // 1. Studio mode with full edit permissions: drop/URL bar + 5 visual starters
    renderHero({
      campaignsEnabled: true,
      canCreateRelease: true,
      canEdit: true,
      canManageWorkflows: true,
      draftsEnabled: true,
      initialMode: 'studio',
      paidPlan: true,
    })

    const starterLinksAndButtons = container.querySelectorAll('.home-starters .home-starter')
    assert.equal(starterLinksAndButtons.length, 5)
    assert.ok(container.querySelector('[data-testid="more-studios-picker-trigger"]'))

    // Submitting non-URL text when AI is unavailable surfaces the alert instead of silently disabling Enter
    const urlInput = container.querySelector(
      'input[aria-label="Website URL to capture"]'
    ) as HTMLInputElement | null
    assert.ok(urlInput)
    act(() => {
      Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, 'value')!.set!.call(
        urlInput,
        'not a valid url'
      )
      urlInput.dispatchEvent(new dom.window.Event('input', { bubbles: true }))
    })
    const form = urlInput.closest('form')
    assert.ok(form)
    await act(async () => {
      form.dispatchEvent(new dom.window.Event('submit', { bubbles: true, cancelable: true }))
    })
    assert.match(
      container.querySelector('[role="alert"]')?.textContent ?? '',
      /Paste a full website URL/
    )

    // Valid URL capture posts to /api/screenshot and navigates with a pending image handoff
    globalThis.fetch = (async () =>
      new Response(new Uint8Array([137, 80, 78, 71]), {
        headers: { 'content-type': 'image/png' },
        status: 200,
      })) as typeof fetch
    act(() => {
      Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, 'value')!.set!.call(
        urlInput,
        'https://acme.com/pricing'
      )
      urlInput.dispatchEvent(new dom.window.Event('input', { bubbles: true }))
    })
    await act(async () => {
      form.dispatchEvent(new dom.window.Event('submit', { bubbles: true, cancelable: true }))
    })
    assert.ok(pushed.some((href) => href.startsWith('/editor?start=new&handoff=')))

    // 2. Viewer role (canEdit=false): no drop bar, no More studios picker, window drop is NOT intercepted
    renderHero({
      campaignsEnabled: true,
      canCreateRelease: false,
      canEdit: false,
      canManageWorkflows: false,
      draftsEnabled: true,
      initialMode: 'studio',
      paidPlan: true,
    })
    assert.equal(container.querySelector('input[type="file"]'), null)
    assert.equal(container.querySelector('[data-testid="more-studios-picker-trigger"]'), null)
    const dropEvent = new dom.window.Event('drop', { cancelable: true }) as Event & {
      dataTransfer?: { files: File[]; types: string[] }
    }
    dropEvent.dataTransfer = {
      files: [new File([new Uint8Array([137, 80, 78, 71])], 'shot.png', { type: 'image/png' })],
      types: ['Files'],
    }
    act(() => {
      dom.window.dispatchEvent(dropEvent)
    })
    assert.equal(dropEvent.defaultPrevented, false)

    // 3. Launches view for viewer without release:create: no duplicate Releases CTA
    renderHero({
      campaignsEnabled: true,
      canCreateRelease: false,
      canEdit: false,
      canManageWorkflows: false,
      draftsEnabled: true,
      initialMode: 'launches',
      paidPlan: true,
      releaseView: true,
    })
    const releaseLinks = (
      Array.from(container.querySelectorAll('a')) as HTMLAnchorElement[]
    ).filter((link) => link.getAttribute('href') === '/campaigns/releases')
    assert.equal(releaseLinks.length, 1)
    assert.equal(releaseLinks[0]?.textContent, 'Browse releases')
  } finally {
    Module._load = originalLoad
    globalThis.fetch = originalFetch
    queryClient?.clear()
  }
})

test('SettingsNav renders <=12 visible essentials, searches all sections, respects roles, and auto-expands More & Enterprise on active tucked routes', async () => {
  const [{ AppRouterContext }, { PathnameContext }, { SettingsNav }] = await Promise.all([
    import('next/dist/shared/lib/app-router-context.shared-runtime'),
    import('next/dist/shared/lib/hooks-client-context.shared-runtime'),
    import('@/components/settings/SettingsNav'),
  ])
  const router = {
    back() {},
    bfcacheId: '',
    forward() {},
    prefetch() {},
    push() {},
    refresh() {},
    replace() {},
  }
  const messages = {
    platformNavigation: {
      back: 'Back',
      leaveSettings: 'Leave settings',
    },
  }
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const container = dom.window.document.createElement('div')
  dom.window.document.body.appendChild(container)
  const root = createRootFn(container)
  roots.push({ container, root })

  const renderNav = (
    pathname: string,
    options: {
      collapsed?: boolean
      deniedPermissions?: readonly string[]
      founderHubConnected?: boolean
      role?: string
    } = {}
  ) => {
    const {
      collapsed = false,
      deniedPermissions = [],
      founderHubConnected = false,
      role = 'owner',
    } = options
    act(() => {
      root.render(
        jsx(QueryClientProvider, {
          children: jsx(NextIntlClientProvider, {
            children: createElement(
              AppRouterContext.Provider,
              { value: router },
              createElement(
                PathnameContext.Provider,
                { value: pathname },
                createElement(SettingsNav, {
                  collapsed,
                  deniedPermissions,
                  draftsEnabled: true,
                  founderHubConnected,
                  paidPlan: true,
                  role,
                })
              )
            ),
            locale: 'en',
            messages,
            timeZone: 'UTC',
          }),
          client: queryClient,
        })
      )
    })
  }

  const setSearch = (value: string) => {
    const input = container.querySelector(
      'input[aria-label="Search settings"]'
    ) as HTMLInputElement | null
    assert.ok(input)
    act(() => {
      Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, 'value')!.set!.call(
        input,
        value
      )
      input.dispatchEvent(new dom.window.Event('input', { bubbles: true }))
    })
    return input
  }

  try {
    // 1. On /settings (General), More & Enterprise starts collapsed, secondary rows stay unmounted, and <=12 essentials sit outside it.
    renderNav('/settings')
    const trigger = container.querySelector(
      '[data-testid="settings-more-trigger"]'
    ) as HTMLButtonElement | null
    assert.ok(trigger)
    assert.equal(trigger.getAttribute('aria-expanded'), 'false')
    assert.equal(
      container.querySelector('[data-slot="disclosure-content"]')?.getAttribute('data-state'),
      'closed'
    )
    assert.equal(container.querySelector('[data-slot="disclosure-content"] a'), null)
    const primarySectionLinks = Array.from(
      container.querySelectorAll('[data-testid="settings-nav"] > div[role="group"] > a')
    ) as HTMLAnchorElement[]
    assert.ok(primarySectionLinks.length > 0 && primarySectionLinks.length <= 12)
    assert.equal(
      primarySectionLinks.some((link) => link.textContent === 'Founder Hub'),
      false
    )

    // 2. Searching "founder" surfaces Founder Hub with an aria-hidden group hint;
    // the clear button resets the query and restores focus, and clicking a result clears it too.
    const searchInput = setSearch('founder')
    const searchLinks = Array.from(
      container.querySelectorAll('[data-testid="settings-nav"] a')
    ) as HTMLAnchorElement[]
    assert.deepEqual(
      searchLinks.map((link) => link.getAttribute('href')),
      ['/settings/founder-hub']
    )
    assert.equal(searchLinks[0]?.getAttribute('aria-label'), 'Founder Hub')
    assert.equal(
      searchLinks[0]?.querySelector('span[aria-hidden="true"]')?.textContent,
      'Enterprise & advanced'
    )
    const clearButton = container.querySelector(
      'button[aria-label="Clear settings search"]'
    ) as HTMLButtonElement | null
    assert.ok(clearButton)
    act(() => {
      clearButton.click()
    })
    assert.equal(searchInput.value, '')
    assert.equal(dom.window.document.activeElement, searchInput)
    assert.equal(container.querySelector('button[aria-label="Clear settings search"]'), null)

    // Clicking a search result also clears the query cleanly on desktop.
    setSearch('founder')
    const secondSearchLink = container.querySelector(
      '[data-testid="settings-nav"] a[href="/settings/founder-hub"]'
    ) as HTMLAnchorElement | null
    assert.ok(secondSearchLink)
    act(() => {
      secondSearchLink.click()
    })
    assert.equal(searchInput.value, '')

    // 3. No-match search announces empty state with role="status", and Escape clears it cleanly.
    setSearch('zzznomatch')
    const status = container.querySelector('[data-testid="settings-nav"] [role="status"]')
    assert.match(status?.textContent ?? '', /No settings match your search/i)
    act(() => {
      searchInput.dispatchEvent(
        new dom.window.KeyboardEvent('keydown', { bubbles: true, key: 'Escape' })
      )
    })
    assert.equal(searchInput.value, '')

    // 4. Navigating directly to /settings/sso auto-expands More & Enterprise and mounts/highlights SSO.
    renderNav('/settings/sso')
    const expandedTrigger = container.querySelector(
      '[data-testid="settings-more-trigger"]'
    ) as HTMLButtonElement | null
    assert.equal(expandedTrigger?.getAttribute('aria-expanded'), 'true')
    assert.equal(
      container.querySelector('[data-slot="disclosure-content"]')?.getAttribute('data-state'),
      'open'
    )
    assert.equal(
      container.querySelector('[data-testid="settings-nav"] a[aria-current="page"]')?.textContent,
      'SSO'
    )

    // 5. Round-trip collapse: collapsing manually on /settings/sso, navigating to /settings,
    // and returning to /settings/sso re-expands More & Enterprise cleanly.
    act(() => {
      expandedTrigger?.click()
    })
    assert.equal(expandedTrigger?.getAttribute('aria-expanded'), 'false')
    renderNav('/settings')
    assert.equal(
      container
        .querySelector('[data-testid="settings-more-trigger"]')
        ?.getAttribute('aria-expanded'),
      'false'
    )
    renderNav('/settings/sso')
    assert.equal(
      container
        .querySelector('[data-testid="settings-more-trigger"]')
        ?.getAttribute('aria-expanded'),
      'true'
    )

    // 6a. Viewer role alone (no deniedPermissions) hides billing and admin sections from nav and search.
    renderNav('/settings', { deniedPermissions: [], role: 'viewer' })
    const viewerPrimaryTexts = (
      Array.from(
        container.querySelectorAll('[data-testid="settings-nav"] a')
      ) as HTMLAnchorElement[]
    ).map((link) => link.textContent)
    assert.equal(viewerPrimaryTexts.includes('Billing'), false)
    setSearch('scim')
    assert.equal(container.querySelectorAll('[data-testid="settings-nav"] a').length, 0)
    setSearch('')

    // 6b. Owner with explicit deniedPermissions also hides billing and admin sections.
    renderNav('/settings', {
      deniedPermissions: ['billing:manage', 'workspace:update'],
      role: 'owner',
    })
    const deniedOwnerTexts = (
      Array.from(
        container.querySelectorAll('[data-testid="settings-nav"] a')
      ) as HTMLAnchorElement[]
    ).map((link) => link.textContent)
    assert.equal(deniedOwnerTexts.includes('Billing'), false)
    setSearch('scim')
    assert.equal(container.querySelectorAll('[data-testid="settings-nav"] a').length, 0)
    setSearch('')

    // 7. Compact rail omits search and disclosure trigger while respecting exact eligible icon counts.
    renderNav('/settings', { collapsed: true, role: 'owner' })
    assert.equal(container.querySelector('input[aria-label="Search settings"]'), null)
    assert.equal(container.querySelector('[data-testid="settings-more-trigger"]'), null)
    assert.equal(container.querySelectorAll('[data-testid="settings-nav"] a').length, 28)

    renderNav('/settings', { collapsed: true, role: 'viewer' })
    assert.ok(container.querySelectorAll('[data-testid="settings-nav"] a').length < 28)
  } finally {
    queryClient.clear()
  }
})

test('Page renders eyebrow above h1 and spans the full width by default', async () => {
  const { Page } = await import('@/components/platform-ui')
  const container = dom.window.document.createElement('div')
  dom.window.document.body.appendChild(container)
  const root = createRootFn(container)
  roots.push({ container, root })

  act(() => {
    root.render(
      jsx(Page, {
        children: createElement('div', null, 'Body'),
        description: 'Workspace details.',
        eyebrow: 'Workspace',
        title: 'General',
      })
    )
  })
  const settingsMain = container.querySelector('main')
  assert.equal(/\bmax-w-/.test(settingsMain?.className ?? ''), false)
  const eyebrow = settingsMain?.querySelector('header p')
  const heading = settingsMain?.querySelector('header h1')
  assert.equal(eyebrow?.textContent, 'Workspace')
  assert.equal(heading?.textContent, 'General')
  assert.ok(eyebrow?.className.includes('text-muted-foreground'))
  assert.equal(eyebrow?.className.includes('platform-eyebrow'), false)
})

test('SettingsNav queries /api/founder-hub/devices when userId is provided and fails closed on error', async () => {
  const [{ AppRouterContext }, { PathnameContext }, { SettingsNav }] = await Promise.all([
    import('next/dist/shared/lib/app-router-context.shared-runtime'),
    import('next/dist/shared/lib/hooks-client-context.shared-runtime'),
    import('@/components/settings/SettingsNav'),
  ])
  const router = {
    back() {},
    bfcacheId: '',
    forward() {},
    prefetch() {},
    push() {},
    refresh() {},
    replace() {},
  }
  const messages = {
    platformNavigation: { back: 'Back', leaveSettings: 'Leave settings' },
  }
  const originalFetch = globalThis.fetch
  let mode: 'connected' | 'error' = 'connected'
  const requestedUrls: string[] = []
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    requestedUrls.push(String(input))
    if (mode === 'error') {
      return new Response(JSON.stringify({ error: 'Unavailable' }), {
        headers: { 'content-type': 'application/json' },
        status: 500,
      })
    }
    return new Response(
      JSON.stringify([
        {
          deviceId: 'dev_1',
          name: 'MacBook Pro',
          report: {
            appStore: false,
            defaultIgnoredApps: [],
            downloadsDirectory: '/Users/dev/Downloads',
            homeDirectory: '/Users/dev',
            identifier: 'com.playbook.founder-hub',
            installedApps: [],
            locale: 'en-US',
            lockAvailable: true,
            microphones: [],
            permissions: {},
            platform: 'macos',
            timezone: 'UTC',
            version: '1.0.0',
          },
          reportedAt: '2026-12-07T00:00:00.000Z',
        },
      ]),
      { headers: { 'content-type': 'application/json' }, status: 200 }
    )
  }) as typeof fetch

  const container = dom.window.document.createElement('div')
  dom.window.document.body.appendChild(container)
  const root = createRootFn(container)
  roots.push({ container, root })
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })

  try {
    act(() => {
      root.render(
        jsx(QueryClientProvider, {
          children: jsx(NextIntlClientProvider, {
            children: createElement(
              AppRouterContext.Provider,
              { value: router },
              createElement(
                PathnameContext.Provider,
                { value: '/settings' },
                createElement(SettingsNav, {
                  collapsed: true,
                  draftsEnabled: true,
                  paidPlan: true,
                  role: 'owner',
                  userId: 'user_connected',
                })
              )
            ),
            locale: 'en',
            messages,
            timeZone: 'UTC',
          }),
          client: queryClient,
        })
      )
    })
    await act(async () => {
      const devices = queryClient.getQueryCache().find({
        queryKey: ['founder-hub-devices', 'user_connected'],
      })?.promise
      assert.ok(devices)
      await devices
      // Flush the observer notification queued by React Query.
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    assert.deepEqual(requestedUrls, ['/api/founder-hub/devices'])
    assert.equal(container.querySelectorAll('[data-testid="settings-nav"] a').length, 29)

    mode = 'error'
    act(() => {
      root.render(
        jsx(QueryClientProvider, {
          children: jsx(NextIntlClientProvider, {
            children: createElement(
              AppRouterContext.Provider,
              { value: router },
              createElement(
                PathnameContext.Provider,
                { value: '/settings' },
                createElement(SettingsNav, {
                  collapsed: true,
                  draftsEnabled: true,
                  paidPlan: true,
                  role: 'owner',
                  userId: 'user_error',
                })
              )
            ),
            locale: 'en',
            messages,
            timeZone: 'UTC',
          }),
          client: queryClient,
        })
      )
    })
    await act(async () => {
      const devices = queryClient.getQueryCache().find({
        queryKey: ['founder-hub-devices', 'user_error'],
      })?.promise
      assert.ok(devices)
      await assert.rejects(devices)
      // Flush the observer notification queued by React Query.
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    assert.equal(requestedUrls.length, 2)
    assert.equal(container.querySelectorAll('[data-testid="settings-nav"] a').length, 28)
  } finally {
    globalThis.fetch = originalFetch
    queryClient.clear()
  }
})

test('AreaNavigation toggles data-area-tabs with alwaysShow and marks the active route tab', async () => {
  const [
    { AppRouterContext },
    { PathnameContext, SearchParamsContext },
    { AreaNavigation },
    { campaignTabLinks },
  ] = await Promise.all([
    import('next/dist/shared/lib/app-router-context.shared-runtime'),
    import('next/dist/shared/lib/hooks-client-context.shared-runtime'),
    import('@/components/platform-hub/AreaNavigation'),
    import('@/lib/platform/navigation'),
  ])
  const router = {
    back() {},
    bfcacheId: '',
    forward() {},
    prefetch() {},
    push() {},
    refresh() {},
    replace() {},
  }
  const container = dom.window.document.createElement('div')
  dom.window.document.body.appendChild(container)
  const root = createRootFn(container)
  roots.push({ container, root })

  const items = campaignTabLinks(true)
  const renderTabs = (alwaysShow: boolean, pathname = '/campaigns') => {
    act(() => {
      root.render(
        createElement(
          AppRouterContext.Provider,
          { value: router },
          createElement(
            PathnameContext.Provider,
            { value: pathname },
            createElement(
              SearchParamsContext.Provider,
              { value: new URLSearchParams() },
              createElement(AreaNavigation, { alwaysShow, items, label: 'Campaigns' })
            )
          )
        )
      )
    })
  }

  // Default behavior sets data-area-tabs so desktop expanded sidebar can hide duplicate tabs.
  renderTabs(false)
  const defaultNav = container.querySelector('nav[aria-label="Campaigns"]')
  assert.ok(defaultNav)
  assert.equal(defaultNav.hasAttribute('data-area-tabs'), true)

  // alwaysShow omits data-area-tabs so the tab strip stays visible in Launches mode.
  renderTabs(true, '/campaigns/deliveries')
  const alwaysShowNav = container.querySelector('nav[aria-label="Campaigns"]')
  assert.ok(alwaysShowNav)
  assert.equal(alwaysShowNav.hasAttribute('data-area-tabs'), false)
  assert.equal(alwaysShowNav.querySelector('a[aria-current="page"]')?.textContent, 'Deliveries')
})

test('PlatformSidebar renders non-duplicated dual rails on expanded desktop, highlights Brand/Settings accurately, gates Brand (Pro), and collapses cleanly', async () => {
  const { readFileSync } = await import('node:fs')
  const { resolve } = await import('node:path')
  const Module = createRequire(import.meta.url)('node:module') as {
    _load: (request: string, parent: unknown, isMain: boolean) => unknown
  }
  const originalLoad = Module._load
  const authStub = {
    authClient: {},
    useHydratedSession: () => ({ data: null, isPending: false }),
  }
  // Loading the sidebar no longer inherits the hero test's cached avatar module.
  const facehash = await import('facehash')
  Module._load = function (request: string, parent: unknown, isMain: boolean) {
    if (request === 'facehash') return facehash
    if (request === '@/lib/auth/client' || request.endsWith('/lib/auth/client')) {
      return authStub
    }
    return originalLoad.call(this, request, parent, isMain)
  }

  const [
    { AppRouterContext },
    { PathnameContext, SearchParamsContext },
    { TooltipProvider },
    { PlatformSidebar },
  ] = await Promise.all([
    import('next/dist/shared/lib/app-router-context.shared-runtime'),
    import('next/dist/shared/lib/hooks-client-context.shared-runtime'),
    import('@/components/ui/tooltip'),
    import('@/components/platform-shell/PlatformSidebar'),
  ])
  const router = {
    back() {},
    bfcacheId: '',
    forward() {},
    prefetch() {},
    push() {},
    refresh() {},
    replace() {},
  }
  const messages = JSON.parse(
    readFileSync(resolve(process.cwd(), 'messages/en.json'), 'utf8')
  ) as Record<string, unknown>
  const originalFetch = globalThis.fetch
  const originalMatchMedia = dom.window.matchMedia
  globalThis.fetch = (async () =>
    new Response(JSON.stringify({}), {
      headers: { 'content-type': 'application/json' },
      status: 200,
    })) as typeof fetch
  dom.window.matchMedia = (query: string) =>
    ({
      addEventListener() {},
      addListener() {},
      dispatchEvent: () => false,
      matches: query.includes('768'),
      media: query,
      onchange: null,
      removeEventListener() {},
      removeListener() {},
    }) as MediaQueryList

  const queryClient = new QueryClient({
    defaultOptions: { queries: { enabled: false, retry: false } },
  })
  const trpcClient = createTRPCClient<AppRouter>({
    links: [httpBatchLink({ transformer: superjson, url: 'http://localhost/api/trpc' })],
  })
  const container = dom.window.document.createElement('div')
  dom.window.document.body.appendChild(container)
  const root = createRootFn(container)
  roots.push({ container, root })

  const renderSidebar = ({
    initialNavigation = 'expanded',
    paidPlan = true,
    pathname = '/home',
    search = '',
  }: {
    initialNavigation?: 'compact' | 'expanded'
    paidPlan?: boolean
    pathname?: string
    search?: string
  }) => {
    act(() => {
      root.render(
        jsx(QueryClientProvider, {
          children: jsx(TRPCProvider, {
            children: jsx(NextIntlClientProvider, {
              children: jsx(TooltipProvider, {
                children: createElement(
                  AppRouterContext.Provider,
                  { value: router },
                  createElement(
                    PathnameContext.Provider,
                    { value: pathname },
                    createElement(
                      SearchParamsContext.Provider,
                      { value: new URLSearchParams(search) },
                      createElement(PlatformSidebar, {
                        campaignsEnabled: true,
                        draftsEnabled: true,
                        initialMode: 'studio',
                        initialNavigation,
                        organizationName: 'Playbook Dev',
                        paidPlan,
                        role: 'owner',
                        variant: 'page',
                      })
                    )
                  )
                ),
              }),
              locale: 'en',
              messages,
              timeZone: 'UTC',
            }),
            queryClient,
            trpcClient,
          }),
          client: queryClient,
        })
      )
    })
  }

  try {
    // 1. Expanded desktop on /home renders both rails with zero duplicate Brand/Settings inside Workspace nav.
    renderSidebar({ pathname: '/home' })
    const aside = container.querySelector('aside[aria-label="Primary navigation"]')
    assert.ok(aside)
    assert.equal(aside.getAttribute('data-navigation'), 'expanded')
    const utilityRail = aside.querySelector('[data-dual-rail="utility"]')
    const navPanel = aside.querySelector('[data-dual-rail="panel"]')
    assert.ok(utilityRail)
    assert.ok(navPanel)
    assert.ok(utilityRail.querySelector('nav[aria-label="Utilities"]'))
    const feedback = utilityRail.querySelector(
      'button[aria-label="Send feedback"]'
    ) as HTMLButtonElement | null
    assert.ok(feedback)
    act(() => feedback.click())
    const dialog = document.querySelector('[role="dialog"]')
    assert.ok(dialog)
    assert.match(dialog.textContent ?? '', /Anyone can read your ideas and bug reports/)
    assert.match(dialog.textContent ?? '', /Anyone signed in to the Albus portal/)
    assert.match(dialog.textContent ?? '', /directly with the support team/)
    const portal = 'https://app.usealbus.app/portal/5Th51TanAtF33eyTB3O34wYw3gKE7aIR'
    const board = new URL(`${portal}/boards/board_01ma2y81p8exwv0wvwc5ykp3en?product=shots`)
    const links = Array.from(dialog.querySelectorAll('a'))
    assert.deepEqual(
      links.map((link) => [link.textContent?.trim(), link.href]),
      [
        ['Open public board', `${portal}/boards/board_01ma2y7kb6exwv0wv8j7z4sg55?product=shots`],
        [
          'Sign in to Albus',
          `${board.origin}/auth/sign-in?redirect=${encodeURIComponent(board.pathname + board.search)}`,
        ],
        ['Open signed-in board', board.href],
        ['Message support', `${portal}/support?product=shots`],
      ]
    )
    for (const link of links) {
      assert.equal(link.target, '_blank')
      assert.equal(link.rel, 'noopener noreferrer')
    }
    assert.equal(dialog.querySelector('iframe'), null)
    const widgetButton = Array.from(dialog.querySelectorAll('button')).find(
      (button) => button.textContent === 'Open feedback widget'
    )
    assert.ok(widgetButton)
    act(() => widgetButton.click())
    const frame = dialog.querySelector('iframe')
    assert.ok(frame)
    const url = new URL(frame.src)
    assert.equal(url.origin, board.origin)
    assert.equal(url.pathname, '/api/quills-public/5Th51TanAtF33eyTB3O34wYw3gKE7aIR/widget')
    assert.deepEqual(Array.from(url.searchParams.keys()).sort(), [
      'boardScope',
      'boardScope',
      'hideTab',
      'hideTab',
      'inline',
      'product',
    ])
    assert.deepEqual(url.searchParams.getAll('boardScope'), [
      'board_01ma2y7kb6exwv0wv8j7z4sg55',
      'board_01ma2y81p8exwv0wvwc5ykp3en',
    ])
    assert.equal(url.searchParams.get('product'), 'shots')
    assert.equal(url.searchParams.get('inline'), '1')
    assert.deepEqual(url.searchParams.getAll('hideTab'), ['updates', 'help'])
    assert.equal(frame.getAttribute('referrerpolicy'), 'no-referrer')
    assert.equal(
      frame.getAttribute('sandbox'),
      'allow-scripts allow-forms allow-same-origin allow-popups allow-downloads'
    )
    const close = dialog.querySelector<HTMLButtonElement>('[data-slot="dialog-close"]')
    assert.ok(close)
    act(() => close.click())
    assert.equal(document.querySelector('[role="dialog"]'), null)
    // Radix restores focus on the next task.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    assert.equal(document.activeElement, feedback)
    assert.equal(aside.querySelectorAll('[data-tour-id="nav-settings"]').length, 1)
    const workspaceNav = navPanel.querySelector('nav[aria-label="Workspace"]')
    assert.ok(workspaceNav)
    assert.equal(workspaceNav.querySelector('a[href="/settings"]'), null)
    assert.equal(workspaceNav.querySelector('a[href="/library?view=brand"]'), null)
    assert.equal(aside.querySelectorAll('[aria-current="page"]').length, 1)

    // 2. On /library?view=brand, outer-rail Brand is active and inner Library is not.
    renderSidebar({ pathname: '/library', search: 'view=brand' })
    const brandLink = aside.querySelector('[data-dual-rail="utility"] a[aria-label="Brand"]')
    const libraryLink = aside.querySelector('[data-dual-rail="panel"] a[aria-label="Library"]')
    assert.ok(brandLink)
    assert.ok(libraryLink)
    assert.equal(brandLink.getAttribute('aria-current'), 'page')
    assert.equal(libraryLink.getAttribute('aria-current'), null)
    assert.equal(aside.querySelectorAll('[aria-current="page"]').length, 1)

    // 3. On /settings, outer-rail Settings has aria-current="true", General has aria-current="page",
    // and Documentation is hidden.
    renderSidebar({ pathname: '/settings' })
    const settingsLink = aside.querySelector('[data-dual-rail="utility"] a[aria-label="Settings"]')
    assert.equal(settingsLink?.getAttribute('aria-current'), 'true')
    assert.equal(aside.querySelectorAll('[aria-current="page"]').length, 1)
    assert.equal(
      aside.querySelector('[data-testid="settings-nav"] a[aria-current="page"]')?.textContent,
      'General'
    )
    assert.equal(aside.querySelector('a[href="/docs"]'), null)

    // 4. Unpaid workspace locks Brand (Pro) on the outer rail and shows PlanCard in the panel footer.
    renderSidebar({ paidPlan: false, pathname: '/home' })
    const lockedBrand = aside.querySelector(
      '[data-dual-rail="utility"] a[aria-label="Brand (Pro)"]'
    )
    assert.equal(lockedBrand?.getAttribute('href'), '/upgrade?from=%2Flibrary%3Fview%3Dbrand')
    assert.match(aside.textContent ?? '', /No plan yet/)

    // 5. Compact mode omits dual-rail containers and restores SharedBottomRail inside Workspace nav.
    renderSidebar({ initialNavigation: 'compact', pathname: '/home' })
    assert.equal(aside.getAttribute('data-navigation'), 'compact')
    assert.equal(aside.querySelectorAll('button[aria-label="Send feedback"]').length, 1)
    assert.equal(aside.querySelector('[data-dual-rail="utility"]'), null)
    assert.ok(aside.querySelector('nav[aria-label="Workspace"] a[href="/settings"]'))
    assert.ok(aside.querySelector('nav[aria-label="Workspace"] a[href="/hub"]'))

    // 6. On /hub, outer-rail Founder Hub is marked active, panel switches to FounderHubNav with Overview active,
    // and alias routes (/hub/app -> General) highlight their canonical destination.
    renderSidebar({ initialNavigation: 'expanded', pathname: '/hub' })
    const hubUtilityLink = aside.querySelector(
      '[data-dual-rail="utility"] a[aria-label="Founder Hub"]'
    )
    assert.equal(hubUtilityLink?.getAttribute('aria-current'), 'true')
    assert.ok(aside.querySelector('[data-testid="founder-hub-nav"]'))
    assert.equal(
      aside.querySelector('[data-testid="founder-hub-nav"] a[aria-current="page"]')?.textContent,
      'Overview'
    )
    assert.equal(aside.querySelector('a[href="/docs"]'), null)

    renderSidebar({ initialNavigation: 'expanded', pathname: '/hub/app' })
    assert.equal(
      aside.querySelector('[data-testid="founder-hub-nav"] a[aria-current="page"]')?.textContent,
      'General'
    )

    // 7. FounderHubNav search shows a status empty state on no matches, clears on Escape,
    // and ignores any active filter when collapsed so the icon rail never traps blank.
    const hubSearch = aside.querySelector(
      'input[aria-label="Search Founder Hub"]'
    ) as HTMLInputElement | null
    assert.ok(hubSearch)
    act(() => {
      const valueSetter = Object.getOwnPropertyDescriptor(
        dom.window.HTMLInputElement.prototype,
        'value'
      )?.set
      valueSetter?.call(hubSearch, 'zzz-no-match')
      hubSearch.dispatchEvent(new dom.window.Event('input', { bubbles: true }))
    })
    assert.match(aside.querySelector('[role="status"]')?.textContent ?? '', /No Founder Hub pages/)
    act(() => {
      hubSearch.dispatchEvent(
        new dom.window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true })
      )
    })
    assert.equal(hubSearch.value, '')

    // Clear button clears active search and restores keyboard focus to the input.
    act(() => {
      const valueSetter = Object.getOwnPropertyDescriptor(
        dom.window.HTMLInputElement.prototype,
        'value'
      )?.set
      valueSetter?.call(hubSearch, 'templates')
      hubSearch.dispatchEvent(new dom.window.Event('input', { bubbles: true }))
    })
    const clearHubSearch = aside.querySelector(
      'button[aria-label="Clear Founder Hub search"]'
    ) as HTMLButtonElement | null
    assert.ok(clearHubSearch)
    act(() => {
      clearHubSearch.click()
    })
    assert.equal(hubSearch.value, '')
    assert.equal(dom.window.document.activeElement, hubSearch)

    act(() => {
      const valueSetter = Object.getOwnPropertyDescriptor(
        dom.window.HTMLInputElement.prototype,
        'value'
      )?.set
      valueSetter?.call(hubSearch, 'crm')
      hubSearch.dispatchEvent(new dom.window.Event('input', { bubbles: true }))
    })
    renderSidebar({ initialNavigation: 'compact', pathname: '/hub/crm' })
    assert.ok(
      aside.querySelectorAll('[data-testid="founder-hub-nav"] a').length > 5,
      'collapsed FounderHubNav must ignore search filters and show all destinations'
    )
  } finally {
    act(() => {
      root.unmount()
    })
    Module._load = originalLoad
    globalThis.fetch = originalFetch
    dom.window.matchMedia = originalMatchMedia
    queryClient.clear()
  }
})

test('QueueNudge stays silent when 0 social accounts are connected and renders once >= 1 account is connected', async () => {
  const Module = createRequire(import.meta.url)('node:module') as {
    _load: (request: string, parent: unknown, isMain: boolean) => unknown
  }
  const originalLoad = Module._load
  Module._load = function patchedLoad(request: string, parent: unknown, isMain: boolean) {
    if (request === 'facehash' || request.endsWith('.css')) return { Facehash: () => null }
    return originalLoad.call(this, request, parent, isMain)
  }
  const router = {
    back() {},
    bfcacheId: '',
    forward() {},
    prefetch() {},
    push() {},
    refresh() {},
    replace() {},
  }
  try {
    const [{ AppRouterContext }, { PathnameContext }, { QueueNudge }] = await Promise.all([
      import('next/dist/shared/lib/app-router-context.shared-runtime'),
      import('next/dist/shared/lib/hooks-client-context.shared-runtime'),
      import('@/components/platform-hub/QueueNudge'),
    ])
    const container = dom.window.document.createElement('div')
    dom.window.document.body.appendChild(container)
    const root = createRootFn(container)
    roots.push({ container, root })

    const renderNudge = (props: Parameters<typeof QueueNudge>[0]) => {
      act(() => {
        root.render(
          createElement(
            AppRouterContext.Provider,
            { value: router },
            createElement(
              PathnameContext.Provider,
              { value: '/home' },
              createElement(QueueNudge, props)
            )
          )
        )
      })
    }

    renderNudge({
      connectedAccounts: 0,
      queued: 0,
      weeklyGoal: { goal: 5, publishedCount: 0, scheduledCount: 0, totalCount: 0 },
    })
    assert.equal(container.querySelector('[data-testid="queue-nudge"]'), null)
    assert.equal(container.querySelector('[data-testid="home-weekly-goal"]'), null)

    renderNudge({ connectedAccounts: 1, queued: 0 })
    assert.ok(container.querySelector('[data-testid="queue-nudge"]'))
    assert.match(container.textContent ?? '', /Nothing is queued for the next 7 days/)
  } finally {
    Module._load = originalLoad
  }
})

test('StudioHomeHero firstRun mode renders <= 1 calm dismissible next step matched to Studio and Launches modes', async () => {
  const Module = createRequire(import.meta.url)('node:module') as {
    _load: (request: string, parent: unknown, isMain: boolean) => unknown
  }
  const originalLoad = Module._load
  Module._load = function patchedLoad(request: string, parent: unknown, isMain: boolean) {
    if (request === 'facehash' || request.endsWith('.css')) return { Facehash: () => null }
    return originalLoad.call(this, request, parent, isMain)
  }
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  queryClient.setQueryData(['editor-ai', 'status'], { copilot: false })
  const trpcClient = {
    editorAi: { status: { query: async () => ({ copilot: false }) } },
  } as unknown as import('@trpc/client').TRPCClient<AppRouter>
  const router = {
    back() {},
    bfcacheId: '',
    forward() {},
    prefetch() {},
    push() {},
    refresh() {},
    replace() {},
  }
  try {
    const [{ AppRouterContext }, { PathnameContext }, { StudioHomeHero }] = await Promise.all([
      import('next/dist/shared/lib/app-router-context.shared-runtime'),
      import('next/dist/shared/lib/hooks-client-context.shared-runtime'),
      import('@/components/platform-hub/StudioHomeHero'),
    ])
    const container = dom.window.document.createElement('div')
    dom.window.document.body.appendChild(container)
    const root = createRootFn(container)
    roots.push({ container, root })

    const renderHero = (props: Parameters<typeof StudioHomeHero>[0]) => {
      act(() => {
        root.render(
          createElement(
            QueryClientProvider,
            { client: queryClient },
            jsx(TRPCProvider, {
              children: createElement(
                AppRouterContext.Provider,
                { value: router },
                createElement(
                  PathnameContext.Provider,
                  { value: '/home' },
                  createElement(StudioHomeHero, props)
                )
              ),
              queryClient,
              trpcClient,
            })
          )
        )
      })
    }

    // Studio firstRun with 0 connected accounts: single calm next step, no 5-card starter grid.
    renderHero({
      campaignsEnabled: true,
      canCreateRelease: true,
      canEdit: true,
      canManageWorkflows: true,
      connectedAccounts: 0,
      draftsEnabled: true,
      firstRun: true,
      initialMode: 'studio',
      organizationId: 'org-calm-1',
      paidPlan: true,
    })
    assert.equal(container.querySelectorAll('[data-testid="home-next-step"]').length, 1)
    assert.equal(container.querySelectorAll('.home-starters .home-starter').length, 0)
    assert.match(container.textContent ?? '', /Connect a channel/)

    // Launches firstRun: single calm next step tailored to releases & GitHub.
    renderHero({
      campaignsEnabled: true,
      canCreateRelease: true,
      canEdit: true,
      canManageWorkflows: true,
      connectedAccounts: 0,
      draftsEnabled: true,
      firstRun: true,
      initialMode: 'launches',
      organizationId: 'org-calm-1',
      paidPlan: true,
    })
    assert.equal(container.querySelectorAll('[data-testid="home-next-step"]').length, 1)
    assert.equal(container.querySelectorAll('.home-starters .home-starter').length, 0)
    assert.match(container.textContent ?? '', /What did you ship\?/)
    assert.match(container.textContent ?? '', /Connect GitHub/)

    // Dismissing hides the next-step card and persists in localStorage.
    const dismiss = container.querySelector(
      'button[aria-label="Dismiss next step"]'
    ) as HTMLButtonElement | null
    assert.ok(dismiss)
    act(() => dismiss.click())
    assert.equal(container.querySelectorAll('[data-testid="home-next-step"]').length, 0)
    assert.equal(dom.window.localStorage.getItem('shots:home-next-step-dismissed:org-calm-1'), '1')
  } finally {
    Module._load = originalLoad
    queryClient.clear()
  }
})

test('AudienceOnboardingCard renders 1-click Connect X, LinkedIn, and Bluesky buttons, enforces canManageSets, and dismisses cleanly', async () => {
  const originalFetch = globalThis.fetch
  globalThis.fetch = (async () =>
    new Response(JSON.stringify(null), {
      headers: { 'content-type': 'application/json' },
      status: 200,
    })) as typeof fetch
  const Module = createRequire(import.meta.url)('node:module') as {
    _load: (request: string, parent: unknown, isMain: boolean) => unknown
  }
  const originalLoad = Module._load
  const authStub = {
    authClient: {},
    useHydratedSession: () => ({ data: null, isPending: false }),
  }
  Module._load = function patchedLoad(request: string, parent: unknown, isMain: boolean) {
    if (request === '@/lib/auth/client' || request.endsWith('/lib/auth/client')) return authStub
    if (request === 'facehash' || request.endsWith('.css')) return { Facehash: () => null }
    return originalLoad.call(this, request, parent, isMain)
  }
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = {
    back() {},
    bfcacheId: '',
    forward() {},
    prefetch() {},
    push() {},
    refresh() {},
    replace() {},
  }
  const container = dom.window.document.createElement('div')
  dom.window.document.body.appendChild(container)
  const root = createRootFn(container)
  try {
    const [{ AppRouterContext }, { PathnameContext }, { AudienceOnboardingCard }] =
      await Promise.all([
        import('next/dist/shared/lib/app-router-context.shared-runtime'),
        import('next/dist/shared/lib/hooks-client-context.shared-runtime'),
        import('@/components/write/PostsWorkspace'),
      ])

    let dismissed = 0
    let drafted = 0
    const renderCard = (props: { canManageSets?: boolean; connectedAccountCount?: number }) => {
      act(() => {
        root.render(
          createElement(
            QueryClientProvider,
            { client: queryClient },
            createElement(
              AppRouterContext.Provider,
              { value: router },
              createElement(
                PathnameContext.Provider,
                { value: '/publish' },
                jsx(AudienceOnboardingCard, {
                  activeSet: null,
                  canEdit: true,
                  canManageSets: props.canManageSets ?? true,
                  connectedAccountCount: props.connectedAccountCount ?? 0,
                  onDismiss: () => {
                    dismissed += 1
                  },
                  onStartDraft: () => {
                    drafted += 1
                  },
                })
              )
            )
          )
        )
      })
    }

    // 0 channels + admin: 1-click Connect X, LinkedIn, Bluesky, More channels, and draft CTA.
    renderCard({ canManageSets: true, connectedAccountCount: 0 })
    assert.match(container.textContent ?? '', /Connect X, LinkedIn, or Bluesky to start publishing/)
    const buttonNodes = Array.from(container.querySelectorAll('button')) as HTMLButtonElement[]
    const buttons = buttonNodes.map((b) => b.textContent?.trim())
    assert.ok(buttons.includes('Connect X'))
    assert.ok(buttons.includes('Connect LinkedIn'))
    assert.ok(buttons.includes('Connect Bluesky'))
    assert.ok(buttons.includes('More channels'))
    const draftBtn = buttonNodes.find((b) => b.textContent?.trim() === 'Write your first draft')
    assert.ok(draftBtn)
    act(() => draftBtn.click())
    assert.equal(drafted, 1)

    const dismissBtn = container.querySelector(
      'button[aria-label="Dismiss welcome banner"]'
    ) as HTMLButtonElement | null
    assert.ok(dismissBtn)
    act(() => dismissBtn.click())
    assert.equal(dismissed, 1)

    // 0 channels + non-admin: hides Connect buttons (RBAC), keeps draft CTA.
    renderCard({ canManageSets: false, connectedAccountCount: 0 })
    const memberButtons = (
      Array.from(container.querySelectorAll('button')) as HTMLButtonElement[]
    ).map((b) => b.textContent?.trim())
    assert.equal(memberButtons.includes('Connect X'), false)
    assert.equal(memberButtons.includes('Connect LinkedIn'), false)
    assert.equal(memberButtons.includes('Connect Bluesky'), false)
    assert.match(container.textContent ?? '', /Ask a workspace owner or admin/)

    // >= 1 connected channel: switches to ready state.
    renderCard({ canManageSets: true, connectedAccountCount: 2 })
    assert.match(container.textContent ?? '', /You’re ready to publish/)
    assert.match(container.textContent ?? '', /2 accounts are connected/)
  } finally {
    act(() => root.unmount())
    container.remove()
    Module._load = originalLoad
    globalThis.fetch = originalFetch
    queryClient.clear()
  }
})
