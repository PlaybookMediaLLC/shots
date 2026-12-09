#!/usr/bin/env node
// Targeted Mutation Testing Engine for Shots critical business logic (ADR-0003, Section 10).
// Applies realistic defects (removed auth checks, reversed conditions, disabled validation,
// broken transitions, broken SSRF/HMAC/idempotency), runs the real test suites against each
// mutant, always restores original bytes in a finally block, computes exact mutation scores,
// and enforces verification/mutation/baseline.json.
import { execFileSync, spawnSync } from 'node:child_process'
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = dirname(dirname(dirname(fileURLToPath(import.meta.url))))

/**
 * Each mutant specifies an exact target file, a realistic fault injection (find -> replace),
 * and the exact real test command that MUST fail (kill the mutant).
 */
export const MUTANTS = [
  // ---- clients/apps/web/lib/auth/permissions.ts ----
  {
    id: 'MUT-AUTH-01',
    file: 'clients/apps/web/lib/auth/permissions.ts',
    category: 'removed-auth-check',
    description: 'Ignore permission-group deniedPermissions in accessAllows',
    find: 'return hasPermission(access.role, permission) && !access.deniedPermissions.includes(permission)',
    replace: 'return hasPermission(access.role, permission)',
    cmd: ['npx', 'tsx', '--test', 'test/auth-permissions.test.ts', 'test/adversarial-security.test.ts'],
    cwd: 'clients/apps/web',
  },
  {
    id: 'MUT-AUTH-02',
    file: 'clients/apps/web/lib/auth/permissions.ts',
    category: 'privilege-escalation',
    description: 'Normalize unknown role to admin instead of viewer',
    find: "    ? (role as OrganizationRole)\n    : 'viewer'",
    replace: "    ? (role as OrganizationRole)\n    : 'admin'",
    cmd: ['npx', 'tsx', '--test', 'test/auth-permissions.test.ts', 'test/adversarial-security.test.ts'],
    cwd: 'clients/apps/web',
  },
  {
    id: 'MUT-AUTH-03',
    file: 'clients/apps/web/lib/auth/permissions.ts',
    category: 'reversed-condition',
    description: 'Invert needsShotsTwoFactor check so password users bypass 2FA',
    find: "  return !providerIds?.length || providerIds.includes('credential')",
    replace: '  return false',
    cmd: ['npx', 'tsx', '--test', 'test/auth-permissions.test.ts'],
    cwd: 'clients/apps/web',
  },

  // ---- clients/apps/web/lib/tenant/campaign-status.ts ----
  {
    id: 'MUT-CMP-01',
    file: 'clients/apps/web/lib/tenant/campaign-status.ts',
    category: 'invalid-state-transition',
    description: 'Allow approving a DRAFT post directly without review',
    find: "  approve: { from: ['READY_FOR_REVIEW'], permission: 'release:approve', to: 'APPROVED' },",
    replace: "  approve: { from: ['DRAFT', 'READY_FOR_REVIEW'], permission: 'release:approve', to: 'APPROVED' },",
    cmd: ['npx', 'tsx', '--test', 'test/campaign-status.test.ts', 'test/formal-conformance.test.ts'],
    cwd: 'clients/apps/web',
  },
  {
    id: 'MUT-CMP-02',
    file: 'clients/apps/web/lib/tenant/campaign-status.ts',
    category: 'invalid-state-transition',
    description: 'Allow campaign DRAFT -> APPROVED without READY_FOR_REVIEW',
    find: "  DRAFT: { ARCHIVED: 'release:create', READY_FOR_REVIEW: 'release:create' },",
    replace: "  DRAFT: { APPROVED: 'release:approve', ARCHIVED: 'release:create', READY_FOR_REVIEW: 'release:create' },",
    cmd: ['npx', 'tsx', '--test', 'test/campaign-status.test.ts', 'test/formal-conformance.test.ts'],
    cwd: 'clients/apps/web',
  },

  // ---- clients/apps/web/lib/billing/signature.ts ----
  {
    id: 'MUT-BILL-01',
    file: 'clients/apps/web/lib/billing/signature.ts',
    category: 'disabled-validation',
    description: 'Bypass HMAC webhook signature verification (always return true)',
    find: 'return left.length === right.length && timingSafeEqual(left, right)',
    replace: 'return true',
    cmd: ['npx', 'tsx', '--test', 'test/billing-signature.test.ts', 'test/adversarial-security.test.ts'],
    cwd: 'clients/apps/web',
  },

  // ---- clients/apps/web/lib/tenant/object-key.ts ----
  {
    id: 'MUT-OBJ-01',
    file: 'clients/apps/web/lib/tenant/object-key.ts',
    category: 'broken-tenant-filter',
    description: 'Skip per-segment traversal validation in assertTenantObjectKey',
    find: "  for (const segment of remainder.split('/')) {\n    getSafeSegment(segment)\n  }",
    replace: '  void remainder',
    cmd: ['npx', 'tsx', '--test', 'test/tenant-object-key.test.ts', 'test/adversarial-security.test.ts'],
    cwd: 'clients/apps/web',
  },
  {
    id: 'MUT-OBJ-02',
    file: 'clients/apps/web/lib/tenant/object-key.ts',
    category: 'broken-tenant-filter',
    description: 'Disable organization prefix check in assertTenantObjectKey',
    find: '  if (!objectKey.startsWith(prefix)) {',
    replace: '  if (false && !objectKey.startsWith(prefix)) {',
    cmd: ['npx', 'tsx', '--test', 'test/tenant-object-key.test.ts', 'test/adversarial-security.test.ts'],
    cwd: 'clients/apps/web',
  },

  // ---- clients/apps/web/lib/audit/drain-schema.ts ----
  {
    id: 'MUT-SSRF-01',
    file: 'clients/apps/web/lib/audit/drain-schema.ts',
    category: 'disabled-validation',
    description: 'Disable SSRF private-address check in validateDrainEndpoint',
    find: '  if (isBlockedAddressOrHost(url.hostname)) {',
    replace: '  if (false && isBlockedAddressOrHost(url.hostname)) {',
    cmd: ['npx', 'tsx', '--test', 'test/adversarial-security.test.ts'],
    cwd: 'clients/apps/web',
  },

  // ---- clients/apps/web/lib/launch/safe-fetch.ts ----
  {
    id: 'MUT-SSRF-02',
    file: 'clients/apps/web/lib/launch/safe-fetch.ts',
    category: 'changed-operator',
    description: 'Allow AWS/GCP metadata 169.254.0.0/16 in isPublicAddress',
    find: '    if (a === 169 && b === 254) return false // link-local, cloud metadata',
    replace: '    if (a === 169 && b === 255) return false // mutated metadata check',
    cmd: ['npx', 'tsx', '--test', 'test/adversarial-security.test.ts'],
    cwd: 'clients/apps/web',
  },
  {
    id: 'MUT-SSRF-03',
    file: 'clients/apps/web/lib/launch/safe-fetch.ts',
    category: 'disabled-validation',
    description: 'Allow .internal hostnames in isReservedHostname',
    find: "    normalized.endsWith('.internal')",
    replace: '    false',
    cmd: ['npx', 'tsx', '--test', 'test/adversarial-security.test.ts'],
    cwd: 'clients/apps/web',
  },

  // ---- server/internal/workspaceplan/capacity.go ----
  {
    id: 'MUT-GO-PLAN-01',
    file: 'server/internal/workspaceplan/capacity.go',
    category: 'changed-operator',
    description: 'Ignore expired past_due GraceUntil boundary in workspaceplan.Resolve',
    find: '(status == "past_due" && row.GraceUntil != nil && row.GraceUntil.After(now))) &&',
    replace: '(status == "past_due" && row.GraceUntil != nil)) &&',
    cmd: ['go', 'test', '-count=1', './internal/workspaceplan'],
    cwd: 'server',
  },

  // ---- server/internal/temporalpublishing/automation.go ----
  {
    id: 'MUT-GO-PUB-01',
    file: 'server/internal/temporalpublishing/automation.go',
    category: 'broken-retry-behavior',
    description: 'Re-introduce MaximumAttempts: 2 on non-idempotent RunAutomation (REG-05)',
    find: 'RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1},',
    replace: 'RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 2},',
    cmd: ['go', 'test', '-count=1', '-run', 'TestConformanceRunAutomationSingleAttempt', './internal/temporalpublishing'],
    cwd: 'server',
  },

  // ---- server/internal/product/quota.go ----
  {
    id: 'MUT-GO-QUOTA-01',
    file: 'server/internal/product/quota.go',
    category: 'broken-idempotency',
    description: 'Remove sync.Once guard in singleUseRefund allowing double refund underflow (REG-09)',
    find: 'func singleUseRefund(fn func()) func() {\n\tvar once sync.Once\n\treturn func() {\n\t\tonce.Do(fn)\n\t}\n}',
    replace: 'func singleUseRefund(fn func()) func() {\n\tvar once sync.Once\n\t_ = &once\n\treturn func() {\n\t\tfn()\n\t}\n}',
    cmd: ['go', 'test', '-count=1', '-run', 'TestConcurrencySingleUseQuotaRefund', './internal/product'],
    cwd: 'server',
  },

  // ---- server/internal/publicnet/address.go ----
  {
    id: 'MUT-GO-SSRF-01',
    file: 'server/internal/publicnet/address.go',
    category: 'disabled-validation',
    description: 'Accept non-canonical numeric/octal IPv4 TLD in publicnet.IsPublicHost',
    find: '\treturn hasLetter',
    replace: '\treturn hasLetter || true',
    cmd: ['go', 'test', '-count=1', '-run', 'TestAdversarialAuditDrainSSRF', './internal/product'],
    cwd: 'server',
  },

  // ---- server/internal/publishing/auth.go ----
  {
    id: 'MUT-GO-AUTH-01',
    file: 'server/internal/publishing/auth.go',
    category: 'concurrency-race',
    description: 'Replace one-shot atomic Swap(nil) with non-consuming Load() in AuthorizationMemo',
    find: '\t\tif last := memo.support.Swap(nil); last != nil && last.client == r.client &&',
    replace: '\t\tif last := memo.support.Load(); last != nil && last.client == r.client &&',
    cmd: ['go', 'test', '-count=1', '-run', 'TestConcurrencyAuthorizationMemoSingleConsumer', './internal/publishing'],
    cwd: 'server',
  },
]

