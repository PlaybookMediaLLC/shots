'use client'

import { useEffect, useRef } from 'react'
import { useSurfaceAbility } from '@/components/assistant/use-surface-ability'
import type { AiCoverSelection } from '@/components/video-studio/AiCoverStudio'
import {
  generateVideoCoversToolInputSchema,
  type ThumbnailAspect,
  type ThumbnailChannel,
} from '@/lib/ai/images/video-thumbnail-shared'
import type { VideoPlacementId } from '@/lib/video-studio/compatibility'

/**
 * Registers Video Studio with Shots' unified app-wide Assistant (`AssistantBar` /
 * `AssistantDock`) so users can ask naturally or click quick chips to generate
 * 3 Gemini video covers grounded in the live playhead frame.
 */
export function useVideoStudioAbility({
  aiCoversCount,
  captureReferenceFrame,
  defaultSubject,
  durationMs,
  hasCapturedCover,
  onSelectAiCover,
  primaryCoverChannel,
  selectedPlacements,
  sourceAssetId,
  sourceDimensions,
  sourceFileName,
}: {
  aiCoversCount: number
  captureReferenceFrame: () => string | null
  defaultSubject: string
  durationMs: number
  hasCapturedCover: boolean
  onSelectAiCover: (selection: AiCoverSelection) => void
  primaryCoverChannel: ThumbnailChannel
  selectedPlacements: readonly VideoPlacementId[]
  sourceAssetId?: string
  sourceDimensions: { height: number; width: number } | null
  sourceFileName: string | null
}) {
  const latest = useRef({
    aiCoversCount,
    captureReferenceFrame,
    defaultSubject,
    durationMs,
    hasCapturedCover,
    onSelectAiCover,
    primaryCoverChannel,
    selectedPlacements,
    sourceAssetId,
    sourceDimensions,
    sourceFileName,
  })
  useEffect(() => {
    latest.current = {
      aiCoversCount,
      captureReferenceFrame,
      defaultSubject,
      durationMs,
      hasCapturedCover,
      onSelectAiCover,
      primaryCoverChannel,
      selectedPlacements,
      sourceAssetId,
      sourceDimensions,
      sourceFileName,
    }
  })

  const facts: string[] = [
    sourceFileName
      ? `Loaded video: ${sourceFileName}${sourceDimensions ? ` (${sourceDimensions.width}×${sourceDimensions.height})` : ''}${durationMs > 0 ? `, ${(durationMs / 1000).toFixed(1)}s` : ''}.`
      : 'No video loaded yet in Video Studio.',
    `Selected placements (${selectedPlacements.length}): ${selectedPlacements.join(', ') || 'none'}.`,
    aiCoversCount > 0
      ? `AI covers ready for ${aiCoversCount} aspect ratio${aiCoversCount === 1 ? '' : 's'}.`
      : hasCapturedCover
        ? 'A manual video frame cover is captured.'
        : 'No cover image is attached yet.',
  ]

  useSurfaceAbility({
    entity: {
      id: 'video-studio',
      name: sourceFileName ?? 'Video Studio',
      type: 'video',
    },
    executeClientTool: async (call, { push }) => {
      if (call.toolName === 'inspectVideoStudio') {
        const cur = latest.current
        return {
          type: 'text',
          value: JSON.stringify({
            aiCoversCount: cur.aiCoversCount,
            durationSec: cur.durationMs > 0 ? Number((cur.durationMs / 1000).toFixed(1)) : 0,
            hasCapturedCover: cur.hasCapturedCover,
            primaryCoverChannel: cur.primaryCoverChannel,
            selectedPlacements: cur.selectedPlacements,
            sourceAssetId: cur.sourceAssetId ?? null,
            sourceDimensions: cur.sourceDimensions,
            sourceFileName: cur.sourceFileName,
          }),
        }
      }
      if (call.toolName !== 'generateVideoCovers') {
        return { type: 'error-text', value: `Unknown tool ${call.toolName}.` }
      }
      const parsed = generateVideoCoversToolInputSchema.safeParse(call.input)
      if (!parsed.success) {
        return { type: 'error-text', value: 'Invalid video cover parameters.' }
      }
      const cur = latest.current
      const channel = parsed.data.channel ?? cur.primaryCoverChannel
      const aspect: ThumbnailAspect | undefined = parsed.data.aspect
      push({
        aspect,
        autoGenerate: parsed.data.autoGenerate,
        channel,
        headline: parsed.data.headline,
        headlinePosition: parsed.data.headlinePosition,
        kind: 'video-covers',
        onSelectCover: (selection) => latest.current.onSelectAiCover(selection),
        referenceFrameDataUri: cur.captureReferenceFrame(),
        sourceAssetId: cur.sourceAssetId ?? null,
        styleNotes: parsed.data.styleNotes,
        subject: parsed.data.subject || cur.defaultSubject,
      })
      return {
        type: 'text',
        value: JSON.stringify({
          channel,
          opened: true,
          subject: parsed.data.subject,
        }),
      }
    },
    facts,
    label: 'Video Studio',
    placeholder: 'Ask to generate 3 AI covers, review placements, or prep your video…',
    quickActions: [
      {
        description: '3 Gemini variants grounded in your video frame (~12 AI credits)',
        id: 'video-studio-ai-covers',
        label: 'Generate 3 AI covers',
        prompt: sourceFileName
          ? `Generate 3 AI video covers for "${defaultSubject || sourceFileName}" for ${primaryCoverChannel}.`
          : 'Generate 3 AI video covers for my video.',
      },
    ],
    suggestions: [
      'Generate 3 bold YouTube covers with a short launch headline',
      'Make 3 minimal vertical covers for Instagram Reels',
      'Which selected placements still need a cover image?',
    ],
    surface: 'video-studio',
    tools: ['inspectVideoStudio', 'generateVideoCovers'],
  })
}
