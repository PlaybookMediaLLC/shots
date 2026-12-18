'use client'

import * as React from 'react'
import { toast } from 'sonner'
import './draft-prose.css'
import { BaseEditorKit, createEditorKit } from '@shots/platejs-editor/components'
import { PlaceholderPlugin, type FileSize } from '@shots/platejs-editor/@platejs/media/react'
import {
  EditorServicesProvider,
  type EditorServices,
  rehostDataImages,
} from '@shots/platejs-editor/lib'
import { createSlateEditor, KEYS, type Value } from '@shots/platejs-editor/platejs'
import {
  Plate,
  type PlateEditor,
  useEditorRef,
  useEditorMounted,
  useEditorSelector,
  usePlateEditor,
  useReadOnly,
  usePluginOption,
} from '@shots/platejs-editor/platejs/react'
import {
  createYjsPlugin,
  HocuspocusProviderWrapper,
  loadLocalCopy,
  throttleCursor,
  YjsPlugin,
} from '@shots/platejs-editor/collaboration'
import {
  BlockPlaceholderKit,
  BlockSelectionKit,
  createMarkdownKit,
  MediaKit,
  commentPlugin,
  discussionPlugin,
  type TDiscussion,
  AIKit,
  CopilotKit,
} from '@shots/platejs-editor/plugins'
import {
  Editor,
  EditorContainer,
  EditorStatic,
  Toolbar,
  ToolbarButton,
} from '@shots/platejs-editor/ui'
import { ImageIcon } from '@phosphor-icons/react/dist/ssr/Image'
import { PlusIcon } from '@phosphor-icons/react/dist/ssr/Plus'
import { usePreferences } from '@/components/settings/PreferencesProvider'
import { useKeys } from '@/components/write/shortcuts'
import type { DraftDiscussions } from '@/lib/content-drafts/discussions'
import { draftPlainText, POST_BREAK } from '@/lib/content-drafts/serialize'
import { divLinesAsParagraphs } from '@/lib/content-drafts/paste'
import { socialMentionMarkdownRules } from '@/lib/editor/services'
import { cn } from '@/lib/utils'
import { insertMedia } from './media-upload'
import { POST_COLUMN, POST_COLUMN_MEASURE_PX } from './layout'
import { OverLimitPlugin } from './over-limit'
import {
  insertPostBreak,
  leaveHeader,
  PostBar,
  PostBreakPlugin,
  PostHover,
  postRanges,
  PostHeaderContext,
  type PostTools,
  PostToolsContext,
  ThreadLine,
  threadAsRules,
} from './thread'
import { bodyPosts, commentThreads, normalizePosts, postBreak } from '@/lib/write/versions'
import { MEDIA_LIMITS } from '@/lib/write/media-limits'
import type { DraftChannel, PlateBody } from '@/lib/write/document'
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'
import { pendingDraftConnectionError, takePendingDraft } from '@/components/write/pending-draft'
import type { z } from 'zod'
import type { textDirectionSchema } from '@/lib/api/contracts/settings-platform'

// Keep the kit's upload renderer while adding host-specific limits and drop routing.
const UploadPlaceholderPlugin = MediaKit.find(
  (plugin) => plugin.key === PlaceholderPlugin.key
)! as typeof PlaceholderPlugin

/**
 * The document editor for a content draft: the vendored Plate.js editor with
 * the full kit, wired to the platform's uploads and AI. Loaded with
 * next/dynamic on the composer route only, because the kit is heavy.
 */

export type DraftEditorUser = { id: string; name: string }

/** A live session: the collab server's URL and the draft it edits. */
export type DraftCollaboration = {
  draftId: string
  url: string
  generation?: number
  /** A token the page issued with its own render, used for the first connection. */
  issued?: { documentName: string; expiresAt: Date; token: string }
}

function collaborationRoom(session: DraftCollaboration): string {
  return `content-draft:${session.draftId}${session.generation ? `:${session.generation}` : ''}`
}

/** Hashtags the workspace uses, one click from the post. */
function HashtagChips({ hashtags }: { hashtags: string[] }) {
  const editor = useEditorRef()
  return (
    <div className={cn('flex flex-wrap items-center gap-1.5 pb-6', POST_COLUMN)}>
      <span className="text-label text-muted-foreground">Your hashtags</span>
      {hashtags.map((tag) => (
        <Button
          variant="custom"
          size={null}
          className="rounded-full border border-foreground/[0.08] px-2 py-0.5 text-xs text-foreground/65 hover:border-info/40 hover:text-foreground"
          key={tag}
          onClick={() => {
            // At the caret, or at the end of the draft when there is none.
            if (!editor.selection) editor.tf.select(editor.api.end([]))
            editor.tf.insertText(` #${tag}`)
            editor.tf.focus()
          }}
          onMouseDown={(event) => event.preventDefault()}
          type="button"
        >
          #{tag}
        </Button>
      ))}
    </div>
  )
}

