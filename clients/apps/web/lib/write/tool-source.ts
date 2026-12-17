import { z } from 'zod'
import { call } from '@/lib/content-drafts/client'
import { videoTranscribeOutputSchema } from '@/lib/api/contracts/video-studio'
import { assetContentUrl } from '@/lib/editor/services'

export async function transcriptFile(file: File) {
  if (file.size > 8 * 1024 * 1024) throw new Error('Choose a transcript smaller than 8 MB.')
  if (/\.pdf$/i.test(file.name)) {
    const pdf = await import('pdfjs-dist')
    pdf.GlobalWorkerOptions.workerSrc = new URL(
      'pdfjs-dist/build/pdf.worker.min.mjs',
      import.meta.url
    ).toString()
    const loader = pdf.getDocument({ data: await file.arrayBuffer() })
    try {
      const doc = await loader.promise
      if (doc.numPages > 100) throw new Error('Choose a PDF of 100 pages or fewer.')
      const lines: string[] = []
      for (let n = 1; n <= doc.numPages; n++) {
        const content = await (await doc.getPage(n)).getTextContent()
        lines.push(content.items.map((i) => ('str' in i ? i.str : '')).join(' '))
      }
      return lines.join('\n')
    } finally {
      await loader.destroy()
    }
  }
  if (/\.docx$/i.test(file.name)) {
    const zip = (await import('jszip')).default
    const doc = (await zip.loadAsync(file)).file('word/document.xml')
    if (!doc) throw new Error('Cannot find the Word document text.')
    const xml = await new Promise<string>((resolve, reject) => {
      const stream = (
          doc as typeof doc & {
            internalStream(type: 'uint8array'): import('jszip').JSZipStreamHelper<Uint8Array>
          }
        ).internalStream('uint8array'),
        decoder = new TextDecoder()
      let total = 0,
        text = ''
      stream
        .on('data', (chunk) => {
          total += chunk.length
          if (total > 8 * 1024 * 1024) {
            stream.pause()
            reject(new Error('Document text is too large.'))
            return
          }
          text += decoder.decode(chunk, { stream: true })
        })
        .on('error', reject)
        .on('end', () => resolve(text + decoder.decode()))
        .resume()
    })
    const tree = new DOMParser().parseFromString(xml, 'application/xml')
    return Array.from(tree.getElementsByTagNameNS('*', 'p'), (n) => n.textContent).join('\n')
  }
  if (!/\.(txt|srt|vtt)$/i.test(file.name)) throw new Error('Choose TXT, SRT, VTT, DOCX or PDF.')
  return file.text()
}

export async function sourceDescription(assetId: string, signal: AbortSignal) {
  return z.object({ altText: z.string().trim().min(1) }).parse(
    await call('/api/v1/assets/' + encodeURIComponent(assetId) + '/describe', {
      method: 'POST',
      signal,
    })
  ).altText
}

export async function sourceTranscript(assetId: string, signal: AbortSignal) {
  const response = await fetch(assetContentUrl(assetId), { signal })
  if (!response.ok) throw new Error('Unable to load the attached video.')
  const max = 256 * 1024 * 1024
  const tooLarge = new Error('For videos over 256 MB, import a transcript instead.')
  if (!response.body) throw new Error('The video is empty.')
  if (Number(response.headers.get('content-length')) > max) {
    await response.body.cancel()
    throw tooLarge
  }
  let size = 0
  const limited = response.body.pipeThrough(
    new TransformStream<Uint8Array, Uint8Array>({
      transform(chunk, controller) {
        size += chunk.byteLength
        if (size > max) throw tooLarge
        controller.enqueue(chunk)
      },
    }),
    { signal }
  )
  const blob = await new Response(limited, {
    headers: { 'Content-Type': response.headers.get('content-type') || 'video/mp4' },
  }).blob()
  const media = document.createElement('video')
  const url = URL.createObjectURL(blob)
  try {
    const durationMs = await new Promise<number>((resolve, reject) => {
      const timeout = AbortSignal.any([signal, AbortSignal.timeout(15000)])
      timeout.throwIfAborted()
      timeout.addEventListener(
        'abort',
        () => reject(new Error('Video metadata unavailable. Import a transcript instead.')),
        { once: true }
      )
      media.onloadedmetadata = () => resolve(Math.round(media.duration * 1000))
      media.onerror = () =>
        reject(new Error('This video cannot be read. Import a transcript instead.'))
      media.preload = 'metadata'
      media.src = url
    })
    if (!Number.isFinite(durationMs) || durationMs < 1000 || durationMs > 300000)
      throw new Error(
        'Transcription supports videos from one second to five minutes. Import a transcript for other lengths.'
      )
    const { extractAudioForTranscription } = await import('@/lib/video-studio/ffmpeg-processor')
    const { audio, mediaType } = await extractAudioForTranscription(
      new File([blob], 'video.' + (blob.type.includes('webm') ? 'webm' : 'mp4'), {
        type: blob.type,
      }),
      300,
      signal
    )
    const encoded = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result).split(',')[1])
      reader.onerror = () => reject(new Error('Unable to encode audio.'))
      reader.readAsDataURL(audio)
    })
    const result = videoTranscribeOutputSchema.parse(
      await call('/api/v1/video/transcribe', {
        method: 'POST',
        signal,
        body: { audio: encoded, mediaType, durationMs },
      })
    )
    return (
      result.items
        .map((item) => new Date(item.start).toISOString().slice(11, 19) + ' ' + item.text)
        .join('\n') || result.transcript
    )
  } finally {
    media.removeAttribute('src')
    media.load()
    URL.revokeObjectURL(url)
  }
}
