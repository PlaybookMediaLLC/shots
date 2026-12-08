#!/usr/bin/env node
// Builds the static cross-module dependency graph across TypeScript (clients/apps/web,
// clients/packages) and Go (server/internal, server/cmd), plus declared cross-language
// mirror edges (TS <-> Go parity files and OpenAPI generation edges).
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, normalize, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = dirname(dirname(fileURLToPath(import.meta.url)))

/** Cross-language edges where changing one side affects the other. */
export const CROSS_LANGUAGE_EDGES = [
  ['clients/apps/web/lib/auth/permissions.ts', 'server/internal/workspaceroles/permissions.go'],
  ['clients/apps/web/lib/auth/api-key-scopes.ts', 'server/internal/product/agent_access.go'],
  ['clients/apps/web/lib/billing/plans.ts', 'server/internal/product/entitlements.go'],
  ['clients/apps/web/lib/billing/plans.ts', 'server/internal/product/quota.go'],
  ['clients/apps/web/lib/billing/plans.ts', 'server/internal/workspaceplan/capacity.go'],
  ['clients/apps/web/lib/tenant/campaign-status.ts', 'server/internal/product/campaign_transitions.go'],
  ['clients/apps/web/lib/tenant/schemas.ts', 'server/internal/shotsapi/openapi.json'],
  ['clients/apps/web/lib/api/contracts/index.ts', 'server/internal/shotsapi/openapi.json'],
  ['server/internal/shotsapi/openapi.json', 'clients/packages/shots-api-client/src/schema.ts'],
  ['server/internal/shotsapi/openapi.json', 'server/internal/shotsapi/shotsapi.go'],
  ['server/internal/shotsapi/shotsapi.go', 'server/internal/mcp/tools.go'],
  ['clients/apps/web/lib/launch/safe-fetch.ts', 'clients/apps/web/lib/screenshot-service.ts'],
  ['clients/apps/web/lib/launch/safe-fetch.ts', 'clients/apps/web/lib/audit/drain-schema.ts'],
]

function walkFiles(dir, exts) {
  const out = []
  if (!existsSync(dir)) return out
  for (const entry of readdirSync(dir)) {
    if (
      entry === 'node_modules' ||
      entry === '.next' ||
      entry === 'dist' ||
      entry === '.git' ||
      entry === 'ent'
    ) {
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
      out.push(...walkFiles(full, exts))
    } else if (exts.some((ext) => entry.endsWith(ext))) {
      out.push(full)
    }
  }
  return out
}

function resolveTsImport(root, fromFile, spec) {
  let candidateBase = null
  if (spec.startsWith('@/')) {
    candidateBase = join(root, 'clients/apps/web', spec.slice(2))
  } else if (spec.startsWith('./') || spec.startsWith('../')) {
    candidateBase = join(dirname(fromFile), spec)
  } else if (spec === 'screenshot-studio-backend-sdk') {
    candidateBase = join(root, 'clients/packages/screenshot-studio-backend-sdk/src/index.ts')
  } else if (spec === 'shots-api-client') {
    candidateBase = join(root, 'clients/packages/shots-api-client/src/index.ts')
  } else {
    return null
  }
  const candidates = [
    candidateBase,
    `${candidateBase}.ts`,
    `${candidateBase}.tsx`,
    `${candidateBase}.mjs`,
    join(candidateBase, 'index.ts'),
    join(candidateBase, 'index.tsx'),
  ]
  for (const c of candidates) {
    if (existsSync(c) && statSync(c).isFile()) {
      return relative(root, normalize(c)).replace(/\\/g, '/')
    }
  }
  return null
}

/**
 * Builds { forward: Map<file, Set<dep>>, reverse: Map<dep, Set<dependent>> }
 * across TypeScript files in clients/apps/web/{lib,app/api} and Go packages in server/internal.
 */
