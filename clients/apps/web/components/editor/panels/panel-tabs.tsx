'use client'

import * as React from 'react'
import dynamic from 'next/dynamic'
import { PaletteIcon as ColorsIcon } from '@phosphor-icons/react/dist/ssr/Palette'
import { StackIcon as LayersLogoIcon } from '@phosphor-icons/react/dist/ssr/Stack'
import { PaletteIcon as PaintBoardIcon } from '@phosphor-icons/react/dist/ssr/Palette'
import { SelectionIcon as RotateSquareIcon } from '@phosphor-icons/react/dist/ssr/Selection'
import { SlidersHorizontalIcon as SlidersHorizontalIcon } from '@phosphor-icons/react/dist/ssr/SlidersHorizontal'
import { SquareIcon as SquareIcon } from '@phosphor-icons/react/dist/ssr/Square'
import { MagicWandIcon as MagicWand01Icon } from '@phosphor-icons/react/dist/ssr/MagicWand'
import { PlusIcon as Add01Icon } from '@phosphor-icons/react/dist/ssr/Plus'
import { FilmScriptIcon as VideoReplayIcon } from '@phosphor-icons/react/dist/ssr/FilmScript'
import { Button } from '@/components/ui/button'
import {
  type ComposeTab,
  type EditorPanelTab,
  type InspectorTab,
  useEditorPanels,
} from '@/lib/store/editor-panels'
import { hasEditorContent } from '@/lib/editor/canvas-content'
import { useImageStore } from '@/lib/store'
import {
  AnnotateSection,
  BackgroundEffectsSection,
  BackgroundSection,
  DepthSection,
  ElementsSection,
  ImageOverlaySection,
  QuickTemplatesSection,
  ScreenshotDesignSection,
  TextSection,
  TransformsGallery,
} from '../sections'
import { AiBackgroundSection } from '../ai/AiBackgroundSection'
import { BrandSection } from '../brand/BrandSection'
import { PresetLibrarySection } from '../presets/PresetLibrarySection'
import { RedactSection } from '../redaction/RedactSection'
import { TypographySection } from '../typography/TypographySection'
import { FrameSection } from './FrameSection'
import { SelectionInspector } from './SelectionInspector'
import { PerspectiveSliders, TransformControls } from './transform-motion-controls'

const AnimationControls = dynamic(
  () => import('./transform-motion-controls').then((module) => module.AnimationControls),
  { ssr: false }
)

const MotionPanel = dynamic(
  () => import('../motion/MotionPanel').then((module) => module.MotionPanel),
  { ssr: false }
)

/** One panel tab: its label, icon, a hint for the tooltip, and what it shows. */
export type PanelTabDefinition<Tab extends EditorPanelTab> = {
  content: () => React.ReactNode
  hint: string
  icon: React.ReactNode
  id: Tab
  label: string
}

function EmptyDesignStart() {
  const showTemplates = useImageStore((state) => state.showTemplates)
  const setShowTemplates = useImageStore((state) => state.setShowTemplates)
  const addTextOverlay = useImageStore((state) => state.addTextOverlay)
  const setSelectedTextId = useImageStore((state) => state.setSelectedTextId)

  const handleAddText = () => {
    setSelectedTextId(addTextOverlay())
    useEditorPanels.getState().showTab('edit')
  }

  return (
    <div className="space-y-3">
      <div className="space-y-2 rounded-lg border border-foreground/10 bg-foreground/[0.02] p-3">
        <p className="text-xs font-medium text-foreground">Start a design</p>
        <p className="text-xs leading-relaxed text-muted-foreground">
          Drop or paste a screenshot on the canvas, pick a template, or begin with text.
        </p>
        <div className="grid grid-cols-2 gap-1.5 pt-1">
          <Button
            variant="outline"
            size="sm"
            type="button"
            id="editor-templates-trigger"
            aria-expanded={showTemplates}
            aria-label="Templates"
            onClick={() => setShowTemplates(!showTemplates)}
            className="h-8 gap-1.5 text-xs"
          >
            <MagicWand01Icon size={14} />
            <span>Templates</span>
          </Button>
          <Button
            variant="outline"
            size="sm"
            type="button"
            aria-label="Add Text"
            onClick={handleAddText}
            className="h-8 gap-1.5 text-xs"
          >
            <Add01Icon size={14} />
            <span>Add Text</span>
          </Button>
        </div>
      </div>
      <QuickTemplatesSection defaultOpen={false} showTemplatesAction={false} />
    </div>
  )
}

