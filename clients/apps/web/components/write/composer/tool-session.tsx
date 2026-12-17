'use client'
import * as React from 'react'
import type { PlateEditor } from '@shots/platejs-editor/platejs/react'
import type { Value } from '@shots/platejs-editor/platejs'
import { toast } from 'sonner'
import { CHANNEL_META } from '@/components/drafts/channel-meta'
import { Button } from '@/components/ui/button'
import { CAPABILITIES } from '@/lib/write/capabilities'
import type { DraftChannel, PlateBody, VersionOptions } from '@/lib/write/document'
import { moveBoundary, textRange } from '@/lib/write/editor-tools'
import { adaptBody, forkVersion, versionFor, withOptions, withVersion } from '@/lib/write/versions'
import { attachmentsIn } from '@/lib/write/media-operations'
import type { Publication } from '@/lib/write/publication'
import { replacePostBody } from './thread-tools'
import type { DraftDocument } from './useDraftDocument'

type Choice = { body: PlateBody; options?: VersionOptions }
export type ToolSession = Choice & {
  id?: string
  channel: DraftChannel
  range?: ReturnType<typeof textRange>
  assets: { video: boolean; assetId: string }[]
  original: DraftDocument
  editor: PlateEditor | null
  revision: string
}
export type ToolProposal = { session: ToolSession; choices: Choice[]; index: number; title: string }
export const OpenEditorTools = React.createContext<((id?: string) => void) | null>(null)
type Inputs = {
  document: DraftDocument
  editor: React.RefObject<PlateEditor | null>
  channel: DraftChannel
  version: number
  editable: boolean
  channels: DraftChannel[]
  show: (review: boolean) => void
  update: (doc: Partial<DraftDocument>) => void
  remount: () => void
}
function revision(doc: DraftDocument, editor: PlateEditor | null) {
  return JSON.stringify([doc, editor?.children])
}
export function useToolSession({
  document: doc,
  editor,
  channel,
  version,
  editable,
  channels,
  show,
  update,
  remount,
}: Inputs) {
  const [session, setSession] = React.useState<ToolSession | null>(null)
  const [proposal, setProposal] = React.useState<ToolProposal | null>(null)
  const [linked, setLinked] = React.useState(false)
  const primary = doc.primaryPlatform
  const current = versionFor(doc.versions, channel)
  const owns = channel === primary || current.mode === 'manual'
  const live = owns ? editor.current : null
  const latest = React.useRef({ doc, channel, editable, live })
  React.useLayoutEffect(() => {
    latest.current = { doc, channel, editable, live: owns ? editor.current : null }
  })
  const open = (id?: string) => {
    if (proposal) {
      toast.info('Finish the current suggestion first.')
      return
    }
    const instance = owns ? editor.current : null
    const body = structuredClone(
      (instance?.children as PlateBody | undefined) ??
        (owns
          ? (current.body ?? (doc.value as PlateBody))
          : adaptBody(doc.value as PlateBody, Boolean(CAPABILITIES[channel].thread)))
    )
    let range: ToolSession['range']
    const selection = instance?.selection
    if (
      selection &&
      ['format', 'hook', 'linkedin-hashtags', 'tiktok-hashtags'].includes(id ?? '')
    ) {
      const { anchor: a, focus: b } = selection
      if (a.path.join('.') === b.path.join('.') && body[a.path[0]]?.type !== 'post_break') {
        try {
          range = textRange(
            body,
            a.path,
            Math.min(a.offset, b.offset),
            Math.max(a.offset, b.offset)
          )
        } catch {
          toast.error('Select text in a single paragraph.')
          return
        }
      } else if (a.path.join('.') !== b.path.join('.')) {
        toast.info('Choose a single run of text to keep links and formatting intact.')
        return
      }
    }
    const assets = (body as Value)
      .flatMap(attachmentsIn)
      .map((a) => ({ assetId: String(a.assetId), video: a.type === 'video' }))
    setSession({
      body,
      channel,
      id,
      editor: instance,
      range,
      assets,
      options: current.options,
      original: doc,
      revision: revision(doc, instance),
    })
    show(false)
  }
  // Slash and hashtag menus remove their trigger before invoking the command.
  const opener = React.useRef(open)
  React.useLayoutEffect(() => {
    opener.current = open
  })
  const openLatest = React.useCallback((id?: string) => opener.current(id), [])
  const stage = (next: ToolProposal) => {
    setLinked(false)
    setProposal(next)
    show(true)
  }
  const candidate = proposal?.choices[proposal.index]
  const stale =
    !!proposal &&
    (!editable ||
      proposal.session.channel !== channel ||
      proposal.session.editor !== live ||
      proposal.session.revision !== revision(doc, live))
  const titleOnly = proposal?.session.id === 'title'
  const followers = React.useMemo(
    () =>
      proposal && primary === channel && !titleOnly
        ? Array.from(
            new Set(
              channels.filter((c) => c !== primary && versionFor(doc.versions, c).mode === 'synced')
            )
          )
        : [],
    [proposal, primary, channel, titleOnly, channels, doc.versions]
  )
  const projected = React.useMemo(() => {
    if (!candidate || !proposal || stale) return null
    let versions = withOptions(doc.versions, channel, candidate.options)
    if (!titleOnly) {
      if (channel === primary) {
        if (!linked)
          for (const other of followers)
            versions = forkVersion(
              versions,
              other,
              doc.value as PlateBody,
              version,
              Boolean(CAPABILITIES[other].thread)
            )
      } else {
        if (!owns)
          versions = forkVersion(
            versions,
            channel,
            doc.value as PlateBody,
            version,
            Boolean(CAPABILITIES[channel].thread)
          )
        versions = withVersion(versions, { ...versionFor(versions, channel), body: candidate.body })
      }
    }
    return {
      value: channel === primary && !titleOnly ? (candidate.body as Value) : doc.value,
      versions,
    }
  }, [
    candidate,
    proposal,
    stale,
    channel,
    doc,
    version,
    primary,
    titleOnly,
    linked,
    owns,
    followers,
  ])
  const discard = () => {
    setProposal(null)
    setSession(null)
    show(true)
  }
  const apply = () => {
    const now = latest.current
    if (
      !proposal ||
      !projected ||
      stale ||
      !now.editable ||
      now.channel !== channel ||
      now.live !== proposal.session.editor ||
      revision(now.doc, now.live) !== proposal.session.revision
    ) {
      toast.error('The draft changed. Discard this suggestion and try again.')
      return
    }
    if (owns && !titleOnly && !live) {
      toast.error('Wait for the editor to load.')
      return
    }
    if (live && !titleOnly) replacePostBody(live, structuredClone(candidate!.body))
    update({
      ...projected,
      ...(live && !titleOnly && channel === primary ? { value: live.children } : {}),
    })
    if (!owns && !titleOnly) remount()
    const applied = JSON.stringify([live?.children, projected.versions])
    discard()
    toast.success(
      'Applied to ' +
        CHANNEL_META[channel].label +
        (linked && followers.length ? ' and linked versions.' : '.'),
      {
        action: {
          label: 'Undo',
          onClick: () => {
            const snapshot = latest.current
            if (
              !snapshot.editable ||
              snapshot.channel !== channel ||
              JSON.stringify([live?.children, snapshot.doc.versions]) !== applied ||
              (live && snapshot.live !== live)
            ) {
              toast.info('The draft has changed. Use the editor history instead.')
              return
            }
            if (live && !titleOnly) replacePostBody(live, structuredClone(proposal.session.body))
            update({
              versions: doc.versions,
              ...(live && !titleOnly && primary === channel ? { value: live.children } : {}),
            })
            if (!owns && !titleOnly) remount()
          },
        },
      }
    )
  }
  return {
    session,
    open: openLatest,
    stage,
    proposal,
    setProposal,
    projected,
    stale,
    discard,
    apply,
    followers,
    linked,
    setLinked,
  }
}