export type DraftEditorProps = {
  channel: DraftChannel
  /** The direction text runs in, from Appearance settings. */
  textDirection?: z.infer<typeof textDirectionSchema>
  collaboration: DraftCollaboration | null
  draftId?: string
  onBufferedPaste?: (text: string) => void
  /** The editor, once made: the host restores revisions through it. */
  /** The live editor, then null once it has left the page. */
  onEditor?: (editor: PlateEditor | null) => void
  /** @handles the workspace already writes, offered in the @ picker. */
  handles: string[]
  /** Hashtags the workspace already writes, offered as chips. */
  hashtags: string[]
  /** Each post's header, by its 1-based number in the thread: who it is from. */
  postHeader: (number: number) => React.ReactNode
  /** What each post's bar shows for the platform being edited (count, Ask AI, settings). */
  postTools?: PostTools
  /** The empty post's prompt for the platform being edited, such as "What's happening?". */
  placeholder?: string
  /** The host's buttons after Add to thread and Image, given the editor's import and export. */
  toolbarExtras?: (document: DocumentActions) => React.ReactNode
  /** Plugins the host adds, such as social mentions. */
  extraPlugins?: unknown[]
  /** Collaboration is off for a platform's own version: it saves with the draft. */
  documentName?: string
  /** Comment threads stored with the draft. */
  initialDiscussions: DraftDiscussions
  /** The primary editor stays mounted while a platform version owns the visible text. */
  discussionOwner?: PlateEditor | null
  initialValue: Value
  onChange: (value: Value) => void
  /** Called when someone adds, edits, resolves or deletes a comment. */
  onDiscussionsChange: (discussions: DraftDiscussions) => void
  /** Keep collaboration and its reservation connected while another version is visible. */
  background?: boolean
  /** Pause local input without closing a live collaboration connection. */
  paused?: boolean
  readOnly: boolean
  services: EditorServices
  title: string
  user: DraftEditorUser
}

/** A new body: one post, empty. */
function emptyValue(): Value {
  return [postBreak(), { children: [{ text: '' }], type: 'p' }] as Value
}

function download(blob: Blob, fileName: string): void {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = fileName
  document.body.append(link)
  link.click()
  link.remove()
  URL.revokeObjectURL(url)
}

/** The package reads its mention list from a global (ComposerEditor sets it the same way). */
function setMentionUsers(users: DraftEditorUser[]): void {
  ;(
    globalThis as { __canvasComposerMentionUsers?: DraftEditorUser[] }
  ).__canvasComposerMentionUsers = users
}

/** A stable, readable colour per member for their cursor and presence chip. */
function colorFor(userId: string): string {
  let hash = 0
  for (const character of userId) hash = (hash * 31 + character.charCodeAt(0)) % 360
  return `hsl(${hash} 70% 45%)`
}

async function collabToken(draftId: string, documentName: string): Promise<string> {
  const response = await fetch(
    `/api/v1/content-drafts/${encodeURIComponent(draftId)}/collab-token`,
    {
      method: 'POST',
    }
  )
  if (!response.ok) throw new Error(`Collaboration token refused (${response.status}).`)
  const issued = (await response.json()) as { token: string; documentName: string }
  if (issued.documentName !== documentName)
    throw new Error('The draft was replaced. Reload it to continue editing.')
  return issued.token
}

/**
 * The editor's frame. While comments are open it keeps a column on the right
 * for them, so a thread sits beside the post rather than over the text.
 */
function CommentColumn({ children }: { children: React.ReactNode }) {
  const readOnly = useReadOnly()
  const activeId = usePluginOption(commentPlugin, 'activeId')
  const discussions = usePluginOption(discussionPlugin, 'discussions')
  const open = Boolean(activeId) || discussions.some((discussion) => !discussion.isResolved)
  const wrapper = React.useRef<HTMLDivElement>(null)
  const editor = useEditorRef()
  const [wide, setWide] = React.useState(false)
  React.useEffect(() => {
    if (!wrapper.current) return
    const observer = new ResizeObserver(([entry]) => setWide(entry.contentRect.width >= 900))
    observer.observe(wrapper.current)
    return () => observer.disconnect()
  }, [])
  return (
    <div
      ref={wrapper}
      // A new draft's caret starts on the post's void header, which drops a paste
      // (Slate ignores non-editable targets). Put the paste in the post's text.
      // A plugin in Plate's key pipeline claims the redo shortcut without redoing, so
      // Slate never reaches its own redo. The history (Yjs's undo manager) is intact.
      onKeyDownCapture={(event) => {
        if (
          readOnly ||
          !(event.target instanceof Element) ||
          !event.target.closest('[data-slate-editor]')
        )
          return
        const key = event.key.toLowerCase()
        // Native select-all can include the non-editable header. Give Plate
        // the editable range before the following paste, including on macOS.
        if ((event.metaKey || event.ctrlKey) && key === 'a' && !event.shiftKey && !event.altKey) {
          const start = editor.children[0]?.type === POST_BREAK ? 1 : 0
          if (editor.children.length <= start) return
          const anchor = editor.api.start([start])
          const focus = editor.api.end([])
          if (!anchor || !focus) return
          event.preventDefault()
          event.stopPropagation()
          editor.tf.select({ anchor, focus })
          return
        }
        const redo =
          ((event.metaKey || event.ctrlKey) && event.shiftKey && key === 'z') ||
          (event.ctrlKey && !event.shiftKey && !event.metaKey && key === 'y')
        if (!redo || event.altKey) return
        event.preventDefault()
        event.stopPropagation()
        editor.redo()
      }}
      onPasteCapture={(event) => {
        if (
          readOnly ||
          !(event.target instanceof Element) ||
          !event.target.closest('[data-slate-editor]')
        )
          return
        const clipboard = event.clipboardData
        if (clipboard.files.length > 1 && !clipboard.types.includes('text/html')) {
          event.preventDefault()
          event.stopPropagation()
          editor.tf.withNewBatch(() => insertMedia(editor, clipboard.files, false))
          return
        }
        const html = clipboard.files.length ? '' : clipboard.getData('text/html')
        const lines = html ? divLinesAsParagraphs(html) : null
        const replacing =
          editor.selection &&
          !editor.api.isCollapsed() &&
          !clipboard.files.length &&
          clipboard.getData('text/plain')
        const header = editor.api.isCollapsed() && leaveHeader(editor)
        if (!lines && !header && !replacing) return
        // Handled here, so Slate's own paste handler below does not insert it again.
        event.preventDefault()
        event.stopPropagation()
        if (!lines) return editor.tf.withNewBatch(() => editor.tf.insertData(clipboard))
        const data = new DataTransfer()
        for (const type of clipboard.types)
          if (type !== 'Files')
            data.setData(type, type === 'text/html' ? lines : clipboard.getData(type))
        editor.tf.withNewBatch(() => editor.tf.insertData(data))
      }}
    >
      <EditorContainer
        className={cn('h-auto min-h-[160px]', open && wide && 'pr-80')}
        data-testid="draft-editor"
        data-local-dropzone
      >
        {children}
      </EditorContainer>
    </div>
  )
}

