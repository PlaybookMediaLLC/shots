import { setKeyframe } from './motion-commands'
import type { EasingName, LayerProperty, MotionTarget, TimelineMotion } from './motion-schema'

/** One-click motion preset that writes editable keyframes to standard `state.motion` tracks. */
export interface MotionPreset {
  description: string
  durationMs: number
  id: MotionPresetId
  label: string
  steps: readonly {
    easing: EasingName
    offsetMs: number
    property: LayerProperty
    value: number
  }[]
}

/** Built-in unified motion preset identifiers. */
export type MotionPresetId =
  | 'fade-in'
  | 'zoom-in'
  | 'slide-up'
  | 'pop-in'
  | 'gentle-pan'
  | 'subtle-tilt'

/** Curated one-click motion presets populating standard keyframe tracks. */
export const MOTION_PRESETS: readonly MotionPreset[] = [
  {
    description: 'Smoothly fades layer in from 0% to 100%',
    durationMs: 800,
    id: 'fade-in',
    label: 'Fade in',
    steps: [
      { easing: 'ease-out', offsetMs: 0, property: 'opacity', value: 0 },
      { easing: 'ease-out', offsetMs: 800, property: 'opacity', value: 1 },
    ],
  },
  {
    description: 'Subtle scale up with fade in',
    durationMs: 900,
    id: 'zoom-in',
    label: 'Zoom in',
    steps: [
      { easing: 'ease-out', offsetMs: 0, property: 'scale', value: 0.92 },
      { easing: 'ease-out-cubic', offsetMs: 900, property: 'scale', value: 1 },
      { easing: 'ease-out', offsetMs: 0, property: 'opacity', value: 0 },
      { easing: 'ease-out', offsetMs: 500, property: 'opacity', value: 1 },
    ],
  },
  {
    description: 'Glides upward into resting position',
    durationMs: 900,
    id: 'slide-up',
    label: 'Slide up',
    steps: [
      { easing: 'ease-out', offsetMs: 0, property: 'y', value: 0.08 },
      { easing: 'ease-out-cubic', offsetMs: 900, property: 'y', value: 0 },
      { easing: 'ease-out', offsetMs: 0, property: 'opacity', value: 0 },
      { easing: 'ease-out', offsetMs: 500, property: 'opacity', value: 1 },
    ],
  },
  {
    description: 'Crisp entrance with subtle overshoot',
    durationMs: 750,
    id: 'pop-in',
    label: 'Pop in',
    steps: [
      { easing: 'ease-out', offsetMs: 0, property: 'scale', value: 0.9 },
      { easing: 'ease-out', offsetMs: 500, property: 'scale', value: 1.03 },
      { easing: 'ease-in-out', offsetMs: 750, property: 'scale', value: 1 },
      { easing: 'ease-out', offsetMs: 0, property: 'opacity', value: 0 },
      { easing: 'ease-out', offsetMs: 350, property: 'opacity', value: 1 },
    ],
  },
  {
    description: 'Gentle horizontal camera drift',
    durationMs: 2000,
    id: 'gentle-pan',
    label: 'Gentle pan',
    steps: [
      { easing: 'ease-in-out', offsetMs: 0, property: 'x', value: -0.04 },
      { easing: 'ease-in-out', offsetMs: 2000, property: 'x', value: 0.04 },
    ],
  },
  {
    description: 'Subtle angle settle into place',
    durationMs: 1000,
    id: 'subtle-tilt',
    label: 'Subtle tilt',
    steps: [
      { easing: 'ease-out', offsetMs: 0, property: 'rotation', value: -4 },
      { easing: 'ease-out-cubic', offsetMs: 1000, property: 'rotation', value: 0 },
      { easing: 'ease-out', offsetMs: 0, property: 'scale', value: 0.96 },
      { easing: 'ease-out-cubic', offsetMs: 1000, property: 'scale', value: 1 },
    ],
  },
]

/** Apply a curated motion preset onto a layer's standard `state.motion` keyframe tracks. */
export function applyMotionPreset(
  motion: TimelineMotion,
  target: MotionTarget,
  presetId: MotionPresetId,
  startTimeMs = 0
): TimelineMotion {
  const preset = MOTION_PRESETS.find((item) => item.id === presetId)
  if (!preset) return motion
  const baseTime = Math.max(0, Math.round(startTimeMs))
  return preset.steps.reduce(
    (current, step) =>
      setKeyframe(current, {
        easing: step.easing,
        property: step.property,
        target,
        time: baseTime + step.offsetMs,
        value: step.value,
      }).motion,
    motion
  )
}
