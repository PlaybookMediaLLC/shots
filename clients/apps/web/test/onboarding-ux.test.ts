import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { after, afterEach, before, test } from 'node:test'
import { act, createElement } from 'react'
import { jsx } from 'react/jsx-runtime'
import type { Root } from 'react-dom/client'

const { JSDOM } = createRequire(import.meta.url)('jsdom')
const dom = new JSDOM('<!doctype html><html><body></body></html>', { url: 'http://localhost' })
const originals = Object.getOwnPropertyDescriptors(globalThis)
const browser = {
  window: dom.window,
  self: dom.window,
  location: dom.window.location,
  document: dom.window.document,
  navigator: dom.window.navigator,
  getComputedStyle: dom.window.getComputedStyle.bind(dom.window),
  ...Object.fromEntries(
    [
      'Element',
      'HTMLElement',
      'HTMLButtonElement',
      'HTMLInputElement',
      'HTMLFormElement',
      'SVGElement',
      'Event',
      'FocusEvent',
      'KeyboardEvent',
      'MouseEvent',
      'MutationObserver',
      'Node',
      'NodeFilter',
      'CustomEvent',
      'DocumentFragment',
      'FormData',
    ]
      .filter((name) => name in dom.window)
      .map((name) => [name, dom.window[name]])
  ),
  ResizeObserver: class ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  },
  requestAnimationFrame: (callback: (time: number) => void) =>
    setTimeout(() => callback(Date.now()), 0),
  cancelAnimationFrame: (id: ReturnType<typeof setTimeout>) => clearTimeout(id),
  IS_REACT_ACT_ENVIRONMENT: true,
}

let ui: {
  createRoot: typeof import('react-dom/client').createRoot
  ONBOARDING_STEPS: typeof import('@/components/auth/OnboardingShell').ONBOARDING_STEPS
  OnboardingShell: typeof import('@/components/auth/OnboardingShell').OnboardingShell
  OnboardingForm: typeof import('@/components/auth/OnboardingForm').OnboardingForm
  OnboardingProduct: typeof import('@/components/auth/OnboardingProduct').OnboardingProduct
  TRPCProvider: typeof import('@/lib/trpc/react').TRPCProvider
  resetWorkspaceModeMemoryForTests: typeof import('@/lib/platform/workspace-mode').resetWorkspaceModeMemoryForTests
}

const roots: Array<{ container: HTMLDivElement; root: Root }> = []

function mount(node: React.ReactNode): HTMLDivElement {
  const container = document.createElement('div')
  document.body.appendChild(container)
  const root = ui.createRoot(container)
  roots.push({ container, root })
  act(() => {
    root.render(node)
  })
  return container
}

function setInputValue(input: HTMLInputElement, value: string): void {
  const setter = Object.getOwnPropertyDescriptor(
    dom.window.HTMLInputElement.prototype,
    'value'
  )?.set
  setter?.call(input, value)
  input.dispatchEvent(new dom.window.Event('input', { bubbles: true }))
  input.dispatchEvent(new dom.window.Event('change', { bubbles: true }))
}

function withProviders(node: React.ReactNode): React.ReactElement {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const fakeClient = {
    onboarding: {
      start: {
        mutate: async () => {
          throw new Error('unused')
        },
      },
      startCampaign: {
        mutate: async () => {
          throw new Error('unused')
        },
      },
    },
    workspace: {
      create: { mutate: async () => ({ id: 'org-1' }) },
    },
  } as unknown as Parameters<typeof ui.TRPCProvider>[0]['trpcClient']
  return createElement(
    QueryClientProvider,
    { client: queryClient },
    jsx(ui.TRPCProvider, { children: node, queryClient, trpcClient: fakeClient })
  )
}

before(async () => {
  Object.defineProperties(globalThis, Object.getOwnPropertyDescriptors(browser))
  const [{ createRoot }, shell, form, product, trpc, workspaceMode] = await Promise.all([
    import('react-dom/client'),
    import('@/components/auth/OnboardingShell'),
    import('@/components/auth/OnboardingForm'),
    import('@/components/auth/OnboardingProduct'),
    import('@/lib/trpc/react'),
    import('@/lib/platform/workspace-mode'),
  ])
  ui = {
    createRoot,
    ONBOARDING_STEPS: shell.ONBOARDING_STEPS,
    OnboardingShell: shell.OnboardingShell,
    OnboardingForm: form.OnboardingForm,
    OnboardingProduct: product.OnboardingProduct,
    TRPCProvider: trpc.TRPCProvider,
    resetWorkspaceModeMemoryForTests: workspaceMode.resetWorkspaceModeMemoryForTests,
  }
})

afterEach(() => {
  while (roots.length > 0) {
    const entry = roots.pop()!
    act(() => entry.root.unmount())
    entry.container.remove()
  }
  dom.window.localStorage.clear()
  ui.resetWorkspaceModeMemoryForTests()
})

