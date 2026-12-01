import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import test from 'node:test'
import {
  analyzeBundle,
  formatMarkdownReport,
  resolveRootInitialChunks,
} from '../scripts/check-bundle-budget.mjs'

function createSyntheticNextDir(files: Record<string, Buffer | string>): string {
  const dir = mkdtempSync(join(tmpdir(), 'shots-bundle-budget-'))
  for (const [relPath, content] of Object.entries(files)) {
    const full = join(dir, relPath)
    mkdirSync(join(full, '..'), { recursive: true })
    writeFileSync(full, content)
  }
  return dir
}

function makeRscManifest(clientModules: Record<string, { chunks: string[] }>): string {
  return `globalThis.__RSC_MANIFEST=(globalThis.__RSC_MANIFEST||{});globalThis.__RSC_MANIFEST["/_not-found/page"]=${JSON.stringify({ clientModules })};`
}

test('bundle budget resolves framework + Next.js 16 app/layout chunks and passes within limits', (t) => {
  const dir = createSyntheticNextDir({
    'build-manifest.json': JSON.stringify({
      polyfillFiles: ['static/chunks/polyfills.js'],
      rootMainFiles: ['static/chunks/main.js'],
    }),
    'server/app/_not-found/page_client-reference-manifest.js': makeRscManifest({
      layoutMod: {
        chunks: ['static/chunks/vendor-root.js', 'static/chunks/app/layout-abc123.js'],
      },
      notFoundOnlyMod: {
        chunks: ['static/chunks/app/not-found-xyz.js'],
      },
    }),
    'static/chunks/app/layout-abc123.js': 'export const layout = true;\n',
    'static/chunks/app/not-found-xyz.js': 'export const nf = true;\n',
    'static/chunks/main.js': 'export function boot() { return "ok" }\n',
    'static/chunks/polyfills.js': 'export const poly = true;\n',
    'static/chunks/vendor-root.js': 'export const vendor = 1;\n',
    'static/css/app.css': 'body { margin: 0; }\n',
  })
  t.after(() => rmSync(dir, { recursive: true, force: true }))

  const resolved = resolveRootInitialChunks(dir)
  assert.equal(resolved.error, null)
  assert.deepEqual(resolved.chunks, [
    'static/chunks/app/layout-abc123.js',
    'static/chunks/main.js',
    'static/chunks/polyfills.js',
    'static/chunks/vendor-root.js',
  ])

  const result = analyzeBundle(dir, {
    maxRootInitialJsGzipBytes: 10 * 1024,
    maxSingleCssChunkGzipBytes: 10 * 1024,
    maxSingleJsChunkGzipBytes: 10 * 1024,
    maxTotalStaticCssGzipBytes: 10 * 1024,
    maxTotalStaticJsGzipBytes: 20 * 1024,
  })
  assert.equal(result.ok, true)
  assert.deepEqual(result.violations, [])
  assert.equal(result.jsCount, 5)
  assert.equal(result.rootChunkCount, 4)
  assert.equal(result.cssCount, 1)
  assert.match(formatMarkdownReport(result), /Production bundle budgets/)
})

