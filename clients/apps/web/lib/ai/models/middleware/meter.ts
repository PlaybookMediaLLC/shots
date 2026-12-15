/** Charges every model call to the AI credit meter. */

import type { LanguageModelMiddleware } from 'ai'
import { callCostUsd, tokenCostUsd } from '@/lib/ai/metering/pricing'
import { toOpenRouterModelId } from '../provider'
import { tapStreamUsage } from './usage-stream'

/** Conservative minimum prompt token floor when a stream aborts before reporting usage. */
const ABORT_PROMPT_TOKEN_FLOOR = 256

/**
 * The meter a model charges. The registry injects the server's credit meter;
 * tests inject a fake.
 */
export type ModelCallMeter = {
  /**
   * Admits one call, or rejects when it must not start: no metered action, or
   * no credits left. Resolves to the function that records what the call cost
   * in US dollars, which never throws.
   */
  admit(): Promise<(costUsd: number) => Promise<void>>
}

function estimatePromptChars(prompt: unknown): number {
  if (!Array.isArray(prompt)) return 0
  let total = 0
  for (const message of prompt) {
    if (!message || typeof message !== 'object') continue
    const content = (message as { content?: unknown }).content
    if (typeof content === 'string') {
      total += content.length
    } else if (Array.isArray(content)) {
      for (const part of content) {
        if (!part || typeof part !== 'object') continue
        const record = part as Record<string, unknown>
        if (typeof record.text === 'string') total += record.text.length
        else if (typeof record.input === 'string') total += record.input.length
      }
    }
  }
  return total
}

/**
 * Builds middleware that admits each call through the meter and records what
 * it cost. A refused call never reaches the provider; a finished call is
 * always recorded, even when it is the one that crosses the limit.
 */
export function createMeterMiddleware(
  modelId: string,
  meter: ModelCallMeter
): LanguageModelMiddleware {
  const priceId = toOpenRouterModelId(modelId)
  return {
    specificationVersion: 'v4',
    wrapGenerate: async ({ doGenerate }) => {
      const record = await meter.admit()
      const result = await doGenerate()
      await record(callCostUsd(priceId, result.usage, result.providerMetadata))
      return result
    },
    wrapStream: async ({ doStream, params }) => {
      const record = await meter.admit()
      const result = await doStream()
      const promptChars = estimatePromptChars((params as { prompt?: unknown } | undefined)?.prompt)
      let reported = false
      const stream = tapStreamUsage(
        result.stream as unknown as Parameters<typeof tapStreamUsage>[0],
        (terminal) => {
          if (reported) return
          reported = true
          const cost =
            terminal.usage !== undefined || terminal.providerMetadata !== undefined
              ? callCostUsd(priceId, terminal.usage, terminal.providerMetadata)
              : 0
          if (cost > 0) {
            void record(cost)
            return
          }
          // Mid-stream cancel/abort/error or missing/zero usage after output chunks were
          // emitted: charge a conservative fallback from streamed output + prompt tokens
          // so aborts or zero-usage finishes cannot produce free generations.
          const outputChars = terminal.outputChars ?? 0
          const emittedChunks = terminal.emittedChunks ?? 0
          if (emittedChunks > 0 && outputChars > 0) {
            const estimatedOutputTokens = Math.max(1, Math.ceil(outputChars / 4))
            const estimatedInputTokens = Math.max(
              ABORT_PROMPT_TOKEN_FLOOR,
              Math.ceil(promptChars / 4)
            )
            void record(
              tokenCostUsd(priceId, {
                cacheRead: 0,
                cacheWrite: 0,
                input: estimatedInputTokens,
                output: estimatedOutputTokens,
              })
            )
            return
          }
          if (terminal.usage !== undefined || terminal.providerMetadata !== undefined) {
            void record(cost)
          }
        }
      )
      return { ...result, stream: stream as unknown as typeof result.stream }
    },
  }
}
