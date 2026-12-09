import assert from 'node:assert/strict'
import { cpSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import {
  scanInstructionText,
  verifyAgentInstructions,
} from '../verify-agent-instructions.mjs'

const ROOT = dirname(dirname(dirname(fileURLToPath(import.meta.url))))

test('positive control: repository agent instructions pass hygiene and mirror parity checks', () => {
  const result = verifyAgentInstructions(ROOT)
  assert.equal(
    result.ok,
    true,
    `Agent instruction violations:\n${result.violations.join('\n')}`
  )
  assert.ok(result.checkedFiles >= 20, `Expected >=20 instruction files scanned, got ${result.checkedFiles}`)
})

test('negative control: detects banned legacy stack and cross-company tokens', () => {
  const samples = [
    ['AGENTS.md', 'Deploy schema to PlanetScale and queue jobs on Trigger.dev.'],
    ['founder-hub/AGENTS.md', 'Run Gauntlet before merging to fastrepl/anarlog.'],
    ['.codex/agents/reviewer.toml', 'Use gpt-6.1-sol to review Oppulence Canvas and Eigenn.'],
  ]
  for (const [relPath, text] of samples) {
    const violations = scanInstructionText(relPath, text)
    assert.ok(
      violations.length >= 2,
      `Expected >=2 violations for ${relPath}, got: ${violations.join('\n')}`
    )
  }
})

test('negative control: detects mirrored add-e2e-flow skill drift', () => {
  const scratch = mkdtempSync(join(tmpdir(), 'shots-skill-mirror-'))
  try {
    mkdirSync(join(scratch, '.agents/skills/add-e2e-flow'), { recursive: true })
    mkdirSync(join(scratch, '.claude/skills/add-e2e-flow'), { recursive: true })
    cpSync(
      join(ROOT, '.agents/skills/add-e2e-flow/SKILL.md'),
      join(scratch, '.agents/skills/add-e2e-flow/SKILL.md')
    )
    writeFileSync(
      join(scratch, '.claude/skills/add-e2e-flow/SKILL.md'),
      '# Drifted copy\n',
      'utf8'
    )
    const result = verifyAgentInstructions(scratch)
    assert.equal(result.ok, false)
    assert.ok(
      result.violations.some((v) => v.includes('Mirrored skill drift detected')),
      `Expected mirror drift violation, got: ${result.violations.join('\n')}`
    )
  } finally {
    rmSync(scratch, { recursive: true, force: true })
  }
})
