'use client'

import { PencilSimpleIcon } from '@phosphor-icons/react/dist/ssr/PencilSimple'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { type SignupSource, signupSourceSchema } from 'screenshot-studio-backend-sdk'
import { TimeZonePicker } from '@/components/settings/TimeZonePicker'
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
import { trackFunnelEvent } from '@/lib/analytics'
import { platformHref } from '@/lib/platform/navigation'
import { browserTimeZone } from '@/lib/time-zones'
import { useTRPCClient } from '@/lib/trpc/react'
import { workspaceInitials } from '@/lib/workspace/initials'
import { workspaceCreateSchema } from '@/lib/workspace/input-schemas'
import type { WorkspaceCreateInput } from '@/lib/workspace/schemas'
import { getAuthErrorMessage } from './error-message'
import { authInputClassName, FormAlert, SubmitButton } from './fields'

/**
 * The answers to "Where did you hear about us?", in the order the form shows
 * them. The values come from the backend SDK; a value without a label here
 * fails the type check.
 */
const SIGNUP_SOURCE_LABELS: Record<SignupSource, string> = {
  search: 'Search',
  ai_assistant: 'AI assistant',
  x: 'X (Twitter)',
  linkedin: 'LinkedIn',
  youtube: 'YouTube',
  tiktok_instagram: 'TikTok / Instagram',
  reddit: 'Reddit',
  product_hunt_hacker_news: 'Product Hunt / HN',
  friend_colleague: 'Friend or teammate',
  newsletter_blog_podcast: 'Newsletter / podcast',
  event_community: 'Event or community',
  other: 'Other',
}

function slugify(value: string): string {
  return value
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/(^-|-$)/g, '')
}

