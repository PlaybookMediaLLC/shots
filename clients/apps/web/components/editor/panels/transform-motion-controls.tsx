'use client';

import * as React from 'react';
import { ArrowsClockwiseIcon as RefreshIcon } from '@phosphor-icons/react/dist/ssr/ArrowsClockwise';
import { XIcon as Cancel01Icon } from '@phosphor-icons/react/dist/ssr/X';
import { SectionWrapper } from '../sections';
import { cn } from '@/lib/utils';
import { DocumentPreview } from '@/components/design/DocumentPreview';
import { useEditorDocument } from '@/lib/design/use-editor-document';
import { selectScreenshot, useImageStore } from '@/lib/store';
import { useShallow } from 'zustand/react/shallow';
import { Slider } from '@/components/ui/slider';
import { Button } from '@/components/ui/button';
import { getBackgroundCSS } from '@/lib/constants/backgrounds';
import { useDrag } from '@use-gesture/react';
import { aspectRatios } from '@/lib/constants/aspect-ratios';

function useCanvasAspectRatio(): string {
  const selectedAspectRatio = useImageStore((state) => state.selectedAspectRatio);
  const ar = aspectRatios.find((a) => a.id === selectedAspectRatio);
  if (!ar) return '4 / 3';
  return `${ar.width} / ${ar.height}`;
}

