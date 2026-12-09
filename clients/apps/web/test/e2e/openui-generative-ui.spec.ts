import { expect, type Page, test } from './framework'

test.use({ workspaceOptions: { plan: 'pro' } })

async function askAssistant(page: Page, words: string) {
  const assistant = page.getByRole('region', { name: 'Assistant' })
  const box = assistant.getByRole('textbox', { name: 'Ask the assistant' })
  const launcher = page.getByRole('button', { name: 'Open the assistant', exact: true })
  await expect(launcher).toBeVisible({ timeout: 60_000 })
  if (!(await box.isVisible())) await launcher.click()
  await expect(box).toBeVisible()
  await box.fill(words)
  await box.press('Enter')
  return assistant
}

test(
  'the unified assistant streams interactive OpenUI components, toggles tabs & checklists, and persists state',
  { tag: '@journey' },
  async ({ app, page }) => {
    await app.open('/home')
    const saved = page.waitForResponse((response) =>
      response.url().includes('assistantThread.save')
    )
    const assistant = await askAssistant(page, 'What needs my attention?')

    const surface = assistant.locator('[data-openui-surface="shots"]').first()
    await expect(surface).toBeVisible({ timeout: 60_000 })
    await expect(surface.getByText('Interactive UI · OpenUI')).toBeVisible({ timeout: 60_000 })
    await expect(surface.getByText('Workspace summary for')).toBeVisible()
    await expect(surface.getByText('Work by format')).toBeVisible()
    expect((await saved).ok()).toBe(true)

    // Switch interactive OpenUI tab to Checklist and toggle a reactive $boolean checkbox.
    await surface.getByRole('tab', { name: 'Checklist' }).click()
    const checklistBox = surface.getByRole('checkbox', {
      name: 'Confirm hero screenshot & canvas',
    })
    await expect(checklistBox).toBeVisible()
    const persisted = page.waitForResponse((response) =>
      response.url().includes('assistantThread.save')
    )
    await checklistBox.click()
    await expect(checklistBox).toBeChecked()
    expect((await persisted).ok()).toBe(true)

    // Inspect OpenUI Lang source and switch back to Preview.
    await surface.getByRole('button', { name: 'Inspect OpenUI source' }).click()
    await expect(surface.locator('pre')).toContainText('root = Stack(')
    await surface.getByRole('button', { name: 'Show preview' }).click()
    await expect(surface.getByRole('tab', { name: 'Overview' })).toBeVisible()

    // Trigger @ToAssistant follow-up button inside the generated OpenUI card.
    await surface.getByRole('button', { name: 'Draft launch post' }).click()
    await expect(assistant.getByText('Here is a post to start from.')).toBeVisible({
      timeout: 60_000,
    })

    // Reopen saved chat and verify both the OpenUI surface and persisted checklist state restore cleanly.
    await assistant.getByRole('button', { name: 'New chat' }).click()
    await expect(assistant.locator('[data-openui-surface="shots"]')).toHaveCount(0)
    await assistant.getByRole('button', { name: 'Saved chats' }).click()
    await page.getByRole('menuitem', { name: 'What needs my attention?' }).click()
    const restoredSurface = assistant.locator('[data-openui-surface="shots"]').first()
    await expect(restoredSurface).toBeVisible({ timeout: 30_000 })
    await restoredSurface.getByRole('tab', { name: 'Checklist' }).click()
    await expect(
      restoredSurface.getByRole('checkbox', { name: 'Confirm hero screenshot & canvas' })
    ).toBeChecked()
  }
)

test(
  'the Email Broadcast studio generates a streaming OpenUI React Email and applies it to the composer',
  { tag: '@journey' },
  async ({ app, page }) => {
    await app.open('/publish/email')
    const toggle = page.getByRole('button', { name: 'Design with OpenUI AI' })
    await expect(toggle).toBeVisible({ timeout: 60_000 })
    await toggle.click()

    const designer = page.locator('[data-openui-email-designer]')
    await expect(designer).toBeVisible()
    await designer
      .getByLabel('What shipped in this release?')
      .fill('Shipped interactive OpenUI dashboards and faster launch kits.')
    await designer.getByLabel('Optional CTA URL').fill('https://shots.so/changelog')
    await designer.getByRole('button', { name: 'Generate with OpenUI' }).click()

    await expect(designer.getByText('What shipped', { exact: false })).toBeVisible({
      timeout: 60_000,
    })
    await expect(designer.getByRole('button', { name: 'Apply to composer' })).toBeVisible({
      timeout: 60_000,
    })

    // Verify compiled React Email HTML tab includes the mandatory unsubscribe link.
    await designer.getByRole('button', { name: 'HTML', exact: true }).click()
    await expect(designer.locator('pre')).toContainText('unsubscribe')

    // Apply extracted fields directly into BroadcastComposer.
    await designer.getByRole('button', { name: 'Apply to composer' }).click()
    await expect(page.getByLabel('Subject / Release Headline')).toHaveValue(
      /Shipped interactive OpenUI dashboards/
    )
    await expect(page.getByLabel('Changelog or CTA URL (optional)')).toHaveValue(
      'https://shots.so/changelog'
    )
  }
)
