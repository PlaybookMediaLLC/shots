import { createHash } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import sharp from 'sharp'
import { z } from 'zod'
import {
  addBatchRows,
  apiRequest,
  caretAtDocumentEnd,
  chooseOption,
  db,
  draftEditor,
  editorMore,
  expect,
  expectSaved,
  fillDraftTime,
  galleryFiles,
  openNewBatch,
  openNewDraft,
  saveBatchDrafts,
  signedAssetSchema,
  startHttpMockServer,
  test,
  uploadSignedAsset,
} from './framework'
import { importedBody } from '@/lib/write/import-text'

test.use({ actionTimeout: 30_000 })
const fixture = (name: string) => `test/fixtures/typefully-media/${name}`
test(
  'phone previews fit the sidebar, weighted long text expands, and link cards offer only real controls',
  { tag: '@journey' },
  async ({ app, page, startWorkspace }) => {
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    await startWorkspace({ channels: ['x', 'linkedin'] })
    const url = `https://example.com/${'path'.repeat(100)}`
    const text = 'a'.repeat(250) + ' ' + url
    await page.route('**/api/v1/content-drafts/link-card?*', (route) =>
      route.fulfill({
        json: {
          url,
          title: 'Linked resource',
          description: 'Fetched metadata',
          image: null,
          siteName: 'Example',
        },
      })
    )
    const id = await openNewDraft(page)
    await draftEditor(page).fill(text)
    await expectSaved(page)
    // X makes the card itself and its API cannot remove it, so no removal control is offered.
    const links = page.getByRole('region', { name: 'Link previews' })
    await expect(page.getByTestId('provider-cards')).toContainText('X makes its own card')
    await expect(links.getByRole('button', { name: 'Remove preview' })).toHaveCount(0)
    // LinkedIn makes no card from the text and Shots sends none.
    await page.getByTestId('platform-tab-linkedin').click()
    await expect(page.getByTestId('plain-links')).toBeVisible()
    await page.getByTestId('platform-tab-x').click()
    await page.getByRole('button', { name: 'Preview', exact: true }).click()
    const preview = page.getByTestId('preview-x')
    await expect(preview.getByRole('button', { name: 'Show more', exact: true })).toHaveCount(0)
    await expect(preview.getByTestId('post-link-preview')).toContainText('Linked resource')
    // Preview takes the draft's place, so editing means going back to it; the URL stayed in the text.
    await page.getByRole('button', { name: 'Preview', exact: true }).click()
    await expect(draftEditor(page)).toContainText(url)
    await draftEditor(page).fill(text + ' 👩🏽‍💻'.repeat(10) + ' ending')
    await expectSaved(page)
    await page.getByRole('button', { name: 'Preview', exact: true }).click()
    await expect(preview.getByRole('button', { name: 'Show more', exact: true })).toBeVisible()
    await expect(preview).not.toContainText('ending')
    await preview.getByRole('button', { name: 'Show more', exact: true }).click()
    await expect(preview).toContainText('ending')
    await chooseOption(page.getByLabel('Preview device'), /^iPhone 17 Pro Max/)
    await expect(page.getByTestId('preview-device-content')).toHaveCSS('width', '440px')
    await expect
      .poll(async () => {
        const box = await preview.boundingBox(),
          parent = await page.getByTestId('preview-scroll').boundingBox()
        return !!box && !!parent && box.width <= parent.width + 1 && box.x >= parent.x - 1
      })
      .toBe(true)
    await page.setViewportSize({ width: 390, height: 844 })
    await expect
      .poll(async () => {
        const box = await preview.boundingBox()
        return !!box && box.x >= -1 && box.x + box.width <= 391
      })
      .toBe(true)
    await app.reload()
    await expect(draftEditor(page)).toContainText('ending')
    const saved = (await apiRequest(page, `/api/v1/content-drafts/${id}`)).body as {
      plainText: string
    }
    expect(saved.plainText).toContain(url)
    expect(errors).toEqual([])
  }
)

test(
  'uploaded video plays in preview and imported PDFs render both carousel pages after reload',
  { tag: '@journey' },
  async ({ app, page, startWorkspace }) => {
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    await startWorkspace({ channels: ['x', 'linkedin'] })
    await openNewBatch(page, app)
    await addBatchRows(
      page,
      'caption,asset,channels\nMoving picture,preview.mp4,x\nTwo-page document,preview.pdf,linkedin',
      [fixture('preview.mp4'), fixture('preview.pdf')]
    )
    const [videoURL, pdfURL] = (await saveBatchDrafts(page)).map((id) => `/publish/${id}`)
    await page.goto(videoURL)
    await page.getByRole('button', { name: 'Preview', exact: true }).click()
    const video = page.getByTestId('preview-x').getByLabel('Attached video')
    await expect(video).toBeVisible()
    await expect
      .poll(() => video.evaluate((el: HTMLVideoElement) => el.readyState))
      .toBeGreaterThan(0)
    expect(await video.evaluate((el: HTMLVideoElement) => el.videoWidth)).toBe(64)
    await video.evaluate((el: HTMLVideoElement) => el.play())
    await expect
      .poll(() => video.evaluate((el: HTMLVideoElement) => el.currentTime))
      .toBeGreaterThan(0)
    await app.reload()
    await page.getByRole('button', { name: 'Preview', exact: true }).click()
    await expect(video).toBeVisible()
    await page.goto(pdfURL)
    await page.getByRole('button', { name: 'Preview', exact: true }).click()
    const carousel = page.getByTestId('pdf-carousel')
    await expect(carousel.getByTestId('pdf-page-count')).toHaveText('2 pages', {
      timeout: 45_000,
    })
    await expect
      .poll(() =>
        carousel
          .locator('canvas')
          .evaluate(
            (el: HTMLCanvasElement) => el.getContext('2d')!.getImageData(20, 20, 1, 1).data[2]
          )
      )
      .toBe(255)
    await carousel.getByRole('button', { name: 'Next →', exact: true }).click()
    await expect(
      carousel.getByRole('img', {
        name: 'Document preview, page 2. Use the original PDF for selectable text.',
        exact: true,
      })
    ).toBeVisible()
    await expect
      .poll(() =>
        carousel
          .locator('canvas')
          .evaluate(
            (el: HTMLCanvasElement) => el.getContext('2d')!.getImageData(20, 20, 1, 1).data[0]
          )
      )
      .toBe(255)
    await app.reload()
    await page.getByRole('button', { name: 'Preview', exact: true }).click()
    await expect(carousel.getByTestId('pdf-page-count')).toHaveText('2 pages')
    expect(errors).toEqual([])
  }
)

