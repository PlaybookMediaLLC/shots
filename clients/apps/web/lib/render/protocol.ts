import { getDesignAssetIds, type DesignDocument } from '@/lib/design/document'
import type { StageCapture, StageOutput } from './capture'

/** Messages between the editor and its render frame (`/render/local`). Same origin only. */
export type RenderRequest =
  | {
      type: 'render'
      id: string
      document: DesignDocument
      /** Maps `asset:` references to loadable URLs for this document without rewriting the schema. */
      sources?: Record<string, string>
      output: StageOutput
      /** Timeline position in milliseconds. */
      time?: number
      /** Keep the document drawn for printing instead of capturing it (print frames only). */
      hold?: boolean
      /** With `hold`: draw a flattened image instead of live layers, as redactions require. */
      raster?: boolean
    }
  | { type: 'cancel'; id: string }
  | { type: 'ping' }

export type RenderResponse =
  | { type: 'ready' }
  | ({ type: 'result'; id: string } & StageCapture)
  | { type: 'error'; id: string; message: string }
  /** A held document is drawn and stays on screen. */
  | { type: 'drawn'; id: string }

export const RENDER_FRAME_PATH = '/render/local'

/** Keep only the asset source entries referenced by a single document. */
export function pickDesignSources(
  document: DesignDocument,
  sources: Record<string, string>
): Record<string, string> {
  const picked: Record<string, string> = {}
  for (const assetId of getDesignAssetIds(document)) {
    const ref = `asset:${assetId}`
    if (ref in sources) picked[ref] = sources[ref]!
  }
  return picked
}
