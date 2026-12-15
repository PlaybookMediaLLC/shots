'use client'

import * as React from 'react'
import { CropIcon } from '@phosphor-icons/react/dist/ssr/Crop'
import { ArrowsClockwiseIcon as ResetIcon } from '@phosphor-icons/react/dist/ssr/ArrowsClockwise'
import { SpinnerGapIcon } from '@phosphor-icons/react/dist/ssr/SpinnerGap'
import { toast } from 'sonner'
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
import { SegmentedControl } from '@/components/ui/segmented-control'
import {
  applyCropAspectRatio,
  centeredCropForRatio,
  clampCropRect,
  processFile,
  readImageSize,
  type CropRect,
  type Dimensions,
} from '@/lib/image-tools'
import { useImageStore } from '@/lib/store'
import { cn } from '@/lib/utils'
import { commitProcessedScreenshot, fetchScreenshotBlob } from './replace-main-screenshot'

const RATIO_PRESETS: readonly { id: string; label: string; ratio: number | null }[] = [
  { id: 'free', label: 'Free', ratio: null },
  { id: '1:1', label: '1:1', ratio: 1 },
  { id: '16:9', label: '16:9', ratio: 16 / 9 },
  { id: '4:3', label: '4:3', ratio: 4 / 3 },
  { id: '3:2', label: '3:2', ratio: 3 / 2 },
  { id: '9:16', label: '9:16', ratio: 9 / 16 },
]

const MIN_CROP = 16

type Handle = 'nw' | 'n' | 'ne' | 'e' | 'se' | 's' | 'sw' | 'w'
type DragMode = Handle | 'move'

interface DragState {
  mode: DragMode
  pointerId: number
  startRect: CropRect
  startX: number
  startY: number
}

const HANDLE_POSITIONS: Record<Handle, string> = {
  nw: 'left-0 top-0 -translate-x-1/2 -translate-y-1/2 cursor-nwse-resize',
  n: 'left-1/2 top-0 -translate-x-1/2 -translate-y-1/2 cursor-ns-resize',
  ne: 'right-0 top-0 translate-x-1/2 -translate-y-1/2 cursor-nesw-resize',
  e: 'right-0 top-1/2 translate-x-1/2 -translate-y-1/2 cursor-ew-resize',
  se: 'right-0 bottom-0 translate-x-1/2 translate-y-1/2 cursor-nwse-resize',
  s: 'left-1/2 bottom-0 -translate-x-1/2 translate-y-1/2 cursor-ns-resize',
  sw: 'left-0 bottom-0 -translate-x-1/2 translate-y-1/2 cursor-nesw-resize',
  w: 'left-0 top-1/2 -translate-x-1/2 -translate-y-1/2 cursor-ew-resize',
}

function resizeCropRect(
  rect: CropRect,
  mode: Handle,
  dx: number,
  dy: number,
  source: Dimensions,
  ratio: number | null
): CropRect {
  let { x, y, width, height } = rect
  if (mode.includes('w')) {
    const nextX = Math.min(x + dx, x + width - MIN_CROP)
    width += x - nextX
    x = nextX
  }
  if (mode.includes('e')) width = Math.max(MIN_CROP, width + dx)
  if (mode.includes('n')) {
    const nextY = Math.min(y + dy, y + height - MIN_CROP)
    height += y - nextY
    y = nextY
  }
  if (mode.includes('s')) height = Math.max(MIN_CROP, height + dy)

  if (ratio) {
    if (mode === 'n' || mode === 's') width = height * ratio
    else height = width / ratio
    if (mode.includes('w')) x = rect.x + rect.width - width
    if (mode.includes('n')) y = rect.y + rect.height - height
  }

  return clampCropRect({ x, y, width, height }, source, ratio)
}

/**
 * Inline screenshot crop trigger + dialog inside `/editor` (`AdjustSection`),
 * reusing `@/lib/image-tools` geometry and pixel processing so users never
 * bounce out to `/create/tools/crop-image`.
 */
