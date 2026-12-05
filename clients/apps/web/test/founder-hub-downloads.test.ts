import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import sitemap from '../app/sitemap'
import { findAgentPage } from '../lib/agents/site-content'
import { needsSignIn } from '../lib/auth/sign-in-gate'
import {
  detectClientDevice,
  detectedDeviceSchema,
  downloadArtifactSchema,
  downloadsForPlatform,
  formatReleaseDate,
  FOUNDER_HUB_DOWNLOAD_BASE,
  FOUNDER_HUB_DOWNLOADS,
  FOUNDER_HUB_FALLBACK_VERSION,
  FOUNDER_HUB_LATEST_JSON_URL,
  FOUNDER_HUB_SHA256SUMS_URL,
  getFounderHubReleaseMeta,
  LINUX_INSTALL_SNIPPETS,
  platformTabForDevice,
  primaryArtifactForDevice,
} from '../lib/marketing/founder-hub-downloads'
import { PLATFORM_PAGES, platformPagePathSchema } from '../lib/marketing/platform-pages'
import { followsTheme } from '../lib/settings/appearance'

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../..')

test('Founder Hub download catalog validates cleanly and matches the release build workflow', () => {
  const workflowPath = path.join(REPO_ROOT, '.github/workflows/founder-hub-desktop-build.yml')
  const workflowSource = readFileSync(workflowPath, 'utf8')

  const seenIds = new Set<string>()
  for (const item of FOUNDER_HUB_DOWNLOADS) {
    const parsed = downloadArtifactSchema.safeParse(item)
    assert.equal(parsed.success, true, `Artifact ${item.id} failed schema validation`)
    assert.equal(seenIds.has(item.id), false, `Duplicate artifact id: ${item.id}`)
    seenIds.add(item.id)

    if (item.available) {
      assert.ok(item.url, `Available artifact ${item.id} must have a download URL`)
      if (item.filename) {
        assert.equal(item.url, `${FOUNDER_HUB_DOWNLOAD_BASE}/${item.filename}`)
        assert.equal(item.checksumUrl, `${FOUNDER_HUB_DOWNLOAD_BASE}/${item.filename}.sha256`)
      }
    } else {
      assert.equal(item.url, null, `Unavailable artifact ${item.id} must not expose a dead URL`)
      assert.equal(item.checksumUrl, null)
    }
  }

  // Verify the release build workflow declares the exact artifact naming patterns we link to.
  for (const token of [
    'shots-founder-hub-macos-',
    'aarch64',
    'x86_64',
    'shots-founder-hub-windows-x86_64-setup.exe',
    'shots-founder-hub-linux-',
  ]) {
    assert.ok(
      workflowSource.includes(token),
      `Expected ${token} in .github/workflows/founder-hub-desktop-build.yml`
    )
  }

  assert.deepEqual(
    downloadsForPlatform('macos').map((a) => a.filename),
    ['shots-founder-hub-macos-aarch64.dmg', 'shots-founder-hub-macos-x86_64.dmg']
  )
  assert.deepEqual(
    downloadsForPlatform('windows').map((a) => a.filename),
    ['shots-founder-hub-windows-x86_64-setup.exe']
  )
  assert.deepEqual(
    downloadsForPlatform('linux').map((a) => a.filename),
    [
      'shots-founder-hub-linux-x86_64.AppImage',
      'shots-founder-hub-linux-x86_64.deb',
      'shots-founder-hub-linux-aarch64.AppImage',
      'shots-founder-hub-linux-aarch64.deb',
      null,
    ]
  )
  assert.ok(
    existsSync(path.join(REPO_ROOT, 'founder-hub/packaging/aur/shots-founder-hub-bin/PKGBUILD')),
    'Arch PKGBUILD referenced by /founder-hub must exist in the repository'
  )

  const mobile = downloadsForPlatform('mobile')
  assert.deepEqual(
    mobile.map((a) => a.id),
    ['ios-app-store', 'android-play-store']
  )
  assert.ok(mobile.every((a) => !a.available))

  const aptSnippet = LINUX_INSTALL_SNIPPETS.find((s) => s.id === 'apt')
  assert.ok(aptSnippet, 'APT snippet must exist')
  assert.ok(aptSnippet.command.includes('https://shots.playbookmedia.io/apt'))
  assert.ok(aptSnippet.command.includes('shots-founder-hub-archive-keyring.asc'))
})

