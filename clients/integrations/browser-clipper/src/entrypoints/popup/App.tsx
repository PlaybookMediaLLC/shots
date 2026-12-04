import * as React from 'react'
import {
  ArrowLeftIcon,
  CameraIcon,
  CheckCircleIcon,
  GearSixIcon,
  HardDriveIcon,
  ScissorsIcon,
  SparkleIcon,
} from '@phosphor-icons/react'
import {
  getCurrentKeyInfo,
  listReleases,
  listSocialSets,
  type KeyInfo,
  type ReleaseSummary,
  type SocialSetSummary,
} from '../../lib/api/shots-client'
import {
  clearPendingCapture,
  loadPendingCapture,
  savePendingCapture,
  type PendingCapture,
} from '../../lib/capture/capture-store'
import { cropBlobInDocument, dataUrlToBlob, loadImage } from '../../lib/capture/screenshot'
import { cleanSourceUrl, originToHostPattern } from '../../lib/extractors/platform'
import { extractTabDocument } from '../../lib/extractors/tab-extract'
import {
  addVoiceSample,
  clearVoiceTray,
  loadSettings,
  loadVoiceTray,
  removeVoiceSample,
  saveSettings,
} from '../../lib/storage'
import {
  DEFAULT_SHOTS_ORIGIN,
  storedSettingsSchema,
  type ClipDocument,
  type StoredSettings,
  type VoiceSampleItem,
} from '../../lib/types'
import { CaptureTab } from './components/CaptureTab'
import { ClipTab } from './components/ClipTab'
import { SettingsTab } from './components/SettingsTab'
import { VoiceTrayTab } from './components/VoiceTrayTab'

type ActiveTab = 'clip' | 'capture' | 'voice'

async function hasHostPermission(origin: string): Promise<boolean> {
  if (origin === DEFAULT_SHOTS_ORIGIN) return true
  const permissions = browser.permissions
  if (!permissions?.contains) return true
  return permissions.contains({ origins: [originToHostPattern(origin)] })
}

async function requestHostPermission(origin: string): Promise<void> {
  if (origin === DEFAULT_SHOTS_ORIGIN) return
  const permissions = browser.permissions
  if (!permissions?.request) return
  // Call permissions.request directly inside user gesture (do not await contains() first in Firefox).
  const ok = await permissions.request({ origins: [originToHostPattern(origin)] })
  if (!ok) {
    throw new Error(`Grant host permission for ${origin} to connect to your Shots workspace.`)
  }
}

