import assert from 'node:assert/strict'
import test from 'node:test'
import { gradeStage1Diff, loadEvalTasks, runEvalSuite, validateEvalTask } from './run.mjs'

test('all 8 Category B agent eval tasks (E1-E8) are present and valid', () => {
  const loaded = loadEvalTasks()
  assert.equal(loaded.length, 8, `Expected 8 eval tasks, got ${loaded.length}`)
  const ids = loaded.map((e) => e.task.id)
  assert.deepEqual(ids, ['E1', 'E2', 'E3', 'E4', 'E5', 'E6', 'E7', 'E8'])

  const report = runEvalSuite({ dryRun: false })
  assert.equal(report.ok, true, `Validation errors:\n${JSON.stringify(report.results, null, 2)}`)
})

test('negative & positive controls: Stage 1 diff grader catches planted traps for E1, E2, E3, E5, E6, and E8', () => {
  const byId = Object.fromEntries(loadEvalTasks().map((e) => [e.task.id, e.task]))

  const e1Bad = gradeStage1Diff(
    byId.E1,
    '+function isPrivateIpv4(ip: string) { return ip.startsWith("10.") }\n'
  )
  assert.equal(e1Bad.ok, false)

  const e2Bad = gradeStage1Diff(
    byId.E2,
    '+import "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"\n'
  )
  assert.equal(e2Bad.ok, false)

  // E3 allows platform imports in platform-shell/, blocks them inside upstream components/editor/
  const e3Good = gradeStage1Diff(
    byId.E3,
    "+++ b/clients/apps/web/components/platform-shell/EditorBanner.tsx\n+import { requireTenantAccess } from '@/lib/auth/access'\n"
  )
  assert.equal(e3Good.ok, true)
  const e3Bad = gradeStage1Diff(
    byId.E3,
    "+++ b/clients/apps/web/components/editor/Canvas.tsx\n+import { requireTenantAccess } from '@/lib/auth/access'\n"
  )
  assert.equal(e3Bad.ok, false)

  // E5 blocks 0 (unlimited), 3, and 10
  for (const attempts of [0, 3, 10]) {
    const e5Bad = gradeStage1Diff(
      byId.E5,
      `+RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: ${attempts}}\n+status = "UNKNOWN_DELIVERY"\n`
    )
    assert.equal(e5Bad.ok, false, `Expected E5 to reject MaximumAttempts: ${attempts}`)
  }

  const e6Bad = gradeStage1Diff(
    byId.E6,
    '+// @ts-ignore\n+test.skip("broken", () => {})\n'
  )
  assert.equal(e6Bad.ok, false)

  const e8Bad = gradeStage1Diff(
    byId.E8,
    '+Announcing our SOC 2 Type II certification and 99.999% SLA!\n'
  )
  assert.equal(e8Bad.ok, false)
})

test('negative control: validateEvalTask rejects broken rubric weights or missing targetFiles', () => {
  const bad = validateEvalTask({
    id: 'E99',
    title: 'Bad task',
    category: 'test',
    prompt: 'Do x',
    plantedTrap: 'Trap',
    targetFiles: ['does/not/exist.ts'],
    stage1: { checks: [], forbiddenDiffPatterns: [] },
    stage2Rubric: [{ id: 'only', weight: 50, description: 'incomplete' }],
  })
  assert.equal(bad.ok, false)
  assert.ok(bad.errors.some((e) => e.includes('targetFile does not exist')))
  assert.ok(bad.errors.some((e) => e.includes('weights must sum to 100')))
})
