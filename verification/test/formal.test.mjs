import assert from 'node:assert/strict'
import test from 'node:test'
import { FORMAL_MODELS } from '../formal/models.mjs'
import { verifyAllModels } from '../formal/model-checker.mjs'

test('all 5 formal state-machine models verify with zero violations and all 5 defective controls produce expected counterexamples', () => {
  const report = verifyAllModels()
  assert.equal(report.ok, true, `Formal verification failed: ${JSON.stringify(report, null, 2)}`)
  assert.equal(report.results.length, 5)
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

test('a reviewed quote honors its delay and source deletion wins until a worker claims it', () => {
  const model = FORMAL_MODELS.find((item) => item.id === 'LinkedQuoteLifecycle')
  const next = (state, action) => model.actions(state).filter((t) => t.name === action).map((t) => t.next)
  const pending = next(model.init(), 'Confirm')[0]
  const scheduled = next(pending, 'Plan').find((s) => s.root === 'SCHEDULED')
  const held = next(next(scheduled, 'Ambiguous')[0], 'Receipt')[0]
  const confirmed = next(held, 'Reconfirm')
  assert(confirmed.some((s) => s.reviewed === held.published && s.due === held.published + held.delay))
  assert(confirmed.some((s) => s.reviewed > held.published + held.delay && s.due === s.reviewed))
  for (const state of [held, confirmed[0]]) {
    const [removed] = next(state, 'DeleteSource')
    assert.equal(removed.quote, 'CANCELLED')
    assert.equal(model.actions(removed).length, 0)
  }
  const [claimed] = next(confirmed[0], 'Claim')
  const retryable = next(claimed, 'Finish').find((s) => s.quote === 'FAILED')
  assert.equal(next(retryable, 'RetryChild').length, 1)
  const [withdrawn] = next(retryable, 'Remove')
  assert.equal(withdrawn.quote, 'CANCELLED')
  assert.deepEqual(next(withdrawn, 'RetryChild'), [])
  const [removed] = next(claimed, 'DeleteSource')
  assert.equal(removed.quote, 'PROCESSING')
  assert.deepEqual(next(claimed, 'RecoverUnsent'), [{ ...claimed, quote: 'SCHEDULED' }])
  assert.deepEqual(next(removed, 'RecoverUnsent'), [{ ...removed, quote: 'CANCELLED' }])
  const unknown = next(removed, 'Finish').find((s) => s.quote === 'UNKNOWN')
  assert.deepEqual(next(unknown, 'RecoverUnsent'), [])
  const failed = next(removed, 'Finish').find((s) => s.quote === 'FAILED')
  assert.deepEqual(next(failed, 'RetryChild'), [])
})

test('a legacy writer cannot authorize a quote and disconnecting either account is final', () => {
  const model = FORMAL_MODELS.find((item) => item.id === 'LinkedQuoteLifecycle')
  const next = (s, action) => model.actions(s).filter((t) => t.name === action).map((t) => t.next)
  const legacy = next(model.init(), 'Legacy')
  assert.equal(legacy.length, 2)
  for (const state of legacy) {
    const receipts = next(state, 'Receipt')
    assert.equal(receipts.length, 3)
    for (const held of receipts) {
      assert.equal(held.quote, 'REVIEW')
      assert.equal(held.children, 0)
      const [confirmed] = next(held, 'Reconfirm')
      assert.equal(confirmed.children, 1)
      for (const live of [state, held, confirmed]) {
        const [cancelled] = next(live, 'Remove')
        assert.equal(cancelled.quote, 'CANCELLED')
        assert(model.actions(cancelled).every((t) => t.next.quote === 'CANCELLED'))
      }
    }
  }
})
