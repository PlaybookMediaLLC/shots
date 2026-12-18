import path from 'node:path'
import type { NextConfig } from 'next'
import createNextIntlPlugin from 'next-intl/plugin'
import publicImages from './lib/assets/public-images.json'

const withNextIntl = createNextIntlPlugin('./i18n/request.ts')

type Redirect = Awaited<ReturnType<NonNullable<NextConfig['redirects']>>>[number]

// Founder Hub lives at founder-hub/ in this repository. Its APT metadata PRs
// target develop (only develop may target main), so the metadata is read from
// develop; every file is GPG-signed and apt checks it against the keyring.
const FOUNDER_HUB_APT_FILES =
  'https://raw.githubusercontent.com/PlaybookMediaLLC/shots/develop/founder-hub/packaging/apt'
const FOUNDER_HUB_RELEASES = 'https://github.com/PlaybookMediaLLC/shots/releases/download'
// Packages released before the move (desktop_v* tags) stay in the archived repository.
const FOUNDER_HUB_LEGACY_RELEASES =
  'https://github.com/PlaybookMediaLLC/dante-founder-hub/releases/download'

const configuredR2Url = process.env.NEXT_PUBLIC_R2_PUBLIC_URL?.replace(/\/+$/, '')
const configuredR2Pattern = (() => {
  if (!configuredR2Url) return null
  try {
    const parsed = new URL(
      configuredR2Url.includes('://') ? configuredR2Url : `https://${configuredR2Url}`
    )
    const protocol = parsed.protocol === 'http:' ? ('http' as const) : ('https' as const)
    return {
      protocol,
      hostname: parsed.hostname,
      ...(parsed.port ? { port: parsed.port } : {}),
    }
  } catch {
    return null
  }
})()

/** Pages that moved to their section's address; bookmarks and sent links keep working. */
const NAVIGATION_MOVES: Pick<Redirect, 'source' | 'destination' | 'has'>[] = [
  {
    source: '/write/settings',
    has: [{ type: 'query', key: 'set', value: '(?<set>[\\w-]+)' }],
    destination: '/settings/publishing-brands/:set/scheduling',
  },
  { source: '/write/settings', destination: '/settings/publishing-brands' },
  { source: '/write/plan', destination: '/publish/calendar' },
  { source: '/write/deliveries', destination: '/campaigns/deliveries' },
  { source: '/write/:path*', destination: '/publish/:path*' },
  { source: '/link-preview', destination: '/publish/link-checks' },
  { source: '/workspace/social-sets/:path*', destination: '/settings/publishing-brands/:path*' },
  { source: '/workspace/:path*', destination: '/settings/:path*' },
  {
    source: '/library',
    has: [{ type: 'query', key: 'view', value: 'templates' }],
    destination: '/create',
  },
  { source: '/projects', destination: '/library' },
  { source: '/assets', destination: '/library?view=assets' },
]

