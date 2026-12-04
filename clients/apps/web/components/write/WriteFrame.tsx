'use client'

import { useWriteRouter } from '@/components/write/write-context'

import * as React from 'react'
import dynamic from 'next/dynamic'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { DraftSettingsDrawer } from '@/components/drafts/DraftSettingsDrawer'
import { WorkspaceNav } from '@/components/plan/WorkspaceNav'
import { cn } from '@/lib/utils'
import { useLauncherFocus } from './launcher-focus'
import { WriteRail } from './library'
import { PendingDraftInput, useBlankDraft } from './pending-draft'
import { COMMAND_SHORTCUTS, type Shortcut, useKeys, useShortcuts } from './shortcuts'
import {
  type DraftCommand,
  draftHref,
  useNewDraft,
  useWrite,
  type WriteLibrary,
  WriteProvider,
} from './write-context'

// The palette is not part of reading a draft: it loads after the page, ahead of first use.
const CommandPalette = dynamic(() => import('./CommandPalette'), { ssr: false })

/** Publish pages that are not drafts: /publish/<one of these> opens no editor. */
const PUBLISH_SECTIONS = new Set([
  'analyze',
  'batches',
  'calendar',
  'digest',
  'email',
  'engage',
  'link-checks',
])

/** Whether the element is, or sits inside, a draft link or a control marked as opening the editor. */
function opensEditor(element: Element): boolean {
  if (element.closest('[data-opens-editor]')) return true
  const link = element.closest('a[href]')
  if (!(link instanceof HTMLAnchorElement)) return false
  const draft = /\/publish\/([^/]+)\/?$/.exec(new URL(link.href).pathname)?.[1]
  return draft !== undefined && !PUBLISH_SECTIONS.has(draft)
}

/** The shortcuts the reference lists, with where each applies. */
export const SHORTCUT_REFERENCE: {
  group: string
  items: (Pick<Shortcut, 'alt' | 'key' | 'mod' | 'shift'> & { label: string })[]
}[] = [
  {
    group: 'Everywhere in Publish',
    items: [
      { key: 'k', label: 'Search and commands', mod: true },
      { key: '/', label: 'Show or hide the drafts list', mod: true },
      { key: '1', label: 'Posts', mod: true, shift: true },
      { key: '2', label: 'Calendar', mod: true, shift: true },
      { key: '.', label: 'New draft', mod: true },
      { alt: true, key: 'arrowdown', label: 'Next draft', mod: true },
      { alt: true, key: 'arrowup', label: 'Previous draft', mod: true },
      { key: '/', label: 'This list of shortcuts', mod: true, shift: true },
    ],
  },
  {
    group: 'In a draft',
    items: [
      { key: '\\', label: 'Draft details', mod: true },
      { key: 'p', label: 'Pin or unpin', mod: true, shift: true },
      { alt: true, key: 's', label: 'Share', mod: true },
      {
        key: 'enter',
        label: 'Open the publish review (never publishes by itself)',
        mod: true,
        shift: true,
      },
      {
        alt: true,
        key: 'enter',
        label: 'Schedule at the next free slot (opens the review)',
        mod: true,
      },
      // ⌘Enter already makes a new post in a thread, so scheduling from the
      // keyboard lives in the field where the time is typed.
      {
        key: 'enter',
        label: 'In the dock’s “Or type it” field: schedule (with ⇧: schedule and open the next draft)',
      },
      { alt: true, key: 'arrowup', label: 'Move the post up' },
      { alt: true, key: 'arrowdown', label: 'Move the post down' },
      { key: 'f', label: 'Focus mode', mod: true, shift: true },
      { key: 'h', label: 'Display mode: compact or comfortable', mod: true, shift: true },
      { key: 'm', label: 'Comment on the selection', mod: true, shift: true },
      { key: 'v', label: 'Preview', mod: true, shift: true },
    ],
  },
  {
    // The editor's commands, from the registry the slash menu reads.
    group: 'In the editor',
    items: [
      { key: '/', label: 'Commands, at the start of a line or after a space' },
      ...COMMAND_SHORTCUTS,
      { key: 'e', label: 'Ask AI (also)', mod: true, shift: true },
    ],
  },
]

