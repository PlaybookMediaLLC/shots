import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import {
  activeLink,
  AREA_LINKS,
  areaLocked,
  automateLinks,
  campaignLinks,
  campaignTabLinks,
  createLinks,
  libraryRedirectHref,
  matchesDestination,
  mobileHeaderTitle,
  paidCapability,
  platformArea,
  publishLinks,
  platformHref,
  safeReturnPath,
  signedInRootTarget,
  PLATFORM_DESTINATIONS,
  CREATE_LINKS,
  CREATE_TOOLS,
  firstQueryParam,
  LIBRARY_CATEGORY_LINKS,
  LIBRARY_LINKS,
  libraryPageTitle,
  normalizeLibraryParams,
  STORE_SCREENSHOTS,
  VOICE_NOTES,
} from '@/lib/platform/navigation'
import {
  readModeRoute,
  readWorkspaceMode,
  resetWorkspaceModeMemoryForTests,
  resolveModeSwitchHref,
  sanitizeModeRoute,
  WORKSPACE_MODE_STORAGE_KEY,
  writeModeRoute,
  writeWorkspaceMode,
} from '@/lib/platform/workspace-mode'
import { palettePages, searchPages, visitedPages } from '@/components/platform-shell/palette-pages'
import { SIGNED_IN_PATHS } from '@/lib/auth/sign-in-gate'
import { followsTheme, parseNavigation } from '@/lib/settings/appearance'
import {
  hasLinkNavigationGuards,
  prepareLinkNavigation,
  prepareWorkspaceSwitch,
  registerNavigationGuard,
} from '@/lib/platform/navigation-guard'
import { draftAssetNode, draftPostBody, supportedDraftMedia } from '@/lib/platform/asset-handoff'
import { draftAttachHref, readEditorReturn } from '@/lib/platform/editor-handoff'
import { serializeDraft } from '@/lib/content-drafts/serialize'

test('canonical editors, aliases and localized routes select the owning job', () => {
  for (const [path, area] of [
    ['/?project=abc', 'create'],
    ['/?editor=app-store', 'create'],
    ['/create/store', 'create'],
    ['/fr/create/store/abc', 'create'],
    ['/fr/canvas/abc', 'create'],
    ['/creative-sets/abc', 'create'],
    ['/library?type=store', 'library'],
    ['/campaigns/deliveries', 'campaigns'],
    ['/publish/calendar?set=abc', 'publish'],
    ['/de/drafts/abc', 'publish'],
    ['/publish/link-checks', 'publish'],
    ['/campaigns/a/copy#post-a', 'campaigns'],
    ['/releases/a', 'campaigns'],
    ['/workflows/runs/a', 'automate'],
    ['/fr/workflows/connections', 'automate'],
    ['/settings/brand-kit', 'settings'],
  ] as const)
    assert.equal(platformArea(path), area, path)
  for (const path of [
    '/campaigns-unrelated',
    '/review/token',
    '/s/token',
    '/api/render',
    '/sign-in',
  ])
    assert.equal(platformArea(path), undefined)
  assert.equal(PLATFORM_DESTINATIONS.length, 8)
})

test('locale and supported return context survive without external redirects', () => {
  assert.equal(platformHref('/fr', '/home'), '/fr/home')
  assert.equal(platformHref('/fr/canvas/a', '/publish?set=b#c'), '/fr/publish?set=b#c')
  assert.equal(platformHref('/fr/canvas/a', '/fr/library'), '/fr/library')
  assert.equal(platformHref('/canvas/a', '/home'), '/home')
  for (const unsafe of [
    undefined,
    '',
    'https://other.test',
    '//other.test',
    '/\\other.test',
    '/x\ny',
  ])
    assert.equal(safeReturnPath(unsafe), '/home')
  assert.equal(
    safeReturnPath('/fr/workflows/a?node=b#inspector'),
    '/fr/workflows/a?node=b#inspector'
  )
  assert.equal(safeReturnPath('/?project=keep'), '/?project=keep')
})

test('new navigation is labeled and every explicit old preference survives', () => {
  assert.equal(parseNavigation(undefined), 'expanded')
  assert.equal(parseNavigation('invalid'), 'expanded')
  for (const value of ['compact', 'expanded', 'dynamic'])
    assert.equal(parseNavigation(value), value)
})

