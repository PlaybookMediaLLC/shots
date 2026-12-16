'use client'

import { Fragment, type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useRouter } from 'next/navigation'
import {
  Renderer,
  type LibraryActionEvent,
  type OpenUIError,
} from '@openuidev/react-lang'
import { CheckIcon } from '@phosphor-icons/react/dist/ssr/Check'
import { CodeIcon } from '@phosphor-icons/react/dist/ssr/Code'
import { CopyIcon } from '@phosphor-icons/react/dist/ssr/Copy'
import { SparkleIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { WarningCircleIcon } from '@phosphor-icons/react/dist/ssr/WarningCircle'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { internalHref } from '@/lib/assistant/page-context'
import {
  formatOpenUiFollowUpMessage,
  formatOpenUiRepairPrompt,
  parseOpenUiReply,
  serializeOpenUiMessage,
} from '@/lib/openui/protocol'
import { SHOTS_OPENUI_LIBRARY_ID } from '@/lib/openui/spec'
import { OpenUiErrorBoundary } from './OpenUiErrorBoundary'
import { shotsOpenUiLibrary } from './library'
import { useShotsOpenUiToolProvider } from './tool-provider'

function OpenUiBlock({
  code,
  initialState,
  isStreaming,
  onFollowUp,
  onPrefillPrompt,
  onStateChange,
}: {
  code: string
  initialState?: Record<string, unknown>
  isStreaming: boolean
  onFollowUp?: (prompt: string) => void
  onPrefillPrompt?: (prompt: string) => void
  onStateChange?: (state: Record<string, unknown>) => void
}) {
  const router = useRouter()
  const toolProvider = useShotsOpenUiToolProvider()
  // Snapshot initialState once on mount so live edits never feed back into Renderer's initialState effect.
  const [hydratedInitialState] = useState<Record<string, unknown> | undefined>(() => initialState)
  const lastStateJsonRef = useRef<string>(hydratedInitialState ? JSON.stringify(hydratedInitialState) : '')
  const [showSource, setShowSource] = useState(false)
  const [copied, setCopied] = useState(false)
  const copyTimerRef = useRef<number | null>(null)
  const [errors, setErrors] = useState<OpenUIError[]>([])

  useEffect(
    () => () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current)
    },
    []
  )

  const blockingErrors = useMemo(
    () => errors.filter((error) => error.severity !== 'warning'),
    [errors]
  )

  const handleStateUpdate = useCallback(
    (nextState: Record<string, unknown>) => {
      if (isStreaming || !onStateChange) return
      const serialized = JSON.stringify(nextState)
      if (serialized === lastStateJsonRef.current) return
      lastStateJsonRef.current = serialized
      onStateChange(nextState)
    },
    [isStreaming, onStateChange]
  )

  const handleAction = useCallback(
    (event: LibraryActionEvent<typeof shotsOpenUiLibrary>) => {
      if (event.type === 'continue_conversation') {
        const prompt = formatOpenUiFollowUpMessage({
          context: event.params?.context,
          formState: event.formState,
          message: event.humanFriendlyMessage || 'Continue',
        })
        if (onFollowUp) onFollowUp(prompt)
        else onPrefillPrompt?.(prompt)
        return
      }

      if (event.type === 'open_url') {
        // Restrict hidden-URL button actions strictly to internal Shots routes (preventing phishing redirects).
        const rawUrl = typeof event.params?.url === 'string' ? event.params.url : ''
        const safePath = internalHref(rawUrl)
        if (!safePath) {
          toast.error('Only internal Shots routes can be opened from interactive cards.')
          return
        }
        router.push(safePath)
        return
      }

      if (event.type === 'Navigate') {
        const rawHref = typeof event.params?.href === 'string' ? event.params.href : ''
        const safePath = internalHref(rawHref)
        if (!safePath) {
          toast.error('Only internal Shots routes can be opened here.')
          return
        }
        router.push(safePath)
        return
      }

      if (event.type === 'CopyText') {
        const text = typeof event.params?.text === 'string' ? event.params.text : ''
        const label = typeof event.params?.label === 'string' ? event.params.label : undefined
        if (!text || !navigator.clipboard?.writeText) {
          toast.error('Clipboard is unavailable.')
          return
        }
        void navigator.clipboard.writeText(text).then(
          () => toast.success(label ? `Copied ${label}` : 'Copied to clipboard'),
          () => toast.error('Could not copy text.')
        )
        return
      }

      if (event.type === 'PrefillAssistant') {
        const prompt = typeof event.params?.prompt === 'string' ? event.params.prompt : ''
        if (prompt) onPrefillPrompt?.(prompt)
      }
    },
    [onFollowUp, onPrefillPrompt, router]
  )

  const copySource = () => {
    if (!navigator.clipboard?.writeText) return
    void navigator.clipboard.writeText(code).then(
      () => {
        setCopied(true)
        if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current)
        copyTimerRef.current = window.setTimeout(() => {
          copyTimerRef.current = null
          setCopied(false)
        }, 1_500)
      },
      () => toast.error('Could not copy OpenUI source.')
    )
  }

  const repairPrompt = useMemo(() => formatOpenUiRepairPrompt(errors), [errors])

  return (
    <div
      className="w-full space-y-2 rounded-xl border border-foreground/10 bg-foreground/[0.02] p-2.5"
      data-openui-surface="shots"
    >
      <div className="flex items-center justify-between gap-2 border-b border-foreground/[0.06] pb-1.5">
        <span className="inline-flex items-center gap-1 text-[0.6875rem] font-medium text-muted-foreground">
          <SparkleIcon aria-hidden="true" className="size-3 text-primary" />
          {isStreaming ? 'Generating interactive UI…' : 'Interactive UI · OpenUI'}
        </span>
        {!isStreaming ? (
          <div className="flex items-center gap-1">
            <Button
              aria-label={showSource ? 'Show preview' : 'Inspect OpenUI source'}
              className="h-5 gap-1 px-1.5 text-[0.6875rem] text-muted-foreground"
              onClick={() => setShowSource((current) => !current)}
              size="sm"
              type="button"
              variant="ghost"
            >
              <CodeIcon aria-hidden="true" className="size-3" />
              {showSource ? 'Preview' : 'Source'}
            </Button>
            <Button
              aria-label="Copy OpenUI Lang source"
              className="h-5 gap-1 px-1.5 text-[0.6875rem] text-muted-foreground"
              onClick={copySource}
              size="sm"
              type="button"
              variant="ghost"
            >
              {copied ? (
                <>
                  <CheckIcon aria-hidden="true" className="size-3" />
                  Copied
                </>
              ) : (
                <>
                  <CopyIcon aria-hidden="true" className="size-3" />
                  Copy
                </>
              )}
            </Button>
          </div>
        ) : null}
      </div>

      {showSource ? (
        <pre className="max-h-72 overflow-auto rounded-lg border border-foreground/10 bg-background p-2.5 font-mono text-[0.71875rem] leading-relaxed">
          <code>{code}</code>
        </pre>
      ) : (
        <OpenUiErrorBoundary fallbackCode={code}>
          <Renderer
            initialState={hydratedInitialState}
            isStreaming={isStreaming}
            library={shotsOpenUiLibrary}
            onAction={handleAction}
            onError={setErrors}
            onStateUpdate={handleStateUpdate}
            response={code}
            toolProvider={toolProvider}
          />
        </OpenUiErrorBoundary>
      )}

      {!isStreaming && blockingErrors.length > 0 && repairPrompt && onFollowUp ? (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-500/25 bg-amber-500/[0.08] px-2.5 py-1.5 text-[0.71875rem] text-amber-800 dark:text-amber-300">
          <span className="inline-flex items-center gap-1">
            <WarningCircleIcon aria-hidden="true" className="size-3.5 shrink-0" />
            {blockingErrors.length} UI schema{' '}
            {blockingErrors.length === 1 ? 'issue' : 'issues'} detected.
          </span>
          <Button
            className="h-6 px-2 text-[0.6875rem]"
            onClick={() => onFollowUp(repairPrompt)}
            size="sm"
            type="button"
            variant="outline"
          >
            Fix layout
          </Button>
        </div>
      ) : null}
    </div>
  )
}