test(
  'link images and searched GIFs become real workspace assets; article covers preview their stored bytes',
  { tag: '@journey' },
  async ({ app, page, startWorkspace }) => {
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    const workspace = await startWorkspace({ channels: ['x'] })
    const image = await sharp({
      create: { width: 1200, height: 630, channels: 3, background: '#6611bb' },
    })
      .jpeg()
      .toBuffer()
    const gif = await readFile(fixture('preview.gif'))
    const sha256 = createHash('sha256').update(gif).digest('hex')
    const signed = await apiRequest(page, '/api/tenant/assets/upload-url', {
      method: 'POST',
      body: {
        bytes: gif.length,
        classification: 'input',
        contentType: 'image/gif',
        fileName: 'fixture.gif',
        sha256,
      },
    })
    expect(signed.status).toBe(201)
    const stored = signedAssetSchema.parse(signed.body)
    expect(await uploadSignedAsset(page, stored.uploadUrl, [...gif], 'image/gif')).toBe(200)
    expect(
      (
        await apiRequest(page, `/api/tenant/assets/${stored.asset.id}/complete`, {
          method: 'POST',
          body: { sha256 },
        })
      ).status
    ).toBe(200)
    await page.route('**/api/v1/content-drafts/giphy*', (route) =>
      route.fulfill({
        json:
          route.request().method() === 'POST'
            ? { assetId: stored.asset.id, sourceUrl: 'https://giphy.com/gifs/fixture' }
            : {
                items: [
                  {
                    id: 'fixture',
                    title: 'Moving colors',
                    previewUrl: '/api/v1/assets/' + stored.asset.id + '/content',
                    sourceUrl: 'https://giphy.com/gifs/fixture',
                  },
                ],
              },
      })
    )
    const id = await openNewDraft(page)
    await draftEditor(page).fill('Media sources')
    await expectSaved(page)
    // Both discovery and attachment read the page on the server. Serve the
    // fixture through the local stack's existing download allowlist.
    const site = await startHttpMockServer(({ url }) => {
      if (url === '/article')
        return {
          headers: { 'content-type': 'text/html' },
          rawBody:
            '<meta property="og:title" content="Article image"><meta property="og:image" content="/cover.jpg">',
        }
      if (url === '/cover.jpg') return { headers: { 'content-type': 'image/jpeg' }, rawBody: image }
      return { status: 404 }
    })
    try {
      // The browser runs outside the container network.
      await page.route(site.containerUrl + '/cover.jpg', (route) =>
        route.fulfill({ contentType: 'image/jpeg', body: image })
      )
      await editorMore(page, 'Image from link')
      await page.getByLabel('Page URL', { exact: true }).fill(site.containerUrl + '/article')
      await page.getByRole('button', { name: 'Find image', exact: true }).click()
      await page.getByRole('button', { name: 'Attach image', exact: true }).click()
      await expect(page.getByTestId('media-strip-item')).toHaveCount(1)
      expect(site.calls.some((call) => call.url === '/cover.jpg')).toBe(true)
    } finally {
      await site.close()
    }
    await editorMore(page, 'GIF')
    await page.getByLabel('Search GIFs').fill('colors')
    await page.getByRole('button', { name: 'Search', exact: true }).click()
    await page.getByRole('button', { name: 'Attach Moving colors', exact: true }).click()
    await expect(page.getByTestId('media-strip-item')).toHaveCount(2)
    await expectSaved(page)
    await app.reload()
    const draft = (await apiRequest(page, `/api/v1/content-drafts/${id}`)).body as {
      assetIds: string[]
    }
    expect(draft.assetIds).toHaveLength(2)
    const metadata = []
    for (const asset of draft.assetIds) {
      const result = await page.request.get(`/api/v1/assets/${asset}/content`)
      expect(result.status()).toBe(200)
      metadata.push(await sharp(await result.body(), { animated: true }).metadata())
    }
    expect(metadata[0].width).toBe(1200)
    expect(metadata[1].format).toBe('gif')
    expect(metadata[1].pages).toBe(2)
    const created = await apiRequest(page, '/api/v1/content-drafts', {
      method: 'POST',
      body: {
        kind: 'article',
        article: { title: 'An article worth reading', coverAssetId: draft.assetIds[0] },
        body: importedBody(['Article content']),
        plainText: 'Article content',
        assetIds: [draft.assetIds[0]],
        channelConnectionIds: [workspace.channels.x],
      },
    })
    expect(created.status, JSON.stringify(created.body)).toBe(201)
    await app.open(`/publish/${(created.body as { id: string }).id}`)
    await page.getByRole('button', { name: 'Preview', exact: true }).click()
    const preview = page.getByTestId('preview-x')
    await expect(
      preview.getByRole('heading', { name: 'An article worth reading', exact: true })
    ).toBeVisible()
    await expect
      .poll(() =>
        preview
          .getByAltText('Article cover', { exact: true })
          .evaluate((el: HTMLImageElement) => el.naturalWidth)
      )
      .toBe(1200)
    expect(errors).toEqual([])
  }
)