test('detectClientDevice, platformTabForDevice, and primaryArtifactForDevice cover every OS and edge case', () => {
  // Every supported detected device resolves to a valid tab and an available primary desktop build.
  for (const device of detectedDeviceSchema.options) {
    const tab = platformTabForDevice(device)
    assert.ok(['macos', 'windows', 'linux', 'mobile'].includes(tab))
    const primary = primaryArtifactForDevice(device)
    assert.equal(primary.available, true)
    assert.ok(primary.url)
  }

  // macOS Apple Silicon (Client Hints & Safari default)
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36',
      architecture: 'arm',
    }),
    'macos-arm64'
  )
  assert.equal(
    detectClientDevice({
      userAgent:
        'Mozilla/5.0 (Macintosh; Intel Mac OS X 15_0) AppleWebKit/605.1.15 Safari/605.1.15',
      webglRenderer: 'Apple GPU',
      maxTouchPoints: 1,
    }),
    'macos-arm64'
  )

  // macOS Intel (Client Hints, Intel GPU, AMD Radeon GPU, NVIDIA GPU)
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36',
      architecture: 'x86',
    }),
    'macos-x64'
  )
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15',
      webglRenderer: 'Intel(R) Iris(TM) Plus Graphics 645',
    }),
    'macos-x64'
  )
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15',
      webglRenderer: 'AMD Radeon Pro 5500M OpenGL Engine',
    }),
    'macos-x64'
  )

  // Windows (UA & platform)
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36',
    }),
    'windows-x64'
  )
  assert.equal(detectClientDevice({ userAgent: '', platform: 'Win32' }), 'windows-x64')
  assert.equal(platformTabForDevice('windows-x64'), 'windows')
  assert.equal(primaryArtifactForDevice('windows-x64').id, 'windows-x64')

  // Linux x64 and ARM64 (UA, Client Hints, platform)
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36',
    }),
    'linux-x64'
  )
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (X11; Linux aarch64) AppleWebKit/537.36',
    }),
    'linux-arm64'
  )
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36',
      architecture: 'arm',
    }),
    'linux-arm64'
  )
  assert.equal(
    detectClientDevice({ userAgent: 'Mozilla/5.0', platform: 'Linux aarch64' }),
    'linux-arm64'
  )
  assert.equal(platformTabForDevice('linux-arm64'), 'linux')
  assert.equal(primaryArtifactForDevice('linux-arm64').id, 'linux-arm64-appimage')

  // Mobile: iPhone, iPad, iPod, iPadOS desktop-mode UA, Android
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15',
    }),
    'ios'
  )
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15',
      maxTouchPoints: 5,
    }),
    'ios'
  )
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36',
    }),
    'android'
  )
  assert.equal(platformTabForDevice('ios'), 'mobile')
  assert.equal(platformTabForDevice('android'), 'mobile')

  // Unsupported / unrecognized UAs return null instead of falsely claiming a Mac match.
  assert.equal(
    detectClientDevice({
      userAgent: 'Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36',
    }),
    null
  )
  assert.equal(detectClientDevice({ userAgent: '' }), null)
})