let activeWorktreeBase = null
let activeWorktreeDir = null
let activeWorktreeRepo = null
let signalHooksInstalled = false

function cleanupActiveWorktree() {
  const base = activeWorktreeBase
  const dir = activeWorktreeDir
  const repo = activeWorktreeRepo
  activeWorktreeBase = null
  activeWorktreeDir = null
  activeWorktreeRepo = null
  if (repo && dir) {
    try {
      execFileSync('git', ['worktree', 'remove', '--force', dir], {
        cwd: repo,
        stdio: 'ignore',
      })
    } catch {
      // Fallback to direct removal below.
    }
  }
  if (dir) {
    try {
      rmSync(dir, { recursive: true, force: true })
    } catch {
      // Best-effort emergency cleanup during signal handling.
    }
  }
  if (base) {
    try {
      rmSync(base, { recursive: true, force: true })
    } catch {
      // Best-effort emergency cleanup during signal handling.
    }
  }
}

function installSignalHooks() {
  if (signalHooksInstalled) return
  signalHooksInstalled = true
  for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
    process.on(sig, () => {
      cleanupActiveWorktree()
      process.exit(130)
    })
  }
}

const FALLBACK_SKIP_SEGMENTS = new Set([
  '.git',
  'node_modules',
  '.next',
  '.local',
  'target',
  'playwright-report',
  'test-results',
])

