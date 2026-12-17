import {
  apiRequest,
  db,
  draftEditor,
  expect,
  expectSaved,
  openNewDraft,
  type Page,
  test,
} from './framework'

/**
 * The Publish editor writes first and queues fast: a new draft opens to its
 * text, the next free slot is a keyboard path with Undo, every surface reads
 * one status, and blockers show beside Schedule before anything is queued.
 * Posts go to fixture accounts and are scheduled for later; nothing reaches
 * a real account.
 */

test.use({ viewport: { height: 900, width: 1440 } })

/**
 * Every day at 10:30 and 18:30 in New York, so the next seven days have free
 * slots. Neither is the schedule dialog's own default time (09:00), so a check
 * that the dialog opens at a slot can fail.
 */
async function weeklySlots(page: Page): Promise<string> {
  const sets = await apiRequest(page, '/api/v1/social-sets')
  const [set] = (sets.body as { items: { id: string; name: string; version: number }[] }).items
  const saved = await apiRequest(page, `/api/v1/social-sets/${set.id}`, {
    method: 'PATCH',
    body: {
      baseVersion: set.version,
      name: set.name,
      postingSlots: [0, 1, 2, 3, 4, 5, 6].flatMap((weekday) => [
        { time: '10:30', weekday },
        { time: '18:30', weekday },
      ]),
      timeZone: 'America/New_York',
    },
  })
  expect(saved.status, JSON.stringify(saved.body)).toBe(200)
  return set.id
}

async function draftPosts(draftId: string) {
  return await db.rows<{ id: string; platform: string; status: string }>(
    `SELECT p.id, c.platform, p.status::text AS status
       FROM scheduled_post p JOIN channel_connection c ON c.id = p."channelConnectionId"
      WHERE p."contentDraftId" = $1 ORDER BY c.platform`,
    [draftId]
  )
}

test(
  'a new draft opens to its text and joins the queue by keyboard, with Undo',
  { tag: '@journey' },
  async ({ identity, page, startWorkspace }) => {
    await startWorkspace({ channels: ['x', 'bluesky'] })
    await weeklySlots(page)
    // The old editor showed post options above the text when this was set.
    await page.evaluate(() => localStorage.setItem('shots-post-options', 'open'))
    const id = await openNewDraft(page)
    // Nothing that asks for input sits between the header and the first post.
    const between = await page.evaluate(() => {
      const header = document.querySelector('[data-testid="write-composer"] header')
      const body = document.querySelector('[data-testid="composer-body"] [contenteditable="true"]')
      if (!header || !body) return { controls: -1, top: -1 }
      const top = header.getBoundingClientRect().bottom
      const bottom = body.getBoundingClientRect().top
      const composer = document.querySelector('[data-testid="write-composer"]')
      const controls = [
        ...(composer ?? document).querySelectorAll(
          'input:not([type=hidden]),select,textarea,[role=checkbox],[role=combobox]'
        ),
      ].filter((element) => {
        const box = element.getBoundingClientRect()
        return box.height > 0 && box.top >= top && box.bottom <= bottom
      }).length
      return { controls, top: bottom }
    })
    expect(between.controls).toBe(0)
    expect(between.top).toBeLessThan(450)
    // The caret is already in the post: typing needs no click.
    await page.keyboard.type('Queued by keyboard alone.')
    await expect(draftEditor(page)).toContainText('Queued by keyboard alone.')
    await expectSaved(page)
    await page.screenshot({ path: '.context/shots/publish-new-draft-1440.png' })

    await page.keyboard.press('ControlOrMeta+Alt+Enter')
    const dialog = page.getByTestId('schedule-dialog')
    await expect(dialog.getByTestId('schedule-summary')).toContainText('Next free slot')
    await dialog.getByLabel('Open a new draft after scheduling').uncheck()
    await expect(dialog.getByRole('button', { name: 'Add to queue', exact: true })).toBeEnabled()
    await page.keyboard.press('ControlOrMeta+Enter')
    await expect(dialog).toBeHidden()
    await expect
      .poll(async () => (await draftPosts(id)).map((post) => post.status))
      .toEqual(['SCHEDULED', 'SCHEDULED'])
    // Undo works for a sign-in older than the 15 minutes a cancel asks for.
    await db.query(
      `UPDATE session SET "createdAt" = now() - interval '20 minutes' WHERE "userId" IN (SELECT id FROM "user" WHERE email = $1)`,
      [identity.email]
    )
    await page.getByRole('button', { name: 'Undo', exact: true }).click()
    await expect(page.getByText('Undone. Nothing from that schedule will publish.')).toBeVisible()
    await expect
      .poll(async () => (await draftPosts(id)).map((post) => post.status))
      .toEqual(['CANCELLED', 'CANCELLED'])
    // The draft is back as it was: a draft with no plan date.
    const draft = await db.row<{ plannedFor: Date | null; status: string }>(
      `SELECT status::text AS status, "plannedFor" FROM content_draft WHERE id = $1`,
      [id]
    )
    expect(draft).toEqual({ plannedFor: null, status: 'draft' })
  }
)

