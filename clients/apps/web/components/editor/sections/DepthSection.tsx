'use client';

import { publicImageUrl } from '@/lib/assets/public-image'

import { validateImageContents } from '@/lib/editor/import-images';
import { toast } from 'sonner';

import * as React from 'react';
import { orderedLayerIds } from '@/lib/editor/layer-order';
import { reorderLayer } from '@/lib/editor/use-layer-depth';
import { useDeviceUIStore } from '@/lib/store/device-ui';
import { useImageStore } from '@/lib/store';
import { useShallow } from 'zustand/react/shallow';
import { useEditorPanels } from '@/lib/store/editor-panels';
import type { ImageOverlay, ImageOverlayTilt, ImageShadow } from '@/lib/store';
import { SectionWrapper } from './SectionWrapper';
import { cn } from '@/lib/utils';
import { Slider } from '@/components/ui/slider'
import { Switch } from '@/components/ui/switch'
import { DEFAULT_OVERLAY_SHADOW, DEFAULT_OVERLAY_TILT } from '@/lib/overlay-style';
import { getR2ImageUrl } from '@/lib/r2';
import { isOverlayPath, overlayAssetLabel } from '@/lib/r2-overlays';
import { TrashIcon as Delete02Icon } from '@phosphor-icons/react/dist/ssr/Trash'
import { EyeIcon as ViewIcon } from '@phosphor-icons/react/dist/ssr/Eye'
import { EyeSlashIcon as ViewOffSlashIcon } from '@phosphor-icons/react/dist/ssr/EyeSlash'
import { ArrowUpIcon as ArrowUp01Icon } from '@phosphor-icons/react/dist/ssr/ArrowUp'
import { ArrowDownIcon as ArrowDown01Icon } from '@phosphor-icons/react/dist/ssr/ArrowDown'
import { UploadIcon as Upload04Icon } from '@phosphor-icons/react/dist/ssr/Upload'
import { ArrowClockwiseIcon as RotateRight01Icon } from '@phosphor-icons/react/dist/ssr/ArrowClockwise'
import { ArrowCounterClockwiseIcon as RotateLeft01Icon } from '@phosphor-icons/react/dist/ssr/ArrowCounterClockwise'
import { ArrowsClockwiseIcon as RefreshIcon } from '@phosphor-icons/react/dist/ssr/ArrowsClockwise'
import { ImageIcon as Image01Icon } from '@phosphor-icons/react/dist/ssr/Image'
import { TextTIcon as TextIcon } from '@phosphor-icons/react/dist/ssr/TextT'
import { NotePencilIcon as PencilEdit02Icon } from '@phosphor-icons/react/dist/ssr/NotePencil'
import { DropHalfIcon as BlurIcon } from '@phosphor-icons/react/dist/ssr/DropHalf'
import { StackIcon as LayersLogoIcon } from '@phosphor-icons/react/dist/ssr/Stack'
import { SelectionForegroundIcon as LayerBringForwardIcon } from '@phosphor-icons/react/dist/ssr/SelectionForeground'
import { SelectionBackgroundIcon as LayerSendBackwardIcon } from '@phosphor-icons/react/dist/ssr/SelectionBackground'
import { TargetIcon as Target01Icon } from '@phosphor-icons/react/dist/ssr/Target';
import { ELEMENT_LABELS } from '@/components/editor/inspector/ElementInspector';
import { ScreenLayerList } from '@/components/frames/panels/ScreenLayerList';
import { isScreenScene } from '@/lib/frames/commands';
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'

// ── Local overlay assets ─────────────────────────────────────────────────────

