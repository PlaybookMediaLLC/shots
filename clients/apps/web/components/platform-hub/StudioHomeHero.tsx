'use client'

import { ArrowRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowRight'
import { GlobeIcon } from '@phosphor-icons/react/dist/ssr/Globe'
import { RocketLaunchIcon } from '@phosphor-icons/react/dist/ssr/RocketLaunch'
import { SparkleIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { SpinnerGapIcon } from '@phosphor-icons/react/dist/ssr/SpinnerGap'
import { UploadSimpleIcon } from '@phosphor-icons/react/dist/ssr/UploadSimple'
import { XIcon } from '@phosphor-icons/react/dist/ssr/X'
import { usePathname, useRouter } from 'next/navigation'
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ChangeEvent,
  type FormEvent,
  type ReactNode,
} from 'react'
import { z } from 'zod'
import { openAssistantWithPrompt } from '@/components/assistant/assistant-store'
import { useAiAvailable } from '@/components/assistant/useAiAvailable'
import {
  buildHomeStarterCards,
  StarterArt,
  type HomeStarterCard,
} from '@/components/platform-hub/StarterArt'
import { MoreStudiosPicker } from '@/components/platform-hub/MoreStudiosPicker'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useNewPost } from '@/components/write/pending-draft'
import { useKeys } from '@/components/write/shortcuts'
import { parseCaptureUrl, setPendingEditorImage } from '@/lib/platform/editor-handoff'
import { platformHref } from '@/lib/platform/navigation'
import { useWorkspaceMode, type WorkspaceMode } from '@/lib/platform/workspace-mode'
import { cn } from '@/lib/utils'

const ACCEPTED_IMAGE_TYPES = new Set(['image/png', 'image/jpeg', 'image/webp'])
const MAX_IMAGE_BYTES = 25 * 1024 * 1024
const BUSY_RESET_FALLBACK_MS = 10_000
const NEXT_STEP_DISMISSED_PREFIX = 'shots:home-next-step-dismissed'

const screenshotErrorResponseSchema = z.object({
  message: z.string().optional(),
})

function isEditableElement(target: EventTarget | null): boolean {
  return (
    target instanceof HTMLElement &&
    (target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName))
  )
}

function isOverlayActive(section: HTMLElement | null): boolean {
  if (section?.closest('[inert]')) return true
  if (typeof document === 'undefined') return false
  return Boolean(
    document.querySelector('[role="dialog"], [role="alertdialog"], [data-testid="blank-composer"]')
  )
}

function readNextStepDismissed(organizationId?: string): boolean {
  if (typeof window === 'undefined') return false
  try {
    return (
      window.localStorage.getItem(
        `${NEXT_STEP_DISMISSED_PREFIX}:${organizationId ?? 'default'}`
      ) === '1'
    )
  } catch {
    return false
  }
}

function writeNextStepDismissed(organizationId?: string): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(`${NEXT_STEP_DISMISSED_PREFIX}:${organizationId ?? 'default'}`, '1')
  } catch {
    // Storage unavailable; dismissal still lasts for this session.
  }
}

export interface StudioHomeHeroProps {
  campaignsEnabled: boolean
  canCreateRelease: boolean
  canEdit: boolean
  canManageWorkflows: boolean
  /** Number of connected social accounts; shapes the calm first-run next step. */
  connectedAccounts?: number
  draftsEnabled: boolean
  /** True on a brand-new workspace with no saved work yet; collapses starter grids to <= 1 calm next step. */
  firstRun?: boolean
  initialMode?: WorkspaceMode
  organizationId?: string
  paidPlan: boolean
  /** Explicit `?view=release` study override forces the Launches hero. */
  releaseView?: boolean
  roleNotice?: string | null
}

type HeroBusyState = 'file' | 'url' | 'navigating' | null

