'use client';

import * as React from 'react';
import { useImageStore, withHistoryStep } from '@/lib/store';
import { useShallow } from 'zustand/react/shallow';
import { useDropzone } from 'react-dropzone';
import { useResponsiveCanvasDimensions } from '@/hooks/useAspectRatioDimensions';
import { MAX_IMAGE_SIZE } from '@/lib/constants';
import {
  BACKGROUND_CATEGORY_LABELS,
  BACKGROUND_CATEGORY_ORDER,
  backgroundCategories,
  getBackgroundThumbnailUrl,
} from '@/lib/r2-backgrounds';
import { gradientColors, type GradientKey } from '@/lib/constants/gradient-colors';
import { meshGradients, magicGradients, type MeshGradientKey, type MagicGradientKey } from '@/lib/constants/mesh-gradients';
import { validateImageContents } from '@/lib/editor/import-images';
import { ColorPicker } from '@/components/ui/color-picker'
import { SectionWrapper } from './SectionWrapper';
import { XIcon as Cancel01Icon } from '@phosphor-icons/react/dist/ssr/X'
import { ImageIcon as Image01Icon } from '@phosphor-icons/react/dist/ssr/Image'
import { ShuffleIcon as ShuffleIcon } from '@phosphor-icons/react/dist/ssr/Shuffle';
import { cn } from '@/lib/utils';
import { CachedImage } from '@/components/ui/cached-image'
import { Label } from '@/components/ui/label'
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'

// Shadow overlay IDs
const OVERLAY_SHADOW_IDS = [
  '023', '001', '002', '007', '017', '019', '031', '037', '041', '050',
  '053', '057', '063', '064', '082', '083', '088', '097', '099'
];
const OVERLAY_SHADOW_URLS = OVERLAY_SHADOW_IDS.map((id) => `/overlay-shadow/${id}.webp`);

