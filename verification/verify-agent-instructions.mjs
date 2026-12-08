#!/usr/bin/env node
// Agent Instructions Hygiene & Drift Guard.
// Enforces zero banned legacy/cross-company tokens across AGENTS.md, skills,
// and reviewer prompts, and checks byte parity for mirrored skills.
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = dirname(dirname(fileURLToPath(import.meta.url)))

const BANNED_TOKEN_RULES = [
  { pattern: /\bPlanetScale\b/i, reason: 'Legacy database host; Shots uses PostgreSQL + Go Ent.' },
  { pattern: /\bTrigger\.dev\b/i, reason: 'Legacy background job runner; Shots uses Temporal.' },
  { pattern: /\bfastrepl-inc\b/i, reason: 'Stale cross-company GitHub org; use PlaybookMediaLLC.' },
  { pattern: /\bfastrepl\/(?:char|anarlog)\b/i, reason: 'Stale cross-company repo slug; use PlaybookMediaLLC/shots.' },
  { pattern: /\bOppulence\s+Canvas\b/i, reason: 'Stale cross-company product name.' },
  { pattern: /\bEigenn\b/i, reason: 'Stale cross-company product name.' },
  { pattern: /\bConduitt\b/i, reason: 'Stale cross-company product name.' },
  { pattern: /\bgpt-6\.1-sol\b/i, reason: 'Stale fictional model identifier.' },
  { pattern: /\bRun\s+Gauntlet\b/i, reason: 'Non-existent verification tool; use ./dev/guardrails or make verify-golden-paths.' },
]

// Files where legacy stack names are explicitly discussed as historical override disclaimers
// (e.g. "overrides any historical RFC that still names X"). We only allow explicit negative
// disclaimer lines if needed; in practice, clean files should not need exemptions at all.
const TARGET_FILES = [
  'AGENTS.md',
  'founder-hub/AGENTS.md',
  'founder-hub/docs/AGENTS.md',
  'founder-hub/plugins/AGENTS.md',
  'founder-hub/.agents/skills/anarlog-workflow/SKILL.md',
  'founder-hub/.agents/skills/fix-ready-prs/SKILL.md',
  'founder-hub/.agents/skills/pr-video-evidence/SKILL.md',
]

const TARGET_DIRS = [
  '.agents/skills',
  '.claude/skills',
  '.codex/agents',
  'founder-hub/.codex/agents',
]

const MIRRORED_PAIRS = [
  ['.agents/skills/add-e2e-flow/SKILL.md', '.claude/skills/add-e2e-flow/SKILL.md'],
]

function walkTextFiles(dir, out = []) {
  if (!existsSync(dir)) return out
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry)
    const st = statSync(full)
    if (st.isDirectory()) {
      walkTextFiles(full, out)
    } else if (
      entry.endsWith('.md') ||
      entry.endsWith('.toml') ||
      entry.endsWith('.yaml') ||
      entry.endsWith('.yml')
    ) {
      out.push(full)
    }
  }
  return out
}

export function scanInstructionText(relPath, content) {
  const violations = []
  const lines = content.split('\n')
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i]
    for (const rule of BANNED_TOKEN_RULES) {
      if (rule.pattern.test(line)) {
        violations.push(
          `${relPath}:${i + 1}: Banned stale/cross-company instruction token (${rule.pattern}): ${rule.reason}`
        )
      }
    }
  }
  return violations
}

export function verifyAgentInstructions(root = ROOT) {
  const violations = []
  const scanned = new Set()

  for (const rel of TARGET_FILES) {
    const full = join(root, rel)
    if (existsSync(full)) scanned.add(full)
  }
  for (const relDir of TARGET_DIRS) {
    for (const full of walkTextFiles(join(root, relDir))) {
      scanned.add(full)
    }
  }

  for (const full of [...scanned].sort()) {
    const rel = relative(root, full).replace(/\\/g, '/')
    const content = readFileSync(full, 'utf8')
    violations.push(...scanInstructionText(rel, content))
  }

  for (const [primaryRel, mirrorRel] of MIRRORED_PAIRS) {
    const primaryPath = join(root, primaryRel)
    const mirrorPath = join(root, mirrorRel)
    if (!existsSync(primaryPath) || !existsSync(mirrorPath)) {
      violations.push(
        `Mirrored skill pair missing: ${primaryRel} <-> ${mirrorRel}`
      )
      continue
    }
    const primaryBuf = readFileSync(primaryPath)
    const mirrorBuf = readFileSync(mirrorPath)
    if (!primaryBuf.equals(mirrorBuf)) {
      violations.push(
        `Mirrored skill drift detected: ${mirrorRel} differs from ${primaryRel}. Sync them so Claude and Codex see identical rules.`
      )
    }
  }

  return {
    ok: violations.length === 0,
    checkedFiles: scanned.size,
    checkedMirrors: MIRRORED_PAIRS.length,
    violations,
  }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const result = verifyAgentInstructions(ROOT)
  if (process.argv.includes('--json')) {
    console.log(JSON.stringify(result, null, 2))
  } else {
    console.log(
      `Agent instructions check: ${result.ok ? 'PASS' : 'FAIL'} (${result.checkedFiles} files, ${result.checkedMirrors} mirror pairs, ${result.violations.length} violation(s))`
    )
    for (const v of result.violations) {
      console.error(`  - ${v}`)
    }
  }
  if (!result.ok) process.exit(1)
}
