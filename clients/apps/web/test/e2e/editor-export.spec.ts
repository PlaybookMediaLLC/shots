import {
  expect,
  getE2EUrl,
  openEditor,
  type Page,
  quietProductToursIn,
  removeScreenshot,
  test,
} from './framework'

test.use({ workspaceOptions: { plan: 'pro' } })

const image = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACXBIWXMAAAPoAAAD6AG1e1JrAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==',
  'base64'
)

async function uploadImage(page: Page) {
  const fileChooser = page.waitForEvent('filechooser')
  await page.getByText('Drag & drop, click to browse, or paste', { exact: true }).click()
  await (
    await fileChooser
  ).setFiles({
    buffer: image,
    mimeType: 'image/png',
    name: 'editor-e2e.png',
  })
  await expect(page.getByRole('button', { exact: true, name: 'Export' })).toBeEnabled()
}

test(
  'an authenticated user can upload an image and export a PNG',
  { tag: '@smoke' },
  async ({ app, page }) => {
    await app.openEditor()
    await uploadImage(page)

    const save = page.getByRole('button', { exact: true, name: 'Export' })
    await save.click()
    await page.getByRole('button', { exact: true, name: 'PNG' }).click()
    const exportButton = page.getByRole('button', { name: 'Export as PNG' })
    await expect(exportButton).toBeVisible()

    const download = page.waitForEvent('download')
    await exportButton.click()
    expect((await download).suggestedFilename()).toMatch(/\.png$/)
  }
)

test('cached shadow and object thumbnails remain readable by the canvas and PNG export', async ({
  browser,
  page,
}) => {
  // A fresh context keeps the real browser cache: the CDN header fixture uses
  // routing, which disables it and would hide a non-CORS thumbnail response.
  const context = await browser.newContext({
    baseURL: getE2EUrl('/'),
    // This context needs neither synthetic client headers nor CDN routing.
    extraHTTPHeaders: {},
    storageState: await page.context().storageState(),
    viewport: { width: 1600, height: 1000 },
  })
  try {
    await quietProductToursIn(context)
    const editor = await context.newPage()
    await openEditor(editor)
    await uploadImage(editor)
    await editor.getByRole('button', { name: 'BG', exact: true }).click()
    await editor.getByRole('button', { name: 'Light & Shadow', exact: true }).click()
    const shadow = editor.getByRole('button', { name: 'Shadow 1', exact: true })
    await shadow.locator('img').evaluate((image: HTMLImageElement) => image.decode())
    await shadow.click()
    const overlays = editor
      .locator('[data-html-canvas="true"]:visible')
      .getByRole('img', { name: /^(Shadow overlay|Overlay)$/ })
    await expect(overlays).toHaveCount(1)

    await editor.getByRole('button', { name: 'Design', exact: true }).click()
    const assets = editor.getByRole('button', { name: 'Assets & Stickers', exact: true })
    if ((await assets.getAttribute('aria-expanded')) !== 'true') await assets.click()
    const cube = editor.getByRole('button', { name: 'Add Cube Black', exact: true })
    await cube.locator('img').evaluate((image: HTMLImageElement) => image.decode())
    await cube.click()
    await expect(overlays).toHaveCount(2)
    for (const overlay of await overlays.all()) {
      expect(
        await overlay.evaluate(
          (image: HTMLImageElement) => image.complete && image.naturalWidth > 0
        )
      ).toBe(true)
    }

    await editor.getByRole('button', { name: 'Export', exact: true }).click()
    await editor.getByRole('button', { name: 'PNG', exact: true }).click()
    const download = editor.waitForEvent('download')
    await editor.getByRole('button', { name: 'Export as PNG', exact: true }).click()
    expect(await (await download).failure()).toBeNull()
    expect((await download).suggestedFilename()).toMatch(/\.png$/)
  } finally {
    await context.close()
  }
})

test('an authenticated user can prepare a social aspect ratio, style it, and clear the draft', async ({
  app,
  page,
}) => {
  await app.openEditor()
  await uploadImage(page)

  await page.getByRole('button', { exact: true, name: '4:3' }).click()
  await page.getByRole('button', { name: /Post\s+1:1/ }).click()
  await expect(page.getByRole('banner').getByRole('button', { name: /1:1/ })).toBeVisible()

  await page.getByRole('button', { exact: true, name: 'BG' }).click()
  await expect(page.getByText('Custom Background', { exact: true })).toBeVisible()
  await page.getByRole('button', { exact: true, name: 'Transparent' }).click()

  await removeScreenshot(page)
  await expect(
    page.getByText('Drag & drop, click to browse, or paste', { exact: true })
  ).toBeVisible()
})

test(
  'Use in post converges onto the canonical Publish handoff and attaches the design',
  { tag: '@journey' },
  async ({ app, page }) => {
    await app.openEditor()
    await uploadImage(page)
    await page.getByRole('button', { exact: true, name: 'Export' }).click()
    await page.getByRole('button', { exact: true, name: 'PNG' }).click()
    await page.getByRole('button', { exact: true, name: 'Use in post' }).click()
    // Converges onto the canonical 1-click Publish side-sheet for a single still PNG
    // (zero Prepare post modal, zero extra publish-menu confirmation popover).
    await expect(page.getByRole('dialog', { name: 'Prepare post' })).toHaveCount(0)
    await expect(page.getByTestId('publish-menu')).toHaveCount(0)
    const workspace = page.getByTestId('publish-workspace')
    await expect(workspace).toBeVisible({ timeout: 60_000 })
    await expect(workspace).toHaveAttribute('data-layout', 'side-sheet')
    await page.waitForURL((url) => /^\/publish\/[^/]+$/.test(url.pathname), { timeout: 90_000 })
    await expect(page.getByTestId('media-strip-item')).toHaveCount(1, { timeout: 60_000 })
    await expect(
      page.getByRole('textbox', { name: 'Draft body' }).locator('img[src*="/api/v1/assets/"]')
    ).toHaveCount(1)
  }
)

