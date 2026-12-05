import { z } from 'zod'
import { SITE_URL } from '@/lib/seo/metadata'

/**
 * Rolling GitHub prerelease that always carries the newest stable Shots Founder
 * Hub desktop installers (`.github/workflows/founder-hub-release.yml`).
 */
export const FOUNDER_HUB_DOWNLOAD_BASE =
  'https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-desktop-latest'

export const FOUNDER_HUB_RELEASES_URL = 'https://github.com/PlaybookMediaLLC/shots/releases'
export const FOUNDER_HUB_SHA256SUMS_URL = `${FOUNDER_HUB_DOWNLOAD_BASE}/SHA256SUMS`
export const FOUNDER_HUB_LATEST_JSON_URL = `${FOUNDER_HUB_DOWNLOAD_BASE}/latest.json`
export const FOUNDER_HUB_ARCH_PKGBUILD_URL =
  'https://github.com/PlaybookMediaLLC/shots/tree/main/founder-hub/packaging/aur/shots-founder-hub-bin'

export const FOUNDER_HUB_FALLBACK_VERSION = '1.7.0'

const SEMVER_PATTERN = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/
const ISO_DATE_PREFIX_PATTERN = /^\d{4}-\d{2}-\d{2}(?:[T\s].*)?$/

/** High-level platform tab in the download switcher. */
export const downloadPlatformTabSchema = z.enum(['macos', 'windows', 'linux', 'mobile'])
export type DownloadPlatformTab = z.infer<typeof downloadPlatformTabSchema>

/** Specific detected device & architecture target for the primary download CTA. */
export const detectedDeviceSchema = z.enum([
  'macos-arm64',
  'macos-x64',
  'windows-x64',
  'linux-x64',
  'linux-arm64',
  'ios',
  'android',
])
export type DetectedDevice = z.infer<typeof detectedDeviceSchema>

/** Single downloadable build or package target. */
export const downloadArtifactSchema = z.object({
  id: z.string().min(1),
  platform: downloadPlatformTabSchema,
  label: z.string().min(1),
  shortLabel: z.string().min(1),
  architecture: z.string().min(1),
  format: z.string().min(1),
  requirements: z.string().min(1),
  filename: z.string().nullable(),
  url: z.string().url().nullable(),
  checksumUrl: z.string().url().nullable(),
  badge: z.string().nullable(),
  available: z.boolean(),
  externalActionLabel: z.string().nullable().default(null),
})
export type DownloadArtifact = z.infer<typeof downloadArtifactSchema>

/** Live release metadata returned by `founder-hub-desktop-latest/latest.json`. */
export const founderHubLatestFeedSchema = z.object({
  version: z.string().trim().max(32).regex(SEMVER_PATTERN),
  notes: z.string().optional(),
  pub_date: z.string().optional(),
})

export interface FounderHubReleaseMeta {
  version: string
  publishedDate: string | null
  releasesUrl: string
  checksumsUrl: string
}

function stableAssetUrl(filename: string): string {
  return `${FOUNDER_HUB_DOWNLOAD_BASE}/${filename}`
}

