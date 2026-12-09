#!/usr/bin/env node
// Executable architectural law enforcement translating ADRs 0001, 0002, 0011, 0012,
// and 0013 into deterministic checks with clear remediation messages.
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = dirname(dirname(fileURLToPath(import.meta.url)))

function walkCodeFiles(root, relDir, exts) {
  const fullDir = join(root, relDir)
  if (!existsSync(fullDir)) return []
  const stRoot = statSync(fullDir)
  if (stRoot.isFile()) {
    return exts.some((ext) => relDir.endsWith(ext)) ? [relDir] : []
  }
  const found = []
  function walk(dir) {
    for (const entry of readdirSync(dir)) {
      if (
        entry === 'node_modules' ||
        entry === '.next' ||
        entry === 'dist' ||
        entry === '.git' ||
        entry === 'public'
      ) {
        continue
      }
      const full = join(dir, entry)
      const st = statSync(full)
      if (st.isDirectory()) {
        walk(full)
      } else if (exts.some((ext) => entry.endsWith(ext))) {
        found.push(relative(root, full).replace(/\\/g, '/'))
      }
    }
  }
  walk(fullDir)
  return found
}

/**
 * Inspects a single source file for ADR violations. Exported for negative-control unit testing.
 *
 * @param {string} relPath
 * @param {string} source
 * @returns {string[]}
 */