after(() => {
  for (const key of Object.keys(browser)) {
    if (key in originals) Object.defineProperty(globalThis, key, originals[key]!)
    else delete (globalThis as Record<string, unknown>)[key]
  }
  dom.window.close()
})

test('OnboardingShell marks only the active step with aria-current and clamps out-of-range indices', () => {
  const container = mount(
    jsx(ui.OnboardingShell, {
      children: createElement('div', null, 'Step content'),
      current: 99,
      steps: ui.ONBOARDING_STEPS,
    })
  )
  const aside = container.querySelector('aside[aria-label="Onboarding steps"]')
  assert.ok(aside, 'step rail aside has an accessible label')
  const items = Array.from(aside.querySelectorAll('li'))
  assert.equal(items.length, ui.ONBOARDING_STEPS.length)
  assert.equal(items.filter((li) => li.getAttribute('aria-current') === 'step').length, 1)
  assert.equal(items.at(-1)?.getAttribute('aria-current'), 'step')
})

test('OnboardingForm expands Edit URL, links slug hint, syncs cleared slug preview, and reopens slug on validation error', async () => {
  const container = mount(withProviders(createElement(ui.OnboardingForm)))
  const nameInput = container.querySelector<HTMLInputElement>('#workspace-name')
  assert.ok(nameInput, 'workspace name input renders')

  // Typing a name updates the inline URL preview without showing the slug field yet.
  act(() => setInputValue(nameInput, 'Acme Studio'))
  assert.equal(container.querySelector('#workspace-slug'), null)
  assert.match(container.textContent ?? '', /shots\.app\/acme-studio/)

  // Clicking Edit URL reveals #workspace-slug with aria-describedby pointing to its hint.
  const editButton = Array.from(container.querySelectorAll('button')).find((button) =>
    button.textContent?.includes('Edit URL')
  )
  assert.ok(editButton, 'Edit URL button renders')
  act(() => editButton.click())

  const slugInput = container.querySelector<HTMLInputElement>('#workspace-slug')
  assert.ok(slugInput, 'slug input expands on Edit URL')
  assert.equal(slugInput.getAttribute('aria-describedby'), 'workspace-slug-hint')
  assert.ok(container.querySelector('#workspace-slug-hint'))

  // Clearing a custom slug and clicking Done falls back cleanly to the derived slug preview.
  act(() => setInputValue(slugInput, ''))
  const doneButton = Array.from(container.querySelectorAll('button')).find(
    (button) => button.textContent?.trim() === 'Done'
  )
  assert.ok(doneButton, 'Done button renders while editing slug')
  act(() => doneButton.click())
  assert.equal(container.querySelector('#workspace-slug'), null)
  assert.match(container.textContent ?? '', /shots\.app\/acme-studio/)

  // Entering an invalid collapsed slug reopens the slug field on submit so the user can fix it.
  act(() => setInputValue(nameInput, '🚀'))
  const form = container.querySelector('form')
  assert.ok(form)
  await act(async () => {
    form.dispatchEvent(new dom.window.Event('submit', { bubbles: true, cancelable: true }))
  })
  assert.ok(
    container.querySelector('#workspace-slug'),
    'invalid slug automatically reopens the URL editor'
  )
  assert.ok(container.querySelector('[role="alert"]'), 'validation error alert is displayed')
})

test('OnboardingProduct uses Radix RadioGroup for Studio vs Launches and omits Launches when campaigns are disabled', () => {
  const container = mount(
    withProviders(
      createElement(ui.OnboardingProduct, {
        agentEnabled: true,
        campaignsEnabled: true,
        initialIcp: null,
        initialProfile: null,
        initialRun: null,
      })
    )
  )
  const radios = Array.from(container.querySelectorAll<HTMLButtonElement>('[role="radio"]'))
  assert.equal(radios.length, 2, 'renders Studio and Launches radio items')
  assert.equal(radios[1]?.getAttribute('aria-checked'), 'true', 'defaults to Launches when enabled')
  assert.equal(
    container.textContent?.includes('Jump straight into Studio'),
    false,
    'Studio fast-path stays hidden while Launches is selected'
  )

  act(() => radios[0]?.click())
  assert.equal(radios[0]?.getAttribute('aria-checked'), 'true')
  assert.ok(container.textContent?.includes('Jump straight into Studio'))
  assert.ok(container.textContent?.includes('Connect socials & write'))
  assert.ok(container.textContent?.includes('Open Studio'))

  // When campaignsEnabled is false, Launches is not offered and Studio fast-path renders immediately.
  const studioOnly = mount(
    withProviders(
      createElement(ui.OnboardingProduct, {
        agentEnabled: true,
        campaignsEnabled: false,
        initialIcp: null,
        initialProfile: null,
        initialRun: null,
      })
    )
  )
  assert.equal(studioOnly.querySelectorAll('[role="radio"]').length, 0)
  assert.ok(studioOnly.textContent?.includes('Jump straight into Studio'))
})

