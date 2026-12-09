'use client'

import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { Renderer, type OpenUIError } from '@openuidev/react-lang'
import { CheckIcon } from '@phosphor-icons/react/dist/ssr/Check'
import { CodeIcon } from '@phosphor-icons/react/dist/ssr/Code'
import { CopyIcon } from '@phosphor-icons/react/dist/ssr/Copy'
import { DeviceMobileIcon } from '@phosphor-icons/react/dist/ssr/DeviceMobile'
import { DesktopIcon } from '@phosphor-icons/react/dist/ssr/Desktop'
import { SparkleIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { SpinnerGapIcon } from '@phosphor-icons/react/dist/ssr/SpinnerGap'
import { WarningCircleIcon } from '@phosphor-icons/react/dist/ssr/WarningCircle'
import { toast } from 'sonner'
import { Pill } from '@/components/platform-ui'
import { Button } from '@/components/ui/button'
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
  OPENUI_EMAIL_BRIEF_MAX,
  openUiEmailStreamLineSchema,
  type OpenUiEmailDraft,
  type OpenUiEmailGenerateRequest,
  type OpenUiEmailGenerateResponse,
} from '@/lib/api/contracts/openui'
import { cn } from '@/lib/utils'
import { OpenUiErrorBoundary } from './OpenUiErrorBoundary'
import { shotsEmailOpenUiLibrary } from './email-library'

type EmailTone = OpenUiEmailGenerateRequest['tone']
type PreviewTab = 'preview' | 'source' | 'html'

/**
 * Streaming OpenUI Release Email Designer for `/publish/email`.
 *
 * Calls `POST /api/ai/openui/email`, renders the OpenUI Lang stream live in an
 * inbox preview, exposes compiled table-safe email HTML, and applies extracted
 * subject/summary/CTA fields directly into `BroadcastComposer`.
 */
