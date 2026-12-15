'use client';

import { publicImageUrl } from '@/lib/assets/public-image';
import { validateImageContents } from '@/lib/editor/import-images';
import { toast } from 'sonner';

import * as React from 'react';
import { useImageStore } from '@/lib/store';
import { useShallow } from 'zustand/react/shallow';
import { SectionWrapper } from './SectionWrapper';
import { getR2ImageUrl } from '@/lib/r2';
import { isOverlayPath, overlayAssetLabel } from '@/lib/r2-overlays';
import { ArrowRightIcon as ArrowRight01Icon } from '@phosphor-icons/react/dist/ssr/ArrowRight';
import { StackIcon as LayersLogoIcon } from '@phosphor-icons/react/dist/ssr/Stack';
import { UploadIcon as Upload04Icon } from '@phosphor-icons/react/dist/ssr/Upload';
import { useEditorPanels } from '@/lib/store/editor-panels';
import { cn } from '@/lib/utils';
import { Input } from '@/components/ui/input';
import { Button } from '@/components/ui/button';

/** Default width/height (in px) applied consistently to uploaded stickers and built-in 3D assets. */
export const DEFAULT_OVERLAY_SIZE = 200;

/** Built-in 3D object stickers available in Design > Assets & Stickers. */
export const LOCAL_OBJECT_ITEMS = [
  publicImageUrl('/overlay/Sphere-Black_J0R1G4FTa.webp'),
  publicImageUrl('/overlay/Cube Black.png'),
  publicImageUrl('/overlay/Cube-Blue_5neS6XLEm.webp'),
  publicImageUrl('/overlay/Cone-Black_MA6nEafnH.webp'),
  publicImageUrl('/overlay/Cylinder-Black.webp'),
  publicImageUrl('/overlay/Cuboid-Black.webp'),
  publicImageUrl('/overlay/Hemisphere-Black.webp'),
  publicImageUrl('/overlay/Icosahedron-Black.webp'),
  publicImageUrl('/overlay/Pill-Black.webp'),
  publicImageUrl('/overlay/Torus-Black.webp'),
  publicImageUrl('/overlay/Torus-Knot-Black.webp'),
  publicImageUrl('/overlay/Circle1-Blue_FcSXRpwI5.webp'),
  publicImageUrl('/overlay/Circle2-Blue_dbyn-_NY_6.webp'),
  publicImageUrl('/overlay/Circle3-Blue_QVRHMAzwt.webp'),
  publicImageUrl('/overlay/Circle4-Blue_XuA_U_Gsl.webp'),
  publicImageUrl('/overlay/Circle5-Blue_UO9IKLT23.webp'),
  publicImageUrl('/overlay/Circle6-Blue_qRAqS7z5q.webp'),
  publicImageUrl('/overlay/Circle7-Blue_ldTpkiWch.webp'),
  publicImageUrl('/overlay/Circle8-Blue_Gu4BG_oiD.webp'),
  publicImageUrl('/overlay/Circle9-Blue_xUeQSO_R4.webp'),
  publicImageUrl('/overlay/Circle10-Blue_2-PyL3V8e.webp'),
  publicImageUrl('/overlay/Circle11-Blue_Z6rqYW4kb.webp'),
  publicImageUrl('/overlay/Circle12-Blue_xVHP9isTC.webp'),
  publicImageUrl('/overlay/Circle13-Blue_WifYa5D9W.webp'),
  publicImageUrl('/overlay/Circle14-Blue_Q6rPGEiJM.webp'),
].map((assetPath, index) => ({
  assetPath,
  isSvg: assetPath.endsWith('.svg'),
  label: overlayAssetLabel(assetPath) ?? `3D object ${index + 1}`,
}));

function getThumbSrc(overlay: { src: string; isCustom?: boolean }) {
  const isR2 =
    isOverlayPath(overlay.src) ||
    (typeof overlay.src === 'string' && overlay.src.startsWith('overlays/'));
  return isR2 && !overlay.isCustom
    ? getR2ImageUrl({ src: overlay.src })
    : overlay.src;
}

