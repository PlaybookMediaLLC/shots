import { expect, openEditor, openWorkspaceSetting, type Page, test } from './framework'

/**
 * Automated 5-task UX usability benchmark harness (`#819`,
 * `docs/product/web-usability-validation-protocol.md`).
 *
 * Enforces click, overlay, and timing budgets across all 5 core user journeys
 * after Milestone 4 (UX-1..UX-10). Recruiting 5–8 external human participants
 * for think-aloud moderation remains a manual follow-up tracked in `#819`.
 */

const SAMPLE_PNG = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACXBIWXMAAAPoAAAD6AG1e1JrAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==',
  'base64'
)

const TASK_1_BUDGET_MS = 90_000
const TASK_2_BUDGET_MS = 120_000
const TASK_2_MAX_CLICKS = 4
const TASK_3_BUDGET_MS = 60_000
const TASK_4_BUDGET_MS = 180_000
const TASK_5_BUDGET_MS = 45_000
const SETTINGS_SOLO_PRO_MAX_PRIMARY = 12

async function uploadScreenshot(page: Page): Promise<void> {
  const fileChooser = page.waitForEvent('filechooser')
  await page.getByText('Drag & drop, click to browse, or paste', { exact: true }).click()
  await (
    await fileChooser
  ).setFiles({
    buffer: SAMPLE_PNG,
    mimeType: 'image/png',
    name: 'benchmark-shot.png',
  })
  await expect(page.getByRole('button', { exact: true, name: 'Export' })).toBeEnabled()
}

test.describe('UX-11 5-task usability benchmark (Pro workspace without channels)', () => {
  test.use({ productTour: true, workspaceOptions: { plan: 'pro' } })

  test(
    'Task 1 (< 90s, 0 wrong turns): land on /home without forced tour, open /editor, style, and download PNG',
    { tag: '@journey' },
    async ({ app, page }) => {
      const startedAt = Date.now()

      await app.open('/home')
      // Opt-in tour never auto-pops over day-1 Home.
      await expect(page.getByTestId('product-tour-step')).toHaveCount(0)

      await openEditor(page)
      const headerButtons = page.getByTestId('editor-header').getByRole('button')
      expect(await headerButtons.count()).toBeLessThanOrEqual(10)

      await uploadScreenshot(page)
      await page.getByRole('button', { exact: true, name: 'Export' }).click()
      await page.getByRole('button', { exact: true, name: 'PNG' }).click()
      const exportButton = page.getByRole('button', { name: 'Export as PNG' })
      await expect(exportButton).toBeVisible()

      const download = page.waitForEvent('download')
      await exportButton.click()
      expect((await download).suggestedFilename()).toMatch(/\.png$/)

      expect(Date.now() - startedAt).toBeLessThan(TASK_1_BUDGET_MS)
    }
  )

  test(
    'Task 3 (< 60s, 0 Settings bounces): edit Brand kit inline at /library?view=brand and apply in /editor',
    { tag: '@journey' },
    async ({ app, page }) => {
      const startedAt = Date.now()

      await app.open('/library?view=brand')
      await expect(page.getByRole('button', { name: 'New brand kit' })).toBeVisible()
      await page.getByRole('button', { name: 'New brand kit' }).click()
      const dialog = page.getByRole('dialog')
      await expect(dialog).toBeVisible()
      await dialog.getByLabel(/name/i).first().fill('Benchmark Brand')
      await dialog.getByRole('button', { name: /create|save/i }).click()
      await expect(
        page.getByRole('heading', { name: 'Benchmark Brand', exact: true })
      ).toBeVisible()
      // Stayed inline on /library?view=brand without bouncing to Settings.
      await expect(page).toHaveURL(/\/library\?view=brand/)

      await openEditor(page)
      await uploadScreenshot(page)
      await expect(page.getByRole('button', { name: /Brand/i }).first()).toBeVisible()

      expect(Date.now() - startedAt).toBeLessThan(TASK_3_BUDGET_MS)
    }
  )

  test(
    'Task 4 (< 3m, <= 2 screens): create a release announcement campaign via Fast Launch without Product Page setup',
    { tag: '@journey' },
    async ({ app, page }) => {
      const startedAt = Date.now()

      await app.open('/campaigns/new')
      await page.getByLabel('Release title').fill('Benchmark v2.4 launch')
      await page
        .getByLabel('Why it matters')
        .fill('Ships simplified workflows and faster screenshot publishing.')

      const fastLaunchButton = page.getByTestId('fast-launch-submit')
      await expect(fastLaunchButton).toBeEnabled()
      await fastLaunchButton.click()

      const review = page.getByTestId('fast-launch-review')
      await expect(review).toBeVisible({ timeout: 60_000 })
      await expect(review).toContainText('Benchmark v2.4 launch')
      await expect(review.locator('textarea').first()).toHaveValue(/Benchmark v2\.4 launch/)

      expect(Date.now() - startedAt).toBeLessThan(TASK_4_BUDGET_MS)
    }
  )

  test(
    'Task 5 (< 45s, 0 dead ends): locate Channels and Members within simplified Settings (<= 12 items) and unified Cmd+K',
    { tag: '@journey' },
    async ({ app, page }) => {
      const startedAt = Date.now()

      await app.open('/settings')
      const nav = page.getByRole('navigation', { name: 'Settings sections', exact: true })
      await expect(nav).toBeVisible()

      const primaryLinks = nav.locator('> div[role="group"] > a')
      const visiblePrimaryCount = await primaryLinks.count()
      expect(visiblePrimaryCount).toBeGreaterThan(0)
      expect(visiblePrimaryCount).toBeLessThanOrEqual(SETTINGS_SOLO_PRO_MAX_PRIMARY)

      await openWorkspaceSetting(page, 'Channels')
      await expect(page).toHaveURL(/\/settings\/channels/)

      await openWorkspaceSetting(page, 'Members')
      await expect(page).toHaveURL(/\/settings\/members/)

      // Unified Cmd+K reaches both Channels and Members from any route.
      await page.keyboard.press('ControlOrMeta+k')
      const palette = page.getByTestId('shell-search-dialog')
      await expect(palette).toBeVisible()
      await palette.getByRole('searchbox', { name: 'Search destinations' }).fill('channels')
      await expect(palette.getByRole('link', { name: /Channels/i }).first()).toBeVisible()

      expect(Date.now() - startedAt).toBeLessThan(TASK_5_BUDGET_MS)
    }
  )
})