export function App() {
  const [tab, setTab] = React.useState<ActiveTab>('clip')
  const [showSettings, setShowSettings] = React.useState(false)
  const [settings, setSettings] = React.useState<StoredSettings>(() =>
    storedSettingsSchema.parse({})
  )
  const [keyInfo, setKeyInfo] = React.useState<KeyInfo | null>(null)
  const [socialSets, setSocialSets] = React.useState<SocialSetSummary[]>([])
  const [releases, setReleases] = React.useState<ReleaseSummary[]>([])
  const [clip, setClip] = React.useState<ClipDocument | null>(null)
  const [capture, setCapture] = React.useState<PendingCapture | null>(null)
  const [voiceTray, setVoiceTray] = React.useState<VoiceSampleItem[]>([])
  const [status, setStatus] = React.useState<{ text: string; tone: 'neutral' | 'ok' | 'error' }>({
    text: 'Ready — zero background scraping.',
    tone: 'neutral',
  })

  const setStatusMsg = React.useCallback(
    (text: string, tone: 'neutral' | 'ok' | 'error' = 'neutral') => {
      setStatus({ text, tone })
    },
    []
  )

  const refreshWorkspace = React.useCallback(
    async (origin: string, apiKey: string, opts: { requireExistingGrant?: boolean } = {}) => {
      if (!apiKey.trim()) {
        setKeyInfo(null)
        setSocialSets([])
        setReleases([])
        return
      }
      if (opts.requireExistingGrant && !(await hasHostPermission(origin))) {
        setKeyInfo(null)
        setSocialSets([])
        setReleases([])
        setStatusMsg('Open Settings and click Save & Verify Key to authorize this origin.', 'neutral')
        return
      }
      const [infoResult, setsResult, releasesResult] = await Promise.allSettled([
        getCurrentKeyInfo(origin, apiKey),
        listSocialSets(origin, apiKey),
        listReleases(origin, apiKey, 15),
      ])
      if (infoResult.status === 'fulfilled') {
        setKeyInfo(infoResult.value)
        setSocialSets(setsResult.status === 'fulfilled' ? setsResult.value : [])
        setReleases(releasesResult.status === 'fulfilled' ? releasesResult.value : [])
        setStatusMsg(`Connected to ${infoResult.value.workspace.name}.`, 'ok')
      } else {
        setKeyInfo(null)
        setSocialSets([])
        setReleases([])
        throw infoResult.reason
      }
    },
    [setStatusMsg]
  )

  React.useEffect(() => {
    void (async () => {
      try {
        const [loadedSettings, loadedTray, pending] = await Promise.all([
          loadSettings(),
          loadVoiceTray(),
          loadPendingCapture(),
        ])
        setSettings(loadedSettings)
        setVoiceTray(loadedTray)

        // Start workspace verification concurrently without prompting for permissions on mount.
        const workspaceTask = loadedSettings.apiKey.trim()
          ? refreshWorkspace(loadedSettings.origin, loadedSettings.apiKey, {
              requireExistingGrant: true,
            }).catch(() => {
              setStatusMsg('Could not verify saved API key. Check Settings.', 'error')
            })
          : Promise.resolve()

        if (pending) {
          void browser.action.setBadgeText({ text: '' }).catch(() => undefined)
          if (pending.cropRect) {
            try {
              const cropped = await cropBlobInDocument(pending.blob, pending.cropRect)
              const finalized = await savePendingCapture({
                blob: cropped.blob,
                sourceUrl: pending.sourceUrl,
                width: cropped.width,
                height: cropped.height,
                capturedAt: pending.capturedAt,
              })
              setCapture(finalized)
              setStatusMsg('Captured element ready — drag to redact PII before uploading.', 'ok')
            } catch {
              setCapture(pending)
              setStatusMsg(
                'Element crop failed — showing full viewport. Discard or drag to redact.',
                'error'
              )
            }
          } else {
            setCapture(pending)
            setStatusMsg('Captured screenshot ready — drag to redact PII before uploading.', 'ok')
          }
          setTab('capture')
        }

        const [activeTab] = await browser.tabs.query({ active: true, currentWindow: true })
        if (activeTab?.id && activeTab.url && /^https?:\/\//i.test(activeTab.url)) {
          try {
            const extracted = await extractTabDocument(activeTab.id)
            setClip(extracted)
          } catch {
            setClip({
              platform: 'web',
              title: (activeTab.title ?? activeTab.url).slice(0, 140),
              sourceUrl: cleanSourceUrl(activeTab.url) || activeTab.url,
              capturedAt: new Date().toISOString(),
              posts: [{ text: activeTab.title ?? '', imageUrls: [] }],
              excerpt: activeTab.title ?? '',
              tags: ['clipper', 'web'],
            })
          }
        }

        await workspaceTask
      } catch (error) {
        setStatusMsg(error instanceof Error ? error.message : 'Extension initialization failed.', 'error')
      }
    })()
  }, [refreshWorkspace, setStatusMsg])

  const handleSaveSettings = async (patch: Partial<StoredSettings>) => {
    const next = await saveSettings(patch)
    setSettings(next)
  }

  const handleCaptureViewport = async () => {
    try {
      const [activeTab] = await browser.tabs.query({ active: true, currentWindow: true })
      if (!activeTab?.id) throw new Error('No active browser tab found.')
      const dataUrl = await browser.tabs.captureVisibleTab(activeTab.windowId, { format: 'png' })
      const blob = await dataUrlToBlob(dataUrl)
      const img = await loadImage(dataUrl)
      // Keep in-popup viewport capture in memory without blocking on storage quota.
      setCapture({
        blob,
        sourceUrl: cleanSourceUrl(activeTab.url ?? '') || activeTab.url || '',
        width: img.naturalWidth,
        height: img.naturalHeight,
        capturedAt: new Date().toISOString(),
        expiresAt: Date.now() + 30 * 60 * 1000,
      })
      void clearPendingCapture().catch(() => undefined)
      setStatusMsg('Captured visible viewport — draw redactions or upload to Shots.', 'ok')
    } catch (error) {
      setStatusMsg(error instanceof Error ? error.message : 'Viewport capture failed.', 'error')
    }
  }

  const handlePickElement = async () => {
    try {
      const [activeTab] = await browser.tabs.query({ active: true, currentWindow: true })
      if (!activeTab?.id || !activeTab.url || !/^https?:\/\//i.test(activeTab.url)) {
        throw new Error('Open an http(s) page to pick an element.')
      }
      await browser.scripting.executeScript({
        target: { tabId: activeTab.id },
        files: ['/element-picker.js'],
      })
      window.close()
    } catch (error) {
      setStatusMsg(
        error instanceof Error
          ? error.message
          : 'Could not start element picker on this page.',
        'error'
      )
    }
  }

  const handleClearCapture = async () => {
    await clearPendingCapture()
    void browser.action.setBadgeText({ text: '' }).catch(() => undefined)
    setCapture(null)
    setStatusMsg('Capture cleared.')
  }

  const handleAddVoiceSample = async (title: string, text: string) => {
    if (!clip) return
    const { items, added } = await addVoiceSample({
      title: title.slice(0, 140),
      text,
      sourceUrl: clip.sourceUrl,
      platform: clip.platform,
      authorHandle: clip.authorHandle?.slice(0, 80),
    })
    setVoiceTray(items)
    setStatusMsg(
      added ? `Added to Voice DNA tray (${items.length}/20).` : 'Already in Voice DNA tray.',
      'ok'
    )
  }

  return (
    <div className="shell">
      <header className="header">
        <div className="brand">
          <img className="brand-mark" src="/icon/32.png" alt="" />
          <span className="brand-title">Shots Clipper</span>
          {keyInfo ? (
            <span className="pill pill-ok">
              <CheckCircleIcon aria-hidden="true" size={12} weight="fill" />
              {keyInfo.workspace.name}
            </span>
          ) : (
            <span className="pill">
              <HardDriveIcon aria-hidden="true" size={12} />
              Local mode
            </span>
          )}
        </div>
        <button
          className="icon-btn"
          aria-pressed={showSettings}
          onClick={() => setShowSettings((open) => !open)}
          type="button"
        >
          {showSettings ? (
            <>
              <ArrowLeftIcon aria-hidden="true" size={13} />
              Back
            </>
          ) : (
            <>
              <GearSixIcon aria-hidden="true" size={13} />
              Settings
            </>
          )}
        </button>
      </header>

      {showSettings ? (
        <SettingsTab
          settings={settings}
          keyInfo={keyInfo}
          requestOriginPermission={requestHostPermission}
          onSave={handleSaveSettings}
          onVerify={(origin, apiKey) => refreshWorkspace(origin, apiKey)}
          onClose={() => setShowSettings(false)}
          onStatus={setStatusMsg}
        />
      ) : (
        <>
          <nav className="tabs" role="tablist" aria-label="Shots Clipper views">
            <button
              className="tab-btn"
              role="tab"
              aria-selected={tab === 'clip'}
              onClick={() => setTab('clip')}
              type="button"
            >
              <ScissorsIcon aria-hidden="true" size={14} />
              Clip
            </button>
            <button
              className="tab-btn"
              role="tab"
              aria-selected={tab === 'capture'}
              onClick={() => setTab('capture')}
              type="button"
            >
              <CameraIcon aria-hidden="true" size={14} />
              Capture {capture ? '•' : ''}
            </button>
            <button
              className="tab-btn"
              role="tab"
              aria-selected={tab === 'voice'}
              onClick={() => setTab('voice')}
              type="button"
            >
              <SparkleIcon aria-hidden="true" size={14} />
              Voice ({voiceTray.length})
            </button>
          </nav>

          {tab === 'clip' ? (
            <ClipTab
              clip={clip}
              settings={settings}
              socialSets={socialSets}
              requestOriginPermission={requestHostPermission}
              onAddVoiceSample={handleAddVoiceSample}
              onStatus={setStatusMsg}
              onSelectSocialSet={(socialSetId) => void handleSaveSettings({ socialSetId })}
              onOpenSettings={() => setShowSettings(true)}
            />
          ) : null}

          {tab === 'capture' ? (
            <CaptureTab
              capture={capture}
              settings={settings}
              releases={releases}
              requestOriginPermission={requestHostPermission}
              onCaptureViewport={handleCaptureViewport}
              onPickElement={handlePickElement}
              onClearCapture={handleClearCapture}
              onStatus={setStatusMsg}
              onOpenSettings={() => setShowSettings(true)}
            />
          ) : null}

          {tab === 'voice' ? (
            <VoiceTrayTab
              items={voiceTray}
              settings={settings}
              socialSets={socialSets}
              onRemove={async (id) => {
                setVoiceTray(await removeVoiceSample(id))
                setStatusMsg('Removed sample from tray.')
              }}
              onClear={async () => {
                await clearVoiceTray()
                setVoiceTray([])
                setStatusMsg('Cleared Voice DNA tray.')
              }}
              onSelectSocialSet={(socialSetId) => void handleSaveSettings({ socialSetId })}
              onStatus={setStatusMsg}
            />
          ) : null}
        </>
      )}

      <footer className="status-bar" role="status" data-tone={status.tone}>
        {status.text}
      </footer>
    </div>
  )
}