/** Every user the plugin shows needs an avatar URL; stored users carry none. */
function withAvatars(users: DraftDiscussions['users']) {
  return Object.fromEntries(
    Object.entries(users).map(([id, person]) => [id, { avatarUrl: '', id, name: person.name }])
  )
}

/** Reports comment changes, so the composer saves them with the draft. */
function DiscussionsWatcher({
  channel,
  onChange,
  owner,
  stored,
}: {
  channel: DraftChannel
  stored: DraftDiscussions
  onChange: (discussions: DraftDiscussions) => void
  owner?: PlateEditor | null
}) {
  const editor = useEditorRef()
  const threads = usePluginOption(discussionPlugin, 'discussions')
  const users = usePluginOption(discussionPlugin, 'users')
  // Undo can restore the original array by identity. Compare with the last
  // report so that reopening those threads is persisted too.
  const previous = React.useRef({ threads, users })
  // A conflict rebase can add or remove feedback without replacing the Yjs
  // editor. Adopt it in both mounted editors before the next local action.
  const applied = React.useRef(stored)
  React.useLayoutEffect(() => {
    if (applied.current === stored) return
    applied.current = stored
    if (stored.threads === editor.getOption(discussionPlugin, 'discussions')) return
    const next = {
      threads: stored.threads as TDiscussion[],
      users: { ...editor.getOption(discussionPlugin, 'users'), ...withAvatars(stored.users) },
    }
    previous.current = next
    editor.setOption(discussionPlugin, 'users', next.users)
    editor.setOption(discussionPlugin, 'discussions', next.threads)
  }, [editor, stored])
  // Only a change to the threads or people is news: the host's callback is
  // often a new function each render, and reacting to that saved forever.
  const report = React.useEffectEvent((prior: TDiscussion[]) => {
    // Plate records the selection as comment marks. Only classify new
    // native comments. A legacy thread may share text with another version.
    const known = new Set(prior.map((thread) => thread.id))
    const added = threads.filter(
      (thread) => !known.has(thread.id) && thread.documentContent && !('platform' in thread)
    )
    if (added.length) {
      const posts = bodyPosts(editor.children)
      const scoped = threads.map((thread) => {
        if (!added.includes(thread)) return thread
        const post = posts.find(({ blocks }) => commentThreads(blocks).includes(thread.id))
        return post?.id ? { ...thread, scope: 'text', platform: channel, postId: post.id } : thread
      })
      if (scoped.some((thread, index) => thread !== threads[index])) {
        editor.setOption(discussionPlugin, 'discussions', scoped)
        return
      }
    }
    // Keep the background room up to date. Its own watcher persists the
    // shared threads, including undo, without copying platform text.
    if (owner) {
      owner.setOption(discussionPlugin, 'users', users)
      owner.setOption(discussionPlugin, 'discussions', threads)
      return
    }
    onChange({
      threads: threads as DraftDiscussions['threads'],
      users: Object.fromEntries(
        Object.entries(users).map(([id, person]) => [id, { id, name: person.name }])
      ),
    })
  })
  React.useEffect(() => {
    if (threads === previous.current.threads && users === previous.current.users) return
    // A layout update above has superseded this render's plugin snapshot.
    if (
      threads !== editor.getOption(discussionPlugin, 'discussions') ||
      users !== editor.getOption(discussionPlugin, 'users')
    )
      return
    const prior = previous.current.threads
    previous.current = { threads, users }
    report(prior)
  }, [editor, threads, users])
  return null
}

