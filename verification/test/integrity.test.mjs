import assert from 'node:assert/strict'
import { cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import {
  scanDiffForIntegrityWeakening,
  scanTestSourceForWeakening,
  verifyAgentsMdIntegrity,
  verifyAllIntegrity,
} from '../verify-integrity.mjs'

const ROOT = dirname(dirname(dirname(fileURLToPath(import.meta.url))))

test('positive control: repository passes verification and AGENTS.md integrity checks', () => {
  const result = verifyAllIntegrity(ROOT)
  assert.equal(result.ok, true, `Integrity violations:\n${result.violations.join('\n')}`)
})

test('negative control: detects removing or modifying pre-existing AGENTS.md instructions', () => {
  const scratch = mkdtempSync(join(tmpdir(), 'shots-agents-pre-'))
  try {
    cpSync(join(ROOT, 'verification'), join(scratch, 'verification'), { recursive: true })
    const orig = readFileSync(join(ROOT, 'AGENTS.md'), 'utf8')
    // Remove one existing line near the top of AGENTS.md
    const tampered = orig.replace('The fork is the product of record: Shots, the release-readiness platform.\n', '')
    writeFileSync(join(scratch, 'AGENTS.md'), tampered, 'utf8')
    const violations = verifyAgentsMdIntegrity(scratch)
    assert.ok(
      violations.some((v) => v.includes('Pre-existing AGENTS.md content')),
      `Expected pre-existing AGENTS.md modification error, got: ${violations.join('\n')}`
    )
  } finally {
    rmSync(scratch, { recursive: true, force: true })
  }
})

test('negative control: detects removing mandatory verification instructions from AGENTS.md', () => {
  const scratch = mkdtempSync(join(tmpdir(), 'shots-agents-post-'))
  try {
    cpSync(join(ROOT, 'verification'), join(scratch, 'verification'), { recursive: true })
    const baseline = JSON.parse(readFileSync(join(ROOT, 'verification/agents-md-baseline.json'), 'utf8'))
    const origBuf = readFileSync(join(ROOT, 'AGENTS.md'))
    // Keep pre-existing prefix intact, strip appended mandatory section
    writeFileSync(join(scratch, 'AGENTS.md'), origBuf.subarray(0, baseline.originalPrefixBytes))
    const violations = verifyAgentsMdIntegrity(scratch)
    assert.ok(
      violations.some((v) => v.includes('missing mandatory section heading')),
      `Expected missing mandatory section heading error, got: ${violations.join('\n')}`
    )
  } finally {
    rmSync(scratch, { recursive: true, force: true })
  }
})

test('negative control: detects skipped tests, node:test option skips, Go comment-bypass t.Skip, assertionless tests, and all suppression directives in diffs', () => {
  const skipV = scanTestSourceForWeakening(
    'clients/apps/web/test/foo.test.ts',
    "import test from 'node:test'\ntest.skip('bypassed', () => { assert.equal(1, 1) })"
  )
  assert.ok(skipV.some((v) => v.includes('Prohibited test weakening')))

  const optSkipV = scanTestSourceForWeakening(
    'clients/apps/web/test/foo.test.ts',
    "import test from 'node:test'\ntest('bypassed', { skip: true }, () => { assert.equal(1, 1) })"
  )
  assert.ok(optSkipV.some((v) => v.includes('node:test option weakening')))

  const ctxSkipV = scanTestSourceForWeakening(
    'clients/apps/web/test/foo.test.ts',
    "import test from 'node:test'\ntest('bypassed', (t) => {\n  t.skip('nope')\n  assert.equal(1, 1)\n})"
  )
  assert.ok(ctxSkipV.some((v) => v.includes('Prohibited t.skip()')))

  const goCommentBypassV = scanTestSourceForWeakening(
    'server/internal/product/conformance_test.go',
    'package product\n// _TEST_DATABASE_URL comment spoof\nfunc TestX(t *testing.T) { t.Skip("bypass") }\n'
  )
  assert.ok(goCommentBypassV.some((v) => v.includes('unconditional t.Skip()')))

  const emptyV = scanTestSourceForWeakening(
    'clients/apps/web/test/empty.test.ts',
    "import test from 'node:test'\ntest('does nothing', () => { const x = 1; void x })"
  )
  assert.ok(emptyV.some((v) => v.includes('zero assertions')))

  for (const snippet of [
    '+++ b/clients/apps/web/lib/auth/access.ts\n+// eslint-disable-next-line\n',
    '+++ b/clients/apps/web/lib/auth/access.ts\n+// @ts-ignore\n',
    '+++ b/clients/apps/web/lib/auth/access.ts\n+// @ts-nocheck\n',
    '+++ b/clients/apps/web/lib/auth/access.ts\n+// @ts-expect-error\n',
    '+++ b/server/internal/product/credits.go\n+x := 1 //nolint:errcheck\n',
    '+++ b/server/internal/product/credits.go\n+x := 1 // nolint:gosec\n',
  ]) {
    const diffV = scanDiffForIntegrityWeakening(snippet)
    assert.ok(
      diffV.some((v) => v.includes('lint/type suppression')),
      `Expected suppression violation for:\n${snippet}`
    )
  }

  const baselineV = scanDiffForIntegrityWeakening(
    '+++ b/verification/mutation/baseline.json\n+  "minOverallScore": 0.1\n'
  )
  assert.ok(baselineV.some((v) => v.includes('Verification baseline modified')))
})

test('negative control: detects tampering with verification/agents-md-baseline.json', () => {
  const scratch = mkdtempSync(join(tmpdir(), 'shots-agents-base-'))
  try {
    cpSync(join(ROOT, 'verification'), join(scratch, 'verification'), { recursive: true })
    cpSync(join(ROOT, 'AGENTS.md'), join(scratch, 'AGENTS.md'))
    const baselinePath = join(scratch, 'verification/agents-md-baseline.json')
    const baseline = JSON.parse(readFileSync(baselinePath, 'utf8'))
    baseline.originalPrefixSha256 = '0'.repeat(64)
    writeFileSync(baselinePath, JSON.stringify(baseline, null, 2))
    const violations = verifyAgentsMdIntegrity(scratch)
    assert.ok(
      violations.some((v) => v.includes('agents-md-baseline.json was tampered with')),
      `Expected baseline tamper violation, got: ${violations.join('\n')}`
    )
  } finally {
    rmSync(scratch, { recursive: true, force: true })
  }
})
