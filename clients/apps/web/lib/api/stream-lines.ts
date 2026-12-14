import { z } from 'zod'
import { assistantStreamLineSchema } from '@/lib/api/contracts/ai'
import { openUiEmailStreamLineSchema } from '@/lib/api/contracts/openui'

/** Any newline-delimited stream payload emitted by Shots AI routes. */
const streamLineSchema = z.union([assistantStreamLineSchema, openUiEmailStreamLineSchema])

/** Sends one line to the browser. */
const sendSchema = z.custom<(line: z.infer<typeof streamLineSchema>) => void>()

/** A byte stream of lines; writing after the browser leaves does nothing. */
function lineStream(onCancel: () => void) {
  const encoder = new TextEncoder()
  let sink!: ReadableStreamDefaultController<Uint8Array>
  let open = true
  const body = new ReadableStream<Uint8Array>({
    start: (controller) => {
      sink = controller
    },
    cancel: () => {
      open = false
      onCancel()
    },
  })
  return {
    body,
    close: () => {
      if (open) sink.close()
      open = false
    },
    write: (line: z.infer<typeof streamLineSchema>) => {
      if (open) sink.enqueue(encoder.encode(`${JSON.stringify(line)}\n`))
    },
  }
}

function errorStatus(error: unknown): number | undefined {
  if (!error || typeof error !== 'object') return undefined
  const record = error as { status?: unknown; statusCode?: unknown }
  if (typeof record.statusCode === 'number') return record.statusCode
  if (typeof record.status === 'number') return record.status
  return undefined
}

function streamFailureDetails(error: unknown) {
  const statusCode = errorStatus(error)
  const name = error instanceof Error ? error.name : 'unknown'
  const message =
    error instanceof Error && error.name === 'AssistantRefusal'
      ? error.message
      : error instanceof Error && error.name === 'WorkspaceQuotaError'
        ? 'You have used all AI credits for this period. Add credits in Billing to continue.'
        : statusCode === 429
          ? 'Too many AI requests right now. Wait a minute and try again.'
          : statusCode === 401 || statusCode === 403
            ? 'Your session or workspace permissions do not allow this AI action.'
            : 'The assistant stopped before it finished. Try again.'
  return { message, name, statusCode }
}

/**
 * Answer with the lines `run` sends, as newline-delimited JSON. A failure
 * before the first line rejects, so the route can still answer with a status;
 * a later one becomes the stream's last line. Cancelling the response body
 * aborts the `cancelSignal` passed to `run`.
 */
export async function streamLines(
  run: (send: z.infer<typeof sendSchema>, cancelSignal: AbortSignal) => Promise<void>
): Promise<Response> {
  const abortController = new AbortController()
  const lines = lineStream(() => {
    if (!abortController.signal.aborted) {
      abortController.abort(new DOMException('Client disconnected from stream.', 'AbortError'))
    }
  })
  const first = Promise.withResolvers<void>()
  let sent = false
  const send = (line: z.infer<typeof streamLineSchema>) => {
    sent = true
    lines.write(line)
    first.resolve()
  }
  const done = run(send, abortController.signal)
    .catch((error: unknown) => {
      if (!sent) throw error
      if (abortController.signal.aborted) return
      const { message, name, statusCode } = streamFailureDetails(error)
      console.error('Assistant turn failed mid-stream.', { name, statusCode })
      send({ error: message, type: 'error' })
    })
    .finally(lines.close)
  await Promise.race([first.promise, done])
  return new Response(lines.body, {
    headers: {
      'cache-control': 'no-store',
      'content-type': 'application/x-ndjson; charset=utf-8',
    },
  })
}
