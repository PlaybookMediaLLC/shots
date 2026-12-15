'use client'

import dynamic from 'next/dynamic'
import { useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { ArrowForwardIcon as ArrowRight, BrushIcon } from '@/components/platform-shell/icons'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { EmptyState } from '@/components/platform-ui'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button, buttonVariants } from '@/components/ui/button'
import { type BrandKit, fontName } from '@/lib/brand/kit'
import { deleteBrandKit, loadBrandKits, useBrandKits } from '@/lib/brand/library'
import { assetContentUrl } from '@/lib/editor/services'
import { useTRPCClient } from '@/lib/trpc/react'
import { cn } from '@/lib/utils'

const BrandKitDialog = dynamic(
  () => import('@/components/editor/brand/BrandKitDialog').then((m) => m.BrandKitDialog),
  { ssr: false }
)

const SETTINGS_HREF = '/settings/brand-kit'
const PRODUCT_BRIEF_HREF = '/settings/product'

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : 'That did not work. Try again.'
}

/**
 * The workspace's visual brand kits: logos, colours, and fonts.
 * Owners and admins create, edit, and delete kits inline here via the shared
 * BrandKitDialog without bouncing through Settings.
 */
export function BrandAssets({ organizationId }: { organizationId?: string } = {}) {
  const client = useTRPCClient()
  const { canManage, error, kits, loading } = useBrandKits()
  const [settled, setSettled] = useState(false)
  const [editing, setEditing] = useState<{ kit?: BrandKit } | null>(null)
  const [deleting, setDeleting] = useState<BrandKit | null>(null)
  const [deletePending, setDeletePending] = useState(false)
  const deleteInFlightRef = useRef(false)
  const mountedRef = useRef(true)
  const newKitButtonRef = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  const load = () => {
    void loadBrandKits(client)
      .catch(() => undefined)
      .finally(() => {
        if (mountedRef.current) setSettled(true)
      })
  }

  useEffect(() => {
    let cancelled = false
    void loadBrandKits(client)
      .catch(() => undefined)
      .finally(() => {
        if (!cancelled && mountedRef.current) setSettled(true)
      })
    return () => {
      cancelled = true
    }
  }, [client, organizationId])

  useEffect(() => {
    if (!canManage) {
      setEditing(null)
      setDeleting(null)
      return
    }
    if (!loading && deleting && !kits.some((kit) => kit.id === deleting.id)) {
      setDeleting(null)
    }
  }, [canManage, deleting, kits, loading])

  const confirmDelete = async () => {
    if (!deleting || deleteInFlightRef.current) return
    const kit = deleting
    deleteInFlightRef.current = true
    setDeletePending(true)
    try {
      await deleteBrandKit(client, kit)
      if (!mountedRef.current) return
      setDeleting(null)
      toast.success(`Deleted ${kit.name}`)
    } catch (failure: unknown) {
      if (!mountedRef.current) return
      toast.error(errorMessage(failure))
    } finally {
      deleteInFlightRef.current = false
      if (mountedRef.current) setDeletePending(false)
    }
  }

  return (
    <>
      {error ? (
        <div
          role="alert"
          className="flex flex-wrap items-center gap-3 rounded-lg border p-3 text-sm"
        >
          <p>{error}</p>
          <Button size="sm" type="button" variant="outline" onClick={load}>
            Retry
          </Button>
        </div>
      ) : !kits.length && (loading || !settled) ? (
        <p role="status" className="text-sm text-muted-foreground">
          Loading brand kits…
        </p>
      ) : !kits.length ? (
        <EmptyState
          icon={BrushIcon}
          title="No brand kits yet"
          description="Create a visual brand kit here with the logos, colours, and fonts applied across Shots."
          action={
            <div className="flex flex-wrap items-center justify-center gap-2">
              {canManage ? (
                <Button onClick={() => setEditing({})} ref={newKitButtonRef} type="button">
                  New brand kit
                </Button>
              ) : null}
              <ButtonLink href={SETTINGS_HREF} variant={canManage ? 'outline' : 'default'}>
                Brand settings
              </ButtonLink>
              <ButtonLink href={PRODUCT_BRIEF_HREF} variant="outline">
                Product brief
              </ButtonLink>
            </div>
          }
        />
      ) : (
        <div className="grid gap-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-sm text-muted-foreground">
              Visual brand kits · Create and edit logos, colours, and fonts here; applied across
              editors.
            </p>
            <div className="flex flex-wrap items-center gap-2">
              {canManage ? (
                <Button onClick={() => setEditing({})} ref={newKitButtonRef} size="sm" type="button">
                  New brand kit
                </Button>
              ) : null}
              <ButtonLink href={PRODUCT_BRIEF_HREF} size="sm" variant="outline">
                Product brief
              </ButtonLink>
              <ButtonLink href={SETTINGS_HREF} size="sm" variant="outline" className="gap-2">
                Brand settings <ArrowRight size={15} aria-hidden="true" />
              </ButtonLink>
            </div>
          </div>
          <ul className="grid gap-3 md:grid-cols-2">
            {kits.map((kit) => {
              const colors = [
                kit.colors.background,
                kit.colors.foreground,
                kit.accent,
                ...(kit.colors.secondary ? [kit.colors.secondary] : []),
                ...kit.colors.palette,
              ]
              const fonts = [
                ...new Set([kit.primaryFont, kit.secondaryFont].filter((font) => font !== null)),
              ]
              return (
                <li
                  className="grid gap-4 rounded-xl border border-border bg-card p-4"
                  key={kit.id}
                >
                  <div className="flex items-center justify-between gap-3">
                    <div className="flex min-w-0 items-baseline gap-2">
                      <h2 className="truncate text-ui-lg font-medium">{kit.name}</h2>
                      <span className="shrink-0 text-xs text-muted-foreground">v{kit.version}</span>
                    </div>
                    {canManage ? (
                      <div className="flex shrink-0 items-center gap-1">
                        <Button
                          aria-label={`Edit ${kit.name}`}
                          onClick={() => setEditing({ kit })}
                          size="sm"
                          type="button"
                          variant="ghost"
                        >
                          Edit
                        </Button>
                        <Button
                          aria-label={`Delete ${kit.name}`}
                          onClick={() => setDeleting(kit)}
                          size="sm"
                          type="button"
                          variant="destructive"
                        >
                          Delete
                        </Button>
                      </div>
                    ) : null}
                  </div>
                  {kit.logos.length ? (
                    <ul aria-label="Logos" className="flex flex-wrap gap-2">
                      {kit.logos.map((logo) => (
                        <li
                          className="grid size-16 place-items-center rounded-lg border border-border bg-background p-2"
                          key={logo.id}
                        >
                          {/* Private endpoint: next/image's shared optimizer must not cache tenant content. */}
                          <img
                            alt={logo.name}
                            className="max-h-full max-w-full object-contain"
                            loading="lazy"
                            src={
                              logo.src.startsWith('asset:')
                                ? assetContentUrl(logo.src.slice('asset:'.length))
                                : logo.src
                            }
                          />
                        </li>
                      ))}
                    </ul>
                  ) : null}
                  <ul aria-label="Colours" className="flex flex-wrap gap-2">
                    {[...new Set(colors)].map((color) => (
                      <li
                        className="flex items-center gap-1.5 text-xs text-muted-foreground"
                        key={color}
                      >
                        <span
                          aria-hidden="true"
                          className="size-5 rounded-md border border-border"
                          style={{ background: color }}
                        />
                        {color}
                      </li>
                    ))}
                  </ul>
                  {fonts.length ? (
                    <p className="text-sm">
                      <span className="text-muted-foreground">Fonts · </span>
                      {fonts.map(fontName).join(', ')}
                    </p>
                  ) : null}
                </li>
              )
            })}
          </ul>
        </div>
      )}

      {canManage && editing !== null ? (
        <BrandKitDialog
          allowCurrentDesign={false}
          kit={editing.kit}
          onOpenChange={(nextOpen) => {
            if (!nextOpen) setEditing(null)
          }}
          onSaved={(name) => toast.success(`Saved ${name}`)}
          open
        />
      ) : null}

      {canManage ? (
        <AlertDialog
          onOpenChange={(nextOpen) => {
            if (!nextOpen && !deleteInFlightRef.current) setDeleting(null)
          }}
          open={deleting !== null}
        >
          <AlertDialogContent
            onCloseAutoFocus={(event) => {
              if (!deleting || !kits.some((kit) => kit.id === deleting.id)) {
                event.preventDefault()
                newKitButtonRef.current?.focus()
              }
            }}
          >
            <AlertDialogHeader>
              <AlertDialogTitle>Delete {deleting?.name}?</AlertDialogTitle>
              <AlertDialogDescription>
                The kit leaves your workspace. Designs that use it keep their colours, fonts, and
                logos.
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel disabled={deletePending}>Cancel</AlertDialogCancel>
              <AlertDialogAction
                className={cn(buttonVariants({ variant: 'destructive' }), '[text-shadow:none]')}
                disabled={deletePending}
                onClick={(event) => {
                  event.preventDefault()
                  void confirmDelete()
                }}
              >
                {deletePending ? 'Deleting…' : 'Delete brand kit'}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      ) : null}
    </>
  )
}