test('OnboardingForm uses a compact Select instead of a 12-pill radio grid for attribution', () => {
  const container = mount(withProviders(createElement(ui.OnboardingForm)))
  assert.equal(
    container.querySelectorAll('[role="radio"]').length,
    0,
    'must not render 12 radio pills for attribution'
  )
  const trigger = container.querySelector<HTMLButtonElement>('#heard-about[role="combobox"]')
  assert.ok(trigger, 'renders a single compact Select combobox trigger')
  assert.match(container.textContent ?? '', /Where did you hear about us\?/)
})

test('OnboardingProduct persists workspace mode default and exposes Skip to Publish and Connect GitHub in Launches mode', async () => {
  const { readWorkspaceMode } = await import('@/lib/platform/workspace-mode')
  const container = mount(
    withProviders(
      createElement(ui.OnboardingProduct, {
        agentEnabled: true,
        campaignsEnabled: true,
        initialIcp: null,
        initialProfile: null,
        initialRun: null,
      })
    )
  )
  assert.equal(readWorkspaceMode(), 'launches', 'persists Launches default on mount')
  assert.ok(container.textContent?.includes('Connect GitHub'))
  assert.ok(container.textContent?.includes('Skip to Publish →'))

  const radios = Array.from(container.querySelectorAll<HTMLButtonElement>('[role="radio"]'))
  act(() => radios[0]?.click())
  assert.equal(readWorkspaceMode(), 'studio', 'persists Studio mode when switched')

  const { readFileSync } = await import('node:fs')
  for (const file of [
    'app/[locale]/onboarding/plan/page.tsx',
    'app/[locale]/onboarding/product/page.tsx',
    'components/auth/OnboardingProduct.tsx',
  ]) {
    const src = readFileSync(file, 'utf8')
    assert.equal(
      /starter free sandbox|free sandbox/i.test(src),
      false,
      `${file} must not contain contradictory free sandbox copy`
    )
  }
})

test('OnboardingProgressCard uses plain glossary copy, avoids enrichment jargon, and expires quickly after completion', async () => {
  const { OnboardingProgressCard, SHOW_FINISHED_MS } =
    await import('@/components/onboarding/OnboardingProgressCard')
  assert.ok(
    SHOW_FINISHED_MS <= 30_000,
    `finished status indicator must not linger (got ${SHOW_FINISHED_MS}ms)`
  )

  const mountWithRun = (run: Record<string, unknown>) => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const fakeClient = {
      onboarding: {
        latest: { query: async () => ({ run }) },
        run: { query: async () => ({ run }) },
      },
    } as unknown as Parameters<typeof ui.TRPCProvider>[0]['trpcClient']
    queryClient.setQueryData([['onboarding', 'latest'], { type: 'query' }], { run })
    return mount(
      createElement(
        QueryClientProvider,
        { client: queryClient },
        jsx(ui.TRPCProvider, {
          children: createElement(OnboardingProgressCard),
          queryClient,
          trpcClient: fakeClient,
        })
      )
    )
  }

  // Active run: compact pill with plain glossary copy.
  const active = mountWithRun({
    completedAt: null,
    completedStages: ['fast_path'],
    discoveredUrls: [],
    errorMessage: null,
    id: 'run-active',
    pagesDiscovered: 4,
    pagesProcessed: 2,
    progress: 45,
    stage: 'crawl',
    status: 'running',
  })
  assert.match(active.textContent ?? '', /Setting up your product brief/)
  assert.equal(/enrich/i.test(active.textContent ?? ''), false)

  // Recently finished run: shows Product brief ready and dismisses cleanly.
  const recent = mountWithRun({
    completedAt: new Date(Date.now() - 1_000),
    completedStages: ['fast_path', 'crawl'],
    discoveredUrls: [],
    errorMessage: null,
    id: 'run-recent',
    pagesDiscovered: 4,
    pagesProcessed: 4,
    progress: 100,
    stage: 'surfaces',
    status: 'completed',
  })
  assert.match(recent.textContent ?? '', /Product brief ready/)
  const dismiss = recent.querySelector<HTMLButtonElement>('button[aria-label="Dismiss"]')
  assert.ok(dismiss)
  act(() => dismiss.click())
  assert.equal(recent.querySelector('[data-testid="onboarding-progress-pill"]'), null)

  // Stale completed run (older than SHOW_FINISHED_MS): renders nothing.
  const stale = mountWithRun({
    completedAt: new Date(Date.now() - SHOW_FINISHED_MS - 5_000),
    completedStages: ['fast_path'],
    discoveredUrls: [],
    errorMessage: null,
    id: 'run-stale',
    pagesDiscovered: 4,
    pagesProcessed: 4,
    progress: 100,
    stage: 'surfaces',
    status: 'completed',
  })
  assert.equal(stale.querySelector('[data-testid="onboarding-progress-pill"]'), null)
})