function createIsolatedMutationRoot(root, mutants) {
  const worktreeBase = mkdtempSync(join(tmpdir(), 'shots-mutation-wt-'))
  const worktreeDir = join(worktreeBase, 'repo')
  let usedGitWorktree = false

  activeWorktreeBase = worktreeBase
  activeWorktreeDir = worktreeDir

  try {
    try {
      execFileSync('git', ['worktree', 'add', '--detach', '--quiet', worktreeDir, 'HEAD'], {
        cwd: root,
        stdio: 'pipe',
      })
      usedGitWorktree = true
      activeWorktreeRepo = root
    } catch {
      cpSync(root, worktreeDir, {
        recursive: true,
        filter: (src) => {
          const parts = src.slice(root.length).split(/[\\/]/)
          return !parts.some((p) => FALLBACK_SKIP_SEGMENTS.has(p))
        },
      })
    }

    const nmSrc = join(root, 'clients/node_modules')
    const nmDst = join(worktreeDir, 'clients/node_modules')
    if (existsSync(nmSrc) && !existsSync(nmDst)) {
      mkdirSync(dirname(nmDst), { recursive: true })
      symlinkSync(nmSrc, nmDst, 'dir')
    }

    // Overlay any local uncommitted edits (including renames/deletes) so
    // mutation testing evaluates the exact current working tree safely.
    if (usedGitWorktree) {
      const statusOut = execFileSync('git', ['status', '--porcelain', '-z', '-uall'], {
        cwd: root,
        encoding: 'utf8',
      })
      const tokens = statusOut.split('\0')
      for (let i = 0; i < tokens.length; i++) {
        const entry = tokens[i]
        if (!entry || entry.length < 4) continue
        const xy = entry.slice(0, 2)
        const rel = entry.slice(3)
        let oldRel = null
        if (xy.includes('R') || xy.includes('C')) {
          oldRel = tokens[++i] ?? null
        }
        if (oldRel) {
          const oldDst = join(worktreeDir, oldRel)
          if (existsSync(oldDst)) rmSync(oldDst, { recursive: true, force: true })
        }
        if (!rel || rel.startsWith('.local/') || rel.includes('node_modules/')) continue
        const src = join(root, rel)
        const dst = join(worktreeDir, rel)
        if (existsSync(src)) {
          mkdirSync(dirname(dst), { recursive: true })
          cpSync(src, dst, { recursive: true })
        } else if (existsSync(dst)) {
          rmSync(dst, { recursive: true, force: true })
        }
      }
      for (const m of mutants) {
        const src = join(root, m.file)
        const dst = join(worktreeDir, m.file)
        if (existsSync(src)) {
          mkdirSync(dirname(dst), { recursive: true })
          cpSync(src, dst)
        }
      }
    }
  } catch (err) {
    cleanupActiveWorktree()
    throw err
  }

  return {
    worktreeDir,
    cleanup() {
      cleanupActiveWorktree()
    },
  }
}