test('workspace switching waits for saves and stops before any later action on failure', async () => {
  const events: string[] = []
  const removeFirst = registerNavigationGuard(async () => {
    await Promise.resolve()
    events.push('saved')
  })
  const removeFailure = registerNavigationGuard(() => {
    throw new Error('save failed')
  })
  const removeLast = registerNavigationGuard(() => {
    events.push('switch')
  })
  try {
    await assert.rejects(prepareWorkspaceSwitch(), /save failed/)
    assert.deepEqual(events, ['saved'])
    removeFailure()
    await prepareWorkspaceSwitch()
    assert.deepEqual(events, ['saved', 'saved', 'switch'])
  } finally {
    removeFirst()
    removeFailure()
    removeLast()
  }
  await prepareWorkspaceSwitch()
})

test('library attachment keeps immutable media identity through writing serialization', () => {
  const id = 'cm123456789012345678901234'
  const image = draftAssetNode({ id, mediaType: 'image/png' })
  assert.equal(image.url, `/api/v1/assets/${id}/content`)
  assert.equal(image.type, 'img')
  assert.equal(image.mimeType, 'image/png')
  assert.deepEqual(serializeDraft([image], 'linkedin').assetIds, [id])
  assert.equal(draftAssetNode({ id, mediaType: 'video/mp4' }).type, 'video')
  assert.equal(supportedDraftMedia('image/svg+xml'), false)
  assert.throws(() => draftAssetNode({ id, mediaType: 'application/pdf' }), /supported/)
  assert.throws(() => draftAssetNode({ id: '../../another-tenant', mediaType: 'image/png' }))
})

test('a post made from studio output carries its caption and its rendered image', () => {
  const id = 'cm123456789012345678901234'
  const body = draftPostBody({
    caption: 'Shipped the new editor',
    media: [{ alt: 'The editor with a gradient background', id, mediaType: 'image/png' }],
  })

  // One post: the break gives it the identity and settings the composer edits.
  assert.equal(body[0].type, 'post_break')
  const serialized = serializeDraft(body, 'x')
  assert.equal(serialized.posts.length, 1)
  assert.equal(serialized.posts[0].caption, 'Shipped the new editor')
  // The post references the stored asset, never a copy of its bytes, and
  // keeps the alt text and media type the studio already knew.
  assert.deepEqual(serialized.assetIds, [id])
  assert.equal(serialized.posts[0].media[0].alt, 'The editor with a gradient background')
  assert.equal(serialized.posts[0].media[0].mimeType, 'image/png')
  // An image with no words is a post; an empty one is the blocker the publish
  // dialog shows while its render is still running.
  const silent = serializeDraft(draftPostBody({ media: [{ id, mediaType: 'image/png' }] }), 'x')
  assert.equal(silent.posts.length, 1)
  assert.equal(silent.posts[0].images, 1)
  assert.deepEqual(serializeDraft(draftPostBody({ media: [] }), 'x').errors, [
    'Write something to post.',
  ])
})

test('an export returns only to a draft the return address actually names', () => {
  const draft = 'cm123456789012345678901234'
  assert.equal(readEditorReturn(`?fromDraft=${draft}`).draftId, draft)
  assert.equal(readEditorReturn('?fromDraft=').draftId, undefined)
  assert.equal(readEditorReturn('').draftId, undefined)
  // A hand-edited address cannot send the export somewhere else.
  for (const unsafe of ['../../other', 'https://other.test/publish/x', 'a b'])
    assert.equal(readEditorReturn(`?fromDraft=${encodeURIComponent(unsafe)}`).draftId, undefined)

  // The composer opens the returned export for review; the media type travels
  // with it so each destination's formats can be checked before scheduling.
  assert.equal(
    draftAttachHref(draft, 'cm999999999999999999999999', 'image/png'),
    `/publish/${draft}?attach=cm999999999999999999999999&attachType=image%2Fpng`
  )
  // Without a known type, only the asset travels.
  assert.equal(
    draftAttachHref(draft, 'cm999999999999999999999999'),
    `/publish/${draft}?attach=cm999999999999999999999999`
  )
})

test('shell links wait only for opted-in editor saves and retain failures', async () => {
  let saved = 0
  const remove = registerNavigationGuard(() => {
    saved++
  }, true)
  const removeSwitch = registerNavigationGuard(() => {
    throw new Error('workspace-only guard')
  })
  try {
    assert.equal(hasLinkNavigationGuards(), true)
    await prepareLinkNavigation()
    assert.equal(saved, 1)
    const removeFailure = registerNavigationGuard(() => {
      throw new Error('save offline')
    }, true)
    try {
      await assert.rejects(prepareLinkNavigation(), /save offline/)
    } finally {
      removeFailure()
    }
  } finally {
    remove()
    removeSwitch()
  }
  assert.equal(hasLinkNavigationGuards(), false)
})

