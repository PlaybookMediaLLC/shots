import assert from 'node:assert/strict'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import test from 'node:test'
import ts from 'typescript'
import {
  partitionSettingsNav,
  resolveLegacySettingsRedirect,
} from '../components/workspace/settings-sections'
import { CREATE_TOOLS, IN_APP_TOOLS, PLATFORM_DESTINATIONS } from '../lib/platform/navigation'

const WEB_ROOT = process.cwd()
const REPO_ROOT = resolve(WEB_ROOT, '../../..')

const SIDEBAR_PILLARS_PER_MODE_BUDGET = 4
const SIDEBAR_CORE_BOTTOM_RAIL_BUDGET = 2
const SIDEBAR_CORE_TOTAL_BUDGET = 6
const SETTINGS_SOLO_PRO_PRIMARY_BUDGET = 12
const EDITOR_HEADER_CONTROL_BUDGET = 10
const EDITOR_EMPTY_CONTROL_BUDGET = 20
const EDITOR_EMPTY_DEFAULT_OPEN_SECTIONS_BUDGET = 0
const EDITOR_LOADED_DESIGN_DEFAULT_OPEN_SECTIONS_BUDGET = 3

/** Collect every TS/TSX source file under a directory (skipping test files). */
function walkSourceFiles(dir: string): string[] {
  const entries = readdirSync(dir)
  const files: string[] = []
  for (const entry of entries) {
    const full = resolve(dir, entry)
    const stat = statSync(full)
    if (stat.isDirectory()) {
      files.push(...walkSourceFiles(full))
    } else if (
      (entry.endsWith('.ts') || entry.endsWith('.tsx')) &&
      !entry.endsWith('.test.ts') &&
      !entry.endsWith('.spec.ts') &&
      !entry.endsWith('.d.ts')
    ) {
      files.push(full)
    }
  }
  return files
}

function parseSource(fullPath: string): ts.SourceFile {
  const text = readFileSync(fullPath, 'utf8')
  const kind = fullPath.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS
  return ts.createSourceFile(fullPath, text, ts.ScriptTarget.Latest, true, kind)
}

/**
 * Extracts user-facing string literals, template chunks, and JSX text nodes
 * while skipping import/export module specifiers and non-copy technical attributes.
 */
function extractUserFacingStrings(fullPath: string): string[] {
  const sourceFile = parseSource(fullPath)
  const values: string[] = []

  const NON_COPY_JSX_ATTRIBUTES = new Set([
    'className',
    'data-testid',
    'data-tour-id',
    'data-slot',
    'data-layout',
    'href',
    'id',
    'key',
    'name',
    'type',
    'value',
  ])

  function visit(node: ts.Node): void {
    if (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) return
    if (ts.isJsxAttribute(node)) {
      const attrName = node.name.getText(sourceFile)
      if (NON_COPY_JSX_ATTRIBUTES.has(attrName)) return
    }
    if (
      ts.isStringLiteral(node) ||
      ts.isNoSubstitutionTemplateLiteral(node) ||
      ts.isTemplateHead(node) ||
      ts.isTemplateMiddle(node) ||
      ts.isTemplateTail(node)
    ) {
      if (node.text.trim()) values.push(node.text)
    } else if (ts.isJsxText(node)) {
      const text = node.getText(sourceFile).replace(/\s+/g, ' ').trim()
      if (text) values.push(text)
    }
    ts.forEachChild(node, visit)
  }

  visit(sourceFile)
  return values
}

/** Find a named function declaration or variable initializer in a parsed AST. */
function findFunctionNode(sourceFile: ts.SourceFile, name: string): ts.Node | undefined {
  let found: ts.Node | undefined
  function visit(node: ts.Node): void {
    if (found) return
    if (ts.isFunctionDeclaration(node) && node.name?.text === name) {
      found = node
      return
    }
    if (ts.isVariableDeclaration(node) && ts.isIdentifier(node.name) && node.name.text === name) {
      found = node.initializer
      return
    }
    ts.forEachChild(node, visit)
  }
  visit(sourceFile)
  return found
}

/** Extract runtime string literals inside `new Set<...>([...])` for a named constant. */
function extractStringSetConstant(sourceFile: ts.SourceFile, name: string): string[] {
  const init = findFunctionNode(sourceFile, name)
  assert.ok(
    init && ts.isNewExpression(init),
    `Expected Set constant "${name}" in ${sourceFile.fileName}`
  )
  const values: string[] = []
  function visit(node: ts.Node): void {
    if (ts.isStringLiteral(node)) values.push(node.text)
    ts.forEachChild(node, visit)
  }
  for (const arg of init.arguments ?? []) visit(arg)
  return values
}