const LOCAL_OBJECT_ITEMS = [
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

// ── Layer type helpers ───────────────────────────────────────────────────────

type LayerType = 'image-overlay' | 'text-overlay' | 'element' | 'annotation' | 'blur' | 'screen';

interface LayerItem {
  id: string;
  type: LayerType;
  label: string;
  isVisible: boolean;
  thumbnailSrc?: string;
  layerPosition?: 'front' | 'back';
}

// ── Component ────────────────────────────────────────────────────────────────

export function DepthSection() {
  const {
    imageName,
    imageOverlays,
    textOverlays,
    annotations,
    blurRegions,
    selectedOverlayId,
    isMainImageSelected,
    setIsMainImageSelected,
    addImageOverlay,
    updateImageOverlay,
    removeImageOverlay,
    updateTextOverlay,
    removeTextOverlay,
    removeAnnotation,
    updateAnnotation,
    removeBlurRegion,
  } = useImageStore(
    useShallow((state) => ({
      imageName: state.imageName,
      imageOverlays: state.imageOverlays,
      textOverlays: state.textOverlays,
      annotations: state.annotations,
      blurRegions: state.blurRegions,
      selectedOverlayId: state.selectedOverlayId,
      isMainImageSelected: state.isMainImageSelected,
      setIsMainImageSelected: state.setIsMainImageSelected,
      addImageOverlay: state.addImageOverlay,
      updateImageOverlay: state.updateImageOverlay,
      removeImageOverlay: state.removeImageOverlay,
      updateTextOverlay: state.updateTextOverlay,
      removeTextOverlay: state.removeTextOverlay,
      removeAnnotation: state.removeAnnotation,
      updateAnnotation: state.updateAnnotation,
      removeBlurRegion: state.removeBlurRegion,
    }))
  );

  // Selection is the editor's own, so the inspector shows whatever is picked here.
  const hasScreens = useImageStore((state) => isScreenScene(state) && state.mockups.length > 0);
  const selectedTextId = useImageStore((state) => state.selectedTextId);
  const selectedAnnotationId = useImageStore((state) => state.selectedAnnotationId);
  const selectedBlurId = useImageStore((state) => state.selectedBlurId);
  const selectedElementId = useImageStore((state) => state.selectedElementId);
  const mockups = useImageStore((state) => state.mockups);
  const order = useImageStore((state) => state.layerOrder);
  const elements = useImageStore((state) => state.elements);
  // In a composition the screenshot is drawn by its screen, listed under Screens.
  const mainImageUrl = useImageStore((state) => (isScreenScene(state) ? null : state.uploadedImageUrl));
  const selectedDevice = useDeviceUIStore((state) => state.selectedDeviceId);
  const selectedLayerId =
    selectedOverlayId ?? selectedTextId ?? selectedElementId ?? selectedAnnotationId ?? selectedBlurId ?? selectedDevice;
  const selectLayer = (layer: LayerItem | null) => {
    const state = useImageStore.getState();
    useDeviceUIStore.getState().setSelectedDeviceId(layer?.type === 'screen' ? layer.id : null);
    state.setSelectedOverlayId(layer?.type === 'image-overlay' ? layer.id : null);
    state.setSelectedTextId(layer?.type === 'text-overlay' ? layer.id : null);
    state.setSelectedAnnotationId(layer?.type === 'annotation' ? layer.id : null);
    state.setSelectedBlurId(layer?.type === 'blur' ? layer.id : null);
    state.setSelectedElementId(layer?.type === 'element' ? layer.id : null);
    if (layer) {
      state.setIsMainImageSelected(false);
      useEditorPanels.getState().showTab('edit');
    }
  };
  const fileInputRef = React.useRef<HTMLInputElement>(null);
  const [failedAssets, setFailedAssets] = React.useState<Record<string, boolean>>({});

  // Build unified layer list (bottom to top: image overlays order, then text, then annotations, then blur)
  const layers = React.useMemo<LayerItem[]>(() => {
    const items: LayerItem[] = [];

    // Image overlays (array order = z-order, first = bottom)
    imageOverlays.forEach((overlay, i) => {
      const isR2 = isOverlayPath(overlay.src) || (typeof overlay.src === 'string' && overlay.src.startsWith('overlays/'));
      const thumbSrc = isR2 && !overlay.isCustom ? getR2ImageUrl({ src: overlay.src }) : overlay.src;
      // Derive a readable label from the filename
      const nameFromPath = overlayAssetLabel(overlay.src);
      items.push({
        id: overlay.id,
        type: 'image-overlay',
        label: nameFromPath || (overlay.isCustom ? `Upload ${i + 1}` : `Overlay ${i + 1}`),
        isVisible: overlay.isVisible,
        thumbnailSrc: thumbSrc,
        layerPosition: overlay.layer || 'front',
      });
    });

    // Text overlays
    textOverlays.forEach((text, i) => {
      items.push({
        id: text.id,
        type: 'text-overlay',
        label: text.text?.slice(0, 16) || `Text ${i + 1}`,
        isVisible: text.isVisible,
      });
    });

    // Composition elements (array order = z-order)
    elements.forEach((element) => {
      items.push({
        id: element.id,
        type: 'element',
        label:
          element.type === 'badge'
            ? `${ELEMENT_LABELS.badge} ${element.props.number}`
            : element.name ?? ELEMENT_LABELS[element.type],
        isVisible: element.visible,
      });
    });

    // Annotations
    annotations.forEach((ann, i) => {
      items.push({
        id: ann.id,
        type: 'annotation',
        label: `${ann.type.charAt(0).toUpperCase() + ann.type.slice(1)} ${i + 1}`,
        isVisible: ann.isVisible,
      });
    });

    // Blur regions
    blurRegions.forEach((blur, i) => {
      items.push({
        id: blur.id,
        type: 'blur',
        label: `Blur ${i + 1}`,
        isVisible: blur.isVisible,
      });
    });

    if (hasScreens) mockups.forEach((screen, index) => items.push({ id: screen.id, type: 'screen', label: screen.screen.name || `Screen ${index + 1}`, isVisible: screen.isVisible, thumbnailSrc: screen.screen.src ?? undefined }));
    const ids = orderedLayerIds({ ...useImageStore.getState(), layerOrder: order });
    return items.sort((a, b) => ids.indexOf(a.id) - ids.indexOf(b.id));
  }, [imageOverlays, textOverlays, elements, annotations, blurRegions, hasScreens, mockups, order]);

  // Handle file upload for custom overlay
  const handleFileUpload = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    e.target.value = '';
    const error = await validateImageContents(file);
    if (error) { toast.error(error); return; }

    const blobUrl = URL.createObjectURL(file);
    addImageOverlay({
      src: blobUrl,
      position: { x: 200 + Math.random() * 100, y: 200 + Math.random() * 100 },
      size: 150,
      rotation: 0,
      opacity: 1,
      flipX: false,
      flipY: false,
      isVisible: true,
      isCustom: true,
    });

    // Reset input so same file can be re-uploaded
    e.target.value = '';
  };

  // Handle adding an asset from the gallery (or retrying a failed thumbnail load)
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
      size: 150,
      rotation: 0,
      opacity: 1,
      flipX: false,
      flipY: false,
      isVisible: true,
      isCustom: false,
    });
  };

  // Toggle visibility for any layer type
  const handleToggleVisibility = (layer: LayerItem) => {
    switch (layer.type) {
      case 'screen':
        useImageStore.getState().updateMockup(layer.id, { isVisible: !layer.isVisible });
        break;
      case 'image-overlay':
        updateImageOverlay(layer.id, { isVisible: !layer.isVisible });
        break;
      case 'text-overlay':
        updateTextOverlay(layer.id, { isVisible: !layer.isVisible });
        break;
      case 'element':
        useImageStore.getState().updateElement(layer.id, { visible: !layer.isVisible });
        break;
      case 'annotation':
        updateAnnotation(layer.id, { isVisible: !layer.isVisible });
        break;
      case 'blur':
        // BlurRegion doesn't have isVisible toggle in store, skip
        break;
    }
  };

  // Remove any layer type
  const handleRemoveLayer = (layer: LayerItem) => {
    switch (layer.type) {
      case 'screen':
        useImageStore.getState().removeMockup(layer.id);
        break;
      case 'image-overlay':
        removeImageOverlay(layer.id);
        break;
      case 'text-overlay':
        removeTextOverlay(layer.id);
        break;
      case 'element':
        useImageStore.getState().removeElement(layer.id);
        break;
      case 'annotation':
        removeAnnotation(layer.id);
        break;
      case 'blur':
        removeBlurRegion(layer.id);
        break;
    }
    if (selectedLayerId === layer.id) selectLayer(null);
  };

  // Get icon for layer type
  const getLayerIcon = (type: LayerType) => {
    switch (type) {
      case 'screen':
      case 'image-overlay':
        return <Image01Icon size={14} />;
      case 'text-overlay':
        return <TextIcon size={14} />;
      case 'element':
        return <Target01Icon size={14} />;
      case 'annotation':
        return <PencilEdit02Icon size={14} />;
      case 'blur':
        return <BlurIcon size={14} />;
    }
  };

  return (
    <div className="space-y-2">
      <ScreenLayerList />
      <SectionWrapper
        title="Layers"
        defaultOpen={true}
        action={
          layers.length + (mainImageUrl ? 1 : 0) > 0 ? (
            <span className="text-[0.625rem] tabular-nums text-muted-foreground">
              {layers.length + (mainImageUrl ? 1 : 0)}
            </span>
          ) : undefined
        }
      >
        {layers.length === 0 && !mainImageUrl ? (
          <div className="flex flex-col items-center gap-2 py-6 text-center">
            <LayersLogoIcon size={28} className="text-muted-foreground/50" />
            <p className="text-xs text-muted-foreground">
              {hasScreens ? 'Your screenshots are listed under Screens above. Add text, elements or assets to create more layers.' : 'No layers yet. Add assets below or use the Edit tab.'}
            </p>
          </div>
        ) : (
          <div className="space-y-0.5">
            {[...layers].reverse().map((layer) => {
              const isSelected = selectedLayerId === layer.id;
              const isImageOverlay = layer.type === 'image-overlay';

              return (
                <div
                  key={layer.id}
                  className={cn(
                    'rounded-md transition-all duration-150',
                    isSelected && 'bg-foreground/[0.04]'
                  )}
                >
                  <div
                    role="button"
                    tabIndex={0}
                    aria-pressed={isSelected}
                    onKeyDown={(event) => {
                      if (event.altKey && ['ArrowUp', 'ArrowDown'].includes(event.key)) {
                        event.preventDefault(); event.stopPropagation();
                        reorderLayer(layer.id, event.key === 'ArrowUp' ? 'up' : 'down'); return;
                      }
                      if (event.target === event.currentTarget && (event.key === 'Enter' || event.key === ' ')) {
                        event.preventDefault();
                        event.currentTarget.click();
                      }
                    }}
                    onClick={() => selectLayer(isSelected ? null : layer)}
                    className={cn(
                      'flex items-center gap-2.5 px-2.5 py-2 rounded-md cursor-pointer transition-all duration-150 group',
                      isSelected
                        ? 'bg-foreground/[0.06]'
                        : 'hover:bg-foreground/[0.04]'
                    )}
                  >
                    <div className={cn(
                      "w-9 h-9 rounded-md flex items-center justify-center shrink-0 overflow-hidden",
                      isSelected
                        ? "bg-foreground/[0.1] border border-foreground/20"
                        : "bg-foreground/[0.06] border border-foreground/10"
                    )}>
                      {layer.thumbnailSrc ? (
                        <img
                          src={layer.thumbnailSrc}
                          crossOrigin="anonymous"
                          alt=""
                          draggable={false}
                          className="w-full h-full object-contain"
                        />
                      ) : (
                        <span className={cn(
                          isSelected ? "text-foreground" : "text-muted-foreground/60"
                        )}>
                          {getLayerIcon(layer.type)}
                        </span>
                      )}
                    </div>

                    <div className="flex-1 min-w-0">
                      <p className={cn(
                        "text-xs font-medium truncate",
                        isSelected ? "text-foreground" : "text-foreground/80"
                      )}>
                        {layer.label}
                      </p>
                      <div className="flex items-center gap-1.5 mt-0.5">
                        <p className="text-[0.625rem] text-muted-foreground capitalize">
                          {layer.type === 'image-overlay' ? 'Image' : layer.type === 'text-overlay' ? 'Text' : layer.type === 'annotation' ? 'Drawing' : layer.type.replace('-', ' ')}
                        </p>
                        {isImageOverlay && layer.layerPosition === 'back' && (
                          <span className="text-[0.5625rem] px-1 py-px rounded bg-foreground/[0.06] text-muted-foreground leading-none border border-foreground/10">
                            behind
                          </span>
                        )}
                      </div>
                    </div>

                    <div className="flex items-center gap-0.5 shrink-0">
                      <Button variant="custom" size={null}
                        onClick={(e) => {
                          e.stopPropagation();
                          handleToggleVisibility(layer);
                        }}
                        className={cn(
                          'p-1.5 rounded-md transition-colors',
                          layer.isVisible
                            ? 'text-muted-foreground hover:text-foreground hover:bg-foreground/[0.06]'
                            : 'text-muted-foreground/30 hover:text-foreground hover:bg-foreground/[0.06]'
                        )}
                        title={layer.isVisible ? 'Hide layer' : 'Show layer'}
                      >
                        {layer.isVisible ? <ViewIcon size={14} /> : <ViewOffSlashIcon size={14} />}
                      </Button>

                      <Button variant="custom" size={null}
                        onClick={(e) => {
                          e.stopPropagation();
                          handleRemoveLayer(layer);
                        }}
                        className="p-1.5 rounded-md text-muted-foreground hover:text-destructive hover:bg-destructive/10 transition-colors opacity-0 group-hover:opacity-100"
                        title="Remove layer"
                      >
                        <Delete02Icon size={13} />
                      </Button>
                    </div>
                  </div>

                  <div className="flex gap-1 px-2.5 pb-2">
                    <Button aria-label={`Move ${layer.label} forward`} variant="ghost" size="sm" onClick={() => reorderLayer(layer.id, 'up')}>↑</Button>
                    <Button aria-label={`Move ${layer.label} backward`} variant="ghost" size="sm" onClick={() => reorderLayer(layer.id, 'down')}>↓</Button>
                    <Button variant="ghost" size="sm" onClick={() => reorderLayer(layer.id, 'top')}>Front</Button>
                    <Button variant="ghost" size="sm" onClick={() => reorderLayer(layer.id, 'bottom')}>Back</Button>
                  </div>
                  {isSelected && isImageOverlay && (
                    <div className="flex items-center gap-1 px-2.5 pb-2 pt-0.5">
                      <Button variant="custom" size={null}
                        onClick={(e) => {
                          e.stopPropagation();
                          reorderLayer(layer.id, 'up');
                        }}
                        className="flex items-center gap-1 px-2 py-1 rounded-md text-[0.625rem] font-medium text-muted-foreground hover:text-foreground hover:bg-foreground/[0.06] transition-colors border border-foreground/10"
                        title="Move forward"
                      >
                        <ArrowUp01Icon size={12} />
                      </Button>
                      <Button variant="custom" size={null}
                        onClick={(e) => {
                          e.stopPropagation();
                          reorderLayer(layer.id, 'down');
                        }}
                        className="flex items-center gap-1 px-2 py-1 rounded-md text-[0.625rem] font-medium text-muted-foreground hover:text-foreground hover:bg-foreground/[0.06] transition-colors border border-foreground/10"
                        title="Move backward"
                      >
                        <ArrowDown01Icon size={12} />
                      </Button>
                      <Button variant="custom" size={null}
                        onClick={(e) => {
                          e.stopPropagation();
                          const newLayer = layer.layerPosition === 'back' ? 'front' : 'back';
                          updateImageOverlay(layer.id, { layer: newLayer });
                        }}
                        className={cn(
                          'flex items-center gap-1 px-2 py-1 rounded-md text-[0.625rem] font-medium transition-colors border',
                          layer.layerPosition === 'back'
                            ? 'text-foreground border-foreground/20 bg-foreground/[0.08] hover:bg-foreground/[0.1]'
                            : 'text-muted-foreground border-foreground/10 hover:text-foreground hover:bg-foreground/[0.06]'
                        )}
                        title={layer.layerPosition === 'back' ? 'Move to front' : 'Move behind image'}
                      >
                        {layer.layerPosition === 'back'
                          ? <><LayerBringForwardIcon size={12} /> Front</>
                          : <><LayerSendBackwardIcon size={12} /> Back</>}
                      </Button>
                    </div>
                  )}
                </div>
              );
            })}
            {mainImageUrl && (
              <Button variant="custom" size={null}
                type="button"
                className={cn(
                  'flex w-full items-center gap-2.5 px-2.5 py-2 rounded-md text-left transition-colors',
                  isMainImageSelected ? 'bg-foreground/[0.06]' : 'hover:bg-foreground/[0.04]'
                )}
                aria-pressed={isMainImageSelected}
                onClick={() => {
                  selectLayer(null);
                  setIsMainImageSelected(true);
                  useEditorPanels.getState().showTab('edit');
                }}
                title="Main image"
              >
                <div className="w-9 h-9 rounded-md flex items-center justify-center shrink-0 overflow-hidden bg-foreground/[0.06] border border-foreground/10">
                  <img
                    src={mainImageUrl}
                    alt=""
                    draggable={false}
                    className="w-full h-full object-cover"
                  />
                </div>
                <div className="flex-1 min-w-0">
                  <p className="text-xs font-medium text-foreground truncate">
                    {imageName || 'Main image'}
                  </p>
                  <p className="text-[0.625rem] text-muted-foreground">Screenshot · properties in Edit</p>
                </div>
              </Button>
            )}
          </div>
        )}
      </SectionWrapper>

      <SectionWrapper title="3D Objects" defaultOpen={layers.length === 0}>
        <div className="space-y-3">
          <Button variant="custom" size={null}
            onClick={() => fileInputRef.current?.click()}
            className="w-full flex items-center justify-center gap-2 py-2.5 rounded-md border border-dashed border-foreground/15 hover:border-foreground/30 hover:bg-foreground/[0.04] text-muted-foreground hover:text-foreground transition-all duration-150"
          >
            <Upload04Icon size={16} />
            <span className="text-xs font-medium">Upload Image</span>
          </Button>
          <Input
            ref={fileInputRef}
            type="file"
            accept="image/png,image/jpeg,image/webp"
            onChange={handleFileUpload}
            className="hidden"
          />

          <div className="grid grid-cols-3 gap-2 p-1">
            {LOCAL_OBJECT_ITEMS.map(({ assetPath, isSvg, label }) => {
              const url = getR2ImageUrl({ src: assetPath });
              const failed = Boolean(failedAssets[assetPath]);
              return (
                <Button variant="custom" size={null}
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
      </SectionWrapper>
    </div>
  );
}

// ── Overlay properties sub-component ─────────────────────────────────────────

/** Properties of one sticker layer: size, rotation, flip, depth, tilt, shadow. */
export function OverlayProperties({
  overlay,
  onUpdate,
  onRemove,
}: {
  overlay: ImageOverlay;
  onUpdate: (updates: Partial<ImageOverlay>) => void;
  onRemove: () => void;
}) {
  const normalizeRotation = (rotation: number): number => {
    let normalized = rotation % 360;
    if (normalized > 180) normalized -= 360;
    if (normalized < -180) normalized += 360;
    return normalized;
  };

  return (
    <div className="space-y-3">
      <div className="space-y-2">
        <Slider
          value={[overlay.size]}
          onValueChange={(v) => onUpdate({ size: v[0] })}
          min={20}
          max={600}
          step={1}
          label="Size"
          valueDisplay={`${overlay.size}px`}
        />
        <Slider
          value={[overlay.rotation]}
          onValueChange={(v) => onUpdate({ rotation: v[0] })}
          min={-180}
          max={180}
          step={1}
          label="Rotation"
          valueDisplay={`${overlay.rotation}°`}
        />
        <div className="flex gap-1.5">
          <Button variant="custom" size={null}
            onClick={() => onUpdate({ rotation: normalizeRotation(overlay.rotation - 90) })}
            className="flex-1 flex items-center justify-center gap-1 py-1.5 rounded-md bg-foreground/[0.04] border border-foreground/10 text-xs text-muted-foreground hover:text-foreground hover:bg-foreground/[0.06] transition-colors"
          >
            <RotateLeft01Icon size={13} /> -90
          </Button>
          <Button variant="custom" size={null}
            onClick={() => onUpdate({ rotation: 0 })}
            className="flex-1 flex items-center justify-center gap-1 py-1.5 rounded-md bg-foreground/[0.04] border border-foreground/10 text-xs text-muted-foreground hover:text-foreground hover:bg-foreground/[0.06] transition-colors"
          >
            <RefreshIcon size={13} /> Reset
          </Button>
          <Button variant="custom" size={null}
            onClick={() => onUpdate({ rotation: normalizeRotation(overlay.rotation + 90) })}
            className="flex-1 flex items-center justify-center gap-1 py-1.5 rounded-md bg-foreground/[0.04] border border-foreground/10 text-xs text-muted-foreground hover:text-foreground hover:bg-foreground/[0.06] transition-colors"
          >
            <RotateRight01Icon size={13} /> +90
          </Button>
        </div>
        <Slider
          value={[overlay.opacity]}
          onValueChange={(v) => onUpdate({ opacity: v[0] })}
          min={0}
          max={1}
          step={0.01}
          label="Opacity"
          valueDisplay={`${Math.round(overlay.opacity * 100)}%`}
        />
        <Slider
          value={[overlay.blur ?? 0]}
          onValueChange={(v) => onUpdate({ blur: v[0] })}
          min={0}
          max={20}
          step={0.5}
          label="Blur"
          valueDisplay={`${overlay.blur ?? 0}px`}
        />
      </div>

      <div className="flex gap-1.5">
        <Button variant="custom" size={null}
          onClick={() => onUpdate({ flipX: !overlay.flipX })}
          className={cn(
            'flex-1 py-2 rounded-md text-xs font-medium border transition-colors',
            overlay.flipX
              ? 'bg-foreground/[0.1] text-foreground border-foreground/20'
              : 'bg-foreground/[0.04] text-muted-foreground border-foreground/10 hover:text-foreground hover:bg-foreground/[0.06]'
          )}
        >
          Flip X
        </Button>
        <Button variant="custom" size={null}
          onClick={() => onUpdate({ flipY: !overlay.flipY })}
          className={cn(
            'flex-1 py-2 rounded-md text-xs font-medium border transition-colors',
            overlay.flipY
              ? 'bg-foreground/[0.1] text-foreground border-foreground/20'
              : 'bg-foreground/[0.04] text-muted-foreground border-foreground/10 hover:text-foreground hover:bg-foreground/[0.06]'
          )}
        >
          Flip Y
        </Button>
      </div>

      <OverlayCornerRadiusControls overlay={overlay} onUpdate={onUpdate} />
      <OverlayTiltControls overlay={overlay} onUpdate={onUpdate} />
      <OverlayShadowControls overlay={overlay} onUpdate={onUpdate} />

      <div className="space-y-1.5">
        <span className="text-xs font-medium text-muted-foreground">Position</span>
        <div className="flex gap-1.5">
          <Button variant="custom" size={null}
            onClick={() => onUpdate({ layer: 'front' })}
            className={cn(
              'flex-1 py-2 rounded-md text-xs font-medium border transition-colors',
              (overlay.layer || 'front') === 'front'
                ? 'bg-foreground/[0.1] text-foreground border-foreground/20'
                : 'bg-foreground/[0.04] text-muted-foreground border-foreground/10 hover:text-foreground hover:bg-foreground/[0.06]'
            )}
          >
            In Front
          </Button>
          <Button variant="custom" size={null}
            onClick={() => onUpdate({ layer: 'back' })}
            className={cn(
              'flex-1 py-2 rounded-md text-xs font-medium border transition-colors',
              overlay.layer === 'back'
                ? 'bg-foreground/[0.1] text-foreground border-foreground/20'
                : 'bg-foreground/[0.04] text-muted-foreground border-foreground/10 hover:text-foreground hover:bg-foreground/[0.06]'
            )}
          >
            Behind Image
          </Button>
        </div>
      </div>

      <Button variant="custom" size={null}
        onClick={onRemove}
        className="w-full flex items-center justify-center gap-1.5 py-2 rounded-md bg-destructive/10 text-destructive hover:bg-destructive/20 text-xs font-medium transition-colors"
      >
        <Delete02Icon size={14} />
        Remove
      </Button>
    </div>
  );
}

interface OverlayControlProps {
  overlay: ImageOverlay;
  onUpdate: (updates: Partial<ImageOverlay>) => void;
}

function OverlayCornerRadiusControls({ overlay, onUpdate }: OverlayControlProps) {
  return (
    <Slider
      value={[overlay.radius ?? 0]}
      onValueChange={(v) => onUpdate({ radius: v[0] })}
      min={0}
      max={100}
      step={1}
      label="Corner radius"
      valueDisplay={`${overlay.radius ?? 0}px`}
    />
  );
}

function OverlayTiltControls({ overlay, onUpdate }: OverlayControlProps) {
  const tilt = overlay.tilt ?? DEFAULT_OVERLAY_TILT;
  const setTilt = (updates: Partial<ImageOverlayTilt>) =>
    onUpdate({ tilt: { ...tilt, ...updates } });

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between">
        <span className="text-xs font-medium text-muted-foreground">3D Tilt</span>
        <Button variant="custom" size={null}
          onClick={() => onUpdate({ tilt: undefined })}
          className="flex items-center gap-1 px-2 py-1 rounded-md text-[0.625rem] font-medium text-muted-foreground hover:text-foreground hover:bg-foreground/[0.06] transition-colors border border-foreground/10"
        >
          <RefreshIcon size={11} /> Reset
        </Button>
      </div>
      <Slider
        value={[tilt.rotateX]}
        onValueChange={(v) => setTilt({ rotateX: v[0] })}
        min={-45}
        max={45}
        step={1}
        label="Rotate X"
        valueDisplay={`${tilt.rotateX}°`}
      />
      <Slider
        value={[tilt.rotateY]}
        onValueChange={(v) => setTilt({ rotateY: v[0] })}
        min={-45}
        max={45}
        step={1}
        label="Rotate Y"
        valueDisplay={`${tilt.rotateY}°`}
      />
      <Slider
        value={[tilt.perspective]}
        onValueChange={(v) => setTilt({ perspective: v[0] })}
        min={50}
        max={1000}
        step={10}
        label="Perspective"
        valueDisplay={`${tilt.perspective}px`}
      />
    </div>
  );
}

function OverlayShadowControls({ overlay, onUpdate }: OverlayControlProps) {
  const shadow = overlay.shadow ?? DEFAULT_OVERLAY_SHADOW;
  const setShadow = (updates: Partial<ImageShadow>) =>
    onUpdate({ shadow: { ...shadow, ...updates } });

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between">
        <span className="text-xs font-medium text-muted-foreground">Shadow</span>
        <Switch
          checked={shadow.enabled}
          onCheckedChange={(enabled) => setShadow({ enabled })}
          aria-label="Toggle overlay shadow"
        />
      </div>
      {shadow.enabled && (
        <>
          <Slider
            value={[shadow.blur]}
            onValueChange={(v) => setShadow({ blur: v[0] })}
            min={0}
            max={60}
            step={1}
            label="Blur"
            valueDisplay={`${shadow.blur}px`}
          />
          <Slider
            value={[shadow.offsetX]}
            onValueChange={(v) => setShadow({ offsetX: v[0] })}
            min={-50}
            max={50}
            step={1}
            label="Offset X"
            valueDisplay={`${shadow.offsetX}px`}
          />
          <Slider
            value={[shadow.offsetY]}
            onValueChange={(v) => setShadow({ offsetY: v[0] })}
            min={-50}
            max={50}
            step={1}
            label="Offset Y"
            valueDisplay={`${shadow.offsetY}px`}
          />
          <Slider
            value={[shadow.opacity]}
            onValueChange={(v) => setShadow({ opacity: v[0] })}
            min={0}
            max={1}
            step={0.01}
            label="Opacity"
            valueDisplay={`${Math.round(shadow.opacity * 100)}%`}
          />
        </>
      )}
    </div>
  );
}
