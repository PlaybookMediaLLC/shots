#!/usr/bin/env node
// Verification Infrastructure & AGENTS.md Integrity Guard (ADR-0011).
// Prevents silent weakening, skipping, deletion of protected tests/registries,
// mutation baseline lowering, or removal/modification of pre-existing or
// mandatory AGENTS.md verification instructions.
import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = dirname(dirname(fileURLToPath(import.meta.url)))

// Pinned policy bounds so editing verification/agents-md-baseline.json alone
// cannot raise the prompt size ceiling or weaken required invariant anchors.
const PINNED_SCHEMA_VERSION = 2
const PINNED_MAX_ROOT_AGENTS_BYTES = 12288
const PINNED_MAX_FOUNDER_HUB_AGENTS_BYTES = 10240
const PINNED_REQUIRED_HEADINGS = [
  '## Repository layout',
  '## Reuse before writing new code',
  '## Engineering standards',
  '## Mandatory workflow (implement, verify, review, video evidence)',
  '## Mandatory Golden Path Protection and Regression Verification',
  '### Prohibited agent behavior',
]
const PINNED_REQUIRED_REFERENCES = [
  'verification/golden-paths.json',
  'verification/invariants.json',
  'verification/spec-map.json',
  'verification/incident-regressions.json',
  'docs/adr/README.md',
  'verification/change-impact.mjs',
  'verification/validate-registry.mjs',
  'verification/verify-integrity.mjs',
  'verification/verify-agent-instructions.mjs',
  'verification/smt/verify-policies.py',
  'UNKNOWN_DELIVERY',
  'web/lib/auth/access.ts',
  'pr-video-evidence',
]

const REQUIRED_CODEOWNERS_PATHS = [
  '/verification/',
  '/docs/adr/',
  '/AGENTS.md',
  '/.github/workflows/ci.yml',
  '/.github/workflows/nightly.yml',
  '/dev/guardrails',
  '/dev/e2e-plan.mjs',
  '/clients/eslint.config.mjs',
  '/server/internal/product/conformance_integration_test.go',
]

const DIFF_SCAN_EXEMPT_FILES = new Set([
  'verification/verify-integrity.mjs',
  'verification/test/integrity.test.mjs',
  'verification/prove-acceptance.mjs',
])

const DIFF_PROTECTED_PREFIXES = [
  'clients/apps/web/app/',
  'clients/apps/web/components/',
  'clients/apps/web/lib/',
  'clients/apps/web/test/',
  'clients/apps/collab-server/',
  'clients/packages/',
  'verification/',
  'server/internal/',
  'server/platformmigrations/',
]

/**
 * Verifies AGENTS.md and founder-hub/AGENTS.md preserve all mandatory semantic
 * invariant anchors and stay within their token/byte budgets so critical rules
 * are never buried or removed.
 */
