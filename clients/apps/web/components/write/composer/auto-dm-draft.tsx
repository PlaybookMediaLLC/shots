'use client'
import * as React from 'react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import type { AutoDm } from '@/lib/write/document'

/**
 * Explicit unavailable notice for X Auto-DM. Previously allowed saving dead
 * settings that never fired on publish; now surfaces status honestly and lets
 * writers clear any legacy saved settings without creating new no-op configs.
 */
export function AutoDmDraft({
  value,
  onChange,
  readOnly,
}: {
  value?: AutoDm
  onChange: (value: AutoDm | undefined) => void
  readOnly: boolean
}) {
  const [open, setOpen] = React.useState(false)
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button
          disabled={readOnly}
          variant="outline"
          size="sm"
          className="h-8 rounded-md text-ui"
        >
          Auto-DM{value ? ' · legacy config (inactive)' : ' · unavailable'}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Auto-DM delivery is not active</DialogTitle>
          <DialogDescription>
            X Auto-DM delivery is disabled until X messaging scopes, consent records, and opt-out
            processing are activated. Use Auto-Plug or your Public Profile email signup form to
            capture leads safely today.
          </DialogDescription>
        </DialogHeader>
        {value ? (
          <div className="grid gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-800 dark:text-amber-200">
            <p className="font-medium">Legacy prepared message (will not send):</p>
            <p className="whitespace-pre-wrap">{value.message}</p>
          </div>
        ) : null}
        <DialogFooter>
          {value ? (
            <Button
              variant="outline"
              type="button"
              onClick={() => {
                onChange(undefined)
                setOpen(false)
              }}
            >
              Clear legacy settings
            </Button>
          ) : null}
          <Button type="button" onClick={() => setOpen(false)}>
            Got it
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
