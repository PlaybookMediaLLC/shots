#!/usr/bin/env node
// Enforces Next.js production bundle size budgets so accidental heavy imports
// (3D engines, FFmpeg, OCR, ML runtimes) cannot silently bloat client loads.
//
// Usage:
//   node scripts/check-bundle-budget.mjs [path-to-.next-dir]
//
// Works against either a local `npm run build` output (`clients/apps/web/.next`)
// or the standalone production Docker image (`/app/clients/apps/web/.next`).

import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { gzipSync } from 'node:zlib'

/**
 * Default production bundle budgets (bytes, gzipped).
 * Calibrated from measured production builds (2026-12-01 baseline:
 * largest JS 271.1 KiB, root + app/layout initial JS 327.7 KiB across 16 files,
 * total static JS 9001.6 KiB, largest CSS 58.3 KiB, total CSS 97.3 KiB) with
 * modest headroom so real regressions fail fast while ordinary feature work stays green.
 */
export const DEFAULT_BUDGETS = {
  /** Largest single static JS chunk shipped to the browser (gzipped). */
  maxSingleJsChunkGzipBytes: 350 * 1024,
  /** Largest single static CSS file shipped to the browser (gzipped). */
  maxSingleCssChunkGzipBytes: 85 * 1024,
  /** Initial shared framework + root app/layout JS loaded on every page (gzipped). */
  maxRootInitialJsGzipBytes: 420 * 1024,
  /** Total static JS across all chunks (gzipped). */
  maxTotalStaticJsGzipBytes: 10752 * 1024,
  /** Total static CSS across all chunks (gzipped). */
  maxTotalStaticCssGzipBytes: 140 * 1024,
}

/**
 * Heavy runtime markers that must never appear inside the root shared layout
 * chunks loaded on every route.
 */
export const FORBIDDEN_ROOT_CHUNK_MARKERS = [
  { marker: 'ffmpeg-core', reason: 'FFmpeg WASM runtime' },
  { marker: 'tesseract.js', reason: 'Tesseract OCR engine' },
  { marker: 'onnxruntime', reason: 'ONNX ML runtime' },
  { marker: 'pdfjs-dist', reason: 'PDF.js renderer' },
]

function walkFiles(dir) {
  if (!existsSync(dir)) return []
  const out = []
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry)
    const info = statSync(full)
    if (info.isDirectory()) out.push(...walkFiles(full))
    else out.push(full)
  }
  return out
}

function readJsonStrict(file) {
  if (!existsSync(file)) return { data: null, error: `Missing required manifest ${file}` }
  try {
    return { data: JSON.parse(readFileSync(file, 'utf8')), error: null }
  } catch (err) {
    return {
      data: null,
      error: `Failed to parse manifest ${file}: ${err instanceof Error ? err.message : String(err)}`,
    }
  }
}

/**
 * Extracts the JSON manifest object from Next.js 16's
 * `page_client-reference-manifest.js` without evaluating code.
 * Missing file returns `{ data: null, error: null }`; an existing file that
 * fails to parse returns a non-null `error` (fail-closed).
 */
function parseClientReferenceManifest(file) {
  if (!existsSync(file)) return { data: null, error: null }
  const raw = readFileSync(file, 'utf8')
  const marker = 'globalThis.__RSC_MANIFEST['
  const idx = raw.indexOf(marker)
  if (idx === -1) {
    return {
      data: null,
      error: `Failed to parse Next.js RSC manifest ${file}: missing globalThis.__RSC_MANIFEST assignment`,
    }
  }
  const eqIdx = raw.indexOf('=', idx)
  if (eqIdx === -1) {
    return {
      data: null,
      error: `Failed to parse Next.js RSC manifest ${file}: missing '=' after manifest key`,
    }
  }
  const jsonText = raw
    .slice(eqIdx + 1)
    .trim()
    .replace(/;$/, '')
  try {
    const data = JSON.parse(jsonText)
    if (!data || typeof data !== 'object') {
      return { data: null, error: `Next.js RSC manifest ${file} did not contain a JSON object` }
    }
    return { data, error: null }
  } catch (err) {
    return {
      data: null,
      error: `Failed to parse Next.js RSC manifest ${file}: ${err instanceof Error ? err.message : String(err)}`,
    }
  }
}

/**
 * Resolves the root/shared initial JS chunk relative paths (under `.next/`)
 * across Next.js framework bootstrap chunks (`build-manifest.json`) and Next.js 16
 * root `app/layout` chunks (`page_client-reference-manifest.js` +
 * `static/chunks/app/layout-*.js`).
 *
 * @param {string} nextDir
 * @returns {{ chunks: string[], error: string | null }}
 */
