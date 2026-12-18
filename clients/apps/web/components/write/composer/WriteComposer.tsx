'use client'

import { useWriteRouter } from '@/components/write/write-context'

import * as React from 'react'
import { InlineReview, OpenEditorTools, useToolSession } from './tool-session'
import { LinkCards } from './link-cards'
import dynamic from 'next/dynamic'
import { useSearchParams } from 'next/navigation'
import { EyeIcon as Eye } from '@phosphor-icons/react/dist/ssr/Eye'
import { ChatIcon as MessageSquare } from '@phosphor-icons/react/dist/ssr/Chat'
import { SidebarIcon as PanelRight } from '@phosphor-icons/react/dist/ssr/Sidebar'
import { ShareIcon as Share2 } from '@phosphor-icons/react/dist/ssr/Share'
import { SparkleIcon as Sparkles } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { ListPlusIcon as ListPlus } from '@phosphor-icons/react/dist/ssr/ListPlus'
import { InfoIcon } from '@phosphor-icons/react/dist/ssr/Info'
import { ScissorsIcon } from '@phosphor-icons/react/dist/ssr/Scissors'
import { CaretRightIcon } from '@phosphor-icons/react/dist/ssr/CaretRight'
import { DotsThreeIcon } from '@phosphor-icons/react/dist/ssr/DotsThree'
import { XIcon } from '@phosphor-icons/react/dist/ssr/X'
import { toast } from 'sonner'
import type { Value } from '@shots/platejs-editor/platejs'
import type { PlateEditor } from '@shots/platejs-editor/platejs/react'
import { connectHref } from '@/components/settings/social-sets/api'
import { Pill } from '@/components/platform-ui'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { CHANNEL_META, ChannelIcon } from '@/components/drafts/channel-meta'
import { DraftPosts } from '@/components/drafts/DraftPosts'
import type { DraftCollaboration, DraftEditorUser } from '@/components/drafts/DraftEditor'
import {
  BrandSettingsButton,
  openBrandSettings,
  settingsOpen,
} from '@/components/drafts/DraftSettingsDrawer'
import { usePreferences } from '@/components/settings/PreferencesProvider'
import { ReviewControls } from '@/components/drafts/DraftTools'
import {
  appendPost,
  deletePost,
  movePost,
  postRanges,
  splitPostAtCaret,
} from '@/components/drafts/thread'
import { overflowStart, type PostExcess, setOverLimit } from '@/components/drafts/over-limit'
import { POST_COLUMN } from '@/components/drafts/layout'
import {
  DraftRequestError,
  type DraftPostWire,
  type DraftWire,
  draftsApi,
} from '@/lib/content-drafts/client'
import { currentPosts, draftPostsState, draftStatus } from '@/lib/content-drafts/post-status'
import { renderBlockImages } from '@/lib/content-drafts/render-blocks'
import {
  serializeDraft,
  type BlockImages,
  channelForPlatform,
  draftPlainText,
  POST_BREAK,
  platformLabel,
  renderableBlockCount,
} from '@/lib/content-drafts/serialize'
import { platformEditorServices } from '@/lib/editor/services'
import { extractLinksForReply } from '@/lib/content-drafts/x-links'
import { useTRPCClient } from '@/lib/trpc/react'
import { engagementAutomation } from '@/lib/write/automation'
import { CAPABILITIES } from '@/lib/write/capabilities'
import { writeApi } from '@/lib/write/client'
import { blankDraftContext, rememberChannels, takeOffNotice } from '@/lib/write/composing-session'
import { type DraftChannel, type PlateBody, type VersionOptions } from '@/lib/write/document'
import { useInlineSuggestionsEnabled } from '@/lib/write/inline-suggestions'
import { buildPublication, isStory } from '@/lib/write/publication'
import { splitThread } from '@/lib/write/split-thread'
import { convertLegacyBlocks, legacyCount } from '@/lib/write/legacy-blocks'
import {
  adaptBody,
  bodyFor,
  bodyPosts,
  forkVersion,
  otherPlatformNamed,
  versionFor,
  withOptions,
  withVersion,
} from '@/lib/write/versions'
import { cn } from '@/lib/utils'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import { useIsMobile } from '@/hooks/use-mobile'
import { SetDot } from '../sets'
import { useKeys, useShortcuts } from '../shortcuts'
import { DraftsDrawerButton } from '../WriteFrame'
import { DestinationSummary } from '../destination-summary'
import { PLACEHOLDERS, PostAuthor, PostCount } from './post-identity'
import { hasPendingAudience, createWritingDraft } from '../pending-draft'
import { draftHref, useWrite, type WriteSet } from '../write-context'
import { CommentsPanel } from './comments'
import { LinkedQuotes } from './linked-quotes'
import { linkedDraftId } from '@/lib/write/linked-quotes'
import { useExclusiveEditing } from './useExclusiveEditing'
import { CoachAndGrowthBar } from './coach-panel'
import { ReviewDialog } from './review-dialog'
import { ThreadTools, replacePostBody } from './thread-tools'
import { PasteSplit, type PasteChoice } from '../paste-split'
import { pastePieces } from '@/lib/write/paste-split'
import { importedBody } from '@/lib/write/import-text'
import { seriesTitle } from '@/lib/write/series'
import { ArticleTools } from './article-tools'
import { MemberComments } from './member-comments'
import {
  CompareDialog,
  ActivePlatform,
  allChannels,
  InlineConnectBanner,
  ManualVersionNotice,
  OptionsChip,
  PlatformTabs,
  SyncedVersion,
  tabChannels,
  toggledPlatforms,
} from './platforms'
import { PostSettingRequestContext, PostSettingsTools, type PostSettingRequest } from './post-tools'
import { PreviewPanel, type PreviewItem, type PreviewSelection } from './preview'
import { PropertiesPanel } from './properties'
import {
  type DockChoice,
  ScheduleDock,
  blockerFixLabel,
  PublishReview,
  type ScheduleBlocker,
  scheduleBlockers,
  ScheduleDialog,
  type ScheduleContext,
} from './schedule'
import { socialSetHref } from '@/components/workspace/settings-sections'
import { BackupsBrowser, ShareDialog } from './share-backups'
import { openAssistant, useAssistantStore } from '@/components/assistant/assistant-store'
import { useWriteAbility } from './useWriteAbility'
import { withAssetDescription } from '@/lib/write/media-operations'
import { PreviewImageDescription } from './describe-images'
import { IncomingMedia } from './incoming-media'
import { waitForIncomingMedia } from '@/lib/platform/incoming-media'
import { MediaImportDialog } from './media-import-dialog'
import { MediaStrip } from './media-strip'
import { withBrowserScope } from '@/lib/auth/browser-scope'
import { attachmentsIn } from '@/lib/write/media-operations'
import { mediaSwitches } from '@/lib/write/platform-rules'
import { CopyPollDialog } from './copy-poll'
import { PasteThreadDialog } from './paste-thread'
import type { PostPoll } from '@/lib/write/document'
import type { GoogleDriveConfig } from '@/lib/write/google-drive'
import { type RefineApi, RefineProvider, replacePost } from './refine'
import { EditorAIHostPlugin } from './ai-review'
import { REFINE_LABELS } from '@/lib/write/refine-actions'
import { ComposerCommandsContext, type ComposerTool, type Snippet } from './commands'
import { ComposerToolbar } from './composer-toolbar'
import { SelectionToolbarPlugin } from './selection-toolbar'
import { SlashMenuPlugin } from './slash-menu'
import { HashtagPlugins, HashtagsContext } from './hashtags'
import { QuietShortcutPlugins } from './quiet-shortcuts'
import { PlainPastePlugin } from './plain-paste'
import {
  setMentionLookup,
  SocialMentionPlugin,
  SocialMentionInputPlugins,
  SocialMentionContext,
} from './social-mention'
import { type SaveState, useDraftDocument } from './useDraftDocument'
import { VersionOptionsBar } from './version-options'
import { VideoOptions } from './video-options'

// The editor kit is heavy; only the composer loads it, after the page renders.
const SubstackNoteDialog = dynamic(() =>
  import('./substack-note').then((module) => module.SubstackNoteDialog)
)

const DraftEditor = dynamic(() => import('@/components/drafts/DraftEditor'), {
  loading: () => (
    <div className="min-h-[420px] p-6 text-sm text-muted-foreground">Loading editor…</div>
  ),
  ssr: false,
})

/** What the header's publishing buttons start. */
type PublishAction = 'publish' | 'queue' | 'schedule'

/** The panels beside the draft. */
const EditorToolsPanel = dynamic(() => import('./editor-tools-panel'))

type Panel = 'tools' | 'properties' | 'preview' | 'comments' | 'options'

/** The dialogs the composer opens. */
type Dialog =
  | 'substack-note'
  | 'schedule'
  | 'queue'
  | 'publish'
  | 'share'
  | 'backups'
  | 'compare'
  | 'media'
  | 'copy-poll'
  | 'paste'
  | null

/**
 * Plugins Write adds to the editor; stable, so the editor is built once. Typed
 * loosely on purpose: inferring one union of all their plugin types doubled
 * the type checker's memory (CI's typecheck ran out of heap).
 */
const WRITE_PLUGINS: unknown[] = [
  SocialMentionPlugin,
  ...SocialMentionInputPlugins,
  SlashMenuPlugin,
  SelectionToolbarPlugin,
  EditorAIHostPlugin,
  ...HashtagPlugins,
  ...QuietShortcutPlugins,
  PlainPastePlugin,
]

/** What the save state reads as. */
const SAVE_LABELS: Record<SaveState, string> = {
  conflict: 'Resolve conflict',
  error: 'Not saved',
  offline: 'Offline: will save when back',
  saved: 'Saved',
  saving: 'Saving…',
  unsaved: 'Editing…',
}

/**
 * Keeps a sticky side panel within the part of its scrolling area that shows.
 * The Publish tabs above that area come and go with the sidebar, so the panel
 * reads the area's height instead of the frame's.
 */
function fitToScroller(panel: HTMLElement | null) {
  const scroller = panel?.closest('main')
  if (!panel || !scroller) return
  const fit = () => panel.style.setProperty('max-height', `${scroller.clientHeight}px`)
  fit()
  const observer = new ResizeObserver(fit)
  observer.observe(scroller)
  return () => observer.disconnect()
}

// Keep focused controls clear of the sticky header and publishing actions.
// Both bars wrap as destinations, validation messages and pane widths change.
function reserveScrollSpace(bar: HTMLElement | null) {
  const scroller = bar?.closest('main')
  if (!bar || !scroller) return
  const side = bar.tagName === 'HEADER' ? 'scroll-padding-top' : 'scroll-padding-bottom'
  const measure = () => scroller.style.setProperty(side, `${bar.offsetHeight}px`)
  measure()
  const observer = new ResizeObserver(measure)
  observer.observe(bar)
  return () => {
    observer.disconnect()
    scroller.style.removeProperty(side)
  }
}

/**
 * The Write composer (RFC 025). The draft is its primary body plus a version
 * per platform; the tab being edited is UI state only. Destinations,
 * versions, options and the body save together against the draft's version.
 * Previews, the review and the schedule all use the publication the backend
 * receives.
 */