test(
  'TF-112 TF-114: a multi-image X carousel and a separate native Note keep the saved draft intact',
  { tag: '@journey' },
  async ({ page, startWorkspace }) => {
    const workspace = await startWorkspace({ channels: ['x'] })
    const id = await openNewDraft(page, { channelConnectionIds: [workspace.channels.x] })
    const editor = draftEditor(page)
    const caption = 'A week in pictures. https://substack.com/@cori'
    await editor.click()
    await page.keyboard.insertText(caption)
    const files = await galleryFiles()
    await page.locator('input[type=file][aria-label="Insert media"]').setInputFiles(files)
    await expect(editor.locator('figure')).toHaveCount(20)
    await expectSaved(page)
    const before = await apiRequest(page, `/api/v1/content-drafts/${id}`)
    expect(before.body).toMatchObject({
      status: 'draft',
      plainText: expect.stringContaining('A week in pictures'),
    })
    const ordered = (before.body as { body: { type: string; assetId?: string }[] }).body
      .filter((node) => node.type === 'img')
      .map((node) => node.assetId)
    expect(new Set(ordered).size).toBe(20)
    expect((before.body as { assetIds: string[] }).assetIds).toEqual(ordered)
    const widths = await Promise.all(
      ordered.map(async (asset) => {
        const image = await page.request.get(`/api/v1/assets/${asset}/content`)
        expect(image.ok()).toBeTruthy()
        return (await sharp(await image.body()).metadata()).width
      })
    )
    expect(widths).toEqual(files.map((_, index) => 240 + index))
    await page.reload()
    await expect(editor.locator('figure')).toHaveCount(20)
    const toggle = page.getByRole('button', { name: 'Preview', exact: true })
    await toggle.click()
    const row = page.getByRole('region', { name: 'Post media, 20 attachments' })
    await expect(row.locator('figure')).toHaveCount(20)
    await row.press('ArrowRight')
    await expect.poll(() => row.evaluate((el) => el.scrollLeft)).toBeGreaterThan(0)
    await page.getByLabel('Preview device').click()
    await page.getByRole('option', { name: 'iPhone SE' }).click()
    await expect(page.getByTestId('preview-device-content')).toBeVisible()
    await expect(row.locator('figure')).toHaveCount(20)
    await toggle.click()

    await page.getByRole('button', { name: 'More draft actions' }).click()
    await page.getByRole('menuitem', { name: /Prepare a Substack Note/ }).click()
    const note = page.getByTestId('substack-note')
    await expect(note).toContainText(/Left out.*Image 7,/)
    await expect(note.getByRole('link', { name: /Save Image/ })).toHaveCount(6)
    const last = note.getByRole('button', { name: 'Image 7', exact: true })
    await expect(last).toBeDisabled()
    await note.getByRole('button', { name: 'Image 1', exact: true }).click()
    await last.click()
    await expect(last).toHaveAttribute('aria-pressed', 'true')
    await expect(note).toContainText(/Left out.*Image 1,/)
    await note.getByLabel('Note text').fill('Thanks @co')
    await note.getByRole('button', { name: '@cori' }).click()
    await expect(note.getByLabel('Note text')).toHaveValue(/Thanks https:\/\/substack.com\/@cori/)
    const quote = note.getByLabel('Quote an existing Note')
    await quote.fill('https://substack.com.example.test/@cori/note/c-123')
    await expect(note.getByRole('button', { name: 'Open Substack' })).toBeDisabled()
    const original = 'https://substack.com/@cori/note/c-123'
    await quote.fill(original)
    await expect(note.getByRole('link', { name: 'Open original Note' })).toHaveAttribute(
      'href',
      original
    )
    await note.getByRole('button', { name: 'Close', exact: true }).first().click()
    const after = await apiRequest(page, `/api/v1/content-drafts/${id}`)
    expect(after.body).toMatchObject({
      status: 'draft',
      body: (before.body as { body: unknown[] }).body,
    })
    expect((await apiRequest(page, `/api/v1/content-drafts/${id}/posts`)).body).toMatchObject({
      posts: [],
    })
  }
)

test('TF-103: place a manual Substack Note on the calendar without a publishing commitment', async ({
  page,
  startWorkspace,
}) => {
  const workspace = await startWorkspace({ channels: ['x'] })
  const id = await openNewDraft(page, { channelConnectionIds: [workspace.channels.x] })
  await draftEditor(page).click()
  const duplicateKeys: string[] = []
  page.on('console', (message) => {
    if (message.text().includes('two children with the same key'))
      duplicateKeys.push(message.text())
  })
  await page.keyboard.insertText('Keep this original caption.')
  await expectSaved(page)
  await page.getByRole('button', { name: 'More draft actions' }).click()
  await page.getByRole('menuitem', { name: /Prepare a Substack Note/ }).click()
  const note = page.getByTestId('substack-note')
  const text = 'A separate calendar Note.'
  const original = 'https://substack.com/@cori/note/c-423'
  await note.getByLabel('Note text').fill(text)
  expect(duplicateKeys).toEqual([])
  await note.getByLabel('Quote an existing Note').fill(original)
  await note.getByText('Plan on the Shots calendar').click()
  const day = new Date(Date.now() + 48 * 60 * 60 * 1000).toISOString().slice(0, 10)
  await fillDraftTime(note, day, '12:35')
  await note.getByRole('button', { name: 'Plan Note' }).click()
  const open = note.getByRole('link', { name: 'Open saved Note' })
  await expect(open).toBeVisible()
  await open.click()
  await expect(page.getByTestId('native-note')).toContainText('Planned on the calendar')
  await expect(page.getByRole('button', { name: 'Publish now', exact: true })).toHaveCount(0)
  const copy = new URL(page.url()).pathname.split('/').at(-1)
  expect(copy).not.toBe(id)
  const api = `/api/v1/content-drafts/${copy}`
  expect((await apiRequest(page, api)).body).toMatchObject({
    channelConnectionIds: [],
    kind: 'substack',
    plainText: text,
    plannedFor: day + 'T12:35:00.000Z',
    status: 'draft',
    target: { kind: 'substack', url: original },
  })
  expect((await apiRequest(page, api + '/posts')).body).toMatchObject({ posts: [] })
  expect((await apiRequest(page, `/api/v1/content-drafts/${id}`)).body).toMatchObject({
    channelConnectionIds: [workspace.channels.x],
    plannedFor: null,
    status: 'draft',
  })
  await page.getByRole('button', { name: 'Prepare handoff' }).click()
  await expect(note.getByLabel('Note text')).toHaveValue(text)
  await expect(note.getByRole('link', { name: 'Open original Note' })).toHaveAttribute(
    'href',
    original
  )
})