const nextConfig: NextConfig = {
  distDir: process.env.PLATFORM_NEXT_DIST_DIR || '.next',
  typescript: { tsconfigPath: process.env.PLATFORM_NEXT_TSCONFIG_PATH || 'tsconfig.json' },
  output: 'standalone',
  // The repository root, so the web can import the media limits the Go
  // backend embeds (server/internal/medialimits/limits.json).
  outputFileTracingRoot: path.join(process.cwd(), '../../..'),
  outputFileTracingIncludes: {
    '/api/md/**': ['./content/docs/**/*'],
    '/[locale]/docs/**': ['./content/docs/**/*'],
  },
  reactCompiler: true,
  experimental: {
    agentUpgrade: 'security',
    optimizePackageImports: [
      '@phosphor-icons/react',
      'date-fns',
      'radix-ui',
      'motion',
      'motion/react',
      'platejs',
    ],
  },
  // The email and editor workspaces ship TypeScript source.
  transpilePackages: ['@shots/email', '@shots/platejs-editor'],
  poweredByHeader: false,
  allowedDevOrigins: process.env.PLATFORM_ALLOWED_DEV_ORIGINS?.split(',')
    .map((origin) => origin.trim())
    .filter(Boolean),

  images: {
    formats: ['image/avif', 'image/webp'],
    minimumCacheTTL: 86400,
    remotePatterns: [
      {
        // R2 custom domain (new)
        protocol: 'https',
        hostname: 'assets.screenshot-studio.com',
      },
      ...(configuredR2Pattern &&
      (configuredR2Pattern.hostname !== 'assets.screenshot-studio.com' ||
        configuredR2Pattern.protocol !== 'https' ||
        Boolean(configuredR2Pattern.port))
        ? [configuredR2Pattern]
        : []),
    ],
  },

  // Enable SharedArrayBuffer for multi-threaded FFmpeg WASM
  // Requires Cross-Origin-Opener-Policy and Cross-Origin-Embedder-Policy
  // Only applied to editor routes — applying globally breaks YouTube embeds on landing page
  async headers() {
    return [
      {
        // Asset content routes and public Founder Hub desktop catalogs set their own Cache-Control
        // (`private, max-age=0, must-revalidate` with ETag for asset bytes/thumbnails; `public` for
        // `/api/shortcuts` and `/api/templates`). Everything else defaults to `private, no-store`.
        source: '/api/((?!v1/assets/[^/]+/content$|shortcuts$|templates$).*)',
        headers: [{ key: 'Cache-Control', value: 'private, no-store' }],
      },
      // Security and SEO headers for all pages
      {
        source: '/(.*)',
        headers: [
          { key: 'X-Content-Type-Options', value: 'nosniff' },
          ...(process.env.NODE_ENV === 'production'
            ? [{ key: 'Strict-Transport-Security', value: 'max-age=31536000' }]
            : []),
          { key: 'X-Frame-Options', value: 'SAMEORIGIN' },
          {
            key: 'Content-Security-Policy',
            // Next.js hydration and dev HMR rely on inline scripts without per-request nonces,
            // so script-src is intentionally omitted; worker-src restricts Web Workers to
            // same-origin and blob: (used by background removal, FFmpeg, and Tesseract workers).
            value:
              "frame-ancestors 'self'; object-src 'none'; base-uri 'self'; worker-src 'self' blob:",
          },
          { key: 'Referrer-Policy', value: 'strict-origin-when-cross-origin' },
          { key: 'X-DNS-Prefetch-Control', value: 'on' },
          { key: 'Permissions-Policy', value: 'camera=(), microphone=(self), geolocation=()' },
        ],
      },
      // Preserve the callback's no-referrer policy through next-intl's locale rewrite.
      ...['/integrations/social/:provider', '/:locale/integrations/social/:provider'].map(
        (source) => ({
          source,
          headers: [{ key: 'Referrer-Policy', value: 'no-referrer' }],
        })
      ),
      // Share embeds exist to be framed by other sites (blogs, docs). The
      // catch-all above forbids framing, so these routes override it.
      ...['/s/:token/embed', '/:locale/s/:token/embed'].map((source) => ({
        source,
        headers: [
          { key: 'X-Frame-Options', value: 'ALLOWALL' },
          {
            key: 'Content-Security-Policy',
            value: "frame-ancestors *; object-src 'none'; base-uri 'self'; worker-src 'self' blob:",
          },
        ],
      })),
      // /home and /editor stay out of cross-origin isolation: it blocks the
      // non-isolated /render frame that draws their exports and previews.
      // Cross-origin isolation lets the background remover run ONNX WASM
      // multi-threaded. credentialless still allows the Hugging Face model fetch.
      {
        source: '/:locale(es|fr|de|ja|pt|ko|zh)?/remove-background',
        headers: [
          { key: 'Cross-Origin-Opener-Policy', value: 'same-origin' },
          { key: 'Cross-Origin-Embedder-Policy', value: 'credentialless' },
        ],
      },
      // Same isolation as the editor, so the video compressor and Video Studio
      // get the multi-threaded FFmpeg core instead of the slower single thread.
      {
        source: '/:locale(es|fr|de|ja|pt|ko|zh)?/compress-video',
        headers: [
          { key: 'Cross-Origin-Opener-Policy', value: 'same-origin' },
          { key: 'Cross-Origin-Embedder-Policy', value: 'credentialless' },
        ],
      },
      {
        source: '/:locale(es|fr|de|ja|pt|ko|zh)?/create/tools/compress-video',
        headers: [
          { key: 'Cross-Origin-Opener-Policy', value: 'same-origin' },
          { key: 'Cross-Origin-Embedder-Policy', value: 'credentialless' },
        ],
      },
      {
        source: '/:locale(es|fr|de|ja|pt|ko|zh)?/create/video',
        headers: [
          { key: 'Cross-Origin-Opener-Policy', value: 'same-origin' },
          { key: 'Cross-Origin-Embedder-Policy', value: 'credentialless' },
        ],
      },
      // An isolated page also requires compatible headers on its module worker.
      // The unbundled FFmpeg worker (see lib/export/ffmpeg-encoder.ts) is a
      // module worker too, so it needs the same header.
      {
        source: '/ffmpeg/:path*',
        headers: [{ key: 'Cross-Origin-Embedder-Policy', value: 'credentialless' }],
      },
      {
        source: '/_next/static/:path*',
        headers: [{ key: 'Cross-Origin-Embedder-Policy', value: 'credentialless' }],
      },
    ]
  },

  // Permanent redirects for SEO (301)
  async redirects() {
    return [
      // The Shots Founder Hub download page alias and APT repository / updater feed.
      // Redirects run before the locale proxy; APT and the Tauri updater follow HTTPS redirects.
      {
        source: '/download',
        destination: '/founder-hub',
        statusCode: 308,
      },
      {
        source: '/en/download',
        destination: '/founder-hub',
        statusCode: 308,
      },
      {
        source: '/:locale(es|fr|de|ja|pt|ko|zh)/download',
        destination: '/:locale/founder-hub',
        statusCode: 308,
      },
      {
        source: '/download/nightly',
        destination: '/founder-hub',
        statusCode: 308,
      },
      {
        source: '/download/apple-silicon',
        destination: `${FOUNDER_HUB_RELEASES}/founder-hub-desktop-latest/shots-founder-hub-macos-aarch64.dmg`,
        statusCode: 302,
      },
      {
        source: '/download/apple-intel',
        destination: `${FOUNDER_HUB_RELEASES}/founder-hub-desktop-latest/shots-founder-hub-macos-x86_64.dmg`,
        statusCode: 302,
      },
      {
        source: '/download/linux-deb',
        destination: `${FOUNDER_HUB_RELEASES}/founder-hub-desktop-latest/shots-founder-hub-linux-x86_64.deb`,
        statusCode: 302,
      },
      {
        source: '/download/linux-appimage',
        destination: `${FOUNDER_HUB_RELEASES}/founder-hub-desktop-latest/shots-founder-hub-linux-x86_64.AppImage`,
        statusCode: 302,
      },
      {
        source: '/download/windows',
        destination: `${FOUNDER_HUB_RELEASES}/founder-hub-desktop-latest/shots-founder-hub-windows-x86_64-setup.exe`,
        statusCode: 302,
      },
      {
        source: '/founder-hub/updater/latest.json',
        destination: `${FOUNDER_HUB_RELEASES}/founder-hub-desktop-latest/latest.json`,
        statusCode: 302,
      },
      {
        source: '/apt/dists/:path*',
        destination: `${FOUNDER_HUB_APT_FILES}/dists/:path*`,
        statusCode: 302,
      },
      {
        source: '/apt/shots-founder-hub-archive-keyring.asc',
        destination: `${FOUNDER_HUB_APT_FILES}/shots-founder-hub-archive-keyring.asc`,
        statusCode: 302,
      },
      {
        source: '/apt/pool/:tag(desktop_v[^/]+)/amd64/shots-founder-hub.deb',
        destination: `${FOUNDER_HUB_LEGACY_RELEASES}/:tag/shots-founder-hub-linux-x86_64.deb`,
        statusCode: 302,
      },
      {
        source: '/apt/pool/:tag(desktop_v[^/]+)/arm64/shots-founder-hub.deb',
        destination: `${FOUNDER_HUB_LEGACY_RELEASES}/:tag/shots-founder-hub-linux-aarch64.deb`,
        statusCode: 302,
      },
      {
        source: '/apt/pool/:tag([A-Za-z0-9._-]+)/amd64/shots-founder-hub.deb',
        destination: `${FOUNDER_HUB_RELEASES}/:tag/shots-founder-hub-linux-x86_64.deb`,
        statusCode: 302,
      },
      {
        source: '/apt/pool/:tag([A-Za-z0-9._-]+)/arm64/shots-founder-hub.deb',
        destination: `${FOUNDER_HUB_RELEASES}/:tag/shots-founder-hub-linux-aarch64.deb`,
        statusCode: 302,
      },
      // Redirect legacy /r2-assets/* URLs and deleted public/* paths (favicons, OG, manifest icons)
      // directly to the R2 CDN instead of proxying static asset bytes through Next.js.
      ...(configuredR2Url
        ? [
            {
              source: '/r2-assets/:path*',
              destination: `${configuredR2Url}/:path*`,
              permanent: true,
            },
            ...Object.entries(publicImages).map(([source, key]) => ({
              source: source.split('/').map(encodeURIComponent).join('/'),
              destination: `${configuredR2Url}/${key.split('/').map(encodeURIComponent).join('/')}`,
              permanent: false,
            })),
          ]
        : []),
      ...NAVIGATION_MOVES.flatMap((move) => [
        { ...move, permanent: true },
        {
          ...move,
          source: `/:locale(es|fr|de|ja|pt|ko|zh)${move.source}`,
          destination: `/:locale${move.destination}`,
          permanent: true,
        },
      ]),
      {
        source: '/features/background-remover',
        destination: '/remove-background',
        permanent: true,
      },
      // Preserve old query-bearing editor links; plain /home now resumes platform work.
      ...['project', 'editor', 'storeProject'].map((key) => ({
        source: '/home',
        has: [{ type: 'query' as const, key }],
        destination: '/',
        permanent: true,
      })),
      {
        source: '/free-screenshot-editor',
        destination: '/features/screenshot-beautifier',
        permanent: true,
      },
      {
        source: '/:locale(es|fr|de|ja|pt|ko|zh)/free-screenshot-editor',
        destination: '/:locale/features/screenshot-beautifier',
        permanent: true,
      },
      {
        source: '/free-screenshot-editor-online',
        destination: '/features/screenshot-beautifier',
        permanent: true,
      },
      {
        source: '/free-screenshot-studio/:path*',
        destination: '/features/screenshot-beautifier',
        permanent: true,
      },
      {
        source: '/blog/:slug*',
        destination: '/guides/:slug*',
        permanent: true,
      },
    ]
  },

  // Proxy PostHog through same origin to bypass ad blockers; static R2 assets
  // are now served directly from NEXT_PUBLIC_R2_PUBLIC_URL with CORS headers.
  async rewrites() {
    return [
      // Static Founder Hub desktop onboarding demo page (avoid directory-index 404 in standalone)
      {
        source: '/onboarding-demo',
        destination: '/onboarding-demo/index.html',
      },
      {
        source: '/onboarding-demo/',
        destination: '/onboarding-demo/index.html',
      },
      // LLMs.txt — serve markdown to AI agents
      {
        source: '/llms.txt',
        destination: '/api/llms',
      },
      {
        source: '/llms-full.txt',
        destination: '/api/llms-full',
      },
      {
        source: '/docs/agents/:agentId.md',
        destination: '/api/md/docs/agents/:agentId.md',
      },
      {
        source: '/openapi.json',
        destination: '/api/openapi',
      },
      {
        source: '/.well-known/openapi.json',
        destination: '/api/openapi',
      },
    ]
  },

  // REQUIRED for react-konva
  webpack: (config, { isServer }) => {
    config.externals = [...(config.externals || []), { canvas: 'canvas' }]
    // WebRTC co-editing is off (RFC 013); keep y-webrtc and its public
    // signaling defaults out of the bundle.
    config.resolve.alias = {
      ...config.resolve.alias,
      'y-webrtc$': path.join(process.cwd(), 'lib/collab/y-webrtc-disabled.ts'),
    }
    if (!isServer) {
      // The background-removal client must not bundle Node-only inference backends.
      config.resolve.alias = {
        ...config.resolve.alias,
        sharp$: false,
        'onnxruntime-node$': false,
      }
    }
    return config
  },
}

export default withNextIntl(nextConfig)
