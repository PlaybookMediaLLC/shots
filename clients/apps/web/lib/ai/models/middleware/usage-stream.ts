import type { UsageOutcome } from './usage'

export interface TerminalObservation {
  readonly outcome: UsageOutcome
  readonly usage?: unknown
  readonly finishReason?: unknown
  /** The finish part's provider metadata, e.g. OpenRouter's reported cost. */
  readonly providerMetadata?: unknown
  /** Total output characters streamed (text, reasoning, tool deltas) before termination. */
  readonly outputChars?: number
  /** Number of non-empty output chunks emitted before termination. */
  readonly emittedChunks?: number
}

interface StreamPart {
  readonly type: string
  readonly usage?: unknown
  readonly finishReason?: unknown
  readonly error?: unknown
  readonly providerMetadata?: unknown
  readonly delta?: unknown
  readonly textDelta?: unknown
  readonly input?: unknown
}

interface StreamTapState {
  readonly reader: StreamReader<StreamPart>
  readonly report: (terminal: TerminalObservation) => void
  latestUsage?: unknown
  cancelled: boolean
  released: boolean
  reported: boolean
  outputChars: number
  emittedChunks: number
}

interface StreamReader<T> {
  cancel(reason?: unknown): Promise<void>
  read(): Promise<{ readonly done: boolean; readonly value?: T }>
  releaseLock(): void
}

export const usageFromError = (error: unknown): unknown => {
  if (!error || typeof error !== 'object') {
    return undefined
  }
  const record = error as Record<string, unknown>
  const data = record.data
  if (record.usage !== undefined) {
    return record.usage
  }
  if (data && typeof data === 'object' && 'usage' in data) {
    return (data as { usage?: unknown }).usage
  }
  return 'inputTokens' in record || 'promptTokens' in record ? record : undefined
}

export const errorOutcome = (error: unknown): UsageOutcome => {
  const identity = error as { code?: unknown; name?: unknown } | undefined
  return identity?.name === 'AbortError' || identity?.code === 'ABORT_ERR' ? 'abort' : 'error'
}

const emitTerminal = (
  state: StreamTapState,
  terminal: Omit<TerminalObservation, 'outputChars' | 'emittedChunks'>
): void => {
  if (state.reported) {
    return
  }
  state.reported = true
  state.report({
    ...terminal,
    outputChars: state.outputChars,
    emittedChunks: state.emittedChunks,
  })
}

const releaseReader = (state: StreamTapState): void => {
  if (state.released) {
    return
  }
  state.released = true
  state.reader.releaseLock()
}

const closeStream = (
  state: StreamTapState,
  controller: ReadableStreamDefaultController<StreamPart>
): void => {
  emitTerminal(state, { outcome: 'error', usage: state.latestUsage })
  releaseReader(state)
  if (!state.cancelled) {
    controller.close()
  }
}

const recordOutputPart = (state: StreamTapState, part: StreamPart): void => {
  let chars = 0
  if (
    part.type === 'text-delta' ||
    part.type === 'reasoning-delta' ||
    part.type === 'tool-input-delta'
  ) {
    if (typeof part.delta === 'string') {
      chars = part.delta.length
    } else if (typeof part.textDelta === 'string') {
      chars = part.textDelta.length
    }
  } else if (part.type === 'tool-call' && typeof part.input === 'string') {
    chars = part.input.length
  }
  if (chars > 0) {
    state.outputChars += chars
    state.emittedChunks += 1
  }
}

const reportPart = (state: StreamTapState, part: StreamPart): void => {
  recordOutputPart(state, part)
  state.latestUsage = part.usage ?? usageFromError(part.error) ?? state.latestUsage
  if (part.type === 'finish') {
    emitTerminal(state, {
      outcome: 'finish',
      usage: state.latestUsage,
      finishReason: part.finishReason,
      providerMetadata: part.providerMetadata,
    })
  } else if (part.type === 'error') {
    emitTerminal(state, { outcome: errorOutcome(part.error), usage: state.latestUsage })
  }
}

const reportReadError = (
  state: StreamTapState,
  controller: ReadableStreamDefaultController<StreamPart>,
  error: unknown
): void => {
  emitTerminal(state, {
    outcome: errorOutcome(error),
    usage: usageFromError(error) ?? state.latestUsage,
  })
  releaseReader(state)
  if (!state.cancelled) {
    controller.error(error)
  }
}

const forwardNextPart = async (
  state: StreamTapState,
  controller: ReadableStreamDefaultController<StreamPart>
): Promise<void> => {
  try {
    const result = await state.reader.read()
    if (result.done || !result.value) {
      closeStream(state, controller)
      return
    }
    reportPart(state, result.value)
    controller.enqueue(result.value)
  } catch (error) {
    reportReadError(state, controller, error)
  }
}

const cancelStream = async (state: StreamTapState, reason: unknown): Promise<void> => {
  state.cancelled = true
  emitTerminal(state, {
    outcome: 'cancel',
    usage: usageFromError(reason) ?? state.latestUsage,
  })
  try {
    await state.reader.cancel(reason)
  } finally {
    releaseReader(state)
  }
}

export const tapStreamUsage = (
  stream: ReadableStream<StreamPart>,
  report: (terminal: TerminalObservation) => void
): ReadableStream<StreamPart> => {
  const state: StreamTapState = {
    reader: stream.getReader(),
    report,
    cancelled: false,
    released: false,
    reported: false,
    outputChars: 0,
    emittedChunks: 0,
  }
  return new ReadableStream({
    pull: (controller) => forwardNextPart(state, controller),
    cancel: (reason) => cancelStream(state, reason),
  })
}
