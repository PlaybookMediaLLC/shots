'use client';

import * as React from 'react';
import { useImageStore } from '@/lib/store';
import { useShallow } from 'zustand/react/shallow';
import type { AnnotationToolType, BlurRegionStyle } from '@/lib/store';
import { SectionWrapper } from './SectionWrapper';
import { cn } from '@/lib/utils';
import { EyedropperIcon as ColorPickerIcon } from '@phosphor-icons/react/dist/ssr/Eyedropper'
import { TrashIcon as Delete02Icon } from '@phosphor-icons/react/dist/ssr/Trash';
import { Slider } from '@/components/ui/slider'
import { SegmentedControl } from '@/components/ui/segmented-control'
import { Label } from '@/components/ui/label'
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'

// ── Tool definitions ──────────────────────────────────────────────────────────

const TOOLS: { id: AnnotationToolType; label: string; svg: React.ReactNode }[] = [
  {
    id: 'arrow',
    label: 'Arrow',
    svg: (
      <svg width="20" height="20" viewBox="0 0 20 20" fill="none">
        <path d="M5 15L15 5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
        <path d="M15 5L10 5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
        <path d="M15 5L15 10" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    ),
  },
  {
    id: 'curved-arrow',
    label: 'Curve',
    svg: (
      <svg width="20" height="20" viewBox="0 0 20 20" fill="none">
        <path d="M5 14C5 14 6 6 11 6C14 6 15 8 15 8" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" fill="none" />
        <path d="M12.5 6.5L15.5 8L13 10" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" fill="none" />
      </svg>
    ),
  },
  {
    id: 'line',
    label: 'Line',
    svg: (
      <svg width="20" height="20" viewBox="0 0 20 20" fill="none">
        <path d="M5 15L15 5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
      </svg>
    ),
  },
  {
    id: 'rectangle',
    label: 'Rect',
    svg: (
      <svg width="20" height="20" viewBox="0 0 20 20" fill="none">
        <rect x="3.5" y="5" width="13" height="10" rx="1.5" stroke="currentColor" strokeWidth="1.5" />
      </svg>
    ),
  },
  {
    id: 'circle',
    label: 'Circle',
    svg: (
      <svg width="20" height="20" viewBox="0 0 20 20" fill="none">
        <circle cx="10" cy="10" r="6.5" stroke="currentColor" strokeWidth="1.5" />
      </svg>
    ),
  },
  {
    id: 'blur',
    label: 'Blur',
    svg: (
      <svg width="20" height="20" viewBox="0 0 20 20" fill="none">
        <rect x="3.5" y="5" width="13" height="10" rx="2" stroke="currentColor" strokeWidth="1.5" strokeDasharray="2.5 2" />
        <path d="M7.5 9h5M7 11h6" stroke="currentColor" strokeWidth="1" strokeLinecap="round" opacity="0.4" />
      </svg>
    ),
  },
];

export const BLUR_REGION_STYLES: readonly { id: BlurRegionStyle; label: string }[] = [
  { id: 'mosaic', label: 'Pixelate' },
  { id: 'blur', label: 'Blur' },
];

export const BLUR_REGION_STRENGTH = {
  max: 30,
  min: 2,
  step: 1,
} as const;

export const ANNOTATION_COLORS = [
  { value: '#ef4444', name: 'Red' },
  { value: '#f97316', name: 'Orange' },
  { value: '#eab308', name: 'Yellow' },
  { value: '#22c55e', name: 'Green' },
  { value: '#06b6d4', name: 'Cyan' },
  { value: '#3b82f6', name: 'Blue' },
  { value: '#8b5cf6', name: 'Purple' },
  { value: '#ec4899', name: 'Pink' },
  { value: '#f43f5e', name: 'Rose' },
  { value: '#171717', name: 'Black' },
  { value: '#6b7280', name: 'Gray' },
  { value: '#ffffff', name: 'White' },
];

// ── Component ─────────────────────────────────────────────────────────────────

