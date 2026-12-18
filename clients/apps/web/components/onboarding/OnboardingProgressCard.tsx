'use client'

import { CheckCircleIcon } from '@phosphor-icons/react/dist/ssr/CheckCircle'
import { SpinnerGapIcon } from '@phosphor-icons/react/dist/ssr/SpinnerGap'
import { XIcon as X } from '@phosphor-icons/react/dist/ssr/X'
import Link from 'next/link'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import type { StoredOnboardingRun } from '@/lib/tenant/onboarding-runs'
import { useTRPC } from '@/lib/trpc/react'
import { isTerminal, stageLabel, useOnboardingRun } from './run-progress'

/** Finished runs stay briefly as a non-blocking status pill before auto-clearing. */
export const SHOW_FINISHED_MS = 15_000

const dismissedKey = (runId: string) => `onboarding-card-dismissed:${runId}`
const toastedKey = (runId: string) => `onboarding-toast-shown:${runId}`

const HEADINGS: Record<string, string> = {
  cancelled: 'Product brief setup stopped',
  completed: 'Product brief ready',
  failed: 'Product brief setup did not finish',
  partial: 'Product brief partially ready',
}

function readFlag(key: string): boolean {
  if (typeof window === 'undefined') return false
  try {
    return window.localStorage.getItem(key) === '1'
  } catch {
    return false
  }
}

function writeFlag(key: string): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(key, '1')
  } catch {
    // Storage unavailable; flag still persists in component state for this session.
  }
}

function StatusPill({ initial }: { initial: StoredOnboardingRun }) {
  const { lost, run, retry } = useOnboardingRun(initial)
  const [dismissed, setDismissed] = useState(() => readFlag(dismissedKey(initial.id)))
  const running = !isTerminal(run.status)
  const finishedAt = run.completedAt?.getTime() ?? 0
  const [expired, setExpired] = useState(
    () => !running && Date.now() - finishedAt > SHOW_FINISHED_MS
  )

  // Auto-clear the finished status pill after SHOW_FINISHED_MS so it never lingers.
  useEffect(() => {
    if (running || dismissed) return
    const remaining = SHOW_FINISHED_MS - (Date.now() - finishedAt)
    if (remaining <= 0) {
      setExpired(true)
      return
    }
    const timer = window.setTimeout(() => setExpired(true), remaining)
    return () => window.clearTimeout(timer)
  }, [dismissed, finishedAt, running])

  // Notify once with a non-blocking toast when a recent run completes.
  useEffect(() => {
    if (running || dismissed) return
    if (Date.now() - finishedAt > SHOW_FINISHED_MS) return
    const key = toastedKey(run.id)
    if (readFlag(key)) return
    writeFlag(key)
    const title = HEADINGS[run.status] ?? 'Product brief updated'
    const description =
      run.status === 'completed'
        ? `${run.pagesProcessed} pages reviewed. You can refine it any time.`
        : run.errorMessage || undefined
    if (run.status === 'completed') {
      toast.success(title, { description, id: `product-brief:${run.id}` })
    } else if (run.status === 'failed') {
      toast.error(title, { description, id: `product-brief:${run.id}` })
    } else {
      toast.info(title, { description, id: `product-brief:${run.id}` })
    }
  }, [dismissed, finishedAt, run.errorMessage, run.id, run.pagesProcessed, run.status, running])

  if (dismissed || (!running && expired)) return null

  const label = lost
    ? 'Product brief status paused'
    : running
      ? 'Setting up your product brief'
      : (HEADINGS[run.status] ?? 'Product brief ready')
  const detail = lost
    ? 'Connection lost'
    : running
      ? `${stageLabel(run)} · ${run.progress}%`
      : `${run.pagesProcessed} pages read`

  return (
    <aside
      aria-label="Product brief setup"
      className="fixed right-4 bottom-4 z-40 flex max-w-sm items-center gap-2.5 rounded-full border border-border bg-popover py-2 pr-2.5 pl-3.5 text-xs shadow-[var(--shadow-float)]"
      data-testid="onboarding-progress-pill"
    >
      {running ? (
        <SpinnerGapIcon
          aria-hidden="true"
          className="size-3.5 shrink-0 animate-spin text-muted-foreground"
        />
      ) : (
        <CheckCircleIcon aria-hidden="true" className="size-3.5 shrink-0 text-foreground" />
      )}
      <div className="min-w-0 flex-1">
        <p className="truncate font-medium text-foreground">{label}</p>
        <div className="mt-0.5 flex items-center gap-2">
          <span aria-live="polite" className="truncate text-label text-muted-foreground">
            {detail}
          </span>
          <div
            aria-label="Product brief progress"
            aria-valuemax={100}
            aria-valuemin={0}
            aria-valuenow={run.progress}
            className="h-1 w-12 shrink-0 overflow-hidden rounded-full bg-foreground/[0.08]"
            role="progressbar"
          >
            <div
              className="h-full bg-foreground transition-all"
              style={{ width: `${run.progress}%` }}
            />
          </div>
        </div>
      </div>
      {lost ? (
        <Button
          className="h-6 rounded-full px-2 text-xs"
          onClick={retry}
          size="sm"
          variant="outline"
        >
          Retry
        </Button>
      ) : (
        <Link
          className="shrink-0 text-xs font-medium text-foreground/80 underline underline-offset-4 hover:text-foreground"
          href="/settings/product"
        >
          Review
        </Link>
      )}
      <Button
        aria-label="Dismiss"
        className="grid size-6 shrink-0 place-items-center rounded-full text-muted-foreground hover:bg-foreground/[0.06] hover:text-foreground"
        onClick={() => {
          setDismissed(true)
          writeFlag(dismissedKey(run.id))
        }}
        size={null}
        type="button"
        variant="custom"
      >
        <X aria-hidden className="size-3.5" />
      </Button>
    </aside>
  )
}

/**
 * Compact, non-blocking status indicator that follows the background site read
 * after onboarding, emits a one-time toast when the product brief is ready,
 * and auto-clears shortly after completion instead of lingering over the UI.
 */
export function OnboardingProgressCard() {
  // Cached: the shell remounts on every page, and asking each time cost a request per click.
  const trpc = useTRPC()
  const run = useQuery(trpc.onboarding.latest.queryOptions()).data?.run ?? null
  return run ? <StatusPill initial={run} key={run.id} /> : null
}
