import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildFastLaunchDrafts,
  DEFAULT_FAST_LAUNCH_CHANNELS,
  fastLaunchValidationError,
} from '@/lib/campaigns/fast-launch'
import {
  calendarSourceCounts,
  planPreferencesSchema,
  visibleItems,
  type PlanItem,
} from '@/lib/plan/calendar'
import { draftAssetNode } from '@/lib/platform/asset-handoff'
import {
  dismissIncomingMedia,
  startIncomingMedia,
  takeIncomingMedia,
  waitForIncomingMedia,
} from '@/lib/platform/incoming-media'
import { shouldOpenPublishDirectly, type PublicationNode } from '@/lib/platform/publish-handoff'
import { resolveAutomateWizardState, WIZARD_TEMPLATE_CHOICES } from '@/lib/workflows/wizard'

const samplePlanItems: PlanItem[] = [
  {
    id: 'free-1',
    draftId: 'draft-1',
    version: 1,
    calendarVersion: 1,
    setId: 'set-1',
    platform: 'x',
    at: '2026-06-10T14:00:00Z',
    zone: 'UTC',
    status: 'Scheduled',
    title: 'Freeform update',
    text: 'Quick screenshot post',
    tagIds: [],
  },
  {
    id: 'camp-1',
    draftId: '',
    campaignId: 'camp_abc123',
    campaignTitle: 'v2.4 Launch',
    version: 1,
    calendarVersion: 1,
    setId: 'set-1',
    platform: 'linkedin',
    at: '2026-06-10T16:00:00Z',
    zone: 'UTC',
    status: 'Scheduled',
    title: 'v2.4 Launch',
    text: 'Campaign announcement post',
    tagIds: [],
  },
]

test('Publish opens directly in 1 click for still screenshots and preserves choice popover for multi-kind or existing drafts', () => {
  assert.equal(
    shouldOpenPublishDirectly({
      hasExistingDraft: false,
      hasMotionOrMultiSlide: false,
      kindsCount: 3,
    }),
    true
  )
  assert.equal(shouldOpenPublishDirectly({ hasExistingDraft: false, kindsCount: 1 }), true)
  assert.equal(shouldOpenPublishDirectly({ hasExistingDraft: true, kindsCount: 1 }), false)
  assert.equal(
    shouldOpenPublishDirectly({
      hasExistingDraft: false,
      hasMotionOrMultiSlide: true,
      kindsCount: 3,
    }),
    false
  )
  assert.equal(
    shouldOpenPublishDirectly({
      hasExistingDraft: false,
      hasMotionOrMultiSlide: false,
      kindsCount: 3,
      preferredKind: 'video',
    }),
    false
  )
  assert.equal(shouldOpenPublishDirectly({ hasExistingDraft: false, kindsCount: 2 }), false)
  assert.equal(shouldOpenPublishDirectly({ hasExistingDraft: false, kindsCount: 4 }), false)
})

test('waitForIncomingMedia waits for an active screenshot export to settle before OAuth navigation', async () => {
  const draftId = `draft-oauth-${Date.now()}`
  let finish!: (nodes: PublicationNode[]) => void
  const jobId = startIncomingMedia(
    draftId,
    'Image',
    () =>
      new Promise<PublicationNode[]>((resolve) => {
        finish = resolve
      })
  )
  let resolved = false
  const waiter = waitForIncomingMedia(draftId, 5_000).then(() => {
    resolved = true
  })
  await new Promise((resolve) => setTimeout(resolve, 10))
  assert.equal(resolved, false)

  finish([
    draftAssetNode({
      id: '00000000-0000-4000-8000-000000000001',
      mediaType: 'image/png',
    }),
  ])
  await new Promise((resolve) => setTimeout(resolve, 10))
  // Still waiting until the composer takes and attaches the stored screenshot.
  assert.equal(resolved, false)
  const attached = takeIncomingMedia(draftId)
  assert.equal(attached.length, 1)
  await waiter
  assert.equal(resolved, true)
  dismissIncomingMedia(draftId, jobId)
})

