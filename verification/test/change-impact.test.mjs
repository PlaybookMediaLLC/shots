import assert from 'node:assert/strict'
import test from 'node:test'
import { analyzeImpact } from '../change-impact.mjs'

test('unrelated prose documentation change avoids expensive verification (Tier 0)', () => {
  const impact = analyzeImpact(['docs/vision.md'])
  assert.equal(impact.tier, 0)
  assert.deepEqual(impact.affectedGoldenPaths, [])
  assert.equal(impact.requiredChecks.goChecks, false)
  assert.equal(impact.requiredChecks.e2eTier, 'none')
  assert.equal(impact.requiredChecks.mutationSuite, false)
})

test('modifying a shared dependency (safe-fetch.ts or permissions.ts) selects all transitively affected golden paths', () => {
  const ssrfImpact = analyzeImpact(['clients/apps/web/lib/launch/safe-fetch.ts'])
  assert.equal(ssrfImpact.tier, 2)
  assert.ok(ssrfImpact.affectedGoldenPaths.includes('GP-14'), 'must select GP-14')
  assert.ok(ssrfImpact.affectedGoldenPaths.includes('GP-02'), 'must transitively select GP-02 (audit drain)')

  const rbacImpact = analyzeImpact(['clients/apps/web/lib/auth/permissions.ts'])
  assert.equal(rbacImpact.tier, 2)
  assert.ok(rbacImpact.affectedGoldenPaths.includes('GP-01'))
  assert.ok(rbacImpact.affectedGoldenPaths.includes('GP-02'))
  assert.ok(rbacImpact.affectedGoldenPaths.includes('GP-06'))
  assert.equal(rbacImpact.requiredChecks.goChecks, true, 'cross-language Go parity mirror must trigger goChecks')
})

test('modifying state-machine implementation selects its formal specification', () => {
  const pubImpact = analyzeImpact(['server/internal/temporalpublishing/workflow_v2.go'])
  assert.equal(pubImpact.tier, 2)
  assert.ok(pubImpact.affectedGoldenPaths.includes('GP-09'))
  assert.ok(pubImpact.affectedSpecs.includes('SPEC-01'))
  assert.equal(pubImpact.requiredChecks.formalVerification, true)
  assert.equal(pubImpact.requiredChecks.goChecks, true)
})

test('modifying CI, verification infrastructure, or unknown diff fails closed to Tier 3', () => {
  const ciImpact = analyzeImpact(['.github/workflows/ci.yml'])
  assert.equal(ciImpact.tier, 3)
  assert.equal(ciImpact.failClosed, true)
  assert.equal(ciImpact.requiredChecks.e2eTier, 'full')

  const unknownImpact = analyzeImpact(null)
  assert.equal(unknownImpact.tier, 3)
  assert.equal(unknownImpact.failClosed, true)
  assert.ok(unknownImpact.affectedGoldenPaths.length >= 14)
})