/** Complete catalog of Shots Founder Hub builds across every desktop and mobile device. */
export const FOUNDER_HUB_DOWNLOADS: readonly DownloadArtifact[] = [
  {
    id: 'macos-arm64',
    platform: 'macos',
    label: 'macOS (Apple Silicon)',
    shortLabel: 'Apple Silicon',
    architecture: 'Apple Silicon (M1–M4)',
    format: 'DMG',
    requirements: 'macOS 15 or later',
    filename: 'shots-founder-hub-macos-aarch64.dmg',
    url: stableAssetUrl('shots-founder-hub-macos-aarch64.dmg'),
    checksumUrl: stableAssetUrl('shots-founder-hub-macos-aarch64.dmg.sha256'),
    badge: 'Signed & Notarized',
    available: true,
    externalActionLabel: null,
  },
  {
    id: 'macos-x64',
    platform: 'macos',
    label: 'macOS (Intel)',
    shortLabel: 'Intel',
    architecture: 'Intel (x86_64)',
    format: 'DMG',
    requirements: 'macOS 15 or later',
    filename: 'shots-founder-hub-macos-x86_64.dmg',
    url: stableAssetUrl('shots-founder-hub-macos-x86_64.dmg'),
    checksumUrl: stableAssetUrl('shots-founder-hub-macos-x86_64.dmg.sha256'),
    badge: 'Signed & Notarized',
    available: true,
    externalActionLabel: null,
  },
  {
    id: 'windows-x64',
    platform: 'windows',
    label: 'Windows (x64)',
    shortLabel: 'Windows x64',
    architecture: '64-bit Intel / AMD',
    format: 'EXE',
    requirements: 'Windows 10 or 11 (64-bit)',
    filename: 'shots-founder-hub-windows-x86_64-setup.exe',
    url: stableAssetUrl('shots-founder-hub-windows-x86_64-setup.exe'),
    checksumUrl: stableAssetUrl('shots-founder-hub-windows-x86_64-setup.exe.sha256'),
    badge: 'Beta',
    available: true,
    externalActionLabel: null,
  },
  {
    id: 'linux-x64-appimage',
    platform: 'linux',
    label: 'Linux AppImage (x64)',
    shortLabel: 'AppImage · x64',
    architecture: 'Intel / AMD 64-bit',
    format: 'AppImage',
    requirements: 'Portable · Most distros',
    filename: 'shots-founder-hub-linux-x86_64.AppImage',
    url: stableAssetUrl('shots-founder-hub-linux-x86_64.AppImage'),
    checksumUrl: stableAssetUrl('shots-founder-hub-linux-x86_64.AppImage.sha256'),
    badge: 'Beta',
    available: true,
    externalActionLabel: null,
  },
  {
    id: 'linux-x64-deb',
    platform: 'linux',
    label: 'Linux Debian / Ubuntu (x64)',
    shortLabel: 'Debian / Ubuntu · x64',
    architecture: 'Intel / AMD 64-bit',
    format: 'DEB',
    requirements: 'Debian, Ubuntu & derivatives',
    filename: 'shots-founder-hub-linux-x86_64.deb',
    url: stableAssetUrl('shots-founder-hub-linux-x86_64.deb'),
    checksumUrl: stableAssetUrl('shots-founder-hub-linux-x86_64.deb.sha256'),
    badge: 'Beta',
    available: true,
    externalActionLabel: null,
  },
  {
    id: 'linux-arm64-appimage',
    platform: 'linux',
    label: 'Linux AppImage (ARM64)',
    shortLabel: 'AppImage · ARM64',
    architecture: '64-bit ARM (aarch64)',
    format: 'AppImage',
    requirements: 'Portable · ARM64 distros',
    filename: 'shots-founder-hub-linux-aarch64.AppImage',
    url: stableAssetUrl('shots-founder-hub-linux-aarch64.AppImage'),
    checksumUrl: stableAssetUrl('shots-founder-hub-linux-aarch64.AppImage.sha256'),
    badge: 'Beta',
    available: true,
    externalActionLabel: null,
  },
  {
    id: 'linux-arm64-deb',
    platform: 'linux',
    label: 'Linux Debian / Ubuntu (ARM64)',
    shortLabel: 'Debian / Ubuntu · ARM64',
    architecture: '64-bit ARM (aarch64)',
    format: 'DEB',
    requirements: 'Debian / Ubuntu on ARM64',
    filename: 'shots-founder-hub-linux-aarch64.deb',
    url: stableAssetUrl('shots-founder-hub-linux-aarch64.deb'),
    checksumUrl: stableAssetUrl('shots-founder-hub-linux-aarch64.deb.sha256'),
    badge: 'Beta',
    available: true,
    externalActionLabel: null,
  },
  {
    id: 'linux-arch-pkgbuild',
    platform: 'linux',
    label: 'Arch Linux',
    shortLabel: 'Arch Linux',
    architecture: 'x64 & ARM64',
    format: 'PKGBUILD',
    requirements: 'Arch & Arch-based distros',
    filename: null,
    url: FOUNDER_HUB_ARCH_PKGBUILD_URL,
    checksumUrl: null,
    badge: 'Beta',
    available: true,
    externalActionLabel: 'View PKGBUILD',
  },
  {
    id: 'ios-app-store',
    platform: 'mobile',
    label: 'iOS & iPadOS',
    shortLabel: 'iOS & iPadOS',
    architecture: 'iPhone & iPad',
    format: 'App Store',
    requirements: 'Mobile companion',
    filename: null,
    url: null,
    checksumUrl: null,
    badge: 'Coming soon',
    available: false,
    externalActionLabel: null,
  },
  {
    id: 'android-play-store',
    platform: 'mobile',
    label: 'Android',
    shortLabel: 'Android',
    architecture: 'Android phones',
    format: 'Google Play',
    requirements: 'Mobile companion',
    filename: null,
    url: null,
    checksumUrl: null,
    badge: 'Coming soon',
    available: false,
    externalActionLabel: null,
  },
] as const

