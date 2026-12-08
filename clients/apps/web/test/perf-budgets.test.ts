import assert from 'node:assert/strict'
import { performance } from 'node:perf_hooks'
import test from 'node:test'
import { accessAllows, organizationRoles, permissions } from '@/lib/auth/permissions'
import { openApiSpec } from '@/lib/api/openapi'
import { isBlockedAddressOrHost } from '@/lib/launch/safe-fetch'
import { canTransitionCampaignPost } from '@/lib/tenant/campaign-status'

// Deterministic hot-path performance budgets with generous CI headroom to catch
// algorithmic regressions (O(N^2), accidental sync I/O, catastrophic regexes)
// without flaking under ordinary runner variance.
const BUDGETS_MS = {
  rbac10kChecks: 300,
  ssrf5kChecks: 1_200,
  ssrfRedosSingleCheck: 20,
  stateTransitions10k: 150,
  openApiSerialization: 250,
}

test('performance budget: RBAC accessAllows sustains 10,000 evaluations under budget', () => {
  const start = performance.now()
  let allowed = 0
  for (let i = 0; i < 10_000; i++) {
    const role = organizationRoles[i % organizationRoles.length]!
    const perm = permissions[i % permissions.length]!
    if (accessAllows({ role, deniedPermissions: ['audit:export'] }, perm)) allowed++
  }
  const elapsed = performance.now() - start
  assert.ok(allowed > 0)
  assert.ok(
    elapsed < BUDGETS_MS.rbac10kChecks,
    `RBAC 10k evaluations took ${elapsed.toFixed(1)}ms (budget ${BUDGETS_MS.rbac10kChecks}ms)`
  )
})

test('performance budget: SSRF host/IP classification sustains 5,000 checks without catastrophic backtracking', () => {
  const samples = [
    '93.184.216.34',
    '127.0.0.1',
    '169.254.169.254',
    '[::ffff:7f00:1]',
    '[2606:2800:220:1:248:1893:25c8:1946]',
    'metadata.google.internal',
    'api.example.com',
    `${'a'.repeat(50)}.example.com`,
  ]
  const start = performance.now()
  let blocked = 0
  for (let i = 0; i < 5_000; i++) {
    if (isBlockedAddressOrHost(samples[i % samples.length]!)) blocked++
  }
  const elapsed = performance.now() - start
  assert.ok(blocked > 0)
  assert.ok(
    elapsed < BUDGETS_MS.ssrf5kChecks,
    `SSRF 5k checks took ${elapsed.toFixed(1)}ms (budget ${BUDGETS_MS.ssrf5kChecks}ms)`
  )

  // Regression guard against O(N^2) regex backtracking on long dot prefixes
  const redosHost = `${'.'.repeat(10_000)}a`
  const redosStart = performance.now()
  assert.equal(isBlockedAddressOrHost(redosHost), false)
  const redosElapsed = performance.now() - redosStart
  assert.ok(
    redosElapsed < BUDGETS_MS.ssrfRedosSingleCheck,
    `SSRF 10k-dot host took ${redosElapsed.toFixed(1)}ms (budget ${BUDGETS_MS.ssrfRedosSingleCheck}ms)`
  )
})

test('performance budget: campaign transition checks and OpenAPI serialization stay within budget', () => {
  const decisions = ['submit', 'approve', 'reject', 'request_changes'] as const
  const statuses = [
    'DRAFT',
    'READY_FOR_REVIEW',
    'APPROVED',
    'REJECTED',
    'NEEDS_CHANGES',
    'SCHEDULED',
    'PUBLISHED',
  ] as const
  const t0 = performance.now()
  let allowed = 0
  for (let i = 0; i < 10_000; i++) {
    if (
      canTransitionCampaignPost(decisions[i % decisions.length]!, statuses[i % statuses.length]!)
    ) {
      allowed++
    }
  }
  const transitionMs = performance.now() - t0
  assert.ok(allowed > 0)
  assert.ok(
    transitionMs < BUDGETS_MS.stateTransitions10k,
    `10k transition checks took ${transitionMs.toFixed(1)}ms (budget ${BUDGETS_MS.stateTransitions10k}ms)`
  )

  const t1 = performance.now()
  const serialized = JSON.stringify(openApiSpec)
  const openApiMs = performance.now() - t1
  assert.ok(serialized.length > 10_000)
  assert.ok(
    openApiMs < BUDGETS_MS.openApiSerialization,
    `OpenAPI serialization took ${openApiMs.toFixed(1)}ms (budget ${BUDGETS_MS.openApiSerialization}ms)`
  )
})
