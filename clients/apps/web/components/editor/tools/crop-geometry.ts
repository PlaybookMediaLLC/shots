import { clampCropRect, type CropRect, type Dimensions } from '@/lib/image-tools'

export const MIN_CROP_SIZE = 16

export type CropHandle = 'nw' | 'n' | 'ne' | 'e' | 'se' | 's' | 'sw' | 'w'

/** Resizes a crop rectangle from a drag handle while honoring optional locked aspect ratio. */
export function resizeCropRect(
  rect: CropRect,
  mode: CropHandle,
  dx: number,
  dy: number,
  source: Dimensions,
  ratio: number | null
): CropRect {
  let { x, y, width, height } = rect
  if (mode.includes('w')) {
    const nextX = Math.min(x + dx, x + width - MIN_CROP_SIZE)
    width += x - nextX
    x = nextX
  }
  if (mode.includes('e')) width = Math.max(MIN_CROP_SIZE, width + dx)
  if (mode.includes('n')) {
    const nextY = Math.min(y + dy, y + height - MIN_CROP_SIZE)
    height += y - nextY
    y = nextY
  }
  if (mode.includes('s')) height = Math.max(MIN_CROP_SIZE, height + dy)

  if (ratio) {
    if (mode === 'n' || mode === 's') width = height * ratio
    else height = width / ratio
    if (mode.includes('w')) x = rect.x + rect.width - width
    if (mode.includes('n')) y = rect.y + rect.height - height
  }

  return clampCropRect({ x, y, width, height }, source, ratio)
}

/**
 * Applies a numeric dimension edit (`x`, `y`, `width`, `height`) to a crop
 * rectangle. When a locked aspect ratio is active and `height` changes, derives
 * `width = Math.round(height * ratio)` before clamping so `clampCropRect` does
 * not discard the height edit.
 */
export function updateCropDimension(
  crop: CropRect,
  field: keyof CropRect,
  rawValue: string,
  source: Dimensions,
  activeRatio: number | null
): CropRect {
  const parsed = Number(rawValue)
  if (!Number.isFinite(parsed)) return crop
  const rounded = Math.round(parsed)
  const next: CropRect =
    field === 'height' && activeRatio
      ? { ...crop, height: rounded, width: Math.round(rounded * activeRatio) }
      : { ...crop, [field]: rounded }
  return clampCropRect(next, source, field === 'width' || field === 'height' ? activeRatio : null)
}
