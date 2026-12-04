'use client'

import { useState } from 'react'
import { CheckIcon, PublishIcon } from '@/components/platform-shell/icons'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** Public email subscribe card on a social set's /p/[slug] creator hub. */
export function PublicSubscribeForm({ name, slug }: { name: string; slug: string }) {
  const [email, setEmail] = useState('')
  const [subscriberName, setSubscriberName] = useState('')
  const [busy, setBusy] = useState(false)
  const [subscribed, setSubscribed] = useState(false)
  const [errorMessage, setErrorMessage] = useState('')

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    if (busy || !email.trim()) return
    setBusy(true)
    setErrorMessage('')
    try {
      const res = await fetch(`/api/public/profiles/${encodeURIComponent(slug)}/subscribe`, {
        body: JSON.stringify({
          email: email.trim(),
          ...(subscriberName.trim() ? { name: subscriberName.trim() } : {}),
        }),
        headers: { 'Content-Type': 'application/json' },
        method: 'POST',
      })
      if (!res.ok) {
        const data = (await res.json().catch(() => null)) as { error?: string } | null
        setErrorMessage(data?.error ?? 'Could not subscribe right now.')
        return
      }
      setSubscribed(true)
      setEmail('')
      setSubscriberName('')
    } catch {
      setErrorMessage('Network error while subscribing.')
    } finally {
      setBusy(false)
    }
  }

  if (subscribed) {
    return (
      <div
        aria-live="polite"
        className="flex items-center gap-3 rounded-[14.4px] border border-emerald-500/30 bg-emerald-500/10 px-5 py-4 text-sm text-emerald-800 dark:text-emerald-200"
        role="status"
      >
        <CheckIcon aria-hidden="true" className="size-4 shrink-0" />
        <span>You&apos;re subscribed to release updates from {name}.</span>
      </div>
    )
  }

  return (
    <form
      className="flex flex-col gap-4 rounded-[14.4px] border border-border bg-card p-5"
      onSubmit={submit}
    >
      <div>
        <h2 className="text-base font-semibold text-foreground">Get release updates by email</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          Follow {name}&apos;s changelog and shipping notes straight in your inbox. One-click
          unsubscribe anytime.
        </p>
      </div>
      <div className="grid gap-3 sm:grid-cols-12 sm:items-end">
        <div className="grid gap-1.5 sm:col-span-5">
          <Label className="text-xs text-muted-foreground" htmlFor="public-sub-email">
            Email
          </Label>
          <Input
            id="public-sub-email"
            onChange={(e) => setEmail(e.target.value)}
            placeholder="you@company.com"
            required
            type="email"
            value={email}
          />
        </div>
        <div className="grid gap-1.5 sm:col-span-4">
          <Label className="text-xs text-muted-foreground" htmlFor="public-sub-name">
            Name (optional)
          </Label>
          <Input
            id="public-sub-name"
            onChange={(e) => setSubscriberName(e.target.value)}
            placeholder="Alex"
            value={subscriberName}
          />
        </div>
        <div className="sm:col-span-3">
          <Button className="w-full" disabled={busy || !email.trim()} type="submit">
            <PublishIcon aria-hidden="true" className="size-4" />
            {busy ? 'Joining…' : 'Subscribe'}
          </Button>
        </div>
      </div>
      {errorMessage ? (
        <p className="text-xs text-destructive" role="alert">
          {errorMessage}
        </p>
      ) : null}
    </form>
  )
}