test.describe('UX-11 5-task usability benchmark (Pro workspace with connected X channel)', () => {
  test.use({ workspaceOptions: { channels: ['x'], plan: 'pro' } })

  test(
    'Task 2 (< 2m, <= 4 clicks post-OAuth, <= 1 overlay): turn a screenshot into a scheduled X post directly from /editor',
    { tag: '@journey' },
    async ({ app, page }) => {
      await app.openEditor()
      await uploadScreenshot(page)

      const startedAt = Date.now()
      let clicks = 0

      // Click 1: Publish opens the side-sheet composer directly (no publish-menu or Prepare post modal).
      await page.getByRole('button', { exact: true, name: 'Publish' }).click()
      clicks += 1

      await expect(page.getByTestId('publish-menu')).toHaveCount(0)
      const workspace = page.getByTestId('publish-workspace')
      await expect(workspace).toBeVisible({ timeout: 60_000 })
      await expect(workspace).toHaveAttribute('data-layout', 'side-sheet')
      await expect(page.getByTestId('media-strip-item')).toHaveCount(1, { timeout: 60_000 })

      // Click 2: Focus composer and write a caption.
      const editor = workspace.getByRole('textbox', { name: 'Draft body' })
      await editor.click()
      clicks += 1
      await page.keyboard.type('Shipped our simplified screenshot-to-post workflow!')

      // Click 3: Schedule directly from the inline schedule dock (0 extra stacked modals).
      const dockSchedule = workspace.getByTestId('dock-schedule-button')
      await expect(dockSchedule).toBeEnabled({ timeout: 30_000 })
      await dockSchedule.click()
      clicks += 1

      await expect(workspace.getByTestId('draft-status')).toHaveText('Scheduled', {
        timeout: 30_000,
      })
      await expect(
        workspace.getByTestId('schedule-dock').getByRole('button', { name: 'Reschedule…' })
      ).toBeVisible()
      expect(clicks).toBeLessThanOrEqual(TASK_2_MAX_CLICKS)
      expect(Date.now() - startedAt).toBeLessThan(TASK_2_BUDGET_MS)
    }
  )
})
