import { browserRequest, expect, test, type Page } from './framework'
import { userPreferencesSchema } from '../../lib/api/contracts/settings-platform'

// Tours are strictly opt-in; keep productTour enabled so the test verifies no auto-start occurs.
test.use({ productTour: true, workspaceOptions: { plan: 'pro' } })

async function dismissedTips(page: Page): Promise<string[]> {
  const response = await browserRequest(page, '/api/v1/me/preferences')
  expect(response.status).toBe(200)
  return userPreferencesSchema.parse(response.body).dismissedTips
}

test('the workspace tour never auto-starts on first visit, starts on demand, and dismisses cleanly', async ({
  app,
  page,
}) => {
  await app.open('/home')
  await expect(page.getByRole('button', { name: 'Product tours' })).toBeVisible()
  const card = page.getByTestId('product-tour-step')
  await expect(card).toHaveCount(0)

  // Opt-in from the Product tours menu starts step 1.
  await page.getByRole('button', { name: 'Product tours' }).click()
  await page.getByRole('button', { name: /Find your way around/ }).click()
  await expect(card.getByRole('heading', { name: 'Studio and Launches' })).toBeVisible()
  await expect(card.getByRole('button', { name: 'Next' })).toBeFocused()

  await page.keyboard.press('ArrowRight')
  await expect(card.getByRole('heading', { name: 'Home' })).toBeVisible()
  await expect(page.locator('[data-tour-id="nav-home"][data-product-tour-active]')).toBeVisible()
  await card.getByRole('button', { name: 'Back' }).click()
  await expect(card.getByRole('heading', { name: 'Studio and Launches' })).toBeVisible()

  // Clicking outside the card dismisses it cleanly without locking the page.
  await page.getByRole('heading', { level: 1, name: 'Home' }).click()
  await expect(card).toHaveCount(0)

  // Skipping saves the tour as seen for the account, and the menu replays it.
  await page.getByRole('button', { name: 'Product tours' }).click()
  await page.getByRole('button', { name: /Find your way around/ }).click()
  await card.getByRole('button', { name: 'Skip the tour' }).click()
  await expect(card).toHaveCount(0)
  await expect.poll(() => dismissedTips(page)).toContain('tour-workspace-v1')

  await page.getByRole('button', { name: 'Product tours' }).click()
  await expect(page.getByText('1 of 3 seen')).toBeVisible()
  await page.getByRole('button', { name: 'Replay Find your way around' }).click()
  await expect(card.getByRole('heading', { name: 'Studio and Launches' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(card).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Product tours' })).toBeFocused()
})

test('the workspace tour covers Releases and Campaigns and leads into the Publish tour', async ({
  app,
  page,
}) => {
  await app.open('/home')
  const card = page.getByTestId('product-tour-step')
  await page.getByRole('button', { name: 'Product tours' }).click()
  await page.getByRole('button', { name: /Find your way around/ }).click()
  await expect(card.getByRole('heading', { name: 'Studio and Launches' })).toBeVisible()
  for (let step = 1; step < 5; step += 1) await page.keyboard.press('ArrowRight')
  await expect(card.getByRole('heading', { name: 'Search and commands' })).toBeVisible()
  await expect(card.getByText('Next tour: Publish your first post')).toBeVisible()
  await card.getByRole('button', { name: 'Start' }).click()

  await app.expectPath('/publish')
  await expect(card.getByRole('heading', { name: 'Choose a publishing profile' })).toBeVisible()
  await expect(page.locator('[data-tour-id="write-brand"][data-product-tour-active]')).toBeVisible()
  await expect.poll(() => dismissedTips(page)).toContain('tour-workspace-v1')

  // Leaving the step's page ends the tour without marking it seen.
  await page
    .getByRole('complementary', { name: 'Primary navigation' })
    .getByRole('link', { name: 'Home', exact: true })
    .click()
  await app.expectPath('/home')
  await expect(card).toHaveCount(0)
  expect(await dismissedTips(page)).not.toContain('tour-publish-v1')
})

test('the Automate tour goes from a repository to a run, opening each page', async ({
  app,
  page,
}) => {
  await app.open('/workflows/overview')
  const card = page.getByTestId('product-tour-step')
  await expect(card).toHaveCount(0)
  await page.getByRole('button', { name: 'Product tours' }).click()
  await page.getByRole('button', { name: /Automate your launches/ }).click()

  await app.expectPath('/workflows/sources')
  await expect(card.getByRole('heading', { name: 'Watch a repository' })).toBeVisible()
  await expect(
    page.locator('[data-tour-id="automate-repositories"][data-product-tour-active]')
  ).toBeVisible()

  await card.getByRole('button', { name: 'Next' }).click()
  await app.expectPath('/workflows/new')
  await expect(card.getByRole('heading', { name: 'Pick a template' })).toBeVisible()
  await expect(
    page.locator('[data-tour-id="automate-templates"][data-product-tour-active]')
  ).toBeVisible()

  await card.getByRole('button', { name: 'Next' }).click()
  await app.expectPath('/workflows/runs')
  await expect(card.getByRole('heading', { name: 'Review each run' })).toBeVisible()
  await expect(
    page.locator('[data-tour-id="automate-runs"][data-product-tour-active]')
  ).toBeVisible()

  await card.getByRole('button', { name: 'Finish' }).click()
  await expect(card).toHaveCount(0)
  await expect.poll(() => dismissedTips(page)).toContain('tour-automate-v1')
})