function StarterCardsGrid({
  action,
  cards,
  heading,
  startPost,
}: {
  action?: React.ReactNode
  cards: HomeStarterCard[]
  heading: string
  startPost: () => void
}) {
  if (cards.length === 0) return null
  return (
    <div className="home-starters-scope w-full">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="home-eyebrow">{heading}</h2>
        {action}
      </div>
      <ul className="home-starters">
        {cards.map((card) => {
          const content = (
            <>
              <span className="home-starter-tile">
                <StarterArt kind={card.art} />
              </span>
              <span className="home-starter-title">
                {card.title}
                {card.pro ? <span className="platform-pro-badge">Pro</span> : null}
              </span>
              <span className="home-starter-detail">{card.description}</span>
            </>
          )
          return (
            <li key={card.key}>
              {card.startsPost ? (
                <Button
                  className="home-starter w-full focus-visible:ring-0"
                  onClick={startPost}
                  size={null}
                  type="button"
                  variant="custom"
                >
                  {content}
                </Button>
              ) : (
                <SidebarLink className="home-starter" href={card.href}>
                  {content}
                </SidebarLink>
              )}
            </li>
          )
        })}
      </ul>
    </div>
  )
}

function PromptCaptureBar({
  busy,
  canEdit,
  onBusyChange,
  onError,
  paidPlan,
  pathname,
}: {
  busy: HeroBusyState
  canEdit: boolean
  onBusyChange: (next: HeroBusyState) => void
  onError: (message: string | null) => void
  paidPlan: boolean
  pathname: string
}) {
  const router = useRouter()
  const aiAvailable = useAiAvailable()
  const [prompt, setPrompt] = useState('')
  const abortRef = useRef<AbortController | null>(null)
  const mountedRef = useRef(true)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      abortRef.current?.abort()
      abortRef.current = null
    }
  }, [])

  const detectedUrl = parseCaptureUrl(prompt)
  const canSubmit = busy === null && Boolean(prompt.trim())
  const showUrlIntent = Boolean(detectedUrl) || !aiAvailable

  async function handlePromptSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy !== null) return
    const trimmed = prompt.trim()
    if (!trimmed) return
    onError(null)

    const captureUrl = parseCaptureUrl(trimmed)
    if (captureUrl) {
      if (!canEdit) {
        onError('Your role cannot create visuals in this workspace.')
        return
      }
      if (!paidPlan) {
        router.push(platformHref(pathname, '/upgrade?from=%2Feditor%3Fstart%3Dnew'))
        return
      }
      abortRef.current?.abort()
      const controller = new AbortController()
      abortRef.current = controller
      onBusyChange('url')
      try {
        const response = await fetch('/api/screenshot', {
          body: JSON.stringify({ url: captureUrl }),
          headers: {
            accept: 'image/png',
            'content-type': 'application/json',
          },
          method: 'POST',
          signal: controller.signal,
        })
        if (!response.ok) {
          const json: unknown = await response.json().catch(() => null)
          const parsedError = screenshotErrorResponseSchema.safeParse(json)
          throw new Error(
            parsedError.success && parsedError.data.message
              ? parsedError.data.message
              : 'Could not capture that URL. Check that the page is publicly reachable.'
          )
        }
        const blob = await response.blob()
        if (controller.signal.aborted || !mountedRef.current) return
        const contentType =
          response.headers.get('content-type')?.split(';')[0]?.trim().toLowerCase() ||
          blob.type.toLowerCase()
        if (contentType !== 'image/png' && contentType !== 'image/jpeg') {
          throw new Error('The capture returned an unexpected response. Try again.')
        }
        if (blob.size === 0) {
          throw new Error('The capture returned an empty image. Try again.')
        }
        const hostname = new URL(captureUrl).hostname.replace(/^www\./, '') || 'website-capture'
        const mediaType = contentType === 'image/jpeg' ? 'image/jpeg' : 'image/png'
        const ext = mediaType === 'image/jpeg' ? 'jpg' : 'png'
        const file = new File([blob], `${hostname}.${ext}`, { type: mediaType })
        const handoff = setPendingEditorImage({ file, name: hostname })
        const target = handoff
          ? `/editor?start=new&handoff=${encodeURIComponent(handoff)}`
          : '/editor?start=new'
        onBusyChange('navigating')
        router.push(platformHref(pathname, target))
      } catch (caught) {
        if (controller.signal.aborted || !mountedRef.current) return
        onError(caught instanceof Error ? caught.message : 'Could not capture that URL.')
        onBusyChange(null)
      } finally {
        if (abortRef.current === controller) abortRef.current = null
      }
      return
    }

    if (aiAvailable) {
      if (!paidPlan) {
        router.push(platformHref(pathname, '/upgrade?from=%2Fcreate'))
        return
      }
      openAssistantWithPrompt(trimmed)
      setPrompt('')
      return
    }

    onError('Paste a full website URL (like https://acme.com) to capture it in Shots.')
  }

  return (
    <form
      className="flex min-w-0 flex-1 flex-col gap-2 sm:flex-row sm:items-center"
      onSubmit={handlePromptSubmit}
    >
      <div className="relative min-w-0 flex-1">
        <span
          aria-hidden="true"
          className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted-foreground"
        >
          {showUrlIntent ? (
            <GlobeIcon className={cn('size-4', detectedUrl && 'text-foreground')} />
          ) : (
            <SparkleIcon className="size-4" />
          )}
        </span>
        <Input
          aria-label={aiAvailable ? 'Website URL or visual prompt' : 'Website URL to capture'}
          className="h-9 rounded-lg bg-background pl-9 text-sm"
          disabled={busy !== null}
          onChange={(event) => {
            setPrompt(event.target.value)
            onError(null)
          }}
          placeholder={
            aiAvailable
              ? 'Paste a website URL to capture, or describe a visual for AI…'
              : 'Paste a website URL to capture (e.g. https://acme.com)…'
          }
          value={prompt}
        />
      </div>
      <Button
        className="h-9 min-w-[8.5rem] shrink-0 rounded-lg px-3.5 text-xs font-medium"
        disabled={!canSubmit}
        type="submit"
        variant={detectedUrl ? 'default' : 'secondary'}
      >
        {busy === 'url' || busy === 'navigating' ? (
          <>
            <SpinnerGapIcon aria-hidden="true" className="size-3.5 animate-spin" />
            {busy === 'navigating' ? 'Opening…' : 'Capturing…'}
          </>
        ) : showUrlIntent ? (
          <>
            Capture URL
            <ArrowRightIcon aria-hidden="true" className="size-3.5" />
          </>
        ) : (
          <>
            Create with AI
            <ArrowRightIcon aria-hidden="true" className="size-3.5" />
          </>
        )}
      </Button>
    </form>
  )
}

