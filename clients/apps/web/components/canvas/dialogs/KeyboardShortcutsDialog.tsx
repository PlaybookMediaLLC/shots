'use client'

import * as React from 'react'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@/components/ui/dialog'

interface ShortcutGroup {
  title: string
  shortcuts: { keys: string[]; description: string }[]
}

const shortcutGroups: ShortcutGroup[] = [
  {
    title: 'Canvas (when not editing text)',
    shortcuts: [
      { keys: ['⌘/Ctrl', 'K'], description: 'Search and commands' },
      { keys: ['Alt', '↑ / ↓'], description: 'Reorder selected layer' },
      { keys: ['Arrow keys'], description: 'Move selected layer 1 px' },
      { keys: ['Shift', 'Arrow keys'], description: 'Move selected layer 10 px' },
      { keys: ['⌘/Ctrl', 'V'], description: 'Paste image' },
      { keys: ['⌘/Ctrl', 'Z'], description: 'Undo' },
      { keys: ['⌘/Ctrl', 'Shift', 'Z'], description: 'Redo' },
      { keys: ['⌘/Ctrl', 'Y'], description: 'Redo (alternative)' },
      { keys: ['Delete / Backspace'], description: 'Delete selected item' },
      { keys: ['Esc'], description: 'Close dialog / Deselect / Exit crop' },
    ],
  },
]

export function KeyboardShortcutsDialog({
  open,
  onOpenChange,
  returnFocusRef,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  returnFocusRef: React.RefObject<HTMLButtonElement | null>
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="sm:max-w-md"
        onCloseAutoFocus={(event) => {
          // The menu item that opened the dialog unmounts on selection.
          if (!returnFocusRef.current?.isConnected) return
          event.preventDefault()
          returnFocusRef.current.focus()
        }}
      >
        <DialogHeader>
          <DialogTitle>Keyboard Shortcuts</DialogTitle>
          <DialogDescription>Boost your workflow with these shortcuts</DialogDescription>
        </DialogHeader>
        <div className="space-y-4 max-h-[60vh] overflow-y-auto pr-2">
          {shortcutGroups.map((group) => (
            <div key={group.title}>
              <h4 className="text-xs font-semibold text-muted-foreground uppercase tracking-wider mb-2">
                {group.title}
              </h4>
              <div className="space-y-1.5">
                {group.shortcuts.map((shortcut, i) => (
                  <div key={i} className="flex items-center justify-between py-1">
                    <span className="text-sm text-foreground/80">{shortcut.description}</span>
                    <div className="flex items-center gap-1">
                      {shortcut.keys.map((key, j) => (
                        <React.Fragment key={j}>
                          <kbd className="px-1.5 py-0.5 text-[0.625rem] font-medium bg-muted border border-border rounded shadow-sm text-muted-foreground">
                            {key}
                          </kbd>
                          {j < shortcut.keys.length - 1 && (
                            <span className="text-muted-foreground/40 text-xs">+</span>
                          )}
                        </React.Fragment>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      </DialogContent>
    </Dialog>
  )
}
