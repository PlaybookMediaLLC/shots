import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { isBlockedAddressOrHost } from '../lib/launch/safe-fetch'
import { getPlatformApiEnvironment } from '../lib/api/environment'

interface SsrfVector {
  host: string
  blocked: boolean
  reason: string
}

const REPO_ROOT = join(process.cwd(), '../../..')

test('TypeScript safe-fetch matches shared TS<->Go differential SSRF corpus 100%', () => {
  const corpus = JSON.parse(
    readFileSync(join(REPO_ROOT, 'verification/differential/ssrf-vectors.json'), 'utf8')
  ) as { vectors: SsrfVector[] }
  assert.ok(corpus.vectors.length >= 40, 'corpus must contain comprehensive SSRF vectors')
  for (const vector of corpus.vectors) {
    assert.equal(
      isBlockedAddressOrHost(vector.host),
      vector.blocked,
      `SSRF verdict mismatch for ${vector.host} (${vector.reason})`
    )
  }
})

test('CLIENT_IP_SOURCE defaults to proxy when unset and fails closed on typos', () => {
  const prev = process.env.CLIENT_IP_SOURCE
  try {
    delete process.env.CLIENT_IP_SOURCE
    assert.equal(getPlatformApiEnvironment().CLIENT_IP_SOURCE, 'proxy')

    process.env.CLIENT_IP_SOURCE = 'digitalocean'
    assert.equal(getPlatformApiEnvironment().CLIENT_IP_SOURCE, 'digitalocean')

    process.env.CLIENT_IP_SOURCE = 'digital_ocean'
    assert.throws(() => getPlatformApiEnvironment(), /Invalid/)
  } finally {
    if (prev === undefined) delete process.env.CLIENT_IP_SOURCE
    else process.env.CLIENT_IP_SOURCE = prev
  }
})