/** Who else is in the draft right now, from the session's awareness; not you in another tab. */
function Presence({ userId }: { userId: string }) {
  const editor = useEditorRef()
  const awareness = editor.getOptions(YjsPlugin).awareness
  const [people, setPeople] = React.useState<{ color: string; key: string; name: string }[]>([])
  React.useEffect(() => {
    // One chip per person: each tab or reconnect is its own awareness client.
    const update = () => {
      const byPerson = new Map<string, { color: string; key: string; name: string }>()
      for (const state of awareness.getStates().values()) {
        const data = (state as { data?: { color?: string; name?: string; userId?: string } }).data
        const key = data?.userId ?? data?.name
        if (data?.name && key && key !== userId && !byPerson.has(key))
          byPerson.set(key, { color: data.color ?? 'gray', key, name: data.name })
      }
      setPeople([...byPerson.values()])
    }
    update()
    awareness.on('change', update)
    return () => awareness.off('change', update)
  }, [awareness, userId])
  return (
    // Who else is here sits above the post, at the column's right edge.
    <div className="flex flex-wrap justify-end gap-1.5 px-6 py-2" data-testid="presence">
      {people.map((person) => (
        <span
          className="flex max-w-48 items-center gap-1 whitespace-nowrap rounded-full px-1.5 py-1 text-label text-foreground"
          key={person.key}
          style={{ background: `color-mix(in srgb, ${person.color} 14%, transparent)` }}
        >
          <span
            aria-hidden="true"
            className="size-1.5 shrink-0 rounded-full"
            style={{ background: person.color }}
          />
          <span className="truncate">{person.name}</span>
        </span>
      ))}
    </div>
  )
}

function fileSlug(title: string): string {
  return (
    title
      .trim()
      .replace(/[^\w-]+/g, '-')
      .replace(/^-|-$/g, '')
      .toLowerCase() || 'draft'
  )
}

/**
 * A toolbar button that inserts at the caret. Pressing it must not move focus
 * out of the editor, and the editor takes focus back after the insert, so
 * typing continues where the insert put the caret.
 */
function InsertButton({
  children,
  editor,
  insert,
  label,
  tooltip,
}: {
  children: React.ReactNode
  editor: PlateEditor
  insert: () => void
  label: string
  tooltip: string
}) {
  return (
    <ToolbarButton
      aria-label={label}
      onClick={() => {
        insert()
        editor.tf.focus()
      }}
      onMouseDown={(event) => event.preventDefault()}
      tooltip={tooltip}
    >
      {children}
    </ToolbarButton>
  )
}

/** The editor's document import and export, for the host's More menu. */
export type DocumentActions = {
  exports: { label: string; run: () => void | Promise<void> }[]
  imports: { accept: string; label: string; onFile: (file: File) => void }[]
}

/**
 * The editor's one-row toolbar: Add to thread and Image, then the host's tools.
 * Formatting lives in the selection toolbar; everything else in the host's More.
 */
function DraftToolbar({
  editor,
  imageInput,
  services,
  title,
  extras,
}: {
  editor: PlateEditor
  imageInput: React.RefObject<HTMLInputElement | null>
  services: EditorServices
  title: string
  extras?: DraftEditorProps['toolbarExtras']
}) {
  const keys = useKeys()
  const useFilenameAsCaption = usePreferences().preferences?.useFilenameAsCaption ?? false
  const importDocument = async (file: File) => {
    try {
      // DOCX support (mammoth, the Word writer) loads on first use.
      const { importDocx } = await import('@shots/platejs-editor/@platejs/docx-io')
      const { nodes } = await importDocx(editor, await file.arrayBuffer())
      if (!services.uploadFile) throw new Error('Uploads are not available.')
      // Imported images arrive inline; store them as workspace assets.
      const stored = await rehostDataImages(nodes as Value, services.uploadFile)
      editor.tf.insertNodes(stored, { at: [editor.children.length] })
      toast.success(`Imported ${file.name}.`)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'The document could not be imported.')
    }
  }
  const importMarkdown = async (file: File) => {
    const nodes = editor.getApi({ key: KEYS.markdown }).markdown.deserialize(await file.text())
    editor.tf.insertNodes(nodes, { at: [editor.children.length] })
  }
  const exportDocument = async () => {
    const { exportToDocx } = await import('@shots/platejs-editor/@platejs/docx-io')
    const blob = await exportToDocx(threadAsRules(editor.children), {
      editorPlugins: BaseEditorKit,
      editorStaticComponent: EditorStatic,
      title,
    })
    download(blob, `${fileSlug(title)}.docx`)
  }
  const exportMarkdown = () => {
    const markdown = editor
      .getApi({ key: KEYS.markdown })
      .markdown.serialize({ value: threadAsRules(editor.children) })
    download(new Blob([markdown], { type: 'text/markdown' }), `${fileSlug(title)}.md`)
  }
  const document: DocumentActions = {
    exports: [
      { label: 'Export DOCX', run: exportDocument },
      { label: 'Export Markdown', run: exportMarkdown },
    ],
    imports: [
      {
        accept: '.docx,application/vnd.openxmlformats-officedocument.wordprocessingml.document',
        label: 'Import DOCX',
        onFile: importDocument,
      },
      { accept: '.md,text/markdown', label: 'Import Markdown', onFile: importMarkdown },
    ],
  }

  return (
    <Toolbar
      aria-label="Draft tools"
      className="flex flex-wrap items-center gap-0.5 rounded-lg border border-border bg-card/95 p-1 shadow-popover backdrop-blur"
    >
      <InsertButton
        editor={editor}
        insert={() => insertPostBreak(editor)}
        label="Add to thread"
        tooltip={`Add to thread: a reply under the post above (${keys.label({ key: 'enter', mod: true })})`}
      >
        <PlusIcon aria-hidden />
      </InsertButton>
      <ToolbarButton
        aria-label="Insert media"
        onClick={() => imageInput.current?.click()}
        tooltip={`Image or video (${keys.label({ key: 'i', mod: true, shift: true })})`}
      >
        <ImageIcon aria-hidden />
      </ToolbarButton>
      <Input
        ref={imageInput}
        type="file"
        multiple
        accept="image/png,image/jpeg,image/webp,image/gif,video/mp4,video/quicktime,video/webm"
        aria-label="Insert media"
        className="hidden"
        onChange={(event) => {
          const input = event.currentTarget
          if (!input.files?.length) return
          insertMedia(editor, input.files, useFilenameAsCaption)
          input.value = ''
        }}
      />
      {extras?.(document)}
    </Toolbar>
  )
}