export function scanSourceForArchViolations(relPath, source) {
  /** @type {string[]} */
  const violations = []
  // Strictly exempt ONLY actual test directories/files — never .server.ts production files or /api/test/ routes!
  const isTest =
    relPath.startsWith('clients/apps/web/test/') ||
    relPath.endsWith('.test.ts') ||
    relPath.endsWith('.test.tsx') ||
    relPath.endsWith('.spec.ts') ||
    relPath.endsWith('_test.go')

  if (isTest) return violations

  // ADR-0002: Extended DB-driver & DATABASE_URL boundary across web, packages, middleware/proxy, AND collab-server
  if (
    relPath.startsWith('clients/apps/web/app/') ||
    relPath.startsWith('clients/apps/web/lib/') ||
    relPath.startsWith('clients/apps/web/components/') ||
    relPath === 'clients/apps/web/proxy.ts' ||
    relPath === 'clients/apps/web/middleware.ts' ||
    relPath.startsWith('clients/apps/collab-server/src/') ||
    relPath.startsWith('clients/packages/')
  ) {
    const dbDriverRe =
      /(?:from|import\s*\(|require\s*\(|createRequire\s*\([^)]*\)\s*\()\s*['"`](?:pg|postgres|mysql2|better-sqlite3|drizzle-orm|kysely|@prisma\/client|@neondatabase\/serverless|@planetscale\/database|@\/lib\/db)['"`]/g
    for (const m of source.matchAll(dbDriverRe)) {
      const line = source.slice(0, m.index).split('\n').length
      violations.push(
        `[ADR-0002] ${relPath}:${line}: Forbidden database driver import (${m[0]}) — web, packages, and collab-server must never touch the database; call Go via lib/backend/sdk.ts`
      )
    }
    const dbEnvRe =
      /process\.env(?:\.|\[\s*['"`])(DATABASE_URL|DIRECT_URL|DATABASE_POOL_URL)|\b(?:DATABASE_URL|DIRECT_URL|DATABASE_POOL_URL)\b[^;\n]*=\s*process\.env\b|\{[^}\n]*\b(DATABASE_URL|DIRECT_URL|DATABASE_POOL_URL)\b[^}\n]*\}\s*=\s*process\.env\b/g
    for (const m of source.matchAll(dbEnvRe)) {
      const line = source.slice(0, m.index).split('\n').length
      const envName = m[1] ?? m[2] ?? 'DATABASE_URL'
      violations.push(
        `[ADR-0002] ${relPath}:${line}: Forbidden database env access (${envName}) — persistence belongs exclusively in server/`
      )
    }
  }

  const isWebCode =
    relPath.startsWith('clients/apps/web/lib/') || relPath.startsWith('clients/apps/web/app/')

  // ADR-0001 & ADR-0012: Ban duplicate private-IPv4/IPv6 SSRF checkers outside canonical owners
  if (isWebCode && relPath !== 'clients/apps/web/lib/launch/safe-fetch.ts') {
    const dupSsrfRe = /\bfunction\s+isPrivateIpv[46]\b|\bblockedHosts\s*=\s*\[[^\]]*127\.0\.0\.1[^\]]*\]/g
    for (const m of source.matchAll(dupSsrfRe)) {
      const line = source.slice(0, m.index).split('\n').length
      violations.push(
        `[ADR-0001/ADR-0012] ${relPath}:${line}: Duplicate SSRF IP/host checker (${m[0].slice(0, 60)}) — import isBlockedAddressOrHost or isPublicAddress from @/lib/launch/safe-fetch`
      )
    }
  }

  // ADR-0001: Ban duplicate assignable organization role enums in web auth/workspace/app modules
  if (
    (relPath.startsWith('clients/apps/web/lib/auth/') ||
      relPath.startsWith('clients/apps/web/lib/workspace/') ||
      relPath.startsWith('clients/apps/web/app/')) &&
    relPath !== 'clients/apps/web/lib/auth/permissions.ts'
  ) {
    const dupRoleEnumRe =
      /z\.enum\(\s*\[\s*['"]admin['"][\s\S]{0,160}['"]writer_publisher['"][\s\S]{0,80}\]\s*\)/g
    for (const m of source.matchAll(dupRoleEnumRe)) {
      const line = source.slice(0, m.index).split('\n').length
      violations.push(
        `[ADR-0001] ${relPath}:${line}: Duplicate assignable role z.enum([...]) — import assignableOrganizationRoles from @/lib/auth/permissions`
      )
    }
  }

  // ADR-0001: Ban duplicate campaign status transition tables outside canonical owner
  if (isWebCode && relPath !== 'clients/apps/web/lib/tenant/campaign-status.ts') {
    const dupTransitionRe = /\b(?:const|export\s+const)\s+campaign(?:Post|Status)Transitions\b/g
    for (const m of source.matchAll(dupTransitionRe)) {
      const line = source.slice(0, m.index).split('\n').length
      violations.push(
        `[ADR-0001] ${relPath}:${line}: Duplicate campaign transition table (${m[0]}) — import from @/lib/tenant/campaign-status`
      )
    }
  }

  // ADR-0001: Ban duplicate billing HMAC signature verification outside canonical owner
  if (
    isWebCode &&
    relPath !== 'clients/apps/web/lib/billing/signature.ts' &&
    relPath !== 'clients/apps/web/lib/tenant/webhook-security.ts'
  ) {
    const dupBillingSigRe = /\bfunction\s+verifyBillingSignature\b/g
    for (const m of source.matchAll(dupBillingSigRe)) {
      const line = source.slice(0, m.index).split('\n').length
      violations.push(
        `[ADR-0001] ${relPath}:${line}: Duplicate verifyBillingSignature — import from @/lib/billing/signature`
      )
    }
  }

  // ADR-0001 / Boundaries: Go product domain must not import social Ent schema or httpapi transport
  if (relPath.startsWith('server/internal/product/') && relPath.endsWith('.go')) {
    const forbiddenGoImportRe =
      /"[^"\n]*\/(?:services|server)\/internal\/(social\/ent(?:\/[^"\n]*)?|httpapi(?:\/[^"\n]*)?)"/g
    for (const m of source.matchAll(forbiddenGoImportRe)) {
      const line = source.slice(0, m.index).split('\n').length
      violations.push(
        `[ADR-0001] ${relPath}:${line}: Forbidden Go boundary import (${m[0]}) — product domain must not import social/ent or httpapi`
      )
    }
  }

  return violations
}

export function enforceArchitecture(root = ROOT) {
  const violations = []

  const tsScanTargets = [
    'clients/apps/web/app',
    'clients/apps/web/lib',
    'clients/apps/web/components',
    'clients/apps/web/proxy.ts',
    'clients/apps/web/middleware.ts',
    'clients/apps/collab-server/src',
    'clients/packages',
  ]
  let filesScanned = 0
  for (const target of tsScanTargets) {
    for (const rel of walkCodeFiles(root, target, ['.ts', '.tsx', '.js', '.mjs'])) {
      filesScanned++
      const src = readFileSync(join(root, rel), 'utf8')
      violations.push(...scanSourceForArchViolations(rel, src))
    }
  }

  for (const rel of walkCodeFiles(root, 'server/internal/product', ['.go'])) {
    if (rel.endsWith('_test.go') || rel.includes('/ent/')) continue
    filesScanned++
    const src = readFileSync(join(root, rel), 'utf8')
    violations.push(...scanSourceForArchViolations(rel, src))
  }

  return {
    ok: violations.length === 0,
    filesScanned,
    violations,
  }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const result = enforceArchitecture()
  if (process.argv.includes('--json')) {
    console.log(JSON.stringify(result, null, 2))
  } else {
    console.log(
      `Architectural enforcement: ${result.ok ? 'PASS' : 'FAIL'} (${result.filesScanned} runtime files scanned, ${result.violations.length} violation(s))`
    )
    for (const v of result.violations) {
      console.error(`  - ${v}`)
    }
  }
  if (!result.ok) process.exit(1)
}
