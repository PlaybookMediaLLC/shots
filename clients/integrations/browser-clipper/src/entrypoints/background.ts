import { z } from 'zod'
import { createSwipeItem } from '../lib/api/shots-client'
import { savePendingCapture } from '../lib/capture/capture-store'
import { cropBlobOffscreen, dataUrlToBlob } from '../lib/capture/screenshot'
import { buildSwipeContent, renderClipMarkdown } from '../lib/extractors/markdown'
import { cleanSourceUrl } from '../lib/extractors/platform'
import { extractTabDocument } from '../lib/extractors/tab-extract'
import { addVoiceSample, loadSettings } from '../lib/storage'
import { elementRectSchema } from '../lib/types'

export const MENU_CLIP_SWIPE = 'shots-clip-swipe'
export const MENU_COPY_MARKDOWN = 'shots-copy-markdown'
export const MENU_ADD_VOICE_SAMPLE = 'shots-add-voice-sample'
export const MENU_CAPTURE_VIEWPORT = 'shots-capture-viewport'

const elementPickedMessageSchema = z.object({
  type: z.literal('shots:element-picked'),
  rect: elementRectSchema.nullable(),
  sourceUrl: z.string(),
})

let badgeTimer: ReturnType<typeof setTimeout> | null = null

async function setBadge(text: string, color: string, persistent = false): Promise<void> {
  try {
    if (badgeTimer !== null) {
      clearTimeout(badgeTimer)
      badgeTimer = null
    }
    await browser.action.setBadgeBackgroundColor({ color })
    await browser.action.setBadgeText({ text })
    if (!persistent && text) {
      badgeTimer = setTimeout(() => {
        badgeTimer = null
        void browser.action.setBadgeText({ text: '' })
      }, 3000)
    }
  } catch {
    // Badge API is optional on some browsers.
  }
}

async function copyTextInTab(tabId: number, text: string): Promise<boolean> {
  const results = await browser.scripting.executeScript({
    target: { tabId },
    args: [text],
    func: async (value: string) => {
      try {
        if (navigator.clipboard?.writeText) {
          await navigator.clipboard.writeText(value)
          return true
        }
      } catch {
        // Fall back to execCommand on HTTP pages or Firefox context-menu gestures.
      }
      const textarea = document.createElement('textarea')
      textarea.value = value
      textarea.setAttribute('readonly', '')
      textarea.style.position = 'fixed'
      textarea.style.left = '-9999px'
      textarea.style.opacity = '0'
      document.body.appendChild(textarea)
      try {
        textarea.select()
        return document.execCommand('copy')
      } catch {
        return false
      } finally {
        textarea.remove()
      }
    },
  })
  return Boolean(results[0]?.result)
}

async function tryOpenPopup(): Promise<void> {
  try {
    const action = browser.action as typeof browser.action & { openPopup?: () => Promise<void> }
    if (typeof action.openPopup === 'function') {
      await action.openPopup()
    }
  } catch {
    // Some browsers require direct user activation for openPopup; persistent badge alerts user.
  }
}

