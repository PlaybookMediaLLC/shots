import { describe, expect, it } from 'vitest'
import { buildClipperManifest } from '../wxt.config'

const PROHIBITED_PERMISSIONS = ['webRequest', 'webRequestBlocking', 'cookies', 'alarms', 'history', 'tabs']

describe('MV3 manifest safety & compliance invariants', () => {
  for (const targetBrowser of ['chrome', 'firefox'] as const) {
    it(`keeps ${targetBrowser} manifest strictly user-triggered with zero scraping permissions`, () => {
      const manifest = buildClipperManifest(targetBrowser)
      for (const forbidden of PROHIBITED_PERMISSIONS) {
        expect(manifest.permissions).not.toContain(forbidden)
      }
      expect(manifest.permissions).toEqual([
        'activeTab',
        'contextMenus',
        'downloads',
        'scripting',
        'storage',
      ])
      expect(manifest.host_permissions).toEqual([
        'https://shots.playbookmedia.io/*',
        'https://*.r2.cloudflarestorage.com/*',
      ])
      expect(manifest.host_permissions).not.toContain('<all_urls>')
      expect(manifest.host_permissions).not.toContain('*://*/*')
      expect('content_scripts' in manifest).toBe(false)

      if (targetBrowser === 'firefox') {
        expect(manifest.browser_specific_settings?.gecko.data_collection_permissions.required).toEqual([
          'none',
        ])
      }
    })
  }
})