function SavedDraft({
  value,
  textDirection,
}: Pick<DraftEditorProps, 'textDirection'> & { value: Value }) {
  const editor = React.useMemo(
    () =>
      createSlateEditor({ plugins: BaseEditorKit, value: structuredClone(threadAsRules(value)) }),
    [value]
  )
  return (
    <section aria-label="Saved draft">
      <EditorStatic
        editor={editor}
        className={cn(POST_COLUMN, 'draft-prose min-h-0 pt-1 pb-4 text-body')}
        dir={textDirection}
      />
    </section>
  )
}

export default function DraftEditor(props: DraftEditorProps) {
  const [attempt, setAttempt] = React.useState(0)
  const retry = React.useCallback(() => setAttempt((value) => value + 1), [])
  const initialSession = React.useRef({
    issued: props.collaboration?.issued,
    readOnly: props.readOnly,
  })
  const takeIssued = React.useCallback(() => {
    const issued = initialSession.current.issued
    initialSession.current.issued = undefined
    return initialSession.current.readOnly === props.readOnly ? issued : undefined
  }, [props.readOnly])
  return (
    <DraftEditorSession
      key={`${attempt}-${props.readOnly}`}
      {...props}
      onRetry={retry}
      takeIssued={takeIssued}
    />
  )
}