function LaunchesHero({
  canCreateRelease,
  canManageWorkflows,
  cards,
  gated,
  releaseView,
  roleNotice,
  startPost,
}: {
  canCreateRelease: boolean
  canManageWorkflows: boolean
  cards: HomeStarterCard[]
  gated: (href: string) => string
  releaseView: boolean
  roleNotice?: string | null
  startPost: () => void
}) {
  const label = releaseView
    ? 'Start with a release, or create something on its own'
    : 'Start something new'
  return (
    <section aria-label={label} className="flex w-full min-w-0 flex-col gap-7">
      {roleNotice ? <p className="text-xs text-muted-foreground">{roleNotice}</p> : null}

      <div className="flex flex-col gap-4 rounded-card border border-border bg-card p-5 lg:flex-row lg:items-center lg:justify-between">
        <div className="flex items-start gap-3">
          <span
            aria-hidden="true"
            className="grid size-10 shrink-0 place-items-center rounded-xl border border-border bg-foreground/[0.04] text-foreground"
          >
            <RocketLaunchIcon className="size-5" />
          </span>
          <div className="min-w-0">
            <p className="text-sm font-medium text-foreground">What did you ship?</p>
            <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
              Turn a release, changelog, or pull request into a reviewed spec, launch kit, and
              campaign.
            </p>
          </div>
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {canCreateRelease ? (
            <>
              <Button asChild size="sm">
                <SidebarLink href={gated('/campaigns/new')}>Prepare a release</SidebarLink>
              </Button>
              <Button asChild size="sm" variant="outline">
                <SidebarLink href={gated('/campaigns/releases')}>Releases</SidebarLink>
              </Button>
            </>
          ) : (
            <Button asChild size="sm">
              <SidebarLink href={gated('/campaigns/releases')}>Browse releases</SidebarLink>
            </Button>
          )}
          <Button asChild size="sm" variant="outline">
            <SidebarLink href={gated('/campaigns')}>Campaigns</SidebarLink>
          </Button>
          {canManageWorkflows ? (
            <Button asChild size="sm" variant="ghost">
              <SidebarLink href={gated('/workflows/new')}>Automate launches</SidebarLink>
            </Button>
          ) : null}
          {releaseView ? (
            <Button asChild size="sm" variant="ghost">
              <SidebarLink href="/home">Show all starters</SidebarLink>
            </Button>
          ) : null}
        </div>
      </div>

      <StarterCardsGrid cards={cards} heading={label} startPost={startPost} />
    </section>
  )
}