export function WriteComposer({
  aiEnabled,
  collabToken = null,
  collabUrl,
  draft: initial,
  drive = null,
  giphy = false,
  senja = false,
  layout = 'page',
  posts: initialPosts,
  requireApproval,
  set,
  user,
  vocabulary,
}: {
  aiEnabled: boolean
  /** The first collaboration token, issued with the page. */
  collabToken?: DraftCollaboration['issued'] | null
  collabUrl: string | null
  draft: DraftWire
  /** Google Picker's keys, or null while Drive import is not set up. */
  drive?: GoogleDriveConfig | null
  /** Whether GIF search is approved and configured. */
  giphy?: boolean
  /** Whether the workspace saved its Senja API key. */
  senja?: boolean
  /**
   * `page`: the Publish page, where Preview takes the draft's place.
   * `workspace`: the publishing workspace over the screenshot editor, where
   * the preview stays beside the draft so every edit shows as it is typed.
   */
  layout?: 'page' | 'workspace'
  posts: DraftPostWire[]
  requireApproval: boolean
  set: WriteSet | null
  user: DraftEditorUser
  vocabulary: { handles: string[]; hashtags: string[] }
}) {
  const router = useWriteRouter()
  const params = useSearchParams()
  const { alt, mod } = useKeys()
  const narrow = useIsMobile()
  const trpcClient = useTRPCClient()
  const {
    beforeLeaveRef,
    draftCommandsRef,
    openPreviewRef,
    archiveRef,
    syncActiveRef,
    canEdit: canEditDraft,
    canPublish: mayPublish,
    canReview,
    canManageSets,
    data: library,
    nextDraftRef,
    showSaved,
  } = useWrite()
  // Only the primary editor has a live room. Keep its session connected
  // while another tab has reserved the editor, so edits still arrive.
  const [primaryEditor, setPrimaryEditor] = React.useState<PlateEditor | null>(null)
  const editing = useExclusiveEditing(collabUrl && canEditDraft ? primaryEditor : null)
  const waitingForRoom = Boolean(collabUrl) && canEditDraft && !primaryEditor
  const canEdit = canEditDraft && !editing.blocked && !waitingForRoom
  const manualNote = initial.kind === 'substack'
  const canHandoff = mayPublish && !editing.blocked && !waitingForRoom
  const canPublish = canHandoff && !manualNote
  const {
    bumpEditorKey,
    conflict,
    discardConflict,
    discussions,
    document,
    editorKey,
    flush,
    onDiscussionsChange,
    reloadLatest,
    restoreConflict,
    saveState,
    server,
    setServer,
    update,
    verifyReview,
    versionRef: version,
  } = useDraftDocument({
    canEdit: canEditDraft,
    collaborating: Boolean(collabUrl),
    draft: initial,
    onSaved: (saved) =>
      showSaved({
        channelConnectionIds: saved.channelConnectionIds,
        excerpt: draftPlainText(saved.body).slice(0, 180),
        id: saved.id,
        title: saved.title,
        updatedAt: saved.updatedAt,
      }),
  })
  // The list follows what is typed, not the save that confirms it seconds later.
  const [opened] = React.useState(document)
  const typed = document === opened ? null : document
  // The opening blocks give the excerpt without serializing a long draft per keystroke.
  const excerpt =
    typed &&
    draftPlainText(Array.isArray(typed.value) ? typed.value.slice(0, 12) : typed.value).slice(
      0,
      180
    )
  const title = typed && (typed.title.trim() || 'Untitled draft')
  React.useEffect(() => {
    if (excerpt === null || title === null) return
    // A transition, so redrawing the list never holds up the next keystroke.
    React.startTransition(() =>
      showSaved({ excerpt, id: initial.id, title, updatedAt: new Date().toISOString() })
    )
  }, [excerpt, initial.id, showSaved, title])
  // Only the first render's token: each refresh issues another, and a new
  // collaboration object would rebuild the editor under the writer's caret.
  const [issued] = React.useState(collabToken)
  const collaboration = React.useMemo(
    () =>
      collabUrl
        ? {
            draftId: initial.id,
            url: collabUrl,
            generation: server.collabGeneration,
            issued: issued ?? undefined,
          }
        : null,
    [collabUrl, initial.id, issued, server.collabGeneration]
  )
  const flushScratchpadRef = React.useRef<(() => Promise<void>) | null>(null)
  React.useEffect(() => {
    beforeLeaveRef.current = async () => {
      try {
        await Promise.all([flush(), flushScratchpadRef.current?.()])
      } catch (error) {
        toast.error('Your changes are not saved. Retry saving before leaving this draft.')
        throw error
      }
    }
    return () => {
      beforeLeaveRef.current = null
    }
  }, [beforeLeaveRef, flush])
  React.useEffect(() => {
    syncActiveRef.current = async (saved) => {
      if (saved) setServer(saved)
      else await reloadLatest(false)
    }
    return () => {
      syncActiveRef.current = null
    }
  }, [reloadLatest, setServer, syncActiveRef])
  const textDirection = usePreferences().preferences?.textDirection ?? 'ltr'
  // In the workspace, a wide screen keeps a second column beside the draft:
  // the preview, or whichever panel was opened instead of it.
  const split = layout === 'workspace' && !narrow
  const [panelWidth, setPanelWidth] = React.useState(420)
  const resize = React.useRef<{ x: number; width: number } | null>(null)
  const panelLimits = React.useCallback(
    (scroller: number) =>
      split ? { max: Math.round(scroller * 0.65), min: 320 } : { max: 640, min: 256 },
    [split]
  )
  const [tab, setTab] = React.useState<DraftChannel | null>(null)
  const assistantOpen = useAssistantStore((state) => state.open)
  const [panel, setPanel] = React.useState<Panel | null>(() => {
    const asked = params.get('panel')
    return asked === 'properties' || asked === 'preview' || asked === 'comments' ? asked : null
  })
  const [dialog, setDialog] = React.useState<Dialog>(() =>
    params.has('attach')
      ? 'media'
      : params.get('panel') === 'backups'
        ? 'backups'
        : !manualNote && params.get('panel') === 'schedule'
          ? 'schedule'
          : null
  )
  const [focus, setFocus] = React.useState(false)
  // Where two blockers are fixed: the edit conflict and the review.
  const conflictBanner = React.useRef<HTMLDivElement>(null)
  const reviewControls = React.useRef<HTMLSpanElement>(null)
  // The preview starts on a phone, where most posts are read.
  const [previewSelection, setPreviewSelection] = React.useState<PreviewSelection>({
    channel: null,
    device: 'iPhone 16',
  })
  const focusRoot = React.useRef<HTMLDivElement>(null)
  React.useEffect(() => {
    if (!focus || !focusRoot.current) return
    // Hide the library and application chrome without remounting the editor.
    // Inert also removes their controls from keyboard and accessibility focus.
    const hidden: { element: HTMLElement; hidden: HTMLElement['hidden']; inert: boolean }[] = []
    let branch: HTMLElement = focusRoot.current
    while (branch.parentElement) {
      for (const sibling of branch.parentElement.children) {
        if (
          sibling === branch ||
          !(sibling instanceof HTMLElement) ||
          ['SCRIPT', 'STYLE', 'LINK'].includes(sibling.tagName)
        )
          continue
        hidden.push({ element: sibling, hidden: sibling.hidden, inert: sibling.inert })
        sibling.hidden = true
        sibling.inert = true
      }
      if (branch.parentElement === branch.ownerDocument.body) break
      branch = branch.parentElement
    }
    return () => {
      for (const previous of hidden) {
        previous.element.hidden = previous.hidden
        previous.element.inert = previous.inert
      }
    }
  }, [focus])
  const [description, setDescription] = React.useState<{ assetId: string; alt: string } | null>(
    null
  )
  const [compact, setCompact] = React.useState(false)
  const shareButton = React.useRef<HTMLButtonElement>(null)
  const [posts, setPosts] = React.useState(initialPosts)
  const editor = React.useRef<PlateEditor | null>(null)
  const editorChannel = React.useRef<DraftChannel | null>(null)
  const [copiedPoll, setCopiedPoll] = React.useState<{
    channel: DraftChannel
    poll: PostPoll
  } | null>(null)
  const [manualEditor, setManualEditor] = React.useState<{
    channel: DraftChannel
    instance: PlateEditor
  } | null>(null)
  const primary = document.primaryPlatform
  const accounts = React.useMemo(
    () => (manualNote ? [] : (set?.accounts ?? [])),
    [manualNote, set?.accounts]
  )
  const enabled = document.channelConnectionIds
  const channels = tabChannels(accounts, enabled, primary)
  // A switched-off platform keeps its tab, so it can be read and switched back on.
  const available = accounts.filter(
    (item) => enabled.includes(item.id) && item.health === 'connected'
  )
  const opening =
    available.find((item) => item.channel === primary)?.channel ?? available[0]?.channel ?? primary
  const active =
    tab && allChannels(accounts, primary).includes(tab)
      ? tab
      : hasPendingAudience(initial.id)
        ? primary
        : opening
  // The primary room stays connected on manual and synced versions. Point
  // tools only at the visible editor, including when returning to the primary.
  const editorInstance =
    active === primary
      ? primaryEditor
      : manualEditor?.channel === active
        ? manualEditor.instance
        : null
  React.useLayoutEffect(() => {
    editor.current = editorInstance
    editorChannel.current = editorInstance ? active : null
    return () => {
      editor.current = null
      editorChannel.current = null
    }
  }, [active, editorInstance])
  // The editor's AI menu lists Refine's reviewed rewrites beside its own streamed ones.
  const refineApi = React.useRef<RefineApi | null>(null)
  const [inlineSuggestions, setInlineSuggestions] = useInlineSuggestionsEnabled()
  const services = React.useMemo(() => {
    if (!aiEnabled) return platformEditorServices(trpcClient)
    const presets = (Object.keys(REFINE_LABELS) as (keyof typeof REFINE_LABELS)[]).filter(
      (action) => action !== 'custom'
    )
    const actions = [
      ...presets.map((action) => ({
        group: 'Rewrite and review',
        label: REFINE_LABELS[action],
        onSelect: () => refineApi.current?.run({ action }),
      })),
      ...presets.map((action) => ({
        group: 'Every post',
        label: `Every post: ${REFINE_LABELS[action]}`,
        onSelect: () => refineApi.current?.run({ action, scope: 'draft' as const }),
      })),
      ...channels
        .filter((other) => other !== active)
        .map((other) => ({
          group: 'Other platforms',
          label: `Rewrite for ${CHANNEL_META[other].label}`,
          onSelect: () =>
            refineApi.current?.run({
              action: 'custom',
              prompt: `Rewrite this for ${CHANNEL_META[other].label}, in its style and within its limits.`,
              target: other,
            }),
        })),
    ]
    return platformEditorServices(trpcClient, {
      actions,
      channel: active,
      comments: active === primary,
      draftId: initial.id,
      inlineSuggestions,
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps -- channels is derived anew each render.
  }, [trpcClient, aiEnabled, active, primary, initial.id, inlineSuggestions, channels.join()])
  const versionOfTab = versionFor(document.versions, active)
  const draftFields = React.useMemo(
    () => ({
      article: document.article,
      body: document.value as PlateBody,
      engagement: server.engagement,
      kind: server.kind,
      platformVersions: document.versions,
      target: document.target,
    }),
    [
      document.article,
      document.value,
      server.engagement,
      server.kind,
      document.versions,
      document.target,
    ]
  )
  // Tables and math post as images, rendered when scheduling (RFC 013);
  // until then each counts as a pending image, as it will publish.
  const pendingBlocks: BlockImages = React.useMemo(
    () => Array.from({ length: renderableBlockCount(document.value) }, () => ''),
    [document.value]
  )
  const bodyArea = React.useRef<HTMLDivElement>(null)
  // Opening or closing a side panel changes the composer's width, so the sticky
  // header can rewrap, and the browser then resets the draft's scroll to the
  // top. The draft stays where it was scrolled.
  const draftScroll = React.useRef(0)
  React.useEffect(() => {
    const main = bodyArea.current?.closest('main')
    if (!main) return
    const remember = () => {
      draftScroll.current = main.scrollTop
    }
    remember()
    main.addEventListener('scroll', remember, { passive: true })
    return () => main.removeEventListener('scroll', remember)
  }, [])
  // Preview takes the draft's place, so coming back returns to where it was left, caret included.
  const scrollBeforePreview = React.useRef<number | null>(null)
  // The workspace's columns start at 55/45 and keep the split this person last chose.
  React.useLayoutEffect(() => {
    const main = bodyArea.current?.closest('main')
    if (!split || !main) return
    const { max, min } = panelLimits(main.clientWidth)
    const share = readWorkspaceShare()
    setPanelWidth(Math.min(max, Math.max(min, Math.round(main.clientWidth * share))))
  }, [panelLimits, split])
  React.useLayoutEffect(() => {
    const main = bodyArea.current?.closest('main')
    if (!main || split) return
    if (panel === 'preview') {
      // Hiding the editor drops its focus without a blur event, and Slate won't refocus an
      // editor it believes is focused, so it has to be told before coming back.
      if (scrollBeforePreview.current === null) editor.current?.tf.blur()
      scrollBeforePreview.current ??= draftScroll.current
      return
    }
    if (scrollBeforePreview.current !== null) {
      main.scrollTop = draftScroll.current = scrollBeforePreview.current
      scrollBeforePreview.current = null
      editor.current?.tf.focus()
    } else if (main.scrollTop !== draftScroll.current) main.scrollTop = draftScroll.current
  }, [panel, split])
  const [pasteNotice, setPasteNotice] = React.useState(false)
  const [pastedDraft, setPastedDraft] = React.useState<{
    id: string
    account: string
    text: string
  } | null>(null)
  const [pastedBlock, setPastedBlock] = React.useState('')
  const latestDocument = React.useRef(document)
  React.useLayoutEffect(() => {
    latestDocument.current = document
  }, [document])
  const [splitting, setSplitting] = React.useState(false)
  const seriesRequests = React.useRef<{
    identity: string
    requests: NonNullable<Parameters<typeof draftsApi.create>[0]>[]
  } | null>(null)
  const notePaste = (text: string) => {
    setPasteNotice(true)
    setPastedBlock(
      pastePieces(text).length < 2
        ? ''
        : text
            .replace(/\r\n?/g, '\n')
            .replace(/\n{3,}/g, '\n\n')
            .trim()
    )
  }

  const renderBlocks = async (): Promise<BlockImages> => {
    if (pendingBlocks.length === 0 || !services.uploadFile) return []
    if (active !== primary || !bodyArea.current) {
      setTab(primary)
      throw new DraftRequestError(
        `Showing the ${CHANNEL_META[primary].label} version so its tables and math can be posted as images. Try again.`,
        409
      )
    }
    return renderBlockImages(bodyArea.current, services.uploadFile)
  }
  const buildPreviewItems = React.useCallback(
    (fields: typeof draftFields, blocks: BlockImages): PreviewItem[] =>
      accounts
        .filter((account) => enabled.includes(account.id))
        .map((account) => ({
          account,
          publication: buildPublication(
            fields,
            {
              channel: account.channel,
              connectionId: account.id,
              standing: {
                tiktokCreator: account.tiktokCreator,
                maxWeightedCharacters: account.xCaptionLimit,
                articles: account.xArticles,
                xMixedMedia: account.xMixedMedia,
                xQuotes: account.xQuotes,
                xVideoMaxSeconds: account.xVideoMaxSeconds,
                pollLimits: account.pollLimits,
                mastodonQuotes: account.mastodonQuotes,
                mastodonVideoMaxBytes: account.mastodonVideoMaxBytes,
                mastodonVideoMaxFps: account.mastodonVideoMaxFps,
                mastodonMediaMimeTypes: account.mastodonMediaMimeTypes,
                blueskyVideoCanUpload: account.blueskyVideoCanUpload,
                blueskyVideoMaxBytes: account.blueskyVideoMaxBytes,
              },
            },
            blocks
          ),
        })),
    [accounts, enabled]
  )
  const items: PreviewItem[] = React.useMemo(
    () => buildPreviewItems(draftFields, pendingBlocks),
    [buildPreviewItems, draftFields, pendingBlocks]
  )
  const activePublication = React.useMemo(
    () =>
      items.find((item) => item.account.channel === active)?.publication ??
      buildPublication(draftFields, { channel: active, connectionId: 'preview' }, pendingBlocks),
    [items, active, draftFields, pendingBlocks]
  )
  const publishing = items.some((item) => item.account.channel === active)
  const approved = server.reviewStatus === 'approved' && server.approvedVersion === server.version
  const limitFor = (channel: DraftChannel) =>
    items.find((item) => item.account.channel === channel)?.publication.serialized.limit ??
    CAPABILITIES[channel].captionLimit
  // Write's tools the toolbar, the More menu and the slash menu open.
  const [tool, setTool] = React.useState<ComposerTool | null>(null)
  const [postSetting, setPostSetting] = React.useState<PostSettingRequest | null>(null)
  // The brand this draft belongs to: its own, or the library's active one for
  // a draft the backend has not named a set for yet. Everything keyed by brand
  // reads it here, so the composer and the library never disagree on the key.
  const draftSet = server.socialSetId ?? set?.id ?? null
  // The set's thread finishers are the slash menu's snippets.
  const snippetSet = draftSet
  const [snippets, setSnippets] = React.useState<Snippet[]>([])
  const [snippetsRead, setSnippetsRead] = React.useState(0)
  React.useEffect(() => {
    if (!snippetSet || !canEdit) return
    let cancelled = false
    void writeApi
      .finishers(snippetSet)
      .then(({ items: found }) => {
        if (!cancelled) setSnippets(found.map(({ id, name, text }) => ({ id, name, text })))
      })
      .catch(() => {
        // Without them the menu offers to manage snippets; the dialog shows the error.
        if (!cancelled) setSnippets([])
      })
    return () => {
      cancelled = true
    }
  }, [canEdit, snippetSet, snippetsRead])
  const undoRewrite = React.useRef<PlateBody | null>(null)
  /** Another platform's own text, written from an accepted Refine review. */
  const writeVersion = (target: DraftChannel, body: PlateBody) => {
    if (!canEditText || conflict) return
    undoRewrite.current = body
    const previous = versionFor(document.versions, target)
    update((current) => {
      const versions =
        versionFor(current.versions, target).mode === 'manual'
          ? current.versions
          : forkVersion(
              current.versions,
              target,
              current.value as PlateBody,
              version.current,
              Boolean(CAPABILITIES[target].thread)
            )
      return { versions: withVersion(versions, { ...versionFor(versions, target), body }) }
    })
    bumpEditorKey()
    setTab(target)
    toast.success(`Written as ${CHANNEL_META[target].label}’s own text.`, {
      action: {
        label: 'Undo',
        onClick: () => {
          if (undoRewrite.current !== body) return
          undoRewrite.current = null
          update((current) =>
            versionFor(current.versions, target).body === body
              ? { versions: withVersion(current.versions, previous) }
              : {}
          )
          bumpEditorKey()
        },
      },
    })
  }
  const refreshPosts = async () => {
    setPosts((await draftsApi.posts(initial.id)).posts)
    router.refresh()
  }
  // Platforms switched off for lacking media, and those the person chose to keep on regardless.
  const switchedOff = React.useRef(new Set<string>())
  const keptOn = React.useRef(
    new Set<string>(hasPendingAudience(initial.id) ? initial.channelConnectionIds : [])
  )
  // Whether a switch has been set by hand in this draft: only then does the
  // next new draft in this brand open on what this one publishes to.
  const touchedPlatforms = React.useRef(false)
  const applySwitch = (accountId: string, on: boolean) => {
    const account = accounts.find((item) => item.id === accountId)
    if (!account) return
    update((current) =>
      toggledPlatforms(accounts, account, on, {
        enabled: current.channelConnectionIds,
        primary: current.primaryPlatform,
        versions: current.versions,
      })
    )
  }
  const toggle = (accountId: string, on: boolean) => {
    switchedOff.current.delete(accountId)
    if (on) keptOn.current.add(accountId)
    else keptOn.current.delete(accountId)
    applySwitch(accountId, on)
    touchedPlatforms.current = true
  }
  // Once the writer has set a switch by hand, the next new draft in this brand
  // opens on whatever the draft ends up publishing to — read from the document,
  // because turning one account on can turn another off on the same platform.
  const enabledKey = enabled.join(',')
  React.useEffect(() => {
    if (touchedPlatforms.current) rememberChannels(draftSet, enabled)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabledKey, draftSet])
  const mediaAccounts = accounts.map((account) => {
    const version = versionFor(document.versions, account.channel)
    const body =
      account.channel !== primary && version.mode === 'manual'
        ? ((version.body ?? []) as Value)
        : document.value
    return {
      channel: account.channel,
      hasMedia: body.some((node) => attachmentsIn(node).length > 0),
      hasText: Boolean(serializeDraft(body, account.channel).caption.trim()),
      id: account.id,
    }
  })
  const mediaState = JSON.stringify([mediaAccounts, enabled])
  const openedAs = React.useRef(mediaState)
  React.useEffect(() => {
    // Opening a draft changes nothing, and editing can't change what is already scheduled.
    if (mediaState === openedAs.current || !canEdit || posts.length > 0) return
    openedAs.current = ''
    const { off, on } = mediaSwitches(mediaAccounts, enabled, switchedOff.current, keptOn.current)
    for (const id of on) {
      switchedOff.current.delete(id)
      applySwitch(id, true)
    }
    if (off.length === 0) return
    for (const id of off) {
      switchedOff.current.add(id)
      applySwitch(id, false)
    }
    // The switch always happens; the message is once per account per session,
    // so a run of text posts is not told the same thing on every draft.
    const fresh = takeOffNotice(draftSet, off)
    if (fresh.length === 0) return
    const names = fresh.map((id) => {
      const channel = accounts.find((item) => item.id === id)?.channel
      return channel ? CHANNEL_META[channel].label : 'A platform'
    })
    toast(`${names.join(' and ')} switched off: this post has no media yet.`, {
      action: { label: 'Undo', onClick: () => fresh.forEach((id) => toggle(id, true)) },
    })
    // Only a change in the post or its destinations can change the answer.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mediaState])
  const setOptions = React.useCallback(
    (channel: DraftChannel, options: VersionOptions) =>
      update((current) => ({ versions: withOptions(current.versions, channel, options) })),
    [update]
  )
  // A destination that is live, or sent to its app to finish, is done: scheduling
  // again would post it twice (Go's liveDraftChannels refuses it too).
  const live = new Set(
    posts
      .filter((post) => post.status === 'PUBLISHED' || post.status === 'SENT_TO_APP')
      .map((post) => post.channelConnectionId)
  )
  const pending = items.filter((item) => !live.has(item.account.id))
  const locked = items.length > 0 && pending.length === 0
  // Save draft & new: this draft is saved first, and the blank one keeps its
  // accounts and, while it publishes there, its main platform. Nothing is
  // scheduled, and no text, media, reply or time is carried over.
  const startNext = () => {
    const next = blankDraftContext(set, { channelIds: enabled, primary })
    createWritingDraft(
      {
        channelConnectionIds: next.accounts.map((account) => account.id),
        primaryPlatform: next.primaryPlatform,
        socialSetId: draftSet ?? undefined,
        tagIds: library.experiments.tags && library.query.tag ? [library.query.tag] : undefined,
      },
      (id) => router.openCreatedDraft(draftHref(id, draftSet)),
      beforeLeaveRef.current ?? flush
    )
  }
  // New draft, from the rail, the palette or its shortcut, is this action while the draft is open.
  React.useEffect(() => {
    nextDraftRef.current = canEdit ? startNext : null
  })
  React.useEffect(
    () => () => {
      nextDraftRef.current = null
    },
    [nextDraftRef]
  )
  const context: ScheduleContext = {
    kind: server.kind,
    approved,
    canPublish: canPublish && server.status !== 'archived',
    conflict: conflict !== null,
    draft: server,
    flush,
    retrySave: () =>
      void flush().catch((error: unknown) =>
        toast.error(error instanceof Error ? error.message : 'Could not save.')
      ),
    saveState,
    items: pending,
    onDone: ({ draft, newDraft }) => {
      setServer(draft)
      void refreshPosts()
      // The next post in a run starts on the accounts this one went to, not
      // on the brand's defaults: that is the switch the writer just set.
      if (newDraft) startNext()
    },
    onToggle: toggle,
    // The Calendar's unschedule cancels every queued post in one step and, unlike
    // a cancel, needs no fresh sign-in. It refuses a draft with published
    // results, so such a draft offers no Undo. It keeps the posts' time as a
    // plan, so Undo puts back the plan the draft had before.
    undoSchedule: posts.some(
      (post) => post.status === 'PUBLISHED' || post.status === 'SENT_TO_APP' || post.url
    )
      ? undefined
      : async (before, postId) => {
          try {
            const current = await draftsApi.get(before.id)
            const [unscheduled] = (
              await writeApi.unschedule({
                at: null,
                calendarVersion: current.calendarVersion,
                draftId: current.id,
                postId,
                timeZone: 'UTC',
                version: current.version,
              })
            ).drafts
            setServer(unscheduled)
            let message = 'Undone. Nothing from that schedule will publish.'
            const plan =
              before.plannedFor && new Date(before.plannedFor) > new Date()
                ? before.plannedFor
                : null
            // Planning is an edit: a publisher who cannot edit keeps the time as a plan.
            if (!canEdit && unscheduled.plannedFor !== plan)
              message += ' The draft keeps that time as its plan.'
            else if (unscheduled.plannedFor !== plan)
              await writeApi
                .plan(unscheduled.id, {
                  baseCalendarVersion: unscheduled.calendarVersion,
                  plannedFor: plan,
                  timeZone: before.planTimeZone ?? undefined,
                })
                .then(setServer, (error: unknown) => {
                  message += ` The draft keeps that time as its plan: ${error instanceof Error ? error.message : 'it could not be changed.'}`
                })
            toast.success(message)
          } catch (error) {
            toast.error(
              `Not undone. ${error instanceof Error ? error.message : 'Check the draft for posts that are still queued.'}`
            )
          }
          await refreshPosts().catch(() => router.refresh())
        },
    requireApproval,
    scheduled: posts.filter((post) => post.status === 'SCHEDULED'),
    setTimeZone: set?.timeZone ?? null,
    versionRef: version,
    renderBlocks,
    community: versionFor(document.versions, 'x').options?.community,
    onCommunity: canEdit
      ? (community) =>
          update((current) => ({
            versions: withOptions(current.versions, 'x', {
              ...versionFor(current.versions, 'x').options,
              community,
            }),
          }))
      : undefined,
    autoDm: versionFor(document.versions, 'x').options?.autoDm,
    onAutoDm: canEdit
      ? (autoDm) =>
          update((current) => ({
            versions: withOptions(current.versions, 'x', {
              ...versionFor(current.versions, 'x').options,
              autoDm,
            }),
          }))
      : undefined,
    automation:
      versionFor(document.versions, 'x').options?.automation ??
      engagementAutomation(server.engagement),
    onAutomation: canEdit
      ? (automation) =>
          update((current) => ({
            versions: withOptions(current.versions, 'x', {
              ...versionFor(current.versions, 'x').options,
              automation,
            }),
          }))
      : undefined,
  }
  const togglePanel = (next: Panel) => setPanel((current) => (current === next ? null : next))
  // Copy written for another of this draft's platforms is easy to miss on a synced tab.
  const namedElsewhere = otherPlatformNamed(
    activePublication.serialized.posts.map((post) => post.caption).join('\n'),
    active,
    channels
  )
  // The platforms with a post over their limit: their tabs and counters say so.
  const over = items
    .filter((item) =>
      item.publication.serialized.posts.some(
        (post) => post.length > item.publication.serialized.limit
      )
    )
    .map((item) => item.account.channel)
  // Always in view beside the post, including what an empty draft still needs.
  const tools = useToolSession({
    document,
    channel: active,
    channels: React.useMemo(() => items.map((item) => item.account.channel), [items]),
    editor,
    version: version.current,
    editable: canEdit && !locked && !conflict && server.kind !== 'article',
    update,
    remount: bumpEditorKey,
    show: (review) => {
      setFocus(false)
      setPreviewSelection((previous) => ({ ...previous, channel: null }))
      setPanel(review ? null : 'tools')
    },
  })
  const trying = Boolean(tools.proposal)
  const loading = active === primary && !primaryEditor
  const blockers: ScheduleBlocker[] = trying
    ? [{ text: 'Apply or discard your suggestion before publishing.' }]
    : loading
      ? [{ text: 'Loading draft…' }]
      : !locked
        ? scheduleBlockers({
            approved,
            canPublish: canPublish && server.status !== 'archived',
            conflict: conflict !== null,
            draft: server,
            items: pending,
            requireApproval,
            saveState,
          })
        : []
  const fixList = React.useRef<HTMLDivElement>(null)
  const [blockedAction, setBlockedAction] = React.useState<PublishAction | null>(null)
  const [choice, setChoice] = React.useState<DockChoice>()
  const [showFixes, setShowFixes] = React.useState(false)
  const openFixes = () => {
    setShowFixes(true)
    requestAnimationFrame(() => fixList.current?.focus())
  }
  const [postAgain, setPostAgain] = React.useState(false)
  const startPublishing = (action: PublishAction) => {
    if (trying) {
      toast.info('Apply or discard the suggestion first.')
      return
    }
    if (locked) return setPostAgain(true)
    if (action !== 'publish' && choice?.invalid) {
      focusRoot.current
        ?.querySelector<HTMLElement>('[data-testid="schedule-dock"] [aria-invalid="true"]')
        ?.focus()
      return
    }
    if (!blockers.length || server.status === 'archived') return setDialog(action)
    setBlockedAction(action)
    openFixes()
  }
  // A button's "anyway" offer ends with the last thing to fix.
  const anyBlockers = blockers.length > 0
  React.useEffect(() => {
    if (!anyBlockers) setBlockedAction(null)
  }, [anyBlockers])
  React.useEffect(() => {
    openPreviewRef.current = () => setPanel('preview')
    return () => {
      openPreviewRef.current = null
    }
  }, [openPreviewRef])
  useShortcuts([
    {
      key: '\\',
      label: 'Draft details',
      mod: true,
      run: () => togglePanel('properties'),
      inEditor: true,
    },
    { key: 'p', label: 'Pin', mod: true, shift: true, inEditor: true, run: () => void pin() },
    {
      alt: true,
      key: 's',
      label: 'Share',
      mod: true,
      run: () => setDialog('share'),
      inEditor: true,
    },
    {
      alt: true,
      key: 'ß',
      label: 'Share',
      mod: true,
      run: () => setDialog('share'),
      inEditor: true,
    },
    {
      key: 'enter',
      label: 'Publish review',
      mod: true,
      shift: true,
      run: () => canPublish && startPublishing('publish'),
      inEditor: true,
    },
    {
      alt: true,
      key: 'enter',
      label: 'Next free slot',
      mod: true,
      run: () => canPublish && startPublishing('queue'),
      inEditor: true,
    },
    {
      key: 'f',
      label: 'Focus mode',
      mod: true,
      shift: true,
      run: () => setFocus((current) => !current),
      inEditor: true,
    },
    {
      key: 'h',
      label: 'Display mode',
      mod: true,
      shift: true,
      run: () => setCompact((current) => !current),
      inEditor: true,
    },
    {
      key: 'v',
      label: 'Preview',
      mod: true,
      shift: true,
      run: () => togglePanel('preview'),
      inEditor: true,
    },
    {
      // The editor's own image picker, so the upload takes the usual path.
      key: 'i',
      label: 'Add media',
      mod: true,
      shift: true,
      run: () => addMedia(),
      inEditor: true,
    },
    {
      alt: true,
      key: 'arrowup',
      label: 'Move post up',
      inEditor: true,
      run: () => movePostAtCaret(-1),
    },
    {
      alt: true,
      key: 'arrowdown',
      label: 'Move post down',
      inEditor: true,
      run: () => movePostAtCaret(1),
    },
  ])
  function addMedia() {
    bodyArea.current
      ?.querySelector<HTMLInputElement>('input[type="file"][aria-label="Insert media"]')
      ?.click()
  }
  function movePostAtCaret(delta: number) {
    const current = editor.current
    const block = current?.api.block({ highest: true })
    if (!current || !block) return
    const index = block[1][0]
    const number =
      postRanges(current.children).findIndex(([start, end]) => index >= start && index < end) + 1
    if (number > 0) movePost(current, number, number + delta)
  }
  async function pin() {
    // The list shows the pin at once; a refusal puts it back.
    showSaved({ id: initial.id, pinned: !server.pinnedAt })
    try {
      const saved = await writeApi.properties(initial.id, { pinned: !server.pinnedAt })
      setServer(saved)
      toast.success(saved.pinnedAt ? 'Pinned.' : 'Unpinned.')
      router.refresh()
    } catch (error) {
      showSaved({ id: initial.id, pinned: Boolean(server.pinnedAt) })
      toast.error(error instanceof Error ? error.message : 'The pin did not change.')
    }
  }
  const archive = async (status: 'draft' | 'archived') => {
    try {
      await flush()
      setServer(await draftsApi.save(initial.id, { baseVersion: version.current, status }))
      toast.success(status === 'archived' ? 'Archived.' : 'Restored from archive.')
      router.refresh()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'The draft did not change.')
    }
  }
  // Each blocker opens the place where it is fixed.
  const jumpTo = (blocker: ScheduleBlocker) => {
    setShowFixes(false)
    if (blocker.channel && channels.includes(blocker.channel)) setTab(blocker.channel)
    if (blocker.fix === 'save') context.retrySave()
    else if (blocker.fix === 'account')
      focusRoot.current
        ?.querySelector<HTMLElement>(
          blocker.channel
            ? `[data-testid="platform-tabs"] [aria-label="Publish to ${CHANNEL_META[blocker.channel].label}"]`
            : '[data-testid="platform-tabs"] [role="switch"]'
        )
        ?.focus()
    else if (blocker.fix === 'write') editor.current?.tf.focus()
    else if (blocker.fix === 'restore') {
      if (canEdit) void archive('draft')
    } else if (blocker.fix === 'conflict') conflictBanner.current?.querySelector('button')?.focus()
    else if (blocker.fix === 'review') reviewControls.current?.querySelector('button')?.focus()
    else if (blocker.options) {
      setFocus(false)
      // The required settings sit above the post; the first one missing takes focus,
      // after the tab has changed and the popover has handed focus back.
      setTimeout(() => {
        focusRoot.current
          ?.querySelector<HTMLButtonElement>(
            '[data-testid="required-options"] [aria-expanded="false"]'
          )
          ?.click()
        const missing = focusRoot.current?.querySelector<HTMLElement>('[data-option-missing]')
        // Anything else that is wrong is in the rest of the settings, beside the draft.
        if (!missing) return setPanel('options')
        missing.scrollIntoView({ block: 'center' })
        missing.focus()
        // Focus from a click draws no ring, so the row flashes to show where to look.
        ;(missing.closest('[data-option-rows] > *') ?? missing).animate(
          [{ boxShadow: 'inset 0 0 0 2px #f59e0b' }, { boxShadow: 'inset 0 0 0 2px transparent' }],
          { duration: 2000, easing: 'ease-in' }
        )
      }, 50)
    } else if (blocker.channel) editor.current?.tf.focus()
  }
  // The palette lists this draft's actions with their shortcuts, as its menus do.
  React.useEffect(() => {
    const live = canPublish && server.status !== 'archived'
    draftCommandsRef.current = [
      ...(live
        ? [
            { label: 'Schedule…', run: () => startPublishing('schedule') },
            {
              label: 'Add to the next free slot',
              run: () => startPublishing('queue'),
              shortcut: `${mod}${alt}↵`,
            },
            { label: 'Publish now…', run: () => startPublishing('publish'), shortcut: `${mod}⇧↵` },
          ]
        : []),
      { label: 'Post options', run: () => setPanel('options') },
      { label: 'Draft details', run: () => setPanel('properties'), shortcut: `${mod}\\` },
      { label: 'Share…', run: () => setDialog('share'), shortcut: `${mod}${alt}S` },
      { label: 'View automatic backups', run: () => setDialog('backups') },
      ...(canEdit
        ? [
            {
              label: server.pinnedAt ? 'Unpin draft' : 'Pin draft',
              run: () => void pin(),
              shortcut: `${mod}⇧P`,
            },
          ]
        : []),
      {
        label: focus ? 'Leave focus mode' : 'Focus mode',
        run: () => setFocus((current) => !current),
        shortcut: `${mod}⇧F`,
      },
      {
        label: compact ? 'Comfortable display' : 'Compact display',
        run: () => setCompact((current) => !current),
        shortcut: `${mod}⇧H`,
      },
      ...(canEdit
        ? [
            {
              label: server.status === 'archived' ? 'Restore from archive' : 'Archive draft',
              run: () => void archive(server.status === 'archived' ? 'draft' : 'archived'),
            },
          ]
        : []),
    ]
    return () => {
      draftCommandsRef.current = []
    }
  })
  React.useEffect(() => {
    archiveRef.current = archive
    return () => {
      archiveRef.current = null
    }
  })
  // The publishing account for the tab: the enabled one, else any on that platform.
  const account =
    accounts.find((item) => item.channel === active && enabled.includes(item.id)) ??
    accounts.find((item) => item.channel === active)
  const author = account?.displayName ?? set?.name ?? user.name
  const postHeader = () => (
    <PostAuthor
      avatarUrl={account?.avatarUrl}
      channel={active}
      handle={account?.handle}
      name={author}
    />
  )
  // Each post's characters over the limit; a platform without threads publishes the
  // posts as one caption, whose overflow is the last post's tail.
  // shortcut: that tail can start in an earlier post; mark across posts if writers ask.
  const captionLimit = activePublication.serialized.limit
  const postCount = postRanges((editorInstance?.children ?? []) as Value).length
  const excess: PostExcess = Object.fromEntries(
    activePublication.serialized.posts
      .filter((post) => post.length > captionLimit)
      .map((post) => [
        CAPABILITIES[active].thread ? post.group : postCount,
        post.length - captionLimit,
      ])
  )
  const excessKey = JSON.stringify(excess)
  React.useEffect(() => {
    if (editorInstance) setOverLimit(editorInstance, active, JSON.parse(excessKey) as PostExcess)
  }, [active, editorInstance, excessKey])
  React.useEffect(() => {
    if (editorInstance) setMentionLookup(editorInstance, active)
  }, [active, editorInstance])
  const splitAtLimit = (number: number) => {
    const current = editor.current
    if (!current) return
    const point = overflowStart(current.children, number, excess, active)
    if (!point) return
    current.tf.select(point)
    splitPostAtCaret(current)
    current.tf.focus()
  }
  const postCounter = (number: number, inUse: boolean) => {
    const post = activePublication.serialized.posts.find((item) => item.group === number)
    // An empty post in a thread is dropped when published: say so, and offer to remove it.
    if (!post)
      return canEdit && CAPABILITIES[active].thread && postCount > 1 ? (
        <span
          className="flex items-center gap-1 text-caption text-warning"
          data-testid={`empty-post-${number}`}
        >
          Empty, not sent
          <Button
            className="h-6 px-1.5 text-xs"
            onClick={() => editor.current && deletePost(editor.current, number)}
            size={null}
            variant="ghost"
          >
            Remove empty post
          </Button>
        </span>
      ) : null
    return (
      <>
        {active === 'x' && canEditText && !excess[number] ? (
          <Button
            size={null}
            variant="ghost"
            className="h-6 px-1.5 text-xs"
            onClick={() => tools.open('thread')}
          >
            Plan thread
          </Button>
        ) : null}
        <PostCount
          active={inUse}
          channel={active}
          length={post.length}
          limit={activePublication.serialized.limit}
          number={number}
          standard={
            activePublication.serialized.limit > CAPABILITIES[active].captionLimit
              ? CAPABILITIES[active].captionLimit
              : undefined
          }
          thread={Boolean(CAPABILITIES[active].thread)}
        />
        {excess[number] && CAPABILITIES[active].thread ? (
          <Button
            className="h-6 px-1.5 text-xs"
            onClick={() => (active === 'x' ? tools.open('thread') : splitAtLimit(number))}
            size={null}
            variant="ghost"
          >
            Split into thread
          </Button>
        ) : null}
      </>
    )
  }
  const onDescriptionSaved = (assetId: string, alt: string) => {
    const current = editor.current
    if (current)
      for (const [, path] of current.api.nodes({
        at: [],
        match: (node) => node.type === 'img' && node.assetId === assetId,
      }))
        current.tf.setNodes({ alt }, { at: path })
    update((draft) => ({
      value: withAssetDescription(draft.value, assetId, alt),
      versions: withAssetDescription(draft.versions, assetId, alt),
    }))
  }
  // A post that is live everywhere does not change with this text, so it is not editable.
  const canEditText = canEdit && !locked
  const ownEditor = active === primary || versionOfTab.mode === 'manual'
  const canRewrite = canEditText && !conflict && server.status !== 'archived'
  const editGeneration = React.useRef(0)
  React.useLayoutEffect(
    () => () => {
      editGeneration.current += 1
      undoRewrite.current = null
    },
    [canRewrite, initial.id]
  )
  const [reviewOpen, setReviewOpen] = React.useState(false)
  const openReview = React.useCallback(() => setReviewOpen(true), [])
  const canAddressComments =
    aiEnabled && canEditText && ownEditor && !!editorInstance && server.kind !== 'article'
  // A reservation revokes open editors too. Never revive a stale action
  // when the other writer later returns the draft.
  if (editing.blocked) {
    if (dialog && dialog !== 'backups' && dialog !== 'compare' && dialog !== 'share')
      setDialog(null)
    if (reviewOpen) setReviewOpen(false)
    if (description) setDescription(null)
    if (tool) setTool(null)
  }
  useWriteAbility({
    canManageSets,
    onReview: canAddressComments ? openReview : undefined,
    hasImage: document.value.some((node) =>
      attachmentsIn(node).some((media) => media.type === 'img')
    ),
    openOnArrival: params.get('panel') === 'assistant',
    openWithPrompt: params.get('prompt'),
    setId: set?.id ?? null,
    canEditText:
      canEditText &&
      (active === primary || versionFor(document.versions, active).mode === 'manual'),
    channel: active,
    draftId: initial.id,
    editor,
    posts: activePublication.serialized.posts.map((post) => post.caption),
    title: document.title,
  })
  // The schedule dock and its fix list show to someone who can publish this post now.
  const showSchedule =
    canPublish && server.status !== 'archived' && !locked && (!focus || blockers.length > 0)
  // A tab that follows the main platform has no editor of its own: its media lives on that tab.
  // A post deleted from its platform through Shots stays PUBLISHED, but is not live.
  const doneOn = (status: string, deleted = false) =>
    [
      ...new Set(
        posts
          .filter((post) => post.status === status && Boolean(post.deletedAt) === deleted)
          .map((post) => platformLabel(post.platform))
      ),
    ].join(', ')
  const liveOn = doneOn('PUBLISHED')
  const deletedFrom = doneOn('PUBLISHED', true)
  const appOn = doneOn('SENT_TO_APP')
  const done = [
    liveOn && `live on ${liveOn}`,
    deletedFrom && `deleted from ${deletedFrom}`,
    appOn && `in the ${appOn} app to finish`,
  ]
    .filter(Boolean)
    .join(' and ')
  const editorProps = {
    draftId: initial.id,
    extraPlugins: WRITE_PLUGINS,
    handles: vocabulary.handles,
    hashtags: vocabulary.hashtags,
    postHeader,
    placeholder: PLACEHOLDERS[active] ?? `Write your ${CHANNEL_META[active].label} post…`,
    postTools: {
      counter: postCounter,
      menu: (number: number) =>
        excess[number] && CAPABILITIES[active].thread ? (
          <DropdownMenuItem onSelect={() => splitAtLimit(number)}>
            <ScissorsIcon aria-hidden />
            Split at the limit
          </DropdownMenuItem>
        ) : null,
      refine: aiEnabled
        ? (number: number, button: React.ReactElement) =>
            React.cloneElement(button as React.ReactElement<React.DOMAttributes<Element>>, {
              onClick: () => refineApi.current?.open(`post-${number}`),
              onMouseDown: (event) => event.preventDefault(),
            })
        : undefined,
      settings: canEditText
        ? ({
            number,
            settings,
          }: {
            number: number
            settings: Parameters<typeof PostSettingsTools>[0]['settings']
          }) => (
            <PostSettingsTools
              channel={active}
              number={number}
              pollSources={channels
                .filter((channel) => channel !== active)
                .flatMap((channel) =>
                  bodyPosts(
                    bodyFor(document.value as PlateBody, document.versions, channel)
                  ).flatMap((post, index) =>
                    post.settings.poll
                      ? [
                          {
                            key: `${channel}-${index}`,
                            label: `${CHANNEL_META[channel].label} · post ${index + 1}`,
                            poll: post.settings.poll,
                          },
                        ]
                      : []
                  )
                )}
              settings={settings}
              standing={{
                pollLimits: accounts.find((account) => account.channel === active)?.pollLimits,
              }}
            />
          )
        : undefined,
    },
    readOnly: !canEditDraft || locked,
    paused: editing.blocked,
    services,
    // Text runs in the direction the person chose in Appearance (RFC 024).
    textDirection,
    title: document.title,
    user,
  }
  // The destinations' state that needs attention first; a plan only when nothing is queued.
  const status = draftStatus(server, draftPostsState(currentPosts(posts)))
  // Only offer a series for a whole paste into an empty post. Plate saves the complete
  // original while the writer decides. Never replace subsequent edits or attachments.
  const pieces =
    pasteNotice &&
    pastedBlock &&
    active === primary &&
    canEditText &&
    server.kind === 'standard' &&
    !document.title &&
    postCount === 1 &&
    document.value.every(
      (node) =>
        node.type === POST_BREAK ||
        (node.type === 'p' &&
          node.children.every(
            (leaf) =>
              'text' in leaf && Object.keys(leaf).every((key) => key === 'text' || key === 'id')
          ))
    ) &&
    draftPlainText(document.value) === pastedBlock
      ? pastePieces(pastedBlock)
      : []
  const splitPaste = async (choice: Exclude<PasteChoice, 'one'>, name: string) => {
    const current = editor.current
    if (!canRewrite || !current || splitting || pieces.length < 2) return
    const started = editGeneration.current
    const source = current.children
    if (draftPlainText(source) !== pastedBlock) return
    const assertUnchanged = () => {
      const latest = latestDocument.current
      if (
        started !== editGeneration.current ||
        editor.current !== current ||
        current.children !== source ||
        latest.title !== document.title ||
        latest.primaryPlatform !== document.primaryPlatform ||
        latest.channelConnectionIds.join() !== enabled.join()
      )
        throw new Error('The draft changed. Review the pasted text before splitting again.')
    }
    const replacePaste = (parts: string[]) => {
      assertUnchanged()
      const body = importedBody(parts)
      // Keep the first post's identity, disclosures and reply settings.
      if (source[0]?.type === POST_BREAK) body[0] = source[0]
      replacePostBody(current, body)
    }
    setSplitting(true)
    try {
      if (choice === 'thread') {
        replacePaste(pieces)
        setPasteNotice(false)
        return
      }
      await flush()
      // The server hashes the whole request, including generated post IDs.
      // Replay identical requests when a committed sibling's response is lost.
      const identity = JSON.stringify([name, pieces, enabled, primary, draftSet, server.tagIds])
      if (seriesRequests.current?.identity !== identity) {
        seriesRequests.current = {
          identity,
          requests: pieces.slice(1).map((piece, index) => ({
            requestKey: crypto.randomUUID(),
            socialSetId: draftSet ?? undefined,
            channelConnectionIds: enabled,
            primaryPlatform: primary,
            tagIds: server.tagIds,
            title: seriesTitle(name, index + 1, pieces.length),
            body: importedBody([piece]),
          })),
        }
      }
      const ids = [initial.id]
      for (const request of seriesRequests.current.requests) {
        assertUnchanged()
        const sibling = await draftsApi.create(request)
        ids.push(sibling.id)
      }
      replacePaste([pieces[0]])
      update({ title: seriesTitle(name, 0, pieces.length), value: current.children })
      await flush()
      router.push(`/publish?series=${ids.map(encodeURIComponent).join(',')}`)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'The paste could not be split.')
    } finally {
      setSplitting(false)
    }
  }
  // Thread splitting for the edited platform; only the instance told about a paste splits it.
  const threadTools =
    canEditText &&
    server.kind !== 'article' &&
    CAPABILITIES[active].thread &&
    (active === primary || versionOfTab.mode === 'manual')
      ? (pasted: boolean) => (
          <ThreadTools
            pasted={pasted}
            onSplit={() => setPasteNotice(false)}
            editor={editor}
            channel={active}
            limit={activePublication.serialized.limit}
            options={versionOfTab.options ?? {}}
            onChange={(options) => setOptions(active, options)}
          />
        )
      : null
  // Shown options take a paste's split; otherwise its tools show above the text.
  const optionsShown = panel === 'options' && !focus && !settingsOpen(params)
  const moveXLinkToReply = React.useCallback(() => {
    const xItem = items.find((entry) => entry.account.channel === 'x')
    const firstCaption =
      xItem?.publication.serialized.posts[0]?.caption ??
      activePublication.serialized.posts[0]?.caption ??
      ''
    const moved = extractLinksForReply(firstCaption)
    if (!moved) return
    const current = editor.current
    const xVersion = versionFor(document.versions, 'x')
    const editingXBody = active === 'x' || (active === primary && xVersion.mode !== 'manual')
    if (!current || !editingXBody) {
      setTab('x')
      toast.info('Switched to the X tab — click Move link again to strip the link from post #1.')
      return
    }
    replacePost(current, 1, moved.cleanedCaption || 'More details in the reply below.')
    const existingOptions = versionFor(document.versions, 'x').options ?? {}
    setOptions('x', {
      ...existingOptions,
      automation: {
        ...existingOptions.automation,
        plugAtLikes: existingOptions.automation?.plugAtLikes ?? 1,
        plugMetric: existingOptions.automation?.plugMetric ?? 'likes',
        plugText: moved.replyText,
      },
    })
    toast.success(
      'Moved the first post’s link to an automated reply. Review the trigger in X options.'
    )
  }, [active, activePublication, document.versions, editor, items, primary, setOptions, setTab])
  const coachPosts = React.useMemo(
    () => activePublication.serialized.posts.map((post) => post.caption),
    [activePublication]
  )
  const previewFields = tools.projected
    ? {
        ...draftFields,
        body: tools.projected.value as PlateBody,
        platformVersions: tools.projected.versions,
      }
    : draftFields
  const previewItems = tools.projected ? buildPreviewItems(previewFields, pendingBlocks) : items
  const previewPublication = tools.projected
    ? (previewItems.find((item) => item.account.channel === active)?.publication ??
      buildPublication(previewFields, { channel: active, connectionId: 'preview' }, pendingBlocks))
    : activePublication
  const previewPanel = (
    <PreviewPanel
      initialChannel={active}
      onDescribe={canEdit && !trying ? (media) => setDescription(media) : undefined}
      onBack={split ? undefined : () => setPanel(null)}
      onSelect={(next) => {
        // The platform shown is the tab being edited, whichever side changes it.
        if (next.channel && !trying) setTab(next.channel)
        setPreviewSelection({ ...next, channel: trying ? next.channel : null })
      }}
      selection={trying ? previewSelection : { ...previewSelection, channel: null }}
      items={
        previewItems.length && (!trying || publishing)
          ? previewItems
          : [
              {
                account: {
                  id: 'preview',
                  channel: active,
                  displayName: set?.name ?? user.name,
                },
                publication: previewPublication,
              },
            ]
      }
      target={
        document.target
          ? {
              ...document.target,
              preview: server.targetPreview ?? initial.targetPreview,
            }
          : null
      }
    />
  )
  const connectAccount = canManageSets
    ? async (provider: string) => {
        try {
          await waitForIncomingMedia(initial.id)
          await flush()
          const returnQuery = new URLSearchParams({ returnTo: `/publish/${initial.id}` })
          const target = set
            ? `${connectHref(provider, set.id)}&${returnQuery}`
            : `/integrations/social/${encodeURIComponent(provider)}/start?${returnQuery}`
          window.location.assign(withBrowserScope(target, window.location.origin))
        } catch (error) {
          toast.error(
            error instanceof Error ? error.message : 'Save the draft before connecting an account.'
          )
        }
      }
    : undefined
  // On the page, Preview takes the draft's place and every other panel sits
  // beside it. In the workspace the preview is the column beside the draft,
  // and another panel takes that column until it is closed.
  const sidePanel: Panel | null = trying
    ? narrow
      ? panel === 'preview'
        ? 'preview'
        : null
      : 'preview'
    : split
      ? (panel ?? 'preview')
      : panel === 'preview'
        ? null
        : panel
  const previewing = !trying && !split && panel === 'preview' && !focus
  const panelContent =
    sidePanel === 'tools' && tools.session ? (
      tools.session.channel !== active || tools.session.original !== document ? (
        <div className="grid gap-3 p-4 text-sm" role="status">
          The draft changed.
          <Button onClick={() => tools.open(tools.session?.id)}>Use current draft</Button>
        </div>
      ) : (
        <EditorToolsPanel
          key={tools.session.id ?? 'index'}
          session={tools.session}
          setId={draftSet ?? undefined}
          draftId={initial.id}
          open={tools.open}
          stage={tools.stage}
          preview={() => setPanel('preview')}
          limit={activePublication.serialized.limit}
          ai={aiEnabled}
          editable={canEditText && !conflict && server.kind !== 'article'}
          hashtags={vocabulary.hashtags}
        />
      )
    ) : sidePanel === 'preview' ? (
      previewPanel
    ) : sidePanel === 'options' ? (
      <div data-testid="post-options">
        <VersionOptionsBar
          key={`${active}-${canRewrite}`}
          channel={active}
          captionLimit={activePublication.serialized.limit}
          onApplyFinisher={
            canRewrite && ownEditor
              ? (text, quoteFirstPost) => {
                  if (editor.current)
                    appendPost(editor.current, text, quoteFirstPost ? { quoteFirstPost: true } : {})
                }
              : undefined
          }
          onChange={(options) => setOptions(active, options)}
          options={versionOfTab.options ?? {}}
          postCount={activePublication.serialized.posts.length}
          readOnly={!canRewrite}
          setId={server.socialSetId ?? set?.id ?? null}
          uploadFile={
            services.uploadFile
              ? async (file) => ({ assetId: (await services.uploadFile!(file)).assetId ?? '' })
              : undefined
          }
        />
        {threadTools?.(pasteNotice)}
      </div>
    ) : sidePanel === 'properties' ? (
      <PropertiesPanel
        aiEnabled={aiEnabled}
        canEdit={canEdit}
        draft={server}
        flushScratchpadRef={flushScratchpadRef}
        onPropertiesSaved={setServer}
        onTitle={(title) => update({ title })}
        plainText={draftPlainText(document.value)}
        publications={items.map((item) => ({
          channel: item.account.channel,
          publication: item.publication,
        }))}
        status={status?.label ?? 'Draft'}
        title={document.title}
      />
    ) : sidePanel === 'comments' && !canEdit ? (
      <MemberComments draft={server} currentUserId={user.id} onDraft={setServer} />
    ) : sidePanel === 'comments' ? (
      <CommentsPanel
        draft={server}
        onReview={canAddressComments ? openReview : undefined}
        editor={editorInstance}
        primary={document.value as PlateBody}
        users={{ [user.id]: user.name }}
        versions={document.versions}
      />
    ) : null
  // shortcut: compares each queued post's first text and thread length with the current
  // version, not reply text or media; store a content hash on the post to catch those too.
  const edited = new Set(
    posts
      .filter((post) => post.status === 'SCHEDULED')
      .filter((post) => {
        const current = items.find((item) => item.account.id === post.channelConnectionId)
          ?.publication.serialized.posts
        return (
          !current || current[0]?.caption !== post.caption || current.length - 1 !== post.replies
        )
      })
      .map((post) => post.id)
  )
  const composer = (
    <div
      // Opening a side panel changes text wrapping. Native scroll anchoring
      // would otherwise jump the editor to a different scroll position.
      ref={focusRoot}
      className={cn(
        'flex min-h-full [overflow-anchor:none]',
        compact && 'write-compact',
        focus && 'fixed inset-0 z-40 overflow-y-auto bg-card'
      )}
      data-testid="write-composer"
      inert={splitting}
      aria-busy={splitting}
    >
      {/* The panel gives way before the editor drops below a readable column. */}
      <div className="flex min-w-[min(26rem,100%)] flex-1 flex-col">
        <header
          ref={reserveScrollSpace}
          className="sticky top-0 z-20 flex min-h-12 shrink-0 flex-wrap items-center gap-2 border-b border-border bg-card/90 px-3 py-2 backdrop-blur"
        >
          {layout === 'page' ? <DraftsDrawerButton /> : null}
          {set ? (
            // The brand's dot shows only beside its name: alone, it read as a save indicator.
            <span
              className={cn(
                'hidden min-w-0 items-center gap-1.5 text-xs text-muted-foreground md:flex'
              )}
              data-testid="composer-identity"
              title={`Writing as ${set.name}`}
            >
              <SetDot color={set.color} />
              <span className="break-words">{set.name}</span>
            </span>
          ) : null}
          <span className="flex items-center gap-1 text-muted-foreground md:hidden">
            {items.map((item) => (
              <ChannelIcon channel={item.account.channel} key={item.account.id} />
            ))}
          </span>
          <Input
            aria-label="Draft title"
            hidden={focus}
            className="h-8 min-w-24 max-w-md flex-1 truncate border-transparent bg-transparent text-ui-lg font-medium text-foreground focus:text-foreground"
            disabled={!canEdit || splitting}
            maxLength={200}
            onChange={(event) => update({ title: event.target.value })}
            placeholder="Add a title"
            value={document.title}
          />
          {/* Wide enough for the everyday labels, so the header never shifts. */}
          <span
            className={cn(
              'min-w-[8ch] shrink-0 text-xs',
              saveState === 'error' || saveState === 'offline' || saveState === 'conflict'
                ? 'text-warning'
                : 'text-muted-foreground'
            )}
            data-testid="save-state"
            role="status"
          >
            {trying ? 'Preview only' : loading ? 'Loading draft…' : SAVE_LABELS[saveState]}
          </span>
          {saveState === 'error' || saveState === 'offline' ? (
            <Button
              size="sm"
              variant="ghost"
              onClick={() =>
                void flush().catch((error: unknown) =>
                  toast.error(error instanceof Error ? error.message : 'Could not save.')
                )
              }
            >
              Retry save
            </Button>
          ) : null}
          {status ? (
            <span className="shrink-0" data-testid="draft-status">
              <Pill tone={status.tone}>{status.label}</Pill>
            </span>
          ) : null}
          {requireApproval || canEdit || server.reviewStatus !== 'none' ? (
            <span className="contents" ref={reviewControls}>
              <ReviewControls
                canEdit={canEdit}
                canReview={canReview}
                draftId={initial.id}
                onDraft={(next) => {
                  setServer(next)
                  router.refresh()
                }}
                review={{ ...server, version: version.current }}
              />
            </span>
          ) : null}
          {/* The actions wrap inside the column, so a panel beside it is never drawn over. */}
          <div
            className="ml-auto flex max-w-full min-w-0 flex-wrap items-center justify-end gap-1"
            data-testid="composer-actions"
          >
            {focus ? null : (
              <>
                {server.kind !== 'article' && !trying ? (
                  <Button
                    size="sm"
                    variant={panel === 'tools' ? 'secondary' : 'ghost'}
                    className="gap-1.5"
                    data-testid="editor-tools-button"
                    onClick={() => (panel === 'tools' ? setPanel(null) : tools.open())}
                  >
                    <Sparkles aria-hidden className="size-4" />
                    Tools
                  </Button>
                ) : null}
                <PanelButton
                  active={panel === 'preview'}
                  icon={<Eye aria-hidden className="size-4" />}
                  label="Preview"
                  onClick={() => togglePanel('preview')}
                  shortcut={`${mod}⇧V`}
                />
                <PanelButton
                  active={panel === 'comments'}
                  className="hidden md:inline-flex"
                  icon={<MessageSquare aria-hidden className="size-4" />}
                  label="Comments"
                  onClick={() => togglePanel('comments')}
                  shortcut={`${mod}⇧M`}
                />
                <PanelButton
                  active={panel === 'properties'}
                  className="hidden md:inline-flex"
                  icon={<PanelRight aria-hidden className="size-4" />}
                  label="Draft details"
                  onClick={() => togglePanel('properties')}
                  shortcut={`${mod}\\`}
                />
                {aiEnabled ? (
                  <PanelButton
                    active={assistantOpen}
                    className="hidden md:inline-flex"
                    icon={<Sparkles aria-hidden className="size-4" />}
                    label="Assistant"
                    onClick={() => openAssistant()}
                  />
                ) : null}
                {/* The set's settings open beside the draft without unmounting it (RFC 024). */}
                {set ? (
                  <span className="hidden md:contents">
                    <BrandSettingsButton id={set.id} name={set.name} />
                  </span>
                ) : null}
              </>
            )}
            {/* With a panel open, Share shows as an icon so the header stays in its column. */}
            <Button
              ref={shareButton}
              aria-label="Share"
              className={cn('hidden', !focus && 'lg:inline-flex', sidePanel && 'size-8 px-0')}
              onClick={() => setDialog('share')}
              size="sm"
              title={`Share (${mod}${alt}S)`}
              variant="ghost"
            >
              {sidePanel ? <Share2 aria-hidden className="size-4" /> : 'Share'}
            </Button>
            {canPublish && server.status !== 'archived' && locked ? (
              <Button
                data-testid="post-again-button"
                onClick={() => setPostAgain(true)}
                size="sm"
                variant="outline"
              >
                Post again as new…
              </Button>
            ) : null}
            {canPublish && server.status !== 'archived' && !locked ? (
              <>
                {blockers.length > 0 ? (
                  <Button
                    className="text-warning"
                    data-testid="blockers-button"
                    onClick={openFixes}
                    size="sm"
                    variant="ghost"
                  >
                    <span aria-hidden className="size-1.5 rounded-full bg-warning" />
                    {blockers.length} to fix
                  </Button>
                ) : null}
                <Button
                  className={cn(
                    'hidden',
                    !focus && 'sm:inline-flex',
                    blockers.length > 0 && 'opacity-60'
                  )}
                  data-testid="publish-button"
                  onClick={() => startPublishing('publish')}
                  size="sm"
                  title={
                    blockers.length > 0
                      ? 'Shows what to fix before publishing'
                      : `Review and publish now (${mod}⇧↵)`
                  }
                  variant="outline"
                >
                  Publish now…
                </Button>
                {/* Schedule picks a time; its arrow takes the next free queue slot. One
                      joined control: custom halves, so the shell's per-button radius and
                      border do not split it into two pills. */}
                <span
                  className={cn('flex items-center', blockers.length > 0 && 'opacity-60')}
                  role="group"
                  aria-label="Schedule"
                >
                  <Button
                    className="inline-flex h-8 items-center whitespace-nowrap rounded-l-md bg-foreground px-3 text-ui font-medium text-background transition-colors hover:bg-foreground/85"
                    data-testid="schedule-button"
                    disabled={choice?.invalid}
                    onClick={() => startPublishing('schedule')}
                    size={null}
                    title={
                      blockers.length > 0 ? 'Shows what to fix before scheduling' : 'Choose a time'
                    }
                    variant="custom"
                  >
                    {posts.some((post) => post.status === 'SCHEDULED')
                      ? 'Reschedule'
                      : live.size > 0
                        ? 'Schedule the rest'
                        : 'Schedule'}
                  </Button>
                  <Button
                    aria-label="Add to the next free slot"
                    className="grid h-8 place-items-center rounded-r-md border-l border-background/20 bg-foreground pe-2.5 ps-2 text-background transition-colors hover:bg-foreground/85"
                    data-testid="queue-button"
                    disabled={choice?.invalid}
                    onClick={() => startPublishing('queue')}
                    size={null}
                    title={
                      blockers.length > 0
                        ? 'Shows what to fix before scheduling'
                        : `Add to the next free slot (${mod}${alt}↵)`
                    }
                    variant="custom"
                  >
                    <ListPlus aria-hidden className="size-4" />
                  </Button>
                </span>
              </>
            ) : null}
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  aria-label="More draft actions"
                  className="size-8 px-0"
                  size="sm"
                  variant="ghost"
                >
                  <DotsThreeIcon aria-hidden className="size-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-60">
                {editing.available && canEditText && server.status !== 'archived' ? (
                  <DropdownMenuItem onSelect={editing.mine ? editing.release : editing.reserve}>
                    {editing.mine ? 'Allow shared editing' : 'Edit exclusively'}
                  </DropdownMenuItem>
                ) : null}
                {canPublish && server.status !== 'archived' && !locked ? (
                  <>
                    <DropdownMenuItem onSelect={() => startPublishing('queue')}>
                      Add to queue
                      <DropdownMenuShortcut>
                        {mod}
                        {alt}↵
                      </DropdownMenuShortcut>
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      className="sm:hidden"
                      onSelect={() => startPublishing('publish')}
                    >
                      Publish now…
                    </DropdownMenuItem>
                  </>
                ) : null}
                <DropdownMenuItem className="lg:hidden" onSelect={() => setDialog('share')}>
                  Share…
                </DropdownMenuItem>
                {focus ? null : (
                  <>
                    <DropdownMenuItem
                      className="md:hidden"
                      onSelect={() => togglePanel('comments')}
                    >
                      Comments
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      className="md:hidden"
                      onSelect={() => togglePanel('properties')}
                    >
                      Draft details
                    </DropdownMenuItem>
                    {aiEnabled ? (
                      <DropdownMenuItem className="md:hidden" onSelect={() => openAssistant()}>
                        Assistant
                      </DropdownMenuItem>
                    ) : null}
                    {set ? (
                      <DropdownMenuItem
                        className="md:hidden"
                        onSelect={() => openBrandSettings('scheduling', set.id)}
                      >
                        Profile settings…
                      </DropdownMenuItem>
                    ) : null}
                  </>
                )}
                {canHandoff && server.status !== 'archived' ? (
                  <DropdownMenuItem onSelect={() => setDialog('substack-note')}>
                    Prepare a Substack Note…
                  </DropdownMenuItem>
                ) : null}
                {canEdit && activePublication.settings[0]?.poll ? (
                  <DropdownMenuItem
                    onSelect={() => {
                      setCopiedPoll({
                        channel: active,
                        poll: structuredClone(activePublication.settings[0].poll!),
                      })
                      setDialog('copy-poll')
                    }}
                  >
                    Copy poll to channel…
                  </DropdownMenuItem>
                ) : null}
                {canEdit && CAPABILITIES[active].thread ? (
                  <DropdownMenuItem onSelect={() => setDialog('paste')}>
                    Paste as thread…
                  </DropdownMenuItem>
                ) : null}
                <DropdownMenuItem onSelect={() => setDialog('backups')}>
                  View automatic backups
                </DropdownMenuItem>
                {canEdit ? (
                  <DropdownMenuItem onSelect={() => void pin()}>
                    {server.pinnedAt ? 'Unpin draft' : 'Pin draft'}
                    <DropdownMenuShortcut>{mod}⇧P</DropdownMenuShortcut>
                  </DropdownMenuItem>
                ) : null}
                <DropdownMenuItem onSelect={() => setFocus((current) => !current)}>
                  {focus ? 'Leave focus mode' : 'Focus mode'}
                  <DropdownMenuShortcut>{mod}⇧F</DropdownMenuShortcut>
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => setCompact((current) => !current)}>
                  {compact ? 'Comfortable display' : 'Compact display'}
                  <DropdownMenuShortcut>{mod}⇧H</DropdownMenuShortcut>
                </DropdownMenuItem>
                {aiEnabled && canEdit ? (
                  <DropdownMenuCheckboxItem
                    checked={inlineSuggestions}
                    onCheckedChange={(checked) => setInlineSuggestions(checked === true)}
                  >
                    Inline AI suggestions
                  </DropdownMenuCheckboxItem>
                ) : null}
                {canEdit ? (
                  <>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      onSelect={() =>
                        void archive(server.status === 'archived' ? 'draft' : 'archived')
                      }
                    >
                      {server.status === 'archived' ? 'Restore from archive' : 'Archive draft'}
                    </DropdownMenuItem>
                  </>
                ) : null}
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </header>
        {server.status === 'archived' ? (
          <div
            role="status"
            className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-foreground/[0.04] px-4 py-3 text-sm text-foreground"
          >
            <span>Archived draft. Restore it before scheduling or publishing.</span>
            {canEdit ? (
              <Button size="sm" variant="outline" onClick={() => void archive('draft')}>
                Restore draft
              </Button>
            ) : null}
          </div>
        ) : null}
        {conflict ? (
          <div
            className="flex flex-wrap items-center gap-2 border-b border-warning/40 bg-warning/8 px-4 py-3 text-sm text-foreground"
            data-testid="save-conflict"
            ref={conflictBanner}
            role="alert"
          >
            <span className="min-w-0 flex-1 basis-64">
              This draft changed elsewhere. You are seeing the latest version. Your unsaved edit is
              kept here until you choose.
            </span>
            {canEdit && !collabUrl ? (
              <Button
                onClick={restoreConflict}
                size="sm"
                title="Replaces the newer version with your edit"
                variant="outline"
              >
                Use my version
              </Button>
            ) : null}
            <Button
              onClick={() =>
                void navigator.clipboard
                  .writeText(
                    [
                      conflict.title,
                      draftPlainText(conflict.value),
                      ...conflict.versions.versions.flatMap((version) =>
                        version.mode === 'manual' && version.body
                          ? [
                              CHANNEL_META[version.channel].label +
                                '\n' +
                                draftPlainText(version.body),
                            ]
                          : []
                      ),
                      ...conflict.feedback,
                    ]
                      .filter(Boolean)
                      .join('\n\n')
                  )
                  .then(() => toast.success('Your edit is copied.'))
                  .catch(() => toast.error('Copying was blocked by the browser.'))
              }
              size="sm"
              variant="outline"
            >
              Copy my text
            </Button>
            <Button onClick={discardConflict} size="sm" variant="ghost">
              Discard my edit
            </Button>
          </div>
        ) : null}
        {!manualNote && accounts.length === 0 && !focus ? (
          <InlineConnectBanner
            accounts={accounts}
            canEdit={canEdit}
            canManageSets={canManageSets}
            draftId={initial.id}
            onConnect={connectAccount}
            socialSetId={set?.id ?? null}
          />
        ) : null}
        {/* Focus mode (⌘⇧F) keeps the posts and Schedule; everything else steps away. */}
        {focus ? null : (
          <>
            {!tab && active !== primary ? (
              <p className="mx-4 text-xs" role="status">
                {CHANNEL_META[primary].label} is off or disconnected. Showing{' '}
                {CHANNEL_META[opening].label}.
              </p>
            ) : null}
            {manualNote ? (
              <div
                className="mx-4 mb-3 flex flex-wrap items-center justify-between gap-3 rounded-lg border bg-muted/30 p-3"
                data-testid="native-note"
              >
                <div className="grid gap-1">
                  <span className="text-sm font-medium">Substack Note</span>
                  <span className="text-xs text-muted-foreground">
                    {server.plannedFor ? 'Planned on the calendar. ' : ''}Publish manually on
                    Substack.
                  </span>
                </div>
                {canHandoff && server.status !== 'archived' ? (
                  <Button type="button" size="sm" onClick={() => setDialog('substack-note')}>
                    Prepare handoff
                  </Button>
                ) : null}
              </div>
            ) : (
              <>
                <PlatformTabs
                  accounts={accounts}
                  active={active}
                  canEdit={canEdit && !trying}
                  enabled={enabled}
                  kind={server.kind}
                  onSelect={
                    trying
                      ? () => toast.info('Finish this suggestion before switching platforms.')
                      : setTab
                  }
                  onToggle={toggle}
                  over={over}
                  blocked={blockers.flatMap((blocker) =>
                    blocker.channel ? [blocker.channel] : []
                  )}
                  options={
                    // TikTok's options all sit in its section below; an off platform has none to set.
                    publishing && active !== 'tiktok' ? (
                      <OptionsChip
                        blocked={activePublication.optionProblems.length > 0}
                        channel={active}
                        onClick={() => togglePanel('options')}
                        open={panel === 'options'}
                        options={versionOfTab.options ?? {}}
                      />
                    ) : null
                  }
                  primary={primary}
                  value={document.value as PlateBody}
                  versions={document.versions}
                />
                <ActivePlatform
                  accounts={accounts}
                  active={active}
                  canEdit={canEdit}
                  defaultsHref={set ? socialSetHref(set.id, 'new-draft') : undefined}
                  draftVersion={version.current}
                  enabled={enabled}
                  kind={server.kind}
                  onChange={(change) =>
                    update({
                      ...(change.primaryPlatform
                        ? { primaryPlatform: change.primaryPlatform }
                        : {}),
                      ...(change.versions ? { versions: change.versions } : {}),
                    })
                  }
                  onConnect={connectAccount}
                  onToggle={toggle}
                  primary={primary}
                  value={document.value as PlateBody}
                  versions={document.versions}
                />
              </>
            )}
            {/* What this platform must have is on the page, not behind the options chip. */}
            {(active === 'tiktok' || active === 'youtube') &&
            publishing &&
            account?.health === 'connected' &&
            (active !== 'tiktok' ||
              (account.tiktokCreator && activePublication.serialized.posts[0]?.videos > 0)) ? (
              <Disclosure
                key={String(narrow)}
                defaultOpen={!narrow}
                aria-label={`${CHANNEL_META[active].label} settings`}
                className={cn(
                  'mx-4 mb-3 rounded-card border',
                  activePublication.optionProblems.length > 0
                    ? 'border-warning/50'
                    : 'border-border'
                )}
                data-testid="required-options"
              >
                <DisclosureTrigger className="p-2 text-xs">Video settings</DisclosureTrigger>
                <DisclosureContent>
                  <VideoOptions
                    channel={active}
                    creator={accounts.find((item) => item.channel === active)?.tiktokCreator}
                    disabled={!canEdit}
                    onChange={(options) => setOptions(active, options)}
                    options={versionOfTab.options ?? {}}
                    uploadFile={services.uploadFile}
                  />
                </DisclosureContent>
              </Disclosure>
            ) : null}
            {isStory(active, versionOfTab.options) ? (
              <p
                className="mx-4 mb-3 rounded-lg border border-border bg-foreground/[0.02] px-3 py-2 text-xs text-muted-foreground"
                data-testid="story-notice"
                role="status"
              >
                This {CHANNEL_META[active].label} post is a story: one image or video, shown for 24
                hours, without this text. The text goes to your other platforms.
              </p>
            ) : null}
            {namedElsewhere ? (
              <p
                className="mx-4 mb-3 rounded-lg border border-warning/30 bg-warning/5 px-3 py-2 text-xs text-warning"
                data-testid="names-other-platform"
                role="status"
              >
                This {CHANNEL_META[active].label} post mentions {namedElsewhere}. Check that is what
                you mean to say here.
              </p>
            ) : null}
            {done ? (
              <p
                className="mx-4 mb-3 rounded-lg border border-border bg-foreground/[0.02] px-3 py-2 text-xs text-muted-foreground"
                data-testid="live-notice"
                role="status"
              >
                {locked
                  ? `This post is ${done}. Changes here would not reach it, so its text is locked. To send a changed version, post it again as new.`
                  : `Already ${done}. Changes here only reach the platforms not sent yet.`}
              </p>
            ) : null}
            {editing.blocked || editing.mine ? (
              <div
                className="mx-4 mb-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-sm"
                role="status"
                data-testid="editing-reservation"
              >
                {editing.blocked ? (
                  'Another editor has the draft open exclusively. You can follow their changes here.'
                ) : (
                  <>
                    You’re editing on your own. Other tabs can follow your changes.
                    <Button size="sm" variant="outline" onClick={editing.release}>
                      Allow shared editing
                    </Button>
                  </>
                )}
              </div>
            ) : null}
            <TargetBanner draft={server} />
            {canEditText && server.kind === 'article' ? (
              <ArticleTools
                article={document.article}
                onChange={(article) => update(() => ({ article }))}
                editor={editor}
                upload={services.uploadFile}
              />
            ) : null}
            {pieces.length > 1 ? (
              <Disclosure className="mx-4 mb-3 rounded-card border border-border bg-card p-3">
                <DisclosureTrigger className="text-xs">
                  Split into posts or a thread…
                </DisclosureTrigger>
                <DisclosureContent>
                  <PasteSplit
                    channel={active}
                    pieces={pieces}
                    busy={splitting}
                    onChoose={splitPaste}
                  />
                </DisclosureContent>
              </Disclosure>
            ) : null}
            {/* A paste can become a thread: its tools show here until it is split or dismissed. */}
            {pasteNotice && threadTools && !optionsShown ? (
              <Disclosure
                key={`paste-${narrow}`}
                className="relative mx-4 mb-3 rounded-card border border-border bg-card pe-12"
                defaultOpen={!narrow}
              >
                <DisclosureTrigger className="p-3 text-xs">
                  Thread options for pasted text
                </DisclosureTrigger>
                <DisclosureContent>{threadTools(true)}</DisclosureContent>
                <Button
                  aria-label="Dismiss the paste notice"
                  className="absolute top-2 right-2"
                  onClick={() => setPasteNotice(false)}
                  size="sm"
                  variant="ghost"
                >
                  <XIcon aria-hidden className="size-4" />
                </Button>
              </Disclosure>
            ) : null}
          </>
        )}
        {/* The width of the phone and feed previews it draws; wider would only stretch them. */}
        {previewing ? (
          <div className="mx-auto w-full max-w-[419px] flex-1">{previewPanel}</div>
        ) : null}
        {/* Hidden, not removed: unmounting would drop the live room, undo history and caret. */}
        {/* A column, so the publish bar below is pushed to the foot of the
              page: its day and time stay in one place whatever the post's length. */}
        <div
          className={cn('relative flex flex-1 flex-col', previewing && 'hidden')}
          data-testid="composer-body"
          ref={bodyArea}
          onPasteCapture={(event) => {
            const text = event.clipboardData.getData('text/plain')
            const id = linkedDraftId(text, window.location.origin)
            if (!id) {
              notePaste(
                active === primary && server.kind === 'standard' && !draftPlainText(document.value)
                  ? text
                  : ''
              )
              return
            }
            if (!(event.target instanceof HTMLElement) || !event.target.isContentEditable) return
            event.preventDefault()
            event.stopPropagation()
            if (id === initial.id) return toast.error('Choose a different draft to quote.')
            if (
              !canPublish ||
              !canEditText ||
              server.status === 'archived' ||
              !account ||
              !enabled.includes(account.id) ||
              !CAPABILITIES[active].kinds.includes('quote')
            ) {
              toast.error(
                'Choose a connected profile that supports quotes before pasting a draft link.'
              )
              return
            }
            setPastedDraft({
              id,
              account: account.id,
              text: coachPosts.length === 1 ? (coachPosts[0] ?? '') : '',
            })
          }}
        >
          {canEdit && legacyCount(active === primary ? document.value : versionOfTab.body) > 0 ? (
            <div
              className={cn(
                'mb-2 flex flex-wrap items-center gap-2 text-caption text-muted-foreground',
                POST_COLUMN
              )}
              data-testid="legacy-formatting"
              role="status"
            >
              <InfoIcon aria-hidden className="size-4 shrink-0" />
              <span>Headings, callouts and colored text in this draft post as plain text.</span>
              <Button
                onClick={() => editor.current && convertLegacyBlocks(editor.current)}
                size="sm"
                variant="outline"
              >
                Convert to text
              </Button>
            </div>
          ) : null}
          {trying ? (
            <InlineReview
              tools={tools}
              original={activePublication}
              preview={previewPublication}
              author={account?.handle ?? author}
              onPreview={() => setPanel('preview')}
            />
          ) : null}
          <div className={trying ? 'hidden' : 'contents'} inert={trying}>
            {active === primary || (collaboration && canEditDraft) ? (
              <DraftEditor
                {...editorProps}
                channel={primary}
                background={active !== primary}
                collaboration={collaboration}
                initialDiscussions={discussions.current}
                onBufferedPaste={notePaste}
                initialValue={document.value}
                // A manual rewrite or undo must keep the live room and its reservation.
                // Only a different draft or generation starts a new collaborative editor.
                key={
                  collaboration
                    ? `room-${initial.id}-${server.collabGeneration}`
                    : `primary-${editorKey}`
                }
                onChange={(next) => update({ value: next })}
                onDiscussionsChange={onDiscussionsChange}
                onEditor={setPrimaryEditor}
                toolbarExtras={(documentActions) => (
                  <ComposerToolbar
                    aiEnabled={aiEnabled}
                    channel={active}
                    document={documentActions}
                    draftId={initial.id}
                    onDescriptionSaved={onDescriptionSaved}
                    onSnippetsChange={() => setSnippetsRead((count) => count + 1)}
                    onTool={setTool}
                    setId={snippetSet}
                    tool={tool}
                  />
                )}
              />
            ) : null}
            {active === primary ? null : versionOfTab.mode === 'manual' ? (
              <>
                <ManualVersionNotice
                  channel={active}
                  onCompare={() => setDialog('compare')}
                  onResync={
                    canEditText && !conflict && server.status !== 'archived'
                      ? (versions) => update({ versions })
                      : undefined
                  }
                  primary={primary}
                  value={document.value as PlateBody}
                  versions={document.versions}
                />
                <DraftEditor
                  {...editorProps}
                  channel={active}
                  collaboration={null}
                  paused={waitingForRoom || editing.blocked}
                  initialDiscussions={discussions.current}
                  discussionOwner={primaryEditor}
                  initialValue={(versionOfTab.body ?? []) as Value}
                  key={`version-${active}-${editorKey}`}
                  onChange={(next) =>
                    update((current) => ({
                      versions: withVersion(current.versions, {
                        ...versionFor(current.versions, active),
                        body: next as PlateBody,
                      }),
                    }))
                  }
                  onDiscussionsChange={onDiscussionsChange}
                  onEditor={(next) =>
                    setManualEditor(next ? { channel: active, instance: next } : null)
                  }
                  toolbarExtras={(documentActions) => (
                    <ComposerToolbar
                      aiEnabled={aiEnabled}
                      channel={active}
                      document={documentActions}
                      draftId={initial.id}
                      onDescriptionSaved={onDescriptionSaved}
                      onSnippetsChange={() => setSnippetsRead((count) => count + 1)}
                      onTool={setTool}
                      setId={snippetSet}
                      tool={tool}
                    />
                  )}
                />
              </>
            ) : (
              <SyncedVersion
                channel={active}
                header={postHeader()}
                limit={activePublication.serialized.limit}
                onSplit={
                  canEditText && CAPABILITIES[active].thread
                    ? () => {
                        try {
                          const forked = forkVersion(
                            document.versions,
                            active,
                            document.value as PlateBody,
                            version.current,
                            true
                          )
                          const own = versionFor(forked, active)
                          const body = splitThread(
                            own.body ?? [],
                            active,
                            activePublication.serialized.limit,
                            own.options?.numbering
                          )
                          update({ versions: withVersion(forked, { ...own, body }) })
                        } catch (error) {
                          toast.error(
                            error instanceof Error ? error.message : 'The text could not be split.'
                          )
                        }
                      }
                    : undefined
                }
                onFork={
                  canEditText
                    ? () =>
                        update((current) => ({
                          versions: forkVersion(
                            current.versions,
                            active,
                            current.value as PlateBody,
                            version.current,
                            Boolean(CAPABILITIES[active].thread)
                          ),
                        }))
                    : undefined
                }
                primary={primary}
                publishing={publishing}
                value={document.value as PlateBody}
              />
            )}
            {focus ? null : (
              <>
                {server.kind === 'article' ? null : (
                  <IncomingMedia
                    draftId={initial.id}
                    // Only the main version's live editor takes arrivals; another version waits.
                    editor={canEditText && active === primary ? primaryEditor : null}
                  />
                )}
                {server.kind === 'article' ? null : (
                  <MediaStrip
                    canEdit={canEditText}
                    channel={active}
                    editor={ownEditor ? editorInstance : null}
                    onBrowse={() => setTool('library')}
                    onEditMain={() => setTab(primary)}
                    onManage={() => setTool('media')}
                    value={
                      active !== primary && ownEditor
                        ? ((versionOfTab.body ?? []) as Value)
                        : document.value
                    }
                  />
                )}
                {canEditText && !manualNote && server.kind !== 'article' && !focus ? (
                  <div
                    className={cn('mb-3 flex flex-wrap items-center gap-1 text-xs', POST_COLUMN)}
                  >
                    {aiEnabled && coachPosts.some(Boolean) ? (
                      <Button size="sm" variant="ghost" onClick={() => tools.open('hook')}>
                        Try openings
                      </Button>
                    ) : null}
                    {active === 'linkedin' || active === 'tiktok' ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => tools.open(active + '-hashtags')}
                      >
                        # Hashtags
                      </Button>
                    ) : null}
                    {active === 'instagram' ? (
                      <Button size="sm" variant="ghost" onClick={() => tools.open('spacing')}>
                        Line breaks
                      </Button>
                    ) : null}
                    {['linkedin', 'instagram', 'x', 'tiktok'].includes(active) ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() =>
                          tools.open(
                            active === 'linkedin'
                              ? 'linkedin-about'
                              : active === 'tiktok'
                                ? 'tiktok-username'
                                : active + '-bio'
                          )
                        }
                      >
                        Profile copy
                      </Button>
                    ) : null}
                    {activePublication.serialized.posts.some((p) => p.media.length) ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() =>
                          tools.open(
                            active === 'youtube'
                              ? 'description'
                              : active === 'tiktok'
                                ? 'caption'
                                : 'media'
                          )
                        }
                      >
                        Media & transcript
                      </Button>
                    ) : null}
                    {doneOn('PUBLISHED').length > 0 ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() =>
                          tools.open(
                            ['linkedin', 'x', 'instagram', 'youtube', 'tiktok'].includes(active)
                              ? active + '-rate'
                              : 'all-rate'
                          )
                        }
                      >
                        Insights
                      </Button>
                    ) : null}
                  </div>
                ) : null}
                {canEditText && !manualNote && server.kind !== 'article' ? (
                  <LinkCards
                    attachedLinks={activePublication.serialized.posts
                      .filter((post) => post.media.length)
                      .map((post) => post.caption)}
                    text={activePublication.serialized.posts.map((post) => post.caption).join('\n')}
                    channel={active}
                    cards={versionOfTab.options?.linkPreviews ?? []}
                    onChange={(card) =>
                      update((current) => {
                        const options = versionFor(current.versions, active).options ?? {}
                        return {
                          versions: withOptions(current.versions, active, {
                            ...options,
                            linkPreviews: [
                              ...(options.linkPreviews ?? []).filter(
                                (item) => item.url !== card.url
                              ),
                              card,
                            ].slice(-25),
                          }),
                        }
                      })
                    }
                    onQuote={(url) => {
                      void (async () => {
                        await flush()
                        const next = await draftsApi.create({
                          kind: 'quote',
                          socialSetId: server.socialSetId ?? undefined,
                          target: { url },
                          body: bodyFor(document.value as PlateBody, document.versions, active),
                        })
                        router.push(`/publish/${next.id}`)
                      })().catch((error) =>
                        toast.error(
                          error instanceof Error
                            ? error.message
                            : 'The quote draft could not be created.'
                        )
                      )
                    }}
                  />
                ) : null}
                <div
                  className={cn('mb-6 flex flex-wrap justify-end gap-3', POST_COLUMN)}
                  data-testid="platform-counters"
                >
                  {/* One limit per tab: the edited platform's, when its posts show none in their headers. */}
                  {items
                    .filter(
                      (item) =>
                        item.account.channel === active &&
                        ((active !== primary && versionOfTab.mode !== 'manual') ||
                          item.publication.serialized.posts.length === 0)
                    )
                    .map((item) => {
                      return (
                        <span
                          className={cn(
                            'flex items-center gap-1 text-xs',
                            over.includes(item.account.channel)
                              ? 'text-danger'
                              : 'text-muted-foreground'
                          )}
                          data-testid={`counter-${item.account.channel}`}
                          key={item.account.id}
                        >
                          <ChannelIcon channel={item.account.channel} />
                          {item.publication.serialized.length} / {item.publication.serialized.limit}
                          {item.publication.serialized.limit >
                          CAPABILITIES[item.account.channel].captionLimit ? (
                            <span className="text-muted-foreground">
                              ({CAPABILITIES[item.account.channel].captionLimit} for a standard
                              account)
                            </span>
                          ) : null}
                        </span>
                      )
                    })}
                </div>
                {!manualNote &&
                server.kind !== 'article' &&
                publishing &&
                account?.health === 'connected' &&
                coachPosts.some(Boolean) ? (
                  <CoachAndGrowthBar
                    aiEnabled={canAddressComments}
                    canEditText={canEditText && ownEditor}
                    onReview={openReview}
                    channel={active}
                    channels={channels}
                    draftId={initial.id}
                    editor={editor}
                    hasAutoPlug={Boolean(
                      versionFor(document.versions, 'x').options?.automation?.plugText?.trim()
                    )}
                    hasMedia={document.value.some((node) => attachmentsIn(node).length > 0)}
                    hasPoll={activePublication.settings.some((entry) => Boolean(entry.poll))}
                    onAddMedia={canEditText ? addMedia : undefined}
                    onMoveLinkToReply={canEditText ? moveXLinkToReply : undefined}
                    posts={coachPosts}
                    set={set ?? undefined}
                  />
                ) : null}
                {account &&
                enabled.includes(account.id) &&
                CAPABILITIES[active].kinds.includes('quote') ? (
                  <LinkedQuotes
                    key={`${initial.id}:${account.id}:${live.has(account.id)}`}
                    draftId={initial.id}
                    source={account}
                    pasted={pastedDraft?.account === account.id ? pastedDraft : null}
                    onClearPaste={() => setPastedDraft(null)}
                    sets={library.sets}
                    canPublish={canPublish && server.status !== 'archived'}
                    canCreate={!locked && !live.has(account.id)}
                    flush={flush}
                    requireApproval={requireApproval}
                  />
                ) : null}
                <DraftPosts
                  canSchedule={canPublish}
                  edited={edited}
                  fixFor={(platform) => {
                    const channel = channelForPlatform(platform)
                    const found = blockers.filter((blocker) => blocker.channel === channel)
                    if (!channel || found.length === 0) return null
                    return {
                      // A retry waits while the platform's account or required options are unfinished.
                      blocksRetry: found.some(
                        (blocker) => blocker.fix === 'account' || blocker.options
                      ),
                      label: blockerFixLabel(found[0]),
                      open: () => jumpTo(found[0]),
                      problems: found.map((blocker) =>
                        blocker.text.replace(`${CHANNEL_META[channel].label}: `, '')
                      ),
                    }
                  }}
                  notAttempted={items
                    .filter(
                      (item) => !posts.some((post) => post.channelConnectionId === item.account.id)
                    )
                    .map(({ account: destination }) => ({
                      channel: destination.channel,
                      id: destination.id,
                      label: CHANNEL_META[destination.channel].label,
                    }))}
                  zone={set?.timeZone}
                  onReschedule={
                    canPublish && edited.size > 0 ? () => startPublishing('schedule') : undefined
                  }
                  onCancel={async (postId) => {
                    try {
                      await trpcClient.scheduledPost.cancel.mutate({ scheduledPostId: postId })
                      await refreshPosts()
                      toast.success('Post cancelled.')
                    } catch (error) {
                      toast.error(
                        error instanceof Error ? error.message : 'The post could not be cancelled.'
                      )
                    }
                  }}
                  onChange={(changed) =>
                    setPosts((current) =>
                      current.some((post) => post.id === changed.id)
                        ? current.map((post) => (post.id === changed.id ? changed : post))
                        : [changed, ...current]
                    )
                  }
                  onEdit={(platform) => {
                    const channel = channelForPlatform(platform)
                    if (channel && channels.includes(channel)) setTab(channel)
                    focusRoot.current?.closest('main')?.scrollTo({ top: 0 })
                  }}
                  posts={posts}
                />
              </>
            )}
          </div>
          {/* Takes the slack under a short post, so the bar below it does not
                float in the middle of the page. */}
          <div className="h-32 shrink-0 grow" />
          {/* Below the post, so the caret comes first, and pinned so it stays in view. */}
          {trying ? (
            <div
              className="sticky bottom-0 z-10 flex flex-wrap items-center justify-between gap-2 border-t bg-background p-3"
              data-testid="tool-review-actions"
            >
              <span className="text-xs">
                {CHANNEL_META[active].label}
                {tools.linked ? ' + linked' : ' only'} · Preview
              </span>
              <div className="flex gap-1">
                <Button size="sm" variant="ghost" onClick={tools.discard}>
                  Discard
                </Button>
                <Button
                  size="sm"
                  disabled={
                    tools.stale ||
                    !tools.projected ||
                    previewPublication.serialized.posts.some(
                      (p) => p.length > previewPublication.serialized.limit
                    )
                  }
                  onClick={tools.apply}
                >
                  Apply change
                </Button>
              </div>
            </div>
          ) : showSchedule || (canEdit && !focus) ? (
            <div
              className="sticky bottom-0 z-10 grid gap-2 border-t border-border bg-background px-1 pt-1 lg:pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] sm:px-6"
              ref={reserveScrollSpace}
              data-testid="publish-bar"
            >
              {focus ? null : (
                // Where this post goes and what it is, beside the action that starts the next one.
                <div
                  className="hidden flex-wrap items-center gap-2 lg:flex"
                  data-testid="writing-bar"
                >
                  <DestinationSummary
                    accounts={items.map((item) => item.account)}
                    empty="No account is switched on"
                  />
                  {postCount > 1 ? (
                    <span className="text-label text-muted-foreground" data-testid="thread-label">
                      <span className="font-medium text-foreground">
                        Thread · {postCount} posts
                      </span>
                      {' · '}
                      {CAPABILITIES[primary].thread
                        ? `${postCount === 2 ? 'post 2 replies' : `posts 2–${postCount} reply in order`} to post 1 on ${CHANNEL_META[primary].label}`
                        : `published as one ${CHANNEL_META[primary].label} post`}
                    </span>
                  ) : null}
                  {canEdit ? (
                    <Button
                      className="ms-auto"
                      onClick={startNext}
                      size="sm"
                      title={`Saves this draft and opens a blank one for the same accounts (${mod}.)`}
                      variant="outline"
                    >
                      {postCount > 1 ? 'New standalone post' : 'Save draft & new'}
                    </Button>
                  ) : null}
                </div>
              )}
              {showSchedule ? (
                <div className="flex items-center justify-between gap-1 lg:hidden">
                  {canEdit ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      aria-label="Save draft & new"
                      data-testid="mobile-new-draft"
                      onClick={startNext}
                    >
                      + New
                    </Button>
                  ) : null}
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-expanded={showFixes}
                    onClick={() =>
                      blockers.length ? setShowFixes(!showFixes) : setPanel('preview')
                    }
                  >
                    {blockers.length ? `${blockers.length} to fix` : `${items.length} selected`}
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => startPublishing('publish')}>
                    Publish now…
                  </Button>
                  <Button
                    size="sm"
                    data-testid="mobile-schedule"
                    disabled={choice?.invalid}
                    onClick={() => startPublishing('schedule')}
                  >
                    Schedule…
                  </Button>
                </div>
              ) : null}
              {showSchedule && blockers.length > 0 && (!narrow || showFixes) ? (
                <FixList
                  action={blockedAction}
                  blockers={blockers}
                  listRef={fixList}
                  onJump={jumpTo}
                  onProceed={(action) => {
                    if (action === 'publish' || !choice?.invalid) setDialog(action)
                  }}
                  onRemove={
                    canEdit && items.length > 1
                      ? (channel) => {
                          const off = items.find((item) => item.account.channel === channel)
                          if (off) toggle(off.account.id, false)
                        }
                      : undefined
                  }
                />
              ) : null}
              {focus || !showSchedule ? null : (
                <ScheduleDock
                  blocked={blockers.length > 0}
                  context={context}
                  initialDay={choice?.day ?? params.get('day') ?? undefined}
                  initialTime={choice?.time ?? params.get('time') ?? undefined}
                  onMore={() => setDialog('schedule')}
                  onChoice={setChoice}
                  onPublishNow={() => startPublishing('publish')}
                />
              )}
            </div>
          ) : null}
        </div>
      </div>
      {sidePanel && !focus && !narrow && !settingsOpen(params) ? (
        <aside
          aria-label={PANEL_TITLES[sidePanel]}
          // Sticky at the frame's height, so the panel stays in view as the draft scrolls.
          className={cn(
            'sticky top-0 max-h-[calc(100vh-1rem-2px)] min-w-64 self-start overflow-y-auto border-l border-border animate-in fade-in duration-150',
            split ? 'max-w-[70%]' : 'max-w-[48vw]'
            // The assistant fills the column (its max height caps it) so its message box sits at the foot.
          )}
          ref={fitToScroller}
          data-composer-panel
          data-testid={split ? 'workspace-side-column' : undefined}
          style={{ width: panelWidth }}
        >
          <div
            role="separator"
            aria-label="Resize sidebar"
            aria-orientation="vertical"
            aria-valuemin={panelLimits(bodyArea.current?.closest('main')?.clientWidth ?? 0).min}
            aria-valuemax={panelLimits(bodyArea.current?.closest('main')?.clientWidth ?? 0).max}
            aria-valuenow={panelWidth}
            tabIndex={0}
            className="absolute inset-y-0 left-0 z-10 w-1 cursor-col-resize touch-none hover:bg-brand focus:bg-brand"
            onPointerDown={(event) => {
              resize.current = { x: event.clientX, width: panelWidth }
              event.currentTarget.setPointerCapture(event.pointerId)
            }}
            onPointerMove={(event) => {
              if (!resize.current) return
              const { max, min } = panelLimits(bodyArea.current?.closest('main')?.clientWidth ?? 0)
              setPanelWidth(
                Math.min(
                  max,
                  Math.max(min, resize.current.width + resize.current.x - event.clientX)
                )
              )
            }}
            onPointerUp={() => {
              resize.current = null
              rememberWorkspaceShare(split, panelWidth, bodyArea.current)
            }}
            onPointerCancel={() => {
              resize.current = null
            }}
            onKeyDown={(event) => {
              if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
                event.preventDefault()
                const { max, min } = panelLimits(
                  bodyArea.current?.closest('main')?.clientWidth ?? 0
                )
                const next = Math.min(
                  max,
                  Math.max(min, panelWidth + (event.key === 'ArrowLeft' ? 32 : -32))
                )
                setPanelWidth(next)
                rememberWorkspaceShare(split, next, bodyArea.current)
              }
            }}
          />
          {/* The workspace's preview is its standing column, so it has no close. */}
          {split && sidePanel === 'preview' ? (
            <div className="border-b border-border px-4 py-2">
              <h2 className="text-ui-lg font-medium text-foreground">Preview</h2>
            </div>
          ) : (
            <PanelHeader onClose={() => setPanel(null)} title={PANEL_TITLES[sidePanel]} />
          )}
          {panelContent}
        </aside>
      ) : null}
      {sidePanel && !focus && narrow && !settingsOpen(params) ? (
        <>
          <Sheet onOpenChange={(open) => !open && setPanel(null)} open>
            <SheetContent
              className={
                sidePanel === 'tools' || trying
                  ? 'max-h-[76dvh] overflow-y-auto rounded-t-2xl p-0 pb-6'
                  : 'w-full overflow-y-auto p-0 sm:max-w-md'
              }
              side={sidePanel === 'tools' || trying ? 'bottom' : 'right'}
            >
              <SheetHeader>
                <SheetTitle>{PANEL_TITLES[sidePanel]}</SheetTitle>
                <SheetDescription className="sr-only">
                  {PANEL_TITLES[sidePanel]} for this draft
                </SheetDescription>
              </SheetHeader>
              {panelContent}
            </SheetContent>
          </Sheet>
        </>
      ) : null}
      {description ? (
        <PreviewImageDescription
          assetId={description.assetId}
          initialAlt={description.alt}
          onClose={() => setDescription(null)}
          onSaved={(alt) => onDescriptionSaved(description.assetId, alt)}
        />
      ) : null}
      <AlertDialog onOpenChange={setPostAgain} open={postAgain}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Post this again as a new draft?</AlertDialogTitle>
            <AlertDialogDescription>
              This post is already live, so it stays as it is. The copy starts with no schedule:
              nothing goes out until you schedule it. Platforms can treat the same text posted twice
              as spam, so change it if you can.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Keep this one</AlertDialogCancel>
            <AlertDialogAction
              onClick={() =>
                void (async () => {
                  await flush()
                  const copy = await writeApi.duplicate(initial.id)
                  router.push(`/publish/${copy.draft.id}`)
                })().catch((error: unknown) =>
                  toast.error(
                    error instanceof Error ? error.message : 'The copy could not be made.'
                  )
                )
              }
            >
              Make a new draft
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      {!trying && (dialog === 'schedule' || dialog === 'queue') ? (
        <ScheduleDialog
          context={context}
          initialDay={choice?.day ?? params.get('day') ?? undefined}
          initialTime={choice?.time ?? params.get('time') ?? undefined}
          initialZone={choice?.zone}
          initialQueue={dialog === 'queue'}
          onPreview={() => {
            setDialog(null)
            setPanel('preview')
          }}
          onClose={() => setDialog(null)}
        />
      ) : null}
      {!trying && dialog === 'publish' ? (
        <PublishReview
          context={context}
          onClose={() => setDialog(null)}
          onPreview={() => {
            setDialog(null)
            setPanel('preview')
          }}
        />
      ) : null}
      {dialog === 'share' ? (
        <ShareDialog
          onInsertLink={
            CAPABILITIES[active].thread
              ? (link) => {
                  if (editor.current) appendPost(editor.current, `Read the thread: ${link}`)
                }
              : undefined
          }
          canEdit={canEdit}
          draft={server}
          onClose={() => {
            setDialog(null)
            requestAnimationFrame(() => shareButton.current?.focus())
          }}
          onDraft={setServer}
        />
      ) : null}
      {dialog === 'copy-poll' && canEditText && copiedPoll ? (
        <CopyPollDialog
          source={copiedPoll.channel}
          poll={copiedPoll.poll}
          destinations={accounts.map((account) => ({
            channel: account.channel,
            limits: account.pollLimits,
          }))}
          onClose={() => setDialog(null)}
          onPrepare={(target) => {
            if (target !== primary && versionFor(document.versions, target).mode !== 'manual')
              update((current) => ({
                versions: forkVersion(
                  current.versions,
                  target,
                  current.value as PlateBody,
                  server.version,
                  Boolean(CAPABILITIES[target].thread)
                ),
              }))
            setTab(target)
          }}
          onCopy={(target, poll) => {
            const current = editor.current
            const index = current?.children.findIndex((node) => node.type === 'post_break') ?? -1
            if (!current || editorChannel.current !== target || index < 0) {
              toast.info('Wait for the destination editor to load, then copy the poll.')
              return false
            }
            current.tf.setNodes({ poll: structuredClone(poll) }, { at: [index] })
            toast.success('Poll copied. Review the destination before scheduling.')
            return true
          }}
        />
      ) : null}
      {canAddressComments ? (
        <ReviewDialog
          open={reviewOpen}
          key={initial.id}
          onClose={() => setReviewOpen(false)}
          editor={editor}
          canEditText={canEditText && ownEditor}
          verifyReview={verifyReview}
          canManageSets={canManageSets}
          channel={active}
          draftId={initial.id}
          set={set ?? undefined}
        />
      ) : null}
      {dialog === 'substack-note' && canHandoff ? (
        <SubstackNoteDialog
          key={`note:${initial.id}`}
          draft={server}
          onPlanned={setServer}
          zone={server.planTimeZone ?? set?.timeZone ?? 'UTC'}
          canEdit={canEdit && !requireApproval}
          canExport={
            server.status !== 'archived' &&
            !conflict &&
            saveState === 'saved' &&
            (!requireApproval || approved)
          }
          excerpts={library.library.map((draft) => draft.excerpt ?? '')}
          onClose={() => setDialog(null)}
          posts={activePublication.serialized.posts}
        />
      ) : null}
      {dialog === 'media' && canEditText && ownEditor && editorInstance ? (
        <MediaImportDialog
          editor={editorInstance}
          returnedAsset={params.get('attach') ?? ''}
          returnedType={params.get('attachType') ?? ''}
          onClose={() => {
            setDialog(null)
            const url = new URL(window.location.href)
            url.searchParams.delete('attach')
            url.searchParams.delete('attachType')
            window.history.replaceState(null, '', url)
          }}
        />
      ) : null}
      {dialog === 'paste' && canEditText && ownEditor ? (
        <PasteThreadDialog
          channel={active}
          editor={editor}
          limit={activePublication.serialized.limit}
          onClose={() => setDialog(null)}
        />
      ) : null}
      {dialog === 'backups' ? (
        <BackupsBrowser
          channels={channels}
          current={document.value as PlateBody}
          draftId={initial.id}
          onClose={() => setDialog(null)}
        />
      ) : null}
      {dialog === 'compare' ? (
        <CompareDialog
          channel={active}
          onClose={() => setDialog(null)}
          primary={primary}
          value={document.value as PlateBody}
          versions={document.versions}
        />
      ) : null}
    </div>
  )
  return (
    <OpenEditorTools.Provider value={server.kind === 'article' ? null : tools.open}>
      <SocialMentionContext.Provider
        value={{ channel: active, setId: server.socialSetId ?? set?.id ?? null }}
      >
        <HashtagsContext.Provider value={vocabulary.hashtags}>
          <ComposerCommandsContext.Provider
            value={{
              addMedia,
              channel: active,
              channels,
              drive,
              giphy,
              senja,
              openTool: setTool,
              editorTools: server.kind === 'article' ? undefined : tools.open,
              postSetting: (number, setting) => setPostSetting({ at: Date.now(), number, setting }),
              snippets,
            }}
          >
            <PostSettingRequestContext.Provider value={postSetting}>
              {splitting && (
                <div
                  role="status"
                  className="absolute top-4 left-1/2 z-50 -translate-x-1/2 rounded-lg border bg-card px-4 py-2 text-sm shadow-md"
                >
                  Creating drafts…
                </div>
              )}
              {aiEnabled ? (
                <RefineProvider
                  apiRef={refineApi}
                  editable={canRewrite && ownEditor}
                  channel={active}
                  draftId={initial.id}
                  editor={editor}
                  limit={activePublication.serialized.limit}
                  limitFor={limitFor}
                  onVersion={writeVersion}
                  versions={document.versions}
                  versionBase={(target) =>
                    adaptBody(
                      (editor.current?.children ?? document.value) as PlateBody,
                      Boolean(CAPABILITIES[target].thread)
                    )
                  }
                >
                  {composer}
                </RefineProvider>
              ) : (
                composer
              )}
            </PostSettingRequestContext.Provider>
          </ComposerCommandsContext.Provider>
        </HashtagsContext.Provider>
      </SocialMentionContext.Provider>
    </OpenEditorTools.Provider>
  )
}