test('getFounderHubReleaseMeta validates semver/dates, passes timeout signal, and degrades safely', async () => {
  let capturedUrl = ''
  let capturedInit: RequestInit | undefined
  const live = await getFounderHubReleaseMeta(async (url, init) => {
    capturedUrl = String(url)
    capturedInit = init
    return new Response(
      JSON.stringify({
        version: '1.8.2',
        pub_date: '2026-12-05T06:05:42Z',
      }),
      { status: 200, headers: { 'Content-Type': 'application/json' } }
    )
  })
  assert.equal(capturedUrl, FOUNDER_HUB_LATEST_JSON_URL)
  assert.equal((capturedInit?.headers as Record<string, string>)?.Accept, 'application/json')
  assert.ok(capturedInit?.signal instanceof AbortSignal)
  assert.equal(live.version, '1.8.2')
  assert.equal(live.publishedDate, 'Dec 5, 2026')
  assert.equal(live.checksumsUrl, FOUNDER_HUB_SHA256SUMS_URL)

  // Missing or malformed pub_date keeps the valid live version with null publishedDate.
  const noDate = await getFounderHubReleaseMeta(async () => {
    return new Response(JSON.stringify({ version: '1.9.0-beta.1', pub_date: '1' }), {
      status: 200,
    })
  })
  assert.equal(noDate.version, '1.9.0-beta.1')
  assert.equal(noDate.publishedDate, null)

  // XSS / script-tag or whitespace version is rejected by semver validation and falls back safely.
  const xssAttempt = await getFounderHubReleaseMeta(async () => {
    return new Response(JSON.stringify({ version: '1.8.0</script><script>alert(1)</script>' }), {
      status: 200,
    })
  })
  assert.equal(xssAttempt.version, FOUNDER_HUB_FALLBACK_VERSION)

  const whitespaceVersion = await getFounderHubReleaseMeta(async () => {
    return new Response(JSON.stringify({ version: '   ' }), { status: 200 })
  })
  assert.equal(whitespaceVersion.version, FOUNDER_HUB_FALLBACK_VERSION)

  // HTTP 500, HTML 200 gateway error, and network failures all degrade cleanly.
  const onError = await getFounderHubReleaseMeta(async () => new Response('down', { status: 500 }))
  assert.equal(onError.version, FOUNDER_HUB_FALLBACK_VERSION)
  assert.equal(onError.publishedDate, null)

  const onHtml = await getFounderHubReleaseMeta(
    async () => new Response('<html>502 Bad Gateway</html>', { status: 200 })
  )
  assert.equal(onHtml.version, FOUNDER_HUB_FALLBACK_VERSION)

  const onThrow = await getFounderHubReleaseMeta(async () => {
    throw new Error('network unreachable')
  })
  assert.equal(onThrow.version, FOUNDER_HUB_FALLBACK_VERSION)

  // formatReleaseDate edge cases
  assert.equal(formatReleaseDate(undefined), null)
  assert.equal(formatReleaseDate(''), null)
  assert.equal(formatReleaseDate('1'), null)
  assert.equal(formatReleaseDate('not-a-date'), null)
  assert.equal(formatReleaseDate('2026-12-05T06:05:42Z'), 'Dec 5, 2026')
})

test('/founder-hub is registered as a public dark-theme platform page in sitemap and agent docs', () => {
  assert.equal(platformPagePathSchema.safeParse('/founder-hub').success, true)
  const page = PLATFORM_PAGES['/founder-hub']
  assert.ok(page, '/founder-hub must be registered in PLATFORM_PAGES')
  assert.equal(page.label, 'Founder Hub')
  assert.equal(
    page.title.includes('Shots'),
    false,
    'PlatformPage.title must omit the brand because root layout appends "| Shots"'
  )
  assert.equal(needsSignIn('/founder-hub'), false)
  assert.equal(followsTheme('/founder-hub'), false)
  assert.ok(findAgentPage('/founder-hub'), '/founder-hub must resolve for agent Markdown requests')
  assert.ok(
    sitemap().some((entry) => entry.url === 'https://shots.playbookmedia.io/founder-hub'),
    '/founder-hub must appear in sitemap.xml'
  )
})