function resolveCommand(root, cmd) {
  if (cmd[0] === 'npx' && cmd[1] === 'tsx') {
    return [join(root, 'clients/node_modules/.bin/tsx'), ...cmd.slice(2)]
  }
  return cmd
}

function isHarnessOrCompileError(res) {
  if (res.error || res.signal) return true
  const combined = `${res.stdout ?? ''}\n${res.stderr ?? ''}`
  if (/\[build failed\]|Cannot find module|ERR_MODULE_NOT_FOUND|SyntaxError:/i.test(combined)) {
    return true
  }
  return false
}

export function runMutationSuite(root = ROOT, opts = {}) {
  installSignalHooks()
  const baseline = JSON.parse(readFileSync(join(root, 'verification/mutation/baseline.json'), 'utf8'))
  const selected = opts.onlyTs
    ? MUTANTS.filter((m) => m.file.startsWith('clients/'))
    : opts.module
      ? MUTANTS.filter((m) => m.file === opts.module)
      : MUTANTS

  const results = []
  const byModule = new Map()
  const isolated = createIsolatedMutationRoot(root, selected)
  const execRoot = isolated.worktreeDir

  try {
    for (const mutant of selected) {
      const fullPath = join(execRoot, mutant.file)
      const originalBuf = readFileSync(fullPath)
      const original = originalBuf.toString('utf8')
      const firstIdx = original.indexOf(mutant.find)
      if (firstIdx === -1) {
        results.push({
          id: mutant.id,
          file: mutant.file,
          category: mutant.category,
          description: mutant.description,
          status: 'error',
          error: `Mutation anchor not found in ${mutant.file}`,
        })
        continue
      }
      if (original.lastIndexOf(mutant.find) !== firstIdx) {
        results.push({
          id: mutant.id,
          file: mutant.file,
          category: mutant.category,
          description: mutant.description,
          status: 'error',
          error: `Ambiguous mutation anchor (multiple matches) in ${mutant.file}`,
        })
        continue
      }

      const mutated = original.replace(mutant.find, () => mutant.replace)
      const resolvedCmd = resolveCommand(execRoot, mutant.cmd)
      const started = Date.now()
      let status = 'survived'
      let exitCode = 0
      let errorDetail
      try {
        writeFileSync(fullPath, mutated, 'utf8')
        const res = spawnSync(resolvedCmd[0], resolvedCmd.slice(1), {
          cwd: join(execRoot, mutant.cwd),
          encoding: 'utf8',
          timeout: 120_000,
          env: { ...process.env, GOMAXPROCS: '2' },
        })
        exitCode = res.status ?? -1
        if (isHarnessOrCompileError(res)) {
          status = 'error'
          errorDetail =
            res.error?.message ?? (res.signal ? `terminated by ${res.signal}` : 'compile/module error')
        } else if (exitCode !== 0) {
          status = 'killed'
        } else {
          status = 'survived'
        }
      } finally {
        writeFileSync(fullPath, originalBuf)
      }

      const durationMs = Date.now() - started
      const entry = {
        id: mutant.id,
        file: mutant.file,
        category: mutant.category,
        description: mutant.description,
        status,
        exitCode,
        durationMs,
        ...(errorDetail ? { error: errorDetail } : {}),
      }
      results.push(entry)
      if (!byModule.has(mutant.file)) byModule.set(mutant.file, { killed: 0, total: 0 })
      const agg = byModule.get(mutant.file)
      agg.total++
      if (status === 'killed') agg.killed++
    }
  } finally {
    isolated.cleanup()
  }

  const total = results.length
  const killed = results.filter((r) => r.status === 'killed').length
  const survived = results.filter((r) => r.status === 'survived')
  const errored = results.filter((r) => r.status === 'error')
  const overallScore = total > 0 ? killed / total : 0

  const baselineViolations = []
  if (overallScore < baseline.minimumOverallScore) {
    baselineViolations.push(
      `Overall mutation score ${(overallScore * 100).toFixed(1)}% < baseline ${(baseline.minimumOverallScore * 100).toFixed(1)}%`
    )
  }
  const moduleScores = {}
  for (const [mod, agg] of byModule.entries()) {
    const score = agg.total > 0 ? agg.killed / agg.total : 0
    moduleScores[mod] = { killed: agg.killed, total: agg.total, score }
    const min = baseline.modules[mod]?.minimumScore
    if (typeof min === 'number' && score < min) {
      baselineViolations.push(
        `${mod} mutation score ${(score * 100).toFixed(1)}% < baseline ${(min * 100).toFixed(1)}%`
      )
    }
  }
  if (!opts.onlyTs && !opts.module) {
    for (const mod of Object.keys(baseline.modules ?? {})) {
      if (!byModule.has(mod) || byModule.get(mod).total === 0) {
        baselineViolations.push(`Baseline module ${mod} had 0 executed mutants`)
      }
    }
  }

  const report = {
    ok: errored.length === 0 && baselineViolations.length === 0,
    timestamp: new Date().toISOString(),
    total,
    killed,
    survivedCount: survived.length,
    erroredCount: errored.length,
    overallScore,
    moduleScores,
    baselineViolations,
    results,
  }

  if (opts.writeReport !== false) {
    writeFileSync(
      join(root, 'verification/mutation/last-report.json'),
      JSON.stringify(report, null, 2) + '\n',
      'utf8'
    )
  }
  return report
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const args = process.argv.slice(2)
  const onlyTs = args.includes('--ts-only')
  const modIdx = args.indexOf('--module')
  const module = modIdx !== -1 ? args[modIdx + 1] : undefined
  const report = runMutationSuite(ROOT, { onlyTs, module })
  if (args.includes('--json')) {
    console.log(JSON.stringify(report, null, 2))
  } else {
    console.log(
      `Mutation testing: ${report.ok ? 'PASS' : 'FAIL'} — ${report.killed}/${report.total} killed (${(report.overallScore * 100).toFixed(1)}%, survived=${report.survivedCount}, errors=${report.erroredCount})`
    )
    for (const r of report.results) {
      console.log(`  [${r.status.toUpperCase()}] ${r.id} (${r.file}): ${r.description} (${r.durationMs ?? 0}ms)`)
    }
    for (const v of report.baselineViolations) {
      console.error(`  BASELINE VIOLATION: ${v}`)
    }
  }
  if (!report.ok) process.exit(1)
}
