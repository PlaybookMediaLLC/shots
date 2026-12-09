import assert from 'node:assert/strict'
import { test } from 'node:test'
import { getPathMatch } from 'next/dist/shared/lib/router/utils/path-match'
import nextConfig from '../next.config'

interface MatchedRedirect {
  destination: string
  statusCode: number
}

/** Next applies the first redirect whose source matches, as here. */
async function redirectFor(path: string): Promise<MatchedRedirect | undefined> {
  for (const rule of (await nextConfig.redirects?.()) ?? []) {
    const params = getPathMatch(rule.source)(path)
    if (params === false) continue
    const destination = rule.destination.replace(/:(\w+)\*?/g, (_, name: string) => {
      const value = params[name]
      return Array.isArray(value) ? value.join('/') : String(value ?? `:${name}`)
    })
    const statusCode =
      'statusCode' in rule && typeof rule.statusCode === 'number'
        ? rule.statusCode
        : rule.permanent
          ? 308
          : 307
    return { destination, statusCode }
  }
}

const releases = 'https://github.com/PlaybookMediaLLC/shots/releases/download'

test('the /download alias and localized variants permanently redirect (308) to /founder-hub', async () => {
  assert.deepEqual(await redirectFor('/download'), {
    destination: '/founder-hub',
    statusCode: 308,
  })
  assert.deepEqual(await redirectFor('/en/download'), {
    destination: '/founder-hub',
    statusCode: 308,
  })
  assert.deepEqual(await redirectFor('/fr/download'), {
    destination: '/fr/founder-hub',
    statusCode: 308,
  })
  assert.deepEqual(await redirectFor('/download/nightly'), {
    destination: '/founder-hub',
    statusCode: 308,
  })
})

test('platform download aliases resolve to the rolling Founder Hub release assets', async () => {
  assert.deepEqual(await redirectFor('/download/apple-silicon'), {
    destination: `${releases}/founder-hub-desktop-latest/shots-founder-hub-macos-aarch64.dmg`,
    statusCode: 302,
  })
  assert.deepEqual(await redirectFor('/download/apple-intel'), {
    destination: `${releases}/founder-hub-desktop-latest/shots-founder-hub-macos-x86_64.dmg`,
    statusCode: 302,
  })
  assert.deepEqual(await redirectFor('/download/linux-deb'), {
    destination: `${releases}/founder-hub-desktop-latest/shots-founder-hub-linux-x86_64.deb`,
    statusCode: 302,
  })
  assert.deepEqual(await redirectFor('/download/linux-appimage'), {
    destination: `${releases}/founder-hub-desktop-latest/shots-founder-hub-linux-x86_64.AppImage`,
    statusCode: 302,
  })
  assert.deepEqual(await redirectFor('/download/windows'), {
    destination: `${releases}/founder-hub-desktop-latest/shots-founder-hub-windows-x86_64-setup.exe`,
    statusCode: 302,
  })
})

test('the Founder Hub updater feed points at the rolling release in this repository', async () => {
  assert.deepEqual(await redirectFor('/founder-hub/updater/latest.json'), {
    destination: `${releases}/founder-hub-desktop-latest/latest.json`,
    statusCode: 302,
  })
})

test('APT packages released from this repository resolve to its releases', async () => {
  assert.deepEqual(await redirectFor('/apt/pool/founder-hub-v1.6.0/amd64/shots-founder-hub.deb'), {
    destination: `${releases}/founder-hub-v1.6.0/shots-founder-hub-linux-x86_64.deb`,
    statusCode: 302,
  })
  assert.deepEqual(await redirectFor('/apt/pool/founder-hub-v1.6.0/arm64/shots-founder-hub.deb'), {
    destination: `${releases}/founder-hub-v1.6.0/shots-founder-hub-linux-aarch64.deb`,
    statusCode: 302,
  })
})

test('APT packages released before the move resolve to the archived repository', async () => {
  assert.deepEqual(await redirectFor('/apt/pool/desktop_v1.5.1/amd64/shots-founder-hub.deb'), {
    destination:
      'https://github.com/PlaybookMediaLLC/dante-founder-hub/releases/download/desktop_v1.5.1/shots-founder-hub-linux-x86_64.deb',
    statusCode: 302,
  })
  assert.deepEqual(await redirectFor('/apt/pool/desktop_v1.5.1/arm64/shots-founder-hub.deb'), {
    destination:
      'https://github.com/PlaybookMediaLLC/dante-founder-hub/releases/download/desktop_v1.5.1/shots-founder-hub-linux-aarch64.deb',
    statusCode: 302,
  })
})

test('APT metadata and GPG keyring are read from founder-hub/ on develop', async () => {
  assert.deepEqual(await redirectFor('/apt/dists/stable/InRelease'), {
    destination:
      'https://raw.githubusercontent.com/PlaybookMediaLLC/shots/develop/founder-hub/packaging/apt/dists/stable/InRelease',
    statusCode: 302,
  })
  assert.deepEqual(await redirectFor('/apt/shots-founder-hub-archive-keyring.asc'), {
    destination:
      'https://raw.githubusercontent.com/PlaybookMediaLLC/shots/develop/founder-hub/packaging/apt/shots-founder-hub-archive-keyring.asc',
    statusCode: 302,
  })
})