test('TF-113: pasting a draft link previews the source and waits for confirmation', async ({
  page,
  startWorkspace,
}) => {
  const workspace = await startWorkspace({ channels: ['linkedin'] })
  const profile = {
    channelConnectionIds: [workspace.channels.linkedin],
    primaryPlatform: 'linkedin',
  }
  const sourceId = await openNewDraft(page, { ...profile, title: 'Launch day' })
  const sourceUrl = page.url()
  const nextId = await openNewDraft(page, profile)
  const editor = draftEditor(page)
  await editor.click()
  const reply = 'Here is a look behind the scenes.'
  await page.keyboard.insertText(reply)
  await expectSaved(page)
  await editor.evaluate((node, url) => {
    const transfer = new DataTransfer()
    transfer.setData('text/plain', url)
    node.dispatchEvent(
      new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: transfer })
    )
  }, sourceUrl)
  const dialog = page.getByRole('dialog', { name: 'Repost after publishing' })
  await expect(dialog).toContainText('Launch day')
  await expect(dialog.getByLabel('Your comment')).toHaveValue(reply)
  const path = '/api/v1/content-drafts/' + sourceId + '/cross-quotes'
  expect((await apiRequest(page, path)).body).toEqual({ items: [] })
  await dialog.getByLabel('Minutes after publishing').fill('30')
  await dialog.getByRole('button', { name: 'Confirm repost in 30 min' }).click()
  await expect(dialog).toBeHidden()
  expect((await apiRequest(page, path)).body).toMatchObject({
    items: [{ rootDraftId: sourceId, caption: reply, delayMinutes: 30, status: 'PENDING' }],
  })
  expect((await apiRequest(page, '/api/v1/content-drafts/' + nextId)).body).toMatchObject({
    plainText: reply,
    status: 'draft',
  })
})

test('TF-113: confirm a delayed LinkedIn repost, reload the source, then remove it before launch', async ({
  page,
  startWorkspace,
}) => {
  const workspace = await startWorkspace({ channels: ['linkedin'] })
  const id = await openNewDraft(page, {
    channelConnectionIds: [workspace.channels.linkedin],
    primaryPlatform: 'linkedin',
  })
  await draftEditor(page).click()
  await page.keyboard.insertText('The announcement goes live tomorrow.')
  await expectSaved(page)
  const list = page.getByTestId('linked-quotes')
  await list.getByRole('button', { name: 'Repost after publishing' }).click()
  const dialog = page.getByRole('dialog', { name: 'Repost after publishing' })
  const caption = 'A closer look at how this came together.'
  await dialog.getByLabel('Your comment').fill(caption)
  await dialog.getByLabel('Minutes after publishing').fill('0')
  await expect(dialog.getByRole('button', { name: /Confirm repost/ })).toBeDisabled()
  await dialog.getByLabel('Minutes after publishing').fill('45')
  await dialog.getByRole('button', { name: 'Confirm repost in 45 min' }).click()
  await expect(list).toContainText(caption)
  await page.reload()
  await expect(list).toContainText('+45 min · pending')
  const url = `/api/v1/content-drafts/${id}/cross-quotes`
  expect((await apiRequest(page, url)).body).toMatchObject({
    items: [
      {
        caption,
        delayMinutes: 45,
        rootDraftId: id,
        rootChannelConnectionId: workspace.channels.linkedin,
        status: 'PENDING',
      },
    ],
  })
  await list.getByRole('button', { name: 'Cancel repost' }).click()
  await expect(list).not.toContainText(caption)
  expect((await apiRequest(page, url)).body).toMatchObject({ items: [] })
  expect((await apiRequest(page, `/api/v1/content-drafts/${id}/posts`)).body).toMatchObject({
    posts: [],
  })
})