test('workspace and editor routes follow appearance in every locale', () => {
  for (const path of [
    '/',
    '/fr',
    '/home',
    '/hub',
    '/fr/hub/appearance',
    '/fr/library',
    '/canvas/design',
    '/docs',
    '/fr/docs/agents',
    '/workflows',
    ...SIGNED_IN_PATHS,
  ]) {
    assert.equal(followsTheme(path), true, path)
  }
  for (const path of ['/landing', '/fr/landing', '/pricing', '/guides', '/sign-in']) {
    assert.equal(followsTheme(path), false, path)
  }
})

test('the plan page names the paid capability a free workspace asked for', () => {
  assert.equal(paidCapability('/create'), 'Create')
  assert.equal(paidCapability('/create/code'), 'Code image')
  assert.equal(paidCapability('/create/code/cabc'), 'Code image')
  assert.equal(paidCapability('/library?view=assets'), 'Library')
  assert.equal(paidCapability('/assets'), 'Library')
  assert.equal(paidCapability('/activity'), 'Activity')
  assert.equal(paidCapability('/workflows/new'), 'Automate')
  assert.equal(paidCapability('/'), 'The screenshot editor')
  // New → Screenshot and Use template name the editor, so the plan page can send them back.
  assert.equal(
    paidCapability('/?start=new&template=template-violet-showcase'),
    'The screenshot editor'
  )
  assert.equal(paidCapability('/?editor=app-store'), 'Store screenshots')
  assert.equal(paidCapability('/create/store'), 'Store screenshots')
  assert.equal(paidCapability('/create/store/abc'), 'Store screenshots')
  assert.equal(paidCapability('/canvas/new'), 'Canvas')
  assert.equal(paidCapability('/compress-image'), 'Image tools')
  assert.equal(paidCapability('/campaigns/releases'), 'Releases')
  assert.equal(paidCapability('/releases/rel-1'), 'Releases')
  assert.equal(paidCapability('/campaigns/deliveries'), 'Campaigns')
  // There is no free plan: Publish is on Pro too (RFC 023, 2026-10-29).
  assert.equal(paidCapability('/publish'), 'Publish')
  // Home, Settings, and unsafe or missing destinations name nothing.
  for (const from of ['/home', '/settings', '//evil.test', 'https://evil.test', null])
    assert.equal(paidCapability(from), null, String(from))
})

test('destination search understands task words, not just area names', () => {
  const find = (query: string) =>
    PLATFORM_DESTINATIONS.filter((item) => matchesDestination(item.key, item.label, query)).map(
      (item) => item.key
    )
  assert.deepEqual(find('draft'), ['publish'])
  assert.deepEqual(find('drafts'), ['publish'])
  assert.deepEqual(find('Write'), ['publish'])
  assert.ok(find('screenshot').includes('create'))
  assert.deepEqual(find('billing'), ['settings'])
  assert.equal(find('').length, PLATFORM_DESTINATIONS.length)
  assert.deepEqual(find('zzz'), [])
})

test('the in-app plan page follows the theme like the rest of the app', () => {
  assert.equal(followsTheme('/upgrade'), true)
})

test('Campaigns lists Deliveries only where content drafts are rolled out', () => {
  assert.deepEqual(
    publishLinks('?set=a').map((item) => item.label),
    [
      'Posts',
      'Weekly digest',
      'Calendar',
      'Engage',
      'Email',
      'Bulk tools',
      'Analyze',
      'Link checks',
    ]
  )
  assert.deepEqual(
    campaignLinks(true).map((item) => item.label),
    ['All campaigns', 'Release inbox', 'Deliveries', 'Archived']
  )
  assert.deepEqual(
    campaignLinks(false).map((item) => item.label),
    ['All campaigns', 'Release inbox', 'Archived']
  )
})

test('every sidebar item stays in its section, and each section opens its own first page', () => {
  const sections = PLATFORM_DESTINATIONS.flatMap((destination) => {
    const links =
      destination.key === 'publish'
        ? publishLinks()
        : destination.key === 'campaigns'
          ? campaignLinks(true)
          : AREA_LINKS[destination.key]
    return links ? [{ destination, links }] : []
  })
  assert.deepEqual(
    sections.map((section) => section.destination.key),
    ['create', 'campaigns', 'publish', 'library', 'automate']
  )
  for (const { destination, links } of sections) {
    // A sub-item never changes which section the sidebar highlights.
    for (const link of links)
      assert.equal(platformArea(link.href), destination.key, `${destination.label} › ${link.label}`)
    // The section opens its first page, which has its own name.
    assert.equal(links[0]!.href, destination.href, destination.label)
    assert.notEqual(links[0]!.label, destination.label, destination.label)
  }
})