const normalizeHexColor = (value: string): string | null => {
  const trimmed = value.trim();
  const match = trimmed.match(/^#?([\da-f]{3}|[\da-f]{6})$/i);
  if (!match) return null;
  const digits = match[1];
  return `#${digits.length === 3
    ? digits.split('').map((character) => character.repeat(2)).join('')
    : digits}`.toUpperCase();
};

const rgbToHex = (red: string, green: string, blue: string): string =>
  `#${[red, green, blue]
    .map((channel) => Math.max(0, Math.min(255, Number(channel))).toString(16).padStart(2, '0'))
    .join('')}`.toUpperCase();

const parseLinearGradient = (gradient: string): { from: string; to: string; angle: number } | null => {
  if (!gradient.startsWith('linear-gradient(')) return null;

  const hexColors = gradient.match(/#[\da-f]{6}\b/gi)?.map((color) => color.toUpperCase()) ?? [];
  const rgbColors = Array.from(
    gradient.matchAll(/rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)/gi),
    (match) => rgbToHex(match[1], match[2], match[3]),
  );
  const colors = hexColors.length >= 2 ? hexColors : rgbColors;
  if (colors.length < 2) return null;

  const angle = Number(gradient.match(/linear-gradient\(\s*(-?[\d.]+)deg/i)?.[1] ?? 135);
  return { from: colors[0], to: colors[colors.length - 1], angle };
};

function HexColorField({
  label,
  value,
  onChange,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
}) {
  const inputRef = React.useRef<HTMLInputElement>(null);
  const [draft, setDraft] = React.useState<string | null>(null);
  const cancelRef = React.useRef(false);

  const commit = (raw: string) => {
    setDraft(null);
    if (cancelRef.current) {
      cancelRef.current = false;
      return;
    }
    const normalized = normalizeHexColor(raw);
    if (normalized && normalized !== value) onChange(normalized);
  };

  return (
    <Label className="block min-w-0 space-y-1.5 text-[0.625rem] text-muted-foreground">
      <span>{label}</span>
      <span className="flex h-8 items-center gap-1.5 rounded-md border border-foreground/10 bg-foreground/[0.035] px-1.5 focus-within:border-foreground/25 focus-within:ring-1 focus-within:ring-foreground/10">
        <Input
          aria-label={`${label} gradient color`}
          type="color"
          value={value}
          onInput={(event) => onChange(event.currentTarget.value.toUpperCase())}
          className="size-5 shrink-0 cursor-pointer rounded border-0 bg-transparent p-0"
        />
        <Input
          ref={inputRef}
          aria-label={`${label} gradient hex code`}
          value={draft ?? value}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={(event) => commit(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Enter') event.currentTarget.blur();
            if (event.key === 'Escape') {
              event.stopPropagation();
              cancelRef.current = true;
              event.currentTarget.blur();
            }
          }}
          spellCheck={false}
          className="min-w-[76px] flex-1 px-0 bg-transparent font-mono text-[0.625rem] uppercase text-foreground outline-none"
        />
      </span>
    </Label>
  );
}

export function BackgroundSection() {
  const {
    backgroundConfig,
    imageOverlays,
    setBackgroundConfig,
    addImageOverlay,
    removeImageOverlay,
  } = useImageStore(
    useShallow((state) => ({
      backgroundConfig: state.backgroundConfig,
      imageOverlays: state.imageOverlays,
      setBackgroundConfig: state.setBackgroundConfig,
      addImageOverlay: state.addImageOverlay,
      removeImageOverlay: state.removeImageOverlay,
    }))
  );

  const responsiveDimensions = useResponsiveCanvasDimensions();
  const [bgUploadError, setBgUploadError] = React.useState<string | null>(null);
  const [customColor, setCustomColor] = React.useState('#7dd4ad');
  const customGradient = React.useMemo(() => {
    const fallback = { from: '#090A0C', to: '#F43F5E', angle: 145 };
    if (backgroundConfig.type !== 'gradient') return fallback;
    const value = backgroundConfig.value;
    const gradient = typeof value === 'string' && value.startsWith('linear-gradient(')
      ? value
      : gradientColors[value as GradientKey];
    return gradient ? parseLinearGradient(gradient) ?? fallback : fallback;
  }, [backgroundConfig.type, backgroundConfig.value]);

  const updateCustomGradient = (updates: Partial<typeof customGradient>) => {
    const next = { ...customGradient, ...updates };
    setBackgroundConfig({ ...backgroundConfig, type: 'gradient', value: `linear-gradient(${next.angle}deg, ${next.from}, ${next.to})` });
  };

  // Track which custom bg option is active
  const customBgType = React.useMemo(() => {
    if (backgroundConfig.type === 'solid' && backgroundConfig.value === 'transparent') {
      return 'transparent';
    }
    if (backgroundConfig.type === 'solid' && backgroundConfig.value?.startsWith('#')) {
      return 'color';
    }
    if (backgroundConfig.type === 'solid' && backgroundConfig.value?.startsWith('rgba')) {
      return 'color';
    }
    if (backgroundConfig.type === 'image' && backgroundConfig.value?.startsWith('blob:')) {
      return 'image';
    }
    return null;
  }, [backgroundConfig]);

  const uploadSequence = React.useRef(0);
  const onBgDrop = React.useCallback(
    async (acceptedFiles: File[]) => {
      if (acceptedFiles.length > 0) {
        const file = acceptedFiles[0];
        const sequence = ++uploadSequence.current;
        const previous = useImageStore.getState().backgroundConfig;
        const validationError = await validateImageContents(file);
        if (sequence !== uploadSequence.current || previous !== useImageStore.getState().backgroundConfig) return;
        if (validationError) {
          setBgUploadError(validationError);
          return;
        }
        setBgUploadError(null);
        const blobUrl = URL.createObjectURL(file);
        setBackgroundConfig({ ...useImageStore.getState().backgroundConfig, type: 'image', value: blobUrl });
      }
    },
    [setBackgroundConfig]
  );

  const {
    getRootProps: getBgRootProps,
    getInputProps: getBgInputProps,
  } = useDropzone({
    onDrop: onBgDrop,
    accept: { 'image/png': ['.png'], 'image/jpeg': ['.jpg', '.jpeg'], 'image/webp': ['.webp'] },
    maxSize: MAX_IMAGE_SIZE,
    multiple: false,
  });

  // Overlay helpers
  const getFullCanvasOverlay = () => {
    const canvasWidth = responsiveDimensions.width || 1920;
    const canvasHeight = responsiveDimensions.height || 1080;
    return {
      x: canvasWidth / 2,
      y: canvasHeight / 2,
      size: Math.max(canvasWidth, canvasHeight),
    };
  };

  const handleAddShadow = (shadowUrl: string) => withHistoryStep(() => {
    // Remove any existing shadows first (only one shadow at a time)
    imageOverlays.forEach((overlay) => {
      if (typeof overlay.src === 'string' && overlay.src.includes('overlay-shadow')) {
        removeImageOverlay(overlay.id);
      }
    });

    // Add the new shadow
    const { x, y, size } = getFullCanvasOverlay();
    addImageOverlay({
      src: shadowUrl,
      position: { x, y },
      size,
      rotation: 0,
      opacity: 0.5,
      flipX: false,
      flipY: false,
      isVisible: true,
    });
  });

  const handleRemoveShadows = () => withHistoryStep(() => {
    imageOverlays.forEach((overlay) => {
      if (typeof overlay.src === 'string' && overlay.src.includes('overlay-shadow')) {
        removeImageOverlay(overlay.id);
      }
    });
  });

  // Get current active shadow
  const currentShadow = imageOverlays.find(
    (overlay) => typeof overlay.src === 'string' && overlay.src.includes('overlay-shadow')
  );

  const shuffleMagicGradient = () => {
    const keys = Object.keys(magicGradients) as MagicGradientKey[];
    const randomKey = keys[Math.floor(Math.random() * keys.length)];
    setBackgroundConfig({ ...backgroundConfig, type: 'gradient', value: `magic:${randomKey}` });
  };

  const availableCategories = BACKGROUND_CATEGORY_ORDER.filter(
    (cat) => backgroundCategories[cat]?.length > 0
  );

  return (
    <>
      <SectionWrapper title="Light & Shadow" defaultOpen={false}>
        <div className="space-y-3">
          <div className="grid grid-cols-3 gap-2 p-1">
            <Button variant="custom" size={null}
              onClick={handleRemoveShadows}
              className={cn(
                'aspect-[16/9] flex items-center justify-center text-xs font-medium rounded-md border transition-all',
                !currentShadow
                  ? 'border-foreground/30 text-foreground bg-foreground/[0.08]'
                  : 'border-dashed border-foreground/15 text-muted-foreground hover:border-foreground/25 hover:bg-foreground/[0.04]'
              )}
            >
              None
            </Button>
            {OVERLAY_SHADOW_URLS.slice(0, 11).map((shadowUrl, index) => (
              <Button variant="custom" size={null}
                key={index}
                onClick={() => handleAddShadow(shadowUrl)}
                className={cn(
                  'aspect-[16/9] rounded-md overflow-hidden border transition-all bg-card',
                  currentShadow?.src === shadowUrl
                    ? 'border-foreground/30 ring-1 ring-foreground/20'
                    : 'border-foreground/10 hover:border-foreground/20'
                )}
              >
                <img
                  src={shadowUrl}
                  crossOrigin="anonymous"
                  alt={`Shadow ${index + 1}`}
                  className="w-full h-full object-cover"
                  loading="lazy"
                />
              </Button>
            ))}
          </div>
        </div>
      </SectionWrapper>

      <SectionWrapper title="Custom Background" defaultOpen={true}>
        <div className="grid grid-cols-3 gap-2 p-1">
          <div
            {...getBgRootProps()}
            className={cn(
              'flex flex-col items-center justify-center gap-1.5 py-2.5 rounded-md border cursor-pointer transition-all',
              customBgType === 'image'
                ? 'border-foreground/30 bg-foreground/[0.08] ring-1 ring-foreground/15'
                : 'border-foreground/10 bg-foreground/[0.04] hover:bg-foreground/[0.06] hover:border-foreground/20'
            )}
          >
            <Input {...getBgInputProps()} />
            <div className={cn(
              "w-7 h-7 rounded-md flex items-center justify-center",
              customBgType === 'image' ? "bg-foreground/[0.1]" : "bg-foreground/[0.06]"
            )}>
              <Image01Icon size={14} className={customBgType === 'image' ? "text-foreground" : "text-muted-foreground"} />
            </div>
            <span className={cn("text-[0.625rem] font-medium", customBgType === 'image' ? "text-foreground" : "text-muted-foreground")}>Image</span>
          </div>

          <ColorPicker
            color={customColor}
            onChange={(newColor) => {
              setCustomColor(newColor);
              setBackgroundConfig({ ...backgroundConfig, type: 'solid', value: newColor });
            }}
            className={cn(
              'flex flex-col items-center justify-center gap-1.5 py-2.5 h-auto rounded-md',
              customBgType === 'color'
                ? 'border-foreground/30 bg-foreground/[0.08] ring-1 ring-foreground/15'
                : 'border-foreground/10 bg-foreground/[0.04] hover:bg-foreground/[0.06] hover:border-foreground/20'
            )}
          />

          <Button variant="custom" size={null}
            onClick={() => {
              setBackgroundConfig({ ...backgroundConfig, type: 'solid', value: 'transparent' });
            }}
            className={cn(
              'flex flex-col items-center justify-center gap-1.5 py-2.5 rounded-md border transition-all',
              customBgType === 'transparent'
                ? 'border-foreground/30 bg-foreground/[0.08] ring-1 ring-foreground/15'
                : 'border-foreground/10 bg-foreground/[0.04] hover:bg-foreground/[0.06] hover:border-foreground/20'
            )}
          >
            <div className={cn(
              "w-7 h-7 rounded-md flex items-center justify-center",
              customBgType === 'transparent' ? "bg-foreground/[0.1]" : "bg-foreground/[0.06]"
            )}>
              <div
                className="w-3.5 h-3.5 rounded-full border border-foreground/20"
                style={{
                  background: 'repeating-conic-gradient(#808080 0% 25%, #fff 0% 50%) 50% / 6px 6px',
                }}
              />
            </div>
            <span className={cn("text-[0.625rem] font-medium", customBgType === 'transparent' ? "text-foreground" : "text-muted-foreground")}>Transparent</span>
          </Button>
        </div>
        {bgUploadError && <p className="text-xs text-destructive mt-2">{bgUploadError}</p>}

        {backgroundConfig.type === 'image' && backgroundConfig.value?.startsWith('blob:') && (
          <div className="relative rounded-md overflow-hidden border border-foreground/10 aspect-video bg-foreground/[0.04] mt-3">
            <img
              src={backgroundConfig.value}
              alt="Background"
              className="w-full h-full object-cover"
            />
            <Button variant="custom" size={null}
              aria-label="Remove background image"
              className="absolute top-2 right-2 p-1 rounded-md bg-background/80 text-foreground hover:bg-foreground/10 transition-colors"
              onClick={() => {
                // Undo still needs the previous image URL.
                setBackgroundConfig({ ...backgroundConfig, type: 'gradient', value: 'vibrant_orange_pink' });
              }}
            >
              <Cancel01Icon size={14} />
            </Button>
          </div>
        )}
      </SectionWrapper>

      {availableCategories.map((category) => (
        <SectionWrapper
          key={category}
          title={BACKGROUND_CATEGORY_LABELS[category] || category}
          defaultOpen={category === availableCategories[0]}
        >
          <div className="grid grid-cols-4 gap-2 p-1">
            {(backgroundCategories[category] || []).map((imagePath: string, idx: number) => (
              <Button variant="custom" size={null}
                key={`${category}-${idx}`}
                onClick={() => {
                  setBackgroundConfig({ ...backgroundConfig, type: 'image', value: imagePath });
                }}
                className={cn(
                  'aspect-square rounded-md overflow-hidden border transition-all hover:scale-105 relative',
                  backgroundConfig.value === imagePath
                    ? 'border-foreground/30 ring-1 ring-foreground/20'
                    : 'border-foreground/10 hover:border-foreground/20'
                )}
              >
                <CachedImage
                  src={getBackgroundThumbnailUrl(imagePath)}
                  alt={`${category} ${idx + 1}`}
                  className="w-full h-full object-cover"
                />
              </Button>
            ))}
          </div>
        </SectionWrapper>
      ))}

      <SectionWrapper
        title="Magic Gradients"
        defaultOpen={true}
        action={
          <Button variant="custom" size={null}
            onClick={(e) => {
              e.stopPropagation();
              shuffleMagicGradient();
            }}
            className="py-0.5 bg-foreground/[0.04] hover:bg-foreground/[0.08] cursor-pointer border border-foreground/10 rounded-md transition-colors flex text-[0.625rem] text-muted-foreground space-x-1 px-2 items-center"
          >
            <span>SHUFFLE</span>
            <ShuffleIcon size={12} />
          </Button>
        }
      >
        <div className="overflow-x-auto">
          <div
            className="grid grid-flow-col auto-cols-min gap-2 w-max"
            style={{ gridTemplateRows: 'repeat(4, 1fr)', gridAutoFlow: 'column' }}
          >
            {(Object.keys(magicGradients) as MagicGradientKey[]).map((key, idx) => (
              <Button variant="custom" size={null}
                key={`magic-${key}`}
                aria-label={`Magic gradient ${key.replace(/[_-]/g, ' ')}`}
                aria-pressed={backgroundConfig.value === `magic:${key}`}
                onClick={() => {
                  setBackgroundConfig({ ...backgroundConfig, type: 'gradient', value: `magic:${key}` });
                }}
                className={cn(
                  'block h-8 w-8 shrink-0 cursor-pointer transition-all duration-200 border border-foreground/10 hover:scale-105',
                  backgroundConfig.value === `magic:${key}`
                    ? 'rounded-full scale-110 ring-1 ring-foreground/40'
                    : 'rounded-md'
                )}
                style={{
                  background: magicGradients[key],
                  gridArea: `${(idx % 4) + 1} / ${Math.floor(idx / 4) + 1}`,
                }}
              />
            ))}
          </div>
        </div>
      </SectionWrapper>

      <SectionWrapper title="Gradients" defaultOpen={false}>
        <div className="mb-3 grid grid-cols-2 gap-2 px-1">
          <HexColorField
            label="From"
            value={customGradient.from}
            onChange={(from) => updateCustomGradient({ from })}
          />
          <HexColorField
            label="To"
            value={customGradient.to}
            onChange={(to) => updateCustomGradient({ to })}
          />
        </div>
        <div className="overflow-x-auto">
          <div
            className="grid grid-flow-col auto-cols-min gap-2 w-max"
            style={{ gridTemplateRows: 'repeat(4, 1fr)', gridAutoFlow: 'column' }}
          >
            {(Object.keys(gradientColors) as GradientKey[]).map((key, idx) => (
              <Button variant="custom" size={null}
                key={`classic-${key}`}
                aria-label={`Gradient ${key.replace(/[_-]/g, ' ')}`}
                aria-pressed={backgroundConfig.value === key}
                onClick={() => {
                  setBackgroundConfig({ ...backgroundConfig, type: 'gradient', value: key });
                }}
                className={cn(
                  'block h-8 w-8 shrink-0 cursor-pointer transition-all duration-200 border border-foreground/10 hover:scale-105',
                  backgroundConfig.value === key
                    ? 'rounded-full scale-110 ring-1 ring-foreground/40'
                    : 'rounded-md'
                )}
                style={{
                  background: gradientColors[key],
                  gridArea: `${(idx % 4) + 1} / ${Math.floor(idx / 4) + 1}`,
                }}
              />
            ))}
            {(Object.keys(meshGradients) as MeshGradientKey[]).map((key, idx) => {
              const classicCount = Object.keys(gradientColors).length;
              const colOffset = Math.ceil(classicCount / 4);
              return (
                <Button variant="custom" size={null}
                  key={`mesh-${key}`}
                  aria-label={`Mesh gradient ${key.replace(/[_-]/g, ' ')}`}
                  aria-pressed={backgroundConfig.value === `mesh:${key}`}
                  onClick={() => {
                    setBackgroundConfig({ ...backgroundConfig, type: 'gradient', value: `mesh:${key}` });
                  }}
                  className={cn(
                    'block h-8 w-8 shrink-0 cursor-pointer transition-all duration-200 border border-foreground/10 hover:scale-105',
                    backgroundConfig.value === `mesh:${key}`
                      ? 'rounded-full scale-110 ring-1 ring-foreground/40'
                      : 'rounded-md'
                  )}
                  style={{
                    background: meshGradients[key],
                    gridArea: `${(idx % 4) + 1} / ${Math.floor(idx / 4) + 1 + colOffset}`,
                  }}
                />
              );
            })}
          </div>
        </div>
      </SectionWrapper>

    </>
  );
}
