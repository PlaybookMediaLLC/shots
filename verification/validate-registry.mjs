#!/usr/bin/env node
// Validates verification/golden-paths.json, invariants.json, spec-map.json, and
// incident-regressions.json against the live repository.
// Detects missing files, invalid references, duplicate ownership, missing test
// layers, and unregistered critical implementations.
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = dirname(dirname(fileURLToPath(import.meta.url)))

function readJson(root, relPath) {
  const full = join(root, relPath)
  if (!existsSync(full)) {
    throw new Error(`Missing required registry file: ${relPath}`)
  }
  return JSON.parse(readFileSync(full, 'utf8'))
}

/** Expand simple glob patterns supporting ** and * relative to root. */
export function expandGlob(root, pattern) {
  const regexStr =
    '^' +
    pattern
      .replace(/[.+^${}()|[\]\\]/g, '\\$&')
      .replace(/\*\*\//g, '(?:.+/)?')
      .replace(/\*\*/g, '.*')
      .replace(/\*/g, '[^/]*') +
    '$'
  const re = new RegExp(regexStr)
  const prefix = pattern.split('*')[0].replace(/\/$/, '')
  const startDir = prefix && existsSync(join(root, prefix)) ? join(root, prefix) : root
  const matched = []

  function walk(dir) {
    let entries
    try {
      entries = readdirSync(dir)
    } catch {
      return
    }
    for (const entry of entries) {
      if (entry === 'node_modules' || entry === '.git' || entry === '.next' || entry === 'dist') {
        continue
      }
      const full = join(dir, entry)
      let st
      try {
        st = statSync(full)
      } catch {
        continue
      }
      if (st.isDirectory()) {
        walk(full)
      } else {
        const rel = relative(root, full).replace(/\\/g, '/')
        if (re.test(rel)) matched.push(rel)
      }
    }
  }

  if (existsSync(startDir) && statSync(startDir).isFile()) {
    const rel = relative(root, startDir).replace(/\\/g, '/')
    if (re.test(rel)) matched.push(rel)
  } else {
    walk(startDir)
  }
  return matched.sort()
}

export function validateRegistries(root = ROOT) {
  /** @type {string[]} */
  const errors = []
  const gpDoc = readJson(root, 'verification/golden-paths.json')
  const invDoc = readJson(root, 'verification/invariants.json')
  const specDoc = readJson(root, 'verification/spec-map.json')
  const regDoc = readJson(root, 'verification/incident-regressions.json')

  const invIds = new Set()
  for (const inv of invDoc.invariants ?? []) {
    if (!inv.id || !inv.name || !inv.statement) {
      errors.push(`[ADR-0003] Invariant missing required fields: ${JSON.stringify(inv)}`)
      continue
    }
    if (invIds.has(inv.id)) {
      errors.push(`[ADR-0003] Duplicate invariant ID: ${inv.id}`)
    }
    invIds.add(inv.id)
    if (!Array.isArray(inv.positiveTests) || inv.positiveTests.length === 0) {
      errors.push(`[ADR-0003] Invariant ${inv.id} has no positiveTests`)
    }
    if (!Array.isArray(inv.negativeTests) || inv.negativeTests.length === 0) {
      errors.push(`[ADR-0003] Invariant ${inv.id} has no negativeTests`)
    }
    for (const file of [...(inv.positiveTests ?? []), ...(inv.negativeTests ?? [])]) {
      if (!existsSync(join(root, file))) {
        errors.push(`[ADR-0003] Invariant ${inv.id} references missing test file: ${file}`)
      }
    }
  }

  const gpIds = new Set()
  const canonicalOwners = new Map()
  const registeredFiles = new Set()

  for (const gp of gpDoc.goldenPaths ?? []) {
    if (!gp.id || !gp.name || !gp.description || !gp.criticality || !gp.owningModule) {
      errors.push(`[ADR-0004] Golden path missing metadata: ${gp.id ?? '<unnamed>'}`)
      continue
    }
    if (gpIds.has(gp.id)) {
      errors.push(`[ADR-0004] Duplicate golden path ID: ${gp.id}`)
    }
    gpIds.add(gp.id)

    for (const ownerFile of gp.canonicalImplementation ?? []) {
      if (canonicalOwners.has(ownerFile)) {
        errors.push(
          `[ADR-0001] Duplicate canonicalImplementation ownership of ${ownerFile}: claimed by ${canonicalOwners.get(ownerFile)} and ${gp.id}`
        )
      } else {
        canonicalOwners.set(ownerFile, gp.id)
      }
      registeredFiles.add(ownerFile)
    }

    const fileGroups = [
      ['entryPoints', gp.entryPoints],
      ['canonicalImplementation', gp.canonicalImplementation],
      ['protectedFiles', gp.protectedFiles],
      ['transitiveDependencies', gp.transitiveDependencies],
      ['databaseModels', gp.databaseModels],
      ['specifications', gp.specifications],
      ['adrs', gp.adrs],
    ]
    for (const [label, list] of fileGroups) {
      for (const file of list ?? []) {
        if (!existsSync(join(root, file))) {
          errors.push(`[ADR-0004] ${gp.id}.${label} references missing file: ${file}`)
        }
        if (label === 'entryPoints' || label === 'protectedFiles') {
          registeredFiles.add(file)
        }
      }
    }

    if (gp.performanceRequirements?.enforcement) {
      if (!existsSync(join(root, gp.performanceRequirements.enforcement))) {
        errors.push(
          `[ADR-0004] ${gp.id}.performanceRequirements.enforcement missing: ${gp.performanceRequirements.enforcement}`
        )
      }
    }

    if (!Array.isArray(gp.invariants) || gp.invariants.length === 0) {
      errors.push(`[ADR-0003] ${gp.id} declares no business invariants`)
    } else {
      for (const invId of gp.invariants) {
        if (!invIds.has(invId)) {
          errors.push(`[ADR-0003] ${gp.id} references unknown invariant: ${invId}`)
        }
      }
    }

    if (!Array.isArray(gp.adrs) || gp.adrs.length === 0) {
      errors.push(`[ADR-0004] ${gp.id} declares no associated ADRs`)
    }
    if (!Array.isArray(gp.requiredCiChecks) || gp.requiredCiChecks.length === 0) {
      errors.push(`[ADR-0004] ${gp.id} declares no requiredCiChecks`)
    }

    for (const tier of ['unit', 'integration', 'contract', 'e2e', 'security']) {
      const files = gp.tests?.[tier] ?? []
      if (files.length === 0) {
        errors.push(`[ADR-0004] ${gp.id} missing required test layer: tests.${tier}`)
      }
      for (const file of files) {
        if (!existsSync(join(root, file))) {
          errors.push(`[ADR-0004] ${gp.id}.tests.${tier} references missing test file: ${file}`)
        }
      }
    }
  }

  for (const inv of invDoc.invariants ?? []) {
    for (const gpId of inv.goldenPaths ?? []) {
      if (!gpIds.has(gpId)) {
        errors.push(`[ADR-0003] Invariant ${inv.id} references unknown golden path: ${gpId}`)
      }
    }
  }

  // Validate spec-map.json
  for (const spec of specDoc.specifications ?? []) {
    for (const file of [
      spec.tlaFile,
      spec.defectiveTlaFile,
      ...(spec.implementationFiles ?? []),
      ...(spec.conformanceTests ?? []),
    ]) {
      if (!file || !existsSync(join(root, file))) {
        errors.push(`[ADR-0005] Spec ${spec.id} references missing file: ${file}`)
      }
    }
    for (const gpId of spec.goldenPaths ?? []) {
      if (!gpIds.has(gpId)) {
        errors.push(`[ADR-0005] Spec ${spec.id} references unknown golden path: ${gpId}`)
      }
    }
    for (const invId of spec.invariants ?? []) {
      if (!invIds.has(invId)) {
        errors.push(`[ADR-0005] Spec ${spec.id} references unknown invariant: ${invId}`)
      }
    }
  }

  // Validate incident-regressions.json
  for (const reg of regDoc.regressions ?? []) {
    if (!reg.id || !reg.title || !reg.rootCause || !reg.systemicFix) {
      errors.push(`[ADR-0010] Regression entry incomplete: ${reg.id ?? '<unnamed>'}`)
    }
    if (!Array.isArray(reg.regressionTests) || reg.regressionTests.length === 0) {
      errors.push(`[ADR-0010] Regression ${reg.id} has no regressionTests`)
    }
    for (const file of reg.regressionTests ?? []) {
      if (!existsSync(join(root, file))) {
        errors.push(`[ADR-0010] Regression ${reg.id} references missing test file: ${file}`)
      }
    }
    for (const gpId of reg.goldenPaths ?? []) {
      if (!gpIds.has(gpId)) {
        errors.push(`[ADR-0010] Regression ${reg.id} references unknown golden path: ${gpId}`)
      }
    }
    for (const invId of reg.invariants ?? []) {
      if (!invIds.has(invId)) {
        errors.push(`[ADR-0010] Regression ${reg.id} references unknown invariant: ${invId}`)
      }
    }
  }

  // Detect unregistered critical implementations
  const unregistered = []
  for (const glob of gpDoc.criticalDiscoveryGlobs ?? []) {
    for (const discovered of expandGlob(root, glob)) {
      if (
        discovered.endsWith('_test.go') ||
        discovered.endsWith('.test.ts') ||
        discovered.endsWith('.spec.ts')
      ) {
        continue
      }
      if (!registeredFiles.has(discovered)) {
        unregistered.push(discovered)
        errors.push(
          `[ADR-0013] Unregistered critical implementation file: ${discovered} — register it in verification/golden-paths.json (entryPoints or protectedFiles)`
        )
      }
    }
  }

  return {
    ok: errors.length === 0,
    stats: {
      goldenPaths: gpIds.size,
      invariants: invIds.size,
      specifications: (specDoc.specifications ?? []).length,
      regressions: (regDoc.regressions ?? []).length,
      registeredFiles: registeredFiles.size,
      unregisteredCriticalFiles: unregistered.length,
    },
    unregistered,
    errors,
  }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const result = validateRegistries()
  if (process.argv.includes('--json')) {
    console.log(JSON.stringify(result, null, 2))
  } else {
    console.log(
      `Registry validation: ${result.ok ? 'PASS' : 'FAIL'} (${result.stats.goldenPaths} golden paths, ${result.stats.invariants} invariants, ${result.stats.specifications} formal specs, ${result.stats.regressions} regressions, ${result.stats.registeredFiles} protected files)`
    )
    for (const err of result.errors) {
      console.error(`  - ${err}`)
    }
  }
  if (!result.ok) process.exit(1)
}
