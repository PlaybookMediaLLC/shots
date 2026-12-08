#!/usr/bin/env node
// Change-impact analysis engine mapping modified files (direct + transitive) to
// affected golden paths, business invariants, formal specifications, and tiered
// verification requirements (Tiers 0-5). Fails closed when impact is uncertain.
import { execFileSync, spawnSync } from 'node:child_process'
import { existsSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { buildDependencyGraph, transitiveDependents } from './dependency-graph.mjs'

const ROOT = dirname(dirname(fileURLToPath(import.meta.url)))

/** Files whose modification impacts shared/critical verification or build infrastructure -> Tier 3 fail-closed. */
export const SHARED_INFRA_PATTERNS = [
  /^\.github\/workflows\//,
  /^\.github\/CODEOWNERS$/,
  /^\.github\/rulesets\//,
  /^verification\//,
  /^dev\//,
  /^Makefile$/,
  /^clients\/package\.json$/,
  /^clients\/package-lock\.json$/,
  /^clients\/eslint\.config\.mjs$/,
  /^clients\/apps\/web\/package\.json$/,
  /^clients\/apps\/web\/next\.config\.ts$/,
  /^clients\/apps\/web\/middleware\.ts$/,
  /^clients\/apps\/web\/proxy\.ts$/,
  /^clients\/packages\//,
  /^server\/go\.(mod|sum)$/,
  /^server\/Makefile$/,
  /^server\/ent\/schema\//,
  /^server\/platformmigrations\//,
  /^server\/internal\/social\/migrations\//,
]

/** Prose-only docs that do not touch AGENTS.md or executable verification -> Tier 0 fast path. */
export const PROSE_DOCS_PATTERNS = [/^docs\//, /\.md$/]

function isProseOnly(files) {
  return (
    files.length > 0 &&
    files.every(
      (f) =>
        f !== 'AGENTS.md' &&
        !f.startsWith('docs/adr/') &&
        PROSE_DOCS_PATTERNS.some((re) => re.test(f))
    )
  )
}

/**
 * Analyze impact of a list of changed repository-relative file paths.
 *
 * @param {string[] | null | undefined} changedFiles - null/undefined means diff unknown -> fail closed to Tier 3.
 * @param {{ root?: string, event?: string }} [options]
 */
export function analyzeImpact(changedFiles, options = {}) {
  const root = options.root ?? ROOT
  const gpDoc = JSON.parse(readFileSync(join(root, 'verification/golden-paths.json'), 'utf8'))
  const specDoc = JSON.parse(readFileSync(join(root, 'verification/spec-map.json'), 'utf8'))
  const allGoldenPathIds = gpDoc.goldenPaths.map((gp) => gp.id)

  // Fail closed if diff could not be determined
  if (!changedFiles) {
    return {
      tier: 3,
      reason: 'Changed file list unavailable; failing closed to full regression verification (Tier 3).',
      failClosed: true,
      changedFiles: [],
      transitiveFilesCount: 0,
      affectedGoldenPaths: allGoldenPathIds,
      affectedInvariants: [...new Set(gpDoc.goldenPaths.flatMap((gp) => gp.invariants))],
      affectedSpecs: specDoc.specifications.map((s) => s.id),
      requiredChecks: {
        registryValidation: true,
        architecturalEnforcement: true,
        integrityCheck: true,
        formalVerification: true,
        clientUnit: true,
        goChecks: true,
        openapiContract: true,
        e2eTier: 'full',
        mutationSuite: true,
      },
    }
  }

  const normalized = changedFiles.map((f) => f.trim().replace(/\\/g, '/')).filter(Boolean)
  if (normalized.length === 0) {
    return {
      tier: 0,
      reason: 'No changed files detected.',
      failClosed: false,
      changedFiles: [],
      transitiveFilesCount: 0,
      affectedGoldenPaths: [],
      affectedInvariants: [],
      affectedSpecs: [],
      requiredChecks: {
        registryValidation: true,
        architecturalEnforcement: true,
        integrityCheck: true,
        formalVerification: false,
        clientUnit: false,
        goChecks: false,
        openapiContract: false,
        e2eTier: 'none',
        mutationSuite: false,
      },
    }
  }

  if (options.event === 'release_candidate') {
    return {
      tier: 4,
      reason: 'Release candidate requires full release verification (Tier 4).',
      failClosed: false,
      changedFiles: normalized,
      transitiveFilesCount: normalized.length,
      affectedGoldenPaths: allGoldenPathIds,
      affectedInvariants: [...new Set(gpDoc.goldenPaths.flatMap((gp) => gp.invariants))],
      affectedSpecs: specDoc.specifications.map((s) => s.id),
      requiredChecks: {
        registryValidation: true,
        architecturalEnforcement: true,
        integrityCheck: true,
        formalVerification: true,
        clientUnit: true,
        goChecks: true,
        openapiContract: true,
        e2eTier: 'full',
        mutationSuite: true,
      },
    }
  }

  if (isProseOnly(normalized)) {
    return {
      tier: 0,
      reason: 'Unrelated documentation change only; skipping expensive verification while retaining Tier 0 checks.',
      failClosed: false,
      changedFiles: normalized,
      transitiveFilesCount: normalized.length,
      affectedGoldenPaths: [],
      affectedInvariants: [],
      affectedSpecs: [],
      requiredChecks: {
        registryValidation: true,
        architecturalEnforcement: false,
        integrityCheck: true,
        formalVerification: false,
        clientUnit: false,
        goChecks: false,
        openapiContract: false,
        e2eTier: 'none',
        mutationSuite: false,
      },
    }
  }

  const hitsSharedInfra = normalized.some((f) => SHARED_INFRA_PATTERNS.some((re) => re.test(f)))
  if (hitsSharedInfra) {
    const allUnitTests = [
      ...new Set(gpDoc.goldenPaths.flatMap((gp) => gp.tests?.unit ?? [])),
    ].sort()
    const allE2eSpecs = [
      ...new Set(gpDoc.goldenPaths.flatMap((gp) => gp.tests?.e2e ?? [])),
    ].sort()
    return {
      tier: 3,
      reason: 'Change touches shared build, schema, CI, or verification infrastructure; escalating to Tier 3 full regression.',
      failClosed: true,
      changedFiles: normalized,
      transitiveFilesCount: normalized.length,
      affectedGoldenPaths: allGoldenPathIds,
      affectedInvariants: [...new Set(gpDoc.goldenPaths.flatMap((gp) => gp.invariants))],
      affectedSpecs: specDoc.specifications.map((s) => s.id),
      selectedUnitTests: allUnitTests,
      selectedE2eSpecs: allE2eSpecs,
      requiredChecks: {
        registryValidation: true,
        architecturalEnforcement: true,
        integrityCheck: true,
        formalVerification: true,
        clientUnit: true,
        goChecks: true,
        openapiContract: true,
        e2eTier: 'full',
        mutationSuite: true,
      },
    }
  }

  const graph = buildDependencyGraph(root)
  const impacted = transitiveDependents(normalized, graph.reverse)
  const affectedGoldenPaths = []
  const affectedInvariants = new Set()
  const affectedSpecs = new Set()
  const selectedUnitTests = new Set()
  const selectedE2eSpecs = new Set()

  for (const gp of gpDoc.goldenPaths) {
    const gpFiles = new Set([
      ...(gp.entryPoints ?? []),
      ...(gp.canonicalImplementation ?? []),
      ...(gp.protectedFiles ?? []),
      ...(gp.transitiveDependencies ?? []),
      ...(gp.databaseModels ?? []),
    ])
    const isHit = [...impacted].some((f) => gpFiles.has(f))
    if (isHit) {
      affectedGoldenPaths.push(gp.id)
      for (const inv of gp.invariants ?? []) affectedInvariants.add(inv)
      for (const u of gp.tests?.unit ?? []) selectedUnitTests.add(u)
      for (const e of gp.tests?.e2e ?? []) selectedE2eSpecs.add(e)
    }
  }

  for (const spec of specDoc.specifications) {
    if ((spec.implementationFiles ?? []).some((f) => impacted.has(f))) {
      affectedSpecs.add(spec.id)
    }
  }

  const touchesAgentsOrAdr = normalized.some((f) => f === 'AGENTS.md' || f.startsWith('docs/adr/'))
  const touchesGo = [...impacted].some((f) => f.startsWith('server/'))
  const touchesClient = [...impacted].some((f) => f.startsWith('clients/'))
  const touchesOpenApi = [...impacted].some(
    (f) =>
      f.includes('lib/api/contracts/') ||
      f.includes('lib/tenant/schemas.ts') ||
      f.includes('openapi') ||
      f.includes('shotsapi')
  )

  // Tier 2 if any golden path is directly or transitively impacted; Tier 1 for localized non-GP code; Tier 0 for AGENTS/ADR-only.
  let tier = 1
  let reason = 'Localized code change outside registered golden paths (Tier 1).'
  if (affectedGoldenPaths.length > 0) {
    tier = 2
    reason = `Impacts ${affectedGoldenPaths.length} golden path(s) (${affectedGoldenPaths.join(', ')}) directly or transitively (Tier 2).`
  } else if (touchesAgentsOrAdr && !touchesGo && !touchesClient) {
    tier = 0
    reason = 'Governance documentation (AGENTS.md / ADR) changed; running Tier 0 integrity & registry checks.'
  }

  return {
    tier,
    reason,
    failClosed: false,
    changedFiles: normalized,
    transitiveFilesCount: impacted.size,
    affectedGoldenPaths,
    affectedInvariants: [...affectedInvariants].sort(),
    affectedSpecs: [...affectedSpecs].sort(),
    selectedUnitTests: [...selectedUnitTests].sort(),
    selectedE2eSpecs: [...selectedE2eSpecs].sort(),
    requiredChecks: {
      registryValidation: true,
      architecturalEnforcement: true,
      integrityCheck: true,
      formalVerification: affectedSpecs.size > 0 || tier >= 2,
      clientUnit: touchesClient || tier >= 2,
      goChecks: touchesGo,
      openapiContract: touchesOpenApi,
      e2eTier: tier >= 3 ? 'full' : tier === 2 ? 'targeted' : 'smoke',
      mutationSuite: tier >= 3,
    },
  }
}

function readChangedFilesFromGit(baseRef) {
  try {
    const out = execFileSync('git', ['diff', '--name-only', `${baseRef}...HEAD`], {
      cwd: ROOT,
      encoding: 'utf8',
    })
    return out
      .split('\n')
      .map((s) => s.trim())
      .filter(Boolean)
  } catch {
    return null
  }
}

function readWorkingTreeChangedFiles(root) {
  try {
    const raw = execFileSync('git', ['status', '--porcelain', '-z', '-uall'], {
      cwd: root,
      encoding: 'utf8',
    })
    if (!raw) return []
    const tokens = raw.split('\0')
    const files = []
    for (let i = 0; i < tokens.length; i++) {
      const entry = tokens[i]
      if (!entry || entry.length < 4) continue
      const xy = entry.slice(0, 2)
      const path = entry.slice(3)
      if (xy.includes('R') || xy.includes('C')) {
        // In porcelain -z, rename/copy records emit new path then NUL then old path.
        i += 1
      }
      if (path) files.push(path)
    }
    return files
  } catch {
    return null
  }
}

/**
 * Executes the targeted TS unit tests and impacted Go packages identified by analyzeImpact.
 *
 * @param {ReturnType<typeof analyzeImpact>} impact
 * @param {string} [root]
 */
export function runAffectedChecks(impact, root = ROOT) {
  const executed = []
  const failures = []

  const run = (label, cmd, args, cwd) => {
    executed.push({ label, cmd: [cmd, ...args].join(' '), cwd })
    const res = spawnSync(cmd, args, { cwd, stdio: 'inherit' })
    if ((res.status ?? 1) !== 0) {
      failures.push(`${label} failed (exit ${res.status ?? -1})`)
    }
  }

  // Always run fast Tier 0 static verification
  run('registry', process.execPath, ['verification/validate-registry.mjs'], root)
  run('architecture', process.execPath, ['verification/enforce-architecture.mjs'], root)
  run('instructions', process.execPath, ['verification/verify-agent-instructions.mjs'], root)
  run('policies', 'python3', ['verification/smt/verify-policies.py'], root)

  if (impact.requiredChecks?.formalVerification) {
    run('formal', process.execPath, ['verification/formal/model-checker.mjs'], root)
  }

  const tsTestSet = new Set()
  for (const f of [...(impact.selectedUnitTests ?? []), ...(impact.changedFiles ?? [])]) {
    if (
      f.startsWith('clients/apps/web/test/') &&
      f.endsWith('.test.ts') &&
      existsSync(join(root, f))
    ) {
      tsTestSet.add(f.slice('clients/apps/web/'.length))
    }
  }
  const tsTests = [...tsTestSet].sort()
  if (tsTests.length > 0) {
    const tsxBin = join(root, 'clients/node_modules/.bin/tsx')
    run('ts-affected', tsxBin, ['--test', ...tsTests], join(root, 'clients/apps/web'))
  }

  const goPkgs = new Set()
  for (const f of [...(impact.changedFiles ?? []), ...(impact.selectedUnitTests ?? [])]) {
    if (f.startsWith('server/') && f.endsWith('.go') && existsSync(join(root, f))) {
      const relDir = dirname(f.slice('server/'.length))
      if (relDir && relDir !== '.' && existsSync(join(root, 'server', relDir))) {
        goPkgs.add(`./${relDir}`)
      }
    }
  }
  if (goPkgs.size > 0) {
    run('go-affected', 'go', ['test', '-count=1', ...[...goPkgs].sort()], join(root, 'server'))
  }

  return { ok: failures.length === 0, executed, failures }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const args = process.argv.slice(2)
  const filesIdx = args.indexOf('--files')
  const baseIdx = args.indexOf('--base')
  const runFlag = args.includes('--run')
  let changed = null
  if (filesIdx !== -1) {
    changed = args[filesIdx + 1]?.split(',').filter(Boolean) ?? []
  } else if (baseIdx !== -1) {
    changed = readChangedFilesFromGit(args[baseIdx + 1])
  } else {
    changed = readWorkingTreeChangedFiles(ROOT)
    if (runFlag && Array.isArray(changed) && changed.length === 0) {
      changed = readChangedFilesFromGit('origin/develop') ?? changed
    }
  }
  const result = analyzeImpact(changed)
  console.log(JSON.stringify(result, null, 2))
  if (runFlag) {
    const execResult = runAffectedChecks(result, ROOT)
    if (!execResult.ok) {
      for (const f of execResult.failures) console.error(`AFFECTED CHECK FAILED: ${f}`)
      process.exit(1)
    }
  }
}