/** The empty post's prompt per platform, as each platform asks it. */

/**
 * What stops this draft from publishing, always in view beside the post. Each
 * item goes straight to where it is fixed.
 */
function FixList({
  action,
  blockers,
  listRef,
  onJump,
  onProceed,
  onRemove,
}: {
  /** The publishing button that was pressed, if one was. */
  action: PublishAction | null
  blockers: ScheduleBlocker[]
  listRef: React.RefObject<HTMLDivElement | null>
  onJump: (blocker: ScheduleBlocker) => void
  onProceed: (action: PublishAction) => void
  /** Stop publishing to a platform; missing when it is the only one. */
  onRemove?: (channel: DraftChannel) => void
}) {
  return (
    <div
      className="max-h-[30dvh] overflow-y-scroll overscroll-contain rounded-lg border border-warning/40 bg-warning/4 p-2 outline-none focus-visible:ring-2 focus-visible:ring-ring"
      data-testid="blockers"
      ref={listRef}
      tabIndex={-1}
    >
      <p className="sticky top-0 z-10 bg-background px-2 py-1 text-xs text-muted-foreground">
        {blockers.length} {blockers.length === 1 ? 'issue' : 'issues'} before you{' '}
        {action === 'publish' ? 'publish' : 'schedule'}
        {blockers.length > 1 ? ' · Scroll or Tab to review all' : ''}
      </p>
      <ul className="grid gap-0.5">
        {blockers.map((blocker, index) => (
          <li key={blocker.text}>
            <Button
              className="h-auto w-full items-start justify-between gap-2 px-2 py-1.5 text-left text-xs font-normal whitespace-normal"
              onClick={() => onJump(blocker)}
              size={null}
              variant="ghost"
            >
              <span className="min-w-0">
                {blocker.text}
                {blockerFixLabel(blocker) ? (
                  <span className="mt-0.5 block font-medium text-foreground">
                    {blockerFixLabel(blocker)}
                  </span>
                ) : null}
              </span>
              <CaretRightIcon aria-hidden className="mt-0.5 size-3.5 shrink-0" />
            </Button>
            {/* Once per platform, under the first thing it needs. */}
            {onRemove &&
            blocker.channel &&
            blockers.findIndex((item) => item.channel === blocker.channel) === index ? (
              <Button
                className="mx-2 mb-1 h-6 px-1.5 text-xs font-normal text-muted-foreground"
                onClick={() => onRemove(blocker.channel!)}
                size={null}
                variant="ghost"
              >
                Remove {CHANNEL_META[blocker.channel].label} from this post
              </Button>
            ) : null}
          </li>
        ))}
      </ul>
      {action ? (
        <Button
          className="mt-1 w-full justify-start px-2 text-xs font-normal text-muted-foreground"
          onClick={() => onProceed(action)}
          size="sm"
          variant="ghost"
        >
          {action === 'schedule' ? 'Save as planned instead…' : 'See the review anyway'}
        </Button>
      ) : null}
    </div>
  )
}

