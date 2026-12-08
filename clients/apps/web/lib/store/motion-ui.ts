'use client'

import { create } from 'zustand'
import type { KeyframeClipboard, KeyframeRef } from '@/lib/animation/motion-commands'

export type { KeyframeClipboard, KeyframeRef }

/**
 * Which keyframe the timeline and the Motion panel are editing. Session
 * state: never saved with a design and never undone.
 */
export interface MotionUIState {
  selectedKeyframe: KeyframeRef | null
  selectedKeyframes: KeyframeRef[]
  clipboardKeyframe: KeyframeClipboard | null
  selectKeyframe: (keyframe: KeyframeRef | null) => void
  toggleKeyframeSelection: (keyframe: KeyframeRef) => void
  setClipboardKeyframe: (keyframe: KeyframeClipboard | null) => void
}

const sameKeyframe = (a: KeyframeRef, b: KeyframeRef) =>
  a.keyframeId === b.keyframeId && a.trackId === b.trackId

/** The selected keyframe(s), shared by the timeline and the Motion panel. */
export const useMotionUI = create<MotionUIState>()((set) => ({
  clipboardKeyframe: null,
  selectedKeyframe: null,
  selectedKeyframes: [],
  selectKeyframe: (selectedKeyframe) =>
    set({
      selectedKeyframe,
      selectedKeyframes: selectedKeyframe ? [selectedKeyframe] : [],
    }),
  toggleKeyframeSelection: (keyframe) =>
    set((state) => {
      const exists = state.selectedKeyframes.some((item) => sameKeyframe(item, keyframe))
      const next = exists
        ? state.selectedKeyframes.filter((item) => !sameKeyframe(item, keyframe))
        : [...state.selectedKeyframes, keyframe]
      return {
        selectedKeyframe: next[next.length - 1] ?? null,
        selectedKeyframes: next,
      }
    }),
  setClipboardKeyframe: (clipboardKeyframe) => set({ clipboardKeyframe }),
}))