export interface LinuxInstallSnippet {
  id: 'apt' | 'appimage' | 'deb' | 'arch'
  label: string
  note: string
  command: string
}

/** Ordered terminal install recipes for Linux distributions (matching founder-hub/docs/desktop-installation.mdx). */
export const LINUX_INSTALL_SNIPPETS: readonly LinuxInstallSnippet[] = [
  {
    id: 'apt',
    label: 'Debian / Ubuntu (APT)',
    note: 'Adds the signed Shots Founder Hub archive keyring so updates arrive via apt upgrade.',
    command: `sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL ${SITE_URL}/apt/shots-founder-hub-archive-keyring.asc \\
  | sudo tee /etc/apt/keyrings/shots-founder-hub.asc > /dev/null
sudo chmod a+r /etc/apt/keyrings/shots-founder-hub.asc

sudo tee /etc/apt/sources.list.d/shots-founder-hub.sources > /dev/null <<'EOF'
Types: deb
URIs: ${SITE_URL}/apt
Suites: stable
Components: main
Signed-By: /etc/apt/keyrings/shots-founder-hub.asc
EOF

sudo apt update && sudo apt install shots-founder-hub`,
  },
  {
    id: 'appimage',
    label: 'AppImage',
    note: 'Make the downloaded AppImage executable and run it. On Wayland + NVIDIA, set WEBKIT_DISABLE_DMABUF_RENDERER=1 if needed.',
    command: `chmod +x ./shots-founder-hub-linux-*.AppImage
./shots-founder-hub-linux-*.AppImage`,
  },
  {
    id: 'deb',
    label: 'Local .deb',
    note: 'Install a downloaded Debian package directly so APT resolves runtime dependencies.',
    command: `sudo apt install ./shots-founder-hub-linux-*.deb`,
  },
  {
    id: 'arch',
    label: 'Arch (PKGBUILD)',
    note: 'Downloads the stable DEB for your architecture, verifies its SHA-256 checksum, and installs via pacman.',
    command: `git clone --depth 1 https://github.com/PlaybookMediaLLC/shots.git
cd shots/founder-hub/packaging/aur/shots-founder-hub-bin
makepkg -si`,
  },
] as const

export type LinuxSnippetKey = LinuxInstallSnippet['id']

/** Maps a specific detected device to its high-level tab in the download UI. */
export function platformTabForDevice(device: DetectedDevice): DownloadPlatformTab {
  switch (device) {
    case 'macos-arm64':
    case 'macos-x64':
      return 'macos'
    case 'windows-x64':
      return 'windows'
    case 'linux-x64':
    case 'linux-arm64':
      return 'linux'
    case 'ios':
    case 'android':
      return 'mobile'
  }
}

/** Returns the best matching downloadable desktop artifact for a detected device. */
export function primaryArtifactForDevice(device: DetectedDevice): DownloadArtifact {
  const idMap: Record<DetectedDevice, string> = {
    'macos-arm64': 'macos-arm64',
    'macos-x64': 'macos-x64',
    'windows-x64': 'windows-x64',
    'linux-x64': 'linux-x64-appimage',
    'linux-arm64': 'linux-arm64-appimage',
    ios: 'macos-arm64',
    android: 'windows-x64',
  }
  const targetId = idMap[device]
  return FOUNDER_HUB_DOWNLOADS.find((item) => item.id === targetId) ?? FOUNDER_HUB_DOWNLOADS[0]!
}

/** Returns all download entries for a given OS tab. */
export function downloadsForPlatform(platform: DownloadPlatformTab): DownloadArtifact[] {
  return FOUNDER_HUB_DOWNLOADS.filter((item) => item.platform === platform)
}

export interface DeviceDetectionInput {
  userAgent: string
  platform?: string
  architecture?: string
  maxTouchPoints?: number
  webglRenderer?: string
}