export function resolveRootInitialChunks(nextDir) {
  const { data: buildManifest, error } = readJsonStrict(join(nextDir, 'build-manifest.json'))
  if (error || !buildManifest || typeof buildManifest !== 'object') {
    return { chunks: [], error: error ?? 'build-manifest.json did not contain a JSON object' }
  }

  const seen = new Set()
  const add = (entries) => {
    if (!Array.isArray(entries)) return
    for (const entry of entries) {
      if (typeof entry === 'string' && entry.endsWith('.js')) seen.add(entry)
    }
  }

  add(buildManifest.polyfillFiles)
  add(buildManifest.rootMainFiles)

  const layoutFiles = []
  const appChunksDir = join(nextDir, 'static/chunks/app')
  if (existsSync(appChunksDir)) {
    for (const entry of readdirSync(appChunksDir)) {
      if (/^layout-.*\.js$/.test(entry)) {
        layoutFiles.push(`static/chunks/app/${entry}`)
      }
    }
  }

  // Next.js 16 App Router client-reference manifest (present in both `.next`
  // and `.next/standalone/clients/apps/web/.next`). Collect every chunk loaded
  // by client modules attached to the root `app/layout-*` chunk.
  const rscPath = join(nextDir, 'server/app/_not-found/page_client-reference-manifest.js')
  const { data: rscManifest, error: rscError } = parseClientReferenceManifest(rscPath)
  if (rscError) {
    return { chunks: [], error: rscError }
  }
  if (rscManifest?.clientModules && typeof rscManifest.clientModules === 'object') {
    for (const mod of Object.values(rscManifest.clientModules)) {
      const modChunks = Array.isArray(mod?.chunks)
        ? mod.chunks.filter((c) => typeof c === 'string' && c.endsWith('.js'))
        : []
      if (modChunks.some((c) => c.startsWith('static/chunks/app/layout-'))) {
        add(modChunks)
      }
    }
  } else if (layoutFiles.length > 0) {
    // Fail closed when an App Router build emitted app/layout-*.js without a
    // readable RSC client-reference manifest so shared layout vendor chunks
    // can never silently drop out of root budget accounting.
    return {
      chunks: [],
      error: `App Router layout chunk(s) present (${layoutFiles.join(', ')}) but Next.js RSC manifest missing or empty at ${rscPath}`,
    }
  }

  add(layoutFiles)
  return { chunks: [...seen].sort(), error: null }
}

function formatKiB(bytes) {
  return `${(bytes / 1024).toFixed(1)} KiB`
}

/**
 * Measures static JS/CSS chunks and evaluates them against `budgets`.
 *
 * @param {string} nextDir
 * @param {Partial<typeof DEFAULT_BUDGETS>} [overrides]
 */
export function analyzeBundle(nextDir, overrides = {}) {
  const budgets = { ...DEFAULT_BUDGETS, ...overrides }
  const staticDir = join(nextDir, 'static')
  if (!existsSync(staticDir)) {
    throw new Error(`Next.js static output not found at ${staticDir}. Run \`npm run build\` first.`)
  }

  const allFiles = walkFiles(staticDir)
  const jsChunks = []
  const cssChunks = []

  for (const fullPath of allFiles) {
    if (!fullPath.endsWith('.js') && !fullPath.endsWith('.css')) continue
    const raw = readFileSync(fullPath)
    const gzipBytes = gzipSync(raw, { level: 6 }).length
    const rel = relative(nextDir, fullPath).replaceAll('\\', '/')
    const entry = { path: rel, rawBytes: raw.length, gzipBytes }
    if (fullPath.endsWith('.js')) jsChunks.push(entry)
    else cssChunks.push(entry)
  }

  jsChunks.sort((a, b) => b.gzipBytes - a.gzipBytes)
  cssChunks.sort((a, b) => b.gzipBytes - a.gzipBytes)

  const jsByPath = new Map(jsChunks.map((chunk) => [chunk.path, chunk]))
  const { chunks: rootChunkPaths, error: manifestError } = resolveRootInitialChunks(nextDir)
  const missingRootChunks = rootChunkPaths.filter((rel) => !jsByPath.has(rel))
  const rootChunks = rootChunkPaths.map((rel) => jsByPath.get(rel)).filter(Boolean)

  const totalJsGzipBytes = jsChunks.reduce((sum, c) => sum + c.gzipBytes, 0)
  const totalCssGzipBytes = cssChunks.reduce((sum, c) => sum + c.gzipBytes, 0)
  const rootInitialJsGzipBytes = rootChunks.reduce((sum, c) => sum + c.gzipBytes, 0)
  const largestJsChunk = jsChunks[0] ?? null
  const largestCssChunk = cssChunks[0] ?? null

  const violations = []

  if (jsChunks.length === 0) {
    violations.push(`No static JS chunks found under ${staticDir}`)
  }
  if (manifestError) {
    violations.push(manifestError)
  } else if (rootChunks.length === 0) {
    violations.push(
      `No root initial JS chunks resolved from ${join(nextDir, 'build-manifest.json')} (fail-closed: verify Next.js manifest schema)`
    )
  }
  if (missingRootChunks.length > 0) {
    violations.push(
      `Manifest referenced missing root JS chunk(s) not found under ${staticDir}: ${missingRootChunks.join(', ')}`
    )
  }
  if (largestJsChunk && largestJsChunk.gzipBytes > budgets.maxSingleJsChunkGzipBytes) {
    violations.push(
      `Largest JS chunk ${largestJsChunk.path} is ${formatKiB(largestJsChunk.gzipBytes)} gzipped (budget: <= ${formatKiB(budgets.maxSingleJsChunkGzipBytes)})`
    )
  }
  if (largestCssChunk && largestCssChunk.gzipBytes > budgets.maxSingleCssChunkGzipBytes) {
    violations.push(
      `Largest CSS file ${largestCssChunk.path} is ${formatKiB(largestCssChunk.gzipBytes)} gzipped (budget: <= ${formatKiB(budgets.maxSingleCssChunkGzipBytes)})`
    )
  }
  if (rootInitialJsGzipBytes > budgets.maxRootInitialJsGzipBytes) {
    violations.push(
      `Root initial JS (${rootChunks.length} files) is ${formatKiB(rootInitialJsGzipBytes)} gzipped (budget: <= ${formatKiB(budgets.maxRootInitialJsGzipBytes)})`
    )
  }
  if (totalJsGzipBytes > budgets.maxTotalStaticJsGzipBytes) {
    violations.push(
      `Total static JS (${jsChunks.length} files) is ${formatKiB(totalJsGzipBytes)} gzipped (budget: <= ${formatKiB(budgets.maxTotalStaticJsGzipBytes)})`
    )
  }
  if (totalCssGzipBytes > budgets.maxTotalStaticCssGzipBytes) {
    violations.push(
      `Total static CSS (${cssChunks.length} files) is ${formatKiB(totalCssGzipBytes)} gzipped (budget: <= ${formatKiB(budgets.maxTotalStaticCssGzipBytes)})`
    )
  }

  // Ensure heavy lazy-only runtimes never sneak into the root shared chunks.
  for (const chunk of rootChunks) {
    const content = readFileSync(join(nextDir, chunk.path), 'utf8')
    for (const { marker, reason } of FORBIDDEN_ROOT_CHUNK_MARKERS) {
      if (content.includes(marker)) {
        violations.push(
          `Root shared chunk ${chunk.path} contains forbidden heavy runtime marker "${marker}" (${reason})`
        )
      }
    }
  }

  return {
    budgets,
    cssCount: cssChunks.length,
    jsCount: jsChunks.length,
    largestCssChunk,
    largestJsChunk,
    ok: violations.length === 0,
    rootChunkCount: rootChunks.length,
    rootInitialJsGzipBytes,
    topJsChunks: jsChunks.slice(0, 10),
    totalCssGzipBytes,
    totalJsGzipBytes,
    violations,
  }
}

