'use client'

import * as React from 'react'
import { toast } from 'sonner'
import type { PlateEditor } from '@shots/platejs-editor/platejs/react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { postRanges } from '@/components/drafts/thread'
import { call } from '@/lib/content-drafts/client'
import { assetContentUrl } from '@/lib/editor/services'
import { draftAssetNode, supportedDraftMedia } from '@/lib/platform/asset-handoff'
import { insertArrivedAttachments } from '@/lib/write/media-operations'

/**
 * The node an attached export becomes.
 *
 * The editor names the media type it rendered, which lets the composer check
 * each destination's formats the way an attachment from the Library is
 * checked. The type is a hint from the browser, so an unsupported or missing
 * one falls back to a plain image node and the backend decides at schedule
 * time, as it did before the hint existed.
 */
function returnedNode(assetId: string, mediaType: string) {
  return supportedDraftMedia(mediaType)
    ? draftAssetNode({ id: assetId, mediaType })
    : {
        type: 'img',
        assetId,
        url: assetContentUrl(assetId),
        children: [{ text: '' }],
      }
}

function destinations(editor: PlateEditor) {
  return postRanges(editor.children).map(([start, end], index) => {
    const id = editor.children[start].id
    return { id: typeof id === 'string' ? id : '', end, number: index + 1 }
  })
}

/** An export returned from the Shots editor, reviewed before it joins a post. */
export function MediaImportDialog({
  editor,
  returnedAsset,
  returnedType = '',
  onClose,
}: {
  editor: PlateEditor
  returnedAsset: string
  /** The media type the editor rendered, when it said so. */
  returnedType?: string
  onClose: () => void
}) {
  const posts = destinations(editor)
  const [postId, setPostId] = React.useState(() => posts[0]?.id ?? '')
  const [busy, setBusy] = React.useState(false)
  const selected = posts.some((post) => post.id && post.id === postId)
  const attach = async (button: HTMLButtonElement) => {
    setBusy(true)
    try {
      await call(`/api/v1/assets/${encodeURIComponent(returnedAsset)}/download-url`)
      if (!button.isConnected) return
      const destination = destinations(editor).find((post) => post.id && post.id === postId)
      if (!destination) {
        setPostId('')
        throw new Error('That post changed. Choose a destination again.')
      }
      insertArrivedAttachments(editor, destination.end, [returnedNode(returnedAsset, returnedType)])
      onClose()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'The media could not be loaded.')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto" data-testid="draft-media-tools">
        <DialogHeader>
          <DialogTitle>Review the framed export</DialogTitle>
        </DialogHeader>
        <img
          alt="Framed export"
          src={`${assetContentUrl(returnedAsset)}?variant=thumbnail`}
          className="max-h-40 object-contain"
        />
        {posts.length > 1 || !selected ? (
          <Label className="grid gap-1 text-sm">
            Destination post
            <Select value={selected ? postId : ''} onValueChange={setPostId} disabled={busy}>
              <SelectTrigger aria-label="Media destination post">
                <SelectValue placeholder="Choose a post" />
              </SelectTrigger>
              <SelectContent>
                {posts
                  .filter((post) => post.id)
                  .map(({ id, number }) => (
                    <SelectItem key={id} value={id}>
                      Post {number}
                    </SelectItem>
                  ))}
              </SelectContent>
            </Select>
          </Label>
        ) : null}
        <Button disabled={busy || !selected} onClick={(event) => void attach(event.currentTarget)}>
          {busy ? 'Attaching…' : 'Attach framed export'}
        </Button>
      </DialogContent>
    </Dialog>
  )
}
