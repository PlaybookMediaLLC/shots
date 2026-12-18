'use client'

import * as React from 'react'
import { OpenEditorTools } from './tool-session'
import { SparkleIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { TextBIcon } from '@phosphor-icons/react/dist/ssr/TextB'
import { TextItalicIcon } from '@phosphor-icons/react/dist/ssr/TextItalic'
import { KEYS } from '@shots/platejs-editor/platejs'
import {
  createPlatePlugin,
  useEditorRef,
  useMarkToolbarButtonState,
} from '@shots/platejs-editor/platejs/react'
import {
  CommentToolbarButton,
  FloatingToolbar,
  LinkToolbarButton,
  MarkToolbarButton,
  ToolbarButton,
  ToolbarGroup,
} from '@shots/platejs-editor/ui'
import { useKeys } from '../shortcuts'
import { useRefine } from './refine'

/** Bold and italic, filled while on. */
function Mark({
  label,
  nodeType,
  shortcut,
}: {
  label: string
  nodeType: string
  shortcut: string
}) {
  const { pressed } = useMarkToolbarButtonState({ nodeType })
  const Icon = nodeType === KEYS.bold ? TextBIcon : TextItalicIcon
  return (
    <MarkToolbarButton aria-label={label} nodeType={nodeType} tooltip={`${label} (${shortcut})`}>
      <Icon aria-hidden weight={pressed ? 'fill' : 'regular'} />
    </MarkToolbarButton>
  )
}

/**
 * The bar over selected text: Bold, Italic, Link, Ask AI and Comment. Ask AI
 * opens the editor's AI menu on the selection, as ⌘J does.
 */
function SelectionTools() {
  const editor = useEditorRef()
  const refine = useRefine()
  const tools = React.useContext(OpenEditorTools)
  const { mod } = useKeys()
  return (
    <FloatingToolbar aria-label="Selected text tools">
      <ToolbarGroup>
        <Mark label="Bold" nodeType={KEYS.bold} shortcut={`${mod}B`} />
        <Mark label="Italic" nodeType={KEYS.italic} shortcut={`${mod}I`} />
        <LinkToolbarButton aria-label="Link" tooltip={`Link (${mod}K)`} />
      </ToolbarGroup>
      <ToolbarGroup>
        {tools && refine ? (
          <ToolbarButton
            aria-label="Try openings"
            tooltip="Try alternative openings"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => tools('hook')}
          >
            Try openings
          </ToolbarButton>
        ) : null}
        {tools ? (
          <ToolbarButton
            aria-label="Formatting tools"
            tooltip="Text styles"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => tools('format')}
          >
            Aa
          </ToolbarButton>
        ) : null}
        {refine ? (
          <ToolbarButton
            aria-label="Ask AI about the selection"
            onClick={() => refine.open()}
            onMouseDown={(event) => event.preventDefault()}
            tooltip={`Ask AI (${mod}J)`}
          >
            <SparkleIcon aria-hidden className="text-primary" />
          </ToolbarButton>
        ) : null}
        {editor.plugins[KEYS.comment] ? <CommentToolbarButton aria-label="Comment" /> : null}
      </ToolbarGroup>
    </FloatingToolbar>
  )
}

/** Replaces the kit's document formatting bar in Write's editor. */
export const SelectionToolbarPlugin = createPlatePlugin({
  key: 'floating-toolbar',
  render: { afterEditable: () => <SelectionTools /> },
})