function StudioHero({
  canEdit,
  cards,
  firstRunNextStep,
  gated,
  paidPlan,
  roleNotice,
  startPost,
}: {
  canEdit: boolean
  cards: HomeStarterCard[]
  firstRunNextStep?: ReactNode
  gated: (href: string) => string
  paidPlan: boolean
  roleNotice?: string | null
  startPost: () => void
}) {
  const pathname = usePathname()
  const router = useRouter()
  const keys = useKeys()

  const sectionRef = useRef<HTMLElement>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const dragDepthRef = useRef(0)
  const busyRef = useRef<HeroBusyState>(null)
  const [dragging, setDragging] = useState(false)
  const [busy, setBusy] = useState<HeroBusyState>(null)
  const [error, setError] = useState<string | null>(null)

  const updateBusy = useCallback((next: HeroBusyState) => {
    busyRef.current = next
    setBusy(next)
  }, [])

  // Reset busy lock on bfcache restoration or stalled client navigation.
  useEffect(() => {
    const onPageShow = (event: PageTransitionEvent) => {
      if (event.persisted) updateBusy(null)
    }
    window.addEventListener('pageshow', onPageShow)
    return () => {
      window.removeEventListener('pageshow', onPageShow)
      busyRef.current = null
    }
  }, [updateBusy])

  useEffect(() => {
    if (busy !== 'file' && busy !== 'navigating') return
    const timer = setTimeout(() => updateBusy(null), BUSY_RESET_FALLBACK_MS)
    return () => clearTimeout(timer)
  }, [busy, updateBusy])

  const openImageInEditor = useCallback(
    (file: File) => {
      if (busyRef.current !== null) return
      setError(null)
      if (!canEdit) {
        setError('Your role cannot create visuals in this workspace.')
        return
      }
      if (!paidPlan) {
        router.push(platformHref(pathname, '/upgrade?from=%2Feditor%3Fstart%3Dnew'))
        return
      }
      if (!ACCEPTED_IMAGE_TYPES.has(file.type)) {
        setError('Use a PNG, JPG, or WebP screenshot.')
        return
      }
      if (file.size === 0) {
        setError('That screenshot file is empty. Choose another image.')
        return
      }
      if (file.size > MAX_IMAGE_BYTES) {
        setError('Screenshots must be 25 MB or smaller.')
        return
      }
      updateBusy('file')
      const baseName = file.name.replace(/\.[^.]+$/, '') || 'Screenshot'
      const handoff = setPendingEditorImage({ file, name: baseName })
      const target = handoff
        ? `/editor?start=new&handoff=${encodeURIComponent(handoff)}`
        : '/editor?start=new'
      router.push(platformHref(pathname, target))
    },
    [canEdit, paidPlan, pathname, router, updateBusy]
  )

  // Support whole-window drag-and-drop and Cmd/Ctrl+V paste while Studio Home is unobstructed.
  useEffect(() => {
    if (!canEdit) return

    const hasFiles = (event: DragEvent) =>
      Boolean(
        event.dataTransfer?.types &&
        Array.prototype.includes.call(event.dataTransfer.types, 'Files')
      )

    const resetDrag = () => {
      dragDepthRef.current = 0
      setDragging(false)
    }

    const onDragEnter = (event: DragEvent) => {
      if (!hasFiles(event) || isOverlayActive(sectionRef.current)) return
      event.preventDefault()
      dragDepthRef.current += 1
      setDragging(true)
    }
    const onDragOver = (event: DragEvent) => {
      if (!hasFiles(event)) return
      if (dragDepthRef.current === 0 && isOverlayActive(sectionRef.current)) return
      event.preventDefault()
    }
    const onDragLeave = (event: DragEvent) => {
      if (!hasFiles(event)) return
      if (isOverlayActive(sectionRef.current) || event.relatedTarget === null) {
        resetDrag()
        return
      }
      dragDepthRef.current = Math.max(0, dragDepthRef.current - 1)
      if (dragDepthRef.current === 0) setDragging(false)
    }
    const onDrop = (event: DragEvent) => {
      if (event.defaultPrevented || !hasFiles(event) || isOverlayActive(sectionRef.current)) {
        resetDrag()
        return
      }
      event.preventDefault()
      resetDrag()
      const files = Array.from(event.dataTransfer?.files ?? [])
      const file = files.find((item) => item.type.startsWith('image/')) ?? files[0]
      if (file) openImageInEditor(file)
    }
    const onPaste = (event: ClipboardEvent) => {
      if (
        event.defaultPrevented ||
        isEditableElement(event.target) ||
        isOverlayActive(sectionRef.current)
      ) {
        return
      }
      const imageItem = Array.from(event.clipboardData?.items ?? []).find((item) =>
        item.type.startsWith('image/')
      )
      const file = imageItem?.getAsFile()
      if (!file) return
      event.preventDefault()
      openImageInEditor(file)
    }

    window.addEventListener('dragenter', onDragEnter)
    window.addEventListener('dragover', onDragOver)
    window.addEventListener('dragleave', onDragLeave)
    window.addEventListener('drop', onDrop)
    window.addEventListener('dragend', resetDrag)
    window.addEventListener('blur', resetDrag)
    document.addEventListener('paste', onPaste)
    return () => {
      resetDrag()
      window.removeEventListener('dragenter', onDragEnter)
      window.removeEventListener('dragover', onDragOver)
      window.removeEventListener('dragleave', onDragLeave)
      window.removeEventListener('drop', onDrop)
      window.removeEventListener('dragend', resetDrag)
      window.removeEventListener('blur', resetDrag)
      document.removeEventListener('paste', onPaste)
    }
  }, [canEdit, openImageInEditor])

  function handleFileChange(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (file) openImageInEditor(file)
  }

  const pasteShortcut = keys.label({ key: 'v', mod: true })

  return (
    <section
      aria-label="Start something new"
      className="flex w-full min-w-0 flex-col gap-7"
      data-local-dropzone=""
      data-testid="studio-home-hero"
      ref={sectionRef}
    >
      {roleNotice ? <p className="text-xs text-muted-foreground">{roleNotice}</p> : null}

      {canEdit ? (
        <div
          className={cn(
            'rounded-card border border-dashed p-3.5 transition-colors sm:px-5 sm:py-4',
            dragging ? 'border-foreground/50 bg-foreground/[0.05]' : 'border-border bg-card/70'
          )}
          data-dragging={dragging ? 'true' : undefined}
        >
          <Input
            accept="image/png,image/jpeg,image/webp"
            aria-hidden="true"
            className="hidden"
            disabled={busy !== null}
            onChange={handleFileChange}
            ref={fileInputRef}
            tabIndex={-1}
            type="file"
          />

          <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:gap-4">
            <div className="flex min-w-0 items-center gap-3">
              <span
                aria-hidden="true"
                className="grid size-9 shrink-0 place-items-center rounded-lg border border-border bg-background text-foreground"
              >
                {busy === 'file' ? (
                  <SpinnerGapIcon className="size-4 animate-spin" />
                ) : (
                  <UploadSimpleIcon className="size-4" />
                )}
              </span>
              <div className={cn('min-w-0', dragging && 'pointer-events-none')}>
                <p className="text-sm font-medium text-foreground">
                  {dragging ? (
                    'Drop your screenshot to open it in Shots'
                  ) : (
                    <>
                      Drop a screenshot
                      <span className="hidden sm:inline">
                        {' '}
                        or press{' '}
                        <kbd className="rounded border border-border bg-background px-1.5 py-0.5 font-sans text-label font-medium text-foreground">
                          {pasteShortcut}
                        </kbd>
                      </span>
                    </>
                  )}
                </p>
                <p className="text-xs text-muted-foreground">
                  PNG, JPG, or WebP — opens straight in Shots
                </p>
              </div>
              <Button
                className="ms-auto h-9 shrink-0 rounded-lg px-3.5 text-xs font-medium lg:ms-2"
                disabled={busy !== null}
                onClick={() => {
                  if (!paidPlan) {
                    router.push(platformHref(pathname, '/upgrade?from=%2Feditor%3Fstart%3Dnew'))
                    return
                  }
                  fileInputRef.current?.click()
                }}
                type="button"
                variant="outline"
              >
                {busy === 'file' ? (
                  <>
                    <SpinnerGapIcon aria-hidden="true" className="size-3.5 animate-spin" />
                    Opening…
                  </>
                ) : (
                  'Upload'
                )}
              </Button>
            </div>

            <div className="hidden h-7 w-px shrink-0 bg-border lg:block" aria-hidden="true" />

            <PromptCaptureBar
              busy={busy}
              canEdit={canEdit}
              onBusyChange={updateBusy}
              onError={setError}
              paidPlan={paidPlan}
              pathname={pathname}
            />
          </div>

          {error ? (
            <p className="mt-2.5 text-xs text-destructive" role="alert">
              {error}
            </p>
          ) : null}
        </div>
      ) : null}

      {firstRunNextStep ? (
        firstRunNextStep
      ) : (
        <StarterCardsGrid
          action={canEdit ? <MoreStudiosPicker gated={gated} /> : null}
          cards={cards}
          heading="Start something new"
          startPost={startPost}
        />
      )}
    </section>
  )
}