function DesignTabContent() {
  const hasContent = useImageStore(hasEditorContent)
  const [presetsOpen, setPresetsOpen] = React.useState(false)
  if (!hasContent) {
    return <EmptyDesignStart />
  }
  return (
    <div className="space-y-1">
      <QuickTemplatesSection defaultOpen showTemplatesAction />
      <BrandSection defaultOpen />
      <TextSection />
      <PresetLibrarySection onOpenChange={setPresetsOpen} open={presetsOpen} />
      <ElementsSection />
      <ImageOverlaySection />
      <AnnotateSection />
      <ScreenshotDesignSection />
      <TypographySection />
      <RedactSection />
    </div>
  )
}

/** Left panel: build the composition. */
export const COMPOSE_TABS: readonly PanelTabDefinition<ComposeTab>[] = [
  {
    content: () => <DesignTabContent />,
    hint: 'Templates, brand, presets, text, elements, stickers, markup, and redaction',
    icon: <PaintBoardIcon size={14} />,
    id: 'design',
    label: 'Design',
  },
  {
    content: () => <FrameSection />,
    hint: 'What holds the screenshot: a style, a browser, or a device',
    icon: <SquareIcon size={14} />,
    id: 'frame',
    label: 'Frame',
  },
  {
    content: () => (
      <div className="space-y-1">
        <BackgroundSection />
        <AiBackgroundSection />
        <BackgroundEffectsSection />
      </div>
    ),
    hint: 'Backgrounds, blur, grain, and patterns',
    icon: <ColorsIcon size={14} />,
    id: 'background',
    label: 'BG',
  },
  {
    content: () => <DepthSection />,
    hint: 'Every layer, its order and visibility',
    icon: <LayersLogoIcon size={14} />,
    id: 'layers',
    label: 'Layers',
  },
]

/** Right panel: inspect what is selected. */
export const INSPECTOR_TABS: readonly PanelTabDefinition<InspectorTab>[] = [
  {
    content: () => <SelectionInspector />,
    hint: 'Properties of the selection, or of the screenshot and canvas',
    icon: <SlidersHorizontalIcon size={14} />,
    id: 'edit',
    label: 'Edit',
  },
  {
    content: () => (
      <div className="space-y-1">
        <TransformControls />
        <div className="flex items-center gap-2 px-2 py-3">
          <span className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
            Layout Presets
          </span>
        </div>
        <TransformsGallery />
        <PerspectiveSliders />
      </div>
    ),
    hint: '3D perspective and layout presets',
    icon: <RotateSquareIcon size={14} />,
    id: 'transforms',
    label: '3D',
  },
  {
    content: () => (
      <div className="space-y-1">
        <MotionPanel />
        <AnimationControls />
      </div>
    ),
    hint: 'Keyframes, reveals, scroll-through, audio, captions, and animation presets',
    icon: <VideoReplayIcon size={14} />,
    id: 'motion',
    label: 'Motion',
  },
]

/**
 * A panel's content with the editor's short cross-fade between tabs, so a
 * tab switch reads as a change of context rather than a jump.
 */
export function PanelTabContent<Tab extends EditorPanelTab>({
  active,
  tabs,
}: {
  active: Tab
  tabs: readonly PanelTabDefinition<Tab>[]
}) {
  const [shown, setShown] = React.useState(active)
  const [transitioning, setTransitioning] = React.useState(false)

  React.useEffect(() => {
    if (active === shown) return
    setTransitioning(true)
    const timeout = setTimeout(() => {
      setShown(active)
      setTransitioning(false)
    }, 150)
    return () => clearTimeout(timeout)
  }, [active, shown])

  const tab = tabs.find((candidate) => candidate.id === shown) ?? tabs[0]
  return (
    <div
      className="p-4 transition-[opacity,transform] duration-150 ease-out motion-reduce:transition-none"
      role="tabpanel"
      aria-label={tab.label}
      style={{
        opacity: transitioning ? 0 : 1,
        transform: transitioning ? 'translateY(4px)' : 'translateY(0)',
      }}
    >
      {tab.content()}
    </div>
  )
}