test('bundle budget fails closed when manifests are missing, corrupt, schema-drifted, or reference missing chunks', (t) => {
  const missingManifestDir = createSyntheticNextDir({
    'static/chunks/main.js': 'export const a = 1;\n',
  })
  const corruptManifestDir = createSyntheticNextDir({
    'build-manifest.json': '{not-json',
    'static/chunks/main.js': 'export const a = 1;\n',
  })
  const emptyRootDir = createSyntheticNextDir({
    'build-manifest.json': JSON.stringify({ polyfillFiles: [], rootMainFiles: [] }),
    'static/chunks/main.js': 'export const a = 1;\n',
  })
  const corruptRscDir = createSyntheticNextDir({
    'build-manifest.json': JSON.stringify({ rootMainFiles: ['static/chunks/main.js'] }),
    'server/app/_not-found/page_client-reference-manifest.js': 'window.__CHANGED_SCHEMA__ = {};',
    'static/chunks/app/layout-abc.js': 'export const layout = 1;\n',
    'static/chunks/main.js': 'export const a = 1;\n',
  })
  const missingRscWithLayoutDir = createSyntheticNextDir({
    'build-manifest.json': JSON.stringify({ rootMainFiles: ['static/chunks/main.js'] }),
    'static/chunks/app/layout-abc.js': 'export const layout = 1;\n',
    'static/chunks/main.js': 'export const a = 1;\n',
  })
  const missingRootChunkDir = createSyntheticNextDir({
    'build-manifest.json': JSON.stringify({
      rootMainFiles: ['static/chunks/main.js', 'static/chunks/missing.js'],
    }),
    'static/chunks/main.js': 'export const a = 1;\n',
  })
  t.after(() => {
    for (const d of [
      missingManifestDir,
      corruptManifestDir,
      emptyRootDir,
      corruptRscDir,
      missingRscWithLayoutDir,
      missingRootChunkDir,
    ]) {
      rmSync(d, { recursive: true, force: true })
    }
  })

  assert.equal(analyzeBundle(missingManifestDir).ok, false)
  assert.equal(analyzeBundle(corruptManifestDir).ok, false)
  const emptyResult = analyzeBundle(emptyRootDir)
  assert.equal(emptyResult.ok, false)
  assert.ok(emptyResult.violations.some((v) => v.includes('No root initial JS chunks resolved')))

  const corruptRscResult = analyzeBundle(corruptRscDir)
  assert.equal(corruptRscResult.ok, false)
  assert.ok(corruptRscResult.violations.some((v) => v.includes('RSC manifest')))

  const missingRscResult = analyzeBundle(missingRscWithLayoutDir)
  assert.equal(missingRscResult.ok, false)
  assert.ok(missingRscResult.violations.some((v) => v.includes('RSC manifest missing')))

  const missingChunkResult = analyzeBundle(missingRootChunkDir)
  assert.equal(missingChunkResult.ok, false)
  assert.ok(missingChunkResult.violations.some((v) => v.includes('missing.js')))
})

test('bundle budget fails when JS or CSS chunks exceed configured limits', (t) => {
  // Incompressible bytes guarantee a predictable gzipped size.
  const heavy = randomBytes(16 * 1024).toString('base64')
  const dir = createSyntheticNextDir({
    'build-manifest.json': JSON.stringify({
      rootMainFiles: ['static/chunks/bloated.js'],
    }),
    'static/chunks/bloated.js': heavy,
    'static/css/bloated.css': heavy,
  })
  t.after(() => rmSync(dir, { recursive: true, force: true }))

  const result = analyzeBundle(dir, {
    maxRootInitialJsGzipBytes: 4 * 1024,
    maxSingleCssChunkGzipBytes: 4 * 1024,
    maxSingleJsChunkGzipBytes: 4 * 1024,
    maxTotalStaticCssGzipBytes: 4 * 1024,
    maxTotalStaticJsGzipBytes: 4 * 1024,
  })
  assert.equal(result.ok, false)
  assert.equal(result.violations.length, 5)
  assert.ok(result.violations.some((v) => v.includes('Largest JS chunk')))
  assert.ok(result.violations.some((v) => v.includes('Largest CSS file')))
  assert.ok(result.violations.some((v) => v.includes('Total static CSS')))
})

test('bundle budget blocks forbidden heavy runtimes in Next.js 16 app/layout chunks and CLI exits non-zero', (t) => {
  const dir = createSyntheticNextDir({
    'build-manifest.json': JSON.stringify({
      rootMainFiles: ['static/chunks/main.js'],
    }),
    'server/app/_not-found/page_client-reference-manifest.js': makeRscManifest({
      layoutMod: {
        chunks: ['static/chunks/shared-vendor.js', 'static/chunks/app/layout-deadbeef.js'],
      },
    }),
    'static/chunks/app/layout-deadbeef.js': 'export const layout = 1;\n',
    'static/chunks/main.js': 'export const main = 1;\n',
    'static/chunks/shared-vendor.js':
      'const runtime = "onnxruntime-web-loader"; export default runtime;\n',
  })
  t.after(() => rmSync(dir, { recursive: true, force: true }))

  const result = analyzeBundle(dir)
  assert.equal(result.ok, false)
  assert.ok(result.violations.some((v) => v.includes('onnxruntime')))

  // CLI end-to-end exit code check.
  const cliPath = resolve(process.cwd(), 'scripts/check-bundle-budget.mjs')
  const proc = spawnSync(process.execPath, [cliPath, dir], { encoding: 'utf8' })
  assert.equal(proc.status, 1)
  assert.match(proc.stderr, /onnxruntime/)
})