function TiltPreview() {
  const {
    uploadedImageUrl,
    perspective3D,
    setPerspective3D,
    backgroundConfig,
    backgroundBorderRadius,
    borderRadius,
    imageShadow,
    imageScale,
    canvasDimensions,
  } = useImageStore(
    useShallow((state) => ({
      uploadedImageUrl: state.uploadedImageUrl,
      perspective3D: state.perspective3D,
      setPerspective3D: state.setPerspective3D,
      backgroundConfig: state.backgroundConfig,
      backgroundBorderRadius: state.backgroundBorderRadius,
      borderRadius: state.borderRadius,
      imageShadow: state.imageShadow,
      imageScale: state.imageScale,
      canvasDimensions: state.canvasDimensions,
    }))
  );
  const composition = useImageStore((state) => state.editorMode === 'device' && state.mockups.length > 0);
  const previewDocument = useEditorDocument(150);
  const screenshot = useImageStore(useShallow(selectScreenshot));
  const cssAspectRatio = useCanvasAspectRatio();

  const containerRef = React.useRef<HTMLDivElement>(null);
  const [dragging, setDragging] = React.useState(false);

  const previewImageUrl = uploadedImageUrl || screenshot?.src || null;

  // Store initial rotation at drag start
  const startRef = React.useRef({ rX: 0, rY: 0 });

  const bind = useDrag(
    ({ first, active, movement: [mx, my] }) => {
      if (!containerRef.current) return;
      const rect = containerRef.current.getBoundingClientRect();

      if (first) {
        startRef.current = {
          rX: perspective3D.rotateX,
          rY: perspective3D.rotateY,
        };
      }

      setDragging(active);

      const dxNorm = mx / rect.width;
      const dyNorm = my / rect.height;

      setPerspective3D({
        rotateY: Math.max(-45, Math.min(45, Math.round(startRef.current.rY + dxNorm * 90))),
        rotateX: Math.max(-45, Math.min(45, Math.round(startRef.current.rX - dyNorm * 90))),
      });
    },
    { pointer: { touch: true }, filterTaps: true }
  );

  const backgroundStyle = getBackgroundCSS(backgroundConfig, 384);

  const offsetXPct = canvasDimensions && canvasDimensions.canvasW > 0
    ? (screenshot.offsetX / canvasDimensions.canvasW) * 100
    : 0;
  const offsetYPct = canvasDimensions && canvasDimensions.canvasH > 0
    ? (screenshot.offsetY / canvasDimensions.canvasH) * 100
    : 0;

  const transformStyle: React.CSSProperties = {
    transform: `translate(${perspective3D.translateX + offsetXPct}%, ${perspective3D.translateY + offsetYPct}%) rotateX(${perspective3D.rotateX}deg) rotateY(${perspective3D.rotateY}deg) rotateZ(${perspective3D.rotateZ}deg) scale(${perspective3D.scale * (imageScale / 100)})`,
    transition: dragging ? 'none' : 'transform 150ms ease-out',
    transformOrigin: 'center center',
  };

  const handleX = 50 + (perspective3D.rotateY / 45) * 50;
  const handleY = 50 - (perspective3D.rotateX / 45) * 50;

  const previewBorderRadius = Math.round(backgroundBorderRadius * 0.15);
  const previewImageRadius = Math.round(Math.min(borderRadius, 20) * 0.3);

  return (
    <div
      ref={containerRef}
      {...bind()}
      aria-label="Drag to tilt in 3D"
      className={cn(
        'relative w-full rounded-xl overflow-hidden border border-border/20 touch-none select-none',
        dragging ? 'cursor-grabbing' : 'cursor-grab'
      )}
      style={{ aspectRatio: cssAspectRatio }}
    >
      <div
        className="absolute inset-0"
        style={{
          ...backgroundStyle,
          borderRadius: `${previewBorderRadius}px`,
        }}
      />

      {composition ? (
        <div className="pointer-events-none absolute inset-0">
          <DocumentPreview alt="Composition transform preview" document={previewDocument} />
        </div>
      ) : null}

      <div
        className="absolute inset-0 flex items-center justify-center pointer-events-none"
        style={{ perspective: `${perspective3D.perspective}px` }}
      >
        {!composition && previewImageUrl ? (
          <div className="w-[85%] h-[85%]" style={transformStyle}>
            <img
              src={previewImageUrl}
              alt="Preview"
              className="w-full h-full object-contain"
              draggable={false}
              style={{
                borderRadius: `${previewImageRadius}px`,
                filter: imageShadow.enabled
                  ? `drop-shadow(${imageShadow.offsetX * 0.15}px ${imageShadow.offsetY * 0.15}px ${(imageShadow.blur + imageShadow.spread) * 0.15}px ${imageShadow.color})`
                  : undefined,
              }}
            />
          </div>
        ) : composition ? null : (
          <div
            className="w-[85%] h-[85%] bg-muted-foreground/20 rounded-md border border-border/20"
            style={transformStyle}
          />
        )}
      </div>

      <div
        className={cn(
          'absolute w-7 h-7 -translate-x-1/2 -translate-y-1/2 rounded-full pointer-events-none',
          'bg-foreground/70 backdrop-blur-sm border-2 border-background/50',
          'transition-all duration-150',
          dragging && 'scale-110'
        )}
        style={{
          left: `${Math.max(8, Math.min(92, handleX))}%`,
          top: `${Math.max(8, Math.min(92, handleY))}%`,
        }}
      >
        <div className="absolute inset-1 rounded-full border border-background/30" />
      </div>

      <div className="absolute inset-0 rounded-xl border border-foreground/5 pointer-events-none" />
    </div>
  );
}

/** Part of the inspector's 3D tab: fine-tune perspective depth and tilt angles. */
export function PerspectiveSliders() {
  const { perspective3D, setPerspective3D } = useImageStore(
    useShallow((state) => ({
      perspective3D: state.perspective3D,
      setPerspective3D: state.setPerspective3D,
    }))
  );

  return (
    <SectionWrapper title="Fine Tune" defaultOpen={false}>
      <div className="space-y-2">
        <Slider
          value={[perspective3D.perspective]}
          onValueChange={(value) => setPerspective3D({ perspective: value[0] })}
          min={500}
          max={3000}
          step={50}
          label="Depth"
          valueDisplay={`${perspective3D.perspective}px`}
        />
        <Slider
          value={[perspective3D.rotateX]}
          onValueChange={(value) => setPerspective3D({ rotateX: value[0] })}
          min={-60}
          max={60}
          step={1}
          label="Rotate X"
          valueDisplay={`${perspective3D.rotateX}°`}
        />
        <Slider
          value={[perspective3D.rotateY]}
          onValueChange={(value) => setPerspective3D({ rotateY: value[0] })}
          min={-60}
          max={60}
          step={1}
          label="Rotate Y"
          valueDisplay={`${perspective3D.rotateY}°`}
        />
        <Slider
          value={[perspective3D.rotateZ]}
          onValueChange={(value) => setPerspective3D({ rotateZ: value[0] })}
          min={-45}
          max={45}
          step={1}
          label="Rotate Z"
          valueDisplay={`${perspective3D.rotateZ}°`}
        />
      </div>
    </SectionWrapper>
  );
}