test(
  'every surface reads one status, and a failure names its cause and a fix',
  { tag: '@journey' },
  async ({ app, page, startWorkspace }) => {
    await startWorkspace({ channels: ['x', 'bluesky'] })
    await weeklySlots(page)
    const id = await openNewDraft(page)
    await page.keyboard.type('One destination fails.')
    await expectSaved(page)
    await page.getByTestId('queue-button').click()
    const dialog = page.getByTestId('schedule-dialog')
    await dialog.getByLabel('Open a new draft after scheduling').uncheck()
    await dialog.getByRole('button', { name: 'Add to queue', exact: true }).click()
    await expect(dialog).toBeHidden()
    await expect.poll(async () => (await draftPosts(id)).length).toBe(2)
    // As the publisher leaves it when the account's credentials lapsed.
    const [bluesky] = await draftPosts(id)
    await db.row(
      `UPDATE scheduled_post SET status = 'FAILED', "failureCode" = 'ACCOUNT_RECONNECT'
        WHERE id = $1 RETURNING id`,
      [bluesky.id]
    )
    await app.reload()
    await expect(page.getByTestId('draft-status')).toHaveText('Failed · 1 of 2')
    await page.getByRole('button', { name: 'Draft details', exact: true }).click()
    await expect(page.getByTestId('properties-status')).toHaveText('Failed · 1 of 2')
    await page.getByRole('button', { name: 'Close Draft details' }).click()
    const failed = page.getByTestId('draft-post').filter({ hasText: 'Failed' })
    await expect(failed).toContainText('The account must be reconnected')
    await expect(failed.getByRole('link', { name: 'Reconnect the account' })).toBeVisible()
    await failed.getByRole('button', { name: 'Details', exact: true }).click()
    await expect(page.getByTestId('failure-details')).toContainText('ACCOUNT_RECONNECT')
    await page.keyboard.press('Escape')
    await page.screenshot({ path: '.context/shots/publish-failure-1440.png', fullPage: true })
    // The drafts list reads the same words.
    await page.goto('/write')
    // A failure has its own tab and count, and leaves the Drafts tab.
    await expect(page.getByTestId('failed-count')).toHaveText('1')
    await expect(page.getByTestId('draft-row')).toHaveCount(0)
    await page.getByTestId('library-tab-failed').click()
    await expect(page.getByTestId('draft-row')).toHaveCount(1)
    await expect(page.getByTestId('write-rail')).toContainText('Failed · 1 of 2')
    // Opening a post keeps the list on the tab it was opened from.
    await page.getByTestId('draft-row').getByRole('link').first().click()
    await expect(page).toHaveURL(/tab=failed/)
    await expect(page.getByTestId('library-tab-failed')).toHaveAttribute('aria-selected', 'true')
  }
)

