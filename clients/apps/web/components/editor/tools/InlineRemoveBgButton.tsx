'use client'

import * as React from 'react'
import { EraserIcon } from '@phosphor-icons/react/dist/ssr/Eraser'
import { SpinnerGapIcon } from '@phosphor-icons/react/dist/ssr/SpinnerGap'
import { XIcon } from '@phosphor-icons/react/dist/ssr/X'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import {
  BackgroundRemovalError,
  backgroundRemover,
  type RemovalProgress,
} from '@/lib/background-removal'
import { useImageStore } from '@/lib/store'
import { commitProcessedScreenshot, fetchScreenshotBlob } from './replace-main-screenshot'

/**
 * Inline on-device background removal trigger inside `/editor` (`AdjustSection`).
 * Reuses `lib/background-removal`'s worker engine so users cut out subjects in
 * one click without downloading and bouncing through `/create/tools/remove-background`.
 */
export function InlineRemoveBgButton() {
  const uploadedImageUrl = useImageStore((state) => state.uploadedImageUrl)
  const [progress, setProgress] = React.useState<RemovalProgress | null>(null)
  const abortRef = React.useRef<AbortController | null>(null)

  React.useEffect(() => {
    return () => {
      abortRef.current?.abort()
      abortRef.current = null
    }
  }, [])

  const running = progress !== null

  const handleRemoveBackground = async () => {
    if (!uploadedImageUrl || running) return
    if (!backgroundRemover.isSupported()) {
      toast.error('Your browser does not support on-device background removal.')
      return
    }

    abortRef.current?.abort()
    const controller = new AbortController()
    abortRef.current = controller
    setProgress({ label: 'Preparing…', step: 'decoding', value: 0 })

    try {
      const blob = await fetchScreenshotBlob(uploadedImageUrl)
      const result = await backgroundRemover.remove(blob, {
        edgeStyle: 'crisp',
        onProgress: (next) => {
          if (!controller.signal.aborted) setProgress(next)
        },
        signal: controller.signal,
      })
      if (controller.signal.aborted) return
      commitProcessedScreenshot(result.blob, 'cutout')
      toast.success('Background removed', {
        description: 'Transparent PNG applied · Press ⌘Z to undo.',
      })
    } catch (caught) {
      if (controller.signal.aborted) return
      const message =
        caught instanceof BackgroundRemovalError
          ? caught.message
          : caught instanceof Error
            ? caught.message
            : 'Could not remove the background from this screenshot.'
      toast.error(message)
    } finally {
      if (abortRef.current === controller) abortRef.current = null
      setProgress(null)
    }
  }

  const handleCancel = () => {
    abortRef.current?.abort()
    abortRef.current = null
    setProgress(null)
  }

  if (running) {
    const percent = Math.round(Math.max(0, Math.min(1, progress.value)) * 100)
    return (
      <div className="flex items-center gap-1" data-testid="inline-remove-bg-progress">
        <Button
          className="h-8 flex-1 justify-start gap-1.5 truncate px-2 text-xs"
          disabled
          size="sm"
          type="button"
          variant="outline"
        >
          <SpinnerGapIcon className="size-3.5 shrink-0 animate-spin" aria-hidden="true" />
          <span className="truncate">
            {progress.label} {percent > 0 ? `${percent}%` : ''}
          </span>
        </Button>
        <Button
          aria-label="Cancel background removal"
          className="size-8 shrink-0 px-0"
          onClick={handleCancel}
          size="sm"
          type="button"
          variant="ghost"
        >
          <XIcon size={14} aria-hidden="true" />
        </Button>
      </div>
    )
  }

  return (
    <Button
      className="h-8 gap-1.5 text-xs"
      data-testid="inline-remove-bg-trigger"
      disabled={!uploadedImageUrl}
      onClick={() => void handleRemoveBackground()}
      size="sm"
      type="button"
      variant="outline"
    >
      <EraserIcon size={14} aria-hidden="true" />
      Remove BG
    </Button>
  )
}
