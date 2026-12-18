'use client'

import { publicImageUrl } from '@/lib/assets/public-image'

import * as React from 'react'
import { toast } from 'sonner'
import Link from 'next/link'
import Image from 'next/image'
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
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { CaretDownIcon } from '@phosphor-icons/react/dist/ssr/CaretDown'
import { DownloadIcon as Download04Icon } from '@phosphor-icons/react/dist/ssr/Download'
import { CopyIcon as Copy01Icon } from '@phosphor-icons/react/dist/ssr/Copy'
import { RectangleIcon as AspectRatioIcon } from '@phosphor-icons/react/dist/ssr/Rectangle'
import { PlusIcon as Add01Icon } from '@phosphor-icons/react/dist/ssr/Plus'
import { TrashIcon as Delete02Icon } from '@phosphor-icons/react/dist/ssr/Trash'
import { ArrowBendUpLeftIcon as ArrowTurnBackwardIcon } from '@phosphor-icons/react/dist/ssr/ArrowBendUpLeft'
import { ArrowBendUpRightIcon as ArrowTurnForwardIcon } from '@phosphor-icons/react/dist/ssr/ArrowBendUpRight'
import { ArrowsClockwiseIcon as RefreshIcon } from '@phosphor-icons/react/dist/ssr/ArrowsClockwise'
import { MagicWandIcon as MagicWand01Icon } from '@phosphor-icons/react/dist/ssr/MagicWand'
import { KeyboardIcon as KeyboardIcon } from '@phosphor-icons/react/dist/ssr/Keyboard'
import { DotsThreeIcon as MoreHorizontalIcon } from '@phosphor-icons/react/dist/ssr/DotsThree'
import { selectScreenshot, useImageStore } from '@/lib/store'
import { type SafeZone, safeZoneSchema, useCanvasGuides } from '@/lib/store/canvas-guides'
import { useEditorPanels } from '@/lib/store/editor-panels'
import { SAFE_ZONES } from '@/lib/editor/snapping'
import { useShallow } from 'zustand/react/shallow'
import { readEditorReturn } from '@/lib/platform/editor-handoff'
import { useExport } from '@/hooks/useExport'
import { shouldIgnoreEditorShortcut } from '@/lib/editor-shortcuts'
import { KeyboardShortcutsDialog } from '@/components/canvas/dialogs/KeyboardShortcutsDialog'
import { aspectRatios } from '@/lib/constants/aspect-ratios'
import { AspectRatioPicker } from '@/components/aspect-ratio/aspect-ratio-picker'
import { Popover, PopoverTrigger, PopoverContent } from '@/components/ui/popover'
import dynamic from 'next/dynamic'
import { CopyProgressDialog } from '@/components/canvas/dialogs/CopyProgressDialog'
import { useExportSettings } from '@/lib/export/use-export-settings'
import { formatHasControl } from '@/lib/export/formats'
import { ExportPanel, type PostExport } from '@/components/export/ExportPanel'
import { useLibraryStyleSources } from '@/components/export/batch/use-library-styles'

const PrepareScreenshotPost = dynamic(
  () => import('@/components/workspace/PrepareScreenshotPost').then((m) => m.PrepareScreenshotPost),
  { ssr: false }
)
const BatchWorkspace = dynamic(
  () => import('@/components/export/batch/BatchWorkspace').then((m) => m.BatchWorkspace),
  { ssr: false }
)
import { cn } from '@/lib/utils'
import { ProjectMenu } from '@/components/projects/ProjectMenu'
import { ShareButton } from './share/ShareButton'
import { PublishButton, type PublishButtonHandle } from './publish/PublishButton'
import { FeedbackWidget } from '@/components/FeedbackWidget'
import { AccountMenu } from '@/components/auth/AccountMenu'
import { useIsMobile } from '@/hooks/use-mobile'
import { hasVisibleMockups, shouldRenderSourceImage } from '@/lib/device-mockups/layouts'
import { removeScreenshot } from '@/lib/editor/remove-screenshot'
import { importImages } from '@/lib/editor/import-images'
import { hasEditorContent } from '@/lib/editor/canvas-content'
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'

const RULER_INTERVALS = [25, 50, 100, 200] as const