export function AnnotateSection({ defaultOpen = false }: { defaultOpen?: boolean } = {}) {
  const {
    annotations,
    activeAnnotationTool,
    setActiveAnnotationTool,
    selectedAnnotationId,
    setSelectedAnnotationId,
    clearAnnotations,
    annotationDefaults,
    setAnnotationDefaults,
    updateAnnotation,
    blurRegions,
    updateBlurRegion,
    removeBlurRegion,
    clearBlurRegions,
  } = useImageStore(
    useShallow((state) => ({
      annotations: state.annotations,
      activeAnnotationTool: state.activeAnnotationTool,
      setActiveAnnotationTool: state.setActiveAnnotationTool,
      selectedAnnotationId: state.selectedAnnotationId,
      setSelectedAnnotationId: state.setSelectedAnnotationId,
      clearAnnotations: state.clearAnnotations,
      annotationDefaults: state.annotationDefaults,
      setAnnotationDefaults: state.setAnnotationDefaults,
      updateAnnotation: state.updateAnnotation,
      blurRegions: state.blurRegions,
      updateBlurRegion: state.updateBlurRegion,
      removeBlurRegion: state.removeBlurRegion,
      clearBlurRegions: state.clearBlurRegions,
    }))
  );

  const selectedAnnotation = selectedAnnotationId
    ? annotations.find((a) => a.id === selectedAnnotationId) ?? null
    : null;

  const currentColor = selectedAnnotation?.strokeColor ?? annotationDefaults.strokeColor;
  const currentWidth = selectedAnnotation?.strokeWidth ?? annotationDefaults.strokeWidth;

  const handleToolClick = (toolId: AnnotationToolType) => {
    setActiveAnnotationTool(activeAnnotationTool === toolId ? null : toolId);
    setSelectedAnnotationId(null);
  };

  const handleColorChange = (color: string) => {
    if (selectedAnnotation) {
      updateAnnotation(selectedAnnotation.id, { strokeColor: color });
    }
    setAnnotationDefaults({ strokeColor: color });
  };

  const handleWidthChange = (width: number) => {
    if (selectedAnnotation) {
      updateAnnotation(selectedAnnotation.id, { strokeWidth: width });
    }
    setAnnotationDefaults({ strokeWidth: width });
  };

  const totalItems = annotations.length + blurRegions.length;

  return (
    <SectionWrapper title="Draw & Markup" defaultOpen={defaultOpen}>
      <div className="space-y-3">

        <div className="grid grid-cols-3 gap-1.5 p-1">
          {TOOLS.map((tool) => {
            const isActive = activeAnnotationTool === tool.id;
            return (
              <Button variant="custom" size={null}
                key={tool.id}
                onClick={() => handleToolClick(tool.id)}
                title={`${tool.label}. Click, then draw on canvas`}
                className={cn(
                  'flex flex-col items-center justify-center gap-1 py-2.5 rounded-md text-[0.6875rem] font-medium transition-all duration-150 border',
                  isActive
                    ? 'bg-foreground/[0.1] text-foreground border-foreground/20'
                    : 'bg-foreground/[0.04] text-muted-foreground border-foreground/10 hover:bg-foreground/[0.06] hover:text-foreground'
                )}
              >
                {tool.svg}
                <span className="leading-none">{tool.label}</span>
              </Button>
            );
          })}
        </div>

        {activeAnnotationTool && (
          <div className="flex items-center gap-2.5 px-3 py-2.5 rounded-md bg-foreground/[0.04] border border-foreground/10">
            <span className="relative flex h-2 w-2 shrink-0">
              <span className="relative inline-flex h-2 w-2 rounded-full bg-foreground/70" />
            </span>
            <span className="text-xs text-muted-foreground">
              {activeAnnotationTool === 'blur'
                ? 'Draw a region on the canvas to blur'
                : `Click and drag on canvas to draw ${activeAnnotationTool}`}
            </span>
          </div>
        )}

        {selectedAnnotation && !activeAnnotationTool && (
          <div className="flex items-center gap-2 px-3 py-2 rounded-md bg-foreground/[0.04] border border-foreground/10">
            <div className="w-2.5 h-2.5 rounded-full bg-foreground/50 shrink-0" />
            <span className="text-xs text-muted-foreground">
              Editing <span className="font-medium capitalize text-foreground">{selectedAnnotation.type}</span>. Click canvas to deselect
            </span>
          </div>
        )}

        {activeAnnotationTool !== 'blur' && (
          <div className="space-y-3">
            <div className="space-y-2">
              <span className="text-xs font-medium text-muted-foreground">Color</span>
              <div className="flex items-center gap-1.5 flex-wrap">
                {ANNOTATION_COLORS.map(({ value, name }) => (
                  <Button variant="custom" size={null}
                    key={value}
                    onClick={() => handleColorChange(value)}
                    title={name}
                    className={cn(
                      'w-7 h-7 rounded-full transition-all duration-150 shrink-0',
                      currentColor === value
                        ? 'ring-1 ring-foreground/40 ring-offset-2 ring-offset-background scale-110'
                        : 'hover:scale-110'
                    )}
                    style={{
                      backgroundColor: value,
                      boxShadow: value === '#ffffff'
                        ? 'inset 0 0 0 1.5px color-mix(in srgb, var(--foreground) 20%, transparent)'
                        : '0 1px 2px rgba(0,0,0,0.15)',
                    }}
                  />
                ))}
                <div className="w-px h-5 bg-foreground/10 mx-0.5" />
                <Label
                  title="Pick any color"
                  className={cn(
                    'relative flex h-7 w-7 shrink-0 cursor-pointer items-center justify-center overflow-hidden rounded-full',
                    'border border-foreground/20 bg-foreground/[0.04] text-muted-foreground',
                    'transition-colors hover:bg-foreground/[0.08] hover:text-foreground'
                  )}
                >
                  <Input
                    type="color"
                    value={currentColor}
                    onChange={(e) => handleColorChange(e.target.value)}
                    aria-label="Pick any color"
                    className="absolute inset-0 z-20 cursor-pointer opacity-0"
                  />
                  <ColorPickerIcon
                    size={13}
                    className="pointer-events-none relative z-10 mb-0.5"
                  />
                  <span
                    aria-hidden
                    className="pointer-events-none absolute inset-x-0 bottom-0 z-10 h-1.5 border-t border-background/25"
                    style={{ backgroundColor: currentColor }}
                  />
                </Label>
              </div>
            </div>

            <div className="space-y-1.5">
              <span className="text-xs font-medium text-muted-foreground">Stroke</span>
              <Slider
                value={[currentWidth]}
                onValueChange={(v) => handleWidthChange(v[0])}
                min={1}
                max={24}
                step={1}
                valueDisplay={`${currentWidth}px`}
              />
            </div>
            {selectedAnnotation?.type === 'rectangle' && (
              <div className="space-y-1.5">
                <span className="text-xs font-medium text-muted-foreground">Corner radius</span>
                <Slider
                  value={[Math.round((selectedAnnotation.radius ?? 0) * 100)]}
                  onValueChange={(v) => updateAnnotation(selectedAnnotation.id, { radius: v[0] / 100 })}
                  min={0}
                  max={50}
                  step={1}
                  valueDisplay={`${Math.round((selectedAnnotation.radius ?? 0) * 100)}%`}
                />
              </div>
            )}
          </div>
        )}

        {blurRegions.length > 0 && (
          <div className="space-y-1.5">
            <span className="text-xs font-medium text-muted-foreground">Blur Regions</span>
            {blurRegions.map((region, index) => (
              <div
                key={region.id}
                className="space-y-2 py-1.5 px-2.5 rounded-md bg-foreground/[0.04] border border-foreground/10"
              >
                <div className="flex items-center gap-2">
                  <span className="text-[0.6875rem] text-muted-foreground shrink-0 w-8">#{index + 1}</span>
                  <SegmentedControl
                    size="sm"
                    ariaLabel={`Region ${index + 1} style`}
                    options={[...BLUR_REGION_STYLES]}
                    value={region.style ?? 'blur'}
                    onChange={(style) => updateBlurRegion(region.id, { style: style as BlurRegionStyle })}
                  />
                  <Button variant="custom" size={null}
                    onClick={() => removeBlurRegion(region.id)}
                    className="p-1 text-muted-foreground hover:text-destructive transition-colors shrink-0 rounded hover:bg-destructive/10"
                    title="Remove"
                  >
                    <Delete02Icon size={12} />
                  </Button>
                </div>
                <Slider
                  value={[region.blurAmount]}
                  onValueChange={(v) =>
                    updateBlurRegion(region.id, { blurAmount: v[0] })
                  }
                  min={BLUR_REGION_STRENGTH.min}
                  max={BLUR_REGION_STRENGTH.max}
                  step={BLUR_REGION_STRENGTH.step}
                  label="Strength"
                  valueDisplay={`${region.blurAmount}px`}
                />
              </div>
            ))}
          </div>
        )}

        {totalItems > 0 && (
          <div className="flex items-center justify-between pt-2 border-t border-foreground/10">
            <span className="text-xs text-muted-foreground tabular-nums">
              {annotations.length > 0 && `${annotations.length} shape${annotations.length !== 1 ? 's' : ''}`}
              {annotations.length > 0 && blurRegions.length > 0 && ', '}
              {blurRegions.length > 0 && `${blurRegions.length} blur region${blurRegions.length !== 1 ? 's' : ''}`}
            </span>
            <Button variant="custom" size={null}
              onClick={() => { clearAnnotations(); clearBlurRegions(); }}
              className="text-xs font-medium text-muted-foreground hover:text-destructive transition-colors px-2 py-1 rounded-md hover:bg-destructive/10"
            >
              Clear all
            </Button>
          </div>
        )}
      </div>
    </SectionWrapper>
  );
}

