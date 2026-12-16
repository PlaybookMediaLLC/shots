'use client'

import { useImageStore, withHistoryStep } from '@/lib/store'

/** Derives a PNG filename for an in-editor processed copy (e.g. `shot-cropped.png`). */
export function buildDerivedScreenshotName(
  currentName: string | null | undefined,
  suffix: 'cropped' | 'cutout'
): string {
  const raw = (currentName ?? 'screenshot').trim() || 'screenshot'
  const stem = raw.replace(/\.[^.]+$/, '')
  const cleaned = stem.endsWith(`-${suffix}`) ? stem : `${stem}-${suffix}`
  return `${cleaned}.png`
}

/** Reads the currently loaded screenshot URL into a Blob for local browser processing. */
export async function fetchScreenshotBlob(imageUrl: string): Promise<Blob> {
  const response = await fetch(imageUrl)
  if (!response.ok) {
    throw new Error('Could not read the current screenshot for editing.')
  }
  const blob = await response.blob()
  if (blob.size === 0) {
    throw new Error('The current screenshot is empty.')
  }
  return blob
}

/**
 * Replaces the active main screenshot (and its active slide + linked mockup
 * screens) in one undoable history step so `⌘Z` restores the original image.
 */
export function commitProcessedScreenshot(
  blob: Blob,
  suffix: 'cropped' | 'cutout'
): { name: string; url: string } {
  const url = URL.createObjectURL(blob)
  let nextName = buildDerivedScreenshotName(useImageStore.getState().imageName, suffix)

  withHistoryStep(() => {
    const state = useImageStore.getState()
    const previousUrl = state.uploadedImageUrl
    nextName = buildDerivedScreenshotName(state.imageName, suffix)

    const nextSlides = state.slides.map((slide) =>
      slide.id === state.activeSlideId || (!state.activeSlideId && slide.src === previousUrl)
        ? { ...slide, name: nextName, src: url }
        : slide
    )

    const nextMockups = state.mockups.map((mockup) =>
      !mockup.screen.isCustom || (previousUrl !== null && mockup.screen.src === previousUrl)
        ? {
            ...mockup,
            screen: {
              ...mockup.screen,
              name: nextName,
              src: url,
            },
          }
        : mockup
    )

    useImageStore.setState({
      imageName: nextName,
      mockups: nextMockups,
      slides: nextSlides,
      uploadedImageUrl: url,
    })
  })

  return { name: nextName, url }
}
