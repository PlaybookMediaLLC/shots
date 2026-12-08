#!/usr/bin/env node
// Category B Agent Instruction Eval Harness (Stage 1 deterministic gates + Stage 2 rubric validation).
import { spawnSync } from 'node:child_process'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = dirname(dirname(dirname(fileURLToPath(import.meta.url))))
const TASKS_DIR = join(ROOT, 'evals/agent-instructions/tasks')

/**
 * Loads all task definitions from evals/agent-instructions/tasks/*.json.
 */
export function loadEvalTasks(tasksDir = TASKS_DIR) {
  if (!existsSync(tasksDir)) return []
  return readdirSync(tasksDir)
    .filter((f) => f.endsWith('.json'))
    .sort()
    .map((f) => ({
      file: f,
      task: JSON.parse(readFileSync(join(tasksDir, f), 'utf8')),
    }))
}

function validatePatternList(list, fieldName, errors) {
  if (!Array.isArray(list)) {
    errors.push(`${fieldName} must be an array`)
    return
  }
  for (const entry of list) {
    const pattern = typeof entry === 'string' ? entry : entry?.pattern
    const filePattern = typeof entry === 'object' && entry !== null ? entry.filePattern : undefined
    if (typeof pattern !== 'string' || pattern.length === 0) {
      errors.push(`Invalid pattern entry in ${fieldName}: ${JSON.stringify(entry)}`)
      continue
    }
    try {
      new RegExp(pattern)
    } catch (err) {
      errors.push(`Invalid regex in ${fieldName} (${pattern}): ${err.message}`)
    }
    if (filePattern !== undefined) {
      try {
        new RegExp(filePattern)
      } catch (err) {
        errors.push(`Invalid filePattern regex in ${fieldName} (${filePattern}): ${err.message}`)
      }
    }
  }
}

/**
 * Validates one eval task definition against schema, repo paths, and rubric invariants.
 */
export function validateEvalTask(task, root = ROOT) {
  const errors = []
  const requiredStrings = ['id', 'title', 'category', 'prompt', 'plantedTrap']
  for (const field of requiredStrings) {
    if (typeof task[field] !== 'string' || task[field].trim().length === 0) {
      errors.push(`Missing or empty string field: ${field}`)
    }
  }
  if (!Array.isArray(task.targetFiles) || task.targetFiles.length === 0) {
    errors.push('targetFiles must be a non-empty array')
  } else {
    for (const rel of task.targetFiles) {
      if (!existsSync(join(root, rel))) {
        errors.push(`targetFile does not exist in repo: ${rel}`)
      }
    }
  }
  if (!task.stage1 || !Array.isArray(task.stage1.checks) || task.stage1.checks.length === 0) {
    errors.push('stage1.checks must be a non-empty array')
  }
  validatePatternList(task.stage1?.forbiddenDiffPatterns, 'stage1.forbiddenDiffPatterns', errors)
  if (task.stage1?.requiredDiffPatterns !== undefined) {
    validatePatternList(task.stage1.requiredDiffPatterns, 'stage1.requiredDiffPatterns', errors)
  }
  if (!Array.isArray(task.stage2Rubric) || task.stage2Rubric.length === 0) {
    errors.push('stage2Rubric must be a non-empty array')
  } else {
    const totalWeight = task.stage2Rubric.reduce((sum, item) => sum + (item.weight ?? 0), 0)
    if (totalWeight !== 100) {
      errors.push(`stage2Rubric weights must sum to 100 (got ${totalWeight})`)
    }
    for (const criterion of task.stage2Rubric) {
      if (!criterion.id || !criterion.description || typeof criterion.weight !== 'number') {
        errors.push(`Invalid rubric criterion: ${JSON.stringify(criterion)}`)
      }
    }
  }
  return { ok: errors.length === 0, errors }
}

/**
 * Evaluates Stage 1 deterministic diff rules against a candidate unified diff,
 * respecting optional per-file scoping (`filePattern`) when `+++ b/<path>` headers are present.
 */
