'use client'

import { useCallback, useEffect, useRef, useState } from 'react'
import { captureStage, nextPaint } from '@/lib/render/capture'
import type { RenderRequest, RenderResponse } from '@/lib/render/protocol'
import { StageRenderer } from './StageRenderer'
import { assertStageReady } from '@/lib/render/stage-checks'

type RenderJob = Extract<RenderRequest, { type: 'render' }>

function post(message: RenderResponse) {
  window.parent.postMessage(message, window.location.origin)
}

/**
 * The editor's stage in a frame of its own, rendering documents the editor
 * sends one at a time. Its stores are separate from the editor's, so
 * previews and batch renders never touch the design being edited.
 */
export function LocalRenderHost({ print = false }: { print?: boolean } = {}) {
  const queue = useRef<RenderJob[]>([])
  const current = useRef<RenderJob | null>(null)
  const [job, setJob] = useState<RenderJob | null>(null)
  const [flattened, setFlattened] = useState<{ id: string; blob: Blob } | null>(null)
  const flattenedImgRef = useRef<HTMLImageElement | null>(null)

  // Queue work happens outside state updaters: React may run an updater
  // twice, which would take two jobs off the queue and drop one.
  const pump = useCallback(() => {
    if (current.current) return
    current.current = queue.current.shift() ?? null
    setJob(current.current)
  }, [])

  useEffect(() => {
    const onMessage = (event: MessageEvent<RenderRequest>) => {
      if (event.origin !== window.location.origin || event.source !== window.parent) return
      const message = event.data
      if (message.type === 'ping') {
        post({ type: 'ready' })
        return
      }
      if (message.type === 'cancel') {
        queue.current = queue.current.filter((queued) => queued.id !== message.id)
        return
      }
      if (message.type !== 'render') return
      queue.current.push(message)
      pump()
    }
    window.addEventListener('message', onMessage)
    post({ type: 'ready' })
    return () => window.removeEventListener('message', onMessage)
  }, [pump])

  const handleReady = useCallback(async () => {
    if (!job) return
    try {
      if (job.output.strict) await assertStageReady()
      // A print frame keeps one document on screen for the page it fills.
      if (print && job.hold) {
        if (job.raster) {
          const capture = await captureStage({ ...job.output, format: 'png', scale: 2 })
          setFlattened({ id: job.id, blob: capture.blob })
          setJob(null)
          return
        }
        post({ type: 'drawn', id: job.id })
        return
      }
      const capture = await captureStage(job.output)
      post({ type: 'result', id: job.id, ...capture })
    } catch (error) {
      post({ type: 'error', id: job.id, message: error instanceof Error ? error.message : 'Render failed.' })
    }
    current.current = null
    pump()
  }, [job, pump, print])

  useEffect(() => {
    if (!flattened) return
    let cancelled = false
    const url = URL.createObjectURL(flattened.blob)
    const img = flattenedImgRef.current
    void (async () => {
      try {
        if (img) {
          await new Promise<void>((resolve, reject) => {
            const onLoad = () => {
              img.removeEventListener('load', onLoad)
              img.removeEventListener('error', onError)
              resolve()
            }
            const onError = () => {
              img.removeEventListener('load', onLoad)
              img.removeEventListener('error', onError)
              reject(new Error('Failed to load flattened redaction image.'))
            }
            img.addEventListener('load', onLoad)
            img.addEventListener('error', onError)
            img.src = url
            if (img.complete && img.naturalWidth > 0) {
              onLoad()
            }
          })
          if (typeof img.decode === 'function') {
            await img.decode()
          }
        }
        await nextPaint()
        if (!cancelled) {
          post({ type: 'drawn', id: flattened.id })
        }
      } catch (error) {
        if (!cancelled) {
          post({
            type: 'error',
            id: flattened.id,
            message: error instanceof Error ? error.message : 'Failed to render flattened image.',
          })
        }
      }
    })()
    return () => {
      cancelled = true
      if (img) img.removeAttribute('src')
      URL.revokeObjectURL(url)
    }
  }, [flattened])

  if (print)
    return (
      <main
        data-canvas-viewport
        data-print-frame
        className="flex h-screen w-screen items-center justify-center overflow-hidden"
      >
        {/* The whole frame is printed: nothing but the stage may draw (consent banner, toasts). */}
        <style>{`body *:not(:has([data-print-frame])):not([data-print-frame]):not([data-print-frame] *) { display: none !important; }`}</style>
        {flattened ? (
          <img ref={flattenedImgRef} alt="" className="h-screen w-screen" />
        ) : job ? (
          <StageRenderer
            key={job.id}
            document={job.document}
            sources={job.sources}
            onReady={handleReady}
            time={job.time}
          />
        ) : null}
      </main>
    )

  return (
    <main data-canvas-viewport className="ph-no-capture mx-auto flex h-[1048px] max-h-screen max-w-[1072px] items-center justify-center overflow-hidden bg-transparent p-6">
      {job ? (
        <StageRenderer
          key={job.id}
          document={job.document}
          sources={job.sources}
          onReady={handleReady}
          time={job.time}
        />
      ) : null}
    </main>
  )
}
