#!/usr/bin/env node
// Deterministic explicit-state BFS model checker for Shots formal specifications.
// Verifies every reachable state and transition of all registered models AND
// proves every deliberately defective control model fails with its exact expected
// counterexample invariant.
import { existsSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { FORMAL_MODELS } from './models.mjs'

const ROOT = dirname(dirname(dirname(fileURLToPath(import.meta.url))))

/**
 * Exhaustively explores reachable states via BFS from model.init().
 * Stops immediately with the shortest counterexample trace on any invariant violation.
 *
 * @param {import('./models.mjs').FormalModel} model
 * @param {{ extraActions?: (state: Record<string, unknown>) => import('./models.mjs').Transition[], maxStates?: number }} [opts]
 */
export function checkModel(model, opts = {}) {
  const maxStates = opts.maxStates ?? 50_000
  const start = model.init()
  const keyOf = (s) => JSON.stringify(s)

  /** @type {Array<{ state: Record<string, unknown>, trace: string[] }>} */
  const queue = [{ state: start, trace: ['Init'] }]
  const visited = new Set([keyOf(start)])
  let transitionsChecked = 0
  let maxDepth = 0

  for (const [invName, pred] of Object.entries(model.stateInvariants)) {
    if (!pred(start)) {
      return {
        ok: false,
        violatedInvariant: invName,
        violationKind: 'state',
        trace: ['Init'],
        counterexampleState: start,
        statesExplored: 1,
        transitionsChecked: 0,
        maxDepth: 0,
      }
    }
  }

  let head = 0
  while (head < queue.length) {
    const { state, trace } = queue[head++]
    if (trace.length - 1 > maxDepth) maxDepth = trace.length - 1

    const actions = [
      ...model.actions(state),
      ...(opts.extraActions ? opts.extraActions(state) : []),
    ]

    for (const { name, next } of actions) {
      transitionsChecked++
      const nextTrace = [...trace, name]

      for (const [invName, pred] of Object.entries(model.transitionInvariants ?? {})) {
        if (!pred(state, next, name)) {
          return {
            ok: false,
            violatedInvariant: invName,
            violationKind: 'transition',
            trace: nextTrace,
            counterexampleState: next,
            statesExplored: visited.size,
            transitionsChecked,
            maxDepth,
          }
        }
      }

      for (const [invName, pred] of Object.entries(model.stateInvariants)) {
        if (!pred(next)) {
          return {
            ok: false,
            violatedInvariant: invName,
            violationKind: 'state',
            trace: nextTrace,
            counterexampleState: next,
            statesExplored: visited.size,
            transitionsChecked,
            maxDepth,
          }
        }
      }

      const key = keyOf(next)
      if (!visited.has(key)) {
        visited.add(key)
        if (visited.size > maxStates) {
          throw new Error(`Model ${model.id} exceeded maxStates bound (${maxStates})`)
        }
        queue.push({ state: next, trace: nextTrace })
      }
    }
  }

  return {
    ok: true,
    statesExplored: visited.size,
    transitionsChecked,
    maxDepth,
  }
}

export function verifyAllModels(root = ROOT) {
  const results = []
  let allPassed = true

  for (const model of FORMAL_MODELS) {
    const tlaPath = join(root, model.tlaFile)
    if (!existsSync(tlaPath)) {
      allPassed = false
      results.push({ id: model.id, ok: false, error: `Missing TLA+ spec: ${model.tlaFile}` })
      continue
    }
    const tlaSource = readFileSync(tlaPath, 'utf8')
    if (!tlaSource.includes(`MODULE ${model.id}`)) {
      allPassed = false
      results.push({ id: model.id, ok: false, error: `TLA+ module header mismatch in ${model.tlaFile}` })
      continue
    }

    const validResult = checkModel(model)
    if (!validResult.ok) {
      allPassed = false
    }

    let defectiveResult = null
    if (model.defective) {
      const defPath = join(root, model.defective.tlaFile)
      if (!existsSync(defPath)) {
        allPassed = false
        defectiveResult = {
          id: model.defective.id,
          ok: false,
          error: `Missing defective TLA+ spec: ${model.defective.tlaFile}`,
        }
      } else {
        const raw = checkModel(model, { extraActions: model.defective.extraActions })
        const caughtExpected =
          !raw.ok && raw.violatedInvariant === model.defective.expectedViolatedInvariant
        if (!caughtExpected) allPassed = false
        defectiveResult = {
          id: model.defective.id,
          tlaFile: model.defective.tlaFile,
          caughtExpected,
          expectedViolatedInvariant: model.defective.expectedViolatedInvariant,
          actualViolatedInvariant: raw.ok ? null : raw.violatedInvariant,
          counterexampleTrace: raw.ok ? null : raw.trace,
        }
      }
    }

    results.push({
      id: model.id,
      tlaFile: model.tlaFile,
      bounds: model.bounds,
      assumptions: model.assumptions,
      valid: validResult,
      defectiveControl: defectiveResult,
    })
  }

  return { ok: allPassed, engine: 'explicit-state-bfs-v1', results }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const jsonFlag = process.argv.includes('--json')
  const report = verifyAllModels()
  if (jsonFlag) {
    console.log(JSON.stringify(report, null, 2))
  } else {
    console.log(`Formal Verification Engine: ${report.engine}`)
    for (const r of report.results) {
      if (r.error) {
        console.error(`  FAIL ${r.id}: ${r.error}`)
        continue
      }
      const v = r.valid
      console.log(
        `  ${v.ok ? 'PASS' : 'FAIL'} ${r.id} (${v.statesExplored} states, ${v.transitionsChecked} transitions, maxDepth=${v.maxDepth})`
      )
      if (!v.ok) {
        console.error(`       Violated ${v.violatedInvariant} via ${v.trace.join(' -> ')}`)
      }
      if (r.defectiveControl) {
        const d = r.defectiveControl
        console.log(
          `  ${d.caughtExpected ? 'PASS' : 'FAIL'} [defective control] ${d.id}: expected ${d.expectedViolatedInvariant}, got ${d.actualViolatedInvariant} via ${d.counterexampleTrace?.join(' -> ') ?? 'NONE'}`
        )
      }
    }
  }
  if (!report.ok) process.exit(1)
}