export function formatMarkdownReport(result) {
  const rows = [
    [
      'Largest JS chunk (gzip)',
      result.largestJsChunk ? formatKiB(result.largestJsChunk.gzipBytes) : '0 KiB',
      formatKiB(result.budgets.maxSingleJsChunkGzipBytes),
    ],
    [
      'Root initial JS (gzip)',
      `${formatKiB(result.rootInitialJsGzipBytes)} (${result.rootChunkCount} files)`,
      formatKiB(result.budgets.maxRootInitialJsGzipBytes),
    ],
    [
      'Total static JS (gzip)',
      `${formatKiB(result.totalJsGzipBytes)} (${result.jsCount} files)`,
      formatKiB(result.budgets.maxTotalStaticJsGzipBytes),
    ],
    [
      'Largest CSS file (gzip)',
      result.largestCssChunk ? formatKiB(result.largestCssChunk.gzipBytes) : '0 KiB',
      formatKiB(result.budgets.maxSingleCssChunkGzipBytes),
    ],
    [
      'Total static CSS (gzip)',
      `${formatKiB(result.totalCssGzipBytes)} (${result.cssCount} files)`,
      formatKiB(result.budgets.maxTotalStaticCssGzipBytes),
    ],
  ]
  const lines = [
    '## Production bundle budgets',
    '',
    '| Metric | Measured | Budget |',
    '|---|---|---|',
    ...rows.map(([metric, measured, budget]) => `| ${metric} | ${measured} | <= ${budget} |`),
    '',
    '### Largest JS chunks (gzip)',
    '',
    '| Chunk | Gzip | Raw |',
    '|---|---|---|',
    ...result.topJsChunks.map(
      (chunk) =>
        `| \`${chunk.path}\` | ${formatKiB(chunk.gzipBytes)} | ${formatKiB(chunk.rawBytes)} |`
    ),
  ]
  if (!result.ok) {
    lines.push('', '### Violations', '', ...result.violations.map((v) => `- ${v}`))
  }
  return lines.join('\n')
}

function main() {
  const positional = process.argv.slice(2).filter((arg) => !arg.startsWith('--'))
  const nextDir = resolve(positional[0] ?? '.next')
  const result = analyzeBundle(nextDir)

  console.log(formatMarkdownReport(result))

  if (!result.ok) {
    console.error('\nBundle budget check failed:')
    for (const violation of result.violations) {
      console.error(`  - ${violation}`)
    }
    process.exit(1)
  }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) {
  main()
}
