#!/usr/bin/env node
// Deterministic explicit-state BFS model checker for Shots formal specifications.
// Verifies every reachable state and transition of all registered models AND
// proves every deliberately defective control model fails with its exact expected
// counterexample invariant.
import { spawnSync } from 'node:child_process'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { basename, dirname, join } from 'node:path'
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

  const specsDir = join(root, 'verification/specs')
  const specChecks = []
  if (existsSync(specsDir)) {
    for (const entry of readdirSync(specsDir).sort()) {
      if (!entry.endsWith('.tla')) continue
      const full = join(specsDir, entry)
      const moduleName = basename(entry, '.tla')
      const src = readFileSync(full, 'utf8')
      const errors = []
      if (!src.includes(`MODULE ${moduleName}`)) {
        errors.push(`Missing MODULE ${moduleName} header`)
      }
      // Binary subtraction (`a - b`) requires EXTENDS Integers in SANY/TLC; Naturals only defines natural arithmetic.
      const extendsMatch = src.match(/^\s*EXTENDS\s+([^\n]+)/m)
      const extendsList = extendsMatch ? extendsMatch[1] : ''
      const usesBinaryMinus = /[A-Za-z0-9_)\]]\s+-\s+[A-Za-z0-9_(]/.test(
        src.replace(/\\\*.*$/gm, '').replace(/\(\*[\s\S]*?\*\)/g, '')
      )
      if (usesBinaryMinus && /\bNaturals\b/.test(extendsList) && !/\bIntegers\b/.test(extendsList)) {
        errors.push('Uses binary subtraction (-) with EXTENDS Naturals; must EXTENDS Integers for SANY/TLC')
      }
      const cfgPath = join(specsDir, `${moduleName}.cfg`)
      if (existsSync(cfgPath)) {
        const cfgSrc = readFileSync(cfgPath, 'utf8')
        let section = null
        for (const rawLine of cfgSrc.split('\n')) {
          const line = rawLine.replace(/\\\*.*$/, '').trim()
          if (!line) continue
          if (/^(SPECIFICATION|CONSTANTS|INVARIANTS|PROPERTIES)\b/.test(line)) {
            section = line.split(/\s+/)[0]
            const rest = line.slice(section.length).trim()
            if (section === 'SPECIFICATION' && rest) {
              if (!new RegExp(`\\b${rest}\\s*==`).test(src)) {
                errors.push(`${moduleName}.cfg references undeclared SPECIFICATION "${rest}"`)
              }
            }
            continue
          }
          if (section === 'INVARIANTS' || section === 'PROPERTIES') {
            const opName = line.split(/\s+/)[0]
            if (opName && !new RegExp(`\\b${opName}\\s*==`).test(src)) {
              errors.push(`${moduleName}.cfg references undeclared ${section} operator "${opName}"`)
            }
          } else if (section === 'CONSTANTS') {
            const constName = line.split(/[=\s]/)[0]
            if (constName && !new RegExp(`\\bCONSTANTS?\\b[\\s\\S]*?\\b${constName}\\b`).test(src)) {
              errors.push(`${moduleName}.cfg assigns undeclared CONSTANT "${constName}"`)
            }
          }
        }
      }
      let tlcResult = null
      const tlaJar = process.env.TLA2TOOLS_JAR
      if (tlaJar && existsSync(tlaJar) && existsSync(cfgPath) && !moduleName.endsWith('Defective')) {
        const res = spawnSync(
          'java',
          ['-XX:+UseParallelGC', '-cp', tlaJar, 'tlc2.TLC', '-deadlock', '-config', cfgPath, full],
          { cwd: specsDir, encoding: 'utf8', timeout: 60_000 }
        )
        const ok = (res.status ?? 1) === 0
        tlcResult = { ok, exitCode: res.status ?? -1 }
        if (!ok) {
          errors.push(`TLC failed (exit ${res.status ?? -1}): ${(res.stderr || res.stdout || '').slice(0, 200)}`)
        }
      }
      if (errors.length > 0) allPassed = false
      specChecks.push({ file: `verification/specs/${entry}`, ok: errors.length === 0, errors, tlc: tlcResult })
    }
  }

  return { ok: allPassed, engine: 'explicit-state-bfs-v1', results, specChecks }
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
    for (const sc of report.specChecks ?? []) {
      if (!sc.ok) {
        console.error(`  FAIL ${sc.file}: ${sc.errors.join('; ')}`)
      }
    }
  }
  if (!report.ok) process.exit(1)
}
