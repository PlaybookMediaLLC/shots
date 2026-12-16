import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'
import ts from 'typescript'
import { AI_MODEL_TIER_LIST, AI_SURFACE_SLOTS } from '../lib/ai/models/tiers'
import {
  CREATE_TOOLS,
  IN_APP_TOOLS,
  LIBRARY_LINKS,
  PLATFORM_DESTINATIONS,
} from '../lib/platform/navigation'
import { SETTINGS_SECTIONS } from '../components/workspace/settings-sections'

const WEB_ROOT = process.cwd()
const REPO_ROOT = resolve(WEB_ROOT, '../../..')

/** Extracts every string literal, template chunk, and JSX text node from a TS/TSX file. */
function extractCodeStrings(relativePath: string): string[] {
  const fullPath = resolve(WEB_ROOT, relativePath)
  const sourceText = readFileSync(fullPath, 'utf8')
  const kind = relativePath.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS
  const sourceFile = ts.createSourceFile(fullPath, sourceText, ts.ScriptTarget.Latest, true, kind)
  const strings: string[] = []

  function visit(node: ts.Node): void {
    if (
      ts.isStringLiteral(node) ||
      ts.isNoSubstitutionTemplateLiteral(node) ||
      ts.isTemplateHead(node) ||
      ts.isTemplateMiddle(node) ||
      ts.isTemplateTail(node)
    ) {
      strings.push(node.text)
    } else if (ts.isJsxText(node)) {
      const text = node.getText(sourceFile).replace(/\s+/g, ' ').trim()
      if (text) strings.push(text)
    }
    ts.forEachChild(node, visit)
  }

  visit(sourceFile)
  return strings
}

/** Finds any `<Link href="...">...</Link>` JSX label pairs in a TSX component. */
function extractLinkLabels(relativePath: string): { href: string; label: string }[] {
  const fullPath = resolve(WEB_ROOT, relativePath)
  const sourceText = readFileSync(fullPath, 'utf8')
  const sourceFile = ts.createSourceFile(
    fullPath,
    sourceText,
    ts.ScriptTarget.Latest,
    true,
    ts.ScriptKind.TSX
  )
  const links: { href: string; label: string }[] = []

  function visit(node: ts.Node): void {
    if (ts.isJsxElement(node)) {
      let href: string | null = null
      for (const prop of node.openingElement.attributes.properties) {
        if (
          ts.isJsxAttribute(prop) &&
          prop.name.getText(sourceFile) === 'href' &&
          prop.initializer &&
          ts.isStringLiteral(prop.initializer)
        ) {
          href = prop.initializer.text
        }
      }
      if (href) {
        const label = node.children
          .filter(ts.isJsxText)
          .map((child) => child.getText(sourceFile).replace(/\s+/g, ' ').trim())
          .filter(Boolean)
          .join(' ')
        links.push({ href, label })
      }
    }
    ts.forEachChild(node, visit)
  }

  visit(sourceFile)
  return links
}

const FORBIDDEN_INTERNAL_PATTERNS: readonly { label: string; pattern: RegExp }[] = [
  { label: 'inspectWorkspaceSetup', pattern: /\binspectWorkspaceSetup\b/i },
  { label: 'social set', pattern: /\bsocial sets?\b/i },
  { label: 'surface slug', pattern: /\bsurface slug\b/i },
  { label: 'Event enrichment', pattern: /\bevent enrichment\b/i },
  { label: 'Worker inactive', pattern: /\bworker inactive\b/i },
]

function assertNoForbiddenJargon(entries: readonly string[], scope: string): void {
  for (const text of entries) {
    for (const rule of FORBIDDEN_INTERNAL_PATTERNS) {
      assert.doesNotMatch(
        text,
        rule.pattern,
        `${scope} must not expose forbidden internal term "${rule.label}": ${JSON.stringify(text)}`
      )
    }
  }
}

test('canonical glossary doc defines core 1-to-1 nouns and forbidden internal terms', () => {
  const glossary = readFileSync(resolve(REPO_ROOT, 'docs/product/glossary.md'), 'utf8')

  for (const canonicalTerm of [
    'Account',
    'Appearance',
    'Product brief',
    'Publishing profile',
    'Create share link',
    'Link ready',
    'Save to Library',
    'Brand voice',
    'Voice memos',
  ]) {
    assert.ok(
      glossary.includes(canonicalTerm),
      `docs/product/glossary.md should document canonical term "${canonicalTerm}"`
    )
  }

  for (const forbiddenTerm of [
    'inspectWorkspaceSetup',
    'social set',
    'surface slug',
    'Event enrichment',
    'Worker inactive',
  ]) {
    assert.ok(
      glossary.includes(forbiddenTerm),
      `docs/product/glossary.md should list forbidden term "${forbiddenTerm}"`
    )
  }
})

test('AccountMenu labels /settings/account as Account and /settings/appearance as Appearance', () => {
  const links = extractLinkLabels('components/auth/AccountMenu.tsx')
  const byHref = new Map(links.map((link) => [link.href, link.label]))

  assert.equal(byHref.get('/settings/account'), 'Account')
  assert.equal(byHref.get('/settings/appearance'), 'Appearance')
  assert.equal(byHref.get('/settings'), 'Settings')
  assert.ok(!links.some((link) => link.label === 'Profile'))
  assert.ok(!links.some((link) => link.label === 'Preferences'))
})

