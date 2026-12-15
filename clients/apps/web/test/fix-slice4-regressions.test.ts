import assert from 'node:assert/strict'
import test from 'node:test'
import { textOffset } from '@/components/store-screenshots/studio/canvas/InlineTextEditor'
import { createMeterMiddleware, type ModelCallMeter } from '@/lib/ai/models/middleware/meter'
import { tapStreamUsage, type TerminalObservation } from '@/lib/ai/models/middleware/usage-stream'
import { needsShotsTwoFactor } from '@/lib/auth/permissions'
import { isLocalDropTarget } from '@/lib/drop-routing'
import { shouldIgnoreEditorShortcut } from '@/lib/editor-shortcuts'
import { applyCommand, MAX_PROJECT_SLIDES } from '@/lib/store-screenshots/commands/apply'
import { createDocument, createStandardSlide } from '@/lib/store-screenshots/document/factory'
import { productProfileValuesSchema } from '@/lib/tenant/product-profile-schema'
import { productSurfaceCreateSchema } from '@/lib/tenant/schemas'
import { workspaceUpdateSchema } from '@/lib/workspace/schemas'

test('[R5-1] tapStreamUsage and createMeterMiddleware charge a finished stream only once', async () => {
  const reports: TerminalObservation[] = []
  const usage = { inputTokens: { total: 100_000 }, outputTokens: { total: 10_000 } }
  const providerMetadata = { openrouter: { usage: { cost: 0.12 } } }
  const source = new ReadableStream({
    start(controller) {
      controller.enqueue({ type: 'text-delta', textDelta: 'hello' })
      controller.enqueue({ type: 'finish', finishReason: 'stop', usage, providerMetadata })
      controller.close()
    },
  })

  const tapped = tapStreamUsage(source, (terminal) => reports.push(terminal))
  const reader = tapped.getReader()
  while (!(await reader.read()).done) {
    // Drain the stream completely so closeStream executes after finish.
  }
  assert.equal(reports.length, 1)
  assert.equal(reports[0]?.outcome, 'finish')

  const recorded: number[] = []
  const meter: ModelCallMeter = {
    admit: async () => async (costUsd: number) => {
      recorded.push(costUsd)
    },
  }
  const middleware = createMeterMiddleware('anthropic/claude-sonnet-5.5', meter)
  const wrapped = await middleware.wrapStream!({
    doStream: async () =>
      ({
        stream: new ReadableStream({
          start(controller) {
            controller.enqueue({ type: 'finish', finishReason: 'stop', usage, providerMetadata })
            controller.close()
          },
        }),
      }) as never,
    doGenerate: async () => ({}) as never,
    params: {} as never,
    model: {} as never,
  })
  const wrappedReader = (wrapped.stream as ReadableStream<unknown>).getReader()
  while (!(await wrappedReader.read()).done) {
    // Drain wrapped stream.
  }
  await Promise.resolve()
  assert.deepEqual(recorded, [0.12])
})

test('[R5-3] textOffset handles non-text containers and BR/DIV boundaries without recursion', () => {
  const TEXT_NODE = 3
  const ELEMENT_NODE = 1
  const originalNode = globalThis.Node
  ;(globalThis as unknown as { Node: { TEXT_NODE: number; ELEMENT_NODE: number } }).Node = {
    TEXT_NODE,
    ELEMENT_NODE,
  }
  try {
    const text = (value: string) => ({ nodeType: TEXT_NODE, textContent: value, childNodes: [] })
    const el = (tagName: string, childNodes: unknown[]) => ({
      nodeType: ELEMENT_NODE,
      tagName,
      childNodes,
      textContent: '',
    })

    const t1 = text('Hello')
    const br = el('BR', [])
    const t2 = text('World')
    const span1 = el('SPAN', [t1, br])
    const span2 = el('SPAN', [t2])
    const div2 = el('DIV', [text('Next')])
    const root = el('DIV', [span1, span2, div2]) as unknown as HTMLElement

    assert.equal(textOffset(root, root, 0), 0)
    assert.equal(textOffset(root, span1 as unknown as Node, 1), 5)
    assert.equal(textOffset(root, span1 as unknown as Node, 2), 6)
    assert.equal(textOffset(root, span2 as unknown as Node, 0), 6)
    assert.equal(textOffset(root, t2 as unknown as Node, 3), 9)
    assert.equal(textOffset(root, div2 as unknown as Node, 0), 12)
  } finally {
    if (originalNode === undefined) {
      delete (globalThis as unknown as { Node?: unknown }).Node
    } else {
      ;(globalThis as unknown as { Node: typeof originalNode }).Node = originalNode
    }
  }
})