export default defineBackground(() => {
  browser.runtime.onInstalled.addListener(() => {
    void browser.contextMenus.removeAll().then(() => {
      browser.contextMenus.create({
        id: MENU_CLIP_SWIPE,
        title: 'Save to Shots Swipe File',
        contexts: ['selection', 'page'],
      })
      browser.contextMenus.create({
        id: MENU_COPY_MARKDOWN,
        title: 'Copy clean Markdown (Shots)',
        contexts: ['selection', 'page'],
      })
      browser.contextMenus.create({
        id: MENU_ADD_VOICE_SAMPLE,
        title: 'Add to Shots Voice DNA Tray',
        contexts: ['selection', 'page'],
      })
      browser.contextMenus.create({
        id: MENU_CAPTURE_VIEWPORT,
        title: 'Capture screenshot to Shots',
        contexts: ['page', 'image'],
      })
    })
  })

  browser.contextMenus.onClicked.addListener((info, tab) => {
    if (!tab || typeof tab.id !== 'number') return
    const tabId = tab.id
    const windowId = tab.windowId
    const tabUrl = tab.url ?? ''

    void (async () => {
      try {
        if (info.menuItemId === MENU_CAPTURE_VIEWPORT) {
          const dataUrl = await browser.tabs.captureVisibleTab(windowId, { format: 'png' })
          const blob = await dataUrlToBlob(dataUrl)
          await savePendingCapture({
            blob,
            sourceUrl: cleanSourceUrl(tabUrl) || tabUrl,
            capturedAt: new Date().toISOString(),
          })
          await setBadge('1', '#2563eb', true)
          await tryOpenPopup()
          return
        }

        const doc = await extractTabDocument(tabId)
        if (!doc) {
          await setBadge('!', '#dc2626')
          return
        }
        const settings = await loadSettings()

        if (info.menuItemId === MENU_COPY_MARKDOWN) {
          const markdown = renderClipMarkdown(doc, {
            includeFrontmatter: settings.includeFrontmatter,
          })
          const ok = await copyTextInTab(tabId, markdown)
          await setBadge(ok ? 'MD' : '!', ok ? '#16a34a' : '#dc2626')
          return
        }

        if (info.menuItemId === MENU_ADD_VOICE_SAMPLE) {
          const text = buildSwipeContent(doc, info.selectionText)
          const { added } = await addVoiceSample({
            title: doc.title.slice(0, 140),
            text,
            sourceUrl: doc.sourceUrl,
            platform: doc.platform,
            authorHandle: doc.authorHandle?.slice(0, 80),
          })
          await setBadge(added ? '+1' : '=', '#7c3aed')
          return
        }

        if (info.menuItemId === MENU_CLIP_SWIPE) {
          if (!settings.apiKey.trim()) {
            await setBadge('KEY', '#d97706')
            await tryOpenPopup()
            return
          }
          const safeTags = doc.tags
            .map((tag) => tag.trim().slice(0, 40))
            .filter(Boolean)
            .slice(0, 10)
          await createSwipeItem(settings.origin, settings.apiKey, {
            title: doc.title.slice(0, 140),
            content: buildSwipeContent(doc, info.selectionText),
            authorHandle: doc.authorHandle?.slice(0, 80) ?? null,
            platform: doc.platform,
            socialSetId: settings.socialSetId || null,
            sourceUrl: /^https?:\/\//i.test(doc.sourceUrl) ? doc.sourceUrl.slice(0, 500) : null,
            tags: safeTags.length > 0 ? safeTags : ['clipper'],
          })
          await setBadge('OK', '#16a34a')
        }
      } catch (err) {
        console.warn('[shots-clipper] context menu action failed:', err)
        await setBadge('ERR', '#dc2626')
      }
    })()
  })

  browser.runtime.onMessage.addListener((message, sender, sendResponse) => {
    if (sender.id !== browser.runtime.id) {
      return false
    }

    const picked = elementPickedMessageSchema.safeParse(message)
    if (!picked.success || typeof sender.tab?.id !== 'number') {
      return false
    }

    if (!picked.data.rect) {
      sendResponse({ ok: true, cancelled: true })
      return false
    }

    const rect = picked.data.rect
    const windowId = sender.tab.windowId

    void (async () => {
      try {
        const dataUrl = await browser.tabs.captureVisibleTab(windowId, { format: 'png' })
        const rawBlob = await dataUrlToBlob(dataUrl)
        const offscreen = await cropBlobOffscreen(rawBlob, rect).catch(() => null)
        await savePendingCapture({
          blob: offscreen ? offscreen.blob : rawBlob,
          sourceUrl: cleanSourceUrl(picked.data.sourceUrl) || picked.data.sourceUrl,
          width: offscreen?.width,
          height: offscreen?.height,
          cropRect: offscreen ? undefined : rect,
          capturedAt: new Date().toISOString(),
        })
        await setBadge('1', '#2563eb', true)
        await tryOpenPopup()
        sendResponse({ ok: true })
      } catch (err) {
        console.warn('[shots-clipper] element capture failed:', err)
        await setBadge('ERR', '#dc2626')
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  })
})