/**
 * The Write frame: the library on the left and the open draft, or a hint,
 * filling the rest. On a phone the library is the page until a draft opens,
 * then a drawer; the draft's identity and save state stay visible.
 */
export function WriteFrame({
  activeId,
  campaignsEnabled = false,
  canEdit,
  canManageSets,
  canPublish,
  canReview,
  children,
  data,
  section = 'drafts',
}: {
  activeId?: string
  /** Campaigns are usable here: the rollout and a paid plan. */
  campaignsEnabled?: boolean
  canEdit: boolean
  canManageSets: boolean
  canPublish: boolean
  canReview: boolean
  children: React.ReactNode
  data: WriteLibrary
  /** The Publish tab this page belongs to. */
  section?: 'analyze' | 'drafts'
}) {
  return (
    <WriteProvider
      activeId={activeId}
      canEdit={canEdit}
      canManageSets={canManageSets}
      canPublish={canPublish}
      canReview={canReview}
      data={data}
    >
      <FrameLayout activeId={activeId} campaignsEnabled={campaignsEnabled} section={section}>
        {children}
      </FrameLayout>
      {/* Every Publish page opens its brand's settings over itself (?settings=scheduling). */}
      {data.activeSet ? (
        <DraftSettingsDrawer
          advancedScheduling={data.advancedScheduling}
          canManage={canManageSets}
          socialSetId={data.activeSet.id}
        />
      ) : null}
    </WriteProvider>
  )
}

/** Opens the drafts drawer on a phone, from anywhere in the frame. */
export const DraftsDrawerContext = React.createContext<() => void>(() => {})