test('editor output flows expose 3 clear verbs across 1024px/1280px/1440px, unified Export, Share link copy, and inline autosave pill', async ({
  app,
  page,
}) => {
  await app.openEditor()
  await uploadImage(page)

  // Left project pill shows quiet inline "Local draft" status before saving as a cloud project.
  await expect(page.getByTestId('project-inline-status')).toHaveText('Local draft')

  // Right header shows Share, Publish, and Export labels at 1024px, 1280px, and 1440px.
  for (const width of [1024, 1280, 1440]) {
    await page.setViewportSize({ width, height: 800 })
    const header = page.getByTestId('editor-header')
    await expect(header.getByRole('button', { exact: true, name: 'Share' })).toBeVisible()
    await expect(
      header.getByRole('button', { exact: true, name: 'Publish' }).locator('span')
    ).toBeVisible()
    await expect(header.getByRole('button', { exact: true, name: 'Export' })).toBeVisible()
  }

  // Legacy "Export video…" is retired from the More menu.
  await page.getByRole('button', { exact: true, name: 'More' }).click()
  await expect(page.getByRole('menuitem', { name: 'Export video…' })).toHaveCount(0)
  await page.keyboard.press('Escape')

  // Export popover uses "Save to Library" and omits duplicate "Embed or share a link".
  await page.getByRole('button', { exact: true, name: 'Export' }).click()
  await expect(page.getByRole('button', { exact: true, name: 'Save to Library' })).toBeVisible()
  await expect(page.getByRole('button', { exact: true, name: 'Use in post' })).toBeVisible()
  await expect(page.getByText('Embed or share a link')).toHaveCount(0)
  await page.keyboard.press('Escape')

  // Share dialog uses "Create share link" instead of "Publish link".
  await page.getByRole('button', { exact: true, name: 'Share' }).click()
  const shareDialog = page.getByRole('dialog', { name: 'Share design' })
  await expect(
    shareDialog.getByRole('button', { exact: true, name: 'Create share link' })
  ).toBeVisible()
  await expect(shareDialog.getByRole('button', { name: 'Publish link' })).toHaveCount(0)
  await page.keyboard.press('Escape')

  // Opening Export while Timeline is active auto-selects MP4.
  await page.getByRole('button', { exact: true, name: 'Animate' }).click()
  await page.getByRole('button', { exact: true, name: 'Export' }).click()
  await expect(
    page.getByRole('group', { name: 'Format' }).getByRole('button', { exact: true, name: 'MP4' })
  ).toHaveAttribute('aria-pressed', 'true')
  await page.keyboard.press('Escape')

  // Saving as a cloud project switches the inline pill to "Saved".
  await page.getByRole('button', { exact: true, name: 'Save as project' }).click()
  await page.getByLabel('Project name').fill('Output flow check')
  await page.getByRole('button', { exact: true, name: 'Save project' }).click()
  await expect(page.getByTestId('project-inline-status')).toHaveText('Saved', { timeout: 30_000 })
})

test(
  'text can be typed on the canvas, and exports as typed',
  { tag: '@journey' },
  async ({ app, page }) => {
    await app.openEditor()
    await page.getByRole('button', { exact: true, name: 'Start with text' }).click()
    const field = page.getByRole('textbox', { name: 'Edit text', exact: true })
    await expect(field).toBeFocused()
    // Backspace edits the words; it must not reach the canvas shortcut that deletes the layer.
    await page.keyboard.type('Launch day')
    await page.keyboard.press('Backspace')
    await page.keyboard.press('Escape')
    await expect(field).toHaveCount(0)
    const layer = page.locator('[data-text-overlay-id]')
    await expect(layer).toHaveText('Launch da')

    // Double-click opens it again, without starting a drag.
    const before = await layer.boundingBox()
    await layer.dblclick()
    await expect(field).toBeFocused()
    await page.keyboard.type('Ship it')
    await page.keyboard.press('ControlOrMeta+Enter')
    await expect(layer).toHaveText('Ship it')
    expect(Math.abs((await layer.boundingBox())!.y - before!.y)).toBeLessThan(2)

    await page.getByRole('button', { exact: true, name: 'Export' }).click()
    await page.getByRole('button', { exact: true, name: 'PNG' }).click()
    const download = page.waitForEvent('download')
    await page.getByRole('button', { name: /^Export as PNG/ }).click()
    expect((await download).suggestedFilename()).toMatch(/\.png$/)
  }
)

test(
  'a design is saved to the workspace on leaving the editor',
  { tag: '@journey' },
  async ({ app, page }) => {
    await app.openEditor()
    await uploadImage(page)
    await page.getByRole('link', { name: 'Library', exact: true }).first().click()
    await expect(page).toHaveURL(/\/library/)
    await expect(page.getByText('Untitled screenshot', { exact: true }).first()).toBeVisible({
      timeout: 30_000,
    })
  }
)