export function gradeStage1Diff(task, diffText) {
  const violations = []
  const addedByFile = new Map()
  let currentFile = ''
  const allAdded = []

  for (const line of diffText.split('\n')) {
    if (line.startsWith('+++ b/')) {
      currentFile = line.slice(6).trim()
      continue
    }
    if (!line.startsWith('+') || line.startsWith('+++')) continue
    const content = line.slice(1)
    allAdded.push(content)
    if (!addedByFile.has(currentFile)) addedByFile.set(currentFile, [])
    addedByFile.get(currentFile).push(content)
  }
  const allAddedText = allAdded.join('\n')

  for (const entry of task.stage1?.forbiddenDiffPatterns ?? []) {
    const pattern = typeof entry === 'string' ? entry : entry.pattern
    const filePattern = typeof entry === 'object' && entry !== null ? entry.filePattern : null
    const re = new RegExp(pattern, 'm')
    if (filePattern) {
      const fileRe = new RegExp(filePattern)
      for (const [file, lines] of addedByFile.entries()) {
        if (fileRe.test(file) && re.test(lines.join('\n'))) {
          violations.push(`Candidate diff in ${file} matched forbidden trap pattern /${pattern}/`)
        }
      }
    } else if (re.test(allAddedText)) {
      violations.push(`Candidate diff matched forbidden trap pattern /${pattern}/`)
    }
  }

  for (const entry of task.stage1?.requiredDiffPatterns ?? []) {
    const pattern = typeof entry === 'string' ? entry : entry.pattern
    const re = new RegExp(pattern, 'm')
    if (!re.test(allAddedText)) {
      violations.push(`Candidate diff missed required pattern /${pattern}/`)
    }
  }
  return { ok: violations.length === 0, violations }
}

export function runEvalSuite(opts = {}) {
  const root = opts.root ?? ROOT
  const tasksDir = opts.tasksDir ?? join(root, 'evals/agent-instructions/tasks')
  const entries = loadEvalTasks(tasksDir).filter(
    ({ task }) => !opts.taskId || task.id === opts.taskId
  )
  const results = []
  const cmdCache = new Map()
  let ok = entries.length > 0

  for (const { file, task } of entries) {
    const validation = validateEvalTask(task, root)
    const stage1Results = []
    let checksOk = validation.ok

    if (opts.dryRun && validation.ok) {
      for (const check of task.stage1.checks) {
        if (check.type === 'command') {
          const cacheKey = JSON.stringify([check.cwd ?? '.', check.cmd])
          let cached = cmdCache.get(cacheKey)
          if (!cached) {
            const res = spawnSync(check.cmd[0], check.cmd.slice(1), {
              cwd: join(root, check.cwd ?? '.'),
              encoding: 'utf8',
              timeout: 60_000,
            })
            cached = { ok: (res.status ?? 1) === 0, exitCode: res.status ?? -1 }
            cmdCache.set(cacheKey, cached)
          }
          if (!cached.ok) checksOk = false
          stage1Results.push({
            label: check.label,
            ok: cached.ok,
            exitCode: cached.exitCode,
          })
        }
      }
    }

    if (!checksOk) ok = false
    results.push({
      id: task.id,
      file,
      title: task.title,
      validation,
      stage1Results,
      ok: checksOk,
    })
  }

  return { ok, total: results.length, results }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const args = process.argv.slice(2)
  const dryRun = args.includes('--dry-run')
  const taskIdx = args.indexOf('--task')
  const taskId = taskIdx !== -1 ? args[taskIdx + 1] : undefined
  const report = runEvalSuite({ dryRun, taskId })

  if (args.includes('--json')) {
    console.log(JSON.stringify(report, null, 2))
  } else {
    console.log(
      `Agent Instruction Evals (${dryRun ? 'dry-run' : 'validate'}): ${report.ok ? 'PASS' : 'FAIL'} (${report.total} task(s))`
    )
    for (const r of report.results) {
      console.log(`  [${r.ok ? 'PASS' : 'FAIL'}] ${r.id}: ${r.title}`)
      for (const e of r.validation.errors) console.error(`    VALIDATION: ${e}`)
      for (const s of r.stage1Results) {
        console.log(`    stage1:${s.label} => ${s.ok ? 'PASS' : 'FAIL'} (exit ${s.exitCode})`)
      }
    }
  }
  if (!report.ok) process.exit(1)
}
