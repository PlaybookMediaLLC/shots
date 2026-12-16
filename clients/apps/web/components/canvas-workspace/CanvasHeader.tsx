'use client'

import { useEffect, useState } from 'react'
import Link from 'next/link'
import { useRouter } from 'next/navigation'
import { toast } from 'sonner'
import { useQueryClient } from '@tanstack/react-query'
import { RECENT_WORK_KEY } from '@/components/platform-hub/work'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import type { CanvasSession, CanvasSessionState } from '@/lib/canvas/session'
import { useCanvasUi } from '@/lib/canvas/ui-store'
import { cn } from '@/lib/utils'
import { ArrowLeftIcon } from '@phosphor-icons/react/dist/ssr/ArrowLeft'
import { ArrowUUpLeftIcon } from '@phosphor-icons/react/dist/ssr/ArrowUUpLeft'
import { ArrowUUpRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowUUpRight'
import { ClockCounterClockwiseIcon } from '@phosphor-icons/react/dist/ssr/ClockCounterClockwise'
import { ExportIcon } from '@phosphor-icons/react/dist/ssr/Export'
import { MegaphoneIcon } from '@phosphor-icons/react/dist/ssr/Megaphone'
import { PaletteIcon } from '@phosphor-icons/react/dist/ssr/Palette'
import { SquaresFourIcon } from '@phosphor-icons/react/dist/ssr/SquaresFour'
import { StackIcon } from '@phosphor-icons/react/dist/ssr/Stack'
import { RenameDialog } from './CanvasLibrary'
import type { CanvasActions } from './use-canvas-actions'
import type { CanvasDialog } from './CanvasDialogs'

const STATUS: Record<CanvasSessionState['status'], string> = {
  saved: 'Saved to workspace',
  unsaved: 'Unsaved changes',
  saving: 'Saving…',
  offline: 'Offline · kept on this device',
  conflict: 'Save conflict',
  error: 'Not saved',
}

/**
 * Shared 3-zone studio header for Canvas:
 * Left (Back, Rename, Save status) · Center (Undo/Redo, View, History) · Right (Brand, Campaign, Export).
 */
export function CanvasHeader({
  session,
  state,
  actions,
  canEdit,
  canHandOff,
  onDialog,
  presence,
}: {
  session: CanvasSession
  state: CanvasSessionState
  actions: CanvasActions
  canEdit: boolean
  canHandOff: boolean
  onDialog: (dialog: CanvasDialog) => void
  /** Who else has this canvas open. */
  presence?: React.ReactNode
}) {
  const [name, setName] = useState(session.record.name)
  const [renaming, setRenaming] = useState(false)
  const [leaving, setLeaving] = useState(false)
  const router = useRouter()
  const queryClient = useQueryClient()
  const leftOpen = useCanvasUi((ui) => ui.leftOpen)
  const rightOpen = useCanvasUi((ui) => ui.rightOpen)
  const togglePanel = useCanvasUi((ui) => ui.togglePanel)
  const status = STATUS[state.status]

  useEffect(() => {
    const previous = document.title
    document.title = `${name} · Canvas`
    return () => {
      document.title = previous
    }
  }, [name])

  return (
    <header
      className="flex min-h-14 shrink-0 flex-wrap items-center gap-2 border-b border-foreground/10 bg-background px-3 py-2 lg:h-14 lg:flex-nowrap lg:py-0"
      data-studio-header="canvas"
    >
      {/* Left: Back, inline rename, and cloud save status */}
      <div className="flex min-w-0 items-center gap-1.5">
        <Link
          href="/canvas"
          aria-label="Back to Canvas"
          title="Back to Canvas"
          className="inline-flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-foreground/[0.06] hover:text-foreground"
          aria-busy={leaving}
          onNavigate={(event) => {
            event.preventDefault()
            if (leaving) return
            setLeaving(true)
            void (async () => {
              try {
                actions.exitEdit()
                if (canEdit && !(await session.save())) {
                  toast.error(
                    'The canvas could not be saved. Resolve the save problem before leaving.'
                  )
                  return
                }
                router.push('/canvas')
              } catch (failure) {
                toast.error(
                  failure instanceof Error ? failure.message : 'Could not save the canvas.'
                )
              } finally {
                setLeaving(false)
              }
            })()
          }}
        >
          <ArrowLeftIcon className="size-4" aria-hidden="true" />
        </Link>
        <Button
          variant="ghost"
          size="sm"
          className="h-8 min-w-0 max-w-[min(30vw,240px)] shrink gap-1.5 px-2 text-ui-lg font-medium"
          disabled={!canEdit}
          onClick={() => setRenaming(true)}
          title="Rename canvas"
        >
          <StackIcon className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <h1 className="truncate">{name}</h1>
        </Button>
        <span
          role="status"
          aria-live="polite"
          data-testid="canvas-save-status"
          title={`Revision ${state.revision}`}
          className={cn(
            'shrink-0 whitespace-nowrap rounded px-1.5 py-0.5 text-[0.6875rem]',
            (state.status === 'saved' || state.status === 'unsaved' || state.status === 'saving') &&
              'text-muted-foreground',
            (state.status === 'offline' ||
              state.status === 'conflict' ||
              state.status === 'error') &&
              'bg-amber-500/15 text-amber-700 dark:text-amber-300'
          )}
        >
          {status}
        </span>
      </div>

      {/* Center: Undo / Redo, View menu, and Version history */}
      <div className="mx-auto flex max-w-full flex-wrap items-center gap-1">
        {canEdit ? (
          <>
            <Tool
              label="Undo"
              shortcut="⌘Z"
              disabled={!state.canUndo}
              onClick={() => actions.undo()}
            >
              <ArrowUUpLeftIcon className="size-4" />
            </Tool>
            <Tool
              label="Redo"
              shortcut="⇧⌘Z"
              disabled={!state.canRedo}
              onClick={() => actions.redo()}
            >
              <ArrowUUpRightIcon className="size-4" />
            </Tool>
            <span className="mx-1 h-4 w-px bg-foreground/10" aria-hidden="true" />
          </>
        ) : null}

        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="sm" className="h-8 text-xs">
              View
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="center" className="w-52">
            <DropdownMenuLabel className="text-xs">Panels</DropdownMenuLabel>
            <DropdownMenuCheckboxItem
              checked={leftOpen}
              className="text-xs"
              onCheckedChange={() => togglePanel('left')}
              onSelect={(event) => event.preventDefault()}
            >
              Artboards &amp; tools
            </DropdownMenuCheckboxItem>
            <DropdownMenuCheckboxItem
              checked={rightOpen}
              className="text-xs"
              onCheckedChange={() => togglePanel('right')}
              onSelect={(event) => event.preventDefault()}
            >
              Properties
            </DropdownMenuCheckboxItem>
            {canEdit && state.document.artboards.length > 1 ? (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem className="text-xs" onSelect={() => actions.arrangeAsDeck()}>
                  <SquaresFourIcon className="size-3.5" aria-hidden="true" />
                  Arrange as a grid
                </DropdownMenuItem>
              </>
            ) : null}
          </DropdownMenuContent>
        </DropdownMenu>

        <Tool label="History" onClick={() => onDialog('history')}>
          <ClockCounterClockwiseIcon className="size-4" />
        </Tool>
      </div>

      {/* Right: Collaborators, Brand, Campaign, and primary Export */}
      <div className="flex shrink-0 items-center gap-1.5">
        {presence}
        {canEdit ? (
          <Button
            variant="ghost"
            size="sm"
            className="h-8 gap-1.5 px-2.5 text-xs"
            onClick={() => onDialog('brand')}
          >
            <PaletteIcon className="size-4" aria-hidden="true" />
            Brand
          </Button>
        ) : null}
        {canEdit && canHandOff ? (
          <Button
            className="h-8 shrink-0 gap-1.5 whitespace-nowrap px-2.5 text-xs"
            variant="outline"
            size="sm"
            onClick={() => onDialog('campaign')}
          >
            <MegaphoneIcon className="size-4" aria-hidden="true" />
            Campaign
          </Button>
        ) : null}
        <Button
          size="sm"
          className="h-8 gap-1.5 px-3 text-xs"
          onClick={() => onDialog('export')}
        >
          <ExportIcon className="size-4" aria-hidden="true" />
          Export
        </Button>
      </div>

      {renaming ? (
        <RenameDialog
          name={name}
          onClose={() => setRenaming(false)}
          onSave={async (next) => {
            const record = await session.client.canvas.rename.mutate({
              canvasId: session.record.id,
              name: next,
            })
            setName(record.name)
            session.record.name = record.name
            void queryClient.invalidateQueries({ queryKey: RECENT_WORK_KEY })
            setRenaming(false)
          }}
        />
      ) : null}
    </header>
  )
}

/** An icon button in the studio header; its label is its name and its tooltip. */
function Tool({
  label,
  shortcut,
  pressed,
  disabled,
  onClick,
  children,
}: {
  label: string
  shortcut?: string
  pressed?: boolean
  disabled?: boolean
  onClick: () => void
  children: React.ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="ghost"
          size="sm"
          aria-label={label}
          aria-pressed={pressed}
          disabled={disabled}
          className="size-8 rounded-md p-0 text-foreground/75 hover:text-foreground aria-pressed:bg-foreground/[0.07] aria-pressed:text-foreground"
          onClick={onClick}
        >
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{shortcut ? `${label} ${shortcut}` : label}</TooltipContent>
    </Tooltip>
  )
}