const WORKSPACE_SHARE_KEY = 'shots:publish-workspace:side-share'

/** The share of the workspace the side column takes: 45% until someone drags it. */
function readWorkspaceShare(): number {
  try {
    const stored = Number(window.localStorage.getItem(WORKSPACE_SHARE_KEY))
    return stored >= 0.2 && stored <= 0.7 ? stored : 0.45
  } catch {
    return 0.45
  }
}

/** Keep a dragged split for the next time the workspace opens; the page keeps its own width. */
function rememberWorkspaceShare(split: boolean, width: number, body: HTMLElement | null) {
  const scroller = body?.closest('main')?.clientWidth
  if (!split || !scroller) return
  try {
    window.localStorage.setItem(WORKSPACE_SHARE_KEY, String(width / scroller))
  } catch {
    // Private mode or a full store only loses the memory.
  }
}

/** Panel titles. */
const PANEL_TITLES: Record<Panel, string> = {
  tools: 'Editor tools',
  comments: 'Comments',
  options: 'Post options',
  preview: 'Preview',
  properties: 'Draft details',
}

function PanelButton({
  active,
  className,
  icon,
  label,
  onClick,
  shortcut,
}: {
  active: boolean
  className?: string
  icon: React.ReactNode
  label: string
  onClick: () => void
  shortcut?: string
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          aria-label={label}
          aria-pressed={active}
          className={cn('size-8 px-0', active && 'bg-foreground/[0.08] text-foreground', className)}
          onMouseDown={(event) => event.preventDefault()}
          onClick={onClick}
          size="sm"
          variant="ghost"
        >
          {icon}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{shortcut ? `${label} (${shortcut})` : label}</TooltipContent>
    </Tooltip>
  )
}

