import * as React from 'react'
import {
  ArrowCounterClockwiseIcon,
  ArrowSquareOutIcon,
  CameraIcon,
  CheckCircleIcon,
  CrosshairIcon,
  DownloadSimpleIcon,
  EyeSlashIcon,
  TrashIcon,
  UploadSimpleIcon,
} from '@phosphor-icons/react'
import {
  buildReleaseEvidenceUrl,
  uploadScreenshotAsset,
  type ReleaseSummary,
} from '../../../lib/api/shots-client'
import type { PendingCapture } from '../../../lib/capture/capture-store'
import {
  buildCaptureFilename,
  downloadBlob,
  renderRedactedPng,
} from '../../../lib/capture/screenshot'
import type { RedactionBox, StoredSettings } from '../../../lib/types'

type CaptureTabProps = {
  capture: PendingCapture | null
  settings: StoredSettings
  releases: ReleaseSummary[]
  requestOriginPermission: (origin: string) => Promise<void>
  onCaptureViewport: () => Promise<void>
  onPickElement: () => Promise<void>
  onClearCapture: () => Promise<void>
  onStatus: (text: string, tone?: 'neutral' | 'ok' | 'error') => void
  onOpenSettings: () => void
}

export function CaptureTab({
  capture,
  settings,
  releases,
  requestOriginPermission,
  onCaptureViewport,
  onPickElement,
  onClearCapture,
  onStatus,
  onOpenSettings,
}: CaptureTabProps) {
  const [redactions, setRedactions] = React.useState<RedactionBox[]>([])
  const [dragStart, setDragStart] = React.useState<{ x: number; y: number } | null>(null)
  const [draftBox, setDraftBox] = React.useState<RedactionBox | null>(null)
  const [selectedReleaseId, setSelectedReleaseId] = React.useState(releases[0]?.id ?? '')
  const [previewUrl, setPreviewUrl] = React.useState<string | null>(null)
  const [busy, setBusy] = React.useState(false)
  const imgRef = React.useRef<HTMLImageElement | null>(null)

  React.useEffect(() => {
    setRedactions([])
    setDraftBox(null)
    setDragStart(null)
    if (!capture) {
      setPreviewUrl(null)
      return
    }
    const url = URL.createObjectURL(capture.blob)
    setPreviewUrl(url)
    return () => {
      URL.revokeObjectURL(url)
    }
  }, [capture])

  React.useEffect(() => {
    const first = releases[0]
    if (!first) {
      setSelectedReleaseId('')
      return
    }
    if (!releases.some((item) => item.id === selectedReleaseId)) {
      setSelectedReleaseId(first.id)
    }
  }, [releases, selectedReleaseId])

  const relativePoint = (
    event: React.MouseEvent<HTMLDivElement>
  ): { x: number; y: number } | null => {
    // Measure the exact painted <img> rect (shrink-wrapped with zero letterboxing or border).
    const img = imgRef.current
    if (!img) return null
    const rect = img.getBoundingClientRect()
    if (rect.width <= 0 || rect.height <= 0) return null
    return {
      x: Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width)),
      y: Math.max(0, Math.min(1, (event.clientY - rect.top) / rect.height)),
    }
  }

  const handleMouseDown = (event: React.MouseEvent<HTMLDivElement>) => {
    const pt = relativePoint(event)
    if (!pt) return
    setDragStart(pt)
    setDraftBox({ x: pt.x, y: pt.y, width: 0, height: 0 })
  }

  const handleMouseMove = (event: React.MouseEvent<HTMLDivElement>) => {
    if (!dragStart) return
    const pt = relativePoint(event)
    if (!pt) return
    setDraftBox({
      x: Math.min(dragStart.x, pt.x),
      y: Math.min(dragStart.y, pt.y),
      width: Math.abs(pt.x - dragStart.x),
      height: Math.abs(pt.y - dragStart.y),
    })
  }

  const finishDrag = () => {
    if (draftBox && draftBox.width > 0.01 && draftBox.height > 0.01) {
      setRedactions((prev) => [...prev, draftBox])
      onStatus('Added redaction box (baked into PNG before upload).', 'ok')
    }
    setDragStart(null)
    setDraftBox(null)
  }

  const downloadPng = async () => {
    if (!capture) return
    setBusy(true)
    try {
      const { blob } = await renderRedactedPng(capture.blob, redactions)
      const filename = buildCaptureFilename(capture.sourceUrl)
      await downloadBlob(blob, filename)
      onStatus(`Downloaded ${filename}.`, 'ok')
    } catch (error) {
      onStatus(error instanceof Error ? error.message : 'Failed to export PNG.', 'error')
    } finally {
      setBusy(false)
    }
  }

  const uploadAndOpen = async (target: 'studio' | 'release') => {
    if (!capture) return
    if (!settings.apiKey.trim()) {
      onStatus('Add an API key with upload:sign and asset:write in Settings.', 'error')
      onOpenSettings()
      return
    }
    if (target === 'release' && !selectedReleaseId) {
      onStatus('Select a Release (requires artifact:read scope) first.', 'error')
      return
    }

    setBusy(true)
    try {
      await requestOriginPermission(settings.origin)
      onStatus('Encoding redacted PNG and uploading to Shots…')
      const { blob, sha256 } = await renderRedactedPng(capture.blob, redactions)
      const { assetId, studioUrl } = await uploadScreenshotAsset(settings.origin, settings.apiKey, {
        blob,
        fileName: buildCaptureFilename(capture.sourceUrl),
        sha256,
      })
      const destination =
        target === 'release'
          ? buildReleaseEvidenceUrl(settings.origin, selectedReleaseId, assetId, capture.sourceUrl)
          : studioUrl
      await browser.tabs.create({ url: destination })
      await onClearCapture()
      onStatus(
        target === 'release'
          ? 'Uploaded! Confirm & retain evidence in your signed-in Shots release page.'
          : 'Uploaded! Opened screenshot in Shots Studio.',
        'ok'
      )
    } catch (error) {
      onStatus(error instanceof Error ? error.message : 'Upload failed.', 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="panel">
      <div className="card">
        <strong>Authenticated Product Capture</strong>
        <span className="muted">
          Capture private SaaS screens directly from your signed-in tab. Drag across the preview to
          black out sensitive data before bytes leave your browser.
        </span>
        <div className="btn-row">
          <button
            className="btn btn-primary"
            disabled={busy}
            onClick={() => void onCaptureViewport()}
            type="button"
          >
            <CameraIcon aria-hidden="true" size={14} weight="bold" />
            Capture Viewport
          </button>
          <button className="btn" disabled={busy} onClick={() => void onPickElement()} type="button">
            <CrosshairIcon aria-hidden="true" size={14} />
            Pick UI Element
          </button>
        </div>
      </div>

      {capture && previewUrl ? (
        <>
          <div className="meta-row">
            <span className="pill pill-ok">
              <CheckCircleIcon aria-hidden="true" size={12} weight="fill" />
              Ready
            </span>
            {capture.width && capture.height ? (
              <span className="pill">
                {capture.width}×{capture.height}
              </span>
            ) : null}
            {redactions.length > 0 ? (
              <span className="pill pill-warn">
                <EyeSlashIcon aria-hidden="true" size={12} />
                {redactions.length} {redactions.length === 1 ? 'redaction' : 'redactions'}
              </span>
            ) : (
              <span className="muted">Drag on image to redact PII</span>
            )}
          </div>

          <div className="capture-stage-wrap">
            <div
              className="capture-stage"
              onMouseDown={handleMouseDown}
              onMouseMove={handleMouseMove}
              onMouseUp={finishDrag}
              onMouseLeave={finishDrag}
            >
              <img ref={imgRef} alt="Captured product preview" src={previewUrl} />
              {[...redactions, ...(draftBox ? [draftBox] : [])].map((box, idx) => (
                <div
                  key={idx}
                  className="redaction-rect"
                  style={{
                    left: `${box.x * 100}%`,
                    top: `${box.y * 100}%`,
                    width: `${box.width * 100}%`,
                    height: `${box.height * 100}%`,
                  }}
                />
              ))}
            </div>
          </div>

          <div className="btn-row">
            <button
              className="btn btn-sm"
              disabled={redactions.length === 0 || busy}
              onClick={() => setRedactions((prev) => prev.slice(0, -1))}
              type="button"
            >
              <ArrowCounterClockwiseIcon aria-hidden="true" size={13} />
              Undo redaction
            </button>
            <button
              className="btn btn-sm"
              disabled={busy}
              onClick={() => void downloadPng()}
              type="button"
            >
              <DownloadSimpleIcon aria-hidden="true" size={13} />
              Download PNG
            </button>
            <button
              className="btn btn-sm"
              disabled={busy}
              onClick={() => void onClearCapture()}
              type="button"
            >
              <TrashIcon aria-hidden="true" size={13} />
              Discard
            </button>
          </div>

          <div className="section-label">Send to Shots</div>
          <div className="btn-row">
            <button
              className="btn btn-primary"
              disabled={busy}
              onClick={() => void uploadAndOpen('studio')}
              type="button"
            >
              <ArrowSquareOutIcon aria-hidden="true" size={14} weight="bold" />
              {busy ? 'Uploading…' : 'Open in Shots Studio'}
            </button>
          </div>

          <div className="card">
            <div className="field">
              <label htmlFor="capture-release">Attach to Release Evidence (human review)</label>
              {releases.length > 0 ? (
                <select
                  id="capture-release"
                  className="select"
                  value={selectedReleaseId}
                  onChange={(e) => setSelectedReleaseId(e.target.value)}
                >
                  {releases.map((rel) => (
                    <option key={rel.id} value={rel.id}>
                      {rel.title} ({rel.status})
                    </option>
                  ))}
                </select>
              ) : (
                <span className="muted">
                  Connect an API key with artifact:read, upload:sign, and asset:write to pick a
                  release.
                </span>
              )}
            </div>
            <button
              className="btn"
              disabled={busy || !selectedReleaseId}
              onClick={() => void uploadAndOpen('release')}
              type="button"
            >
              <UploadSimpleIcon aria-hidden="true" size={14} />
              Upload &amp; Review in Release
            </button>
          </div>
        </>
      ) : null}
    </div>
  )
}
