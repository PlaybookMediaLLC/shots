'use client'

import * as React from 'react'
import { ArrowSquareOutIcon } from '@phosphor-icons/react/dist/ssr/ArrowSquareOut'
import { CheckIcon } from '@phosphor-icons/react/dist/ssr/Check'
import { DownloadSimpleIcon } from '@phosphor-icons/react/dist/ssr/DownloadSimple'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import type { DraftWire } from '@/lib/content-drafts/client'
import { SubstackPlan } from './substack-plan'
import type { SerializedPost } from '@/lib/content-drafts/serialize'
import { assetContentUrl } from '@/lib/editor/asset-url'
import {
  nativeNote,
  noteProfiles,
  noteQuote,
  noteSelection,
  profileAtCaret,
  NOTE_IMAGES,
} from '@/lib/write/substack-note'

/** Native handoff only. No provider call, delivery receipt or scheduled job. */
export function SubstackNoteDialog({
  draft,
  onPlanned,
  zone,
  posts,
  excerpts,
  canEdit,
  canExport,
  onClose,
}: {
  draft: DraftWire
  onPlanned: (saved: DraftWire) => void
  zone: string
  posts: SerializedPost[]
  excerpts: string[]
  canEdit: boolean
  canExport: boolean
  onClose: () => void
}) {
  const current = nativeNote(posts)
  const [source] = React.useState(current)
  const changed = JSON.stringify(source) !== JSON.stringify(current)
  const [text, setText] = React.useState(source.text)
  const [selected, setSelected] = React.useState(source.selected)
  const [durations, setDurations] = React.useState<Record<string, number>>({})
  const original = draft.kind === 'substack' ? (draft.target?.url ?? '') : ''
  const [quote, setQuote] = React.useState(original)
  const [position, setPosition] = React.useState(0)
  const [copied, setCopied] = React.useState('')
  const [error, setError] = React.useState('')
  const field = React.useRef<HTMLTextAreaElement>(null)
  const profiles = React.useMemo(
    () => noteProfiles([source.text, ...excerpts]),
    [source.text, excerpts]
  )
  const suggestions = canEdit && profileAtCaret(text, position, profiles)
  const quoteUrl = noteQuote(quote)
  const video = source.media.find(
    (item, index) => selected.includes(index) && item.kind === 'video'
  )
  const seconds = video ? (durations[video.assetId] ?? null) : null
  const { included, omitted, problem } = noteSelection(source.media, selected, seconds)
  const blocked =
    changed ||
    !canExport ||
    !!problem ||
    (!text.trim() && !included.length) ||
    (!!quote.trim() && !quoteUrl)
  const edited =
    draft.kind === 'substack' && (text !== source.text || quote !== original || omitted.length > 0)
  const copiedCurrent = copied !== '' && copied === text
  const message = changed
    ? 'This draft changed. Reopen the Note to review the latest version.'
    : !canExport
      ? 'Save your draft and complete any required approval before sharing.'
      : problem
  function toggle(index: number) {
    if (selected.includes(index)) setSelected(selected.filter((i) => i !== index))
    else if (source.media[index]?.kind === 'video' || video) setSelected([index])
    else if (selected.length < NOTE_IMAGES) setSelected([...selected, index])
  }
  function insertProfile(handle: string) {
    if (!suggestions) return
    const prefix = text.slice(0, suggestions.start) + `https://substack.com/@${handle} `
    setText(prefix + text.slice(suggestions.end))
    setPosition(prefix.length)
    requestAnimationFrame(() => {
      field.current?.focus()
      field.current?.setSelectionRange(prefix.length, prefix.length)
    })
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(text)
      setCopied(text)
      setError('')
    } catch {
      setError('Clipboard access is blocked. Select the text above and copy it manually.')
      field.current?.select()
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent
        className="max-h-[90dvh] overflow-y-auto sm:max-w-xl"
        data-testid="substack-note"
      >
        <DialogHeader>
          <DialogTitle>Prepare a Substack Note</DialogTitle>
          <DialogDescription>
            {posts.length > 1 ? `Your ${posts.length} posts are combined into one Note. ` : ''}
            Copy the text and save the files, then publish on Substack.
          </DialogDescription>
        </DialogHeader>
        <div className="grid min-w-0 gap-2">
          <Label htmlFor="substack-note-text">Note text</Label>
          <Textarea
            id="substack-note-text"
            ref={field}
            className="min-h-32 resize-y text-base leading-relaxed"
            readOnly={!canEdit}
            value={text}
            onSelect={(event) => setPosition(event.currentTarget.selectionStart)}
            onChange={(event) => {
              setText(event.currentTarget.value)
              setPosition(event.currentTarget.selectionStart)
              setError('')
            }}
          />
          {suggestions ? (
            <div
              aria-label="Previously linked Substack profiles"
              role="group"
              className="flex flex-wrap gap-1"
            >
              {suggestions.matches.map((handle) => (
                <Button
                  key={handle}
                  variant="outline"
                  size="sm"
                  onClick={() => insertProfile(handle)}
                >
                  @{handle}
                </Button>
              ))}
            </div>
          ) : null}
          <p className="text-xs text-muted-foreground">
            {canEdit
              ? 'Edits here apply to this copy only. Type @ and two letters to find previously linked profiles. '
              : ''}
            Select people again on Substack to notify them.
          </p>
        </div>
        {source.media.length ? (
          <section className="grid min-w-0 gap-2" aria-label="Attachments for Substack">
            <div className="flex flex-wrap items-baseline justify-between gap-1">
              <h3 className="text-sm font-medium">Files to attach</h3>
              <span className="text-xs text-muted-foreground">
                Up to 6 images or 1 video · 15 min max
              </span>
            </div>
            <div className="grid grid-cols-3 gap-2 sm:grid-cols-4">
              {source.media.map((item, index) => {
                const on = selected.includes(index)
                const isVideo = item.kind === 'video'
                const label = `${isVideo ? 'Video' : 'Image'} ${index + 1}`
                const url = assetContentUrl(item.assetId)
                return (
                  <div key={`${index}-${item.id}`} className="grid min-w-0 content-start gap-1">
                    <Button
                      variant="ghost"
                      type="button"
                      aria-label={label}
                      aria-pressed={on}
                      disabled={
                        !canEdit || (!on && !video && !isVideo && selected.length >= NOTE_IMAGES)
                      }
                      className={`relative aspect-square h-auto overflow-hidden rounded-lg border p-0 ${on ? 'ring-2 ring-primary ring-offset-1 ring-offset-background' : 'opacity-60'}`}
                      onClick={() => toggle(index)}
                    >
                      {isVideo ? (
                        <video
                          className="size-full object-cover"
                          muted
                          playsInline
                          preload={on ? 'metadata' : 'none'}
                          src={url}
                          onLoadedMetadata={(event) => {
                            const seconds = event.currentTarget.duration
                            setDurations((all) => ({ ...all, [item.assetId]: seconds }))
                          }}
                          onError={() =>
                            setDurations((all) => ({ ...all, [item.assetId]: Number.NaN }))
                          }
                        />
                      ) : (
                        <img
                          className="size-full object-cover"
                          src={url}
                          alt={item.alt}
                          loading="lazy"
                        />
                      )}
                      <span className="absolute inset-x-0 bottom-0 flex items-center justify-between bg-black/65 px-1.5 py-1 text-xs text-white">
                        {label} {on ? <CheckIcon weight="bold" aria-hidden /> : null}
                      </span>
                    </Button>
                    {on && !blocked ? (
                      <Button asChild size="sm" variant="ghost" className="min-w-0 px-1 text-xs">
                        <a
                          href={url}
                          download
                          target="_blank"
                          rel="noreferrer"
                          aria-label={`Save ${label}`}
                        >
                          <DownloadSimpleIcon aria-hidden /> Save
                        </a>
                      </Button>
                    ) : null}
                  </div>
                )
              })}
            </div>
            {video && seconds && Number.isFinite(seconds) ? (
              <p className="text-xs text-muted-foreground">
                Video length · {Math.floor(seconds / 60)}m {Math.floor(seconds % 60)}s
              </p>
            ) : null}
            {omitted.length ? (
              <p role="status" className="break-words text-sm">
                Left out ·{' '}
                {source.media
                  .flatMap((item, index) =>
                    selected.includes(index)
                      ? []
                      : [`${item.kind === 'video' ? 'Video' : 'Image'} ${index + 1}`]
                  )
                  .join(', ')}
                .{canEdit ? ' Deselect a file to change your selection.' : ''}
              </p>
            ) : null}
          </section>
        ) : null}
        {canEdit ? (
          <div className="grid gap-1.5">
            <Label htmlFor="substack-note-quote">Quote an existing Note (optional)</Label>
            <Input
              id="substack-note-quote"
              type="url"
              value={quote}
              placeholder="https://substack.com/@writer/note/c-…"
              onChange={(event) => setQuote(event.currentTarget.value)}
            />
            {quote.trim() ? (
              <p className="text-xs text-muted-foreground">
                {quoteUrl
                  ? 'Open the original and choose Restack with a comment.'
                  : 'Paste a Substack Note link.'}
              </p>
            ) : null}
          </div>
        ) : null}
        {canEdit ? (
          edited ? (
            <p className="text-xs text-muted-foreground">
              These changes apply only to this handoff. Edit the saved Note before moving its date.
            </p>
          ) : (
            <SubstackPlan
              draft={draft}
              text={text}
              media={included}
              quote={quote}
              zone={zone}
              disabled={blocked}
              onPlanned={onPlanned}
            />
          )
        ) : null}
        {message || error ? (
          <p className="text-sm text-destructive" role="alert">
            {message || error}
          </p>
        ) : null}
        {copiedCurrent ? (
          <p role="status" className="text-sm">
            Text copied.{' '}
            {included.length
              ? 'Attach the selected files on Substack.'
              : 'Paste it on Substack to finish.'}
          </p>
        ) : null}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Close
          </Button>
          {text.trim() ? (
            <Button variant="secondary" disabled={blocked} onClick={() => void copy()}>
              {copiedCurrent ? 'Copied' : 'Copy Note'}
            </Button>
          ) : null}
          {blocked ? (
            <Button disabled>Open Substack</Button>
          ) : (
            <Button asChild>
              <a href={quoteUrl ?? 'https://substack.com/home'} target="_blank" rel="noreferrer">
                {quoteUrl ? 'Open original Note' : 'Open Substack'}{' '}
                <ArrowSquareOutIcon aria-hidden />
              </a>
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
