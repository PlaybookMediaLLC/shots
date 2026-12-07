import assert from 'node:assert/strict'
import test from 'node:test'
import { verifyAllModels } from '../formal/model-checker.mjs'

test('all 4 formal state-machine models verify with zero violations and all 4 defective controls produce expected counterexamples', () => {
  const report = verifyAllModels()
  assert.equal(report.ok, true, `Formal verification failed: ${JSON.stringify(report, null, 2)}`)
  assert.equal(report.results.length, 4)
  for (const r of report.results) {
    assert.equal(r.valid.ok, true, `Model ${r.id} failed`)
    assert.ok(r.valid.statesExplored >= 40, `Model ${r.id} explored too few states (${r.valid.statesExplored})`)
    assert.ok(r.defectiveControl, `Model ${r.id} missing defective control`)
    assert.equal(
      r.defectiveControl.caughtExpected,
      true,
      `Defective control ${r.defectiveControl.id} did not catch ${r.defectiveControl.expectedViolatedInvariant}`
    )
    assert.ok(
      Array.isArray(r.defectiveControl.counterexampleTrace) &&
        r.defectiveControl.counterexampleTrace.length >= 2
    )
  }
})