export function verifyAgentsMdIntegrity(root = ROOT) {
  const violations = []
  const baselinePath = join(root, 'verification/agents-md-baseline.json')
  const agentsPath = join(root, 'AGENTS.md')

  if (!existsSync(baselinePath)) {
    return ['[ADR-0011] Missing verification/agents-md-baseline.json']
  }
  if (!existsSync(agentsPath)) {
    return ['[ADR-0011] AGENTS.md was deleted!']
  }

  const baseline = JSON.parse(readFileSync(baselinePath, 'utf8'))
  if (
    baseline.schemaVersion !== PINNED_SCHEMA_VERSION ||
    typeof baseline.maxRootAgentsBytes !== 'number' ||
    baseline.maxRootAgentsBytes > PINNED_MAX_ROOT_AGENTS_BYTES ||
    typeof baseline.maxFounderHubAgentsBytes !== 'number' ||
    baseline.maxFounderHubAgentsBytes > PINNED_MAX_FOUNDER_HUB_AGENTS_BYTES
  ) {
    violations.push(
      `[ADR-0011] verification/agents-md-baseline.json was tampered with! Expected schemaVersion=${PINNED_SCHEMA_VERSION} and size caps <= ${PINNED_MAX_ROOT_AGENTS_BYTES}/${PINNED_MAX_FOUNDER_HUB_AGENTS_BYTES} bytes.`
    )
  }

  const effectiveRootCap =
    typeof baseline.maxRootAgentsBytes === 'number'
      ? Math.min(baseline.maxRootAgentsBytes, PINNED_MAX_ROOT_AGENTS_BYTES)
      : PINNED_MAX_ROOT_AGENTS_BYTES
  const effectiveFounderHubCap =
    typeof baseline.maxFounderHubAgentsBytes === 'number'
      ? Math.min(baseline.maxFounderHubAgentsBytes, PINNED_MAX_FOUNDER_HUB_AGENTS_BYTES)
      : PINNED_MAX_FOUNDER_HUB_AGENTS_BYTES

  const raw = readFileSync(agentsPath)
  const text = raw.toString('utf8')

  if (raw.length > effectiveRootCap) {
    violations.push(
      `[ADR-0011] AGENTS.md exceeds maximum size cap (${raw.length} bytes > ${effectiveRootCap} bytes). Move runbooks to docs/ or enforce rules in code instead of bloating the root prompt.`
    )
  }

  const requiredHeadings = new Set([
    ...PINNED_REQUIRED_HEADINGS,
    ...(baseline.requiredHeadings ?? []),
  ])
  for (const heading of requiredHeadings) {
    if (!text.includes(heading)) {
      violations.push(`[ADR-0011] AGENTS.md is missing mandatory heading: "${heading}"`)
    }
  }
  const requiredRefs = new Set([
    ...PINNED_REQUIRED_REFERENCES,
    ...(baseline.requiredReferences ?? []),
  ])
  for (const ref of requiredRefs) {
    if (!text.includes(ref)) {
      violations.push(`[ADR-0011] AGENTS.md is missing mandatory invariant reference: "${ref}"`)
    }
  }
  if (!text.includes('Prohibited agent behavior')) {
    violations.push('[ADR-0011] AGENTS.md is missing Prohibited agent behavior rules')
  }

  const fhAgentsPath = join(root, 'founder-hub/AGENTS.md')
  if (existsSync(fhAgentsPath)) {
    const fhRaw = readFileSync(fhAgentsPath)
    if (fhRaw.length > effectiveFounderHubCap) {
      violations.push(
        `[ADR-0011] founder-hub/AGENTS.md exceeds maximum size cap (${fhRaw.length} bytes > ${effectiveFounderHubCap} bytes).`
      )
    }
  }

  return violations
}

/**
 * Inspects a test file's source for skipped tests, focused tests, or empty assertionless tests.
 */