function FrameLayout({
  activeId,
  campaignsEnabled,
  children,
  section,
}: {
  activeId?: string
  campaignsEnabled: boolean
  children: React.ReactNode
  section: 'analyze' | 'drafts'
}) {
  const router = useWriteRouter()
  const keys = useKeys()
  const { canEdit, data, draftCommandsRef } = useWrite()
  // On a phone a new post takes the screen, as an open draft does.
  const blank = useBlankDraft()
  const [railOpen, setRailOpen] = React.useState(true)
  const [drawer, setDrawer] = React.useState(false)
  const [palette, setPalette] = React.useState(false)
  // The open draft's actions as they were when the palette opened.
  const [draftCommands, setDraftCommands] = React.useState<DraftCommand[]>([])
  const [reference, setReference] = React.useState(false)
  const [creating, setCreating] = React.useState(false)
  const [keyboardInset, setKeyboardInset] = React.useState(0)
  React.useEffect(() => {
    const viewport = window.visualViewport
    if (!viewport) return
    const resize = () =>
      setKeyboardInset(Math.max(0, window.innerHeight - viewport.height - viewport.offsetTop))
    resize()
    viewport.addEventListener('resize', resize)
    viewport.addEventListener('scroll', resize)
    return () => {
      viewport.removeEventListener('resize', resize)
      viewport.removeEventListener('scroll', resize)
    }
  }, [])
  const startDraft = useNewDraft()
  const newDraft = async () => {
    if (!canEdit || creating) return
    setCreating(true)
    try {
      startDraft()
    } finally {
      setCreating(false)
    }
  }
  const { remember: rememberLauncher, restore: restoreFocus } = useLauncherFocus()
  const open = (setter: (value: boolean) => void) => {
    rememberLauncher()
    setter(true)
  }
  React.useEffect(() => {
    const show = () => {
      rememberLauncher()
      setDraftCommands(draftCommandsRef.current)
      setPalette(true)
    }
    window.addEventListener('shots:search-write', show)
    return () => window.removeEventListener('shots:search-write', show)
  }, [draftCommandsRef, rememberLauncher])
  const step = (delta: number) => {
    const ids = data.library.map((draft) => draft.id)
    const index = activeId ? ids.indexOf(activeId) : -1
    const next = ids[Math.min(ids.length - 1, Math.max(0, index + delta))]
    if (next && next !== activeId) router.push(draftHref(next, data.activeSet?.id))
  }
  useShortcuts([
    {
      key: '/',
      label: 'Drafts list',
      mod: true,
      run: () => setRailOpen((current) => !current),
      inEditor: true,
    },
    {
      key: '!',
      label: 'Drafts',
      mod: true,
      run: () => router.push(`/publish${data.activeSet ? `?set=${data.activeSet.id}` : ''}`),
      shift: true,
      inEditor: true,
    },
    {
      key: '1',
      label: 'Drafts',
      mod: true,
      run: () => router.push(`/publish${data.activeSet ? `?set=${data.activeSet.id}` : ''}`),
      shift: true,
      inEditor: true,
    },
    {
      key: '@',
      label: 'Calendar',
      mod: true,
      run: () => router.push(`/publish/calendar${data.activeSet ? `?set=${data.activeSet.id}` : ''}`),
      shift: true,
      inEditor: true,
    },
    {
      key: '2',
      label: 'Calendar',
      mod: true,
      run: () => router.push(`/publish/calendar${data.activeSet ? `?set=${data.activeSet.id}` : ''}`),
      shift: true,
      inEditor: true,
    },
    {
      key: '.',
      label: 'New draft',
      mod: true,
      inEditor: true,
      run: () => void newDraft(),
    },
    {
      alt: true,
      key: 'arrowdown',
      label: 'Next draft',
      mod: true,
      run: () => step(1),
      inEditor: true,
    },
    {
      alt: true,
      key: 'arrowup',
      label: 'Previous draft',
      mod: true,
      run: () => step(-1),
      inEditor: true,
    },
    {
      key: '?',
      label: 'Shortcuts',
      mod: true,
      run: () => open(setReference),
      shift: true,
      inEditor: true,
    },
    {
      key: '/',
      label: 'Shortcuts',
      mod: true,
      run: () => open(setReference),
      shift: true,
      inEditor: true,
    },
  ])
  React.useEffect(() => {
    // Loaded ahead, so the palette's input is there for the first keystroke.
    const timer = setTimeout(() => void import('./CommandPalette'), 0)
    // The editor is about 1 MB compressed, so it loads when the pointer or keyboard focus
    // reaches something that opens it. A visit that only reads the list never downloads it.
    const intent = ['pointerover', 'focusin'] as const
    const stop = () =>
      intent.forEach((type) => document.removeEventListener(type, onIntent, true))
    function onIntent(event: Event) {
      if (!(event.target instanceof Element) || !opensEditor(event.target)) return
      stop()
      void import('@/components/drafts/DraftEditor')
    }
    intent.forEach((type) =>
      document.addEventListener(type, onIntent, { capture: true, passive: true })
    )
    return () => {
      clearTimeout(timer)
      stop()
    }
  }, [])
  return (
    <DraftsDrawerContext.Provider value={() => setDrawer(true)}>
      <div
        className="flex h-[calc(100dvh-3.5rem)] min-h-0 flex-col md:h-[calc(100vh-1rem-2px)]"
        data-testid="write-frame"
      >
        {/* On a phone an open draft keeps the whole screen; its header leads back to the list. */}
        <div className={cn(activeId && section === 'drafts' && 'hidden md:block')}>
          <WorkspaceNav
            active={section}
            scope={data.activeSet ? `?set=${data.activeSet.id}` : ''}
          />
        </div>
        <div className="flex min-h-0 flex-1">
          {activeId || section !== 'drafts' ? (
            <div
              data-write-rail-column
              className={cn(
                'w-full shrink-0 border-border md:w-80 md:border-r',
                activeId || blank ? 'hidden' : 'block',
                railOpen ? 'md:block' : 'md:hidden'
              )}
            >
              <WriteRail key={data.activeSet?.id ?? 'none'} />
            </div>
          ) : null}
          <div
            className={cn(
              'relative flex min-w-0 flex-1',
              section !== 'drafts' && !activeId && !blank && 'hidden md:flex'
            )}
          >
            <main
              // Focused controls scroll clear of the floating formatting bar.
              className="relative min-w-0 flex-1 scroll-pb-32 overflow-y-auto"
            >
              {children}
            </main>
            {/* A new post opens here, in the editor's column beside the drafts list. */}
            <PendingDraftInput variant="write" />
          </div>
        </div>
      </div>
      {canEdit ? (
        <Button
          aria-label="New draft"
          className="fixed right-4 z-20 size-11 rounded-full shadow-lg md:hidden"
          data-testid="mobile-new-draft"
          disabled={creating}
          onClick={() => void newDraft()}
          style={{
            bottom: `calc(${keyboardInset + (activeId ? 84 : 20)}px + env(safe-area-inset-bottom))`,
          }}
          type="button"
        >
          <span aria-hidden className="text-2xl leading-none">
            +
          </span>
        </Button>
      ) : null}
      <Sheet onOpenChange={setDrawer} open={drawer}>
        <SheetContent
          className="w-full pt-10 sm:max-w-sm"
          // Focus the sheet itself: its first button (the Publish tour) would open a
          // tooltip that takes the first Escape instead of the sheet.
          onOpenAutoFocus={(event) => {
            event.preventDefault()
            if (event.currentTarget instanceof HTMLElement) event.currentTarget.focus()
          }}
          side="left"
        >
          <SheetHeader className="sr-only">
            <SheetTitle>Drafts</SheetTitle>
            <SheetDescription>The drafts of this profile.</SheetDescription>
          </SheetHeader>
          <WriteRail key={data.activeSet?.id ?? 'none'} />
        </SheetContent>
      </Sheet>
      {palette ? (
        <CommandPalette
          campaignsEnabled={campaignsEnabled}
          draftCommands={draftCommands}
          onClose={() => {
            setPalette(false)
            restoreFocus()
          }}
          onShortcuts={() => setReference(true)}
        />
      ) : null}
      <Dialog onOpenChange={setReference} open={reference}>
        <DialogContent
          className="max-h-[85dvh] max-w-lg overflow-y-auto"
          // Restore once the focus trap has released, not while it still holds focus.
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            restoreFocus()
          }}
        >
          <DialogHeader>
            <DialogTitle>Keyboard shortcuts</DialogTitle>
            <DialogDescription>
              Shortcuts wait while you type in a field or a dialog is open, except the ones meant
              for writing. Publishing shortcuts only open the review.
            </DialogDescription>
          </DialogHeader>
          {SHORTCUT_REFERENCE.map((group) => (
            <section key={group.group}>
              <h3 className="mb-1 text-xs font-medium uppercase tracking-wide text-muted-foreground">
                {group.group}
              </h3>
              <dl
                className="grid grid-cols-[1fr_auto] gap-x-4 gap-y-1 text-sm"
                data-testid="shortcut-reference"
              >
                {group.items.map((item) => (
                  <React.Fragment key={`${group.group}-${item.label}`}>
                    <dt className="text-foreground">{item.label}</dt>
                    <dd>
                      <kbd className="rounded border border-border bg-foreground/[0.04] px-1.5 py-0.5 text-xs text-foreground">
                        {keys.label(item)}
                      </kbd>
                    </dd>
                  </React.Fragment>
                ))}
              </dl>
            </section>
          ))}
        </DialogContent>
      </Dialog>
    </DraftsDrawerContext.Provider>
  )
}

/** The phone's way back to the drafts list from an open draft. */
export function DraftsDrawerButton() {
  const openDrawer = React.useContext(DraftsDrawerContext)
  return (
    <Button
      aria-label="Drafts"
      className="rounded-md px-2 py-1 text-sm text-muted-foreground hover:text-foreground md:hidden"
      data-drafts-drawer-button
      onClick={openDrawer}
      size={null}
      type="button"
      variant="custom"
    >
      ☰
    </Button>
  )
}
