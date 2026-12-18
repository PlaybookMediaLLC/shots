import sharp from 'sharp'
import { z } from 'zod'
import { bodyPosts } from '@/lib/write/versions'
import { plateBodySchema } from '@/lib/write/document'
import {
  addBatchRows,
  chooseOption,
  openNewDraft,
  postMenu,
  createUploadedAsset,
  apiRequest,
  draftEditor,
  editorMore,
  expect,
  expectSaved,
  type Locator,
  openNewBatch,
  saveBatchDrafts,
  test,
} from './framework'
import { importedBody } from '@/lib/write/import-text'

test.use({ actionTimeout: 30_000 })

test(
  'a framed workspace export returns to its draft for explicit attachment',
  { tag: '@journey' },
  async ({ app, page, startWorkspace }) => {
    const errors: string[] = []
    page.on('pageerror', (error) => errors.push(error.message))
    await startWorkspace({ channels: ['x', 'linkedin'] })
    await openNewBatch(page, app)
    const png = await sharp({
      create: { width: 640, height: 360, channels: 3, background: '#e5eef8' },
    })
      .png()
      .toBuffer()
    await addBatchRows(page, 'caption,asset,channels\nFrame handoff,source.png,x', {
      name: 'source.png',
      mimeType: 'image/png',
      buffer: png,
    })
    const [id] = await saveBatchDrafts(page)
    const url = `/publish/${id}`
    const before = (await apiRequest(page, `/api/v1/content-drafts/${id}`)).body as {
      assetIds: string[]
    }
    await page.goto(url)
    await editorMore(page, 'Manage media')
    const opened = page.context().waitForEvent('page')
    await page.getByRole('link', { name: 'Frame in Shots editor', exact: true }).click()
    const editor = await opened
    editor.setDefaultTimeout(30_000)
    editor.on('pageerror', (error) => errors.push(error.message))
    await editor.waitForLoadState('domcontentloaded')
    // Loading the source resets the canvas controls; wait for that handoff to finish.
    await expect
      .poll(() => new URL(editor.url()).searchParams.get('asset'), { timeout: 60_000 })
      .toBeNull()
    await editor.getByRole('button', { name: 'Frame', exact: true }).click()
    await expect(editor.getByRole('button', { name: 'Frame', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    await editor.getByRole('button', { name: 'Browser frame', exact: true }).click()
    await expect(editor.locator('#image-render-card [data-frame-box="browser"]')).toBeVisible()
    await editor.getByRole('button', { name: 'Export', exact: true }).click()
    await editor.getByRole('button', { name: 'PNG', exact: true }).click()
    await editor.getByRole('button', { name: 'Save to Library', exact: true }).click()
    const review = editor.getByRole('link', { name: 'Review export in draft', exact: true })
    await expect(review).toBeVisible({ timeout: 90_000 })
    const destination = (await review.getAttribute('href'))!
    const assetId = new URL(destination, 'http://localhost').searchParams.get('attach')!
    expect(assetId).not.toBe(before.assetIds[0])
    // Exporting has not altered the draft or replaced its original upload.
    expect(
      ((await apiRequest(page, `/api/v1/content-drafts/${id}`)).body as { assetIds: string[] })
        .assetIds
    ).toEqual(before.assetIds)
    await review.click()
    await expect(editor.getByAltText('Framed export', { exact: true })).toBeVisible()
    await editor.getByRole('button', { name: 'Attach framed export', exact: true }).click()
    await expect(editor.getByTestId('media-strip-item')).toHaveCount(2)
    await expectSaved(editor)
    await editor.reload()
    const after = (await apiRequest(editor, `/api/v1/content-drafts/${id}`)).body as {
      assetIds: string[]
    }
    expect(after.assetIds).toEqual(expect.arrayContaining([...before.assetIds, assetId]))
    const bytes = await editor.request.get(`/api/v1/assets/${assetId}/content`)
    expect(bytes.status()).toBe(200)
    const metadata = await sharp(await bytes.body()).metadata()
    expect(metadata.width).toBeGreaterThan(640)
    await editor.screenshot({ path: '.context/shots/typefully-frame-handoff.png' })
    expect(errors).toEqual([])
    await editor.close()
  }
)

test(
  'dragging a thread post preserves its contents and ordering after refresh',
  { tag: '@journey' },
  async ({ app, page, startWorkspace }) => {
    const workspace = await startWorkspace({ channels: ['x', 'linkedin'] })
    const created = await apiRequest(page, '/api/v1/content-drafts', {
      method: 'POST',
      body: {
        title: 'Thread order',
        plainText: 'First\nSecond\nThird',
        body: importedBody(['First', 'Second', 'Third']),
        channelConnectionIds: [workspace.channels.x],
      },
    })
    expect(created.status).toBe(201)
    await page.setViewportSize({ width: 1600, height: 1000 })
    await app.open(`/publish/${(created.body as { id: string }).id}`)
    await page.getByRole('button', { name: 'Draft details', exact: true }).click()
    const resize = page.getByRole('separator', { name: 'Resize sidebar' })
    const initialWidth = Number(await resize.getAttribute('aria-valuenow'))
    await resize.focus()
    await page.keyboard.press('ArrowLeft')
    await page.keyboard.press('ArrowLeft')
    await expect(resize).toHaveAttribute('aria-valuenow', String(initialWidth + 64))
    // A wider sidebar reflows the page a moment later; measure only what has
    // stopped moving.
    const settled = (target: Locator) =>
      expect
        .poll(async () => {
          const before = JSON.stringify(await target.boundingBox())
          // eslint-disable-next-line no-restricted-syntax -- Two measurements a moment apart prove it stopped moving.
          await page.waitForTimeout(200)
          return before === JSON.stringify(await target.boundingBox())
        })
        .toBe(true)
    await settled(resize)
    const handle = await resize.boundingBox()
    expect(handle).not.toBeNull()
    await page.mouse.move(handle!.x + 2, handle!.y + 80)
    await page.mouse.down()
    await page.mouse.move(handle!.x - 78, handle!.y + 80, { steps: 5 })
    await page.mouse.up()
    await expect(resize).toHaveAttribute('aria-valuenow', String(initialWidth + 144))
    const destination = page.locator('[data-post-number="3"]')
    // This resize reflows the page too. A grip that slides away between the
    // hover and the press never starts a drag.
    const grip = page.getByRole('img', { name: 'Drag post 1', exact: true })
    await settled(grip)
    await grip.hover()
    await page.mouse.down()
    // Two moves deliver native dragover; wait for the drop cue before releasing.
    await destination.hover()
    await destination.hover()
    await expect(destination).toHaveClass(/bg-accent/)
    await page.mouse.up()
    await expect(draftEditor(page)).toContainText(/Second[\s\S]*Third[\s\S]*First/)
    await expectSaved(page)
    await app.reload()
    await expect(draftEditor(page)).toContainText(/Second[\s\S]*Third[\s\S]*First/)
  }
)

test(
  'TF-092: a delayed framed export follows its post when another editor moves it',
  { tag: '@journey' },
  async ({ page, startWorkspace }) => {
    const { channels } = await startWorkspace({ channels: ['x'] })
    const asset = await createUploadedAsset(page)
    const id = await openNewDraft(page, {
      channelConnectionIds: [channels.x],
      primaryPlatform: 'x',
      plainText: 'First\nSecond',
      body: importedBody(['First', 'Second']),
    })
    const root = `/api/v1/content-drafts/${id}`
    const posts = async () =>
      bodyPosts(z.object({ body: plateBodySchema }).parse((await apiRequest(page, root)).body).body)
    const original = await posts()
    expect(original).toHaveLength(2)
    const destination = original[1].id
    expect(destination).toBeTruthy()
    const other = await page.context().newPage()
    const release = Promise.withResolvers<void>()
    const started = Promise.withResolvers<void>()
    try {
      await other.goto(`/publish/${id}?attach=${asset}&attachType=image%2Fpng`)
      await chooseOption(other.getByLabel('Media destination post'), 'Post 2')
      await other.route('**/api/v1/assets/' + asset + '/download-url', async (route) => {
        const response = await route.fetch()
        started.resolve()
        await release.promise
        await route.fulfill({ response })
      })
      await other.getByRole('button', { name: 'Attach framed export' }).click()
      await started.promise
      await (
        await postMenu(page, 2)
      )
        .getByRole('menuitem', { name: 'Move post up', exact: true })
        .click()
      await expect.poll(async () => (await posts())[0].id).toBe(destination)
      await expect(other.locator('[aria-label="Draft body"]')).toHaveText(/Second[\s\S]*First/)
      release.resolve()
      await expect(other.getByTestId('draft-media-tools')).toHaveCount(0)
      await expectSaved(other)
      await other.reload()
      await expect
        .poll(async () =>
          (await posts())
            .filter((post) => JSON.stringify(post.blocks).includes(asset))
            .map((post) => post.id)
        )
        .toEqual([destination])
    } finally {
      release.resolve()
      await other.close()
    }
  }
)