/** Collect JSX opening/self-closing element names inside a subtree. */
function collectJsxElements(root: ts.Node): ts.JsxOpeningLikeElement[] {
  const elements: ts.JsxOpeningLikeElement[] = []
  function visit(node: ts.Node): void {
    if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
      elements.push(node)
    }
    ts.forEachChild(node, visit)
  }
  visit(root)
  return elements
}

function getJsxBooleanProp(
  element: ts.JsxOpeningLikeElement,
  sourceFile: ts.SourceFile,
  propName: string
): boolean | undefined {
  for (const prop of element.attributes.properties) {
    if (!ts.isJsxAttribute(prop) || prop.name.getText(sourceFile) !== propName) continue
    if (!prop.initializer) return true
    if (ts.isJsxExpression(prop.initializer) && prop.initializer.expression) {
      if (prop.initializer.expression.kind === ts.SyntaxKind.TrueKeyword) return true
      if (prop.initializer.expression.kind === ts.SyntaxKind.FalseKeyword) return false
    }
  }
  return undefined
}

test('guardrail: sidebar stays <= 4 pillars per mode, <= 2 core bottom-rail items (<= 6 total), and 0 permanently pinned sub-items', () => {
  const sidebarPath = resolve(WEB_ROOT, 'components/platform-shell/PlatformSidebar.tsx')
  const sourceFile = parseSource(sidebarPath)
  const sourceText = readFileSync(sidebarPath, 'utf8')

  const studioKeys = extractStringSetConstant(sourceFile, 'STUDIO_KEYS')
  assert.ok(
    studioKeys.length <= SIDEBAR_PILLARS_PER_MODE_BUDGET,
    `Studio sidebar pillars (${studioKeys.length}: ${studioKeys.join(', ')}) exceeded budget of ${SIDEBAR_PILLARS_PER_MODE_BUDGET}`
  )
  assert.deepEqual(studioKeys, ['home', 'create', 'library', 'publish'])

  const launchesKeys = extractStringSetConstant(sourceFile, 'LAUNCHES_KEYS')
  // Launches mode renders `LAUNCHES_KEYS` plus the `Releases` NavRow alongside `home`.
  const hasReleasesPillar = sourceText.includes('label="Releases"')
  const launchesPillarCount = launchesKeys.length + (hasReleasesPillar ? 1 : 0)
  assert.ok(
    launchesPillarCount <= SIDEBAR_PILLARS_PER_MODE_BUDGET,
    `Launches sidebar pillars (${launchesPillarCount}) exceeded budget of ${SIDEBAR_PILLARS_PER_MODE_BUDGET}`
  )

  const bottomRailFn = findFunctionNode(sourceFile, 'SharedBottomRail')
  assert.ok(bottomRailFn, 'SharedBottomRail must exist in PlatformSidebar.tsx')
  const bottomRailElements = collectJsxElements(bottomRailFn)
  // Core Shots shared bottom-rail items (Brand + Settings); optional #836 Founder Hub (/hub) sits separately.
  const coreBottomRailItems = bottomRailElements.filter((el) => {
    const tag = el.tagName.getText(sourceFile)
    if (tag === 'BrandNavRow') return true
    if (tag === 'NavRow') {
      const text = el.getText(sourceFile)
      return !text.includes('href="/hub"')
    }
    return false
  })
  assert.ok(
    coreBottomRailItems.length <= SIDEBAR_CORE_BOTTOM_RAIL_BUDGET,
    `Shared bottom rail core items (${coreBottomRailItems.length}) exceeded budget of ${SIDEBAR_CORE_BOTTOM_RAIL_BUDGET}`
  )
  assert.ok(
    studioKeys.length + coreBottomRailItems.length <= SIDEBAR_CORE_TOTAL_BUDGET,
    `Studio core sidebar total exceeded ${SIDEBAR_CORE_TOTAL_BUDGET}`
  )
  assert.ok(
    launchesPillarCount + coreBottomRailItems.length <= SIDEBAR_CORE_TOTAL_BUDGET,
    `Launches core sidebar total exceeded ${SIDEBAR_CORE_TOTAL_BUDGET}`
  )

  // Zero permanently pinned sub-items: Store screenshots must NOT be pinned directly in PlatformSidebar,
  // and AreaSubNav must remain conditional on `active && subs && !collapsed && !locked`.
  assert.ok(
    !sourceText.includes('STORE_SCREENSHOTS'),
    'PlatformSidebar.tsx must not permanently pin STORE_SCREENSHOTS'
  )
  assert.match(
    sourceText,
    /const listed = active && subs && !collapsed && !locked/,
    'Sidebar sub-navigation must only expand for the active, unlocked, non-collapsed area'
  )

  // Sanity-check registry integrity: every Create tool stays accounted for.
  assert.ok(CREATE_TOOLS.length >= 6)
  assert.ok(IN_APP_TOOLS.length >= 7)
  assert.ok(PLATFORM_DESTINATIONS.length <= 8)
})

