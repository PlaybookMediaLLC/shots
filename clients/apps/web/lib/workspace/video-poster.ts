const POSTER_WIDTH = 640
const POSTER_QUALITY = 0.8
const LOAD_TIMEOUT_MS = 10_000

/**
 * Grab a video's opening frame in the browser as a small JPEG; the server has
 * no video decoder. Null when this browser can't decode the video.
 */
export async function captureVideoPoster(video: Blob): Promise<Blob | null> {
  return (await captureVideoFrame(video))?.poster ?? null
}

/** A video's opening frame as a small JPEG, with the video's size and length. */
export type VideoFrame = {
  /** Null when the length is not in the file, as in some recordings. */
  durationMs: number | null
  height: number
  poster: Blob
  width: number
}

/** Options for extracting a video frame at an explicit timestamp and resolution. */
export type CaptureVideoFrameOptions = {
  /** Timestamp in seconds to capture; defaults to ~0.1s to skip black opening frames. */
  atSeconds?: number
  /** Maximum output width in pixels; defaults to 640 for library posters, pass 0 for full resolution. */
  maxWidth?: number
  /** Output image MIME type; defaults to image/jpeg. */
  format?: 'image/jpeg' | 'image/png'
  /** JPEG encoding quality (0..1); defaults to 0.8. */
  quality?: number
}

/**
 * Capture a frame from a video and the facts the browser read on the way: its
 * size and length. Null when this browser can't decode the video.
 */
export async function captureVideoFrame(
  video: Blob,
  options?: CaptureVideoFrameOptions
): Promise<VideoFrame | null> {
  if (typeof document === 'undefined') return null
  const url = URL.createObjectURL(video)
  const element = document.createElement('video')
  element.muted = true
  element.playsInline = true
  element.preload = 'auto'
  const maxWidth = options?.maxWidth === undefined ? POSTER_WIDTH : options.maxWidth
  const format = options?.format ?? 'image/jpeg'
  const quality = options?.quality ?? POSTER_QUALITY
  try {
    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(
        () => reject(new Error('The video took too long to load.')),
        LOAD_TIMEOUT_MS
      )
      element.onseeked = () => {
        clearTimeout(timer)
        resolve()
      }
      element.onerror = () => {
        clearTimeout(timer)
        reject(new Error('The browser could not read the video.'))
      }
      element.onloadedmetadata = () => {
        const dur = Number.isFinite(element.duration) ? element.duration : 0
        const requested =
          options?.atSeconds !== undefined
            ? Math.max(
                0,
                Math.min(dur > 0 ? Math.max(0, dur - 0.05) : options.atSeconds, options.atSeconds)
              )
            : Math.min(0.1, dur)
        element.currentTime = requested
      }
      element.src = url
    })
    if (!element.videoWidth || !element.videoHeight) return null
    const scale = maxWidth > 0 ? Math.min(1, maxWidth / element.videoWidth) : 1
    const canvas = document.createElement('canvas')
    canvas.width = Math.max(2, Math.round(element.videoWidth * scale))
    canvas.height = Math.max(2, Math.round(element.videoHeight * scale))
    const context = canvas.getContext('2d')
    if (!context) return null
    context.drawImage(element, 0, 0, canvas.width, canvas.height)
    const poster = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, format, format === 'image/jpeg' ? quality : undefined)
    )
    if (!poster) return null
    return {
      durationMs: Number.isFinite(element.duration) ? element.duration * 1000 : null,
      height: element.videoHeight,
      poster,
      width: element.videoWidth,
    }
  } finally {
    element.removeAttribute('src')
    URL.revokeObjectURL(url)
  }
}
