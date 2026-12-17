'use client'

import * as React from 'react'
import { toast } from 'sonner'
import { CHANNEL_META } from '@/components/drafts/channel-meta'
import { type PaletteContextAction, registerPaletteContext } from '@/lib/platform/palette-context'
import { writeApi } from '@/lib/write/client'
import { startBlankDraft } from './pending-draft'
import { useKeys } from './shortcuts'
import { draftHref, rememberSet, useNewDraft, useWrite, useWriteRouter } from './write-context'

/**
 * Headless registrar that surfaces Publish's contextual actions (active draft
 * actions, editor commands, per-platform quick drafts, tags, and profile
 * switching) inside the unified `ShellSearch` (⌘K) palette.
 */
export function WritePaletteContext({ onShortcuts }: { onShortcuts: () => void }) {
  const keys = useKeys()
  const router = useWriteRouter()
  const startDraft = useNewDraft()
  const {
    activeId,
    beforeLeaveRef,
    canEdit,
    data,
    draftCommandsRef,
    editorCommandsRef,
    openPreviewRef,
    setQuery,
  } = useWrite()

  const latestRef = React.useRef({
    activeId,
    beforeLeaveRef,
    canEdit,
    data,
    draftCommandsRef,
    editorCommandsRef,
    keys,
    onShortcuts,
    openPreviewRef,
    router,
    setQuery,
    startDraft,
  })
  React.useEffect(() => {
    latestRef.current = {
      activeId,
      beforeLeaveRef,
      canEdit,
      data,
      draftCommandsRef,
      editorCommandsRef,
      keys,
      onShortcuts,
      openPreviewRef,
      router,
      setQuery,
      startDraft,
    }
  })

  React.useEffect(() => {
    return registerPaletteContext({
      id: 'write-frame',
      priority: 10,
      getActions: (): PaletteContextAction[] => {
        const current = latestRef.current
        const actions: PaletteContextAction[] = []
        const activeSetId = current.data.activeSet?.id
        const scope = activeSetId ? `?set=${activeSetId}` : ''

        if (current.activeId) {
          const openDraftId = current.activeId
          for (const command of current.draftCommandsRef.current) {
            actions.push({
              group: 'This draft',
              id: `draft:${command.label}`,
              keywords: `draft action ${command.label}`,
              label: command.label,
              run: command.run,
              shortcut: command.shortcut,
            })
          }
          if (current.canEdit) {
            actions.push({
              group: 'This draft',
              id: 'draft:duplicate',
              keywords: 'draft copy clone duplicate',
              label: 'Duplicate draft',
              run: () => {
                // Save the latest edits first, so the copy has them.
                void Promise.resolve(current.beforeLeaveRef.current?.())
                  .then(() => writeApi.duplicate(openDraftId))
                  .then((copy) => current.router.push(draftHref(copy.draft.id, activeSetId)))
                  .catch((error: unknown) =>
                    toast.error(
                      error instanceof Error ? error.message : 'The draft was not duplicated.'
                    )
                  )
              },
            })
          }
          actions.push({
            group: 'This draft',
            id: 'draft:preview',
            keywords: 'preview current draft post',
            label: 'Preview current draft',
            run: () => current.openPreviewRef.current?.(),
            shortcut: current.keys.label({ key: 'v', mod: true, shift: true }),
          })
        }

        if (current.canEdit) {
          actions.push({
            group: 'Publish',
            id: 'publish:new-draft',
            keywords: 'new draft new post compose write',
            label: 'New draft',
            replacesGlobalCommand: 'new-post',
            run: current.startDraft,
            shortcut: current.keys.label({ key: '.', mod: true }),
          })
          const platforms = (current.data.activeSet?.accounts ?? []).filter(
            (account, index, all) =>
              all.findIndex((item) => item.channel === account.channel) === index
          )
          for (const account of platforms) {
            const channelLabel = CHANNEL_META[account.channel].label
            actions.push({
              group: 'Publish',
              id: `publish:create:${account.channel}`,
              keywords: `create ${channelLabel} ${account.channel} draft post`,
              label: `Create ${channelLabel} draft`,
              run: () =>
                startBlankDraft(
                  {
                    channelConnectionIds: [account.id],
                    primaryPlatform: account.channel,
                    socialSetId: activeSetId,
                  },
                  (id) => current.router.push(draftHref(id, activeSetId)),
                  current.beforeLeaveRef.current ?? undefined,
                  {
                    accounts: [account],
                    choices: current.data.activeSet?.accounts,
                    profile: current.data.activeSet?.name,
                    channel: account.channel,
                  }
                ),
            })
          }
        }

        actions.push(
          {
            group: 'Publish',
            id: 'publish:go-drafts',
            keywords: 'drafts posts publish list',
            label: 'Go to drafts',
            replacesGlobalCommand: 'go-to-drafts',
            run: () => current.router.push(`/publish${scope}`),
            shortcut: current.keys.label({ key: '1', mod: true, shift: true }),
          },
          {
            group: 'Publish',
            id: 'publish:go-calendar',
            keywords: 'calendar schedule queue plan',
            label: 'Go to calendar',
            replacesGlobalCommand: 'go-to-calendar',
            run: () => current.router.push(`/publish/calendar${scope}`),
            shortcut: current.keys.label({ key: '2', mod: true, shift: true }),
          },
          {
            group: 'Publish',
            id: 'publish:show-queue',
            keywords: 'queue scheduled upcoming slots',
            label: 'Show the queue',
            run: () => current.setQuery({ tab: 'queue' }),
          },
          {
            group: 'Publish',
            id: 'publish:shortcuts',
            keywords: 'keyboard shortcuts hotkeys keys help',
            label: 'Keyboard shortcuts',
            opensDialog: true,
            run: current.onShortcuts,
            shortcut: current.keys.label({ key: '/', mod: true, shift: true }),
          }
        )

        const editorCommands = current.editorCommandsRef.current?.() ?? []
        for (const command of editorCommands) {
          actions.push({
            group: 'In the editor',
            id: `editor:${command.id}`,
            keywords: `editor format ${command.label}`,
            label: command.label,
            // Wait until the palette closes and focus returns to the editor.
            run: () => requestAnimationFrame(command.run),
            searchOnly: true,
            shortcut: command.shortcut ? current.keys.label(command.shortcut) : undefined,
          })
        }

        if (current.data.experiments.tags && current.data.tags.length > 0) {
          for (const tag of current.data.tags) {
            actions.push({
              group: 'Filter by tag',
              id: `tag:${tag.id}`,
              keywords: `tag filter ${tag.name}`,
              label: `#${tag.name}`,
              run: () => current.setQuery({ tag: tag.id }),
              searchOnly: true,
            })
          }
        }

        for (const set of current.data.sets) {
          const detail = set.accounts
            .map((connection) => connection.handle ?? connection.platform)
            .join(' · ')
          actions.push({
            detail: detail || undefined,
            group: 'Profiles',
            id: `profile:${set.id}`,
            keywords: `profile brand switch ${set.name} ${detail}`,
            label: set.name,
            run: () => {
              rememberSet(set.id)
              current.setQuery({ set: set.id, tag: undefined })
            },
            searchOnly: current.data.sets.length <= 1,
          })
        }

        return actions
      },
    })
  }, [])

  return null
}

export default WritePaletteContext
