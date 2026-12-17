'use client'

import * as React from 'react'
import { YjsPlugin } from '@shots/platejs-editor/collaboration'
import type { PlateEditor } from '@shots/platejs-editor/platejs/react'

/**
 * Reserve the live editor for this tab, including against another tab of the
 * same user. Awareness leaves with its client and expires on lost connections.
 * This coordinates editors. The normal membership and version checks still
 * authorize every save, including work written offline.
 */
export function useExclusiveEditing(editor: PlateEditor | null) {
  const awareness = editor?.getOptions(YjsPlugin).awareness
  const subscribe = React.useCallback(
    (update: () => void) => {
      if (!awareness) return () => {}
      awareness.on('change', update)
      return () => {
        awareness.off('change', update)
      }
    },
    [awareness]
  )
  const owner = React.useCallback(() => {
    let id: number | null = null
    // Simultaneous requests converge on one client, independent of event order.
    if (awareness)
      for (const [client, state] of awareness.getStates()) {
        if (state.exclusiveEdit === true && (id === null || client < id)) id = client
      }
    return id
  }, [awareness])
  const client = React.useSyncExternalStore(subscribe, owner, () => null)
  const mine = client !== null && client === awareness?.clientID
  const blocked = client !== null && !mine
  const release = React.useCallback(() => {
    if (awareness?.getLocalState()?.exclusiveEdit === true)
      awareness.setLocalStateField('exclusiveEdit', false)
  }, [awareness])
  React.useEffect(() => release, [release])
  React.useEffect(() => {
    if (blocked) release()
  }, [blocked, release])
  return {
    available: Boolean(awareness),
    blocked,
    mine,
    release,
    reserve: () => {
      if (awareness && owner() === null) awareness.setLocalStateField('exclusiveEdit', true)
    },
  }
}
