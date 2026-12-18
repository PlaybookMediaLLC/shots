import { expect, type Page, removeScreenshot, test } from './framework'

test.use({ workspaceOptions: { plan: 'pro' } })

const UPLOAD_PROMPT = 'Drag & drop, click to browse, or paste'

/** Dispatch a paste or drop carrying several images, as a file manager would. */
async function dispatchImages(page: Page, type: 'drop' | 'paste', selector: string, count: number) {
  await page.evaluate(
    async ({ count, selector, type }) => {
      const data = new DataTransfer()
      for (let index = 0; index < count; index++) {
        const canvas = document.createElement('canvas')
        canvas.width = canvas.height = 64
        canvas.getContext('2d')!.fillRect(0, 0, 32 + index, 32)
        const blob = await new Promise<Blob>((resolve) => canvas.toBlob((png) => resolve(png!)))
        data.items.add(new File([blob], `image-${index}.png`, { type: 'image/png' }))
      }
      const target = document.querySelector(selector) ?? document.body
      const init = { bubbles: true, cancelable: true }
      target.dispatchEvent(
        type === 'paste'
          ? new ClipboardEvent('paste', { ...init, clipboardData: data })
          : new DragEvent('drop', { ...init, dataTransfer: data })
      )
    },
    { count, selector, type }
  )
}

const mainImage = (page: Page) => page.locator('img[alt="Main image"]')
const layers = (page: Page) => page.locator('[data-overlay-id]')

test('one paste creates exactly one image, and each paste is one undo step', async ({
  app,
  page,
}) => {
  await app.openEditor()
  await expect(page.getByText(UPLOAD_PROMPT, { exact: true })).toBeVisible()

  // ⌘V fires this paste event; headless macOS Chromium has no menu to map
  // the shortcut, so the spec dispatches the event the shortcut produces.
  // A paste on the empty canvas makes the main image, and nothing else.
  await dispatchImages(page, 'paste', 'body', 1)
  await expect(mainImage(page)).toHaveCount(1)
  await expect(layers(page)).toHaveCount(0)
  await expect(page.getByRole('button', { exact: true, name: 'Delete slide' })).toHaveCount(0)

  // A second paste adds one layer over the composition.
  await dispatchImages(page, 'paste', 'body', 1)
  await expect(layers(page)).toHaveCount(1)
  await expect(mainImage(page)).toHaveCount(1)

  // Pasting three files at once adds three layers, undone together.
  await dispatchImages(page, 'paste', 'body', 3)
  await expect(layers(page)).toHaveCount(4)
  await page.keyboard.press('ControlOrMeta+z')
  await expect(layers(page)).toHaveCount(1)
  await page.keyboard.press('ControlOrMeta+Shift+z')
  await expect(layers(page)).toHaveCount(4)
})

test('the Templates sheet opens from the editor and closes again', async ({ app, page }) => {
  await app.openEditor()
  const templates = page.getByRole('button', { exact: true, name: 'Templates' })
  await templates.click()
  // The modal sheet hides the rest of the page, so the open dialog is the proof.
  const library = page.getByRole('dialog', { name: 'Templates' })
  await expect(library).toBeVisible()
  await library.getByRole('button', { name: 'Close templates' }).click()
  await expect(library).toBeHidden()
  await expect(templates).toHaveAttribute('aria-expanded', 'false')
})

test('a drop on the upload area is imported once', async ({ app, page }) => {
  await app.openEditor()
  await expect(page.getByText(UPLOAD_PROMPT, { exact: true })).toBeVisible()
  await dispatchImages(page, 'drop', '[data-local-dropzone]', 1)
  await expect(mainImage(page)).toHaveCount(1)
  // The global drop handler used to import the same drop again as a layer.
  // eslint-disable-next-line no-restricted-syntax -- Proves the drop is not imported twice; an absence needs a window.
  await page.waitForTimeout(600)
  await expect(layers(page)).toHaveCount(0)
})

test('Start over asks first, by mouse or keyboard, and Remove can be undone', async ({
  app,
  page,
}) => {
  await app.openEditor()
  await dispatchImages(page, 'drop', '[data-local-dropzone]', 1)
  await expect(mainImage(page)).toHaveCount(1)
  await page.getByRole('button', { exact: true, name: 'Add Text' }).first().click()
  const text = page.locator('[data-text-overlay-id]')
  await expect(text).toHaveCount(1)

  // Escape cancels and keeps the design.
  await page.getByRole('button', { exact: true, name: 'More' }).click()
  await page.getByRole('menuitem', { name: 'Start over' }).click()
  const dialog = page.getByRole('alertdialog', { name: 'Start over?' })
  await expect(dialog).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(text).toHaveCount(1)

  // Cancel by mouse also keeps it.
  await page.getByRole('button', { exact: true, name: 'More' }).click()
  await page.getByRole('menuitem', { name: 'Start over' }).click()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(text).toHaveCount(1)

  // Confirming by keyboard resets the design and keeps the screenshot.
  await page.getByRole('button', { exact: true, name: 'More' }).click()
  await page.getByRole('menuitem', { name: 'Start over' }).click()
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(dialog.getByRole('button', { name: 'Start over' })).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(dialog).toBeHidden()
  await expect(text).toHaveCount(0)
  await expect(mainImage(page)).toHaveCount(1)

  // Remove takes only the screenshot, and its toast undoes it.
  await removeScreenshot(page)
  await expect(mainImage(page)).toHaveCount(0)
  await page.getByRole('button', { exact: true, name: 'Undo' }).click()
  await expect(mainImage(page)).toHaveCount(1)
})