test(
  'TF-110: review open comments, apply only the change, undo and guard a stale proposal',
  { tag: '@journey' },
  async ({ page, app, startWorkspace }) => {
    await startWorkspace({ channels: ['x'] })
    const text = 'A really useful update.'
    const id = await openNewDraft(page, {
      body: [
        { type: 'post_break', id: 'post_intro', children: [{ text: '' }] },
        { type: 'p', children: [{ text }] },
      ],
      plainText: text,
      primaryPlatform: 'x',
    })
    const root = `/api/v1/content-drafts/${id}`
    const saved = async () =>
      (await apiRequest(page, root)).body as {
        body: { id?: string; type: string }[]
        version: number
        plainText: string
        discussions: { threads: { id: string; isResolved?: boolean }[] }
      }
    const before = await saved()
    const postId = before.body.find((n) => n.type === 'post_break')!.id
    let baseVersion = before.version
    for (const [commentId, comment] of [
      ['remove-filler', 'Remove the filler word really.'],
      ['when-available', 'When is this available?'],
    ]) {
      const res = await apiRequest(page, root + '/comments', {
        method: 'POST',
        body: {
          action: 'add',
          commentId,
          text: comment,
          baseVersion,
          anchor: { platform: 'x', postId },
        },
      })
      expect(res.status, JSON.stringify(res.body)).toBe(200)
      baseVersion = (res.body as { version: number }).version
    }
    await app.open(`/publish/${id}?panel=comments`)
    const comments = page.getByTestId('comments-panel')
    await expect(comments.getByTestId('comment-thread')).toHaveCount(2)
    const review = page.getByRole('dialog', { name: 'Review draft and comments' })
    const launch = comments.getByRole('button', { name: 'Address comments' })
    await launch.click()
    await review.getByRole('button', { name: 'Address open comments' }).click()
    await expect(review).toContainText('Will resolve')
    await expect(review).toContainText('Stays open')
    await expect(review).toContainText('A useful update.')
    expect((await saved()).plainText).toContain(text)
    const apply = review.getByRole('button', { name: 'Apply & resolve' })
    await apply.click()
    const check = async () => {
      const draft = await saved()
      return {
        text: draft.plainText.trim(),
        resolved: draft.discussions.threads.filter((t) => t.isResolved).map((t) => t.id),
        count: draft.discussions.threads.length,
      }
    }
    await expect
      .poll(check, { timeout: 20000 })
      .toEqual({ text: 'A useful update.', resolved: ['remove-filler'], count: 2 })
    await review.getByRole('button', { name: 'Undo' }).click()
    await expect.poll(check, { timeout: 20000 }).toEqual({ text, resolved: [], count: 2 })
    await review.getByRole('button', { name: 'Choose comments' }).click()
    const selected = review.getByRole('button', { name: 'Address selected comments' })
    await expect(selected).toBeDisabled()
    await review.getByRole('checkbox', { name: /Remove the filler/ }).check()
    await expect(review).toContainText('1 of 2 selected')
    const sent = page.waitForRequest(
      (request) =>
        request.method() === 'POST' &&
        new URL(request.url()).pathname.endsWith('/content-drafts/assistant')
    )
    await selected.click()
    const { openComments } = (await sent).postDataJSON() as { openComments: string[] }
    expect(openComments).toEqual([expect.stringContaining('Remove the filler word really.')])
    await apply.click()
    await expect
      .poll(check, { timeout: 20000 })
      .toEqual({ text: 'A useful update.', resolved: ['remove-filler'], count: 2 })
    await review.getByRole('button', { name: 'Undo' }).click()
    await expect.poll(check, { timeout: 20000 }).toEqual({ text, resolved: [], count: 2 })
    await review.getByRole('button', { name: 'Address open comments' }).click()
    await expect(apply).toBeVisible()
    await review.getByRole('button', { name: 'Close', exact: true }).first().click()
    await caretAtDocumentEnd(page)
    await page.keyboard.insertText(' Keep this edit.')
    await expectSaved(page)
    await launch.click()
    await apply.click()
    await expect(page.getByText(/draft or its comments changed/)).toBeVisible()
    await expect.poll(check).toEqual({ text: text + ' Keep this edit.', resolved: [], count: 2 })
  }
)

test(
  'TF-110: review a manual LinkedIn version without changing the X original or its comments',
  { tag: '@journey' },
  async ({ page, app, startWorkspace }) => {
    const { channels } = await startWorkspace({ channels: ['x', 'linkedin'] })
    const post = (id: string, text: string) => [
      { type: 'post_break', id, children: [{ text: '' }] },
      { type: 'p', children: [{ text }] },
    ]
    const original = 'The original X post.'
    const manual = 'A really useful update.'
    const id = await openNewDraft(page, {
      body: post('x_intro', original),
      plainText: original,
      primaryPlatform: 'x',
      channelConnectionIds: [channels.x, channels.linkedin],
      platformVersions: {
        schemaVersion: 1,
        versions: [{ channel: 'linkedin', mode: 'manual', body: post('li_intro', manual) }],
      },
    })
    const root = `/api/v1/content-drafts/${id}`
    const draft = z.object({
      version: z.number(),
      plainText: z.string(),
      discussions: z.object({
        threads: z.array(z.object({ id: z.string(), isResolved: z.boolean().optional() })),
      }),
      platformVersions: z.object({
        versions: z.array(z.object({ channel: z.string(), body: z.array(z.unknown()).optional() })),
      }),
    })
    let baseVersion = z
      .object({ version: z.number() })
      .parse((await apiRequest(page, root)).body).version
    for (const [platform, postId, text] of [
      ['x', 'x_intro', 'Check the date on X only.'],
      ['linkedin', 'li_intro', 'Remove the filler word really.'],
    ]) {
      const added = await apiRequest(page, root + '/comments', {
        method: 'POST',
        body: {
          action: 'add',
          commentId: 'review-' + platform,
          text,
          baseVersion,
          anchor: { platform, postId },
        },
      })
      expect(added.status, JSON.stringify(added.body)).toBe(200)
      baseVersion = z.object({ version: z.number() }).parse(added.body).version
    }
    await app.open(`/publish/${id}?panel=comments`)
    await page.getByTestId('platform-tab-linkedin').click()
    const comments = page.getByTestId('comments-panel')
    await expect(comments.getByTestId('comment-thread')).toHaveCount(2)
    await comments.getByRole('button', { name: 'Address comments' }).click()
    const dialog = page.getByRole('dialog', { name: 'Review draft and comments' })
    await dialog.getByRole('button', { name: 'Choose comments' }).click()
    await expect(dialog.getByRole('checkbox')).toHaveCount(1)
    await dialog.getByRole('checkbox', { name: /Remove the filler/ }).check()
    const sent = page.waitForRequest(
      (req) =>
        req.method() === 'POST' && new URL(req.url()).pathname.endsWith('/content-drafts/assistant')
    )
    await dialog.getByRole('button', { name: 'Address selected comments' }).click()
    expect((await sent).postDataJSON()).toMatchObject({
      channel: 'linkedin',
      draft: [manual],
      openComments: [expect.stringContaining('Remove the filler word really.')],
    })
    const saved = async () => {
      const value = draft.parse((await apiRequest(page, root)).body)
      return {
        original: value.plainText.trim(),
        body: JSON.stringify(
          value.platformVersions.versions.find((item) => item.channel === 'linkedin')?.body
        ),
        resolved: value.discussions.threads.filter((t) => t.isResolved).map((t) => t.id),
        count: value.discussions.threads.length,
      }
    }
    await dialog.getByRole('button', { name: 'Apply & resolve' }).click()
    await expect.poll(saved, { timeout: 20000 }).toEqual({
      original,
      body: expect.stringContaining('A useful update.'),
      resolved: ['review-linkedin'],
      count: 2,
    })
    await dialog.getByRole('button', { name: 'Undo' }).click()
    await expect.poll(saved, { timeout: 20000 }).toEqual({
      original,
      body: expect.stringContaining(manual),
      resolved: [],
      count: 2,
    })
    await page.keyboard.press('Escape')
    await page.getByTestId('platform-tab-x').click()
    await expect(comments.getByTestId('comment-thread')).toHaveCount(2)
  }
)

