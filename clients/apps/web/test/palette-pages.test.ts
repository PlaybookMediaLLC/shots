import assert from 'node:assert/strict'
import test from 'node:test'
import { palettePages, searchPages } from '@/components/platform-shell/palette-pages'
import {
  CREATE_TOOLS,
  IN_APP_TOOLS,
  libraryPageTitle,
  PLATFORM_DESTINATIONS,
} from '@/lib/platform/navigation'
import {
  clearPaletteContexts,
  getPaletteContextVersion,
  groupPaletteContextActions,
  matchPaletteContextActions,
  readPaletteContextActions,
  registerPaletteContext,
  subscribePaletteContext,
} from '@/lib/platform/palette-context'

const sectionLabel = (key: (typeof PLATFORM_DESTINATIONS)[number]['key']) =>
  PLATFORM_DESTINATIONS.find((item) => item.key === key)?.label ?? key

test('palettePages dynamically indexes every CREATE_TOOLS and IN_APP_TOOLS entry plus Tweet image without duplicating Store screenshots', () => {
  const pages = palettePages({
    campaignsEnabled: true,
    canManage: true,
    draftsEnabled: true,
    paidPlan: true,
    sectionLabel,
    voiceNotes: true,
  })

  for (const tool of CREATE_TOOLS) {
    const match = pages.find((page) => page.href === tool.create && page.section === 'Create')
    assert.ok(match, `missing CREATE_TOOLS entry ${tool.label} (${tool.create})`)
    assert.equal(match.kind, 'tool')
  }

  for (const tool of IN_APP_TOOLS) {
    const href = `/create/tools/${tool.slug}`
    const match = pages.find((page) => page.href === href && page.section === 'Create')
    assert.ok(match, `missing IN_APP_TOOLS entry ${tool.slug} (${href})`)
    assert.equal(match.kind, 'tool')
  }

  assert.ok(
    pages.some(
      (page) => page.href === '/create/tweet' && page.section === 'Create' && page.kind === 'tool'
    ),
    'missing Tweet image studio'
  )

  const storeInCreate = pages.filter(
    (page) => page.href === '/create/store' && page.section === 'Create'
  )
  assert.equal(storeInCreate.length, 1, 'Store screenshots should appear once under Create')
})

test('palette search matches all task synonyms and <=2-keystroke prefixes', () => {
  const pages = palettePages({
    campaignsEnabled: true,
    canManage: true,
    draftsEnabled: true,
    paidPlan: true,
    sectionLabel,
    voiceNotes: true,
  })

  const expectations: readonly { href: string; queries: readonly string[] }[] = [
    { href: '/create/video', queries: ['vi', 'video'] },
    { href: '/create/code', queries: ['co', 'code'] },
    { href: '/create/tweet', queries: ['tw', 'tweet'] },
    { href: '/create/tools/crop-image', queries: ['cr', 'crop'] },
    { href: '/create/tools/remove-background', queries: ['bg', 're', 'remove background'] },
    { href: '/canvas/new', queries: ['ca', 'canvas'] },
    { href: '/library?type=story', queries: ['st', 'story set'] },
    { href: '/create/store', queries: ['ap', 'app store'] },
    { href: '/library?view=brand', queries: ['br', 'brand colors'] },
    { href: '/settings/brand-kit', queries: ['br', 'brand colors'] },
    { href: '/settings/channels', queries: ['co', 'connect account', 'connect x'] },
    { href: '/publish/calendar', queries: ['sc', 'schedule'] },
    { href: '/settings/queue-schedule', queries: ['sc', 'schedule'] },
    { href: '/create/voice', queries: ['vo', 'voice'] },
  ]

  for (const { href, queries } of expectations) {
    for (const query of queries) {
      const results = searchPages(pages, query)
      assert.ok(
        results.some((page) => page.href === href),
        `expected query "${query}" to match ${href}; got ${results.map((r) => r.href).join(', ')}`
      )
    }
  }
})