test('guardrail: solo Pro default visible Settings sections stay <= 12 and Founder Hub stays hidden when disconnected', () => {
  const soloPro = partitionSettingsNav({
    canManageBilling: true,
    canManageWorkspace: true,
    draftsEnabled: true,
    founderHubConnected: false,
    paidPlan: true,
  })
  assert.ok(
    soloPro.primaryCount <= SETTINGS_SOLO_PRO_PRIMARY_BUDGET,
    `Solo Pro primary Settings sections (${soloPro.primaryCount}) exceeded budget of ${SETTINGS_SOLO_PRO_PRIMARY_BUDGET}`
  )
  assert.equal(soloPro.expandSecondaryByDefault, false)
  const primaryIds = soloPro.primaryGroups.flatMap((group) => group.items.map((item) => item.id))
  const secondaryIds = soloPro.secondaryGroups.flatMap((group) =>
    group.items.map((item) => item.id)
  )
  assert.ok(
    !primaryIds.includes('founder-hub') && !secondaryIds.includes('founder-hub'),
    'Founder Hub must remain hidden in Settings when disconnected'
  )
  for (const enterpriseId of ['sso', 'permission-groups', 'whitelabel', 'audit', 'api'] as const) {
    assert.ok(
      !primaryIds.includes(enterpriseId),
      `Enterprise/advanced section "${enterpriseId}" must not crowd primary Settings`
    )
  }

  const member = partitionSettingsNav({
    canManageBilling: false,
    canManageWorkspace: false,
    draftsEnabled: true,
    founderHubConnected: false,
    paidPlan: true,
  })
  assert.ok(member.primaryCount <= SETTINGS_SOLO_PRO_PRIMARY_BUDGET)

  // Legacy /settings/* bookmarks never 404.
  for (const [legacy, expected] of [
    ['profile', '/settings/account'],
    ['preferences', '/settings/appearance'],
    ['social-sets', '/settings/publishing-brands'],
    ['api-keys', '/settings/developers'],
    ['brand', '/settings/brand-kit'],
  ] as const) {
    assert.equal(resolveLegacySettingsRedirect([legacy]), expected)
  }
})