/** Part of the inspector's 3D tab: interactive tilt pad and Z rotation. */
export function TransformControls() {
  const perspective3D = useImageStore((s) => s.perspective3D);
  const setPerspective3D = useImageStore((s) => s.setPerspective3D);
  const isTilted =
    perspective3D.rotateX !== 0 ||
    perspective3D.rotateY !== 0 ||
    perspective3D.rotateZ !== 0 ||
    perspective3D.translateX !== 0 ||
    perspective3D.translateY !== 0 ||
    perspective3D.scale !== 1 ||
    perspective3D.perspective !== 2400;

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between px-0.5">
        <span className="text-xs font-medium text-muted-foreground">3D Tilt</span>
        {isTilted ? (
          <Button
            variant="custom"
            size={null}
            type="button"
            onClick={() =>
              setPerspective3D({
                perspective: 2400,
                rotateX: 0,
                rotateY: 0,
                rotateZ: 0,
                translateX: 0,
                translateY: 0,
                scale: 1,
              })
            }
            className="inline-flex h-6 items-center gap-1 rounded-md border border-foreground/10 px-2 text-[0.625rem] font-medium text-muted-foreground transition-colors hover:bg-foreground/[0.06] hover:text-foreground"
          >
            <RefreshIcon size={11} />
            Reset 3D
          </Button>
        ) : null}
      </div>

      <TiltPreview />

      <Slider
        value={[perspective3D.rotateZ]}
        onValueChange={(value) => setPerspective3D({ rotateZ: value[0] })}
        min={-45}
        max={45}
        step={1}
        label="Rotation"
        valueDisplay={`${perspective3D.rotateZ}°`}
      />
    </div>
  );
}

/**
 * Legacy animation clips compatibility section. Hidden when empty so the
 * Motion tab presents a single unified keyframe timeline workflow.
 */
export function AnimationControls() {
  const animationClips = useImageStore((state) => state.animationClips);
  const removeAnimationClip = useImageStore((state) => state.removeAnimationClip);

  if (animationClips.length === 0) {
    return null;
  }

  return (
    <SectionWrapper title="Legacy clips" defaultOpen>
      <div className="space-y-1.5">
        <p className="text-[0.6875rem] leading-snug text-muted-foreground">
          This design includes legacy animation clips. Use the timeline to edit or clear all motion.
        </p>
        {animationClips.map((clip) => (
          <div
            key={clip.id}
            className="flex items-center justify-between gap-2 rounded-md border border-foreground/10 bg-foreground/[0.04] px-2.5 py-1.5"
          >
            <span className="min-w-0 truncate text-xs font-medium text-foreground">
              {clip.name}
            </span>
            <Button
              variant="custom"
              size={null}
              type="button"
              aria-label={`Remove ${clip.name} clip`}
              onClick={() => removeAnimationClip(clip.id)}
              className="grid size-6 shrink-0 place-items-center rounded text-muted-foreground hover:bg-destructive/10 hover:text-destructive"
            >
              <Cancel01Icon size={12} />
            </Button>
          </div>
        ))}
      </div>
    </SectionWrapper>
  );
}