/**
 * Pure, deterministic device & CPU architecture detector for pre-selecting the
 * matching Shots Founder Hub installer without blocking manual switching.
 * Returns `null` when the client OS is unrecognized or unsupported (e.g. ChromeOS).
 */
export function detectClientDevice(input: DeviceDetectionInput): DetectedDevice | null {
  const ua = input.userAgent || ''
  const platform = input.platform || ''
  const arch = (input.architecture || '').toLowerCase()
  const maxTouchPoints = input.maxTouchPoints ?? 0
  const renderer = (input.webglRenderer || '').toLowerCase()

  if (/Android/i.test(ua)) return 'android'
  if (/iPhone|iPad|iPod/i.test(ua) || (/Macintosh/i.test(ua) && maxTouchPoints > 1)) {
    return 'ios'
  }
  if (/Windows|Win32|Win64/i.test(ua) || /Win/i.test(platform)) {
    return 'windows-x64'
  }
  if (/Macintosh|Mac OS X/i.test(ua) || /Mac/i.test(platform)) {
    if (arch === 'x86' || arch === 'x86_64' || arch === 'amd64') return 'macos-x64'
    if (arch === 'arm' || arch === 'arm64' || arch === 'aarch64') return 'macos-arm64'
    // Intel Macs report Intel, AMD Radeon, or NVIDIA GPUs; Apple Silicon only reports Apple GPUs.
    if (/\b(?:intel|amd|radeon|nvidia)\b/i.test(renderer)) return 'macos-x64'
    // Apple Silicon has been the default Mac architecture since 2020; Intel remains one click away.
    return 'macos-arm64'
  }
  if (!/Android|CrOS/i.test(ua) && (/Linux|X11/i.test(ua) || /Linux/i.test(platform))) {
    if (
      arch === 'arm' ||
      arch === 'arm64' ||
      arch === 'aarch64' ||
      /aarch64|arm64/i.test(ua) ||
      /aarch64|arm64/i.test(platform)
    ) {
      return 'linux-arm64'
    }
    return 'linux-x64'
  }

  return null
}

/** Formats an ISO-8601 date string into a concise UTC release date (e.g. "Dec 5, 2026"), or null if invalid. */
export function formatReleaseDate(isoDate?: string): string | null {
  if (!isoDate) return null
  const trimmed = isoDate.trim()
  if (!ISO_DATE_PREFIX_PATTERN.test(trimmed)) return null
  const parsed = new Date(trimmed)
  if (Number.isNaN(parsed.getTime())) return null
  return new Intl.DateTimeFormat('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    timeZone: 'UTC',
  }).format(parsed)
}

let lastKnownGoodReleaseMeta: FounderHubReleaseMeta | null = null

/**
 * Fetches live release version metadata from `founder-hub-desktop-latest/latest.json`
 * with a short timeout and safe fallback so the download page renders reliably
 * even if GitHub is unreachable during build or ISR revalidation.
 */
export async function getFounderHubReleaseMeta(
  fetchImpl: typeof fetch = fetch
): Promise<FounderHubReleaseMeta> {
  const useSharedCache = fetchImpl === fetch
  const fallback: FounderHubReleaseMeta =
    (useSharedCache ? lastKnownGoodReleaseMeta : null) ?? {
      version: FOUNDER_HUB_FALLBACK_VERSION,
      publishedDate: null,
      releasesUrl: FOUNDER_HUB_RELEASES_URL,
      checksumsUrl: FOUNDER_HUB_SHA256SUMS_URL,
    }

  try {
    const response = await fetchImpl(FOUNDER_HUB_LATEST_JSON_URL, {
      headers: { Accept: 'application/json' },
      next: { revalidate: 900 },
      signal: AbortSignal.timeout(3_000),
    })
    if (!response.ok) {
      void response.body?.cancel().catch(() => {})
      return fallback
    }
    const parsed = founderHubLatestFeedSchema.safeParse(await response.json())
    if (!parsed.success) return fallback
    const live: FounderHubReleaseMeta = {
      version: parsed.data.version,
      publishedDate: formatReleaseDate(parsed.data.pub_date),
      releasesUrl: FOUNDER_HUB_RELEASES_URL,
      checksumsUrl: FOUNDER_HUB_SHA256SUMS_URL,
    }
    if (useSharedCache) {
      lastKnownGoodReleaseMeta = live
    }
    return live
  } catch {
    return fallback
  }
}
