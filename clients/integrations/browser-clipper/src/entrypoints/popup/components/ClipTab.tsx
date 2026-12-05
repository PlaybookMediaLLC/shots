import * as React from 'react'
import {
  ArrowSquareOutIcon,
  BookmarkSimpleIcon,
  CopyIcon,
  DownloadSimpleIcon,
  LinkSimpleIcon,
  PencilSimpleLineIcon,
  SparkleIcon,
} from '@phosphor-icons/react'
import {
  buildPublishDraftUrl,
  buildRepurposeUrl,
  createSwipeItem,
  type SocialSetSummary,
} from '../../../lib/api/shots-client'
import { downloadBlob } from '../../../lib/capture/screenshot'
import {
  buildObsidianUri,
  buildSafeFilename,
  buildSwipeContent,
  renderClipMarkdown,
} from '../../../lib/extractors/markdown'
import { platformLabel } from '../../../lib/extractors/platform'
import type { ClipDocument, StoredSettings } from '../../../lib/types'

type ClipTabProps = {
  clip: ClipDocument | null
  settings: StoredSettings
  socialSets: SocialSetSummary[]
  requestOriginPermission: (origin: string) => Promise<void>
  onAddVoiceSample: (title: string, text: string) => Promise<void>
  onStatus: (text: string, tone?: 'neutral' | 'ok' | 'error') => void
  onSelectSocialSet: (id: string) => void
  onOpenSettings: () => void
}