test('guardrail: /editor defaults SectionWrapper closed, keeps empty canvas <= 20 controls, and EditorHeader <= 10 top-level controls', () => {
  // 1. SectionWrapper defaults `defaultOpen = false`.
  const wrapperPath = resolve(WEB_ROOT, 'components/editor/sections/SectionWrapper.tsx')
  const wrapperSource = readFileSync(wrapperPath, 'utf8')
  assert.match(
    wrapperSource,
    /defaultOpen\s*=\s*false/,
    'SectionWrapper.tsx must default `defaultOpen = false` to prevent panel sprawl'
  )

  // 2. Empty /editor (`EmptyDesignStart`) has 0 default-open sections and stays <= 20 total interactive controls.
  const panelTabsPath = resolve(WEB_ROOT, 'components/editor/panels/panel-tabs.tsx')
  const panelTabsAst = parseSource(panelTabsPath)
  const emptyDesignFn = findFunctionNode(panelTabsAst, 'EmptyDesignStart')
  assert.ok(emptyDesignFn, 'EmptyDesignStart must exist in panel-tabs.tsx')
  const emptyElements = collectJsxElements(emptyDesignFn)
  const emptyOpenSections = emptyElements.filter((el) => {
    const tag = el.tagName.getText(panelTabsAst)
    if (!tag.endsWith('Section') && tag !== 'SectionWrapper') return false
    return getJsxBooleanProp(el, panelTabsAst, 'defaultOpen') === true
  })
  assert.ok(
    emptyOpenSections.length <= EDITOR_EMPTY_DEFAULT_OPEN_SECTIONS_BUDGET,
    `Empty /editor must have <= ${EDITOR_EMPTY_DEFAULT_OPEN_SECTIONS_BUDGET} default-open sections, found ${emptyOpenSections.length}`
  )

  const emptyButtons = emptyElements.filter(
    (el) => el.tagName.getText(panelTabsAst) === 'Button'
  ).length
  const emptyCollapsedSections = emptyElements.filter((el) =>
    el.tagName.getText(panelTabsAst).endsWith('Section')
  ).length

  // Loaded Design tab opens at most 3 essential sections by default.
  const designTabFn = findFunctionNode(panelTabsAst, 'DesignTabContent')
  assert.ok(designTabFn, 'DesignTabContent must exist in panel-tabs.tsx')
  const loadedOpenSections = collectJsxElements(designTabFn).filter((el) => {
    const tag = el.tagName.getText(panelTabsAst)
    if (!tag.endsWith('Section') && tag !== 'SectionWrapper') return false
    return getJsxBooleanProp(el, panelTabsAst, 'defaultOpen') === true
  })
  assert.ok(
    loadedOpenSections.length <= EDITOR_LOADED_DESIGN_DEFAULT_OPEN_SECTIONS_BUDGET,
    `Loaded Design tab opened ${loadedOpenSections.length} sections by default (budget <= ${EDITOR_LOADED_DESIGN_DEFAULT_OPEN_SECTIONS_BUDGET})`
  )

  // 3. EditorHeader stays <= 10 top-level desktop controls and never mounts legacy ExportSlideshowDialog.
  const headerPath = resolve(WEB_ROOT, 'components/editor/EditorHeader.tsx')
  const headerSource = readFileSync(headerPath, 'utf8')
  assert.ok(
    !headerSource.includes('ExportSlideshowDialog'),
    'Legacy ExportSlideshowDialog must remain retired from EditorHeader.tsx'
  )

  const headerAst = parseSource(headerPath)
  const editorHeaderFn = findFunctionNode(headerAst, 'EditorHeader')
  assert.ok(editorHeaderFn, 'EditorHeader must exist in EditorHeader.tsx')

  // Find the <header data-testid="editor-header"> JSX element and count desktop top-level triggers/controls
  // (excluding mobile-only triggers, hidden file inputs, and menu items inside DropdownMenuContent/PopoverContent).
  let headerElement: ts.JsxElement | undefined
  function findHeader(node: ts.Node): void {
    if (headerElement) return
    if (
      ts.isJsxElement(node) &&
      node.openingElement.tagName.getText(headerAst) === 'header' &&
      node.openingElement.getText(headerAst).includes('editor-header')
    ) {
      headerElement = node
      return
    }
    ts.forEachChild(node, findHeader)
  }
  findHeader(editorHeaderFn)
  assert.ok(headerElement, 'Expected <header data-testid="editor-header"> in EditorHeader.tsx')

  const TOP_LEVEL_HEADER_COMPONENTS = new Set([
    'ProjectMenu',
    'ToolButton',
    'ShareButton',
    'PublishButton',
    'FeedbackWidget',
  ])
  const SKIPPED_SUBTREES = new Set([
    'PopoverContent',
    'DropdownMenuContent',
    'TooltipContent',
    'AlertDialog',
  ])

  let desktopHeaderControlCount = 0
  function countHeaderControls(node: ts.Node): void {
    if (ts.isJsxElement(node)) {
      const tag = node.openingElement.tagName.getText(headerAst)
      if (SKIPPED_SUBTREES.has(tag)) return
      if (TOP_LEVEL_HEADER_COMPONENTS.has(tag)) {
        desktopHeaderControlCount += 1
        return
      }
      if (tag === 'Button') {
        const text = node.openingElement.getText(headerAst)
        // Skip mobile-only Templates button and conditional empty-image Upload button when hasImage is true.
        if (
          !text.includes('editor-templates-trigger') &&
          !node.getText(headerAst).includes('Upload image…')
        ) {
          desktopHeaderControlCount += 1
        }
        return
      }
    } else if (ts.isJsxSelfClosingElement(node)) {
      const tag = node.tagName.getText(headerAst)
      if (TOP_LEVEL_HEADER_COMPONENTS.has(tag)) {
        desktopHeaderControlCount += 1
        return
      }
    }
    ts.forEachChild(node, countHeaderControls)
  }
  countHeaderControls(headerElement)

  assert.ok(
    desktopHeaderControlCount <= EDITOR_HEADER_CONTROL_BUDGET,
    `EditorHeader top-level desktop controls (${desktopHeaderControlCount}) exceeded budget of ${EDITOR_HEADER_CONTROL_BUDGET}`
  )

  // Empty desktop canvas interactive controls = empty Design tab (buttons + collapsed section headers) +
  // 2 canvas panel toggles + empty header controls (ProjectMenu, AspectRatio, View, More, FeedbackWidget = 5) + 4 Compose tab triggers.
  const emptyCanvasEstimate = emptyButtons + emptyCollapsedSections + 2 + 5 + 4
  assert.ok(
    emptyCanvasEstimate <= EDITOR_EMPTY_CONTROL_BUDGET,
    `Empty /editor interactive control budget exceeded (${emptyCanvasEstimate} > ${EDITOR_EMPTY_CONTROL_BUDGET})`
  )
})

