'use client'

import * as React from 'react'
import type { PlateEditor } from '@shots/platejs-editor/platejs/react'
import type { Value } from '@shots/platejs-editor/platejs'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { postRanges } from '@/components/drafts/thread'
import { draftPlainText, serializeDraft } from '@/lib/content-drafts/serialize'
import { bodyPosts } from '@/lib/write/versions'
import { splitThread } from '@/lib/write/split-thread'
import type { DraftChannel, PlateBody, VersionOptions } from '@/lib/write/document'

export function replacePostBody(editor: PlateEditor, body: PlateBody) {
  editor.tf.withNewBatch(() =>
    editor.tf.withoutNormalizing(() => {
      for (let index = editor.children.length - 1; index >= 0; index--)
        editor.tf.removeNodes({ at: [index] })
      editor.tf.insertNodes(body as Value, { at: [0] })
    })
  )
  editor.tf.select(editor.api.end([]))
  editor.tf.focus()
}

/** Explicit, undoable thread creation using the version's persisted length preference. */
export function ThreadTools({
  editor,
  channel,
  limit,
  options,
  onChange,
  pasted,
  onSplit,
}: {
  editor: React.RefObject<PlateEditor | null>
  channel: DraftChannel
  limit: number
  options: VersionOptions
  onChange: (options: VersionOptions) => void
  pasted?: boolean
  onSplit?: () => void
}) {
  const maxLength = Math.min(options.splitLimit ?? limit, limit)
  // A split on paste is shown first: where each post breaks, before anything changes.
  const [preview, setPreview] = React.useState<PlateBody | null>(null)
  const source = React.useRef('')
  const [length, setLength] = React.useState(String(maxLength))
  const [proposed, setProposed] = React.useState(maxLength)
  const valid = Number.isInteger(Number(length)) && Number(length) >= 25 && Number(length) <= limit
  const snapshot = React.useCallback(
    () => JSON.stringify([channel, options.numbering, editor.current?.children]),
    [channel, options.numbering, editor]
  )
  const apply = React.useCallback(
    (body: PlateBody) => {
      const current = editor.current
      if (!current) return
      if (source.current !== snapshot()) {
        toast.error('The post changed. Review a fresh split before applying it.')
        return
      }
      try {
        replacePostBody(current, body)
        onSplit?.()
        toast.success(`Thread created with ${bodyPosts(body).length} posts.`)
      } catch (error) {
        toast.error(error instanceof Error ? error.message : 'The text could not be split.')
      }
    },
    [editor, onSplit, snapshot]
  )
  const split = React.useCallback(
    (size = maxLength): PlateBody | null => {
      const current = editor.current
      if (!current) return null
      try {
        const body = splitThread(current.children as PlateBody, channel, size, options.numbering)
        source.current = snapshot()
        return body
      } catch (error) {
        toast.error(error instanceof Error ? error.message : 'The text could not be split.')
        return null
      }
    },
    [editor, channel, maxLength, options.numbering, snapshot]
  )
  const performSplit = (size = maxLength) => {
    const body = split(size)
    if (!body) return
    if (bodyPosts(body).length <= postRanges(editor.current?.children ?? []).length) {
      toast.info('No split needed. Each post already fits the chosen length.')
      return
    }
    setLength(String(size))
    setProposed(size)
    setPreview(body)
  }
  const lastPaste = React.useRef(false)
  React.useEffect(() => {
    if (!pasted) {
      lastPaste.current = false
      return
    }
    if (!options.splitOnPaste || lastPaste.current) return
    lastPaste.current = true
    // After Plate's synchronous paste transaction has finished.
    window.setTimeout(() => {
      const body = split()
      const before = postRanges((editor.current?.children ?? []) as Value).length
      if (body && bodyPosts(body).length > before) {
        setLength(String(maxLength))
        setProposed(maxLength)
        setPreview(body)
      }
    }, 0)
  }, [editor, pasted, options.splitOnPaste, split, maxLength])
  const posts = preview ? serializeDraft(preview, channel).posts : []
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-border px-4 py-3 text-ui">
      {pasted ? (
        <p className="w-full text-muted-foreground" role="status">
          Pasted content is ready. Make thread splits it at your chosen length while keeping its
          formatting and links.
        </p>
      ) : null}
      <Label className="flex items-center gap-2 text-xs font-normal text-muted-foreground">
        Characters per post
        <Input
          aria-label="Characters per post"
          className="h-7 w-24"
          type="number"
          min={25}
          max={limit}
          value={maxLength}
          onChange={(event) => {
            const value = Number(event.target.value)
            if (Number.isInteger(value) && value >= 25 && value <= limit)
              onChange({ ...options, splitLimit: value })
          }}
        />
      </Label>
      <Label className="flex items-center gap-2 text-xs font-normal text-muted-foreground">
        <Checkbox
          checked={options.splitOnPaste ?? false}
          onCheckedChange={(checked) => onChange({ ...options, splitOnPaste: checked === true })}
        />
        Split automatically on paste
      </Label>
      <Button
        className="h-8 rounded-md px-3 text-ui"
        size={null}
        variant="outline"
        onClick={() => {
          performSplit()
        }}
      >
        Make thread
      </Button>
      <Dialog
        onOpenChange={(open) => {
          if (open) return
          setPreview(null)
          onSplit?.()
        }}
        open={preview !== null}
      >
        <DialogContent className="max-w-lg" data-testid="split-preview">
          <DialogHeader>
            <DialogTitle>Split into {posts.length} posts?</DialogTitle>
            <DialogDescription>
              Check each post and adjust the length if needed. Nothing changes until you split.
            </DialogDescription>
          </DialogHeader>
          <Label>
            Adjust characters per post
            <Input
              type="number"
              min={25}
              max={limit}
              value={length}
              aria-invalid={!valid}
              aria-describedby="split-length-status"
              onChange={(event) => setLength(event.target.value)}
            />
          </Label>
          <p id="split-length-status" role="status" className="text-xs">
            {!valid
              ? `Choose a whole number from 25 to ${limit}.`
              : Number(length) !== proposed
                ? 'Update the preview to use this length.'
                : `Preview at ${proposed} characters.`}
          </p>
          <Button variant="outline" disabled={!valid} onClick={() => performSplit(Number(length))}>
            Update preview
          </Button>
          <ol className="grid max-h-[50dvh] gap-2 overflow-y-auto">
            {posts.map((post, index) => (
              <li className="grid gap-1 rounded-lg border border-border p-3" key={index}>
                <p className="text-caption text-muted-foreground">
                  Post {index + 1} · {post.length} / {limit}
                </p>
                <p className="whitespace-pre-wrap text-ui text-foreground">{post.caption}</p>
              </li>
            ))}
          </ol>
          <DialogFooter>
            <Button
              onClick={() => {
                setPreview(null)
                onSplit?.()
              }}
              type="button"
              variant="outline"
            >
              Keep as one post
            </Button>
            <Button
              disabled={
                !valid ||
                proposed !== Number(length) ||
                posts.length <= postRanges(editor.current?.children ?? []).length
              }
              onClick={() => {
                if (preview) apply(preview)
                setPreview(null)
              }}
              type="button"
            >
              Split into {posts.length} posts
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Button
        className="h-8 rounded-md px-3 text-ui"
        size={null}
        variant="ghost"
        onClick={async () => {
          const current = editor.current
          if (!current) return
          try {
            const text = draftPlainText(current.children)
            await navigator.clipboard.writeText(text)
            toast.success('Text copied.')
          } catch {
            toast.error('Copy failed. Select the text and copy it using your keyboard.')
          }
        }}
      >
        Copy text
      </Button>
    </div>
  )
}
