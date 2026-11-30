import assert from 'node:assert/strict'
import { test } from 'node:test'
import { getPathMatch } from 'next/dist/shared/lib/router/utils/path-match'
import nextConfig from '../next.config'

/** Next applies the first redirect whose source matches, as here. */
async function redirectFor(path: string): Promise<string | undefined> {
  for (const rule of (await nextConfig.redirects?.()) ?? []) {
    const params = getPathMatch(rule.source)(path)
    if (params === false) continue
    return rule.destination.replace(/:(\w+)\*?/g, (_, name: string) => {
      const value = params[name]
      return Array.isArray(value) ? value.join('/') : String(value ?? `:${name}`)
    })
  }
}

const releases = 'https://github.com/PlaybookMediaLLC/shots/releases/download'

test('the Founder Hub updater feed points at the rolling release in this repository', async () => {
  assert.equal(
    await redirectFor('/founder-hub/updater/latest.json'),
    `${releases}/founder-hub-desktop-latest/latest.json`
  )
})

test('APT packages released from this repository resolve to its releases', async () => {
  assert.equal(
    await redirectFor('/apt/pool/founder-hub-v1.6.0/amd64/shots-founder-hub.deb'),
    `${releases}/founder-hub-v1.6.0/shots-founder-hub-linux-x86_64.deb`
  )
  assert.equal(
    await redirectFor('/apt/pool/founder-hub-v1.6.0/arm64/shots-founder-hub.deb'),
    `${releases}/founder-hub-v1.6.0/shots-founder-hub-linux-aarch64.deb`
  )
})

test('APT packages released before the move resolve to the archived repository', async () => {
  assert.equal(
    await redirectFor('/apt/pool/desktop_v1.5.1/amd64/shots-founder-hub.deb'),
    'https://github.com/PlaybookMediaLLC/dante-founder-hub/releases/download/desktop_v1.5.1/shots-founder-hub-linux-x86_64.deb'
  )
})

test('APT metadata is read from founder-hub/ on develop', async () => {
  assert.equal(
    await redirectFor('/apt/dists/stable/InRelease'),
    'https://raw.githubusercontent.com/PlaybookMediaLLC/shots/develop/founder-hub/apps/web/public/apt/dists/stable/InRelease'
  )
})
