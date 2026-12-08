import type { ImageState } from '@/lib/store'
import { hasMotionContent } from '@/lib/animation/motion-schema'
import { hasVisibleMockups, shouldRenderSourceImage } from '@/lib/device-mockups/layouts'

/**
 * Whether the design plays over time and so exports as video or GIF: slides,
 * a timeline, animation clips or motion. Export Video and Publish offer the
 * animated formats on the same rule.
 */
export function canExportMotion(
  state: Pick<ImageState, 'animationClips' | 'motion' | 'slides' | 'timeline'>
): boolean {
  return (
    state.slides.length > 0 ||
    state.timeline.tracks.length > 0 ||
    state.animationClips.length > 0 ||
    hasMotionContent(state.motion)
  )
}

/** Keep the stage and export controls available for every supported composition. */
export function hasCanvasContent(state: ImageState): boolean {
  return Boolean(
    (state.uploadedImageUrl && shouldRenderSourceImage(state.editorMode, state.mockups)) ||
    (state.editorMode === 'device' && hasVisibleMockups(state.mockups)) ||
    state.textOverlays.length ||
    state.imageOverlays.length ||
    state.elements.length ||
    state.annotations.length ||
    state.blurRegions.length
  )
}

/** True when the canvas has any layer, screenshot, device, or slideshow slide. */
export function hasEditorContent(state: ImageState): boolean {
  return hasCanvasContent(state) || state.slides.length > 0
}

export interface InspectorOverride {
  forHasContent: boolean
  open: boolean
}

/** Clear any stale inspector override once `hasContent` moves away from its captured state. */
export function reconcileInspectorOverride(
  hasContent: boolean,
  override: InspectorOverride | null
): InspectorOverride | null {
  return override && override.forHasContent === hasContent ? override : null
}

/**
 * Derive right-inspector visibility synchronously: hidden on an empty canvas,
 * open once content exists, honoring a user toggle only while `hasContent` stays
 * in the same state it was toggled for.
 */
export function resolveInspectorShown(
  hasContent: boolean,
  override: InspectorOverride | null
): boolean {
  const active = reconcileInspectorOverride(hasContent, override)
  return active ? active.open : hasContent
}

/** Compute the next override state when the user clicks the inspector toggle. */
export function nextInspectorOverride(
  hasContent: boolean,
  currentlyShown: boolean
): InspectorOverride | null {
  const next = !currentlyShown
  return next === hasContent ? null : { forHasContent: hasContent, open: next }
}