test('the highlighted page matches the address, query views included', () => {
  const library = AREA_LINKS.library!
  const on = (path: string, query = '') =>
    activeLink(library, path, new URLSearchParams(query))?.label
  assert.equal(on('/library'), 'Screenshots')
  assert.equal(on('/library', 'type=canvas'), 'Canvas')
  assert.equal(on('/library', 'view=brand'), 'Brand assets')
  // An extra parameter, like a search, keeps the page it narrows.
  assert.equal(on('/library', 'type=story&search=launch'), 'Story Sets')
  assert.equal(on('/library', 'search=launch'), 'Screenshots')
  assert.equal(on('/create'), undefined)
  // Signed-in capture is its own page, not the Workflows list it nests under.
  assert.equal(
    activeLink(AREA_LINKS.automate ?? [], '/workflows/connections', new URLSearchParams())?.label,
    'Signed-in capture'
  )
})

test('Repositories is its own page, and signed-in capture setup is for owners and admins', () => {
  const on = (path: string) =>
    activeLink(AREA_LINKS.automate ?? [], path, new URLSearchParams())?.label
  // Automate opens an overview, and each page below it has its own address.
  assert.equal(on('/workflows/overview'), 'Overview')
  assert.equal(platformArea('/workflows/overview'), 'automate')
  const links = (AREA_LINKS.automate ?? []).map((link) => link.href)
  assert.equal(new Set(links).size, links.length)
  assert.equal(on('/workflows'), 'Workflows')
  assert.equal(on('/workflows/sources'), 'Repositories')
  assert.ok(automateLinks(true).some((link) => link.label === 'Signed-in capture'))
  assert.equal(
    automateLinks(false).some((link) => link.label === 'Signed-in capture'),
    false
  )
})

test('search finds what people mean to do in Automate, if they can do it', () => {
  const pages = (canManage: boolean) =>
    palettePages({ campaignsEnabled: true, canManage, draftsEnabled: true, sectionLabel: String })
  const labels = (query: string, canManage = true) =>
    searchPages(pages(canManage), query).map((page) => page.label)
  assert.ok(labels('workflow').includes('New workflow'))
  assert.ok(labels('github').includes('Watch a repository'))
  assert.deepEqual(labels('github', false), [])
  assert.deepEqual(labels('signed-in', false), [])
  assert.equal(matchesDestination('automate', 'Automate', 'github'), true)
})

test('the plan locks an area as the sidebar shows it, for the sidebar and the product tours', () => {
  const plan = (draftsEnabled: boolean, draftsPlan: boolean, paidPlan: boolean) => ({
    draftsEnabled,
    draftsPlan,
    paidPlan,
  })
  // Home needs content drafts in the plan, whatever the rollout.
  assert.equal(areaLocked('home', plan(true, false, true)), true)
  assert.equal(areaLocked('home', plan(false, true, false)), false)
  // Publish opens drafts when they are rolled out, so it needs them in the plan.
  assert.equal(areaLocked('publish', plan(true, true, false)), false)
  assert.equal(areaLocked('publish', plan(true, false, true)), true)
  // Without the rollout, Publish opens link checks, which every plan has.
  assert.equal(areaLocked('publish', plan(false, false, false)), false)
  // Starter Free Sandbox unlocks Create and Library alongside Publish/Home;
  // Campaigns, Automate, and Activity still require a paid plan.
  for (const area of ['create', 'library'] as const) {
    assert.equal(areaLocked(area, plan(true, true, false)), false, area)
    assert.equal(areaLocked(area, plan(true, true, true)), false, area)
  }
  for (const area of ['campaigns', 'automate', 'activity'] as const) {
    assert.equal(areaLocked(area, plan(true, true, false)), true, area)
    assert.equal(areaLocked(area, plan(true, true, true)), false, area)
  }
  assert.equal(areaLocked('settings', plan(false, false, false)), false)
})