export function InlineCropDialog() {
  const uploadedImageUrl = useImageStore((state) => state.uploadedImageUrl)
  const [open, setOpen] = React.useState(false)
  const [loading, setLoading] = React.useState(false)
  const [applying, setApplying] = React.useState(false)
  const [sourceBlob, setSourceBlob] = React.useState<Blob | null>(null)
  const [source, setSource] = React.useState<Dimensions | null>(null)
  const [crop, setCrop] = React.useState<CropRect | null>(null)
  const [ratioId, setRatioId] = React.useState('free')
  const frameRef = React.useRef<HTMLDivElement>(null)
  const dragRef = React.useRef<DragState | null>(null)

  const activeRatio = RATIO_PRESETS.find((preset) => preset.id === ratioId)?.ratio ?? null

  React.useEffect(() => {
    if (!open || !uploadedImageUrl) return
    let cancelled = false
    setLoading(true)
    setRatioId('free')
    void (async () => {
      try {
        const blob = await fetchScreenshotBlob(uploadedImageUrl)
        const dims = await readImageSize(blob)
        if (cancelled) return
        setSourceBlob(blob)
        setSource(dims)
        setCrop({ x: 0, y: 0, width: dims.width, height: dims.height })
      } catch (caught) {
        if (cancelled) return
        toast.error(caught instanceof Error ? caught.message : 'Could not load screenshot to crop.')
        setOpen(false)
      } finally {
        if (!cancelled) setLoading(false)
      }
    })()
    return () => {
      cancelled = true
    }
  }, [open, uploadedImageUrl])

  const handleRatioChange = (nextId: string) => {
    setRatioId(nextId)
    if (!source || !crop) return
    const nextRatio = RATIO_PRESETS.find((preset) => preset.id === nextId)?.ratio ?? null
    if (nextRatio) {
      setCrop(applyCropAspectRatio(crop, source, nextRatio))
    }
  }

  const handleReset = () => {
    if (!source) return
    setCrop(
      activeRatio
        ? centeredCropForRatio(source, activeRatio)
        : { x: 0, y: 0, width: source.width, height: source.height }
    )
  }

  const startDrag = (mode: DragMode) => (event: React.PointerEvent) => {
    if (!crop) return
    event.preventDefault()
    event.stopPropagation()
    event.currentTarget.setPointerCapture(event.pointerId)
    dragRef.current = {
      mode,
      pointerId: event.pointerId,
      startRect: crop,
      startX: event.clientX,
      startY: event.clientY,
    }
  }

  const onPointerMove = (event: React.PointerEvent) => {
    const drag = dragRef.current
    const frame = frameRef.current
    if (!drag || drag.pointerId !== event.pointerId || !frame || !source) return
    const bounds = frame.getBoundingClientRect()
    if (bounds.width <= 0 || bounds.height <= 0) return

    const dx = ((event.clientX - drag.startX) / bounds.width) * source.width
    const dy = ((event.clientY - drag.startY) / bounds.height) * source.height

    if (drag.mode === 'move') {
      setCrop(
        clampCropRect(
          {
            ...drag.startRect,
            x: drag.startRect.x + dx,
            y: drag.startRect.y + dy,
          },
          source
        )
      )
      return
    }
    setCrop(resizeCropRect(drag.startRect, drag.mode, dx, dy, source, activeRatio))
  }

  const endDrag = (event: React.PointerEvent) => {
    if (dragRef.current?.pointerId === event.pointerId) {
      dragRef.current = null
    }
  }

  const updateDimension = (field: keyof CropRect, rawValue: string) => {
    if (!crop || !source) return
    const parsed = Number(rawValue)
    if (!Number.isFinite(parsed)) return
    const next = { ...crop, [field]: Math.round(parsed) }
    setCrop(clampCropRect(next, source, field === 'width' || field === 'height' ? activeRatio : null))
  }

  const handleApply = async () => {
    if (!sourceBlob || !crop || !source) return
    setApplying(true)
    try {
      const result = await processFile(sourceBlob, {
        crop,
        encode: { format: 'png', quality: 0.95 },
      })
      commitProcessedScreenshot(result.blob, 'cropped')
      toast.success('Screenshot cropped', {
        description: `${result.width} × ${result.height} px · Press ⌘Z to undo.`,
      })
      setOpen(false)
    } catch (caught) {
      toast.error(caught instanceof Error ? caught.message : 'Could not crop this screenshot.')
    } finally {
      setApplying(false)
    }
  }

  const boxStyle =
    source && crop
      ? {
          left: `${(crop.x / source.width) * 100}%`,
          top: `${(crop.y / source.height) * 100}%`,
          width: `${(crop.width / source.width) * 100}%`,
          height: `${(crop.height / source.height) * 100}%`,
        }
      : undefined

  return (
    <>
      <Button
        className="h-8 gap-1.5 text-xs"
        data-testid="inline-crop-trigger"
        disabled={!uploadedImageUrl}
        onClick={() => setOpen(true)}
        size="sm"
        type="button"
        variant="outline"
      >
        <CropIcon size={14} aria-hidden="true" />
        Crop
      </Button>

      <Dialog open={open} onOpenChange={(next) => !applying && setOpen(next)}>
        <DialogContent className="max-w-2xl" data-testid="inline-crop-dialog">
          <DialogHeader>
            <DialogTitle>Crop screenshot</DialogTitle>
            <DialogDescription>
              Drag the selection or pick a ratio preset. Applied at full resolution with undo support.
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <SegmentedControl
                onChange={handleRatioChange}
                options={RATIO_PRESETS.map(({ id, label }) => ({ id, label }))}
                size="sm"
                value={ratioId}
              />
              {crop ? (
                <span className="font-mono text-xs text-muted-foreground tabular-nums">
                  {crop.width} × {crop.height} px
                </span>
              ) : null}
            </div>

            <div className="flex min-h-[240px] items-center justify-center overflow-hidden rounded-lg border border-border bg-muted/40 p-3">
              {loading || !uploadedImageUrl || !source || !crop ? (
                <div className="flex items-center gap-2 text-xs text-muted-foreground">
                  <SpinnerGapIcon className="size-4 animate-spin" aria-hidden="true" />
                  Loading screenshot…
                </div>
              ) : (
                <div
                  className="relative inline-block max-h-[52dvh] max-w-full select-none overflow-hidden rounded"
                  onPointerCancel={endDrag}
                  onPointerMove={onPointerMove}
                  onPointerUp={endDrag}
                  ref={frameRef}
                >
                  <img
                    alt="Screenshot crop preview"
                    className="block max-h-[52dvh] max-w-full object-contain pointer-events-none"
                    draggable={false}
                    src={uploadedImageUrl}
                  />
                  <div
                    className="absolute cursor-move border-2 border-white shadow-[0_0_0_9999px_rgba(0,0,0,0.52)]"
                    onPointerDown={startDrag('move')}
                    role="presentation"
                    style={boxStyle}
                  >
                    <div className="pointer-events-none absolute inset-0 grid grid-cols-3 grid-rows-3">
                      {Array.from({ length: 9 }).map((_, index) => (
                        <span className="border border-white/25" key={index} />
                      ))}
                    </div>
                    {(Object.keys(HANDLE_POSITIONS) as Handle[]).map((handle) => (
                      <span
                        className={cn(
                          'absolute size-3 rounded-full border border-black/40 bg-white shadow-xs',
                          HANDLE_POSITIONS[handle]
                        )}
                        key={handle}
                        onPointerDown={startDrag(handle)}
                        role="presentation"
                      />
                    ))}
                  </div>
                </div>
              )}
            </div>

            {crop && source ? (
              <div className="grid grid-cols-4 gap-2">
                {(
                  [
                    ['x', 'X', source.width - MIN_CROP],
                    ['y', 'Y', source.height - MIN_CROP],
                    ['width', 'Width', source.width],
                    ['height', 'Height', source.height],
                  ] as const
                ).map(([field, label, max]) => (
                  <div className="grid gap-1" key={field}>
                    <Label className="text-[0.6875rem] text-muted-foreground" htmlFor={`inline-crop-${field}`}>
                      {label}
                    </Label>
                    <Input
                      className="h-8 font-mono text-xs tabular-nums"
                      id={`inline-crop-${field}`}
                      max={max}
                      min={field === 'x' || field === 'y' ? 0 : MIN_CROP}
                      onChange={(event) => updateDimension(field, event.target.value)}
                      type="number"
                      value={crop[field]}
                    />
                  </div>
                ))}
              </div>
            ) : null}
          </div>

          <DialogFooter className="flex items-center justify-between gap-2 sm:justify-between">
            <Button
              disabled={applying || loading || !source}
              onClick={handleReset}
              size="sm"
              type="button"
              variant="ghost"
            >
              <ResetIcon size={14} aria-hidden="true" />
              Reset
            </Button>
            <div className="flex items-center gap-2">
              <Button
                disabled={applying}
                onClick={() => setOpen(false)}
                size="sm"
                type="button"
                variant="outline"
              >
                Cancel
              </Button>
              <Button
                data-testid="inline-crop-apply"
                disabled={applying || loading || !crop}
                onClick={() => void handleApply()}
                size="sm"
                type="button"
              >
                {applying ? (
                  <>
                    <SpinnerGapIcon className="size-3.5 animate-spin" aria-hidden="true" />
                    Cropping…
                  </>
                ) : (
                  'Apply crop'
                )}
              </Button>
            </div>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