function DraftEditorSession({
  channel,
  collaboration,
  draftId,
  onBufferedPaste,
  textDirection = 'ltr',
  onEditor,
  handles,
  hashtags,
  postHeader,
  postTools: hostPostTools,
  placeholder = 'Write your post…',
  toolbarExtras,
  extraPlugins,
  documentName,
  initialDiscussions: storedDiscussions,
  discussionOwner,
  initialValue,
  onChange,
  onDiscussionsChange,
  onRetry,
  takeIssued,
  background = false,
  paused = false,
  readOnly,
  services,
  title,
  user,
}: DraftEditorProps & { onRetry: () => void; takeIssued: () => DraftCollaboration['issued'] }) {
  // Read once: later saves must not re-seed the plugin and reset its state.
  const [initialDiscussions] = React.useState(storedDiscussions)
  const useFilenameAsCaption = usePreferences().preferences?.useFilenameAsCaption ?? false
  const withAI = Boolean(services.ai) && !readOnly
  const plugins = React.useMemo(() => {
    const live = collaboration
      ? createYjsPlugin(
          {
            access: readOnly ? 'read' : 'write',
            documentName: documentName ?? collaborationRoom(collaboration),
            getToken: () => {
              const room = documentName ?? collaborationRoom(collaboration)
              const first = takeIssued()
              // Only the first session can use the page token and its original access.
              return first &&
                first.documentName === room &&
                first.expiresAt.getTime() - Date.now() > 15_000
                ? Promise.resolve(first.token)
                : collabToken(collaboration.draftId, room)
            },
            hocuspocusUrl: collaboration.url,
            // WebRTC stays off: it would need our own signaling and TURN servers.
            webrtc: null,
          },
          { color: colorFor(user.id), name: user.name, userId: user.id }
        )
      : null
    const hosted = (extraPlugins ?? []) as (typeof PostBreakPlugin)[]
    return createEditorKit({
      recipe: 'collaborative',
      // Only an explicitly supplied host lookup may replace literal social handles.
      // `dnd` is Plate's document gutter (drag handle and "+" beside every block):
      // posts move from their bar and header, and file drops keep working without it.
      // `exitBreak` would take ⌘⇧↵ (a block above) from the publish review; ⌘↵ is the post break's.
      excludePluginKeys: [
        'dnd',
        'mention',
        'mention_input',
        'autoformatShortcuts',
        'exitBreak',
      ].filter((key) => !hosted.some((plugin) => plugin.key === key)),
      // The AI menu and inline suggestions load only where the host offers AI. They come
      // first, so Tab accepts a suggestion before anything else takes the key.
      additionalPlugins: [
        ...(withAI ? [...CopilotKit, ...AIKit] : []),
        PostBreakPlugin,
        OverLimitPlugin,
        ...hosted,
        ...(live ? [live] : []),
      ],
      // Comments and suggestions are authored by the signed-in member, not
      // the upstream demo users.
      overridePlugins: [
        ...hosted,
        ...createMarkdownKit(socialMentionMarkdownRules()),
        // Extend the configured kit: configure() replaces its deferred renderer.
        UploadPlaceholderPlugin.extend(() => ({
          options: {
            maxFileCount: 20,
            uploadConfig: {
              // Plate's type lists powers of two, but its runtime accepts exact
              // byte strings. The upload service enforces the current plan again.
              image: {
                mediaType: KEYS.img,
                maxFileCount: 20,
                maxFileSize: `${MEDIA_LIMITS.paidImageBytes}B` as FileSize,
              },
              video: {
                mediaType: KEYS.video,
                maxFileCount: 20,
                maxFileSize: `${MEDIA_LIMITS.videoBytes}B` as FileSize,
              },
              pdf: {
                mediaType: KEYS.file,
                maxFileCount: 1,
                maxFileSize: `${MEDIA_LIMITS.pdfBytes}B` as FileSize,
              },
            },
          },
          handlers: {
            onDrop: ({ editor, event }) => {
              const { files } = event.dataTransfer
              if (!files.length) return false
              event.preventDefault()
              event.stopPropagation()
              if (readOnly) return true
              // Use the dropped position and the existing upload/placeholder
              // pipeline. The global screenshot dropzone must not navigate away.
              const at = editor.api.findEventRange(event)
              if (at) editor.tf.select(at)
              insertMedia(editor, files, false)
              return true
            },
          },
        })),
        BlockSelectionKit[0].configure({ options: { disableSelectAll: true } }),
        BlockPlaceholderKit[0].configure({
          // The text shown comes from --post-placeholder, so it follows the platform.
          options: { placeholders: { [KEYS.p]: 'Write your post' } },
        }),
        // Comments sit in a column beside the post once the text reaches its
        // full measure (POST_COLUMN's 48rem); a narrower editor opens them as a
        // popover over the text instead.
        commentPlugin.configure({ options: { overlapWidth: POST_COLUMN_MEASURE_PX } }),
        discussionPlugin.configure({
          options: {
            currentUserId: user.id,
            discussions: initialDiscussions.threads as TDiscussion[],
            users: {
              ...withAvatars(initialDiscussions.users),
              [user.id]: { avatarUrl: '', id: user.id, name: user.name },
            },
          },
        }),
      ],
    })
  }, [
    collaboration,
    documentName,
    extraPlugins,
    initialDiscussions,
    readOnly,
    takeIssued,
    user.id,
    user.name,
    withAI,
  ])
  // Mentions offer the signed-in member and the handles the workspace already
  // writes, instead of the upstream demo list.
  const handleList = handles.join(' ')
  React.useEffect(() => {
    setMentionUsers([
      { id: user.id, name: user.name },
      ...handleList
        .split(' ')
        .filter(Boolean)
        .map((handle) => ({ id: `handle:${handle}`, name: handle })),
    ])
  }, [handleList, user.id, user.name])
  const editor = usePlateEditor({
    plugins,
    readOnly,
    // A live session takes its value from the shared document instead.
    skipInitialization: Boolean(collaboration),
    value: collaboration
      ? undefined
      : initialValue.length > 0
        ? (normalizePosts(initialValue as PlateBody) as Value)
        : emptyValue(),
  })
  const [live, setLive] = React.useState(false)
  const [connectionFailed, setConnectionFailed] = React.useState(false)
  const waitingForConnection = Boolean(collaboration) && !live
  const disposal = React.useRef<ReturnType<typeof setTimeout> | null>(null)
  const reportEditor = React.useEffectEvent((current: PlateEditor | null) => onEditor?.(current))
  React.useEffect(() => {
    // External tools read editor.children immediately. Report the collaborative
    // editor only after its initial snapshot is ready, never the empty shell.
    if (collaboration && !live) return
    reportEditor(editor)
    return () => reportEditor(null)
  }, [collaboration, editor, live])
  const firstValue = React.useRef(initialValue)
  const [initiallyEmpty] = React.useState(() => draftPlainText(initialValue).length === 0)
  React.useEffect(() => {
    if (!collaboration && !readOnly && draftPlainText(firstValue.current).length === 0) {
      editor.tf.select(editor.api.end([])!)
    }
  }, [collaboration, editor, readOnly])
  // Plate renders the editable only once the editor has content; a live
  // session gets it asynchronously, so the editable remounts when it arrives.
  React.useEffect(() => {
    if (!collaboration) return
    if (disposal.current) clearTimeout(disposal.current)
    const yjs = editor.getApi(YjsPlugin).yjs
    const { awareness, ydoc } = editor.getOptions(YjsPlugin)
    let started = false
    let initialized = false
    let initializing = false
    let cancelled = false
    let connected = false
    let provider: HocuspocusProviderWrapper | null = null
    const failed = () => {
      if (cancelled || connected) return
      setConnectionFailed(true)
      if (draftId) pendingDraftConnectionError(draftId, onRetry)
    }
    const timeout = setTimeout(failed, 10_000)
    const ready = () => {
      if (
        !cancelled &&
        initialized &&
        editor
          .getOptions(YjsPlugin)
          ._providers.some((provider) => provider.type === 'hocuspocus' && provider.isSynced)
      ) {
        connected = true
        clearTimeout(timeout)
        setLive(true)
      }
    }
    editor.setOption(YjsPlugin, 'onError', failed)
    // Deferred a tick: React may mount, unmount and remount at once (Strict
    // Mode), and a session cannot connect twice. The discarded mount never starts.
    const room = documentName ?? collaborationRoom(collaboration)
    // Each cursor move is a message the collaboration server authorizes.
    const restoreCursor = throttleCursor(editor.getOptions(YjsPlugin).awareness)
    let local: ReturnType<typeof loadLocalCopy> | null = null
    const start = setTimeout(() => {
      started = true
      // A writer's browser copy loads first: Plate seeds only while no local
      // copy is loading, and a copy that finished after the server sync left a
      // newly opened draft (a recovered backup) empty.
      local = readOnly ? null : loadLocalCopy(room, editor.getOptions(YjsPlugin).ydoc)
      void (local?.ready ?? Promise.resolve())
        .then(() => {
          if (cancelled) return
          const { awareness, providers, ydoc } = editor.getOptions(YjsPlugin)
          const config = providers.find((candidate) => candidate.type === 'hocuspocus')
          if (!config || !('options' in config) || config.type !== 'hocuspocus')
            throw new Error('The draft collaboration provider is unavailable.')
          // Plate's init seeds after five seconds even without a sync. Connect first
          // so a cached snapshot can never be seeded over an existing server document.
          provider = new HocuspocusProviderWrapper({
            awareness,
            doc: ydoc,
            options: config.options,
            onConnect: () => editor.setOption(YjsPlugin, '_isConnected', true),
            onDisconnect: () => editor.setOption(YjsPlugin, '_isConnected', false),
            onError: failed,
            onSyncChange: (synced) => {
              editor.setOption(YjsPlugin, '_isSynced', synced)
              if (cancelled || !synced || !provider) return
              if (initializing) return ready()
              initializing = true
              editor.setOption(YjsPlugin, 'providers', [provider])
              void yjs
                .init({
                  autoConnect: false,
                  autoSelect: 'end',
                  id: room,
                  value:
                    firstValue.current.length > 0
                      ? (normalizePosts(firstValue.current as PlateBody) as Value)
                      : emptyValue(),
                })
                .then(() => {
                  initialized = true
                  ready()
                })
                .catch((error: unknown) => {
                  console.error('[drafts] live session failed', error)
                  failed()
                })
            },
          })
        })
        .catch((error: unknown) => {
          console.error('[drafts] live session failed', error)
          failed()
        })
    }, 0)
    return () => {
      cancelled = true
      clearTimeout(start)
      clearTimeout(timeout)
      // Plate's wrapper skips disconnected/connecting sockets during destruction.
      provider?.provider.destroy()
      if (started) yjs.destroy()
      local?.destroy()
      restoreCursor()
      // Strict Mode immediately reuses the editor; only a discarded session is disposed.
      disposal.current = setTimeout(() => {
        awareness.destroy()
        ydoc.destroy()
      }, 0)
    }
  }, [collaboration, documentName, draftId, editor, onRetry, readOnly])

  const [keyboardInset, setKeyboardInset] = React.useState(0)
  React.useEffect(() => {
    const viewport = window.visualViewport
    if (!viewport) return
    const resize = () => {
      const inset = window.matchMedia('(max-width: 639px)').matches
        ? Math.max(0, window.innerHeight - viewport.height - viewport.offsetTop)
        : 0
      setKeyboardInset(inset)
      // Sheets that open from the bottom (the slash menu on touch) sit above the keyboard too.
      document.documentElement.style.setProperty('--keyboard-inset', `${inset}px`)
    }
    resize()
    viewport.addEventListener('resize', resize)
    viewport.addEventListener('scroll', resize)
    return () => {
      viewport.removeEventListener('resize', resize)
      viewport.removeEventListener('scroll', resize)
    }
  }, [])
  const imageInput = React.useRef<HTMLInputElement>(null)
  const inputDisabled = background || readOnly || paused || waitingForConnection
  const postTools = React.useMemo<PostTools>(
    () => (inputDisabled ? {} : (hostPostTools ?? {})),
    [hostPostTools, inputDisabled]
  )
  return (
    <EditorServicesProvider services={services}>
      <PostHeaderContext.Provider value={postHeader}>
        <PostToolsContext.Provider value={postTools}>
          <Plate
            editor={editor}
            onValueChange={({ value }) => {
              if (!collaboration || live) onChange(value)
            }}
            readOnly={inputDisabled}
          >
            {collaboration ? <Presence userId={user.id} /> : null}
            <DiscussionsWatcher
              channel={channel}
              onChange={onDiscussionsChange}
              owner={discussionOwner}
              stored={storedDiscussions}
            />
            {background ? null : !collaboration || live ? (
              <CommentColumn>
                <PostHover>
                  <ThreadLine />
                  <Editor
                    autoFocus={false}
                    onDragOverCapture={(event) => {
                      if (!inputDisabled && event.dataTransfer.types.includes('Files')) {
                        event.preventDefault()
                        event.dataTransfer.dropEffect = 'copy'
                      }
                    }}
                    onDropCapture={(event) => {
                      if (inputDisabled || !event.dataTransfer.files.length) return
                      // Native files can land in empty space, outside a draggable block.
                      // Handle them once here; block-to-block dragging stays with Plate.
                      event.preventDefault()
                      event.stopPropagation()
                      const range = editor.api.findEventRange(event)
                      if (range) editor.tf.select(range)
                      insertMedia(editor, event.dataTransfer.files, useFilenameAsCaption)
                    }}
                    aria-label="Draft body"
                    className={cn(
                      POST_COLUMN,
                      'draft-prose min-h-0 pt-1 pb-0 text-body [&_[placeholder]]:before:pointer-events-none [&_[placeholder]]:before:absolute [&_[placeholder]]:before:text-muted-foreground [&_[placeholder]]:before:content-[var(--post-placeholder)]'
                    )}
                    dir={textDirection}
                    placeholder={placeholder}
                    style={
                      {
                        '--post-placeholder': JSON.stringify(
                          `${placeholder}   Type / for commands`
                        ),
                      } as React.CSSProperties
                    }
                    variant="default"
                  />
                  <LastPostBar />
                </PostHover>
                <ReadyEditor
                  draftId={draftId}
                  focus={!inputDisabled && initiallyEmpty}
                  onBufferedPaste={onBufferedPaste}
                />
              </CommentColumn>
            ) : (
              <>
                <div
                  className={cn(
                    'flex items-center gap-3 py-3 text-sm text-muted-foreground',
                    POST_COLUMN
                  )}
                >
                  <p role="status">
                    {connectionFailed
                      ? 'Could not connect. Showing the last saved version.'
                      : 'Connecting… Showing the last saved version.'}
                  </p>
                  {connectionFailed ? (
                    <Button variant="outline" size="sm" onClick={onRetry}>
                      Retry connection
                    </Button>
                  ) : null}
                </div>
                <SavedDraft value={firstValue.current} textDirection={textDirection} />
              </>
            )}
            {inputDisabled || hashtags.length === 0 ? null : <HashtagChips hashtags={hashtags} />}
            {inputDisabled ? null : (
              // Mount subscriptions after the shared document has loaded. Otherwise
              // media tools can retain the empty pre-connection value until an edit.
              // The formatting bar floats at the bottom of the page, out of the text's way.
              <div
                // Above the home indicator, so the controls above it stay reachable.
                // inline-size containment keeps that row's width from widening the editor
                // (which would switch comments to the wide side-column layout).
                style={{
                  bottom: `calc(${Math.max(20, keyboardInset)}px + env(safe-area-inset-bottom))`,
                }}
                className={cn(
                  'pointer-events-none sticky z-10 mt-2 flex justify-start [contain:inline-size]',
                  POST_COLUMN
                )}
                data-draft-toolbar
              >
                <div className="pointer-events-auto min-w-0 max-w-full">
                  <DraftToolbar
                    editor={editor}
                    extras={toolbarExtras}
                    imageInput={imageInput}
                    services={services}
                    title={title}
                  />
                </div>
              </div>
            )}
          </Plate>
        </PostToolsContext.Provider>
      </PostHeaderContext.Provider>
    </EditorServicesProvider>
  )
}