export function buildDependencyGraph(root = ROOT) {
  /** @type {Map<string, Set<string>>} */
  const forward = new Map()
  /** @type {Map<string, Set<string>>} */
  const reverse = new Map()

  const addEdge = (from, to) => {
    if (!from || !to || from === to) return
    if (!forward.has(from)) forward.set(from, new Set())
    forward.get(from).add(to)
    if (!reverse.has(to)) reverse.set(to, new Set())
    reverse.get(to).add(from)
  }

  // 1. TypeScript static imports in web lib & api
  const tsRoots = [
    join(root, 'clients/apps/web/lib'),
    join(root, 'clients/apps/web/app/api'),
    join(root, 'clients/apps/collab-server/src'),
  ]
  const tsImportRe = /(?:from|import)\s+['"]([^'"]+)['"]/g
  for (const dir of tsRoots) {
    for (const full of walkFiles(dir, ['.ts', '.tsx'])) {
      if (full.endsWith('.test.ts') || full.endsWith('.spec.ts')) continue
      const fromRel = relative(root, full).replace(/\\/g, '/')
      const src = readFileSync(full, 'utf8')
      for (const m of src.matchAll(tsImportRe)) {
        const resolved = resolveTsImport(root, full, m[1])
        if (resolved) addEdge(fromRel, resolved)
      }
    }
  }

  // 2. Go package-level imports in server/internal, server/cmd, & server/platformmigrations
  const goPkgFiles = new Map()
  for (const dir of [join(root, 'server/internal'), join(root, 'server/cmd'), join(root, 'server/platformmigrations')]) {
    for (const full of walkFiles(dir, ['.go'])) {
      if (full.endsWith('_test.go') || full.endsWith('.gen.go')) continue
      const rel = relative(root, full).replace(/\\/g, '/')
      const pkg = dirname(rel)
      if (!goPkgFiles.has(pkg)) goPkgFiles.set(pkg, [])
      goPkgFiles.get(pkg).push(rel)
    }
  }
  // Link each Go package node once to its member files (avoids O(|F_a|*|F_b|) Cartesian edge explosion)
  for (const [pkg, files] of goPkgFiles.entries()) {
    for (const rel of files) {
      addEdge(pkg, rel)
      addEdge(rel, pkg)
    }
  }
  const goImportRe = /"github\.com\/PlaybookMediaLLC\/screenshot-studio\/services\/([^"]+)"/g
  for (const [pkg, files] of goPkgFiles.entries()) {
    const importedPkgs = new Set()
    for (const rel of files) {
      const src = readFileSync(join(root, rel), 'utf8')
      for (const m of src.matchAll(goImportRe)) {
        const importedPkg = `server/${m[1]}`
        if (goPkgFiles.has(importedPkg) && importedPkg !== pkg) {
          importedPkgs.add(importedPkg)
          addEdge(rel, importedPkg)
        }
      }
    }
    for (const importedPkg of importedPkgs) {
      addEdge(pkg, importedPkg)
    }
  }

  // 3. Cross-language parity & codegen edges (bidirectional for parity files)
  for (const [a, b] of CROSS_LANGUAGE_EDGES) {
    addEdge(a, b)
    addEdge(b, a)
  }

  return { forward, reverse }
}

/** Given changed files, returns the transitive closure of affected files (including originals). */
export function transitiveDependents(changedFiles, reverseGraph, maxDepth = 6) {
  const visited = new Set(changedFiles)
  const queue = changedFiles.map((file) => ({ file, depth: 0 }))
  let head = 0
  while (head < queue.length) {
    const { file, depth } = queue[head++]
    if (depth >= maxDepth) continue
    const deps = reverseGraph.get(file)
    if (!deps) continue
    for (const next of deps) {
      if (!visited.has(next)) {
        visited.add(next)
        queue.push({ file: next, depth: depth + 1 })
      }
    }
  }
  return visited
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const graph = buildDependencyGraph()
  let edges = 0
  for (const set of graph.forward.values()) edges += set.size
  console.log(
    JSON.stringify(
      {
        nodesWithOutgoing: graph.forward.size,
        nodesWithIncoming: graph.reverse.size,
        totalEdges: edges,
      },
      null,
      2
    )
  )
}