export function InlineReview({
  tools,
  original,
  preview,
  author,
  onPreview,
}: {
  tools: ReturnType<typeof useToolSession>
  original: Publication
  preview: Publication
  author: string
  onPreview: () => void
}) {
  const { proposal, stale, setProposal, linked, setLinked, followers } = tools
  const root = React.useRef<HTMLDivElement>(null)
  React.useEffect(() => {
    root.current?.focus()
  }, [])
  if (!proposal) return null
  const { choices, index, session } = proposal
  const choice = choices[index]
  const posts = preview.serialized.posts
  const thread = session.id === 'thread'
  const manualBreaks = new Set(
    session.body.filter((node) => node.type === 'post_break').map((node) => node.id)
  )
  const breaks = choice.body.filter((node) => node.type === 'post_break')
  const title = session.id === 'title'
  const next = (delta: number) =>
    setProposal({ ...proposal, index: (index + choices.length + delta) % choices.length })
  const move = (i: number, d: -1 | 1) => {
    const body = moveBoundary(choice.body, i, d)
    if (!body) {
      toast.info('No safe break in this direction.')
      return
    }
    setProposal({ ...proposal, choices: [{ ...choice, body }] })
  }
  const copy = (text: string) =>
    void navigator.clipboard.writeText(text).then(
      () => toast.success('Copied'),
      () => toast.error('Copy unavailable. Select the text instead.')
    )
  return (
    <div
      ref={root}
      tabIndex={-1}
      data-testid="inline-tool-review"
      className="mx-auto grid w-full max-w-2xl gap-4 px-4 py-5 outline-none"
      onKeyDown={(e) => {
        if (e.key === 'Escape') tools.discard()
        if (choices.length > 1 && ['ArrowRight', 'ArrowLeft'].includes(e.key)) {
          e.preventDefault()
          next(e.key === 'ArrowRight' ? 1 : -1)
        }
      }}
    >
      <div className="flex flex-wrap items-center gap-2">
        <strong>{author}</strong>
        <span className="text-xs text-muted-foreground">
          {CHANNEL_META[session.channel].label} · Preview only
        </span>
      </div>
      <div className="flex w-fit flex-wrap items-center gap-1 rounded-xl border bg-background p-1 text-xs shadow-sm">
        <span className="rounded-md bg-blue-500/10 px-2 py-1.5 font-medium text-blue-700 dark:text-blue-300">
          {proposal.title}
        </span>
        {choices.length > 1 && (
          <>
            <Button
              size="sm"
              variant="ghost"
              aria-label="Previous suggestion"
              onClick={() => next(-1)}
            >
              ←
            </Button>
            <span aria-live="polite">
              {index + 1} of {choices.length}
            </span>
            <Button size="sm" variant="ghost" aria-label="Next suggestion" onClick={() => next(1)}>
              →
            </Button>
          </>
        )}
        <Button size="sm" variant="ghost" onClick={onPreview}>
          Feed preview
        </Button>
      </div>
      {stale ? (
        <p role="alert">The draft or platform changed. Discard and reopen this tool.</p>
      ) : title ? (
        <>
          <del>{session.options?.youtube?.title}</del>
          <ins className="text-emerald-700 dark:text-emerald-300">
            {choice.options?.youtube?.title}
          </ins>
        </>
      ) : (
        <>
          {posts.map((post, i) => {
            const before = original.serialized.posts[i]?.caption ?? ''
            const changed = before !== post.caption
            let start = 0,
              end = 0
            if (changed && !thread) {
              while (start < before.length && before[start] === post.caption[start]) start++
              while (
                end < Math.min(before.length, post.caption.length) - start &&
                before.at(-1 - end) === post.caption.at(-1 - end)
              )
                end++
            }
            return (
              <div key={post.group} className="grid gap-2">
                {thread && i > 0 && !manualBreaks.has(breaks[i]?.id) && (
                  <div className="flex flex-wrap items-center justify-center gap-1 border-t border-dashed pt-2 text-xs">
                    Move split{' '}
                    <Button size="sm" variant="outline" onClick={() => move(i - 1, -1)}>
                      ↑ Earlier
                    </Button>
                    <Button size="sm" variant="outline" onClick={() => move(i - 1, 1)}>
                      ↓ Later
                    </Button>
                  </div>
                )}
                <p className="whitespace-pre-wrap break-words text-base leading-relaxed">
                  {changed && !thread ? (
                    <>
                      {before.slice(0, start)}
                      <del className="bg-red-500/10 text-red-800 dark:text-red-300">
                        <span className="sr-only">Removed </span>
                        {before.slice(start, before.length - end)}
                      </del>
                      <ins className="bg-emerald-500/15 text-emerald-800 no-underline dark:text-emerald-300">
                        <span className="sr-only">Added </span>
                        {post.caption.slice(start, post.caption.length - end)}
                      </ins>
                      {end ? before.slice(-end) : ''}
                    </>
                  ) : (
                    post.caption
                  )}
                </p>
                <div className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>
                    Post {i + 1} · {post.length} / {preview.serialized.limit} · {post.media.length}{' '}
                    media
                  </span>
                  <Button size="sm" variant="ghost" onClick={() => copy(post.caption)}>
                    Copy
                  </Button>
                </div>
              </div>
            )
          })}
          {thread && (
            <Button
              variant="outline"
              onClick={() => copy(posts.map((p) => p.caption).join('\n\n'))}
            >
              Copy full thread
            </Button>
          )}
        </>
      )}
      {followers.length > 0 && (
        <div className="grid gap-2 rounded-lg border p-3 text-xs">
          <Button
            variant="outline"
            size="sm"
            aria-pressed={linked}
            onClick={() => setLinked(!linked)}
          >
            {linked ? '✓ ' : ''}Also change linked versions
          </Button>
          <p>
            {followers.map((c) => CHANNEL_META[c].label).join(', ')}{' '}
            {linked
              ? 'will follow the new Main text.'
              : 'will keep their current text as independent versions.'}
          </p>
        </div>
      )}
      {session.channel !== session.original.primaryPlatform && !session.editor && !title && (
        <p className="text-xs">Applying creates an independent version for this platform.</p>
      )}
    </div>
  )
}