test(
  'at a laptop width nothing in the editor is cut off or drawn over',
  { tag: '@journey' },
  async ({ page, startWorkspace }) => {
    await page.setViewportSize({ height: 800, width: 1156 })
    await startWorkspace({ channels: ['x', 'bluesky'] })
    await openNewDraft(page)
    await page.keyboard.type('Everything fits at a laptop width.')
    await expectSaved(page)
    const composer = page.getByTestId('write-composer')
    // Nothing widens the page: its scroller has no sideways scroll.
    expect(
      await composer.evaluate((element) => {
        const main = element.closest('main')!
        return main.scrollWidth - main.clientWidth
      })
    ).toBeLessThanOrEqual(0)
    const column = await composer.boundingBox()
    for (const control of [
      page.getByRole('toolbar', { name: 'Draft tools' }),
      page.getByTestId('platform-tabs'),
      page.getByTestId('options-chip'),
    ]) {
      const box = await control.boundingBox()
      expect(box && column && box.x + box.width <= column.x + column.width).toBeTruthy()
    }
    // Preview takes the draft's place, so the header keeps its full width and one row.
    const before = await page.getByTestId('publish-button').boundingBox()
    await page.getByRole('button', { name: 'Preview', exact: true }).first().click()
    await expect(page.getByTestId('preview-panel')).toBeVisible()
    expect(await page.getByTestId('publish-button').boundingBox()).toEqual(before)
  }
)

