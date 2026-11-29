import type { VideoPlacementId } from './compatibility'
import type { VideoEditRecipe } from './recipe'
import { variantFingerprint } from './recipe'

/**
 * Resilient batch variant queue & Write Composer handoff state.
 *
 * Pure state/runner logic lives here so it can be thoroughly unit-tested
 * without a browser or FFmpeg WASM, while UI components drive it with the
 * real `processVideoVariant` executor and `saveExportToWorkspace`.
 */

export type BatchVariantStatus = 'pending' | 'running' | 'completed' | 'failed' | 'cancelled'

export interface BatchVariantTask {
  id: string
  label: string
  placementId?: VideoPlacementId
  clipLabel?: string
  fileName: string
  recipe: VideoEditRecipe
  fingerprint: string
  status: BatchVariantStatus
  progress: number
  reused: boolean
  error?: string
  /** Populated once saved to the workspace asset library. */
  savedAssetId?: string
  savedCoverAssetId?: string
  savedCaptionAssetId?: string
  savedCaptionLanguage?: string
  outputBytes?: number
  outputWidth?: number
  outputHeight?: number
  outputDurationMs?: number | null
  meetsTargetSize?: boolean
}

export interface BatchVariantExecutionResult {
  bytes: number
  width: number
  height: number
  durationMs: number | null
  meetsTargetSize: boolean
  blob?: Blob
}

export interface BatchRunOptions<TOutput extends BatchVariantExecutionResult> {
  tasks: readonly BatchVariantTask[]
  completedCache: Map<string, TOutput>
  execute: (
    task: BatchVariantTask,
    onProgress: (progress: number) => void,
    signal?: AbortSignal
  ) => Promise<TOutput>
  onUpdate?: (tasks: BatchVariantTask[], outputs: Map<string, TOutput>) => void
  signal?: AbortSignal
  /** When true, only items with status === 'failed' or 'pending' are run. */
  onlyIncomplete?: boolean
}

/** Build a batch task list from one source and selected variant plans, reusing fingerprints. */
export function createBatchTasks(
  sourceKey: string,
  specs: readonly {
    id: string
    label: string
    placementId?: VideoPlacementId
    clipLabel?: string
    fileName: string
    recipe: VideoEditRecipe
  }[],
  captionHash = ''
): BatchVariantTask[] {
  return specs.map((spec) => ({
    ...spec,
    fingerprint: variantFingerprint(sourceKey, spec.recipe, captionHash),
    status: 'pending',
    progress: 0,
    reused: false,
  }))
}

/**
 * Run a batch of video variants sequentially (matching single-threaded WASM engine lock):
 * - Reuses already completed outputs from `completedCache` by `fingerprint`
 * - Isolates failures per item so siblings still finish
 * - Supports retrying only failed/pending items via `onlyIncomplete: true`
 */
export async function runVideoBatch<TOutput extends BatchVariantExecutionResult>({
  tasks,
  completedCache,
  execute,
  onUpdate,
  signal,
  onlyIncomplete = false,
}: BatchRunOptions<TOutput>): Promise<{
  tasks: BatchVariantTask[]
  outputs: Map<string, TOutput>
}> {
  const nextTasks: BatchVariantTask[] = tasks.map((t) => ({ ...t }))
  const outputs = new Map<string, TOutput>()

  const notify = () => {
    onUpdate?.(
      nextTasks.map((t) => ({ ...t })),
      new Map(outputs)
    )
  }

  for (let i = 0; i < nextTasks.length; i++) {
    const task = nextTasks[i]
    if (onlyIncomplete && task.status === 'completed') {
      const cached = completedCache.get(task.fingerprint)
      if (cached) outputs.set(task.id, cached)
      continue
    }

    if (signal?.aborted) {
      task.status = 'cancelled'
      task.error = 'Cancelled.'
      notify()
      continue
    }

    // Reuse previously produced output for identical source + recipe + captions.
    const cached = completedCache.get(task.fingerprint)
    if (cached) {
      completedCache.delete(task.fingerprint)
      completedCache.set(task.fingerprint, cached)
      task.status = 'completed'
      task.progress = 1
      task.reused = true
      task.error = undefined
      task.outputBytes = cached.bytes
      task.outputWidth = cached.width
      task.outputHeight = cached.height
      task.outputDurationMs = cached.durationMs
      task.meetsTargetSize = cached.meetsTargetSize
      outputs.set(task.id, cached)
      notify()
      continue
    }

    task.status = 'running'
    task.progress = 0
    task.error = undefined
    task.reused = false
    notify()

    try {
      const result = await execute(
        task,
        (progress) => {
          task.progress = Math.max(0, Math.min(1, progress))
          notify()
        },
        signal
      )
      completedCache.delete(task.fingerprint)
      completedCache.set(task.fingerprint, result)
      while (completedCache.size > 12) {
        const oldest = completedCache.keys().next().value
        if (oldest === undefined) break
        completedCache.delete(oldest)
      }
      outputs.set(task.id, result)
      task.status = 'completed'
      task.progress = 1
      task.outputBytes = result.bytes
      task.outputWidth = result.width
      task.outputHeight = result.height
      task.outputDurationMs = result.durationMs
      task.meetsTargetSize = result.meetsTargetSize
    } catch (err) {
      if (signal?.aborted) {
        task.status = 'cancelled'
        task.error = 'Cancelled.'
      } else {
        task.status = 'failed'
        task.error = err instanceof Error ? err.message : 'Variant processing failed.'
      }
    }
    notify()
  }

  return { tasks: nextTasks, outputs }
}