export function scanTestSourceForWeakening(relPath, source) {
  const violations = []
  const skipPattern = /^\s*(?:test|it|describe)\.(?:skip|todo|only)\s*\(/gm
  for (const m of source.matchAll(skipPattern)) {
    const line = source.slice(0, m.index).split('\n').length
    violations.push(
      `[ADR-0011] ${relPath}:${line}: Prohibited test weakening (${m[0].trim()}) in protected test file`
    )
  }
  // Catch node:test options-object skips ({ skip: true }, { todo: true }, { only: true }) and t.skip()
  if (relPath.endsWith('.ts') || relPath.endsWith('.mjs') || relPath.endsWith('.js')) {
    const nodeTestOptSkip =
      /^\s*(?:test|it|describe)\s*\([^;\n]*\{\s*(?:skip|todo|only)\s*:/gm
    for (const m of source.matchAll(nodeTestOptSkip)) {
      const line = source.slice(0, m.index).split('\n').length
      violations.push(
        `[ADR-0011] ${relPath}:${line}: Prohibited node:test option weakening (${m[0].trim().slice(0, 80)})`
      )
    }
    const ctxSkip = /^\s*t\.skip\s*\(/gm
    for (const m of source.matchAll(ctxSkip)) {
      const line = source.slice(0, m.index).split('\n').length
      violations.push(
        `[ADR-0011] ${relPath}:${line}: Prohibited t.skip() in protected test file`
      )
    }
  }
  // Go t.Skip / t.SkipNow / t.Skipf allowed ONLY in explicit DB/Temporal-env-gated integration tests
  if (relPath.endsWith('_test.go')) {
    const hasRealEnvGate =
      relPath.endsWith('_integration_test.go') ||
      /os\.Getenv\(\s*"[A-Z0-9_]*_TEST_(?:DATABASE_URL|TEMPORAL_ADDRESS)"\s*\)/.test(source)
    if (!hasRealEnvGate) {
      const goSkip = /\bt\.Skip(?:f|Now)?\s*\(/g
      for (const m of source.matchAll(goSkip)) {
        const line = source.slice(0, m.index).split('\n').length
        violations.push(
          `[ADR-0011] ${relPath}:${line}: Prohibited unconditional t.Skip() in protected Go test`
        )
      }
    }
  }
  // Ensure test file actually contains at least one assertion
  if (
    (relPath.endsWith('.test.ts') || relPath.endsWith('.test.mjs')) &&
    !/\b(?:assert\.|expect\()/.test(source)
  ) {
    violations.push(
      `[ADR-0011] ${relPath}: Protected test file contains zero assertions (assert.* or expect())`
    )
  }
  return violations
}

/**
 * Checks a unified diff string for unauthorized test/guardrail/baseline weakening.
 */
export function scanDiffForIntegrityWeakening(diffText) {
  const violations = []
  let currentFile = ''
  let isNewFile = false
  const flaggedBaselines = new Set()
  const suppressionRe = /(?:\beslint-disable\b|@ts-(?:ignore|nocheck|expect-error)\b|\/\/\s*nolint\b)/
  const skipDotRe = /\b(?:test|it|describe)\.(?:skip|todo|only)\s*\(/
  const skipOptRe = /\b(?:test|it|describe)\s*\([^;\n]*\{\s*(?:skip|todo|only)\s*:/
  const ctxSkipRe = /\bt\.skip\s*\(/

  for (const line of diffText.split('\n')) {
    if (line.startsWith('--- ')) {
      isNewFile = line.trim() === '--- /dev/null'
      continue
    }
    if (line.startsWith('+++ b/')) {
      currentFile = line.slice(6).trim()
      continue
    }
    if (!line.startsWith('+') || line.startsWith('+++')) continue
    const added = line.slice(1)

    if (!isNewFile && currentFile === 'verification/mutation/baseline.json') {
      if (!flaggedBaselines.has(currentFile)) {
        flaggedBaselines.add(currentFile)
        violations.push(
          `[ADR-0011] ${currentFile}: Verification baseline modified — requires CODEOWNERS review and explicit ADR justification`
        )
      }
      continue
    }

    const isProtectedCode = DIFF_PROTECTED_PREFIXES.some((p) => currentFile.startsWith(p))
    if (isProtectedCode && !DIFF_SCAN_EXEMPT_FILES.has(currentFile)) {
      if (suppressionRe.test(added)) {
        violations.push(
          `[ADR-0011] ${currentFile}: Added lint/type suppression (${added.trim().slice(0, 80)}) in protected path`
        )
      }
      if (skipDotRe.test(added) || skipOptRe.test(added) || ctxSkipRe.test(added)) {
        violations.push(
          `[ADR-0011] ${currentFile}: Added skipped/focused test (${added.trim().slice(0, 80)})`
        )
      }
    }
  }
  return violations
}

export function verifyCodeowners(root = ROOT) {
  const violations = []
  const coPath = join(root, '.github/CODEOWNERS')
  if (!existsSync(coPath)) {
    return ['[ADR-0011] Missing .github/CODEOWNERS']
  }
  const content = readFileSync(coPath, 'utf8')
  for (const required of REQUIRED_CODEOWNERS_PATHS) {
    if (!content.includes(required)) {
      violations.push(`[ADR-0011] .github/CODEOWNERS must protect ${required}`)
    }
  }
  return violations
}

export function verifyAllIntegrity(root = ROOT, opts = {}) {
  const violations = []
  violations.push(...verifyAgentsMdIntegrity(root))
  violations.push(...verifyCodeowners(root))

  // Derive protected tests from golden-paths.json + incident-regressions.json + core guardrails
  const gpDoc = JSON.parse(readFileSync(join(root, 'verification/golden-paths.json'), 'utf8'))
  const regDoc = JSON.parse(
    readFileSync(join(root, 'verification/incident-regressions.json'), 'utf8')
  )
  const protectedTestFiles = new Set([
    'clients/apps/web/test/adversarial-security.test.ts',
    'clients/apps/web/test/formal-conformance.test.ts',
    'clients/apps/web/test/perf-budgets.test.ts',
    'clients/apps/web/test/ci-gates.test.ts',
    'clients/apps/web/test/web-database-boundary.test.ts',
    'clients/apps/web/test/api-platform-boundary.test.ts',
    'clients/apps/web/test/vibe-guardrails.test.ts',
    'server/internal/product/conformance_test.go',
    'server/internal/product/conformance_integration_test.go',
    'server/internal/product/adversarial_security_test.go',
    'server/internal/product/concurrency_test.go',
    'server/internal/publishing/auth_test.go',
    'server/internal/temporalpublishing/conformance_test.go',
    'server/internal/temporalpublishing/concurrency_test.go',
    'server/platformmigrations/schema_conformance_test.go',
    'server/internal/httpapi/guardrails_test.go',
  ])
  for (const gp of gpDoc.goldenPaths ?? []) {
    for (const tier of ['unit', 'integration', 'contract', 'security']) {
      for (const f of gp.tests?.[tier] ?? []) {
        if (f.endsWith('.test.ts') || f.endsWith('_test.go')) protectedTestFiles.add(f)
      }
    }
  }
  for (const reg of regDoc.regressions ?? []) {
    for (const f of reg.regressionTests ?? []) {
      if (f.endsWith('.test.ts') || f.endsWith('_test.go')) protectedTestFiles.add(f)
    }
  }

  for (const rel of protectedTestFiles) {
    const full = join(root, rel)
    if (!existsSync(full)) {
      violations.push(`[ADR-0011] Protected verification test missing: ${rel}`)
      continue
    }
    violations.push(...scanTestSourceForWeakening(rel, readFileSync(full, 'utf8')))
  }

  // Scoped diff inspection against git base ref — fails closed on diff error
  if (opts.baseRef) {
    try {
      const diff = execFileSync(
        'git',
        [
          'diff',
          `${opts.baseRef}...HEAD`,
          '--',
          'clients/apps/web/app',
          'clients/apps/web/components',
          'clients/apps/web/lib',
          'clients/apps/web/test',
          'clients/apps/collab-server',
          'clients/packages',
          'verification',
          'server/internal',
          'server/platformmigrations',
          ':!server/internal/shotsapi/openapi.json',
          ':!verification/quality-dashboard.json',
          ':!verification/acceptance-proof.json',
          ':!verification/mutation/last-report.json',
        ],
        {
          cwd: root,
          encoding: 'utf8',
          maxBuffer: 32 * 1024 * 1024,
        }
      )
      violations.push(...scanDiffForIntegrityWeakening(diff))
    } catch (err) {
      violations.push(
        `[ADR-0011] Failed to compute git diff against --base ${opts.baseRef}: ${err instanceof Error ? err.message : String(err)}`
      )
    }
  }

  return {
    ok: violations.length === 0,
    checkedTests: protectedTestFiles.size,
    violations,
  }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const args = process.argv.slice(2)
  const baseIdx = args.indexOf('--base')
  let baseRef
  if (baseIdx !== -1) {
    baseRef = args[baseIdx + 1]
    if (!baseRef || baseRef.startsWith('-')) {
      console.error('[ADR-0011] --base requires a valid git ref')
      process.exit(1)
    }
  }
  const result = verifyAllIntegrity(ROOT, { baseRef })
  if (args.includes('--json')) {
    console.log(JSON.stringify(result, null, 2))
  } else {
    console.log(
      `Verification integrity: ${result.ok ? 'PASS' : 'FAIL'} (${result.checkedTests} protected test files checked, ${result.violations.length} violation(s))`
    )
    for (const v of result.violations) {
      console.error(`  - ${v}`)
    }
  }
  if (!result.ok) process.exit(1)
}
