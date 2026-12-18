'use client'

import * as React from 'react'
import { toast } from 'sonner'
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import {
  createDraftQuoteContract,
  deleteDraftQuoteContract,
  listDraftQuotesContract,
} from '@/lib/api/contracts/draft-quotes'
import { call, draftsApi } from '@/lib/content-drafts/client'
import { contentDraftSchema } from '@/lib/api/contracts/content-drafts'
import { readWire } from '@/lib/plan/wire'
import type { WriteSet } from '../write-context'
import type { ComposerAccount } from './platforms'
import type { z } from 'zod'

type Quote = z.infer<typeof createDraftQuoteContract.output>

function accountName(set: WriteSet, account: ComposerAccount) {
  return `${set.name} · ${account.handle ? '@' + account.handle : (account.displayName ?? account.channel)}`
}

export function LinkedQuotes({
  draftId,
  source,
  sets,
  flush,
  canPublish,
  canCreate,
  requireApproval,
  pasted,
  onClearPaste,
}: {
  pasted: { id: string; text: string } | null
  onClearPaste: () => void
  draftId: string
  source: ComposerAccount
  sets: WriteSet[]
  flush: () => Promise<unknown>
  canPublish: boolean
  canCreate: boolean
  requireApproval: boolean
}) {
  const path = `/api/v1/content-drafts/${encodeURIComponent(draftId)}/cross-quotes`
  const [items, setItems] = React.useState<Quote[]>([])
  const [open, setOpen] = React.useState(false)
  const [reviewing, setReviewing] = React.useState<Quote | null>(null)
  const [external, setExternal] = React.useState<{
    id: string
    title: string
    account: ComposerAccount
  } | null>(null)
  const [loadingSource, setLoadingSource] = React.useState(false)
  const [caption, setCaption] = React.useState('')
  const [minutes, setMinutes] = React.useState('30')
  const [destination, setDestination] = React.useState('')
  const [error, setError] = React.useState('')
  const [confirmationError, setConfirmationError] = React.useState('')
  const [busy, setBusy] = React.useState(false)
  const [retry, setRetry] = React.useState(0)
  const pending = React.useRef<{ signature: string; key: string } | null>(null)
  const profiles = React.useMemo(
    () =>
      sets.flatMap((set) => {
        if (source.channel === 'threads' && !set.accounts.some((a) => a.id === source.id)) return []
        return set.accounts
          .filter((a) => a.channel === source.channel && a.health === 'connected')
          .map((account) => ({
            id: account.id,
            setId: set.id,
            name: accountName(set, account),
            account,
          }))
      }),
    [sets, source]
  )
  const root = external?.account ?? source
  const selected = profiles.find((a) => a.id === destination)
  const linked = items.filter((item) => item.rootChannelConnectionId === source.id)
  const repost = source.channel === 'linkedin'
  const action = repost ? 'Repost' : 'Quote'
  const unavailable = requireApproval
    ? 'This workspace requires a separately approved draft.'
    : source.channel === 'x' && selected && !selected.account.xQuotes
      ? 'This account needs native X quote access.'
      : source.channel === 'mastodon' && selected && !selected.account.mastodonQuotes
        ? 'This server has not confirmed native quote support.'
        : ''

  React.useEffect(() => {
    const controller = new AbortController()
    call<unknown>(path, { signal: controller.signal })
      .then((data) => {
        const result = listDraftQuotesContract.output.parse(data)
        if (!controller.signal.aborted) {
          setItems(result.items)
          setError('')
        }
      })
      .catch((e: unknown) => {
        if (!controller.signal.aborted)
          setError(e instanceof Error ? e.message : 'Could not load quotes.')
      })
    return () => controller.abort()
  }, [path, retry])

  // Resolve a pasted draft through the authenticated workspace API. Its URL
  // never reaches a preview crawler or a provider.
  React.useEffect(() => {
    if (!pasted) return
    let alive = true
    setLoadingSource(true)
    void draftsApi
      .get(pasted.id)
      .then((data) => {
        if (!alive) return
        const draft = readWire(contentDraftSchema, data)
        const candidates = sets
          .flatMap((set) => set.accounts)
          .filter(
            (a) =>
              draft.channelConnectionIds.includes(a.id) &&
              a.channel === source.channel &&
              a.health === 'connected'
          )
        const [account] = candidates
        if (
          draft.id !== pasted.id ||
          draft.status === 'archived' ||
          !account ||
          candidates.length !== 1
        ) {
          throw new Error('Choose a current draft with one source account on this platform.')
        }
        if (source.channel === 'threads' && !profiles.some((p) => p.id === account.id)) {
          throw new Error('A Threads quote must come from the same profile.')
        }
        setExternal({
          id: draft.id,
          title: draft.title || draft.plainText.slice(0, 80) || 'Untitled draft',
          account,
        })
        setDestination(source.id)
        setCaption(pasted.text)
        setOpen(true)
      })
      .catch((error: unknown) => {
        if (alive)
          toast.error(error instanceof Error ? error.message : 'Could not open that draft.')
      })
      .finally(() => {
        if (alive) {
          setLoadingSource(false)
          clearPaste()
        }
      })
    return () => {
      alive = false
    }
  }, [pasted, sets, source, profiles])
  const clearPaste = React.useEffectEvent(onClearPaste)

  function close() {
    setOpen(false)
    setReviewing(null)
    setExternal(null)
    setConfirmationError('')
    setCaption('')
    setDestination('')
    setMinutes('30')
  }

  const ready =
    canPublish &&
    (reviewing
      ? reviewing.quoteChannelConnectionId === selected?.id &&
        reviewing.quoteSocialSetId === selected?.setId &&
        Boolean(reviewing.reconfirmation) &&
        (!reviewing.reconfirmation?.published || !!reviewing.reconfirmation.target)
      : canCreate)
  async function schedule() {
    if (!selected || busy || unavailable || !ready) return
    const input = {
      reconfirmQuoteId: reviewing?.id,
      confirmedTarget: reviewing?.reconfirmation?.target || undefined,
      caption: caption.trim(),
      delayMinutes: Number(minutes),
      rootChannelConnectionId: root.id,
      quoteSocialSetId: selected.setId,
      quoteChannelConnectionId: selected.id,
    }
    const requestPath = external
      ? `/api/v1/content-drafts/${encodeURIComponent(external.id)}/cross-quotes`
      : path
    const signature = JSON.stringify([requestPath, input])
    if (pending.current?.signature !== signature)
      pending.current = { signature, key: crypto.randomUUID() }
    const body = { ...input, requestKey: pending.current.key }
    setBusy(true)
    setConfirmationError('')
    try {
      await flush()
      const saved = createDraftQuoteContract.output.parse(
        await call<unknown>(requestPath, { method: 'POST', body })
      )
      if (!external)
        setItems((prev) =>
          [...prev.filter((item) => item.id !== saved.id), saved].sort(
            (a, b) => a.delayMinutes - b.delayMinutes
          )
        )
      pending.current = null
      close()
      if (!external) setRetry((n) => n + 1)
      toast.success(
        reviewing?.reconfirmation?.published
          ? `${action} confirmed for the reviewed post.`
          : `${action} confirmed. The delay starts when the source goes live.`
      )
    } catch (e) {
      setConfirmationError(e instanceof Error ? e.message : 'Could not confirm this quote.')
    } finally {
      setBusy(false)
    }
  }
  async function cancel(id: string) {
    setBusy(true)
    try {
      deleteDraftQuoteContract.output.parse(
        await call<unknown>(path + '/' + encodeURIComponent(id), { method: 'DELETE' })
      )
      setItems((prev) => prev.filter((item) => item.id !== id))
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Could not remove the quote.')
      setRetry((n) => n + 1)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="grid min-w-0 gap-2" data-testid="linked-quotes">
      {loadingSource ? (
        <p role="status" className="text-xs">
          Opening the source draft…
        </p>
      ) : null}
      {canPublish && canCreate ? (
        <Button
          className="justify-self-start"
          variant="ghost"
          size="sm"
          type="button"
          onClick={() => {
            setDestination(profiles.length === 1 ? profiles[0]!.id : '')
            setOpen(true)
          }}
        >
          {action} after publishing
        </Button>
      ) : null}
      {error ? (
        <p role="alert" className="text-xs">
          {error}{' '}
          <Button variant="link" onClick={() => setRetry((n) => n + 1)}>
            Retry
          </Button>
        </p>
      ) : null}
      {linked.map((item) => (
        <div key={item.id} className="border-l-2 border-muted pl-3 text-sm">
          <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
            <span>
              {profiles.find((a) => a.id === item.quoteChannelConnectionId)?.name ??
                'Disconnected account'}{' '}
              · +{item.delayMinutes} min ·{' '}
              {item.reconfirmation ? 'needs confirmation' : item.status.toLowerCase()}
            </span>
            {canPublish &&
            item.reconfirmation &&
            (!item.reconfirmation.published || item.reconfirmation.target) ? (
              <Button
                variant="outline"
                size="sm"
                type="button"
                disabled={busy}
                onClick={() => {
                  setReviewing(item)
                  setDestination(item.quoteChannelConnectionId)
                  setCaption(item.caption)
                  setMinutes(String(item.delayMinutes))
                  setOpen(true)
                }}
              >
                Review {action.toLowerCase()}
              </Button>
            ) : null}
            {canPublish && ['PENDING', 'SCHEDULED'].includes(item.status) ? (
              <Button
                variant="link"
                size="sm"
                type="button"
                disabled={busy}
                onClick={() => void cancel(item.id)}
              >
                Cancel {action.toLowerCase()}
              </Button>
            ) : null}
          </div>
          <p className="whitespace-pre-wrap break-words">{item.caption}</p>
          {item.reconfirmation?.published && !item.reconfirmation.target ? (
            <p className="text-xs text-muted-foreground">
              No usable source link was recorded. Cancel this follow-up and create a new quote with
              the live post link.
            </p>
          ) : item.failureMessage ? (
            <p role="alert" className="text-xs text-destructive">
              {item.failureMessage}
            </p>
          ) : null}
        </div>
      ))}
      <Dialog
        open={open}
        onOpenChange={(value) => {
          if (!busy && !value) close()
        }}
      >
        <DialogContent className="max-h-[90dvh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>
              {reviewing ? `Review ${action.toLowerCase()}` : `${action} after publishing`}
            </DialogTitle>
            <DialogDescription>
              Confirm a follow-up to {root.displayName ?? root.handle ?? 'this account'}’s post.{' '}
              {reviewing?.reconfirmation?.published
                ? 'Check the source before confirming. If the delay has passed, this may publish immediately.'
                : 'It waits for the original to go live, even if you move it.'}
            </DialogDescription>
          </DialogHeader>
          {reviewing?.reconfirmation?.published ? (
            <div className="grid min-w-0 gap-1 text-sm">
              <span className="font-medium">Source post</span>
              {reviewing.reconfirmation.url ? (
                <a
                  href={reviewing.reconfirmation.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="break-all underline underline-offset-4"
                >
                  {reviewing.reconfirmation.url}
                </a>
              ) : (
                <span className="break-all">{reviewing.reconfirmation.target}</span>
              )}
            </div>
          ) : null}
          {external ? (
            <p className="text-sm">
              Quoting “{external.title}”. Only the comment below will be sent. Your current draft
              stays separate.
            </p>
          ) : null}
          <Label htmlFor="quote-from">{action} from</Label>
          <Select value={destination} onValueChange={setDestination} disabled={busy || !!reviewing}>
            <SelectTrigger id="quote-from">
              <SelectValue placeholder="Choose a connected account" />
            </SelectTrigger>
            <SelectContent>
              {profiles.map((a) => (
                <SelectItem value={a.id} key={a.id}>
                  {a.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Label htmlFor="quote-copy">Your comment</Label>
          <Textarea
            id="quote-copy"
            readOnly={!!reviewing}
            disabled={busy}
            rows={4}
            value={caption}
            onChange={(e) => setCaption(e.target.value)}
            maxLength={3000}
          />
          <Label htmlFor="quote-delay">Minutes after publishing</Label>
          <Input
            id="quote-delay"
            readOnly={!!reviewing}
            disabled={busy}
            value={minutes}
            onChange={(e) => setMinutes(e.target.value)}
            type="number"
            min={1}
            max={10080}
            step={1}
          />
          {unavailable ? (
            <p role="status" className="text-sm text-muted-foreground">
              {unavailable}
            </p>
          ) : null}
          {confirmationError ? (
            <p role="alert" className="text-sm text-destructive">
              {confirmationError}
            </p>
          ) : null}
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={close}>
              Close
            </Button>
            <Button
              disabled={
                !ready ||
                busy ||
                !!unavailable ||
                !selected ||
                !caption.trim() ||
                !Number.isInteger(Number(minutes)) ||
                Number(minutes) < 1 ||
                Number(minutes) > 10080
              }
              onClick={() => void schedule()}
            >
              {busy
                ? 'Saving…'
                : reviewing
                  ? `Confirm ${action.toLowerCase()}`
                  : `Confirm ${action.toLowerCase()} in ${minutes || '—'} min`}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
