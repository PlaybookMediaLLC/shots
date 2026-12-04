'use client'

import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** Public email subscribe form on a social set's /p/[slug] creator hub. */
export function PublicSubscribeForm({ name, slug }: { name: string; slug: string }) {
  const [email, setEmail] = useState('')
  const [subscriberName, setSubscriberName] = useState('')
  const [busy, setBusy] = useState(false)
  const [status, setStatus] = useState<'idle' | 'done' | 'error'>('idle')
  const [errorMessage, setErrorMessage] = useState('')

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!email.trim()) return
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
        setStatus('error')
        return
      }
      setStatus('done')
      setEmail('')
      setSubscriberName('')
    } catch {
      setErrorMessage('Network error while subscribing.')
      setStatus('error')
    } finally {
      setBusy(false)
    }
  }

  if (status === 'done') {
    return (
      <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-4 text-sm text-emerald-800 dark:text-emerald-200">
        You&apos;re subscribed to updates from {name}.
      </div>
    )
  }

  return (
    <form className="grid gap-3 rounded-xl border border-border bg-card p-5" onSubmit={submit}>
      <div>
        <h2 className="text-base font-semibold text-foreground">Get release updates by email</h2>
        <p className="text-xs text-muted-foreground">
          Follow {name}&apos;s changelog and shipping notes directly in your inbox. Unsubscribe
          anytime.
        </p>
      </div>
      <div className="grid gap-2 sm:grid-cols-2">
        <div className="grid gap-1">
          <Label htmlFor="public-sub-email">Email</Label>
          <Input
            id="public-sub-email"
            onChange={(e) => setEmail(e.target.value)}
            placeholder="you@company.com"
            required
            type="email"
            value={email}
          />
        </div>
        <div className="grid gap-1">
          <Label htmlFor="public-sub-name">Name (optional)</Label>
          <Input
            id="public-sub-name"
            onChange={(e) => setSubscriberName(e.target.value)}
            placeholder="Alex"
            value={subscriberName}
          />
        </div>
      </div>
      {errorMessage ? (
        <p className="text-xs text-destructive" role="alert">
          {errorMessage}
        </p>
      ) : null}
      <div>
        <Button disabled={busy || !email.trim()} type="submit">
          {busy ? 'Subscribing…' : 'Subscribe'}
        </Button>
      </div>
    </form>
  )
}
