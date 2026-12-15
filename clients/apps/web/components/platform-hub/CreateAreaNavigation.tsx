'use client'

import { AreaNavigation } from '@/components/platform-hub/AreaNavigation'
import { createLinks } from '@/lib/platform/navigation'
import { useVoiceSettings } from '@/lib/voice/client'

/**
 * Create area's route tabs, synced with the workspace's Voice notes switch so
 * compact-rail and mobile navigation always match the expanded sidebar.
 */
export function CreateAreaNavigation({
  alwaysIncludeVoice = false,
  defaultVoiceNotes = false,
}: {
  /** Keep the Voice notes tab visible on `/create/voice` itself so the active page is never unhighlighted. */
  alwaysIncludeVoice?: boolean
  defaultVoiceNotes?: boolean
}) {
  const voice = useVoiceSettings(!alwaysIncludeVoice)
  const voiceNotes = alwaysIncludeVoice || (voice.data?.workspace.voiceNotes ?? defaultVoiceNotes)
  return <AreaNavigation label="Create" items={createLinks(voiceNotes)} />
}