function FirstRunNextStep({
  canCreateRelease,
  canEdit,
  canManageWorkflows,
  connectedAccounts,
  draftsEnabled,
  gated,
  mode,
  onDismiss,
  paidPlan,
}: {
  canCreateRelease: boolean
  canEdit: boolean
  canManageWorkflows: boolean
  connectedAccounts: number
  draftsEnabled: boolean
  gated: (href: string) => string
  mode: WorkspaceMode
  onDismiss: () => void
  paidPlan: boolean
}) {
  if (mode === 'launches') {
    return (
      <div
        aria-label="Get started"
        className="flex flex-col gap-4 rounded-card border border-border bg-card p-5 lg:flex-row lg:items-center lg:justify-between"
        data-testid="home-next-step"
        role="region"
      >
        <div className="flex items-start gap-3">
          <span
            aria-hidden="true"
            className="grid size-10 shrink-0 place-items-center rounded-xl border border-border bg-foreground/[0.04] text-foreground"
          >
            <RocketLaunchIcon className="size-5" />
          </span>
          <div className="min-w-0">
            <p className="text-label font-medium tracking-wider text-muted-foreground uppercase">
              Get started
            </p>
            <p className="mt-0.5 text-sm font-medium text-foreground">What did you ship?</p>
            <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
              Turn a release, changelog, or pull request into a reviewed spec, launch kit, and
              campaign.
            </p>
          </div>
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          <Button asChild size="sm">
            <SidebarLink href={gated(canCreateRelease ? '/campaigns/new' : '/campaigns/releases')}>
              {canCreateRelease ? 'Prepare a release' : 'Browse releases'}
            </SidebarLink>
          </Button>
          {canManageWorkflows ? (
            <Button asChild size="sm" variant="outline">
              <SidebarLink href={gated('/workflows/sources')}>Connect GitHub</SidebarLink>
            </Button>
          ) : null}
          <Button
            aria-label="Dismiss next step"
            className="touch-hitbox grid size-8 place-items-center rounded-md text-muted-foreground hover:bg-foreground/[0.06] hover:text-foreground"
            onClick={onDismiss}
            size={null}
            type="button"
            variant="custom"
          >
            <XIcon aria-hidden="true" className="size-4" />
          </Button>
        </div>
      </div>
    )
  }

  const promptConnect = connectedAccounts === 0 && draftsEnabled && canEdit
  return (
    <div
      aria-label="Get started"
      className="flex flex-col gap-4 rounded-card border border-border bg-card p-4 sm:flex-row sm:items-center sm:justify-between"
      data-testid="home-next-step"
      role="region"
    >
      <div className="min-w-0">
        <p className="text-label font-medium tracking-wider text-muted-foreground uppercase">
          Get started
        </p>
        <p className="mt-0.5 text-sm font-medium text-foreground">
          {promptConnect
            ? 'Drop a screenshot above, or connect a social channel'
            : 'Create your first visual'}
        </p>
        <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
          {promptConnect
            ? 'Style a screenshot in seconds, or connect X, LinkedIn, or Bluesky to publish directly from Shots.'
            : 'Drop or paste any image above, or open Screenshot Studio with a starter look.'}
        </p>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        {promptConnect ? (
          <Button asChild size="sm">
            <SidebarLink href="/publish?onboarding=audience">Connect a channel</SidebarLink>
          </Button>
        ) : canEdit ? (
          <Button asChild size="sm">
            <SidebarLink href={gated('/editor?start=new')}>Open Screenshot Studio</SidebarLink>
          </Button>
        ) : null}
        {paidPlan ? (
          <Button asChild size="sm" variant="ghost">
            <SidebarLink href="/create?view=templates">Browse templates</SidebarLink>
          </Button>
        ) : null}
        <Button
          aria-label="Dismiss next step"
          className="touch-hitbox grid size-8 place-items-center rounded-md text-muted-foreground hover:bg-foreground/[0.06] hover:text-foreground"
          onClick={onDismiss}
          size={null}
          type="button"
          variant="custom"
        >
          <XIcon aria-hidden="true" className="size-4" />
        </Button>
      </div>
    </div>
  )
}