test(
  'TF-110: a plain rewrite cannot erase rich formatting or resolve its comment',
  { tag: '@journey' },
  async ({ page, app, startWorkspace }) => {
    await startWorkspace({ channels: ['x'] })
    const text = 'A really useful update.'
    const id = await openNewDraft(page, {
      primaryPlatform: 'x',
      body: [
        { type: 'post_break', id: 'post_rich', children: [{ text: '' }] },
        { type: 'h2', children: [{ text: 'Release notes' }] },
        {
          type: 'p',
          children: [{ text: 'A really ' }, { text: 'useful', bold: true }, { text: ' update.' }],
        },
      ],
      plainText: 'Release notes\n' + text,
    })
    const root = `/api/v1/content-drafts/${id}`
    const read = async () =>
      (await apiRequest(page, root)).body as {
        version: number
        body: { type: string; id?: string }[]
        discussions: { threads: { id: string; isResolved?: boolean }[] }
      }
    const original = await read()
    const comment = await apiRequest(page, root + '/comments', {
      method: 'POST',
      body: {
        action: 'add',
        commentId: 'keep-rich',
        text: 'Remove the filler word really.',
        baseVersion: original.version,
        anchor: {
          platform: 'x',
          postId: original.body.find((node) => node.type === 'post_break')!.id,
        },
      },
    })
    expect(comment.status, JSON.stringify(comment.body)).toBe(200)
    await app.open(`/publish/${id}?panel=comments`)
    await page
      .getByTestId('comments-panel')
      .getByRole('button', { name: 'Address comments' })
      .click()
    const review = page.getByRole('dialog', { name: 'Review draft and comments' })
    await review.getByRole('button', { name: 'Address open comments' }).click()
    const apply = review.getByRole('button', { name: 'Apply & resolve' })
    await expect(apply).toBeVisible()
    const before = await read()
    expect(JSON.stringify(before.body)).toContain('"bold":true')
    expect(before.body.some((node) => node.type === 'h2')).toBe(true)
    await apply.click()
    await expect(page.getByText(/Edit it directly to keep/)).toBeVisible()
    await review.getByRole('button', { name: 'Close', exact: true }).first().click()
    await expectSaved(page)
    await app.reload()
    await expect(draftEditor(page)).toContainText(text)
    const saved = await read()
    expect(saved.body).toEqual(before.body)
    expect(saved.discussions.threads.filter((t) => !t.isResolved).map((t) => t.id)).toEqual([
      'keep-rich',
    ])
  }
)