export function OnboardingForm() {
  const trpcClient = useTRPCClient()
  const [error, setError] = useState<string | null>(null)
  const [isHydrated, setIsHydrated] = useState(false)
  const [isSubmitting, setIsSubmitting] = useState(false)
  // The name input stays uncontrolled so text typed before hydration is kept;
  // this state drives the live slug preview and footer card.
  const [name, setName] = useState('')
  const [timeZone, setTimeZone] = useState('UTC')
  useEffect(() => setTimeZone(browserTimeZone()), [])
  const [slug, setSlug] = useState('')
  const [editingSlug, setEditingSlug] = useState(false)
  // Where they heard about Shots: optional, so nothing is picked at first.
  const [heardAbout, setHeardAbout] = useState<SignupSource | null>(null)
  const [heardAboutDetail, setHeardAboutDetail] = useState('')
  const heardAboutTrigger = useRef<HTMLButtonElement>(null)
  const nameInputRef = useRef<HTMLInputElement>(null)
  const slugInputRef = useRef<HTMLInputElement>(null)
  const editUrlButtonRef = useRef<HTMLButtonElement>(null)
  // Once someone types their own slug, the name stops overwriting it.
  const slugEdited = useRef(false)
  const attempt = useRef<WorkspaceCreateInput | null>(null)
  const pending = useRef(false)

  function syncSlugFromName(value: string) {
    if (slugEdited.current) return
    const generated = slugify(value)
    if (slugInputRef.current) slugInputRef.current.value = generated
    setSlug(generated)
  }

  function openSlugEditor() {
    setEditingSlug(true)
    requestAnimationFrame(() => slugInputRef.current?.focus())
  }

  function closeSlugEditor() {
    setEditingSlug(false)
    requestAnimationFrame(() => editUrlButtonRef.current?.focus())
  }

  useEffect(() => {
    setIsHydrated(true)
    const typed = nameInputRef.current?.value ?? ''
    setName(typed)
    if (slugInputRef.current?.value) {
      slugEdited.current = true
      setSlug(slugInputRef.current.value)
    } else {
      syncSlugFromName(typed)
    }
  }, [])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending.current) return
    setError(null)
    const formData = new FormData(event.currentTarget)
    const typedName = String(formData.get('name') ?? '')
    const typedSlug = String(formData.get('slug') ?? '').trim()
    const detail = heardAboutDetail.trim()
    const input = workspaceCreateSchema.safeParse({
      name: typedName,
      slug: typedSlug || slugify(typedName),
      timeZone,
      heardAbout: heardAbout
        ? { source: heardAbout, ...(heardAbout === 'other' && detail ? { detail } : {}) }
        : undefined,
    })
    if (!input.success) {
      if (input.error.issues.some((issue) => issue.path[0] === 'slug')) {
        openSlugEditor()
      }
      setError(input.error.issues[0]?.message ?? 'Check the workspace name.')
      return
    }

    const sameHeardAbout =
      attempt.current?.heardAbout?.source === input.data.heardAbout?.source &&
      attempt.current?.heardAbout?.detail === input.data.heardAbout?.detail
    if (
      attempt.current?.name !== input.data.name ||
      attempt.current?.slug !== input.data.slug ||
      attempt.current?.timeZone !== input.data.timeZone ||
      !sameHeardAbout
    ) {
      attempt.current = { ...input.data, idempotencyKey: crypto.randomUUID() }
    }
    pending.current = true
    setIsSubmitting(true)
    try {
      await trpcClient.workspace.create.mutate(attempt.current)
      trackFunnelEvent('workspace_created', {
        custom_slug: slugEdited.current,
        has_attribution: Boolean(attempt.current.heardAbout),
      })
      window.location.assign(platformHref(window.location.pathname, '/onboarding/plan'))
    } catch (requestError) {
      const message = getAuthErrorMessage(requestError, 'Could not create the workspace.')
      if (/slug|url/i.test(message)) openSlugEditor()
      setError(message)
      setIsSubmitting(false)
      pending.current = false
    }
  }

  const previewSlug = slug || slugify(name) || 'acme-studio'

  return (
    <form className="flex flex-1 flex-col justify-between" onSubmit={handleSubmit}>
      <div className="mx-auto flex w-full max-w-lg flex-1 flex-col justify-center gap-6 px-6 py-8 md:py-10">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-white">
            Create your workspace
          </h1>
          <p className="mt-1.5 text-sm leading-relaxed text-neutral-400">
            A shared home for your brand, visuals, and release campaigns. You can rename it any
            time.
          </p>
        </div>

        <div className="space-y-2.5">
          <Label className="text-sm font-medium text-neutral-200" htmlFor="workspace-name">
            Workspace name
          </Label>
          <Input
            autoComplete="organization"
            autoFocus
            className={`${authInputClassName} h-11 text-[15px] text-white placeholder:text-neutral-400`}
            disabled={isSubmitting}
            id="workspace-name"
            name="name"
            onChange={(event) => {
              setName(event.target.value)
              syncSlugFromName(event.target.value)
            }}
            placeholder="Acme Studio"
            ref={nameInputRef}
            required
          />

          {editingSlug ? (
            <div className="space-y-1.5 pt-1">
              <div className="flex items-center justify-between gap-2">
                <Label className="text-xs font-medium text-neutral-300" htmlFor="workspace-slug">
                  Workspace URL
                </Label>
                <Button
                  className="h-auto p-0 text-xs text-neutral-300 hover:text-white"
                  disabled={isSubmitting}
                  onClick={closeSlugEditor}
                  size={null}
                  type="button"
                  variant="link"
                >
                  Done
                </Button>
              </div>
              <div className="flex h-10 items-center rounded-lg border border-white/[0.1] bg-white/[0.03] px-3 transition-[color,box-shadow] focus-within:border-white/30 focus-within:ring-[3px] focus-within:ring-white/10">
                <span className="shrink-0 text-sm text-neutral-400 select-none">shots.app/</span>
                <Input
                  aria-describedby="workspace-slug-hint"
                  className="h-full min-w-0 flex-1 border-0 bg-transparent px-0.5 text-sm text-white shadow-none outline-none placeholder:text-neutral-400 focus-visible:border-0 focus-visible:ring-0 dark:bg-transparent"
                  defaultValue={slug || slugify(name)}
                  disabled={isSubmitting}
                  id="workspace-slug"
                  name="slug"
                  onChange={(event) => {
                    setSlug(event.target.value)
                    slugEdited.current = event.target.value !== ''
                  }}
                  pattern="[a-z0-9]+(?:-[a-z0-9]+)*"
                  placeholder="acme-studio"
                  ref={slugInputRef}
                />
              </div>
              <p className="text-xs text-neutral-400" id="workspace-slug-hint">
                Lowercase letters, numbers, and hyphens only.
              </p>
            </div>
          ) : (
            <div className="flex items-center justify-between gap-3 pt-0.5 text-xs text-neutral-400">
              <input name="slug" type="hidden" value={slug} />
              <span className="truncate font-mono text-neutral-400">
                shots.app/<span className="text-neutral-200">{previewSlug}</span>
              </span>
              <Button
                className="h-auto shrink-0 gap-1 p-0 text-xs text-neutral-400 hover:text-white"
                disabled={isSubmitting}
                onClick={openSlugEditor}
                ref={editUrlButtonRef}
                size={null}
                type="button"
                variant="link"
              >
                <PencilSimpleIcon aria-hidden="true" className="size-3" />
                Edit URL
              </Button>
            </div>
          )}
        </div>

        <TimeZonePicker
          className="[&_button]:h-10 [&_button]:rounded-lg [&_button]:border-white/[0.08] [&_button]:bg-white/[0.03] [&_button]:text-white [&_label]:text-sm [&_label]:font-medium [&_label]:text-neutral-200"
          disabled={isSubmitting}
          label="Workspace time zone"
          onChange={setTimeZone}
          value={timeZone}
        />

        <div className="space-y-2">
          <div className="flex items-baseline justify-between gap-3">
            <Label className="text-sm font-medium text-neutral-200" htmlFor="heard-about">
              Where did you hear about us?{' '}
              <span className="font-normal text-neutral-400">Optional</span>
            </Label>
            {heardAbout ? (
              <Button
                className="h-auto p-0 text-xs text-neutral-400 hover:text-neutral-200"
                disabled={isSubmitting}
                onClick={() => {
                  setHeardAbout(null)
                  setHeardAboutDetail('')
                  // The button goes away with the answer: keep keyboard focus on the select.
                  heardAboutTrigger.current?.focus()
                }}
                size={null}
                type="button"
                variant="link"
              >
                Clear
              </Button>
            ) : null}
          </div>
          <Select
            disabled={isSubmitting}
            onValueChange={(value) => {
              const parsed = signupSourceSchema.parse(value)
              setHeardAbout(parsed)
              if (parsed !== 'other') setHeardAboutDetail('')
            }}
            value={heardAbout ?? ''}
          >
            <SelectTrigger
              className="h-10 w-full rounded-lg border-white/[0.08] bg-white/[0.03] text-sm text-white data-[placeholder]:text-neutral-400"
              id="heard-about"
              ref={heardAboutTrigger}
            >
              <SelectValue placeholder="Choose an option" />
            </SelectTrigger>
            <SelectContent>
              {(Object.entries(SIGNUP_SOURCE_LABELS) as [SignupSource, string][]).map(
                ([value, label]) => (
                  <SelectItem key={value} value={value}>
                    {label}
                  </SelectItem>
                )
              )}
            </SelectContent>
          </Select>
          {heardAbout === 'other' ? (
            <Input
              aria-label="Where else did you hear about us?"
              className={`${authInputClassName} text-white placeholder:text-neutral-400`}
              disabled={isSubmitting}
              maxLength={200}
              onChange={(event) => setHeardAboutDetail(event.target.value)}
              placeholder="A talk, a teammate, a post…"
              value={heardAboutDetail}
            />
          ) : null}
        </div>
        {error ? <FormAlert>{error}</FormAlert> : null}
      </div>

      <div className="sticky bottom-0 z-10 flex items-center justify-between gap-4 border-t border-white/[0.08] bg-[#09090b] px-6 py-4">
        <div className="flex min-w-0 items-center gap-3">
          <span
            aria-hidden="true"
            className="grid size-9 shrink-0 place-items-center rounded-lg border border-white/[0.14] bg-white/[0.06] text-xs font-semibold tracking-tight text-white"
          >
            {workspaceInitials(name) || 'S'}
          </span>
          <span className="min-w-0">
            <span className="block truncate text-sm font-medium text-white">
              {name.trim() || 'Your workspace'}
            </span>
            <span className="block truncate font-mono text-xs text-neutral-400">
              shots.app/{previewSlug}
            </span>
          </span>
        </div>
        <div className="shrink-0">
          <SubmitButton busy={isSubmitting} busyLabel="Creating workspace…" disabled={!isHydrated}>
            Create workspace
          </SubmitButton>
        </div>
      </div>
    </form>
  )
}