function PanelHeader({ onClose, title }: { onClose: () => void; title: string }) {
  return (
    <div className="flex items-center justify-between border-b border-border px-4 py-2">
      <h2 className="text-ui-lg font-medium text-foreground">{title}</h2>
      <Button
        aria-label={`Close ${title}`}
        className="size-8 px-0"
        onClick={onClose}
        size="sm"
        title={`Close ${title}`}
        variant="ghost"
      >
        <XIcon aria-hidden className="size-4" />
      </Button>
    </div>
  )
}

/** The post a reply answers or a quote embeds, above the text. */
function TargetBanner({ draft }: { draft: DraftWire }) {
  if (!draft.target || draft.kind === 'standard') return null
  const label = {
    article: 'Article',
    quote: 'Quoting',
    reply: 'Replying to',
    repurpose: 'Repurposed from',
    substack: 'Restacking',
    standard: '',
  }[draft.kind]
  return (
    <div
      className={cn('mb-2 flex items-center gap-2 text-xs text-muted-foreground', POST_COLUMN)}
      data-testid="draft-target"
    >
      <span className="rounded-full bg-foreground/[0.06] px-2 py-0.5">{label}</span>
      {draft.target.url ? (
        <a
          className="truncate text-info hover:underline"
          href={draft.target.url}
          rel="noreferrer"
          target="_blank"
        >
          {draft.target.url}
        </a>
      ) : (
        <span>a published draft</span>
      )}
    </div>
  )
}