test('guardrail: zero forbidden internal jargon leaks across navigation, settings, onboarding, share, export, and workflow UI', () => {
  const FORBIDDEN_JARGON: readonly { label: string; pattern: RegExp }[] = [
    { label: 'inspectWorkspaceSetup', pattern: /\binspectWorkspaceSetup\b/i },
    { label: 'social set', pattern: /\bsocial sets?\b/i },
    { label: 'surface slug', pattern: /\bsurface slug\b/i },
    { label: 'Worker inactive', pattern: /\bworker inactive\b/i },
    { label: 'Publish link', pattern: /\bpublish link\b/i },
    { label: 'Save to workspace', pattern: /\bsave to workspace\b/i },
    { label: 'AES-256-GCM', pattern: /\bAES-256-GCM\b/i },
  ]

  const auditedDirectories = [
    'components/platform-shell',
    'components/settings',
    'components/workspace',
    'components/onboarding',
    'components/auth',
    'components/editor/share',
    'components/export',
    'components/workflows',
  ]

  const files = [
    resolve(WEB_ROOT, 'lib/platform/navigation.ts'),
    ...auditedDirectories.flatMap((dir) => walkSourceFiles(resolve(WEB_ROOT, dir))),
  ]
  assert.ok(files.length >= 40, `Expected >= 40 audited UI files, found ${files.length}`)

  const violations: string[] = []
  for (const fullPath of files) {
    const rel = relative(WEB_ROOT, fullPath)
    const strings = extractUserFacingStrings(fullPath)
    for (const value of strings) {
      for (const rule of FORBIDDEN_JARGON) {
        if (rule.pattern.test(value)) {
          violations.push(`${rel}: forbidden "${rule.label}" in ${JSON.stringify(value)}`)
        }
      }
    }
  }

  assert.deepEqual(
    violations,
    [],
    `Found forbidden internal jargon in user-facing UI:\n${violations.join('\n')}`
  )
})

test('guardrail: ProductTour remains strictly opt-in and non-modal', () => {
  const shellSource = readFileSync(
    resolve(WEB_ROOT, 'components/platform-shell/PlatformShell.tsx'),
    'utf8'
  )
  assert.match(
    shellSource,
    /<ProductTourProvider\b[^>]*autoStart=\{false\}/,
    'PlatformShell.tsx must keep ProductTourProvider strictly opt-in (autoStart={false})'
  )

  const tourSource = readFileSync(
    resolve(WEB_ROOT, 'components/platform-shell/ProductTour.tsx'),
    'utf8'
  )
  assert.ok(
    !tourSource.includes('onInteractOutside={(event) => event.preventDefault()}'),
    'ProductTour.tsx must not lock outside clicks with onInteractOutside preventDefault'
  )
})

test('guardrail: PR template enforces UX Impact Note and usability protocol documents all 5 task targets', () => {
  const prTemplate = readFileSync(resolve(REPO_ROOT, '.github/pull_request_template.md'), 'utf8')
  for (const required of [
    'UX Impact Note',
    'top-level route',
    'sidebar item',
    'EditorHeader control',
    'Settings section',
    'readConsent()?.analytics',
  ]) {
    assert.ok(
      prTemplate.includes(required),
      `.github/pull_request_template.md must include "${required}"`
    )
  }

  const protocol = readFileSync(
    resolve(REPO_ROOT, 'docs/product/web-usability-validation-protocol.md'),
    'utf8'
  )
  for (const required of ['< 90s', '< 2m', '<= 4', '< 60s', '< 3m', '< 45s', 'manual follow-up']) {
    assert.ok(
      protocol.includes(required),
      `docs/product/web-usability-validation-protocol.md must include "${required}"`
    )
  }
})
