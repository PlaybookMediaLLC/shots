import * as React from 'react'
import { DownloadSimpleIcon, SparkleIcon, TrashIcon } from '@phosphor-icons/react'
import {
  buildVoiceSampleImportUrl,
  type SocialSetSummary,
} from '../../../lib/api/shots-client'
import { downloadBlob } from '../../../lib/capture/screenshot'
import type { StoredSettings, VoiceSampleItem } from '../../../lib/types'

type VoiceTrayTabProps = {
  items: VoiceSampleItem[]
  settings: StoredSettings
  socialSets: SocialSetSummary[]
  onRemove: (id: string) => Promise<void>
  onClear: () => Promise<void>
  onSelectSocialSet: (id: string) => void
  onStatus: (text: string, tone?: 'neutral' | 'ok' | 'error') => void
}

export function VoiceTrayTab({
  items,
  settings,
  socialSets,
  onRemove,
  onClear,
  onSelectSocialSet,
  onStatus,
}: VoiceTrayTabProps) {
  const targetSetId =
    (settings.socialSetId && socialSets.some((set) => set.id === settings.socialSetId)
      ? settings.socialSetId
      : socialSets[0]?.id) ?? ''

  const exportTray = async (format: 'md' | 'json') => {
    if (items.length === 0) return
    try {
      const content =
        format === 'json'
          ? JSON.stringify(items, null, 2)
          : items
              .map(
                (item, index) =>
                  `## Sample ${index + 1}: ${item.title}\n\nSource: ${item.sourceUrl}\n\n${item.text}`
              )
              .join('\n\n---\n\n')
      const blob = new Blob([content], {
        type: format === 'json' ? 'application/json;charset=utf-8' : 'text/markdown;charset=utf-8',
      })
      const filename = `shots-voice-samples.${format}`
      await downloadBlob(blob, filename)
      onStatus(`Exported ${items.length} voice samples to ${filename}.`, 'ok')
    } catch (error) {
      onStatus(error instanceof Error ? error.message : 'Could not export voice samples.', 'error')
    }
  }

  const openInWritingAssistant = async (text: string) => {
    if (!targetSetId) {
      onStatus('Connect an API key with artifact:read to choose a Social Set first.', 'error')
      return
    }
    try {
      await browser.tabs.create({
        url: buildVoiceSampleImportUrl(settings.origin, targetSetId, text),
      })
      onStatus('Opened Writing Assistant with sample prefilled for review.', 'ok')
    } catch (error) {
      onStatus(
        error instanceof Error ? error.message : 'Could not open Writing Assistant.',
        'error'
      )
    }
  }

  return (
    <div className="panel">
      <div className="card">
        <strong>Voice DNA Sample Tray ({items.length}/20)</strong>
        <span className="muted">
          Collect your best posts as you browse (visible DOM only, no scraping). Send curated
          samples into Shots Writing Assistant to seed Voice DNA.
        </span>
      </div>

      {socialSets.length > 0 ? (
        <div className="field">
          <label htmlFor="voice-set">Target Social Set</label>
          <select
            id="voice-set"
            className="select"
            value={targetSetId}
            onChange={(e) => onSelectSocialSet(e.target.value)}
          >
            {socialSets.map((set) => (
              <option key={set.id} value={set.id}>
                {set.name}
              </option>
            ))}
          </select>
        </div>
      ) : null}

      {items.length === 0 ? (
        <div className="card">
          <span className="muted">
            No samples yet. Use &ldquo;Voice Tray&rdquo; on the Clip tab or right-click any post you
            wrote and pick &ldquo;Add to Shots Voice DNA Tray&rdquo;.
          </span>
        </div>
      ) : (
        <>
          <ul className="sample-list">
            {items.map((item) => (
              <li className="sample-item" key={item.id}>
                <div className="meta-row">
                  <span className="pill">{item.platform}</span>
                  {item.authorHandle ? <span className="muted">{item.authorHandle}</span> : null}
                </div>
                <div className="sample-text">{item.text}</div>
                <div className="btn-row">
                  <button
                    className="btn btn-sm"
                    disabled={!targetSetId}
                    onClick={() => void openInWritingAssistant(item.text)}
                    type="button"
                  >
                    <SparkleIcon aria-hidden="true" size={13} />
                    Import to Voice DNA
                  </button>
                  <button
                    className="btn btn-sm"
                    onClick={() => void onRemove(item.id)}
                    type="button"
                  >
                    <TrashIcon aria-hidden="true" size={13} />
                    Remove
                  </button>
                </div>
              </li>
            ))}
          </ul>

          <div className="btn-row">
            <button className="btn btn-sm" onClick={() => void exportTray('md')} type="button">
              <DownloadSimpleIcon aria-hidden="true" size={13} />
              Export .md
            </button>
            <button className="btn btn-sm" onClick={() => void exportTray('json')} type="button">
              <DownloadSimpleIcon aria-hidden="true" size={13} />
              Export .json
            </button>
            <button className="btn btn-sm" onClick={() => void onClear()} type="button">
              <TrashIcon aria-hidden="true" size={13} />
              Clear tray
            </button>
          </div>
        </>
      )}
    </div>
  )
}
