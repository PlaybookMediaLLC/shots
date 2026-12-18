import { test, expect, apiRequest, openNewDraft, draftEditor, expectSaved } from './framework'

test(
  'trying a format leaves saved text intact until apply, then persists only on LinkedIn',
  { tag: '@journey' },
  async ({ page, startWorkspace }) => {
    await startWorkspace({ channels: ['linkedin', 'x'] })
    const id = await openNewDraft(page, { primaryPlatform: 'linkedin' })
    const editor = draftEditor(page).first()
    await editor.click()
    await page.keyboard.type('Launch day')
    await expectSaved(page)
    const saved = async () =>
      (await apiRequest(page, '/api/v1/content-drafts/' + id)).body as {
        plainText: string
        channelConnectionIds: string[]
        platformVersions: { versions: { channel: string; mode: string; body: unknown[] }[] }
      }
    await expect.poll(async () => (await saved()).plainText).toContain('Launch day')
    const original = await saved()
    const attempt = async () => {
      await page.getByTestId('editor-tools-button').click()
      await expect(page.getByTestId('editor-tools').getByRole('button')).toHaveCount(23)
      await page.getByTestId('editor-tool-format').click()
      await page.getByRole('button', { name: 'Bullets', exact: true }).click()
      await page.getByRole('button', { name: 'Try in draft', exact: true }).click()
      await expect(page.getByTestId('inline-tool-review')).toContainText('•')
      await expect(page.getByTestId('publish-bar')).toHaveCount(0)
    }
    await attempt()
    expect((await saved()).plainText).toEqual(original.plainText)
    await page.getByTestId('tool-review-actions').getByText('Discard').click()
    await expect(editor).toHaveText(/Launch day/)
    await attempt()
    await page.getByTestId('tool-review-actions').getByText('Apply change').click()
    await expect.poll(async () => (await saved()).plainText).toContain('• Launch day')
    const after = await saved()
    expect(after.channelConnectionIds).toEqual(original.channelConnectionIds)
    const x = after.platformVersions.versions.find((v) => v.channel === 'x')
    expect(x?.mode).toEqual('manual')
    expect(JSON.stringify(x?.body)).toContain('Launch day')
    expect(JSON.stringify(x?.body)).not.toContain('•')
    await page.reload()
    await expect(editor).toContainText('• Launch day')
    await page.setViewportSize({ width: 390, height: 844 })
    await page.getByTestId('editor-tools-button').click()
    await page.getByTestId('editor-tool-value').click()
    await page.getByLabel('Impressions', { exact: true }).fill('84000')
    await page.getByLabel('CPM · USD').fill('12')
    await expect(page.getByRole('dialog')).toContainText('$1,008')
  }
)

test(
  'slash command plans a thread and keeps the original until accepted',
  { tag: '@journey' },
  async ({ page, startWorkspace }) => {
    await startWorkspace({ channels: ['x'] })
    const id = await openNewDraft(page, { primaryPlatform: 'x' })
    const editor = draftEditor(page).first()
    const original =
      'We tested the new editor. It keeps your links intact. Every change is yours to review.'
    await editor.click()
    await page.keyboard.type(original)
    await expectSaved(page)
    await page.keyboard.press('Enter')
    await page.keyboard.type('/thread', { delay: 80 })
    await page.keyboard.press('Enter')
    await page.getByLabel('Characters per post').fill('42')
    await page
      .getByRole('complementary', { name: 'Editor tools' })
      .getByRole('button', { name: 'Plan thread', exact: true })
      .click()
    const review = page.getByTestId('inline-tool-review')
    await expect(review).toContainText('Post 2')
    await expect(review).not.toContainText('/thread')
    await page.getByTestId('tool-review-actions').getByText('Apply change').click()
    await expectSaved(page)
    const captions = async () =>
      (await apiRequest(page, '/api/v1/content-drafts/' + id)).body as { body: { type: string }[] }
    await expect
      .poll(async () => (await captions()).body.filter((n) => n.type === 'post_break').length)
      .toBeGreaterThan(1)
    await page.reload()
    await expect(editor).toContainText('Every change')
    await expect(editor).not.toContainText('/thread')
  }
)