/**
 * Focused inspector for a selected markup annotation or active drawing tool in
 * Right > Edit, without duplicating the Left > Design tool picker or blur list.
 */
export function AnnotationProperties() {
  const {
    annotations,
    activeAnnotationTool,
    setActiveAnnotationTool,
    selectedAnnotationId,
    setSelectedAnnotationId,
    annotationDefaults,
    setAnnotationDefaults,
    updateAnnotation,
    removeAnnotation,
  } = useImageStore(
    useShallow((state) => ({
      annotations: state.annotations,
      activeAnnotationTool: state.activeAnnotationTool,
      setActiveAnnotationTool: state.setActiveAnnotationTool,
      selectedAnnotationId: state.selectedAnnotationId,
      setSelectedAnnotationId: state.setSelectedAnnotationId,
      annotationDefaults: state.annotationDefaults,
      setAnnotationDefaults: state.setAnnotationDefaults,
      updateAnnotation: state.updateAnnotation,
      removeAnnotation: state.removeAnnotation,
    }))
  );

  const selectedAnnotation = selectedAnnotationId
    ? annotations.find((item) => item.id === selectedAnnotationId) ?? null
    : null;
  const currentColor = selectedAnnotation?.strokeColor ?? annotationDefaults.strokeColor;
  const currentWidth = selectedAnnotation?.strokeWidth ?? annotationDefaults.strokeWidth;

  const handleColorChange = (color: string) => {
    if (selectedAnnotation) updateAnnotation(selectedAnnotation.id, { strokeColor: color });
    setAnnotationDefaults({ strokeColor: color });
  };

  const handleWidthChange = (width: number) => {
    if (selectedAnnotation) updateAnnotation(selectedAnnotation.id, { strokeWidth: width });
    setAnnotationDefaults({ strokeWidth: width });
  };

  return (
    <SectionWrapper title="Markup Style" defaultOpen>
      <div className="space-y-3">
        {activeAnnotationTool === 'blur' && !selectedAnnotation ? (
          <p className="text-xs leading-relaxed text-muted-foreground">
            Drag on the canvas to add a blur or pixelate region. Select any region to tune its
            style and strength here.
          </p>
        ) : (
          <>
            {activeAnnotationTool && !selectedAnnotation ? (
              <p className="text-xs text-muted-foreground">
                Drawing <span className="font-medium capitalize text-foreground">{activeAnnotationTool.replace('-', ' ')}</span>.
                Choose a tool from Design &gt; Draw &amp; Markup.
              </p>
            ) : null}
            <div className="space-y-2">
              <span className="text-xs font-medium text-muted-foreground">Color</span>
              <div className="flex items-center gap-1.5 flex-wrap">
                {ANNOTATION_COLORS.map(({ value, name }) => (
                  <Button
                    variant="custom"
                    size={null}
                    key={value}
                    type="button"
                    onClick={() => handleColorChange(value)}
                    title={name}
                    className={cn(
                      'w-7 h-7 rounded-full transition-all duration-150 shrink-0',
                      currentColor === value
                        ? 'ring-1 ring-foreground/40 ring-offset-2 ring-offset-background scale-110'
                        : 'hover:scale-110'
                    )}
                    style={{
                      backgroundColor: value,
                      boxShadow: value === '#ffffff'
                        ? 'inset 0 0 0 1.5px color-mix(in srgb, var(--foreground) 20%, transparent)'
                        : '0 1px 2px rgba(0,0,0,0.15)',
                    }}
                  />
                ))}
                <div className="w-px h-5 bg-foreground/10 mx-0.5" />
                <Label
                  title="Pick any color"
                  className={cn(
                    'relative flex h-7 w-7 shrink-0 cursor-pointer items-center justify-center overflow-hidden rounded-full',
                    'border border-foreground/20 bg-foreground/[0.04] text-muted-foreground',
                    'transition-colors hover:bg-foreground/[0.08] hover:text-foreground'
                  )}
                >
                  <Input
                    type="color"
                    value={currentColor}
                    onChange={(e) => handleColorChange(e.target.value)}
                    aria-label="Pick any color"
                    className="absolute inset-0 z-20 cursor-pointer opacity-0"
                  />
                  <ColorPickerIcon size={13} className="pointer-events-none relative z-10 mb-0.5" />
                  <span
                    aria-hidden
                    className="pointer-events-none absolute inset-x-0 bottom-0 z-10 h-1.5 border-t border-background/25"
                    style={{ backgroundColor: currentColor }}
                  />
                </Label>
              </div>
            </div>

            <Slider
              value={[currentWidth]}
              onValueChange={(v) => handleWidthChange(v[0])}
              min={1}
              max={24}
              step={1}
              label="Stroke"
              valueDisplay={`${currentWidth}px`}
            />

            {selectedAnnotation?.type === 'rectangle' ? (
              <Slider
                value={[Math.round((selectedAnnotation.radius ?? 0) * 100)]}
                onValueChange={(v) => updateAnnotation(selectedAnnotation.id, { radius: v[0] / 100 })}
                min={0}
                max={50}
                step={1}
                label="Corner radius"
                valueDisplay={`${Math.round((selectedAnnotation.radius ?? 0) * 100)}%`}
              />
            ) : null}
          </>
        )}

        {selectedAnnotation ? (
          <Button
            variant="custom"
            size={null}
            type="button"
            className="flex w-full items-center justify-center gap-1.5 rounded-md py-1.5 text-xs text-destructive hover:bg-destructive/10"
            onClick={() => {
              removeAnnotation(selectedAnnotation.id);
              setSelectedAnnotationId(null);
            }}
          >
            <Delete02Icon size={13} /> Remove markup
          </Button>
        ) : activeAnnotationTool ? (
          <Button
            variant="outline"
            size="sm"
            type="button"
            className="w-full h-8 text-xs"
            onClick={() => setActiveAnnotationTool(null)}
          >
            Done drawing
          </Button>
        ) : null}
      </div>
    </SectionWrapper>
  );
}