/** A quiet square toolbar button with a tooltip; `active` marks a toggled tool. */
function ToolButton({
  active = false,
  children,
  className,
  label,
  ...props
}: React.ButtonHTMLAttributes<HTMLButtonElement> & { active?: boolean; label: string }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="custom"
          size={null}
          aria-label={label}
          aria-pressed={props['aria-pressed']}
          className={cn(
            'grid size-8 shrink-0 cursor-pointer place-items-center rounded-lg text-muted-foreground',
            'transition-[color,background-color,transform] duration-150 hover:bg-foreground/[0.06] hover:text-foreground active:scale-95',
            'disabled:pointer-events-none disabled:opacity-35',
            active && 'bg-foreground/[0.08] text-foreground',
            className
          )}
          type="button"
          {...props}
        >
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent side="bottom">{label}</TooltipContent>
    </Tooltip>
  )
}

/** A hairline between toolbar groups. */
function ToolDivider() {
  // last:hidden: a group whose final control renders nothing keeps no trailing hairline.
  return <span aria-hidden className="mx-1 h-4 w-px shrink-0 bg-foreground/[0.08] last:hidden" />
}

export function EditorHeader() {
  const isMobile = useIsMobile()
  const [exportSettings] = useExportSettings()
  const addSlideInputRef = React.useRef<HTMLInputElement>(null)
  const moreButton = React.useRef<HTMLButtonElement>(null)
  const viewButton = React.useRef<HTMLButtonElement>(null)
  const [shortcutsOpen, setShortcutsOpen] = React.useState(false)
  const { guidesInExport, safeZone, setGuides, showThirds, snapping } = useCanvasGuides(
    useShallow((state) => ({
      guidesInExport: state.guidesInExport,
      safeZone: state.safeZone,
      setGuides: state.setGuides,
      showThirds: state.showThirds,
      snapping: state.snapping,
    }))
  )
  const screenshot = useImageStore(useShallow(selectScreenshot))
  const {
    selectedAspectRatio,
    customDimensions,
    uploadedImageUrl,
    editorMode,
    mockups,
    resetCanvasSettings,
    showTemplates,
    setShowTemplates,
    showTimeline,
    isPreviewing,
    showRulers,
    showGrid,
    rulerInterval,
    toggleRulers,
    toggleGrid,
    setRulerInterval,
  } = useImageStore(
    useShallow((state) => ({
      selectedAspectRatio: state.selectedAspectRatio,
      customDimensions: state.customDimensions,
      uploadedImageUrl: state.uploadedImageUrl,
      editorMode: state.editorMode,
      mockups: state.mockups,
      resetCanvasSettings: state.resetCanvasSettings,
      showTemplates: state.showTemplates,
      setShowTemplates: state.setShowTemplates,
      showTimeline: state.showTimeline,
      isPreviewing: state.isPreviewing,
      showRulers: state.showRulers,
      showGrid: state.showGrid,
      rulerInterval: state.rulerInterval,
      toggleRulers: state.toggleRulers,
      toggleGrid: state.toggleGrid,
      setRulerInterval: state.setRulerInterval,
    }))
  )
  const activeMotionTab = useEditorPanels((state) =>
    isMobile ? state.mobileTab === 'motion' : state.inspectorTab === 'motion'
  )
  const preferAnimatedExport = showTimeline || isPreviewing || activeMotionTab
  const publishRef = React.useRef<PublishButtonHandle>(null)
  const pendingPublish = React.useRef<PostExport | null>(null)
  const [releaseExport, setReleaseExport] = React.useState<PostExport | null>(null)
  const [aspectRatioOpen, setAspectRatioOpen] = React.useState(false)
  const [exportOpen, setExportOpen] = React.useState(false)
  const [exportBusy, setExportBusy] = React.useState(false)
  const [batchOpen, setBatchOpen] = React.useState(false)
  const [batchMounted, setBatchMounted] = React.useState(false)
  React.useEffect(() => {
    if (batchOpen) setBatchMounted(true)
  }, [batchOpen])
  const libraryStyles = useLibraryStyleSources(batchOpen)
  const [resetOpen, setResetOpen] = React.useState(false)

  const currentAspectRatio = aspectRatios.find((ar) => ar.id === selectedAspectRatio)
  const hasImage =
    (!!screenshot.src && shouldRenderSourceImage(editorMode, mockups)) ||
    (editorMode === 'device' && hasVisibleMockups(mockups))

  const hasContent = useImageStore(hasEditorContent)
  const activeSafeZoneLabel = safeZone === 'none' ? null : SAFE_ZONES[safeZone].label
  const hasActiveGuides = showRulers || showGrid || showThirds || safeZone !== 'none'

  // Undo/redo state
  const [canUndo, setCanUndo] = React.useState(false)
  const [canRedo, setCanRedo] = React.useState(false)
  const showHistoryControls = hasImage || canUndo || canRedo

  React.useEffect(() => {
    const updateTemporalState = () => {
      const { pastStates, futureStates } = useImageStore.temporal.getState()
      setCanUndo(pastStates.length > 0)
      setCanRedo(futureStates.length > 0)
    }
    updateTemporalState()
    const unsubscribe = useImageStore.temporal.subscribe(updateTemporalState)
    return unsubscribe
  }, [])

  const handleUndo = React.useCallback(() => {
    const { undo, pastStates } = useImageStore.temporal.getState()
    if (pastStates.length > 0) undo()
  }, [])

  const handleRedo = React.useCallback(() => {
    const { redo, futureStates } = useImageStore.temporal.getState()
    if (futureStates.length > 0) redo()
  }, [])

  // Keep history shortcuts mounted even when undo/delete empties the canvas.
  React.useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (shouldIgnoreEditorShortcut(event) || event.altKey || !(event.metaKey || event.ctrlKey))
        return
      const key = event.key.toLowerCase()
      if (key !== 'z' && key !== 'y') return
      event.preventDefault()
      if (key === 'y' || event.shiftKey) handleRedo()
      else handleUndo()
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [handleUndo, handleRedo])

  const { copyImage, isCopying, copyProgress, renderExportBlob } = useExport(selectedAspectRatio)
  const [shareOpen, setShareOpen] = React.useState(false)

  return (
    <>
      <header
        data-testid="editor-header"
        className={cn(
          '@container/editor-header grid shrink-0 items-center gap-2 border-b border-foreground/[0.06] bg-background',
          isMobile
            ? 'grid-cols-[1fr_auto] px-2 py-2'
            : 'h-12 grid-cols-[minmax(0,1fr)_auto_auto] px-3'
        )}
      >
        {/* A container, so its labels give way to icons when the toolbar leaves little room. */}
        <div className="@container/editor-start flex min-w-0 items-center gap-1 overflow-hidden justify-self-stretch">
          {/* On desktop the logo lives in the sidebar rail and Templates lives in the left Design panel. */}
          {isMobile ? (
            <>
              <Link
                aria-label="Shots"
                className="grid size-8 shrink-0 place-items-center rounded-lg transition-opacity hover:opacity-80 [[data-platform-shell]_&]:hidden"
                href="/"
              >
                <Image
                  alt=""
                  className="size-6 rounded-md"
                  height={24}
                  src={publicImageUrl('/logo-mark.png')}
                  width={24}
                />
              </Link>
              <Button
                variant="custom"
                size={null}
                aria-expanded={showTemplates}
                aria-label="Templates"
                className={cn(
                  'inline-flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-[0.8125rem] font-medium',
                  'transition-colors duration-150',
                  showTemplates
                    ? 'bg-foreground/[0.08] text-foreground'
                    : 'text-muted-foreground hover:bg-foreground/[0.06] hover:text-foreground'
                )}
                id="editor-templates-trigger"
                onClick={() => setShowTemplates(!showTemplates)}
                type="button"
              >
                <MagicWand01Icon className="shrink-0" size={15} />
              </Button>
            </>
          ) : null}
          <ProjectMenu compact={isMobile} />
        </div>

        {/* Hidden file input stays mounted for adding/replacing slides from header or More menu. */}
        <Input
          ref={addSlideInputRef}
          accept="image/png,image/jpeg,image/webp"
          aria-label="Add slides"
          className="hidden"
          multiple
          onChange={async (e) => {
            const files = Array.from(e.target.files ?? [])
            e.target.value = ''
            try {
              const result = await importImages(files, true)
              for (const rejected of result.rejected) toast.error(rejected.reason)
            } catch (error) {
              toast.error(
                error instanceof Error ? error.message : 'The image could not be imported.'
              )
            }
          }}
          type="file"
        />

        {/* One floating toolbar: history, canvas size, and View aids. */}
        <div
          className={cn(
            'flex items-center justify-self-center rounded-xl border border-foreground/[0.06] bg-foreground/[0.03] p-0.5',
            isMobile && 'order-3 col-span-2'
          )}
        >
          {showHistoryControls ? (
            <>
              <ToolButton disabled={!canUndo} label="Undo (⌘Z)" onClick={handleUndo}>
                <ArrowTurnBackwardIcon size={15} />
              </ToolButton>
              <ToolButton disabled={!canRedo} label="Redo (⌘⇧Z)" onClick={handleRedo}>
                <ArrowTurnForwardIcon size={15} />
              </ToolButton>
              <ToolDivider />
            </>
          ) : null}

          <Popover onOpenChange={setAspectRatioOpen} open={aspectRatioOpen}>
            <PopoverTrigger asChild>
              <Button
                variant="custom"
                size={null}
                className={cn(
                  'inline-flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg text-muted-foreground',
                  'transition-colors duration-150 hover:bg-foreground/[0.06] hover:text-foreground',
                  isMobile ? 'px-2' : 'px-2.5'
                )}
                type="button"
              >
                <AspectRatioIcon size={15} />
                <span className="font-mono text-xs leading-none tabular-nums">
                  {selectedAspectRatio === 'custom' && customDimensions
                    ? `${customDimensions.width} × ${customDimensions.height}`
                    : currentAspectRatio
                      ? `${currentAspectRatio.width}:${currentAspectRatio.height}`
                      : 'Auto'}
                </span>
              </Button>
            </PopoverTrigger>
            <PopoverContent
              align="center"
              className="w-[420px] max-w-[calc(100vw-2rem)] p-0"
              collisionPadding={16}
              sideOffset={10}
            >
              <AspectRatioPicker onSelect={() => setAspectRatioOpen(false)} />
            </PopoverContent>
          </Popover>

          {!isMobile ? (
            <>
              <ToolDivider />
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    ref={viewButton}
                    variant="custom"
                    size={null}
                    data-testid="editor-view-menu"
                    className={cn(
                      'inline-flex h-8 shrink-0 cursor-pointer items-center gap-1 rounded-lg px-2.5 text-xs font-medium text-muted-foreground',
                      'transition-colors duration-150 hover:bg-foreground/[0.06] hover:text-foreground data-[state=open]:bg-foreground/[0.08] data-[state=open]:text-foreground',
                      hasActiveGuides && 'text-foreground'
                    )}
                    type="button"
                  >
                    <span>View</span>
                    <CaretDownIcon aria-hidden="true" size={12} />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="center" className="w-56" sideOffset={8}>
                  <DropdownMenuLabel className="text-xs">Canvas aids</DropdownMenuLabel>
                  <DropdownMenuCheckboxItem
                    checked={showRulers}
                    className="text-xs"
                    onCheckedChange={toggleRulers}
                    onSelect={(event) => event.preventDefault()}
                  >
                    Rulers
                  </DropdownMenuCheckboxItem>
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger className="text-xs">
                      Ruler interval · {rulerInterval}px
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent className="w-32">
                      <DropdownMenuRadioGroup
                        onValueChange={(value) => setRulerInterval(Number(value))}
                        value={String(rulerInterval)}
                      >
                        {RULER_INTERVALS.map((interval) => (
                          <DropdownMenuRadioItem
                            key={interval}
                            className="font-mono text-xs tabular-nums"
                            onSelect={(event) => event.preventDefault()}
                            value={String(interval)}
                          >
                            {interval}px
                          </DropdownMenuRadioItem>
                        ))}
                      </DropdownMenuRadioGroup>
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                  <DropdownMenuCheckboxItem
                    checked={showGrid}
                    className="text-xs"
                    onCheckedChange={toggleGrid}
                    onSelect={(event) => event.preventDefault()}
                  >
                    Grid
                  </DropdownMenuCheckboxItem>
                  <DropdownMenuCheckboxItem
                    checked={snapping}
                    className="text-xs"
                    onCheckedChange={(next) => setGuides({ snapping: next })}
                    onSelect={(event) => event.preventDefault()}
                  >
                    Snap while dragging
                  </DropdownMenuCheckboxItem>
                  <DropdownMenuCheckboxItem
                    checked={showThirds}
                    className="text-xs"
                    onCheckedChange={(next) => setGuides({ showThirds: next })}
                    onSelect={(event) => event.preventDefault()}
                  >
                    Rule of thirds
                  </DropdownMenuCheckboxItem>
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger className="text-xs">
                      {activeSafeZoneLabel ? `Safe zone · ${activeSafeZoneLabel}` : 'Safe zone'}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent className="w-48">
                      <DropdownMenuRadioGroup
                        onValueChange={(value) =>
                          setGuides({ safeZone: safeZoneSchema.parse(value) })
                        }
                        value={safeZone}
                      >
                        <DropdownMenuRadioItem
                          className="text-xs"
                          onSelect={(event) => event.preventDefault()}
                          value={safeZoneSchema.enum.none}
                        >
                          None
                        </DropdownMenuRadioItem>
                        {(Object.keys(SAFE_ZONES) as Exclude<SafeZone, 'none'>[]).map((zone) => (
                          <DropdownMenuRadioItem
                            key={zone}
                            className="text-xs"
                            onSelect={(event) => event.preventDefault()}
                            value={zone}
                          >
                            {SAFE_ZONES[zone].label}
                          </DropdownMenuRadioItem>
                        ))}
                      </DropdownMenuRadioGroup>
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                  <DropdownMenuCheckboxItem
                    checked={guidesInExport}
                    className="text-xs"
                    onCheckedChange={(next) => setGuides({ guidesInExport: next })}
                    onSelect={(event) => event.preventDefault()}
                  >
                    Include guides in exports
                  </DropdownMenuCheckboxItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem className="text-xs" onSelect={() => setShortcutsOpen(true)}>
                    <KeyboardIcon size={15} />
                    Keyboard shortcuts
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </>
          ) : null}

          {hasContent && !hasImage ? (
            <div className="inline-flex shrink-0 items-center">
              {!isMobile ? <ToolDivider /> : null}
              <Button
                variant="custom"
                size={null}
                type="button"
                onClick={() => addSlideInputRef.current?.click()}
                className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-xs font-medium leading-none text-foreground transition-colors hover:bg-foreground/[0.06]"
              >
                <Add01Icon size={14} />
                <span>Upload image…</span>
              </Button>
            </div>
          ) : null}
        </div>

        <div className="flex items-center gap-1 justify-self-end">
          {hasContent ? (
            <>
              <ShareButton
                compact={isMobile}
                disabled={false}
                onOpenChange={setShareOpen}
                open={shareOpen}
                render={renderExportBlob}
              />

              <PublishButton compact={isMobile} disabled={false} ref={publishRef} />
            </>
          ) : null}

          {/* The AI copilot, which fork code renders here without this file knowing it. */}
          <span className="contents" id="editor-header-slot" />

          {hasContent ? (
            <Popover onOpenChange={exportBusy ? undefined : setExportOpen} open={exportOpen}>
              <PopoverTrigger asChild>
                <Button
                  variant="custom"
                  size={null}
                  aria-label="Export"
                  className={cn(
                    'inline-flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg bg-foreground text-[0.8125rem] font-medium text-background',
                    'shadow-sm transition-[opacity,transform] duration-150 hover:opacity-90 active:scale-[0.98]',
                    'disabled:pointer-events-none disabled:bg-foreground/[0.07] disabled:text-muted-foreground disabled:opacity-100 disabled:shadow-none',
                    isMobile ? 'px-2' : 'px-3'
                  )}
                  type="button"
                >
                  <Download04Icon size={15} />
                  {!isMobile ? (
                    <span>
                      Export
                      {exportSettings.transparent &&
                      formatHasControl(exportSettings.format, 'transparency')
                        ? ' · Transparent'
                        : ''}
                    </span>
                  ) : null}
                </Button>
              </PopoverTrigger>
              <PopoverContent
                align="end"
                className="w-[340px] p-0"
                collisionPadding={16}
                onCloseAutoFocus={(event) => {
                  // Let Export finish closing before Publish takes focus.
                  const output = pendingPublish.current
                  if (!output) return
                  event.preventDefault()
                  pendingPublish.current = null
                  const origin = readEditorReturn(window.location.search)
                  if (output.kind === 'image' && origin.releaseId && !origin.draftId) {
                    setReleaseExport(output)
                  } else {
                    publishRef.current?.open(output.kind)
                  }
                }}
                onPointerDownOutside={exportBusy ? (e) => e.preventDefault() : undefined}
                sideOffset={10}
              >
                <ExportPanel
                  onBusyChange={setExportBusy}
                  onExported={() => setExportOpen(false)}
                  onOpenBatch={() => {
                    setExportOpen(false)
                    setBatchOpen(true)
                  }}
                  onUseInPost={(output) => {
                    pendingPublish.current = output
                    setExportOpen(false)
                  }}
                  preferAnimated={preferAnimatedExport}
                />
              </PopoverContent>
            </Popover>
          ) : null}

          <DropdownMenu>
            <Tooltip>
              <TooltipTrigger asChild>
                <DropdownMenuTrigger asChild>
                  <Button
                    variant="custom"
                    size={null}
                    ref={moreButton}
                    aria-label="More"
                    className="grid size-8 shrink-0 cursor-pointer place-items-center rounded-lg text-muted-foreground transition-colors hover:bg-foreground/[0.06] hover:text-foreground data-[state=open]:bg-foreground/[0.08] data-[state=open]:text-foreground"
                    type="button"
                  >
                    <MoreHorizontalIcon size={16} />
                  </Button>
                </DropdownMenuTrigger>
              </TooltipTrigger>
              <TooltipContent side="bottom">More</TooltipContent>
            </Tooltip>
            <DropdownMenuContent align="end" className="w-56" sideOffset={8}>
              {isMobile ? (
                <DropdownMenuItem onSelect={() => setShortcutsOpen(true)}>
                  <KeyboardIcon size={15} />
                  Keyboard shortcuts
                </DropdownMenuItem>
              ) : null}
              {hasContent ? (
                <DropdownMenuItem
                  disabled={exportBusy || isCopying}
                  onSelect={() => copyImage()}
                >
                  <Copy01Icon size={15} />
                  Copy image to clipboard
                </DropdownMenuItem>
              ) : null}
              {hasImage ? (
                <DropdownMenuItem onSelect={() => addSlideInputRef.current?.click()}>
                  <Add01Icon size={15} />
                  Add slide from image…
                </DropdownMenuItem>
              ) : null}
              {!hasContent ? (
                <DropdownMenuItem onSelect={() => addSlideInputRef.current?.click()}>
                  <Add01Icon size={15} />
                  Upload image…
                </DropdownMenuItem>
              ) : null}
              {hasContent || uploadedImageUrl ? (
                <>
                  <DropdownMenuSeparator />
                  {uploadedImageUrl ? (
                    <DropdownMenuItem onSelect={removeScreenshot} variant="destructive">
                      <Delete02Icon size={15} />
                      Remove screenshot
                    </DropdownMenuItem>
                  ) : null}
                  <DropdownMenuItem onSelect={() => setResetOpen(true)} variant="destructive">
                    <RefreshIcon size={15} />
                    Start over
                  </DropdownMenuItem>
                </>
              ) : null}
            </DropdownMenuContent>
          </DropdownMenu>

          {!isMobile ? <FeedbackWidget /> : null}
          <span className="[[data-platform-shell]_&]:hidden">
            <AccountMenu />
          </span>
        </div>
      </header>
      {releaseExport ? (
        <PrepareScreenshotPost
          createExport={releaseExport.createExport}
          mediaType={releaseExport.mediaType}
          onOpenChange={(open) => {
            if (!open) setReleaseExport(null)
          }}
          open
        />
      ) : null}

      <AlertDialog onOpenChange={setResetOpen} open={resetOpen}>
        <AlertDialogContent className="sm:max-w-[420px]">
          <AlertDialogHeader>
            <div className="mx-auto flex size-10 items-center justify-center rounded-full bg-destructive/10 text-destructive sm:mx-0">
              <RefreshIcon aria-hidden="true" size={18} />
            </div>
            <AlertDialogTitle>Start over?</AlertDialogTitle>
            <AlertDialogDescription>
              This resets the design: background, frame, text, stickers, markup, devices, and
              animation. Your screenshots stay, and you can undo it with ⌘Z.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90 focus-visible:ring-destructive/30"
              onClick={resetCanvasSettings}
            >
              Start over
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <KeyboardShortcutsDialog
        open={shortcutsOpen}
        onOpenChange={setShortcutsOpen}
        returnFocusRef={isMobile ? moreButton : viewButton}
      />

      <CopyProgressDialog open={isCopying} progress={copyProgress} />

      {batchMounted ? (
        <BatchWorkspace onOpenChange={setBatchOpen} open={batchOpen} styleSources={libraryStyles} />
      ) : null}
    </>
  )
}