test('Store screenshots has one name and route on every Create and Library surface', () => {
  assert.deepEqual(STORE_SCREENSHOTS, { href: '/create/store', label: 'Store screenshots' })
  assert.deepEqual(CREATE_LINKS.slice(0, 2), [{ href: '/create', label: 'New' }, STORE_SCREENSHOTS])
  assert.ok(LIBRARY_LINKS.some((link) => link.label === STORE_SCREENSHOTS.label))
  // Search lists the studio as a page of Create.
  const pages = palettePages({ campaignsEnabled: true, draftsEnabled: true, sectionLabel: String })
  assert.ok(
    searchPages(pages, 'store').some(
      (page) => page.href === STORE_SCREENSHOTS.href && page.section === 'create'
    )
  )
})

test('every tool has one name and a place in Library', () => {
  assert.deepEqual(
    CREATE_TOOLS.map((tool) => tool.label),
    ['Screenshot', 'Canvas', 'Video Studio', 'Story Set', 'Store screenshots', 'Code image']
  )
  for (const tool of CREATE_TOOLS) assert.ok(LIBRARY_LINKS.includes(tool.library), tool.label)
  // Library's first category keeps the area's own address.
  assert.equal(LIBRARY_LINKS[0]!.href, '/library')
})

test('search finds every page by name, with its section, and the pages visited before', () => {
  const pages = palettePages({
    campaignsEnabled: true,
    draftsEnabled: true,
    sectionLabel: (key) => PLATFORM_DESTINATIONS.find((item) => item.key === key)!.label,
  })
  const named = (query: string) =>
    searchPages(pages, query).map((page) => `${page.label} · ${page.section}`)
  assert.deepEqual(named('deliveries'), ['Deliveries · Campaigns'])
  assert.deepEqual(named('runs'), ['Runs · Automate'])
  assert.ok(named('billing').includes('Billing · Settings'))
  // Settings pages also answer to their keywords.
  assert.ok(named('timezone').includes('General · Settings'))
  assert.deepEqual(named(''), [])
  // Pages a workspace cannot open are not offered.
  const without = palettePages({
    campaignsEnabled: false,
    draftsEnabled: false,
    sectionLabel: String,
  })
  assert.equal(
    without.some((page) => page.section === 'campaigns'),
    false
  )
  assert.deepEqual(
    without.filter((page) => page.section === 'publish').map((page) => page.label),
    ['Link checks']
  )
  // Visits name their page once, newest first; drafts and other unnamed pages are skipped.
  assert.deepEqual(
    visitedPages(pages, [
      '/library?view=brand',
      '/publish/abc123def4',
      '/home',
      '/library?view=brand',
      '/settings/billing',
    ]).map((page) => page.label),
    ['Brand assets', 'Home', 'Billing']
  )
})

test('every Publish link keeps the profile it was opened from', () => {
  for (const link of publishLinks('?set=brand'))
    assert.ok(link.href.endsWith('?set=brand'), link.href)
})

test('Library category pills exclude Brand assets and libraryPageTitle resolves Videos, Brand, and query precedence accurately', () => {
  assert.equal(
    LIBRARY_CATEGORY_LINKS.some((link) => link.href === '/library?view=brand'),
    false
  )
  assert.equal(LIBRARY_CATEGORY_LINKS.length, LIBRARY_LINKS.length - 1)
  assert.equal(libraryPageTitle({}), 'Screenshots · Library')
  assert.equal(libraryPageTitle({ type: 'canvas' }), 'Canvas · Library')
  assert.equal(libraryPageTitle({ type: 'story' }), 'Story Sets · Library')
  assert.equal(libraryPageTitle({ type: 'store' }), 'Store screenshots · Library')
  assert.equal(libraryPageTitle({ type: 'code' }), 'Code images · Library')
  assert.equal(libraryPageTitle({ view: 'assets' }), 'Assets · Library')
  assert.equal(libraryPageTitle({ view: 'assets', type: 'image' }), 'Assets · Library')
  assert.equal(libraryPageTitle({ view: 'assets', type: 'canvas' }), 'Assets · Library')
  assert.equal(libraryPageTitle({ view: 'assets', type: 'video' }), 'Videos · Library')
  assert.equal(libraryPageTitle({ view: 'brand' }), 'Brand')
  assert.equal(libraryPageTitle({ view: 'brand', type: 'canvas' }), 'Brand')
  assert.equal(libraryPageTitle({ view: ['brand', 'assets'] }), 'Brand')
  assert.equal(libraryPageTitle({ type: ['canvas', 'story'] }), 'Canvas · Library')
  assert.equal(libraryPageTitle({ view: 'invalid', type: 'unknown' }), 'Screenshots · Library')
  assert.equal(firstQueryParam(['first', 'second']), 'first')
  assert.equal(firstQueryParam('single'), 'single')
  assert.equal(firstQueryParam(undefined), undefined)

  // activeLink on /library keeps Videos distinct from Assets and honors view=assets precedence.
  assert.equal(
    activeLink(LIBRARY_CATEGORY_LINKS, '/library', new URLSearchParams('view=assets&type=video'))
      ?.label,
    'Videos'
  )
  assert.equal(
    activeLink(LIBRARY_CATEGORY_LINKS, '/library', new URLSearchParams('view=assets&type=canvas'))
      ?.label,
    'Assets'
  )
  assert.equal(
    normalizeLibraryParams(new URLSearchParams('view=assets&type=canvas')).toString(),
    'view=assets'
  )
  assert.equal(paidCapability('/library?view=brand'), 'Brand')

  // Campaigns in-page tabs omit Release inbox since Releases is its own primary Launches pillar.
  assert.deepEqual(
    campaignTabLinks(true).map((item) => item.label),
    ['All campaigns', 'Deliveries', 'Archived']
  )
  assert.deepEqual(
    campaignTabLinks(false).map((item) => item.label),
    ['All campaigns', 'Archived']
  )
})