export function ClipTab({
  clip,
  settings,
  socialSets,
  requestOriginPermission,
  onAddVoiceSample,
  onStatus,
  onSelectSocialSet,
  onOpenSettings,
}: ClipTabProps) {
  const initialContent = React.useMemo(() => (clip ? buildSwipeContent(clip) : ''), [clip])
  const [title, setTitle] = React.useState(clip?.title ?? '')
  const [content, setContent] = React.useState(initialContent)
  const [tagsText, setTagsText] = React.useState(clip?.tags.join(', ') ?? 'clipper')
  const [busy, setBusy] = React.useState(false)

  React.useEffect(() => {
    if (!clip) return
    setTitle(clip.title)
    setContent(buildSwipeContent(clip))
    setTagsText(clip.tags.join(', '))
  }, [clip])

  const isEdited = content.trim() !== initialContent.trim()
  const bodyOverride = isEdited ? content.trim() : undefined

  const effectiveDoc: ClipDocument | null = clip
    ? {
        ...clip,
        title: title.trim() || clip.title,
        tags: tagsText
          .split(',')
          .map((tag) => tag.trim().slice(0, 40))
          .filter(Boolean)
          .slice(0, 10),
      }
    : null

  const copyMarkdown = async () => {
    if (!effectiveDoc) return
    try {
      const md = renderClipMarkdown(effectiveDoc, {
        includeFrontmatter: settings.includeFrontmatter,
        bodyOverride,
      })
      await navigator.clipboard.writeText(md)
      onStatus('Copied clean Markdown to clipboard.', 'ok')
    } catch (error) {
      onStatus(error instanceof Error ? error.message : 'Could not copy Markdown.', 'error')
    }
  }

  const downloadMarkdown = async () => {
    if (!effectiveDoc) return
    try {
      const md = renderClipMarkdown(effectiveDoc, {
        includeFrontmatter: settings.includeFrontmatter,
        bodyOverride,
      })
      const filename = buildSafeFilename(effectiveDoc)
      await downloadBlob(new Blob([md], { type: 'text/markdown;charset=utf-8' }), filename)
      onStatus(`Downloaded ${filename}.`, 'ok')
    } catch (error) {
      onStatus(error instanceof Error ? error.message : 'Could not download Markdown.', 'error')
    }
  }

  const sendToObsidian = async () => {
    if (!effectiveDoc) return
    try {
      const { uri, truncated } = buildObsidianUri(effectiveDoc, {
        vault: settings.obsidianVault,
        folder: settings.obsidianFolder,
        includeFrontmatter: settings.includeFrontmatter,
        bodyOverride,
      })
      await browser.tabs.create({ url: uri })
      onStatus(
        truncated
          ? 'Opened Obsidian (content truncated for URI limit; download .md for full text).'
          : 'Handed clip to Obsidian.',
        'ok'
      )
    } catch (error) {
      onStatus(
        error instanceof Error
          ? error.message
          : 'Could not hand off to Obsidian; use Download .md instead.',
        'error'
      )
    }
  }

  const saveSwipe = async () => {
    if (!effectiveDoc) return
    if (!settings.apiKey.trim()) {
      onStatus('Add a Shots API key (draft:write) in Settings to save to Swipe File.', 'error')
      onOpenSettings()
      return
    }
    setBusy(true)
    try {
      // Request optional host permission immediately inside click user gesture.
      await requestOriginPermission(settings.origin)
      onStatus('Saving to Shots Swipe File…')
      await createSwipeItem(settings.origin, settings.apiKey, {
        title: effectiveDoc.title.slice(0, 140),
        content: buildSwipeContent(effectiveDoc, content),
        authorHandle: effectiveDoc.authorHandle?.slice(0, 80) ?? null,
        platform: effectiveDoc.platform,
        socialSetId: settings.socialSetId || null,
        sourceUrl: /^https?:\/\//i.test(effectiveDoc.sourceUrl)
          ? effectiveDoc.sourceUrl.slice(0, 500)
          : null,
        tags: effectiveDoc.tags.length > 0 ? effectiveDoc.tags : ['clipper'],
      })
      onStatus('Saved to your Shots Swipe File.', 'ok')
    } catch (error) {
      onStatus(error instanceof Error ? error.message : 'Failed to save swipe item.', 'error')
    } finally {
      setBusy(false)
    }
  }

  const openDraft = async () => {
    if (!effectiveDoc) return
    try {
      const text = [content.trim(), effectiveDoc.sourceUrl].filter(Boolean).join('\n\n')
      await browser.tabs.create({ url: buildPublishDraftUrl(settings.origin, text) })
    } catch (error) {
      onStatus(error instanceof Error ? error.message : 'Could not open Shots Publish.', 'error')
    }
  }

  const openRepurpose = async () => {
    if (!effectiveDoc || !/^https?:\/\//i.test(effectiveDoc.sourceUrl)) {
      onStatus('Open a public http(s) page to repurpose its URL.', 'error')
      return
    }
    try {
      await browser.tabs.create({ url: buildRepurposeUrl(settings.origin, effectiveDoc.sourceUrl) })
    } catch (error) {
      onStatus(error instanceof Error ? error.message : 'Could not open Repurpose URL.', 'error')
    }
  }

  if (!clip) {
    return (
      <div className="panel">
        <div className="card">
          <strong>Nothing clippable on this tab</strong>
          <span className="muted">
            Open any web page, X post/thread, LinkedIn post, Hacker News thread, or GitHub release
            and click the Shots icon.
          </span>
        </div>
      </div>
    )
  }

  return (
    <div className="panel">
      <div className="meta-row">
        <span className="pill pill-blue">{platformLabel(clip.platform)}</span>
        {clip.authorHandle ? <span className="pill">{clip.authorHandle}</span> : null}
        {clip.posts.length > 1 ? (
          <span className="pill">{clip.posts.length} posts in thread</span>
        ) : null}
      </div>

      <div className="field">
        <label htmlFor="clip-title">Title</label>
        <input
          id="clip-title"
          className="input"
          value={title}
          maxLength={140}
          onChange={(e) => setTitle(e.target.value)}
        />
      </div>

      <div className="field">
        <label htmlFor="clip-content">Extracted text (editable)</label>
        <textarea
          id="clip-content"
          className="textarea"
          rows={5}
          value={content}
          onChange={(e) => setContent(e.target.value)}
        />
      </div>

      <div className="field">
        <label htmlFor="clip-tags">Tags (comma separated)</label>
        <input
          id="clip-tags"
          className="input"
          value={tagsText}
          onChange={(e) => setTagsText(e.target.value)}
        />
      </div>

      {socialSets.length > 0 ? (
        <div className="field">
          <label htmlFor="clip-set">Destination Social Set (optional)</label>
          <select
            id="clip-set"
            className="select"
            value={settings.socialSetId}
            onChange={(e) => onSelectSocialSet(e.target.value)}
          >
            <option value="">Workspace default</option>
            {socialSets.map((set) => (
              <option key={set.id} value={set.id}>
                {set.name}
              </option>
            ))}
          </select>
        </div>
      ) : null}

      <div className="section-label">Send to Shots</div>
      <div className="btn-row">
        <button
          className="btn btn-primary"
          disabled={busy || !content.trim()}
          onClick={() => void saveSwipe()}
          type="button"
        >
          <BookmarkSimpleIcon aria-hidden="true" size={14} weight="bold" />
          {busy ? 'Saving…' : 'Save to Swipe File'}
        </button>
        <button
          className="btn"
          disabled={!content.trim()}
          onClick={() => void onAddVoiceSample(title.trim() || clip.title, content.trim())}
          type="button"
        >
          <SparkleIcon aria-hidden="true" size={14} />
          Voice Tray
        </button>
      </div>
      <div className="btn-row">
        <button className="btn btn-sm" onClick={() => void openDraft()} type="button">
          <PencilSimpleLineIcon aria-hidden="true" size={13} />
          Draft in Shots
        </button>
        <button className="btn btn-sm" onClick={() => void openRepurpose()} type="button">
          <LinkSimpleIcon aria-hidden="true" size={13} />
          Repurpose URL
        </button>
      </div>

      <div className="section-label">Free Local Export (No Account Needed)</div>
      <div className="btn-row">
        <button className="btn btn-sm" onClick={() => void copyMarkdown()} type="button">
          <CopyIcon aria-hidden="true" size={13} />
          Copy .md
        </button>
        <button className="btn btn-sm" onClick={() => void downloadMarkdown()} type="button">
          <DownloadSimpleIcon aria-hidden="true" size={13} />
          Download .md
        </button>
        <button className="btn btn-sm" onClick={() => void sendToObsidian()} type="button">
          <ArrowSquareOutIcon aria-hidden="true" size={13} />
          Obsidian
        </button>
      </div>
    </div>
  )
}
