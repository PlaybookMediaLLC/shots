import { defineConfig } from 'wxt'

export function buildClipperManifest(browser: string) {
  return {
    name: 'Shots Capture & Clipper',
    short_name: 'Shots Clipper',
    description:
      'User-triggered web & social clipper and authenticated product screenshot capture for Shots. Zero background scraping.',
    permissions: ['activeTab', 'contextMenus', 'downloads', 'scripting', 'storage'],
    host_permissions: [
      'https://shots.playbookmedia.io/*',
      'https://*.r2.cloudflarestorage.com/*',
    ],
    optional_host_permissions: ['https://*/*', 'http://localhost/*', 'http://127.0.0.1/*'],
    action: {
      default_title: 'Shots Capture & Clipper',
    },
    ...(browser === 'firefox'
      ? {
          browser_specific_settings: {
            gecko: {
              id: 'clipper@shots.playbookmedia.io',
              strict_min_version: '121.0',
              data_collection_permissions: {
                required: ['none'],
              },
            },
          },
        }
      : {}),
  }
}

export default defineConfig({
  srcDir: 'src',
  modules: ['@wxt-dev/module-react'],
  manifest: ({ browser }) => buildClipperManifest(browser),
})