test('signed-in root lands on /home while preserving legacy editor query redirects', () => {
  assert.equal(signedInRootTarget(new URLSearchParams()), '/home')
  assert.equal(signedInRootTarget(new URLSearchParams('utm_source=x')), '/home?utm_source=x')
  assert.equal(signedInRootTarget(new URLSearchParams('project=proj_1')), '/editor?project=proj_1')
  assert.equal(
    signedInRootTarget(new URLSearchParams('editor=app-store&storeProject=store_1')),
    '/editor?editor=app-store&storeProject=store_1'
  )
  assert.equal(
    signedInRootTarget(new URLSearchParams('storeProject=store_1')),
    '/editor?storeProject=store_1'
  )
  assert.equal(
    signedInRootTarget(new URLSearchParams('start=new&template=minimal')),
    '/editor?start=new&template=minimal'
  )
  assert.equal(signedInRootTarget(new URLSearchParams('asset=asset_1')), '/editor?asset=asset_1')
})

test('retired destinations redirect cleanly and /create stays synced with CREATE_TOOLS and voice notes', () => {
  assert.equal(
    CREATE_LINKS.some((link) => link.href === '/create?view=recent'),
    false
  )
  assert.deepEqual(
    CREATE_LINKS.map((link) => link.label),
    ['New', 'Store screenshots', 'Templates', 'Tools']
  )
  assert.deepEqual(createLinks(false), CREATE_LINKS)
  assert.deepEqual(createLinks(true), [...CREATE_LINKS, VOICE_NOTES])

  assert.equal(libraryRedirectHref('canvas', {}), '/library?type=canvas')
  assert.equal(
    libraryRedirectHref('canvas', { search: 'launch', sort: 'name', type: 'other', view: 'brand' }),
    '/library?type=canvas&search=launch&sort=name'
  )
  assert.equal(
    libraryRedirectHref('story', { search: ['launch'] }),
    '/library?type=story&search=launch'
  )

  const createPageSource = readFileSync('app/[locale]/create/page.tsx', 'utf8')
  for (const tool of CREATE_TOOLS) {
    assert.ok(
      createPageSource.includes(tool.create) ||
        (tool.create === STORE_SCREENSHOTS.href &&
          createPageSource.includes('STORE_SCREENSHOTS.href')),
      `/create page is missing CREATE_TOOLS entry ${tool.label} (${tool.create})`
    )
  }
  assert.ok(createPageSource.includes("view === 'recent'"), '/create redirects legacy view=recent')
  assert.ok(createPageSource.includes('CreateAreaNavigation'), '/create uses dynamic Create nav')

  const voicePageSource = readFileSync('app/[locale]/create/voice/page.tsx', 'utf8')
  assert.ok(
    voicePageSource.includes('CreateAreaNavigation'),
    '/create/voice mounts CreateAreaNavigation'
  )
  assert.ok(voicePageSource.includes('ShellBreadcrumb'), '/create/voice mounts ShellBreadcrumb')

  const batchesPageSource = readFileSync('app/[locale]/publish/batches/page.tsx', 'utf8')
  assert.ok(batchesPageSource.includes('WorkspaceNav'), '/publish/batches keeps WorkspaceNav')
})