test('palettePages filters Settings via partitionSettingsNav and Voice notes via flag', () => {
  const soloMember = palettePages({
    campaignsEnabled: false,
    canManage: false,
    canManageBilling: false,
    draftsEnabled: false,
    founderHubConnected: false,
    paidPlan: false,
    sectionLabel,
    voiceNotes: false,
  })
  const hrefs = new Set(soloMember.map((page) => page.href))

  assert.equal(hrefs.has('/settings/new-team'), false)
  assert.equal(hrefs.has('/settings/founder-hub'), false)
  assert.equal(hrefs.has('/settings/billing'), false)
  assert.equal(hrefs.has('/settings/sso'), false)
  assert.equal(hrefs.has('/settings/audit-log'), false)
  assert.equal(hrefs.has('/settings/developers'), false)
  assert.equal(hrefs.has('/settings/ai-models'), false)
  assert.equal(hrefs.has('/settings/queue-schedule'), false)
  assert.equal(hrefs.has('/create/voice'), false)
  assert.equal(hrefs.has('/settings/account'), true)
  assert.equal(hrefs.has('/settings/channels'), true)

  const billingManager = palettePages({
    campaignsEnabled: true,
    canManage: false,
    canManageBilling: true,
    draftsEnabled: true,
    founderHubConnected: true,
    paidPlan: true,
    sectionLabel,
    voiceNotes: true,
  })
  const billingHrefs = new Set(billingManager.map((page) => page.href))
  assert.equal(billingHrefs.has('/settings/billing'), true)
  assert.equal(billingHrefs.has('/settings/founder-hub'), true)
  assert.equal(billingHrefs.has('/settings/sso'), false)
  assert.equal(billingHrefs.has('/create/voice'), true)
})

test('palette-context registry orders providers, filters searchOnly actions, groups, and cleans up on unregister', () => {
  clearPaletteContexts()
  let notifications = 0
  const unsubscribe = subscribePaletteContext(() => {
    notifications += 1
  })
  const beforeVersion = getPaletteContextVersion()

  const unregisterSecondary = registerPaletteContext({
    id: 'secondary',
    priority: 20,
    getActions: () => [
      { group: 'Publish', id: 'shortcuts', label: 'Keyboard shortcuts', run: () => {} },
      {
        group: 'In the editor',
        id: 'bold',
        keywords: 'format strong',
        label: 'Bold text',
        run: () => {},
        searchOnly: true,
      },
    ],
  })
  const unregisterPrimary = registerPaletteContext({
    id: 'primary',
    priority: 5,
    getActions: () => [
      {
        group: 'This draft',
        id: 'duplicate',
        keywords: 'copy clone',
        label: 'Duplicate draft',
        run: () => {},
      },
    ],
  })

  assert.ok(getPaletteContextVersion() > beforeVersion)
  assert.equal(notifications, 2)

  const all = readPaletteContextActions()
  assert.deepEqual(
    all.map((action) => action.id),
    ['duplicate', 'shortcuts', 'bold']
  )

  const initialVisible = matchPaletteContextActions(all, '')
  assert.deepEqual(
    initialVisible.map((action) => action.id),
    ['duplicate', 'shortcuts']
  )

  const searchMatches = matchPaletteContextActions(all, 'bold')
  assert.deepEqual(
    searchMatches.map((action) => action.id),
    ['bold']
  )

  const grouped = groupPaletteContextActions(initialVisible)
  assert.deepEqual(
    grouped.map((entry) => entry.group),
    ['This draft', 'Publish']
  )

  unregisterPrimary()
  assert.deepEqual(
    readPaletteContextActions().map((action) => action.id),
    ['shortcuts', 'bold']
  )

  unregisterSecondary()
  unsubscribe()
  assert.deepEqual(readPaletteContextActions(), [])
})

test('libraryPageTitle resolves /library?view=assets&type=video to Videos · Library', () => {
  assert.equal(libraryPageTitle({ type: 'video', view: 'assets' }), 'Videos · Library')
})
