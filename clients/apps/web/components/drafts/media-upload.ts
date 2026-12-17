import { PlaceholderPlugin } from '@shots/platejs-editor/@platejs/media/react'
import type { PlateEditor } from '@shots/platejs-editor/platejs/react'
import { maybeFillFilenameCaption } from '@/lib/write/media-operations'
import { caretPost, postRanges } from './thread'

/** One ordered selection, whether dropped, pasted or picked in a toolbar. */
export function insertMedia(
  editor: PlateEditor,
  files: FileList | readonly File[],
  useFilenameAsCaption: boolean
) {
  if (!files.length) return
  const picked = Array.from(files)
  maybeFillFilenameCaption(
    editor,
    picked.map(({ name, type }) => ({ fileName: name, mimeType: type })),
    useFilenameAsCaption
  )
  if (!editor.selection) editor.tf.select(editor.api.end([]))
  // Without an explicit start path Plate inserts every placeholder next to
  // the same caret. Its path cursor advances only when given an index.
  const end = postRanges(editor.children)[caretPost(editor) - 1]?.[1] ?? editor.children.length
  const transfer = new DataTransfer()
  for (const file of picked) transfer.items.add(file)
  editor.getTransforms(PlaceholderPlugin).insert.media(transfer.files, {
    at: [end],
    nextBlock: false,
    select: false,
  })
}