test(
  'TF-113: a recovered source needs explicit approval of the exact live link',
  { tag: '@journey' },
  async ({ page, app, startWorkspace }) => {
    const { channels } = await startWorkspace({ channels: ['linkedin'] })
    const caption = 'What changed in this release'
    const id = await openNewDraft(page, {
      channelConnectionIds: [channels.linkedin],
      primaryPlatform: 'linkedin',
      body: importedBody(['A release worth sharing.']),
      plainText: 'A release worth sharing.',
    })
    const list = page.getByTestId('linked-quotes')
    await list.getByRole('button', { name: 'Repost after publishing' }).click()
    const dialog = page.getByRole('dialog', { name: 'Repost after publishing' })
    await dialog.getByLabel('Your comment').fill(caption)
    await dialog.getByRole('button', { name: 'Confirm repost in 30 min' }).click()
    await expect(list).toContainText(caption)
    const root = `/api/v1/content-drafts/${id}`
    const draft = (await apiRequest(page, root)).body as {
      version: number
      calendarVersion: number
    }
    const scheduled = await apiRequest(page, root + '/schedule', {
      method: 'POST',
      body: {
        version: draft.version,
        baseCalendarVersion: draft.calendarVersion,
        channelConnectionIds: [channels.linkedin],
        scheduledFor: new Date(Date.now() + 86400000).toISOString(),
        timeZone: 'UTC',
      },
    })
    expect(scheduled.status, JSON.stringify(scheduled.body)).toBe(201)
    // Simulate the lost provider receipt on a future job. Everything from
    // the recovery request onward runs through the real product.
    const lost = await db.query(
      `UPDATE scheduled_post SET status='UNKNOWN_DELIVERY', "failureCode"='UNKNOWN_DELIVERY' WHERE "contentDraftId"=$1 AND status='SCHEDULED' RETURNING id`,
      [id]
    )
    expect(lost.rows).toHaveLength(1)
    await app.reload()
    const remote = 'urn:li:share:7100000000000654321'
    const url = 'https://www.linkedin.com/feed/update/' + remote
    await page.getByRole('button', { name: 'I checked the account…' }).click()
    await page.getByLabel("The post's URL").fill(url)
    await page.getByRole('button', { name: 'It is live', exact: true }).click()
    await expect(list).toContainText('needs confirmation')
    const children = async () =>
      (
        await db.query(
          `SELECT post.caption,post.status,post."channelConnectionId",post."publishOptions"->>'quoteRemoteId' AS target
   FROM cross_account_quote q JOIN scheduled_post post ON post.id=q."childScheduledPostId" WHERE q."rootDraftId"=$1`,
          [id]
        )
      ).rows
    expect(await children()).toHaveLength(0)
    await list.getByRole('button', { name: 'Review repost' }).click()
    const review = page.getByRole('dialog', { name: 'Review repost' })
    await expect(review.getByRole('link', { name: url })).toHaveAttribute('href', url)
    await expect(review.getByLabel('Your comment')).toHaveValue(caption)
    await expect(review.getByLabel('Your comment')).not.toBeEditable()
    await expect(review.getByLabel('Minutes after publishing')).not.toBeEditable()
    await review.getByRole('button', { name: 'Confirm repost', exact: true }).click()
    await expect(list).toContainText('+30 min · scheduled')
    await app.reload()
    await expect(list).toContainText('+30 min · scheduled')
    expect(await children()).toEqual([
      { caption, status: 'SCHEDULED', channelConnectionId: channels.linkedin, target: remote },
    ])
    await list.getByRole('button', { name: 'Cancel repost' }).click()
    await expect(list).not.toContainText(caption)
    expect(await children()).toEqual([
      { caption, status: 'CANCELLED', channelConnectionId: channels.linkedin, target: remote },
    ])
  }
)

for (const step of ['apply', 'undo'] as const) {
  test(
    `TF-110: a new reply prevents a stale manual ${step} from overwriting feedback`,
    { tag: '@journey' },
    async ({ page, app, startWorkspace }) => {
      const { channels } = await startWorkspace({ channels: ['x', 'linkedin'] })
      const source = 'Original for X.'
      const manual = 'A really useful update.'
      const id = await openNewDraft(page, {
        channelConnectionIds: [channels.x, channels.linkedin],
        primaryPlatform: 'x',
        plainText: source,
        body: [
          { type: 'post_break', id: 'x_review', children: [{ text: '' }] },
          { type: 'p', children: [{ text: source }] },
        ],
        platformVersions: {
          schemaVersion: 1,
          versions: [
            {
              channel: 'linkedin',
              mode: 'manual',
              body: [
                { type: 'post_break', id: 'li_review', children: [{ text: '' }] },
                { type: 'p', children: [{ text: manual }] },
              ],
            },
          ],
        },
      })
      const root = `/api/v1/content-drafts/${id}`
      const stored = async () =>
        z
          .object({
            version: z.number(),
            plainText: z.string(),
            platformVersions: z.unknown(),
            discussions: z
              .object({
                threads: z
                  .array(
                    z.object({
                      id: z.string(),
                      comments: z.array(z.unknown()),
                      isResolved: z.boolean().optional(),
                    })
                  )
                  .default([]),
              })
              .nullish(),
          })
          .parse((await apiRequest(page, root)).body)
      const comment = async (reply: boolean) => {
        const result = await apiRequest(page, root + '/comments', {
          method: 'POST',
          body: {
            action: 'add',
            baseVersion: (await stored()).version,
            ...(reply
              ? {
                  threadId: 'li-review',
                  commentId: 'li-reply',
                  text: 'Keep the qualifier until Friday.',
                }
              : {
                  anchor: { platform: 'linkedin', postId: 'li_review' },
                  commentId: 'li-review',
                  text: 'Remove the filler word really.',
                }),
          },
        })
        expect(result.status, JSON.stringify(result.body)).toBe(200)
      }
      await comment(false)
      await app.open(`/publish/${id}?panel=comments`)
      await page.getByTestId('platform-tab-linkedin').click()
      await page
        .getByTestId('comments-panel')
        .getByRole('button', { name: 'Address comments' })
        .click()
      const dialog = page.getByRole('dialog', { name: 'Review draft and comments' })
      await dialog.getByRole('button', { name: 'Address open comments' }).click()
      const apply = dialog.getByRole('button', { name: 'Apply & resolve' })
      await expect(apply).toBeVisible()
      if (step === 'undo') {
        await apply.click()
        await expect
          .poll(async () => (await stored()).discussions?.threads[0].isResolved)
          .toBe(true)
      }
      await comment(true)
      const before = await stored()
      const thread = before.discussions?.threads[0]
      expect(thread?.comments).toHaveLength(2)
      expect(JSON.stringify(thread?.comments)).toContain('Keep the qualifier until Friday.')
      await (step === 'apply' ? apply : dialog.getByRole('button', { name: 'Undo' })).click()
      await expect(page.getByText(/Feedback changed elsewhere/).first()).toBeVisible()
      await expect(dialog).toHaveCount(0)
      await page.getByTestId('comments-panel').getByRole('button', { name: 'Replies' }).click()
      await expect(page.getByText('Keep the qualifier until Friday.')).toBeVisible()
      const after = await stored()
      expect(after.plainText).toBe(before.plainText)
      expect(after.platformVersions).toEqual(before.platformVersions)
      expect(after.discussions).toEqual(before.discussions)
    }
  )
}