test(
  'blockers show beside Schedule, an empty thread post is named, and empty slots invite a draft',
  { tag: '@journey' },
  async ({ app, page, startWorkspace }) => {
    await startWorkspace({ channels: ['x', 'bluesky'] })
    await weeklySlots(page)
    await openNewDraft(page)
    await page.keyboard.type('x'.repeat(290))
    await expectSaved(page)
    // The palette lists this draft's actions, with their shortcuts.
    await page.keyboard.press('ControlOrMeta+k')
    const palette = page.getByTestId('shell-search-dialog')
    await expect(palette.getByRole('button', { name: /^Add to the next free slot/ })).toBeVisible()
    await expect(palette.getByRole('button', { name: /^Duplicate draft/ })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(palette).toBeHidden()
    // From another tab, a blocker opens the platform it belongs to.
    await page.getByTestId('platform-tab-bluesky').click()
    await page.getByTestId('blockers-button').click()
    const blockers = page.getByTestId('blockers')
    await expect(blockers).toContainText('X: 290 of 280 characters')
    await blockers.getByRole('button', { name: /^X: 290 of 280/ }).click()
    await expect(page.getByTestId('platform-tab-x')).toHaveAttribute('aria-pressed', 'true')

    await page.getByRole('button', { name: 'Add to thread', exact: true }).click()
    await expect(page.getByTestId('empty-post-2')).toContainText('Empty, not sent')
    await page.getByRole('button', { name: 'Remove empty post' }).click()
    await expect(page.getByTestId('post-header')).toHaveCount(1)

    // Fewer than three posts are queued this week: Home asks for one.
    await app.open('/home')
    await expect(
      page.getByRole('region', { name: 'Page content' }).getByTestId('queue-nudge')
    ).toContainText('Write one now')

    await app.open('/write?tab=queue')
    const queue = page.getByTestId('queue')
    await expect(queue.getByTestId('queue-goal')).toContainText(
      'recurring slots used in the next 7 days'
    )
    await expect(queue.getByRole('link', { name: 'Edit schedule' })).toBeVisible()
    const slot = queue.getByTestId('queue-free-slot').first()
    await expect(slot).toBeVisible()
    await page.screenshot({ path: '.context/shots/publish-queue-1440.png' })
    await slot.getByRole('button', { name: '+ New' }).click()
    await page.waitForURL(/day=\d{4}-\d{2}-\d{2}&time=\d{2}:\d{2}/)
    const slotUrl = new URL(page.url())
    const day = slotUrl.searchParams.get('day') ?? ''
    const time = slotUrl.searchParams.get('time') ?? ''
    await expect(draftEditor(page)).toBeVisible({ timeout: 60_000 })
    // The dock below the post opens on that slot's day and time, not on its own defaults.
    const [year, month, date] = day.split('-').map(Number)
    const dock = page.getByTestId('schedule-dock')
    await expect(dock.getByLabel('Schedule day', { exact: true })).toHaveText(
      new Date(year, month - 1, date).toLocaleDateString('en-US', { dateStyle: 'medium' })
    )
    const [hour, minute] = time.split(':').map(Number)
    await expect(dock.getByLabel('Schedule time', { exact: true })).toHaveValue(
      `${hour % 12 || 12}:${String(minute).padStart(2, '0')} ${hour < 12 ? 'AM' : 'PM'}`
    )
  }
)

test(
  'a platform that cannot post is one click away from removal, the main version moves on, and a live post locks',
  { tag: '@journey' },
  async ({ app, page, startWorkspace }) => {
    await startWorkspace({ channels: ['x', 'threads', 'tiktok', 'instagram'] })
    await weeklySlots(page)
    const id = await openNewDraft(page)
    await page.keyboard.type('Plain text, with no media.')
    // They switch themselves off for lacking media; keeping them on leaves something to fix.
    await page.getByRole('button', { name: 'Undo', exact: true }).click()
    await expectSaved(page)

    // Every platform with something to fix says so on its tab, and the list offers to drop it.
    await expect(page.getByTestId('platform-blocked-tiktok')).toBeVisible()
    await expect(page.getByTestId('platform-blocked-instagram')).toBeVisible()
    for (const label of ['TikTok', 'Instagram']) {
      if (!(await page.getByTestId('blockers').isVisible()))
        await page.getByTestId('blockers-button').click()
      await page.getByRole('button', { name: `Remove ${label} from this post` }).click()
      await expect(page.getByRole('switch', { name: `Publish to ${label}` })).not.toBeChecked()
    }
    await expect(page.getByTestId('blockers-button')).toHaveCount(0)

    // Turning the main platform off hands the main version on; its tab stays to turn back on.
    await page.getByRole('switch', { name: 'Publish to X' }).click()
    await expect(page.getByRole('switch', { name: 'Publish to X' })).not.toBeChecked()
    await expect(page.getByTestId('platform-tab-threads')).toContainText('Main')
    await expectSaved(page)

    await page.getByTestId('queue-button').click()
    const schedule = page.getByTestId('schedule-dialog')
    await schedule.getByLabel('Open a new draft after scheduling').uncheck()
    await schedule.getByRole('button', { name: 'Add to queue', exact: true }).click()
    await expect(schedule).toBeHidden()
    await expect.poll(async () => (await draftPosts(id)).length).toBe(1)
    const [post] = await draftPosts(id)
    await db.row(
      `UPDATE scheduled_post SET status = 'PUBLISHED', "publishedAt" = now()
        WHERE id = $1 RETURNING id`,
      [post.id]
    )

    // Edits could not reach it, so the text says that and takes none.
    await app.reload()
    await expect(page.getByTestId('live-notice')).toContainText('live on Threads')
    await expect(page.getByTestId('post-again-button')).toBeVisible()
    await expect(page.getByRole('toolbar', { name: 'Draft tools' })).toHaveCount(0)
    await app.open('/home')
    await expect(page.getByRole('region', { name: 'Continue working' })).toContainText('Published')
  }
)

test(
  'a platform that needs media switches itself off with an undo, and each tab has its own switch',
  { tag: '@journey' },
  async ({ page, startWorkspace }) => {
    await startWorkspace({ channels: ['x', 'tiktok'] })
    await openNewDraft(page)
    const tiktok = page.getByRole('switch', { name: 'Publish to TikTok', exact: true })
    // An empty post leaves it alone: the person may be about to attach a video.
    await expect(tiktok).toBeChecked()
    await page.keyboard.type('Words but no video.')
    await expect(tiktok).not.toBeChecked()
    await page.getByRole('button', { name: 'Undo', exact: true }).click()
    await expect(tiktok).toBeChecked()
    // Having chosen to keep it, more typing does not switch it off again; the fix list explains it.
    await page.keyboard.type(' More words.')
    await expectSaved(page)
    await expect(tiktok).toBeChecked()
    await expect(page.getByTestId('platform-blocked-tiktok')).toBeVisible()
    // Off is a state of the tab, not its removal.
    await tiktok.click()
    await expect(tiktok).not.toBeChecked()
    await expect(page.getByTestId('platform-tab-tiktok')).toBeVisible()
  }
)

test(
  'an empty draft says what it needs, and a post schedules from the time beside it',
  { tag: '@journey' },
  async ({ page, startWorkspace }) => {
    await startWorkspace({ channels: ['x'] })
    const id = await openNewDraft(page)
    // Nothing is pretending to be ready: one item, and it goes to the post.
    const fixes = page.getByTestId('blockers')
    await expect(fixes).toContainText('Write something to post.')
    await expect(page.getByTestId('blockers-button')).toContainText('1 to fix')
    await expect(page.getByTestId('dock-schedule-button')).toBeDisabled()
    await fixes.getByRole('button', { name: /Write something to post/ }).click()
    await expect(draftEditor(page)).toBeFocused()

    await page.keyboard.type('Scheduled without a dialog.')
    await expectSaved(page)
    await expect(fixes).toHaveCount(0)
    await page.getByTestId('dock-schedule-button').click()
    // Not any "scheduled" on the page: the draft's own text says it before anything is queued.
    await expect(page.getByText(/^Scheduled 1 post for /)).toBeVisible()
    await expect(page.getByTestId('schedule-dialog')).toHaveCount(0)
    await expect
      .poll(
        async () =>
          (
            (await apiRequest(page, `/api/v1/content-drafts/${id}/posts`)).body as {
              posts: unknown[]
            }
          ).posts.length
      )
      .toBe(1)
  }
)

test('replacement paste, review and reload use the same saved revision', async ({
  app,
  context,
  page,
  startWorkspace,
}) => {
  await startWorkspace({ channels: ['x'] })
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  const id = await openNewDraft(page)
  const editor = draftEditor(page)
  await editor.click()
  await page.keyboard.type('Original https://example.com/old')
  await expectSaved(page)
  const copy = 'First paragraph 🚀\n\nReplacement https://example.com/new'
  await page.evaluate((text) => navigator.clipboard.writeText(text), copy)
  await editor.click()
  await page.keyboard.press('ControlOrMeta+a')
  await page.keyboard.press('ControlOrMeta+v')
  await page.getByRole('button', { name: 'Preview', exact: true }).click()
  await expect(page.getByTestId('preview-x')).toContainText('First paragraph')
  await expect(page.getByTestId('preview-x')).not.toContainText('Original')
  await page.getByRole('button', { name: 'Back to editor' }).click()
  await expect(editor).toContainText('Replacement')
  await expectSaved(page)
  await editor.click()
  await page.keyboard.press('ControlOrMeta+z')
  await expect(editor).toContainText('Original')
  await page.keyboard.press('ControlOrMeta+Shift+z')
  await expect(editor).toContainText('Replacement')
  await expectSaved(page)
  const saved = await apiRequest(page, '/api/v1/content-drafts/' + id)
  expect(saved.body).toMatchObject({ plainText: copy })
  await page.getByTestId('publish-button').click()
  const review = page.getByTestId('review-destination')
  await expect(review).toContainText('First paragraph 🚀')
  await expect(review.getByRole('link')).toHaveAttribute('href', 'https://example.com/new')
  await page.keyboard.press('Escape')
  await app.reload()
  await expect(editor).toContainText('Replacement')
  await expect(editor).not.toContainText('Original')
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.getByTestId('schedule-dock')).toBeHidden()
  const bar = page.getByTestId('publish-bar')
  await expect(page.getByTestId('mobile-new-draft')).toHaveCount(1)
  await expect(bar.getByTestId('mobile-new-draft')).toBeVisible()
  const actions = await bar.getByRole('button').evaluateAll((buttons) =>
    buttons.map((button) => {
      const { top, left, bottom, right } = button.getBoundingClientRect()
      return { top, left, bottom, right }
    })
  )
  for (const [index, box] of actions.entries()) {
    expect(box.left).toBeGreaterThanOrEqual(0)
    expect(box.right).toBeLessThanOrEqual(390)
    for (const other of actions.slice(index + 1)) {
      expect(
        box.right <= other.left ||
          other.right <= box.left ||
          box.bottom <= other.top ||
          other.bottom <= box.top
      ).toBe(true)
    }
  }
  const box = (await bar.boundingBox())!
  expect(box.height).toBeLessThan(110)
  expect((await editor.boundingBox())!.y).toBeLessThan(box.y - 120)
  expect(await draftPosts(id)).toEqual([])
})