/** The last post's bar, under the editable text (earlier posts' bars sit above the next header). */
function LastPostBar() {
  const count = useEditorSelector((editor) => postRanges(editor.children).length, [])
  return <PostBar className={cn(POST_COLUMN, 'mb-6')} number={count} />
}

/** Focus once after Plate has mounted, never while a keystroke is being applied. */
function ReadyEditor({
  draftId,
  focus,
  onBufferedPaste,
}: Pick<DraftEditorProps, 'draftId' | 'onBufferedPaste'> & { focus: boolean }) {
  const editor = useEditorRef()
  const mounted = useEditorMounted()
  const done = React.useRef(false)
  React.useEffect(() => {
    if (!mounted || done.current) return
    done.current = true
    const pending = draftId ? takePendingDraft(draftId) : null
    if (
      pending !== null ||
      (focus && !document.activeElement?.matches('input,textarea,[contenteditable="true"]'))
    ) {
      // Buffered words go to the post's text; a seeded post can end on an attachment.
      const [text] = editor.api.nodes({ at: [], match: (node) => node.type === 'p', reverse: true })
      editor.tf.select(editor.api.end(text ? text[1] : []))
      if (pending?.text) {
        editor.tf.insertText(pending.text)
        if (pending.pasted) onBufferedPaste?.(pending.text)
      }
      editor.tf.focus()
      // On a Home → Publish transition the shell can still be releasing its
      // loading field. Restore the caret only if focus fell back to the page.
      if (pending) {
        const editable = editor.api.toDOMNode(editor)
        requestAnimationFrame(() => {
          if (document.activeElement === document.body && editable?.isConnected) {
            editable.focus({ preventScroll: true })
            editor.tf.focus()
          }
        })
      }
    }
  }, [draftId, editor, focus, mounted, onBufferedPaste])
  return null
}