test('ShareDialog separates share links from social publishing verbs', () => {
  const strings = extractCodeStrings('components/editor/share/ShareDialog.tsx')

  assert.ok(strings.includes('Create share link'))
  assert.ok(strings.includes('Creating link…'))
  assert.ok(strings.includes('Link ready'))

  for (const banned of ['Publish link', 'Publishing…', 'Published', 'Publishes this design']) {
    assert.ok(
      !strings.some((value) => value.includes(banned)),
      `ShareDialog.tsx must not render "${banned}"`
    )
  }
})

test('SaveToWorkspaceButton and WorkspaceAssets use Save to Library / Saved to Library', () => {
  const buttonStrings = extractCodeStrings('components/workspace/SaveToWorkspaceButton.tsx')

  assert.ok(buttonStrings.includes('Save to Library'))
  assert.ok(buttonStrings.includes('Saved to Library'))
  assert.ok(buttonStrings.includes('Could not save to Library'))

  for (const banned of ['Save to workspace', 'Saved to workspace', 'Could not save to workspace']) {
    assert.ok(
      !buttonStrings.includes(banned),
      `SaveToWorkspaceButton.tsx must not render "${banned}"`
    )
  }

  const assetsStrings = extractCodeStrings('components/workspace/WorkspaceAssets.tsx')
  assert.ok(assetsStrings.some((value) => value.includes('Save to Library')))
  assert.ok(!assetsStrings.some((value) => value.includes('Save to workspace')))
})

test('WorkspaceReadinessCard prompt uses plain product brief with zero internal tool names', () => {
  const strings = extractCodeStrings('components/platform-shell/WorkspaceReadinessCard.tsx')
  const prompt = strings.find((value) => value.includes('Review my workspace setup'))

  assert.ok(prompt, 'WorkspaceReadinessCard.tsx must define a plain-English setup prompt')
  assert.match(prompt, /\bproduct brief\b/i)
  assert.doesNotMatch(prompt, /\bproduct profile\b/i)
  assertNoForbiddenJargon(strings, 'WorkspaceReadinessCard.tsx')
})

test('workflow-ui and composer options use publishing profile and plain loading copy', () => {
  const strings = extractCodeStrings('components/workflows/workflow-ui.tsx')

  assert.ok(
    strings.some((value) => value.includes('shared publishing profile in Publish settings'))
  )
  assert.ok(strings.some((value) => value.includes('Release details are still loading')))
  assertNoForbiddenJargon(strings, 'workflow-ui.tsx')

  const pinterestStrings = extractCodeStrings('components/write/composer/pinterest-options.tsx')
  assert.ok(
    pinterestStrings.some((value) =>
      value.includes('Choose a publishing profile with a Pinterest account')
    )
  )
  assertNoForbiddenJargon(pinterestStrings, 'pinterest-options.tsx')
})

test('AI model tiers and campaign copilot launchers hide internal surface terminology', () => {
  for (const slot of AI_SURFACE_SLOTS) {
    assert.doesNotMatch(
      slot.label,
      /\bsurface\b/i,
      `AI_SURFACE_SLOTS label for ${slot.id} must not expose "surface"`
    )
    assert.doesNotMatch(
      slot.description,
      /\bsurface\b/i,
      `AI_SURFACE_SLOTS description for ${slot.id} must not expose "surface"`
    )
  }

  for (const tier of AI_MODEL_TIER_LIST) {
    assert.doesNotMatch(tier.description, /\b(BYOK|AES-256-GCM|surface)\b/i)
  }

  const launcherStrings = extractCodeStrings('components/campaign-copilot/CopilotLaunchers.tsx')
  assertNoForbiddenJargon(launcherStrings, 'CopilotLaunchers.tsx')
  assert.ok(
    !launcherStrings.some((value) => /\bsurface\b/i.test(value)),
    'CopilotLaunchers.tsx must not expose "surface" in user-visible prompts'
  )
})

test('BrandAssets provides inline brand kit editing plus direct Brand settings and Product brief links', () => {
  const strings = extractCodeStrings('components/platform-hub/BrandAssets.tsx')

  assert.ok(strings.includes('New brand kit'))
  assert.ok(strings.includes('Edit'))
  assert.ok(strings.includes('Delete'))
  assert.ok(strings.includes('Brand settings'))
  assert.ok(strings.includes('Product brief'))
  assert.ok(strings.includes('/settings/brand-kit'))
  assert.ok(strings.includes('/settings/product'))
  assertNoForbiddenJargon(strings, 'BrandAssets.tsx')
})

test('navigation and settings registries expose zero forbidden internal identifiers', () => {
  const navCopy = [
    ...PLATFORM_DESTINATIONS.map((entry) => entry.label),
    ...CREATE_TOOLS.flatMap((entry) => [entry.label, entry.library.label]),
    ...IN_APP_TOOLS.flatMap((entry) => [entry.label, entry.title, entry.description]),
    ...LIBRARY_LINKS.map((entry) => entry.label),
  ]
  assertNoForbiddenJargon(navCopy, 'lib/platform/navigation.ts')

  const settingsCopy = SETTINGS_SECTIONS.flatMap((section) => [section.title, section.description])
  assertNoForbiddenJargon(settingsCopy, 'components/workspace/settings-sections.ts')
})
