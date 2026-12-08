'use client'

import * as React from 'react'
import { useTRPCClient } from '@/lib/trpc/react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

function ProjectNameForm({
  description,
  initialName,
  inputRef,
  label,
  maxLength,
  onOpenChange,
  onPendingChange,
  onSubmit,
  submitLabel,
  title,
}: {
  description?: string
  initialName: string
  inputRef: React.RefObject<HTMLInputElement | null>
  label: string
  maxLength: number
  onOpenChange: (open: boolean) => void
  onPendingChange: (pending: boolean) => void
  onSubmit: (name: string) => Promise<void>
  submitLabel: string
  title: string
}) {
  const client = useTRPCClient()
  const [duplicateConfirmed, setDuplicateConfirmed] = React.useState(false)
  const [name, setName] = React.useState(initialName)
  const [error, setError] = React.useState<string | null>(null)
  const [pending, setPending] = React.useState(false)
  const submitting = React.useRef(false)
  const inputId = React.useId()

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault()
    if (submitting.current) return
    const trimmed = name.trim()
    if (!trimmed) {
      setError('Enter a name.')
      return
    }
    if (trimmed.length > maxLength) {
      setError(`Use ${maxLength} characters or fewer.`)
      return
    }
    submitting.current = true
    setPending(true)
    onPendingChange(true)
    setError(null)
    try {
      if (label === 'Project name' && trimmed !== initialName && !duplicateConfirmed) {
        const page = await client.project.list.query({ search: trimmed, limit: 100 })
        if (page.items.some((project) => project.name.toLocaleLowerCase() === trimmed.toLocaleLowerCase())) {
          setDuplicateConfirmed(true)
          setError('A project with this name already exists. Choose another name or submit again to keep both.')
          return
        }
      }
      await onSubmit(trimmed)
      onOpenChange(false)
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : 'That did not work. Try again.')
    } finally {
      submitting.current = false
      setPending(false)
      onPendingChange(false)
    }
  }

  return (
    <form className="grid gap-4" onSubmit={handleSubmit}>
      <DialogHeader>
        <DialogTitle>{title}</DialogTitle>
        {description ? <DialogDescription>{description}</DialogDescription> : null}
      </DialogHeader>
      <div className="grid gap-2">
        <Label htmlFor={inputId}>{label}</Label>
        <Input
          aria-describedby={`${inputId}-limit${error ? ` ${inputId}-error` : ''}`}
          aria-invalid={Boolean(error)}
          id={inputId}
          maxLength={maxLength}
          onChange={(event) => {
            setName(event.target.value)
            setError(null)
            setDuplicateConfirmed(false)
          }}
          ref={inputRef}
          value={name}
        />
        <p className="text-xs text-muted-foreground" id={`${inputId}-limit`}>
          {name.length} / {maxLength} characters
        </p>
        {error ? (
          <p className="text-xs text-destructive" id={`${inputId}-error`} role="alert">
            {error}
          </p>
        ) : null}
      </div>
      <DialogFooter>
        <Button
          disabled={pending}
          onClick={() => onOpenChange(false)}
          type="button"
          variant="outline"
        >
          Cancel
        </Button>
        <Button disabled={pending} type="submit">
          {pending ? 'Saving…' : submitLabel}
        </Button>
      </DialogFooter>
    </form>
  )
}

/**
 * Ask for a name (a new project, a rename, a named version) and run `onSubmit`
 * with it. The dialog stays open with the error when the submit fails.
 */
export function ProjectNameDialog({
  description,
  initialName = '',
  label,
  maxLength,
  onOpenChange,
  onCloseAutoFocus,
  onSubmit,
  open,
  submitLabel,
  title,
}: {
  description?: string
  initialName?: string
  label: string
  maxLength: number
  onOpenChange: (open: boolean) => void
  onCloseAutoFocus?: (event: Event) => void
  onSubmit: (name: string) => Promise<void>
  open: boolean
  submitLabel: string
  title: string
}) {
  const [pending, setPending] = React.useState(false)
  const inputRef = React.useRef<HTMLInputElement>(null)

  return (
    <Dialog onOpenChange={pending ? undefined : onOpenChange} open={open}>
      <DialogContent
        className="sm:max-w-[420px]"
        onCloseAutoFocus={onCloseAutoFocus}
        onOpenAutoFocus={(event) => {
          event.preventDefault()
          inputRef.current?.focus()
          inputRef.current?.select()
        }}
      >
        {open ? (
          <ProjectNameForm
            description={description}
            initialName={initialName}
            inputRef={inputRef}
            label={label}
            maxLength={maxLength}
            onOpenChange={onOpenChange}
            onPendingChange={setPending}
            onSubmit={onSubmit}
            submitLabel={submitLabel}
            title={title}
          />
        ) : null}
      </DialogContent>
    </Dialog>
  )
}