test('both drawers preserve a non-slot time and invalid words cannot reuse it', async ({
  page,
  startWorkspace,
}) => {
  await startWorkspace({ channels: ['x'] })
  await weeklySlots(page)
  const id = await openNewDraft(page)
  await draftEditor(page).click()
  await page.keyboard.type('Check the exact time')
  await expectSaved(page)
  const phrase = page.getByTestId('dock-when')
  await phrase.fill('tomorrow 2pm')
  await phrase.press('Tab')
  const dock = page.getByTestId('dock-schedule-button')
  const label = await dock.innerText()
  expect(label).toMatch(/2:00 PM|14:00/i)
  for (const trigger of [
    page.getByTestId('schedule-dock').getByRole('button', { name: 'More options' }),
    page.getByTestId('schedule-button'),
  ]) {
    await trigger.click()
    const dialog = page.getByTestId('schedule-dialog')
    await expect(dialog.getByTestId('schedule-summary')).toContainText(/2:00 PM|14:00/i)
    await expect(dialog.getByLabel('Time', { exact: true })).toHaveValue(/2:00 PM|14:00/i)
    await expect(dialog.getByLabel('Open a new draft after scheduling')).not.toBeChecked()
    await dialog.getByRole('button', { name: /^Tomorrow 9:00/ }).click()
    await page.keyboard.press('Escape')
    await expect(dock).toHaveText(label)
  }
  await phrase.fill('asdf')
  await phrase.press('Enter')
  await expect(phrase).toHaveAttribute('aria-invalid', 'true')
  await expect(dock).toBeDisabled()
  await expect(page.getByTestId('dock-schedule-next-button')).toBeDisabled()
  await expect(page.getByTestId('schedule-button')).toBeDisabled()
  await phrase.press('Tab')
  await expect(
    page.getByTestId('schedule-dock').getByRole('button', { name: 'Clear', exact: true })
  ).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(dock).toBeEnabled()
  await phrase.fill('today 12am')
  await phrase.press('Tab')
  const repair = page.getByRole('button', { name: 'Use next available time' })
  await expect(repair).toBeFocused()
  await expect(dock).toBeDisabled()
  await expect(page.getByTestId('schedule-button')).toBeDisabled()
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.getByTestId('mobile-schedule')).toBeDisabled()
  await repair.click()
  await expect(page.getByTestId('mobile-schedule')).toBeEnabled()
  expect(await draftPosts(id)).toEqual([])
})
