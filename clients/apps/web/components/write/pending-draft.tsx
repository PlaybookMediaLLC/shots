'use client'

import * as React from 'react'
import { usePathname, useRouter } from 'next/navigation'
import { trackFunnelEvent } from '@/lib/analytics'
import { settingsRequest } from '@/lib/settings/client'
import { blankDraftContext } from '@/lib/write/composing-session'
import { socialSetListSchema } from '@/lib/api/contracts/social-sets'
import { channelForPlatform } from '@/lib/content-drafts/serialize'
import { draftsApi } from '@/lib/content-drafts/client'
import { draftAssetNode } from '@/lib/platform/asset-handoff'
import { postBreak } from '@/lib/write/versions'
import { prepareWorkspaceSwitch } from '@/lib/platform/navigation-guard'
import { platformHref } from '@/lib/platform/navigation'
import { isPlanRefusal } from '@/lib/api/platform-errors'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'

type DraftInput = NonNullable<Parameters<typeof draftsApi.create>[0]>
type PendingDraft = {
  id?: string
  text: string
  pasted?: boolean
  error?: string
  planRequired?: boolean
  explicitAudience?: boolean
}
let pending: PendingDraft | null = null
let retry: (() => Promise<void>) | null = null
const listeners = new Set<() => void>()
const subscribe = (listener: () => void) => {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}
let releaseCover: (() => void) | null = null
/** Write pages mounted now: the post opens in their editor column rather than over the page. */
let hosts = 0
const hostListeners = new Set<() => void>()
const subscribeHosts = (listener: () => void) => {
  hostListeners.add(listener)
  return () => {
    hostListeners.delete(listener)
  }
}
function update(value: PendingDraft | null) {
  pending = value
  listeners.forEach((listener) => listener())
}

/** Create immediately. The same request key recovers a committed draft after a lost response. */
export async function createWritingDraft(
  input: DraftInput | (() => Promise<DraftInput>),
  navigate: (id: string) => void,
  beforeLeave?: () => Promise<void>
) {
  if (pending) return
  const requestKey = crypto.randomUUID()
  let request: DraftInput | undefined
  update({ text: '' })
  const create = async () => {
    if (!pending) return
    retry = null
    if (pending.error) update({ ...pending, error: undefined })
    try {
      await beforeLeave?.()
      request ??= typeof input === 'function' ? await input() : input
      const draft = await draftsApi.create({ requestKey, ...request })
      trackFunnelEvent('draft_created', { source: 'new_menu' })
      update({
        ...pending,
        id: draft.id,
        explicitAudience: request.channelConnectionIds !== undefined,
      })
      navigate(draft.id)
    } catch (error) {
      retry = create
      const planRequired = isPlanRefusal(error)
      update({
        ...pending,
        error: planRequired
          ? 'Writing posts needs Pro.'
          : error instanceof Error
            ? error.message
            : 'Could not create the draft.',
        planRequired,
      })
    }
  }
  await create()
}

/** A new post with these assets attached: it references them, as Attach from Library does. */
export function startPostWithAssets(
  assets: { id: string; mediaType: string }[],
  navigate: (id: string) => void
) {
  return createWritingDraft(
    {
      assetIds: assets.map((asset) => asset.id),
      body: [postBreak(), { type: 'p', children: [{ text: '' }] }, ...assets.map(draftAssetNode)],
    },
    navigate
  )
}

// Home and the global New menu use the workspace profile. Resolve it once per draft.
async function defaultDraft(): Promise<DraftInput> {
  const list = await settingsRequest('/api/v1/social-sets', socialSetListSchema)
  const profile = list.items.find((item) => item.visibility === 'WORKSPACE')
  const accounts = (profile?.accounts ?? []).flatMap((item) => {
    const channel = channelForPlatform(item.platform)
    return channel ? [{ ...item, channel }] : []
  })
  const next = blankDraftContext(profile ? { ...profile, accounts } : null)
  return {
    socialSetId: profile?.id,
    primaryPlatform: next.primaryPlatform,
    channelConnectionIds: next.accounts.map((account) => account.id),
  }
}

export function useNewPost(onStart?: () => void): () => void {
  const router = useRouter()
  const pathname = usePathname()
  return () => {
    void prepareWorkspaceSwitch().then(
      () => {
        onStart?.()
        void createWritingDraft(defaultDraft, (id) =>
          router.push(platformHref(pathname, `/publish/${encodeURIComponent(id)}`))
        )
      },
      () => {}
    )
  }
}

/** Whether a new post is open, for the page that lays out around it. */
export function useBlankDraft(): boolean {
  return React.useSyncExternalStore(
    subscribe,
    () => pending !== null,
    () => false
  )
}

/** Keep explicit accounts on while the first attachment is still missing. */
export function hasPendingAudience(id: string): boolean {
  return pending?.id === id && pending.explicitAudience === true
}

