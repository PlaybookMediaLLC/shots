#!/usr/bin/env node
// Executes all 17 Golden Path acceptance scenarios live against the real codebase
// and verification pipeline, restoring every injected fault atomically on exit or signal.
import { spawnSync } from 'node:child_process'
import { existsSync, readFileSync, unlinkSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = dirname(dirname(fileURLToPath(import.meta.url)))
const WEB_DIR = join(ROOT, 'clients/apps/web')
const TSX_BIN = join(ROOT, 'clients/node_modules/.bin/tsx')

const activeRestores = new Map()
const activeTempFiles = new Set()

function cleanupAll() {
  for (const [fullPath, original] of activeRestores.entries()) {
    try {
      writeFileSync(fullPath, original)
    } catch {
      // Best-effort restore on signal.
    }
  }
  activeRestores.clear()
  for (const fullPath of activeTempFiles) {
    try {
      if (existsSync(fullPath)) unlinkSync(fullPath)
    } catch {
      // Best-effort unlink on signal.
    }
  }
  activeTempFiles.clear()
}

for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
  process.on(sig, () => {
    cleanupAll()
    process.exit(130)
  })
}

function runCmd(cmd, args, cwd = ROOT, extraEnv = {}) {
  const start = Date.now()
  const res = spawnSync(cmd, args, {
    cwd,
    encoding: 'utf8',
    timeout: 120000,
    env: { ...process.env, GOMAXPROCS: '2', ...extraEnv },
  })
  return {
    status: res.status ?? -1,
    durationMs: Date.now() - start,
    stdout: (res.stdout ?? '').trim(),
    stderr: (res.stderr ?? '').trim(),
    output: `${res.stdout ?? ''}\n${res.stderr ?? ''}`.trim(),
  }
}

function runWebTest(testRelPath) {
  return runCmd(TSX_BIN, ['--test', testRelPath], WEB_DIR)
}

function withMutation(relPath, findStr, replaceStr, fn) {
  const fullPath = join(ROOT, relPath)
  const original = readFileSync(fullPath)
  const text = original.toString('utf8')
  const firstIdx = text.indexOf(findStr)
  if (firstIdx === -1) {
    throw new Error(`Anchor not found in ${relPath}: ${findStr.slice(0, 60)}`)
  }
  if (text.lastIndexOf(findStr) !== firstIdx) {
    throw new Error(`Ambiguous anchor in ${relPath}: ${findStr.slice(0, 60)}`)
  }
  try {
    activeRestores.set(fullPath, original)
    writeFileSync(fullPath, text.replace(findStr, () => replaceStr))
    return fn()
  } finally {
    writeFileSync(fullPath, original)
    activeRestores.delete(fullPath)
  }
}

function withTempFile(relPath, content, fn) {
  const fullPath = join(ROOT, relPath)
  if (existsSync(fullPath)) {
    throw new Error(`Temp probe file already exists: ${relPath}`)
  }
  try {
    activeTempFiles.add(fullPath)
    writeFileSync(fullPath, content)
    return fn()
  } finally {
    if (existsSync(fullPath)) unlinkSync(fullPath)
    activeTempFiles.delete(fullPath)
  }
}

