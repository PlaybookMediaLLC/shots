import type { ElementRect, RedactionBox } from '../types'

export async function blobToArrayBuffer(blob: Blob): Promise<ArrayBuffer> {
  if (typeof blob.arrayBuffer === 'function') {
    return blob.arrayBuffer()
  }
  return new Promise<ArrayBuffer>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      if (reader.result instanceof ArrayBuffer) resolve(reader.result)
      else reject(new Error('Could not read Blob bytes.'))
    }
    reader.onerror = () => reject(reader.error ?? new Error('Could not read Blob bytes.'))
    reader.readAsArrayBuffer(blob)
  })
}

export async function sha256Hex(buffer: ArrayBuffer): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', buffer)
  return [...new Uint8Array(digest)]
    .map((byte) => byte.toString(16).padStart(2, '0'))
    .join('')
}

export function loadImage(src: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image()
    img.onload = () => resolve(img)
    img.onerror = () => reject(new Error('Could not decode captured screenshot.'))
    img.src = src
  })
}

export async function dataUrlToBlob(dataUrl: string): Promise<Blob> {
  const match = dataUrl.match(/^data:([^;,]+);base64,(.+)$/)
  if (!match) {
    throw new Error('Expected a base64 PNG data URL.')
  }
  const [, mimeType, base64] = match
  const binary = atob(base64!)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i += 1) {
    bytes[i] = binary.charCodeAt(i)
  }
  return new Blob([bytes], { type: mimeType || 'image/png' })
}

export function clampCropRect(
  rect: ElementRect,
  imageWidth: number,
  imageHeight: number
): { sx: number; sy: number; sw: number; sh: number } {
  const dpr = rect.devicePixelRatio > 0 ? rect.devicePixelRatio : 1
  const sx = Math.max(0, Math.min(imageWidth - 1, Math.round(rect.x * dpr)))
  const sy = Math.max(0, Math.min(imageHeight - 1, Math.round(rect.y * dpr)))
  const sw = Math.max(1, Math.min(imageWidth - sx, Math.round(rect.width * dpr)))
  const sh = Math.max(1, Math.min(imageHeight - sy, Math.round(rect.height * dpr)))
  return { sx, sy, sw, sh }
}

/**
 * Crops a captured PNG Blob inside an MV3 service worker via createImageBitmap
 * + OffscreenCanvas when available; returns null if OffscreenCanvas is unavailable.
 */
export async function cropBlobOffscreen(
  blob: Blob,
  rect: ElementRect
): Promise<{ blob: Blob; width: number; height: number } | null> {
  if (typeof createImageBitmap !== 'function' || typeof OffscreenCanvas === 'undefined') {
    return null
  }
  const bitmap = await createImageBitmap(blob)
  try {
    const { sx, sy, sw, sh } = clampCropRect(rect, bitmap.width, bitmap.height)
    const canvas = new OffscreenCanvas(sw, sh)
    const ctx = canvas.getContext('2d')
    if (!ctx) return null
    ctx.drawImage(bitmap, sx, sy, sw, sh, 0, 0, sw, sh)
    const croppedBlob = await canvas.convertToBlob({ type: 'image/png' })
    return { blob: croppedBlob, width: sw, height: sh }
  } finally {
    bitmap.close()
  }
}

export async function cropBlobInDocument(
  blob: Blob,
  rect: ElementRect
): Promise<{ blob: Blob; width: number; height: number }> {
  const url = URL.createObjectURL(blob)
  const canvas = document.createElement('canvas')
  try {
    const img = await loadImage(url)
    const { sx, sy, sw, sh } = clampCropRect(rect, img.naturalWidth, img.naturalHeight)
    canvas.width = sw
    canvas.height = sh
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('Canvas 2D context is unavailable.')
    ctx.drawImage(img, sx, sy, sw, sh, 0, 0, sw, sh)
    const cropped = await new Promise<Blob>((resolve, reject) => {
      canvas.toBlob((result) => {
        if (result) resolve(result)
        else reject(new Error('Could not encode cropped PNG screenshot.'))
      }, 'image/png')
    })
    return { blob: cropped, width: sw, height: sh }
  } finally {
    canvas.width = 0
    canvas.height = 0
    URL.revokeObjectURL(url)
  }
}

/**
 * Renders the captured screenshot with opaque black redaction rectangles baked
 * directly into the PNG bytes before upload, ensuring redacted PII never leaves
 * the browser. Fast-paths when no redactions are drawn.
 */
export async function renderRedactedPng(
  sourceBlob: Blob,
  redactions: readonly RedactionBox[]
): Promise<{ blob: Blob; sha256: string }> {
  if (redactions.length === 0) {
    const sha256 = await sha256Hex(await blobToArrayBuffer(sourceBlob))
    return { blob: sourceBlob, sha256 }
  }

  const url = URL.createObjectURL(sourceBlob)
  const canvas = document.createElement('canvas')
  try {
    const img = await loadImage(url)
    canvas.width = img.naturalWidth
    canvas.height = img.naturalHeight
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('Canvas 2D context is unavailable.')

    ctx.drawImage(img, 0, 0)
    ctx.fillStyle = '#09090b'
    for (const box of redactions) {
      const x = Math.round(box.x * canvas.width)
      const y = Math.round(box.y * canvas.height)
      const w = Math.max(2, Math.round(box.width * canvas.width))
      const h = Math.max(2, Math.round(box.height * canvas.height))
      ctx.fillRect(x, y, w, h)
    }

    const blob = await new Promise<Blob>((resolve, reject) => {
      canvas.toBlob((result) => {
        if (result) resolve(result)
        else reject(new Error('Could not encode PNG screenshot.'))
      }, 'image/png')
    })
    const sha256 = await sha256Hex(await blobToArrayBuffer(blob))
    return { blob, sha256 }
  } finally {
    canvas.width = 0
    canvas.height = 0
    URL.revokeObjectURL(url)
  }
}

export async function downloadBlob(blob: Blob, filename: string): Promise<void> {
  const url = URL.createObjectURL(blob)
  try {
    await browser.downloads.download({ url, filename, saveAs: false })
  } finally {
    setTimeout(() => URL.revokeObjectURL(url), 5_000)
  }
}

export function buildCaptureFilename(sourceUrl: string): string {
  const stamp = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19)
  try {
    const host = new URL(sourceUrl).hostname.replace(/^www\./, '').replace(/[^a-z0-9-]+/gi, '-')
    return `shots-${host || 'capture'}-${stamp}.png`.slice(0, 120)
  } catch {
    return `shots-capture-${stamp}.png`
  }
}