/** Deliver buffered typing once, after the shared document has initialized. */
export function takePendingDraft(id: string): Pick<PendingDraft, 'text' | 'pasted'> | null {
  if (pending?.id !== id) return null
  // The editor focuses as soon as it has the words; the page under the post must take focus by then.
  releaseCover?.()
  const { text, pasted } = pending
  update(null)
  retry = null
  return { text, pasted }
}

/** Keep the current screen in place while the editor loads. Catch early keystrokes only. */
export function PendingDraftInput({ variant = 'page' }: { variant?: 'editor' | 'page' | 'write' }) {
  const value = React.useSyncExternalStore(
    subscribe,
    () => pending,
    () => null
  )
  const hosted = React.useSyncExternalStore(
    subscribeHosts,
    () => hosts > 0,
    () => false
  )
  // A Write page draws the post in its editor column; the shell's copy then stays out of the way.
  React.useLayoutEffect(() => {
    if (variant !== 'write') return
    hosts += 1
    hostListeners.forEach((listener) => listener())
    return () => {
      hosts -= 1
      hostListeners.forEach((listener) => listener())
    }
  }, [variant])
  React.useEffect(() => {
    const guard = (event: BeforeUnloadEvent) => {
      if (pending?.text) event.preventDefault()
    }
    window.addEventListener('beforeunload', guard)
    return () => window.removeEventListener('beforeunload', guard)
  }, [])
  const box = React.useRef<HTMLElement>(null)
  const field = React.useRef<HTMLTextAreaElement>(null)
  const shown = Boolean(value) && (variant === 'write' || !hosted)
  const cancel = () => {
    retry = null
    update(null)
  }
  // The page under the post is inert while it is open, so neither the keyboard
  // nor a menu closing elsewhere can put focus there. Focus a menu or dialog
  // hands back to its trigger comes to the post until the writer moves it
  // themselves (a click outside, or Tab); then the controls beside it keep it.
  React.useLayoutEffect(() => {
    if (!shown) return
    const covered = box.current?.previousElementSibling
    const wasInert = covered instanceof HTMLElement ? covered.inert : false
    const release = () => {
      if (covered instanceof HTMLElement) covered.inert = wasInert
    }
    if (covered instanceof HTMLElement) covered.inert = true
    releaseCover = release
    let moved = false
    const press = (event: PointerEvent) => {
      if (!box.current?.contains(event.target as Node)) moved = true
    }
    const tab = (event: KeyboardEvent) => {
      if (event.key === 'Tab') moved = true
    }
    const keep = (event: FocusEvent) => {
      // Once the draft has taken the text, focus belongs to its editor.
      if (!pending) return
      const target = event.target as Element
      if (box.current?.contains(target)) return
      if (target.closest?.('[role="dialog"], [role="alertdialog"], [role="menu"]')) return
      if (moved) return
      field.current?.focus()
    }
    document.addEventListener('pointerdown', press, true)
    document.addEventListener('keydown', tab, true)
    document.addEventListener('focusin', keep)
    field.current?.focus()
    const end = pending?.text.length ?? 0
    field.current?.setSelectionRange(end, end)
    return () => {
      release()
      if (releaseCover === release) releaseCover = null
      document.removeEventListener('pointerdown', press, true)
      document.removeEventListener('keydown', tab, true)
      document.removeEventListener('focusin', keep)
    }
  }, [shown])
  if (!value || !shown) return null

  return (
    <section
      ref={box}
      aria-label="New post"
      onKeyDown={(event) => {
        if (event.metaKey || event.ctrlKey || event.altKey) event.stopPropagation()
      }}
      className="absolute inset-x-3 top-3 z-50 mx-auto grid w-fit max-w-[calc(100%-1.5rem)] gap-2 rounded-card border bg-background px-4 py-2 text-sm shadow-md"
    >
      {value.error ? (
        <span role="alert">{value.error}</span>
      ) : (
        <span role="status">Opening draft…</span>
      )}
      <Textarea
        aria-label="Typing while draft opens"
        className={value.text ? 'w-80 max-w-full' : 'sr-only'}
        ref={field}
        value={value.text}
        onPaste={() => {
          if (pending && !pending.text) update({ ...pending, pasted: true })
        }}
        onChange={(event) => {
          if (pending) update({ ...pending, text: event.target.value })
        }}
      />
      {value.error ? (
        <div className="flex gap-2">
          {value.planRequired ? (
            <ButtonLink href={`/upgrade?from=${encodeURIComponent('/publish')}`} onClick={cancel}>
              See plans
            </ButtonLink>
          ) : (
            <Button onClick={() => void retry?.()}>Retry</Button>
          )}
          {!value.id && (
            <Button onClick={cancel} variant="outline">
              Cancel
            </Button>
          )}
        </div>
      ) : null}
    </section>
  )
}

/** Keep early text available if the collaboration connection needs another attempt. */
export function pendingDraftConnectionError(id: string, reconnect: () => void) {
  if (pending?.id !== id) return
  update({ ...pending, error: 'Could not connect yet. Your text is kept here.' })
  retry = async () => {
    if (pending) update({ ...pending, error: undefined })
    reconnect()
  }
}