export default function EmailOpenUiDesigner({
  onApplyDraft,
}: {
  onApplyDraft: (draft: OpenUiEmailDraft) => void
}) {
  const toneSelectId = useId()
  const [brief, setBrief] = useState('')
  const [ctaUrl, setCtaUrl] = useState('')
  const [tone, setTone] = useState<EmailTone>('product-launch')
  const [streaming, setStreaming] = useState(false)
  const [program, setProgram] = useState('')
  const [result, setResult] = useState<OpenUiEmailGenerateResponse | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [renderErrors, setRenderErrors] = useState<OpenUIError[]>([])
  const [tab, setTab] = useState<PreviewTab>('preview')
  const [viewport, setViewport] = useState<'desktop' | 'mobile'>('desktop')
  const [copiedHtml, setCopiedHtml] = useState(false)
  const controllerRef = useRef<AbortController | null>(null)
  const copyTimerRef = useRef<number | null>(null)

  useEffect(
    () => () => {
      controllerRef.current?.abort()
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current)
    },
    []
  )

  const blockingRenderErrors = useMemo(
    () => renderErrors.filter((item) => item.severity !== 'warning'),
    [renderErrors]
  )

  async function generate(event: React.FormEvent) {
    event.preventDefault()
    const trimmedBrief = brief.trim()
    if (streaming || trimmedBrief.length < 4) return

    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    setStreaming(true)
    setError(null)
    setRenderErrors([])
    setResult(null)
    setProgram('')
    setTab('preview')

    let rafId: number | null = null
    let streamed = ''
    const scheduleProgramUpdate = () => {
      if (typeof window === 'undefined' || typeof window.requestAnimationFrame !== 'function') {
        setProgram(streamed)
        return
      }
      if (rafId !== null) return
      rafId = window.requestAnimationFrame(() => {
        rafId = null
        setProgram(streamed)
      })
    }

    try {
      const response = await fetch('/api/ai/openui/email', {
        body: JSON.stringify({
          brief: trimmedBrief,
          ...(ctaUrl.trim() ? { ctaUrl: ctaUrl.trim() } : {}),
          tone,
        }),
        headers: { 'content-type': 'application/json' },
        method: 'POST',
        signal: controller.signal,
      })

      if (!response.ok) {
        const body = (await response.json().catch(() => null)) as { error?: string } | null
        throw new Error(body?.error || 'Could not generate email.')
      }
      if (!response.body) {
        throw new Error('The email stream was empty. Try again.')
      }

      const reader = response.body.pipeThrough(new TextDecoderStream()).getReader()
      let buffer = ''
      let receivedReply = false

      const processLine = (raw: string) => {
        if (!raw.trim()) return
        const line = openUiEmailStreamLineSchema.parse(JSON.parse(raw))
        if (line.type === 'text') {
          streamed += line.text
          scheduleProgramUpdate()
        } else if (line.type === 'error') {
          throw new Error(line.error)
        } else if (line.type === 'reply') {
          if (rafId !== null && typeof window !== 'undefined') {
            window.cancelAnimationFrame(rafId)
            rafId = null
          }
          receivedReply = true
          setProgram(line.reply.program)
          setResult(line.reply)
        }
      }

      for (;;) {
        const { done, value } = await reader.read()
        buffer += value ?? ''
        const lines = buffer.split('\n')
        buffer = lines.pop() ?? ''
        for (const raw of lines) processLine(raw)
        if (done) {
          if (buffer.trim()) processLine(buffer)
          break
        }
      }

      if (!receivedReply) {
        throw new Error('The email generator stopped before it finished. Try again.')
      }
    } catch (failure) {
      if (!controller.signal.aborted) {
        setError(failure instanceof Error ? failure.message : 'Could not generate email.')
      }
    } finally {
      if (rafId !== null && typeof window !== 'undefined') {
        window.cancelAnimationFrame(rafId)
      }
      if (controllerRef.current === controller) {
        controllerRef.current = null
        setStreaming(false)
      }
    }
  }

  function copyHtml() {
    if (!result?.html || !navigator.clipboard?.writeText) return
    void navigator.clipboard.writeText(result.html).then(
      () => {
        setCopiedHtml(true)
        toast.success('Copied table-safe email HTML.')
        if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current)
        copyTimerRef.current = window.setTimeout(() => {
          copyTimerRef.current = null
          setCopiedHtml(false)
        }, 1_500)
      },
      () => toast.error('Could not copy email HTML.')
    )
  }

  return (
    <div className="flex flex-col gap-4 px-4 py-4" data-openui-email-designer>
      <form className="grid gap-3" onSubmit={(event) => void generate(event)}>
        <div className="grid gap-1.5">
          <div className="flex items-center justify-between gap-2">
            <Label className="text-caption text-muted-foreground" htmlFor="openui-email-brief">
              What shipped in this release?
            </Label>
            <Pill tone="blue">OpenUI · Email</Pill>
          </div>
          <Textarea
            id="openui-email-brief"
            maxLength={OPENUI_EMAIL_BRIEF_MAX}
            onChange={(event) => setBrief(event.target.value)}
            placeholder="Describe new features, speed improvements, fixes, or customer outcomes…"
            rows={3}
            value={brief}
          />
        </div>

        <div className="grid gap-3 sm:grid-cols-5">
          <div className="grid gap-1.5 sm:col-span-2">
            <Label className="text-caption text-muted-foreground" htmlFor={toneSelectId}>
              Tone
            </Label>
            <Select onValueChange={(value) => setTone(value as EmailTone)} value={tone}>
              <SelectTrigger className="w-full" id={toneSelectId} size="sm">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="product-launch">Product launch</SelectItem>
                <SelectItem value="concise">Concise update</SelectItem>
                <SelectItem value="technical">Technical changelog</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5 sm:col-span-3">
            <Label className="text-caption text-muted-foreground" htmlFor="openui-email-cta">
              Optional CTA URL (https://)
            </Label>
            <Input
              id="openui-email-cta"
              onChange={(event) => setCtaUrl(event.target.value)}
              placeholder="https://yourproduct.com/changelog"
              type="url"
              value={ctaUrl}
            />
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-caption text-muted-foreground">
            Streams structured OpenUI Lang and compiles table-safe email HTML.
          </span>
          <Button disabled={streaming || brief.trim().length < 4} size="sm" type="submit">
            {streaming ? (
              <>
                <SpinnerGapIcon aria-hidden="true" className="size-3.5 animate-spin" />
                Designing email…
              </>
            ) : (
              <>
                <SparkleIcon aria-hidden="true" className="size-3.5" />
                Generate with OpenUI
              </>
            )}
          </Button>
        </div>
      </form>

      {error ? <p className="text-xs text-destructive">{error}</p> : null}

      {program ? (
        <div className="space-y-3 rounded-xl border border-border bg-muted/20 p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1">
              <Button
                onClick={() => setTab('preview')}
                size="sm"
                type="button"
                variant={tab === 'preview' ? 'secondary' : 'ghost'}
              >
                Preview
              </Button>
              <Button
                onClick={() => setTab('source')}
                size="sm"
                type="button"
                variant={tab === 'source' ? 'secondary' : 'ghost'}
              >
                <CodeIcon aria-hidden="true" className="size-3.5" />
                OpenUI
              </Button>
              {result?.html ? (
                <Button
                  onClick={() => setTab('html')}
                  size="sm"
                  type="button"
                  variant={tab === 'html' ? 'secondary' : 'ghost'}
                >
                  HTML
                </Button>
              ) : null}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              {tab === 'preview' ? (
                <div className="flex items-center gap-0.5 rounded-md border border-border bg-background p-0.5">
                  <Button
                    aria-label="Desktop email preview"
                    className="h-6 px-2"
                    onClick={() => setViewport('desktop')}
                    size="sm"
                    type="button"
                    variant={viewport === 'desktop' ? 'secondary' : 'ghost'}
                  >
                    <DesktopIcon aria-hidden="true" className="size-3.5" />
                  </Button>
                  <Button
                    aria-label="Mobile email preview"
                    className="h-6 px-2"
                    onClick={() => setViewport('mobile')}
                    size="sm"
                    type="button"
                    variant={viewport === 'mobile' ? 'secondary' : 'ghost'}
                  >
                    <DeviceMobileIcon aria-hidden="true" className="size-3.5" />
                  </Button>
                </div>
              ) : null}

              {result?.html ? (
                <Button onClick={copyHtml} size="sm" type="button" variant="outline">
                  {copiedHtml ? (
                    <>
                      <CheckIcon aria-hidden="true" className="size-3.5" />
                      Copied HTML
                    </>
                  ) : (
                    <>
                      <CopyIcon aria-hidden="true" className="size-3.5" />
                      Copy HTML
                    </>
                  )}
                </Button>
              ) : null}

              {result?.draft ? (
                <Button
                  onClick={() => {
                    onApplyDraft(result.draft!)
                    toast.success('Applied OpenUI email draft to the broadcast composer.')
                  }}
                  size="sm"
                  type="button"
                >
                  Apply to composer
                </Button>
              ) : null}
            </div>
          </div>

          {!streaming && blockingRenderErrors.length > 0 ? (
            <div className="flex items-center gap-1.5 rounded-lg border border-amber-500/25 bg-amber-500/[0.08] px-2.5 py-1.5 text-xs text-amber-800 dark:text-amber-300">
              <WarningCircleIcon aria-hidden="true" className="size-3.5 shrink-0" />
              <span>
                {blockingRenderErrors.length} email layout{' '}
                {blockingRenderErrors.length === 1 ? 'issue' : 'issues'} detected.
              </span>
            </div>
          ) : null}

          {tab === 'preview' ? (
            <div
              className={cn(
                'mx-auto transition-[max-width]',
                viewport === 'mobile' ? 'max-w-[360px]' : 'w-full'
              )}
            >
              <OpenUiErrorBoundary fallbackCode={program}>
                <Renderer
                  isStreaming={streaming}
                  library={shotsEmailOpenUiLibrary}
                  onError={setRenderErrors}
                  response={program}
                />
              </OpenUiErrorBoundary>
            </div>
          ) : tab === 'source' ? (
            <pre className="max-h-72 overflow-auto rounded-lg border border-border bg-background p-3 font-mono text-xs leading-relaxed">
              <code>{program}</code>
            </pre>
          ) : (
            <pre className="max-h-72 overflow-auto rounded-lg border border-border bg-background p-3 font-mono text-xs leading-relaxed">
              <code>{result?.html ?? ''}</code>
            </pre>
          )}
        </div>
      ) : null}
    </div>
  )
}