test(
  'TF-110: native comments follow their platform when manual versions share the same text',
  { tag: '@journey' },
  async ({ page, startWorkspace }) => {
    const { channels } = await startWorkspace({ channels: ['x', 'linkedin'] })
    const text = 'A really useful update.'
    const body = (id: string) => [
      { type: 'post_break', id, children: [{ text: '' }] },
      { type: 'p', children: [{ text }] },
    ]
    const id = await openNewDraft(page, {
      channelConnectionIds: [channels.x, channels.linkedin],
      primaryPlatform: 'x',
      body: body('x_native'),
      plainText: text,
      platformVersions: {
        schemaVersion: 1,
        versions: [{ channel: 'linkedin', mode: 'manual', body: body('li_native') }],
      },
    })
    const threads = async () =>
      z
        .object({
          discussions: z
            .object({
              threads: z
                .array(z.looseObject({ id: z.string(), isResolved: z.boolean().optional() }))
                .default([]),
            })
            .nullish(),
        })
        .parse((await apiRequest(page, `/api/v1/content-drafts/${id}`)).body).discussions
        ?.threads ?? []
    for (const [channel, note] of [
      ['linkedin', 'Remove the filler word really.'],
      ['x', 'Check the date only on X.'],
    ] as const) {
      await page.getByTestId('platform-tab-' + channel).click()
      const paragraph = draftEditor(page).getByText(text, { exact: true })
      await paragraph.selectText()
      await page.getByRole('button', { name: 'Comment', exact: true }).click()
      const submit = page
        .getByRole('button', { name: 'Send comment', exact: true })
        .filter({ visible: true })
        .first()
      const field = submit.locator('..').locator('[contenteditable=true]')
      await field.click()
      await page.keyboard.insertText(note)
      await submit.click()
      await expect.poll(async () => (await threads()).length).toBe(channel === 'linkedin' ? 1 : 2)
      await page.keyboard.press('Escape')
    }
    const saved = await threads()
    expect(saved).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ scope: 'text', platform: 'linkedin', postId: 'li_native' }),
        expect.objectContaining({ scope: 'text', platform: 'x', postId: 'x_native' }),
      ])
    )
    await page.goto(`/publish/${id}?panel=comments`)
    for (const [channel, text] of [
      ['x', /Check the date only/],
      ['linkedin', /Remove the filler/],
    ] as const) {
      await page.getByTestId('platform-tab-' + channel).click()
      await page
        .getByTestId('comments-panel')
        .getByRole('button', { name: 'Address comments' })
        .click()
      const dialog = page.getByRole('dialog', { name: 'Review draft and comments' })
      await dialog.getByRole('button', { name: 'Choose comments' }).click()
      await expect(dialog.getByRole('checkbox')).toHaveCount(1)
      await expect(dialog.getByRole('checkbox', { name: text })).toBeVisible()
      await page.keyboard.press('Escape')
    }
  }
)

test(
  'TF-110: a merged peer discussion survives resolving a different thread',
  { tag: '@journey' },
  async ({ page, app, startWorkspace }) => {
    const { channels } = await startWorkspace({ channels: ['x', 'linkedin'] })
    const text = 'A really useful update.'
    const id = await openNewDraft(page, {
      primaryPlatform: 'x',
      channelConnectionIds: [channels.x, channels.linkedin],
      plainText: text,
      body: [
        { type: 'post_break', id: 'x_rebase', children: [{ text: '' }] },
        { type: 'p', children: [{ text }] },
      ],
      platformVersions: {
        schemaVersion: 1,
        versions: [
          {
            channel: 'linkedin',
            mode: 'manual',
            body: [
              { type: 'post_break', id: 'li_rebase', children: [{ text: '' }] },
              { type: 'p', children: [{ text: 'LinkedIn original.' }] },
            ],
          },
        ],
      },
    })
    const root = `/api/v1/content-drafts/${id}`
    const stored = async () =>
      z
        .object({
          title: z.string(),
          version: z.number(),
          discussions: z
            .object({
              threads: z
                .array(z.object({ id: z.string(), isResolved: z.boolean().default(false) }))
                .default([]),
            })
            .nullish(),
        })
        .parse((await apiRequest(page, root)).body)
    const add = async (commentId: string, text: string) => {
      const res = await apiRequest(page, root + '/comments', {
        method: 'POST',
        body: {
          action: 'add',
          baseVersion: (await stored()).version,
          commentId,
          text,
          anchor: { platform: 'x', postId: 'x_rebase' },
        },
      })
      expect(res.status, JSON.stringify(res.body)).toBe(200)
    }
    await add('first-rebase', 'Remove the filler word really.')
    await app.open(`/publish/${id}?panel=comments`)
    const panel = page.getByTestId('comments-panel')
    await expect(panel).toContainText('Remove the filler')
    await add('peer-rebase', 'Please include the date.')
    const title = 'Edited while reviewing'
    await page.getByRole('textbox', { name: 'Draft title' }).fill(title)
    await expect.poll(async () => (await stored()).title).toBe(title)
    await expect.poll(async () => (await stored()).discussions?.threads).toHaveLength(2)
    await panel.getByRole('button', { name: 'Resolve', exact: true }).first().click()
    await expect
      .poll(async () => (await stored()).discussions?.threads)
      .toEqual(
        expect.arrayContaining([
          { id: 'first-rebase', isResolved: true },
          { id: 'peer-rebase', isResolved: false },
        ])
      )
    await expect(panel).toContainText('Please include the date.')
    await page.reload()
    await expect(panel).toContainText('Please include the date.')
  }
)