test('per-user workspace mode memory isolates users and remembers last-visited routes per mode', () => {
  resetWorkspaceModeMemoryForTests()
  const store = new Map<string, string>()
  const storage = {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => {
      store.set(key, value)
    },
  }

  // Per-user mode isolation with legacy fallback.
  store.set(WORKSPACE_MODE_STORAGE_KEY, 'launches')
  assert.equal(readWorkspaceMode(storage, 'user-a'), 'launches')
  writeWorkspaceMode('studio', storage, 'user-a')
  assert.equal(readWorkspaceMode(storage, 'user-a'), 'studio')
  assert.equal(readWorkspaceMode(storage, 'user-b'), 'launches')
  writeWorkspaceMode('launches', storage, 'user-b')
  assert.equal(readWorkspaceMode(storage, 'user-a'), 'studio')
  assert.equal(readWorkspaceMode(storage, 'user-b'), 'launches')

  // Last-visited routes are validated and isolated per user and mode.
  writeModeRoute('studio', '/library?type=canvas', storage, 'user-a')
  writeModeRoute('launches', '/campaigns/releases', storage, 'user-a')
  writeModeRoute('studio', '/publish/calendar', storage, 'user-b')

  assert.equal(readModeRoute('studio', storage, 'user-a'), '/library?type=canvas')
  assert.equal(readModeRoute('launches', storage, 'user-a'), '/campaigns/releases')
  assert.equal(readModeRoute('studio', storage, 'user-b'), '/publish/calendar')
  assert.equal(readModeRoute('launches', storage, 'user-b'), null)

  // Invalid, retired, shared, external, or wrong-mode routes are rejected.
  for (const invalid of [
    'https://evil.test/library',
    '//evil.test/library',
    '/activity',
    '/canvas',
    '/creative-sets',
    '/create?view=recent',
    '/library?view=brand',
    '/settings/billing',
    '/campaigns/releases',
  ]) {
    assert.equal(sanitizeModeRoute('studio', invalid), null, `studio should reject ${invalid}`)
  }
  assert.equal(sanitizeModeRoute('launches', '/library?type=canvas'), null)
  assert.equal(sanitizeModeRoute('studio', '/fr/library?type=story'), '/library?type=story')
  assert.equal(sanitizeModeRoute('launches', '/home'), '/home')

  // Switching stays in place on shared routes and restores last-visited route across mode-owned routes.
  assert.equal(resolveModeSwitchHref('launches', 'home', '/campaigns/releases'), null)
  assert.equal(resolveModeSwitchHref('launches', undefined, '/campaigns/releases'), null)
  assert.equal(resolveModeSwitchHref('studio', 'library', '/create'), null)
  assert.equal(
    resolveModeSwitchHref('launches', 'library', '/campaigns/releases'),
    '/campaigns/releases'
  )
  assert.equal(resolveModeSwitchHref('launches', 'library', null), '/home')
  assert.equal(
    resolveModeSwitchHref('studio', 'campaigns', '/library?type=canvas'),
    '/library?type=canvas'
  )
})

