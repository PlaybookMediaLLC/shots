/* global AbortSignal, chrome, document, fetch, URL, window */
const DEFAULT_ORIGIN = 'https://shots.playbookmedia.io'

const originInput = document.getElementById('origin')
const apiKeyInput = document.getElementById('apiKey')
const contentInput = document.getElementById('content')
const sourceUrlInput = document.getElementById('sourceUrl')
const saveSwipeBtn = document.getElementById('saveSwipe')
const openStudioBtn = document.getElementById('openStudio')
const statusEl = document.getElementById('status')

function setStatus(text) {
  statusEl.textContent = text
}

function normalizeOrigin(raw) {
  const url = new URL((raw || DEFAULT_ORIGIN).trim())
  const local =
    url.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)
  if (url.protocol !== 'https:' && !local) {
    throw new Error('Use an https:// Shots origin (or http://localhost for local dev).')
  }
  return url.origin
}

async function ensureHostPermission(origin) {
  if (origin === DEFAULT_ORIGIN) return
  if (!chrome.permissions?.contains || !chrome.permissions?.request) return
  const pattern = `${origin}/*`
  const granted = await chrome.permissions.contains({ origins: [pattern] })
  if (granted) return
  const ok = await chrome.permissions.request({ origins: [pattern] })
  if (!ok) {
    throw new Error(`Grant host permission for ${origin} to save to your Swipe File.`)
  }
}

async function init() {
  const stored = await chrome.storage.local.get(['shotsOrigin', 'shotsApiKey'])
  originInput.value = stored.shotsOrigin || DEFAULT_ORIGIN
  apiKeyInput.value = stored.shotsApiKey || ''

  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true })
  if (tab?.url && /^https?:\/\//i.test(tab.url)) {
    sourceUrlInput.value = tab.url.slice(0, 500)
    try {
      const [{ result }] = await chrome.scripting.executeScript({
        func: () => (window.getSelection ? String(window.getSelection()).trim() : ''),
        target: { tabId: tab.id },
      })
      if (result) {
        contentInput.value = result.slice(0, 2000)
      } else if (tab.title) {
        contentInput.value = tab.title.slice(0, 400)
      }
    } catch {
      if (tab.title) contentInput.value = tab.title.slice(0, 400)
    }
  }
}

saveSwipeBtn.addEventListener('click', async () => {
  saveSwipeBtn.disabled = true
  try {
    const origin = normalizeOrigin(originInput.value)
    const apiKey = apiKeyInput.value.trim()
    const content = contentInput.value.trim()
    if (!apiKey) throw new Error('Paste a Shots API key with draft:write scope.')
    if (!content) throw new Error('Enter or highlight text to save.')

    await ensureHostPermission(origin)
    await chrome.storage.local.set({ shotsApiKey: apiKey, shotsOrigin: origin })
    setStatus('Saving to Shots Swipe File…')
    const rawSourceUrl = sourceUrlInput.value.trim()
    const safeSourceUrl =
      rawSourceUrl && rawSourceUrl.length <= 500 && /^https?:\/\//i.test(rawSourceUrl)
        ? rawSourceUrl
        : undefined
    const response = await fetch(`${origin}/api/v1/swipe-items`, {
      body: JSON.stringify({
        content,
        sourceUrl: safeSourceUrl,
        tags: ['clipper'],
      }),
      headers: {
        'content-type': 'application/json',
        'x-api-key': apiKey,
        'x-playbook-client': 'browser-clipper',
      },
      method: 'POST',
      redirect: 'error',
      signal: AbortSignal.timeout(15_000),
    })
    const payload = await response.json().catch(() => null)
    if (!response.ok) {
      throw new Error(payload?.message || payload?.error || `Shots returned ${response.status}`)
    }
    setStatus('Saved to your Shots Swipe File.')
  } catch (error) {
    setStatus(error instanceof Error ? error.message : String(error))
  } finally {
    saveSwipeBtn.disabled = false
  }
})

openStudioBtn.addEventListener('click', () => {
  try {
    const origin = normalizeOrigin(originInput.value)
    const target = sourceUrlInput.value.trim()
    const note = contentInput.value.trim()
    const draftText = [note, target].filter(Boolean).join('\n\n')
    const url = draftText
      ? `${origin}/publish?new=${encodeURIComponent(draftText.slice(0, 2000))}`
      : `${origin}/publish`
    void chrome.tabs.create({ url })
  } catch (error) {
    setStatus(error instanceof Error ? error.message : String(error))
  }
})

void init()