test('[R5-20] slides.add with replace: true atomically replaces up to MAX_PROJECT_SLIDES without dropping trailing slides', () => {
  const existing = Array.from({ length: 5 }, (_, index) =>
    createStandardSlide(`Sample ${index + 1}`, `public:sample-${index + 1}`, 'H', 'S')
  )
  const doc = createDocument({ name: 'Test', slides: existing })
  const incoming = Array.from({ length: MAX_PROJECT_SLIDES }, (_, index) =>
    createStandardSlide(`Imported ${index + 1}`, `asset-${index + 1}`, 'H', 'S')
  )
  const next = applyCommand(doc, {
    type: 'slides.add',
    slides: incoming,
    assets: [],
    replace: true,
  })
  assert.equal(next.slides.length, MAX_PROJECT_SLIDES)
  assert.equal(next.slides[0]?.name, 'Imported 1')
  assert.equal(next.slides.at(-1)?.name, `Imported ${MAX_PROJECT_SLIDES}`)
})

test('[R6-1] workspace, product-profile, and tenant URL schemas return safeParse failure without throwing on partial URLs', () => {
  for (const bad of ['h', 'ht', 'https://', 'not-a-url', 'javascript:alert(1)']) {
    const logo = workspaceUpdateSchema.shape.logo.safeParse(bad)
    assert.equal(logo.success, false, `logo should reject ${bad}`)

    const profile = productProfileValuesSchema.safeParse({
      name: 'Shots',
      summary: 'Launch studio',
      url: bad,
    })
    assert.equal(profile.success, false, `product profile url should reject ${bad}`)

    const surface = productSurfaceCreateSchema.safeParse({
      name: 'Home',
      url: bad,
    })
    assert.equal(surface.success, false, `product surface url should reject ${bad}`)
  }

  assert.equal(
    workspaceUpdateSchema.shape.logo.safeParse('https://example.com/logo.png').success,
    true
  )
  assert.equal(
    workspaceUpdateSchema.shape.logo.safeParse('http://example.com/logo.png').success,
    false
  )
  assert.equal(
    productSurfaceCreateSchema.safeParse({ name: 'Home', url: 'https://example.com' }).success,
    true
  )
})

test('[R6-3] paste shortcut guard ignores already-handled events and local drop targets opt out of GlobalDropZone', () => {
  const originalHTMLElement = globalThis.HTMLElement
  ;(globalThis as unknown as { HTMLElement: typeof HTMLElement }).HTMLElement =
    class {} as unknown as typeof HTMLElement
  try {
    assert.equal(shouldIgnoreEditorShortcut({ defaultPrevented: true, target: null }), true)
    assert.equal(shouldIgnoreEditorShortcut({ defaultPrevented: false, target: null }), false)
  } finally {
    if (originalHTMLElement === undefined) {
      delete (globalThis as unknown as { HTMLElement?: unknown }).HTMLElement
    } else {
      ;(globalThis as unknown as { HTMLElement: typeof originalHTMLElement }).HTMLElement =
        originalHTMLElement
    }
  }
  const insideLocalDropzone = {
    closest: (selector: string) => (selector === '[data-local-dropzone]' ? {} : null),
  } as unknown as EventTarget
  assert.equal(isLocalDropTarget(insideLocalDropzone), true)
  assert.equal(isLocalDropTarget({ closest: () => null } as unknown as EventTarget), false)
})

test('[R6-5] OAuth-only Enterprise admins satisfy needsShotsTwoFactor while password/unknown accounts still require it', () => {
  assert.equal(needsShotsTwoFactor(false, ['google']), false)
  assert.equal(needsShotsTwoFactor(false, ['github']), false)
  assert.equal(needsShotsTwoFactor(false, ['credential']), true)
  assert.equal(needsShotsTwoFactor(false, ['google', 'credential']), true)
  assert.equal(needsShotsTwoFactor(true, ['credential']), false)
  assert.equal(needsShotsTwoFactor(false, null), true)
  assert.equal(needsShotsTwoFactor(false, []), true)
})
