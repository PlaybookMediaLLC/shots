import { exportElement, exportElementAsCanvas } from "@/lib/export/export-service";

import { getCanvasContainer } from "@/components/canvas/ClientCanvas";
import { getAspectRatioPreset } from "@/lib/aspect-ratio-utils";

import { useImageStore } from "@/lib/store";

export async function exportSlideFrame(): Promise<HTMLImageElement> {
  const imageStore = useImageStore.getState();

  const preset = getAspectRatioPreset(imageStore.selectedAspectRatio);
  if (!preset) throw new Error("Invalid aspect ratio");

  const result = await exportElement(
    "image-render-card",
    {
      format: "png",
      qualityPreset: "high",
      scale: 1,
      exportWidth: preset.width,
      exportHeight: preset.height,
    },
    getCanvasContainer(),
    imageStore.backgroundConfig,
    imageStore.backgroundBorderRadius,
    imageStore.textOverlays,
    imageStore.imageOverlays,
    imageStore.perspective3D,
    imageStore.uploadedImageUrl || undefined,
    imageStore.borderRadius,
    imageStore.backgroundBlur,
    imageStore.backgroundNoise,
    imageStore.backgroundConfig.opacity ?? 1
  );

  const img = new Image();
  const objectUrl = URL.createObjectURL(result.blob);
  try {
    img.src = objectUrl;
    await img.decode();
  } finally {
    URL.revokeObjectURL(objectUrl);
  }

  return img;
}

/**
 * Export slide frame as a Canvas element (for video encoding).
 * Uses direct DOM-to-canvas capture without Sharp processing.
 */
export async function exportSlideFrameAsCanvas(): Promise<HTMLCanvasElement> {
  const imageStore = useImageStore.getState();

  const preset = getAspectRatioPreset(imageStore.selectedAspectRatio);
  if (!preset) throw new Error("Invalid aspect ratio");

  return exportElementAsCanvas(
    "image-render-card",
    {
      format: "png",
      qualityPreset: "high",
      scale: 1,
      exportWidth: preset.width,
      exportHeight: preset.height,
    },
    getCanvasContainer(),
    imageStore.backgroundBorderRadius,
    imageStore.perspective3D,
    imageStore.uploadedImageUrl || undefined,
  );
}