async function countVisibleInteractiveControls(page: Page, rootSelector: string): Promise<number> {
  return page.evaluate((selector) => {
    const root = document.querySelector(selector)
    if (!root) return -1
    const candidates = root.querySelectorAll(
      'button, a[href], input:not([type="hidden"]), select, textarea, [role="tab"], [role="slider"], [role="switch"]'
    )
    let count = 0
    for (const element of candidates) {
      if (element.classList.contains('sr-only')) continue
      const style = window.getComputedStyle(element)
      if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') {
        continue
      }
      const rect = element.getBoundingClientRect()
      if (rect.width > 0 && rect.height > 0) count++
    }
    return count
  }, rootSelector)
}

test('empty and loaded /editor stay calm, bounded in control density, and readable at 1280x800 and 1440x900', async ({
  app,
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 })
  await app.openEditor()
  await expect(page.getByText(UPLOAD_PROMPT, { exact: true })).toBeVisible()

  // Desktop editors use 85% of the browser's default 16px root and zero horizontal overflow.
  const rootFontSize = await page.evaluate(() =>
    parseFloat(window.getComputedStyle(document.documentElement).fontSize)
  )
  expect(rootFontSize).toBeCloseTo(16 * 0.85, 2)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(1280)

  // Calm empty canvas: Inspector hidden, <= 20 editor controls, <= 10 header controls, zero disabled header controls.
  await expect(page.getByRole('complementary', { name: 'Inspector', exact: true })).toHaveCount(0)
  const emptyHeaderCount = await countVisibleInteractiveControls(
    page,
    '[data-testid="editor-header"]'
  )
  expect(emptyHeaderCount).toBeGreaterThan(0)
  expect(emptyHeaderCount).toBeLessThanOrEqual(10)
  const emptyEditorCount = await countVisibleInteractiveControls(
    page,
    '[data-platform-variant="editor"] .notranslate'
  )
  expect(emptyEditorCount).toBeGreaterThan(0)
  expect(emptyEditorCount).toBeLessThanOrEqual(20)
  await expect(page.locator('[data-testid="editor-header"] button:disabled')).toHaveCount(0)

  // Load a screenshot and check loaded control density & header ergonomics at 1280x800.
  await dispatchImages(page, 'drop', '[data-local-dropzone]', 1)
  await expect(mainImage(page)).toHaveCount(1)
  await expect(page.getByRole('complementary', { name: 'Inspector', exact: true })).toBeVisible()

  const loadedHeaderCount = await countVisibleInteractiveControls(
    page,
    '[data-testid="editor-header"]'
  )
  expect(loadedHeaderCount).toBeGreaterThan(0)
  expect(loadedHeaderCount).toBeLessThanOrEqual(10)

  // Publish label stays visible at 1280px width.
  const publishLabel = page.locator(
    '[data-testid="editor-header"] button[aria-label="Publish"] span',
    {
      hasText: 'Publish',
    }
  )
  await expect(publishLabel).toBeVisible()

  // Consolidated View menu exposes all canvas aids + Keyboard shortcuts, with zero duplication in More.
  await page.getByTestId('editor-view-menu').click()
  await expect(page.getByRole('menuitemcheckbox', { name: 'Rulers', exact: true })).toBeVisible()
  await expect(page.getByRole('menuitem', { name: /Ruler interval/ })).toBeVisible()
  await expect(page.getByRole('menuitemcheckbox', { name: 'Grid', exact: true })).toBeVisible()
  await expect(
    page.getByRole('menuitemcheckbox', { name: 'Snap while dragging', exact: true })
  ).toBeVisible()
  await expect(
    page.getByRole('menuitemcheckbox', { name: 'Rule of thirds', exact: true })
  ).toBeVisible()
  await expect(page.getByRole('menuitem', { name: /Safe zone/ })).toBeVisible()
  await expect(
    page.getByRole('menuitemcheckbox', { name: 'Include guides in exports', exact: true })
  ).toBeVisible()
  await expect(
    page.getByRole('menuitem', { name: 'Keyboard shortcuts', exact: true })
  ).toBeVisible()
  await page.keyboard.press('Escape')

  await page.getByRole('button', { exact: true, name: 'More' }).click()
  await expect(page.getByRole('menuitem', { name: 'Keyboard shortcuts', exact: true })).toHaveCount(
    0
  )
  await page.keyboard.press('Escape')

  // Default loaded tabs stay within <= 35 visible controls per panel.
  const composeDesignCount = await countVisibleInteractiveControls(
    page,
    'aside[aria-label="Compose"]'
  )
  expect(composeDesignCount).toBeLessThanOrEqual(35)
  const inspectorEditCount = await countVisibleInteractiveControls(
    page,
    'aside[aria-label="Inspector"]'
  )
  expect(inspectorEditCount).toBeLessThanOrEqual(35)

  // Curated BG tab renders 12 Magic Gradients + explicit expander instead of 235+ swatches.
  await page.getByRole('button', { exact: true, name: 'BG' }).click()
  const magicSwatches = page.locator(
    'aside[aria-label="Compose"] button[aria-label^="Magic gradient "]'
  )
  await expect(magicSwatches).toHaveCount(12)
  const showAllMagic = page.getByRole('button', { name: /^Show all \d+ magic gradients$/ })
  await expect(showAllMagic).toBeVisible()
  await showAllMagic.click()
  expect(await magicSwatches.count()).toBeGreaterThan(12)

  // Verify zero overflow at 1440x900 as well.
  await page.setViewportSize({ width: 1440, height: 900 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(1440)
})

test('UX-5 consolidated presets, single-home controls, single Layers toolbar, immediate Frame apply, and unified Motion timeline', async ({
  app,
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await app.openEditor()
  await dispatchImages(page, 'drop', '[data-local-dropzone]', 1)
  await expect(mainImage(page)).toHaveCount(1)

  const compose = page.getByRole('complementary', { name: 'Compose', exact: true })
  const inspector = page.getByRole('complementary', { name: 'Inspector', exact: true })

  // Design tab: Templates & Looks (no Design Themes), Workspace Brand vs Personal Presets, Assets & Stickers.
  await expect(
    compose.getByRole('button', { name: 'Templates & Looks', exact: true })
  ).toBeVisible()
  await expect(compose.getByRole('button', { name: 'Design Themes', exact: true })).toHaveCount(0)
  await expect(compose.getByText('Workspace Brand', { exact: true })).toBeVisible()
  await expect(compose.getByText('Personal Presets', { exact: true })).toBeVisible()
  await compose.getByRole('button', { name: 'Assets & Stickers', exact: true }).click()
  await compose.getByRole('button', { name: 'Add Cube Black', exact: true }).click()
  await expect(layers(page)).toHaveCount(1)

  // Layers tab: strictly layer stack with ONE reorder toolbar per layer and no 3D Objects section.
  await compose.getByRole('button', { name: 'Layers', exact: true }).click()
  await expect(compose.getByRole('button', { name: '3D Objects', exact: true })).toHaveCount(0)
  await expect(compose.locator('[data-layer-reorder-toolbar="true"]')).toHaveCount(1)

  // Frame tab: clicking Browser frame applies immediately and Undo reverts it.
  await compose.getByRole('button', { name: 'Frame', exact: true }).click()
  await compose.getByRole('button', { name: 'Browser frame' }).click()
  await expect(compose.getByRole('button', { name: /Apply .* frame/ })).toHaveCount(0)
  await expect(page.getByRole('main').locator('[data-frame-box="browser"]')).toHaveCount(1)
  await page.keyboard.press('ControlOrMeta+z')
  await expect(page.getByRole('main').locator('[data-frame-box="browser"]')).toHaveCount(0)

  // Right > Edit: Size & Position owns Scale + 9-point Position; Right > 3D has no Zoom/Scale toggle.
  await page
    .getByRole('button', { name: 'Clear selection', exact: true })
    .click()
    .catch(() => undefined)
  await expect(
    inspector.getByRole('button', { name: 'Size & Position', exact: true })
  ).toBeVisible()
  await expect(inspector.getByRole('slider', { name: 'Scale' })).toHaveCount(1)
  await inspector.getByRole('button', { name: '3D', exact: true }).click()
  // Zoom is a gallery of named presets, not a second scale control.
  await expect(inspector.getByRole('slider', { name: /Zoom|Scale/ })).toHaveCount(0)
  await inspector.getByRole('button', { name: 'Zoom', exact: true }).click()
  await expect(inspector.getByRole('button', { name: 'Apply Zoom Center' })).toBeVisible()
  await expect(inspector.getByText('3D Tilt', { exact: true })).toBeVisible()

  // Right > Motion + Timeline: one unified timeline with Motion presets populating standard tracks.
  await inspector.getByRole('button', { name: 'Motion', exact: true }).click()
  await inspector.getByRole('button', { name: 'Motion presets', exact: true }).click()
  await inspector.getByRole('button', { name: /Fade in/ }).click()
  await expect(page.locator('[data-motion-tracks] [data-keyframe]')).toHaveCount(2)
  await expect(page.getByRole('button', { name: 'Clear animations', exact: true })).toHaveCount(1)
  await page.getByRole('button', { name: 'Clear animations', exact: true }).click()
  await expect(page.locator('[data-motion-tracks] [data-keyframe]')).toHaveCount(0)
})