/**
 * Full-width, mode-aware Home entry combining instant creation (drop / paste /
 * upload / URL-capture / AI prompt) with either a single calm dismissible
 * first-run next step (when the workspace has no work yet) or the visual
 * `Start something new` starter strip across Studio and Launches modes.
 */
export function StudioHomeHero({
  campaignsEnabled,
  canCreateRelease,
  canEdit,
  canManageWorkflows,
  connectedAccounts = 0,
  draftsEnabled,
  firstRun = false,
  initialMode = 'studio',
  organizationId,
  paidPlan,
  releaseView = false,
  roleNotice,
}: StudioHomeHeroProps) {
  const startPost = useNewPost()
  const [workspaceMode] = useWorkspaceMode(campaignsEnabled, 'home', initialMode)
  const mode = releaseView && paidPlan && campaignsEnabled ? 'launches' : workspaceMode
  const [dismissed, setDismissed] = useState(false)

  useEffect(() => {
    setDismissed(readNextStepDismissed(organizationId))
  }, [organizationId])

  const dismissNextStep = useCallback(() => {
    setDismissed(true)
    writeNextStepDismissed(organizationId)
  }, [organizationId])

  const gated = useCallback(
    (href: string) => (paidPlan ? href : `/upgrade?from=${encodeURIComponent(href)}`),
    [paidPlan]
  )

  const cards = buildHomeStarterCards({
    campaignsEnabled,
    canCreateRelease,
    canEdit,
    canManageWorkflows,
    draftsEnabled,
    mode,
    paidPlan,
  })

  const showFirstRunNextStep = firstRun && !dismissed && !releaseView
  const nextStepCard = showFirstRunNextStep ? (
    <FirstRunNextStep
      canCreateRelease={canCreateRelease}
      canEdit={canEdit}
      canManageWorkflows={canManageWorkflows}
      connectedAccounts={connectedAccounts}
      draftsEnabled={draftsEnabled}
      gated={gated}
      mode={mode}
      onDismiss={dismissNextStep}
      paidPlan={paidPlan}
    />
  ) : null

  if (mode === 'launches') {
    if (nextStepCard) {
      return (
        <section aria-label="Start something new" className="flex w-full min-w-0 flex-col gap-5">
          {roleNotice ? <p className="text-xs text-muted-foreground">{roleNotice}</p> : null}
          {nextStepCard}
        </section>
      )
    }
    return (
      <LaunchesHero
        canCreateRelease={canCreateRelease}
        canManageWorkflows={canManageWorkflows}
        cards={cards}
        gated={gated}
        releaseView={releaseView}
        roleNotice={roleNotice}
        startPost={startPost}
      />
    )
  }

  return (
    <StudioHero
      canEdit={canEdit}
      cards={cards}
      firstRunNextStep={nextStepCard}
      gated={gated}
      paidPlan={paidPlan}
      roleNotice={roleNotice}
      startPost={startPost}
    />
  )
}