/**
 * Lazy-loaded inline-mode OpenUI renderer for Shots Assistant and Campaign
 * Copilot threads. Decoupled from assistant-store so any surface can embed it
 * cleanly with isolated state persistence and action routing.
 */
export default function OpenUiMessage({
  isStreaming = false,
  onFollowUp,
  onPersistStoredMessage,
  onPrefillPrompt,
  renderMarkdown,
  text,
}: {
  isStreaming?: boolean
  onFollowUp?: (prompt: string) => void
  onPersistStoredMessage?: (serialized: string) => void
  onPrefillPrompt?: (prompt: string) => void
  renderMarkdown: (markdown: string) => ReactNode
  text: string
}) {
  const parsed = useMemo(
    () => parseOpenUiReply(text, { streaming: isStreaming }),
    [isStreaming, text]
  )

  const blockStatesRef = useRef<Record<string, Record<string, unknown>>>({})

  const handleBlockStateChange = useCallback(
    (blockIndex: number, blockState: Record<string, unknown>) => {
      if (isStreaming || !onPersistStoredMessage) return
      blockStatesRef.current[String(blockIndex)] = blockState
      const merged: Record<string, unknown> = {}
      for (const state of Object.values(blockStatesRef.current)) {
        Object.assign(merged, state)
      }
      onPersistStoredMessage(
        serializeOpenUiMessage({
          content: parsed.content,
          formState: merged,
          libraryId: parsed.attributes.library ?? SHOTS_OPENUI_LIBRARY_ID,
        })
      )
    },
    [isStreaming, onPersistStoredMessage, parsed.attributes.library, parsed.content]
  )

  return (
    <div className="w-full space-y-2.5">
      {parsed.segments.map((segment, index) =>
        segment.kind === 'markdown' ? (
          <Fragment key={`md-${index}`}>{renderMarkdown(segment.text)}</Fragment>
        ) : (
          <OpenUiBlock
            code={segment.code}
            initialState={parsed.formState}
            isStreaming={isStreaming && !segment.closed}
            key={`openui-${index}`}
            onFollowUp={onFollowUp}
            onPrefillPrompt={onPrefillPrompt}
            onStateChange={
              onPersistStoredMessage ? (state) => handleBlockStateChange(index, state) : undefined
            }
          />
        )
      )}
    </div>
  )
}