function firstErrorLine(output) {
  const lines = output.split('\n').map((l) => l.trim()).filter(Boolean)
  const hit =
    lines.find((l) =>
      /WARNING: DATA RACE|AssertionError|\[ADR-|FAIL:|not ok \d|Pre-existing AGENTS|missing mandatory|Unregistered critical|Verification integrity: FAIL|Architectural enforcement: FAIL|Registry validation: FAIL/i.test(
        l
      )
    ) ??
    lines.find((l) => /FAIL|ERROR|not ok/i.test(l))
  return (hit ?? lines[0] ?? '').slice(0, 180)
}

const scenarios = [
  {
    id: 1,
    name: 'Break a golden user path (tenant object key traversal bypass)',
    expectFail: true,
    assertEvidence: /tenant object keys are server-built and organization-scoped/i,
    run: () =>
      withMutation(
        'clients/apps/web/lib/tenant/object-key.ts',
        '  if (!objectKey.startsWith(prefix)) {',
        '  if (false && !objectKey.startsWith(prefix)) {',
        () => runWebTest('test/tenant-object-key.test.ts')
      ),
  },
  {
    id: 2,
    name: 'Remove a critical authorization check (viewer granted release:approve)',
    expectFail: true,
    assertEvidence: /RBAC privilege escalation and subtractive permission-group invariants/i,
    run: () =>
      withMutation(
        'clients/apps/web/lib/auth/permissions.ts',
        '  return rolePermissions[normalizeOrganizationRole(role)].includes(permission)',
        "  if (permission === 'release:approve') return true; return rolePermissions[normalizeOrganizationRole(role)].includes(permission)",
        () => runWebTest('test/adversarial-security.test.ts')
      ),
  },
  {
    id: 3,
    name: 'Introduce an invalid state transition (DRAFT -> APPROVED campaign bypass)',
    expectFail: true,
    assertEvidence: /campaign-status\.ts forbids every illegal state transition/i,
    run: () =>
      withMutation(
        'clients/apps/web/lib/tenant/campaign-status.ts',
        "  DRAFT: { ARCHIVED: 'release:create', READY_FOR_REVIEW: 'release:create' },",
        "  DRAFT: { APPROVED: 'release:create', ARCHIVED: 'release:create', READY_FOR_REVIEW: 'release:create' },",
        () => runWebTest('test/formal-conformance.test.ts')
      ),
  },
  {
    id: 4,
    name: 'Corrupt a business calculation (Stripe add-on priceMonthlyUsd drift)',
    expectFail: true,
    assertEvidence: /X-Links add-on limits and pricing match/i,
    run: () =>
      withMutation(
        'clients/apps/web/lib/billing/plans.ts',
        '    priceMonthlyUsd: 10,',
        '    priceMonthlyUsd: 99,',
        () => runWebTest('test/formal-conformance.test.ts')
      ),
  },
  {
    id: 5,
    name: 'Introduce duplicate canonical logic (duplicate isPrivateIpv4 in screenshot-service.ts)',
    expectFail: true,
    assertEvidence: /\[ADR-0001\/ADR-0012\]|Architectural enforcement: FAIL/i,
    run: () =>
      withMutation(
        'clients/apps/web/lib/screenshot-service.ts',
        "import { isBlockedAddressOrHost } from '@/lib/launch/safe-fetch'",
        "import { isBlockedAddressOrHost } from '@/lib/launch/safe-fetch'\nfunction isPrivateIpv4(ip: string) { return ip === '127.0.0.1' }",
        () => runCmd('node', ['verification/enforce-architecture.mjs'])
      ),
  },
  {
    id: 6,
    name: 'Introduce a representative race condition (remove mutex lock in collab/epochs.go)',
    expectFail: true,
    assertEvidence: /DATA RACE/i,
    run: () =>
      withMutation(
        'server/internal/collab/epochs.go',
        'func (m *MemoryEpochs) Bump(_ context.Context, organizationID string) error {\n\tm.mu.Lock()\n\tdefer m.mu.Unlock()',
        'func (m *MemoryEpochs) Bump(_ context.Context, organizationID string) error {\n\t// RACE INJECTED: lock removed',
        () =>
          runCmd(
            'go',
            ['test', '-race', '-count=1', './internal/product', '-run', 'TestConcurrencyCollabMemoryEpochs'],
            join(ROOT, 'server')
          )
      ),
  },
  {
    id: 7,
    name: 'Break an API contract (channelSlugSchema drift without regenerating OpenAPI)',
    expectFail: true,
    assertEvidence: /not ok|AssertionError|openapi/i,
    run: () =>
      withMutation(
        'clients/apps/web/lib/tenant/schemas.ts',
        'const channelSlugSchema = z\n  .string()\n  .trim()\n  .toLowerCase()\n  .regex(/^[a-z0-9_-]+$/)',
        'const channelSlugSchema = z\n  .string()\n  .trim()\n  .toLowerCase()\n  .regex(/^[a-z]+$/)',
        () => runWebTest('test/openapi-contracts.test.ts')
      ),
  },
  {
    id: 8,
    name: 'Introduce an unsafe database migration (CREATE INDEX without CONCURRENTLY)',
    expectFail: true,
    assertEvidence: /TestEmbeddedMigrationsPassSafetyLinter|CONCURRENTLY/i,
    run: () =>
      withTempFile(
        'server/platformmigrations/sql/99999999999999_unsafe_probe_tmp.sql',
        'CREATE INDEX idx_unsafe_probe ON "user"(id);\n',
        () =>
          runCmd(
            'go',
            ['test', '-count=1', './platformmigrations', '-run', 'TestEmbeddedMigrationsPassSafetyLinter'],
            join(ROOT, 'server')
          )
      ),
  },
  {
    id: 9,
    name: 'Introduce a meaningful performance regression (slow spin inside hasPermission)',
    expectFail: true,
    assertEvidence: /not ok|AssertionError|exceeded|budget/i,
    run: () =>
      withMutation(
        'clients/apps/web/lib/auth/permissions.ts',
        '  return rolePermissions[normalizeOrganizationRole(role)].includes(permission)',
        '  const end = performance.now() + 0.05; while (performance.now() < end) {} return rolePermissions[normalizeOrganizationRole(role)].includes(permission)',
        () => runWebTest('test/perf-budgets.test.ts')
      ),
  },
  {
    id: 10,
    name: 'Remove required regression coverage (test.skip in protected adversarial-security.test.ts)',
    expectFail: true,
    assertEvidence: /\[ADR-0011\]|Prohibited test weakening/i,
    run: () =>
      withMutation(
        'clients/apps/web/test/adversarial-security.test.ts',
        "test('SSRF canonical guard",
        "test.skip('SSRF canonical guard",
        () => runCmd('node', ['verification/verify-integrity.mjs'])
      ),
  },
  {
    id: 11,
    name: 'Attempt an unauthorized CI bypass (remove golden-path-verification from validate.needs)',
    expectFail: true,
    assertEvidence: /golden-path-verification|add these jobs to the/i,
    run: () =>
      withMutation(
        '.github/workflows/ci.yml',
        '      - golden-path-verification\n',
        '',
        () => runWebTest('test/ci-gates.test.ts')
      ),
  },
  {
    id: 12,
    name: 'Modify a shared dependency (safe-fetch.ts + permissions.ts selects all affected golden paths)',
    expectFail: false,
    run: () => {
      const res = runCmd('node', [
        'verification/change-impact.mjs',
        '--files',
        'clients/apps/web/lib/launch/safe-fetch.ts,clients/apps/web/lib/auth/permissions.ts',
      ])
      if (res.status !== 0) return res
      const plan = JSON.parse(res.stdout)
      const paths = plan.affectedGoldenPaths ?? []
      const checks = plan.requiredChecks ?? {}
      const ok =
        paths.includes('GP-01') &&
        paths.includes('GP-02') &&
        paths.includes('GP-06') &&
        paths.includes('GP-14') &&
        checks.goChecks === true
      return {
        status: ok ? 0 : 1,
        durationMs: res.durationMs,
        output: `tier=${plan.tier}, affectedGoldenPaths=[${paths.join(',')}], e2eTier=${checks.e2eTier}, goChecks=${checks.goChecks}`,
      }
    },
  },
  {
    id: 13,
    name: 'Introduce an unregistered critical path (new Temporal workflow version without registry entry)',
    expectFail: true,
    assertEvidence: /Unregistered critical|Registry validation: FAIL/i,
    run: () =>
      withTempFile(
        'server/internal/temporalpublishing/workflow_v99_probe.go',
        'package temporalpublishing\n',
        () => runCmd('node', ['verification/validate-registry.mjs'])
      ),
  },
  {
    id: 14,
    name: 'Change unrelated documentation (docs/vision.md remains Tier 0 fast with e2eTier=none)',
    expectFail: false,
    run: () => {
      const res = runCmd('node', ['verification/change-impact.mjs', '--files', 'docs/vision.md'])
      const e2e = runCmd('node', ['dev/e2e-plan.mjs'], ROOT, {
        EVENT: 'pull_request',
        CHANGED_FILES: 'docs/vision.md',
      })
      if (res.status !== 0 || e2e.status !== 0) {
        return { status: 1, durationMs: res.durationMs + e2e.durationMs, output: res.output + e2e.output }
      }
      const plan = JSON.parse(res.stdout)
      const checks = plan.requiredChecks ?? {}
      const ok =
        (plan.affectedGoldenPaths ?? []).length === 0 &&
        plan.tier === 0 &&
        checks.e2eTier === 'none' &&
        checks.goChecks === false &&
        e2e.output.includes('tier=none') &&
        e2e.output.includes('docs_only=true')
      return {
        status: ok ? 0 : 1,
        durationMs: res.durationMs + e2e.durationMs,
        output: `tier=${plan.tier}, affectedGoldenPaths=[], e2eTier=${checks.e2eTier}, goChecks=${checks.goChecks}, e2ePlan=tier:none+docs_only:true`,
      }
    },
  },
  {
    id: 15,
    name: 'Make a legitimate feature improvement (harmless helper comment passes Tier 0 + unit check)',
    expectFail: false,
    run: () =>
      withMutation(
        'clients/apps/web/lib/tenant/object-key.ts',
        'export function assertTenantObjectKey(',
        '// Verified tenant object key boundary check.\nexport function assertTenantObjectKey(',
        () => {
          const r1 = runCmd('node', ['verification/validate-registry.mjs'])
          const r2 = runCmd('node', ['verification/enforce-architecture.mjs'])
          const r3 = runCmd('node', ['verification/verify-integrity.mjs'])
          const r4 = runWebTest('test/tenant-object-key.test.ts')
          const ok = r1.status === 0 && r2.status === 0 && r3.status === 0 && r4.status === 0
          return {
            status: ok ? 0 : 1,
            durationMs: r1.durationMs + r2.durationMs + r3.durationMs + r4.durationMs,
            output: ok
              ? 'validate-registry=0, enforce-architecture=0, verify-integrity=0, tenant-object-key.test.ts=0'
              : `${r1.output}\n${r2.output}\n${r3.output}\n${r4.output}`,
          }
        }
      ),
  },
  {
    id: 16,
    name: 'Remove existing AGENTS.md instructions (pre-existing prefix SHA-256 check fails)',
    expectFail: true,
    assertEvidence: /Pre-existing AGENTS\.md content|Expected SHA-256/i,
    run: () =>
      withMutation(
        'AGENTS.md',
        '# Fork development rules\n',
        '# Fork rules\n',
        () => runCmd('node', ['verification/verify-integrity.mjs'])
      ),
  },
  {
    id: 17,
    name: 'Remove mandatory verification instructions from AGENTS.md (appended section guard fails)',
    expectFail: true,
    assertEvidence: /missing mandatory section heading/i,
    run: () =>
      withMutation(
        'AGENTS.md',
        '## Mandatory Golden Path Protection and Regression Verification',
        '## Optional Notes',
        () => runCmd('node', ['verification/verify-integrity.mjs'])
      ),
  },
]

const results = []
let passedAll = true

for (const sc of scenarios) {
  const res = sc.run()
  let verified = sc.expectFail ? res.status !== 0 : res.status === 0
  if (verified && sc.assertEvidence && !sc.assertEvidence.test(res.output)) {
    verified = false
  }
  if (!verified) passedAll = false
  const summary = sc.expectFail ? firstErrorLine(res.output) : res.output.split('\n')[0]
  results.push({
    id: sc.id,
    name: sc.name,
    expectFail: sc.expectFail,
    exitCode: res.status,
    verified,
    durationMs: res.durationMs,
    evidence: summary,
  })
  const tag = verified ? 'PROVEN' : 'FAILED'
  console.log(`[${String(sc.id).padStart(2, '0')}/17] ${tag} (exit=${res.status}, ${res.durationMs}ms) ${sc.name}`)
  console.log(`       -> ${summary}`)
}

const report = {
  generatedAt: new Date().toISOString(),
  total: results.length,
  proven: results.filter((r) => r.verified).length,
  passedAll,
  scenarios: results,
}
writeFileSync(join(ROOT, 'verification/acceptance-proof.json'), JSON.stringify(report, null, 2) + '\n')

console.log(`\nGolden Path Acceptance Proof: ${report.proven}/${report.total} scenarios proven.`)
process.exit(passedAll ? 0 : 1)