test('unscoped useWorkspaceMode sibling updates immediately on per-user mode switch while isolating users', async () => {
  const { createRequire } = await import('node:module')
  const { act, createElement } = await import('react')
  const { JSDOM } = createRequire(import.meta.url)('jsdom')
  const dom = new JSDOM('<!doctype html><html><body></body></html>', { url: 'http://localhost' })
  const originals = Object.getOwnPropertyDescriptors(globalThis)
  const browser = {
    window: dom.window,
    self: dom.window,
    document: dom.window.document,
    navigator: dom.window.navigator,
    Element: dom.window.Element,
    HTMLElement: dom.window.HTMLElement,
    Node: dom.window.Node,
    Event: dom.window.Event,
    MouseEvent: dom.window.MouseEvent,
    IS_REACT_ACT_ENVIRONMENT: true,
  }
  Object.defineProperties(globalThis, Object.getOwnPropertyDescriptors(browser))

  try {
    resetWorkspaceModeMemoryForTests()
    const { createRoot } = await import('react-dom/client')
    const { setActiveWorkspaceModeUser, useWorkspaceMode } =
      await import('@/lib/platform/workspace-mode')

    // Pre-populate legacy unscoped key with 'studio' to verify it cannot freeze /home after switch.
    dom.window.localStorage.setItem(WORKSPACE_MODE_STORAGE_KEY, 'studio')

    function SidebarSwitch({ userId }: { userId: string }) {
      const [mode, setMode] = useWorkspaceMode(true, 'home', 'studio', userId)
      return createElement(
        'div',
        null,
        createElement('span', { 'data-sidebar-mode': mode }, mode),
        createElement(
          'button',
          { 'data-switch': 'launches', onClick: () => setMode('launches'), type: 'button' },
          'Launches'
        ),
        createElement(
          'button',
          { 'data-switch': 'studio', onClick: () => setMode('studio'), type: 'button' },
          'Studio'
        )
      )
    }

    function UnscopedHomeHero() {
      const [mode] = useWorkspaceMode(true, 'home', 'studio')
      return createElement('span', { 'data-hero-mode': mode }, mode)
    }

    const container = dom.window.document.createElement('div')
    dom.window.document.body.appendChild(container)
    const root = createRoot(container)

    act(() => {
      root.render(
        createElement(
          'div',
          null,
          createElement(SidebarSwitch, { userId: 'user-a' }),
          createElement(UnscopedHomeHero)
        )
      )
    })

    const sidebarMode = () => container.querySelector('[data-sidebar-mode]')?.textContent
    const heroMode = () => container.querySelector('[data-hero-mode]')?.textContent
    assert.equal(sidebarMode(), 'studio')
    assert.equal(heroMode(), 'studio')

    // Clicking Launches in PlatformSidebar updates unscoped StudioHomeHero in-place immediately.
    act(() => {
      container
        .querySelector('[data-switch="launches"]')
        ?.dispatchEvent(new dom.window.MouseEvent('click', { bubbles: true }))
    })
    assert.equal(sidebarMode(), 'launches')
    assert.equal(heroMode(), 'launches')
    assert.equal(readWorkspaceMode(dom.window.localStorage, 'user-a'), 'launches')
    // User B stays isolated from User A's per-user preference.
    assert.equal(readWorkspaceMode(dom.window.localStorage, 'user-b'), 'studio')

    // Switching active user to User B re-binds unscoped consumers to User B's mode.
    act(() => {
      setActiveWorkspaceModeUser('user-b')
      root.render(
        createElement(
          'div',
          null,
          createElement(SidebarSwitch, { userId: 'user-b' }),
          createElement(UnscopedHomeHero)
        )
      )
    })
    assert.equal(sidebarMode(), 'studio')
    assert.equal(heroMode(), 'studio')

    act(() => root.unmount())
    container.remove()
  } finally {
    resetWorkspaceModeMemoryForTests()
    for (const key of Object.keys(browser)) {
      if (key in originals) Object.defineProperty(globalThis, key, originals[key]!)
      else delete (globalThis as Record<string, unknown>)[key]
    }
    dom.window.close()
  }
})

test('mobileHeaderTitle resolves concise page and area titles across localized routes', () => {
  for (const [pathname, search, expected] of [
    ['/home', '', 'Home'],
    ['/create', '', 'Create'],
    ['/create', 'view=templates', 'Templates'],
    ['/create', 'view=tools', 'Tools'],
    ['/create/voice', '', 'Voice notes'],
    ['/fr/create/voice', '', 'Voice notes'],
    ['/create/video', '', 'Video Studio'],
    ['/create/code', '', 'Code Studio'],
    ['/create/code/proj-1', '', 'Code Studio'],
    ['/create/tweet', '', 'Tweet image'],
    ['/create/store', '', 'Store screenshots'],
    ['/create/tools/crop-image', '', 'Crop'],
    ['/create/tools/remove-background', '', 'Remove background'],
    ['/editor', '', 'Editor'],
    ['/library', '', 'Library'],
    ['/library', 'view=brand', 'Brand'],
    ['/library', 'view=assets&type=video', 'Videos'],
    ['/library', 'type=canvas', 'Canvas'],
    ['/publish', '', 'Publish'],
    ['/publish/calendar', '', 'Calendar'],
    ['/publish/batches/batch-1', '', 'Bulk tools'],
    ['/campaigns/releases', '', 'Releases'],
    ['/releases/11111111-1111-4111-8111-111111111111', '', 'Releases'],
    ['/campaigns/camp-1/spec', '', 'Campaigns'],
    ['/campaigns/deliveries', '', 'Deliveries'],
    ['/workflows/overview', '', 'Automate'],
    ['/workflows/runs', '', 'Runs'],
    ['/settings/billing', '', 'Settings'],
    ['/hub/inbox', '', 'Founder Hub'],
  ] as const) {
    assert.equal(mobileHeaderTitle(pathname, search), expected, `${pathname}?${search}`)
  }
})
