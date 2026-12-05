'use client'

import * as React from 'react'
import { useRouter } from 'next/navigation'
import { ArrowRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowRight'
import { LinkSimpleIcon } from '@phosphor-icons/react/dist/ssr/LinkSimple'
import { SparkleIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { z } from 'zod'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import type { repurposeUrlContract } from '@/lib/api/contracts/audience-engage'
import { call, draftsApi } from '@/lib/content-drafts/client'
import { draftChannelSchema, type DraftChannel } from '@/lib/write/document'
import { importedBody } from '@/lib/write/import-text'

type RepurposeResponse = z.infer<typeof repurposeUrlContract.output>

const repurposeResponseSchema: z.ZodType<RepurposeResponse> = z.object({
  posts: z.array(
    z.object({
      caption: z.string(),
      channel: draftChannelSchema,
      suggestedVisual: z.string(),
    })
  ),
  sourceTitle: z.string(),
  sourceUrl: z.string(),
})

const CHANNEL_CHOICES: readonly { id: DraftChannel; label: string }[] = [
  { id: 'x', label: 'X' },
  { id: 'linkedin', label: 'LinkedIn' },
  { id: 'bluesky', label: 'Bluesky' },
  { id: 'threads', label: 'Threads' },
]

export function isSafeRepurposeUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw.trim())
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
  } catch {
    return false
  }
}

/**
 * Review a public URL handed over via `/publish?repurpose=...` before running
 * Shots' SSRF-safe URL Repurposer. Navigation itself never fetches or mutates.
 */
export function ImportRepurpose({
  url: initialUrl,
  socialSetId,
}: {
  url: string
  socialSetId?: string
}) {
  const [url, setUrl] = React.useState(initialUrl.trim().slice(0, 2_000))
  const [channels, setChannels] = React.useState<DraftChannel[]>(['x', 'linkedin'])
  const [busy, setBusy] = React.useState(false)
  const [creatingIndex, setCreatingIndex] = React.useState<number | null>(null)
  const [error, setError] = React.useState('')
  const [result, setResult] = React.useState<RepurposeResponse | null>(null)
  const router = useRouter()

  const toggleChannel = (channel: DraftChannel) => {
    setChannels((prev) =>
      prev.includes(channel) ? prev.filter((item) => item !== channel) : [...prev, channel]
    )
  }

  const runRepurpose = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (busy) return
    const trimmed = url.trim()
    if (!isSafeRepurposeUrl(trimmed)) {
      setError('Enter a valid public http(s) URL to repurpose.')
      return
    }
    if (channels.length === 0) {
      setError('Select at least one channel.')
      return
    }
    setBusy(true)
    setError('')
    try {
      const payload = await call<unknown>('/api/v1/content-drafts/repurpose-url', {
        method: 'POST',
        body: {
          channels,
          socialSetId,
          url: trimmed,
        },
      })
      const parsed = repurposeResponseSchema.safeParse(payload)
      if (!parsed.success) {
        throw new Error('Shots returned an unexpected repurpose response.')
      }
      setResult(parsed.data)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not repurpose that URL.')
    } finally {
      setBusy(false)
    }
  }

  const openAsDraft = async (caption: string, index: number) => {
    if (creatingIndex !== null) return
    setCreatingIndex(index)
    setError('')
    try {
      const draft = await draftsApi.create({
        socialSetId,
        body: importedBody([caption]),
      })
      router.replace(`/publish/${draft.id}`)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not create draft.')
      setCreatingIndex(null)
    }
  }

  return (
    <div className="mx-auto grid w-full max-w-2xl gap-4 p-6">
      <form className="grid gap-3" onSubmit={(event) => void runRepurpose(event)}>
        <h1 className="flex items-center gap-2 font-medium">
          <LinkSimpleIcon aria-hidden="true" size={18} />
          Repurpose URL
        </h1>
        <p className="text-sm text-muted-foreground">
          Confirm the public article or changelog URL and channels before Shots fetches and drafts
          channel-tailored posts.
        </p>
        <div className="grid gap-1.5">
          <Label htmlFor="import-repurpose-url">Public URL</Label>
          <Input
            id="import-repurpose-url"
            type="url"
            value={url}
            maxLength={2_000}
            onChange={(event) => setUrl(event.target.value)}
            placeholder="https://example.com/changelog"
            required
          />
        </div>
        <div className="flex flex-wrap gap-4">
          {CHANNEL_CHOICES.map((choice) => (
            <Label
              className="flex cursor-pointer items-center gap-2 text-sm font-normal"
              key={choice.id}
            >
              <Checkbox
                checked={channels.includes(choice.id)}
                onCheckedChange={() => toggleChannel(choice.id)}
              />
              <span>{choice.label}</span>
            </Label>
          ))}
        </div>
        {error ? (
          <p className="text-sm text-red-700 dark:text-red-300" role="alert">
            {error}
          </p>
        ) : null}
        <div>
          <Button disabled={busy || channels.length === 0 || !url.trim()} type="submit">
            <SparkleIcon aria-hidden="true" size={16} />
            {busy ? 'Fetching & drafting…' : 'Repurpose URL'}
          </Button>
        </div>
      </form>

      {result ? (
        <div className="grid gap-3 border-t border-border pt-4">
          <p className="text-sm text-muted-foreground">
            Source: <span className="font-medium text-foreground">{result.sourceTitle}</span>
          </p>
          {result.posts.map((post, index) => (
            <div
              className="grid gap-2 rounded-lg border border-border p-4"
              key={`${post.channel}-${index}`}
            >
              <span className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
                {post.channel}
              </span>
              <p className="whitespace-pre-wrap text-sm">{post.caption}</p>
              {post.suggestedVisual ? (
                <p className="text-xs text-muted-foreground">
                  Suggested visual: {post.suggestedVisual}
                </p>
              ) : null}
              <div>
                <Button
                  disabled={creatingIndex !== null}
                  onClick={() => void openAsDraft(post.caption, index)}
                  size="sm"
                  type="button"
                  variant="outline"
                >
                  {creatingIndex === index ? 'Creating draft…' : 'Open as draft'}
                  <ArrowRightIcon aria-hidden="true" size={14} />
                </Button>
              </div>
            </div>
          ))}
        </div>
      ) : null}
    </div>
  )
}