test('Unified Publish Calendar filters All, Freeform, and Campaign posts while preserving campaign metadata', () => {
  assert.deepEqual(calendarSourceCounts(samplePlanItems), {
    all: 2,
    campaigns: 1,
    freeform: 1,
  })
  assert.deepEqual(
    visibleItems(samplePlanItems, planPreferencesSchema.parse({})).map((item) => item.id),
    ['free-1', 'camp-1']
  )
  assert.deepEqual(
    visibleItems(samplePlanItems, planPreferencesSchema.parse({ source: 'freeform' })).map(
      (item) => item.id
    ),
    ['free-1']
  )
  const campaignsOnly = visibleItems(
    samplePlanItems,
    planPreferencesSchema.parse({ source: 'campaigns' })
  )
  assert.deepEqual(
    campaignsOnly.map((item) => [item.id, item.campaignId, item.campaignTitle]),
    [['camp-1', 'camp_abc123', 'v2.4 Launch']]
  )
})

test('Campaign Fast Launch validates minimal brief without ProductSurface and enforces channel limits', () => {
  assert.equal(
    fastLaunchValidationError({
      benefitStatement: '',
      channels: DEFAULT_FAST_LAUNCH_CHANNELS,
      title: '',
    }),
    'Release title is required.'
  )
  assert.equal(
    fastLaunchValidationError({
      benefitStatement: '',
      channels: DEFAULT_FAST_LAUNCH_CHANNELS,
      sourceUrls: [],
      title: 'v2.4 Launch',
    }),
    'Why it matters: enter a benefit or add a source link.'
  )
  assert.equal(
    fastLaunchValidationError({
      benefitStatement: 'Faster exports for everyone.',
      channels: [],
      title: 'v2.4 Launch',
    }),
    'Choose at least one channel to draft for.'
  )
  assert.equal(
    fastLaunchValidationError({
      benefitStatement: 'Faster exports for everyone.',
      channels: ['x', 'linkedin', 'bluesky', 'changelog'],
      title: 'v2.4 Launch',
    }),
    null
  )

  const longBenefit = 'A'.repeat(320)
  const drafts = buildFastLaunchDrafts({
    audience: 'Product founders',
    benefitStatement: longBenefit,
    channels: ['x', 'linkedin', 'bluesky', 'changelog'],
    sourceUrls: ['https://example.test/changelog'],
    title: 'v2.4 Launch',
  })
  assert.deepEqual(
    drafts.map((draft) => draft.channel),
    ['x', 'linkedin', 'bluesky', 'changelog']
  )
  const xDraft = drafts.find((draft) => draft.channel === 'x')!
  const bskyDraft = drafts.find((draft) => draft.channel === 'bluesky')!
  const liDraft = drafts.find((draft) => draft.channel === 'linkedin')!
  assert.ok(xDraft.text.length <= 280)
  assert.ok(bskyDraft.text.length <= 300)
  assert.ok(liDraft.text.includes('Product founders'))
  assert.ok(liDraft.text.includes('https://example.test/changelog'))
})

test('Automate linear wizard advances through Connect repo -> Choose trigger & template -> Turn on without internal jargon', () => {
  const step1 = resolveAutomateWizardState({
    activeWorkflowCount: 0,
    githubConnected: false,
    watchedRepoCount: 0,
    workflowCount: 0,
  })
  assert.equal(step1.activeStepNumber, 1)
  assert.equal(step1.allDone, false)
  assert.deepEqual(
    step1.steps.map((step) => step.title),
    ['Connect repo', 'Choose trigger & template', 'Turn on']
  )

  const step2 = resolveAutomateWizardState({
    activeWorkflowCount: 0,
    githubConnected: true,
    watchedRepoCount: 1,
    workflowCount: 0,
  })
  assert.equal(step2.activeStepNumber, 2)
  assert.equal(step2.steps[0].done, true)
  assert.equal(step2.steps[1].active, true)

  const step3 = resolveAutomateWizardState({
    activeWorkflowCount: 0,
    githubConnected: true,
    watchedRepoCount: 1,
    workflowCount: 1,
  })
  assert.equal(step3.activeStepNumber, 3)
  assert.equal(step3.steps[1].done, true)
  assert.equal(step3.steps[2].active, true)

  const active = resolveAutomateWizardState({
    activeWorkflowCount: 1,
    githubConnected: true,
    watchedRepoCount: 1,
    workflowCount: 1,
  })
  assert.equal(active.allDone, true)

  // Verify wizard template copy obeys Automate's plain-words rule.
  const forbidden =
    /\b(intake|legacy|installations?|release automation|definition id|event famil\w+|sources?|providers?)\b/i
  for (const choice of WIZARD_TEMPLATE_CHOICES) {
    assert.equal(forbidden.test(`${choice.triggerLabel} ${choice.title} ${choice.summary}`), false)
  }
})
