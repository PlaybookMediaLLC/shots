'use client'

import { SparkleIcon as AiMagicIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { openAssistant, toggleAssistant, useAssistantStore } from '@/components/assistant/assistant-store'
import { useAiAvailable } from '@/components/assistant/useAiAvailable'
import { useEditorActive } from '@/components/platform-shell/EditorActiveContext'
import { ProjectLoader } from '@/components/projects/ProjectLoader'
import { Button } from '@/components/ui/button'
import { WorkspaceAssetLoader } from '@/components/workspace/WorkspaceAssetLoader'
import { WorkspaceDesignLoader } from '@/components/workspace/WorkspaceDesignLoader'
import { useImageStore } from '@/lib/store'
import { useEditorPanels } from '@/lib/store/editor-panels'
import { useScreenshotEditorAbility } from './useScreenshotEditorAbility'

/**
 * Registers the Screenshot Editor's unified AI ability and portals the header's
 * "AI" trigger into `#editor-header-slot` so clicking it toggles the exact same
 * Shots Assistant used across every page of the platform.
 */
function EditorAiBridge() {
  useScreenshotEditorAbility()
  const active = useEditorActive()
  const available = useAiAvailable()
  const isOpen = useAssistantStore((state) => state.open)
  const inspectorTab = useEditorPanels((state) => state.inspectorTab)
  const mobileTab = useEditorPanels((state) => state.mobileTab)
  // A layer the person picked; the main image alone is not a scope worth a button.
  const selected = useImageStore((state) =>
    Boolean(
      state.selectedTextId ||
        state.selectedOverlayId ||
        state.selectedAnnotationId ||
        state.selectedElementId ||
        state.selectedBlurId
    )
  )
  const [headerSlot, setHeaderSlot] = useState<Element | null>(null)
  const [inspectorSlot, setInspectorSlot] = useState<Element | null>(null)

  useEffect(() => {
    setHeaderSlot(document.getElementById('editor-header-slot'))
  }, [])

  useEffect(() => {
    if (!active || !available || !selected || isOpen) {
      setInspectorSlot(null)
      return
    }
    const existing = document.getElementById('editor-inspector-ai-slot')
    if (existing) {
      setInspectorSlot(existing)
      return
    }
    setInspectorSlot(null)
    // InspectorPanel mounts lazily on first content creation and cross-fades on tab switches.
    const observer = new MutationObserver(() => {
      const slot = document.getElementById('editor-inspector-ai-slot')
      if (slot) {
        setInspectorSlot(slot)
        observer.disconnect()
      }
    })
    observer.observe(document.body, { childList: true, subtree: true })
    return () => observer.disconnect()
  }, [active, available, selected, isOpen, inspectorTab, mobileTab])

  if (!active || !available || !headerSlot) return null

  const askAboutLayer =
    selected && !isOpen && inspectorSlot
      ? createPortal(
          <Button
            className="h-8 w-full justify-center gap-1.5 text-xs"
            data-export-exclude
            onClick={() => openAssistant()}
            size="sm"
            type="button"
            variant="outline"
          >
            <AiMagicIcon className="text-violet-500 dark:text-violet-400" size={14} />
            Ask AI about this layer
          </Button>,
          inspectorSlot
        )
      : null

  const trigger = createPortal(
    <Button
      aria-expanded={isOpen}
      aria-label="Open the AI copilot"
      className="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-lg px-2.5 text-[0.8125rem] font-medium text-muted-foreground transition-colors duration-150 hover:bg-foreground/[0.06] hover:text-foreground aria-expanded:bg-foreground/[0.08] aria-expanded:text-foreground"
      onClick={() => toggleAssistant()}
      size={null}
      type="button"
      variant="custom"
    >
      <AiMagicIcon className="text-violet-500 dark:text-violet-400" size={15} />
      AI
    </Button>,
    headerSlot
  )

  return (
    <>
      {trigger}
      {askAboutLayer}
    </>
  )
}

/**
 * Everything the platform adds to the upstream editor, behind one mount
 * point: workspace deep links (?asset=, ?design=, ?project=) and the unified AI
 * bridge. Keeping it to a single line in EditorLayout keeps upstream merges conflict-free.
 */
export function EditorPlatformLayer() {
  return (
    <>
      <WorkspaceAssetLoader />
      <WorkspaceDesignLoader />
      <ProjectLoader />
      <EditorAiBridge />
    </>
  )
}
