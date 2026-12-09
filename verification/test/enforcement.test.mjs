import assert from 'node:assert/strict'
import test from 'node:test'
import { enforceArchitecture, scanSourceForArchViolations } from '../enforce-architecture.mjs'

test('positive control: repository passes all ADR architectural enforcement checks', () => {
  const result = enforceArchitecture()
  assert.equal(result.ok, true, `Unexpected violations:\n${result.violations.join('\n')}`)
  assert.ok(result.filesScanned > 50, `Expected >50 runtime files scanned, got ${result.filesScanned}`)
})

test('negative control (ADR-0002): blocks DB drivers via static import, dynamic import, require, and DATABASE_URL in web & collab-server', () => {
  const badCases = [
    ['clients/apps/web/lib/foo.ts', "import { Pool } from 'pg'\nexport const p = new Pool()"],
    ['clients/apps/web/lib/billing/db.server.ts', "import { Pool } from 'pg'\nexport const p = new Pool()"],
    ['clients/apps/web/app/api/test/route.ts', "const { DATABASE_URL } = process.env"],
    ['clients/apps/web/app/api/x/route.ts', "const db = require('better-sqlite3')"],
    ['clients/apps/web/lib/bar.ts', 'const mod = await import(`@prisma/client`)'],
    ['clients/packages/shots-api-client/src/leak.ts', "import postgres from 'postgres'"],
    ['clients/apps/collab-server/src/leak.ts', "const url = process.env['DATABASE_URL']"],
    ['clients/apps/collab-server/src/pg.ts', "import postgres from 'postgres'"],
  ]
  for (const [file, src] of badCases) {
    const v = scanSourceForArchViolations(file, src)
    assert.ok(v.length > 0 && v[0].includes('ADR-0002'), `Expected ADR-0002 violation for ${file}, got ${v}`)
  }
})

test('negative control (ADR-0001/ADR-0012): blocks duplicate SSRF checkers, duplicate role enums, duplicate campaign transitions, and duplicate billing sigs', () => {
  const dupCases = [
    [
      'clients/apps/web/lib/new-fetcher.ts',
      'function isPrivateIpv4(host: string) { return host.startsWith("10.") }',
      'ADR-0001/ADR-0012',
    ],
    [
      'clients/apps/web/lib/new-drain.ts',
      "const blockedHosts = ['127.0.0.1', 'localhost']",
      'ADR-0001/ADR-0012',
    ],
    [
      'clients/apps/web/lib/auth/rogue-plugin.ts',
      "const r = z.enum(['admin', 'creator', 'approver', 'publisher', 'writer_publisher', 'viewer'])",
      'ADR-0001',
    ],
    [
      'clients/apps/web/lib/tenant/dup-campaign.ts',
      'export const campaignPostTransitions = {}',
      'ADR-0001',
    ],
    [
      'clients/apps/web/lib/billing/dup-sig.ts',
      'export function verifyBillingSignature() { return true }',
      'ADR-0001',
    ],
  ]
  for (const [file, src, expectedAdr] of dupCases) {
    const v = scanSourceForArchViolations(file, src)
    assert.ok(
      v.length > 0 && v[0].includes(expectedAdr),
      `Expected ${expectedAdr} violation for ${file}, got ${JSON.stringify(v)}`
    )
  }
})

test('positive control: canonical owners are permitted to define their own primitives', () => {
  assert.deepEqual(
    scanSourceForArchViolations(
      'clients/apps/web/lib/launch/safe-fetch.ts',
      'function isPrivateIpv4() { return true }'
    ),
    []
  )
  assert.deepEqual(
    scanSourceForArchViolations(
      'clients/apps/web/lib/tenant/campaign-status.ts',
      'export const campaignPostTransitions = {}'
    ),
    []
  )
})

test('negative control (ADR-0001): blocks Go product domain from importing social/ent or httpapi', () => {
  const badGoCases = [
    [
      'server/internal/product/leak.go',
      'package product\nimport "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"\n',
    ],
    [
      'server/internal/product/cycle.go',
      'package product\nimport "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/httpapi"\n',
    ],
  ]
  for (const [file, src] of badGoCases) {
    const v = scanSourceForArchViolations(file, src)
    assert.ok(
      v.length > 0 && v[0].includes('Forbidden Go boundary import'),
      `Expected Go boundary violation for ${file}, got ${JSON.stringify(v)}`
    )
  }
})