export function ImageOverlaySection() {
  const { imageOverlays, textOverlays, elements, annotations, blurRegions, addImageOverlay } =
    useImageStore(
      useShallow((state) => ({
        imageOverlays: state.imageOverlays,
        textOverlays: state.textOverlays,
        elements: state.elements,
        annotations: state.annotations,
        blurRegions: state.blurRegions,
        addImageOverlay: state.addImageOverlay,
      }))
    );
  const fileInputRef = React.useRef<HTMLInputElement>(null);
  const [failedAssets, setFailedAssets] = React.useState<Record<string, boolean>>({});

  const handleAddImage = React.useCallback(async (e: React.ChangeEvent<HTMLInputElement>) => {
    const files = e.target.files;
    if (!files?.length) return;
    const selected = Array.from(files);
    e.target.value = '';
    for (const file of selected) {
      const error = await validateImageContents(file);
      if (error) {
        toast.error(error);
        continue;
      }
      const url = URL.createObjectURL(file);
      addImageOverlay({
        src: url,
        position: { x: 200 + Math.random() * 100, y: 200 + Math.random() * 100 },
        size: DEFAULT_OVERLAY_SIZE,
        rotation: 0,
        opacity: 1,
        flipX: false,
        flipY: false,
        isVisible: true,
        isCustom: true,
      });
    }
  }, [addImageOverlay]);

  const handleAddAsset = (assetPath: string) => {
    if (failedAssets[assetPath]) {
      setFailedAssets((prev) => {
        const next = { ...prev };
        delete next[assetPath];
        return next;
      });
      return;
    }
    addImageOverlay({
      src: assetPath,
      position: { x: 250 + Math.random() * 60, y: 250 + Math.random() * 60 },
      size: DEFAULT_OVERLAY_SIZE,
      rotation: 0,
      opacity: 1,
      flipX: false,
      flipY: false,
      isVisible: true,
      isCustom: false,
    });
  };

  const totalLayers =
    imageOverlays.length + textOverlays.length + elements.length + annotations.length + blurRegions.length;

  const previewOverlays = imageOverlays.slice(-4);

  return (
    <SectionWrapper title="Assets & Stickers" defaultOpen={false}>
      <div className="space-y-3">
        <Input
          ref={fileInputRef}
          type="file"
          accept="image/png,image/jpeg,image/webp"
          multiple
          className="hidden"
          onChange={handleAddImage}
        />
        <Button
          variant="custom"
          size={null}
          type="button"
          onClick={() => fileInputRef.current?.click()}
          className="w-full flex items-center justify-center gap-2 py-2.5 rounded-md bg-foreground/[0.04] border border-dashed border-foreground/15 hover:bg-foreground/[0.06] hover:border-foreground/30 text-muted-foreground hover:text-foreground transition-all duration-150"
        >
          <Upload04Icon size={15} />
          <span className="text-xs font-medium">Upload image or sticker</span>
        </Button>

        <div className="space-y-1.5">
          <p className="text-[0.625rem] font-semibold uppercase tracking-widest text-muted-foreground">
            3D Objects
          </p>
          <div className="grid grid-cols-3 gap-2 p-1">
            {LOCAL_OBJECT_ITEMS.map(({ assetPath, isSvg, label }) => {
              const url = getR2ImageUrl({ src: assetPath });
              const failed = Boolean(failedAssets[assetPath]);
              return (
                <Button
                  variant="custom"
                  size={null}
                  key={assetPath}
                  aria-label={failed ? `${label} unavailable, click to retry` : `Add ${label}`}
                  onClick={() => handleAddAsset(assetPath)}
                  className={cn(
                    'aspect-square rounded-md border border-foreground/10 bg-foreground/[0.04] hover:bg-foreground/[0.06] hover:border-foreground/20 transition-all duration-150 overflow-hidden p-2.5 group flex items-center justify-center',
                    failed && 'border-destructive/30 bg-destructive/[0.04]'
                  )}
                  title={failed ? `${label} unavailable — click to retry` : `Add ${label}`}
                  type="button"
                >
                  {failed ? (
                    <span className="text-[0.625rem] leading-tight text-center text-muted-foreground px-0.5 line-clamp-2">
                      {label}
                    </span>
                  ) : (
                    <img
                      src={url}
                      crossOrigin="anonymous"
                      alt=""
                      decoding="async"
                      draggable={false}
                      loading="lazy"
                      onError={() =>
                        setFailedAssets((prev) => (prev[assetPath] ? prev : { ...prev, [assetPath]: true }))
                      }
                      className={cn(
                        'w-full h-full object-contain group-hover:scale-110 transition-transform duration-150',
                        isSvg && 'dark:invert dark:opacity-80'
                      )}
                    />
                  )}
                </Button>
              );
            })}
          </div>
        </div>

        <Button
          variant="custom"
          size={null}
          type="button"
          onClick={() => useEditorPanels.getState().showTab('layers')}
          className="w-full flex items-center gap-3 px-3 py-2.5 rounded-md bg-foreground/[0.04] border border-foreground/10 hover:bg-foreground/[0.06] hover:border-foreground/20 transition-all duration-150 group"
        >
          <div className="relative w-9 h-9 shrink-0">
            {previewOverlays.length > 0 ? (
              previewOverlays.map((overlay, i) => (
                <div
                  key={overlay.id}
                  className="absolute w-7 h-7 rounded-md bg-card border border-foreground/10 overflow-hidden"
                  style={{
                    top: `${(previewOverlays.length - 1 - i) * 2}px`,
                    left: `${i * 2}px`,
                    zIndex: i,
                  }}
                >
                  <img
                    src={getThumbSrc(overlay)}
                    crossOrigin={overlay.isCustom ? undefined : 'anonymous'}
                    alt=""
                    draggable={false}
                    className="w-full h-full object-contain"
                  />
                </div>
              ))
            ) : (
              <div className="w-9 h-9 rounded-md bg-foreground/[0.06] border border-foreground/10 flex items-center justify-center">
                <LayersLogoIcon size={16} className="text-muted-foreground/50" />
              </div>
            )}
          </div>

          <div className="flex-1 text-left min-w-0">
            <p className="text-xs font-medium text-foreground">
              {totalLayers > 0 ? `${totalLayers} layer${totalLayers !== 1 ? 's' : ''}` : 'No layers yet'}
            </p>
            <p className="text-[0.625rem] text-muted-foreground">
              Manage order & visibility in Layers
            </p>
          </div>

          <ArrowRight01Icon
            size={16}
            className="text-muted-foreground group-hover:text-foreground shrink-0 transition-colors"
          />
        </Button>
      </div>
    </SectionWrapper>
  );
}
