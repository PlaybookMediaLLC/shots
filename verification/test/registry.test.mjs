import assert from 'node:assert/strict'
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { validateRegistries } from '../validate-registry.mjs'

const ROOT = dirname(dirname(dirname(fileURLToPath(import.meta.url))))

test('positive control: canonical registries pass validation with zero unregistered critical files', () => {
  const result = validateRegistries(ROOT)
  assert.equal(result.ok, true, `Registry validation failed:\n${result.errors.join('\n')}`)
  assert.ok(result.stats.goldenPaths >= 14)
  assert.ok(result.stats.invariants >= 16)
  assert.ok(result.stats.specifications >= 4)
  assert.equal(result.stats.unregisteredCriticalFiles, 0)
})

test('negative control: detects unregistered critical billing route and duplicate canonical ownership', () => {
  const scratch = mkdtempSync(join(tmpdir(), 'shots-reg-test-'))
  try {
    // Minimal copy of verification registries plus stubbed files for negative control
    cpSync(join(ROOT, 'verification'), join(scratch, 'verification'), { recursive: true })
    const gpDoc = JSON.parse(readFileSync(join(scratch, 'verification/golden-paths.json'), 'utf8'))
    // Inject an unregistered critical route matching criticalDiscoveryGlobs
    const rogueRoute = join(scratch, 'clients/apps/web/app/api/billing/unregistered-charge/route.ts')
    mkdirSync(dirname(rogueRoute), { recursive: true })
    writeFileSync(rogueRoute, 'export async function POST() {}', 'utf8')
    // Inject duplicate canonical owner between GP-01 and GP-02
    gpDoc.goldenPaths[1].canonicalImplementation.push(gpDoc.goldenPaths[0].canonicalImplementation[0])
    writeFileSync(join(scratch, 'verification/golden-paths.json'), JSON.stringify(gpDoc, null, 2))

    const result = validateRegistries(scratch)
    assert.equal(result.ok, false)
    assert.ok(
      result.errors.some((e) => e.includes('Unregistered critical implementation file') && e.includes('unregistered-charge/route.ts')),
      `Expected unregistered critical path error, got: ${result.errors.join('\n')}`
    )
    assert.ok(
      result.errors.some((e) => e.includes('Duplicate canonicalImplementation ownership')),
      `Expected duplicate ownership error, got: ${result.errors.join('\n')}`
    )
  } finally {
    rmSync(scratch, { recursive: true, force: true })
  }
})
