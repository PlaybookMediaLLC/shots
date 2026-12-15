/**
 * Contextual command-palette action registry.
 *
 * Active pages (such as Publish's `WriteFrame`) register their contextual
 * actions here so pressing ⌘K always opens the same unified `ShellSearch`
 * palette with page-specific actions surfaced at the top alongside global
 * tools, settings, and workspace search.
 */

export type ReplacedGlobalCommand = 'new-post' | 'go-to-drafts' | 'go-to-calendar'

export interface PaletteContextAction {
  /** Stable unique identifier within the provider. */
  id: string
  /** Visible action label shown in the palette row. */
  label: string
  /** Group heading shown above related contextual actions (e.g. "This draft", "Publish"). */
  group: string
  /** Optional secondary detail text (e.g. connected social handles). */
  detail?: string
  /** Optional formatted keyboard shortcut badge (e.g. "⌘⇧V"). */
  shortcut?: string
  /** Extra search terms matched alongside label and group. */
  keywords?: string
  /** When true, only shown once the user types a non-empty query. */
  searchOnly?: boolean
  /** Suppresses a duplicate global ShellSearch command while this action is registered. */
  replacesGlobalCommand?: ReplacedGlobalCommand
  /** When true, selecting this action opens another dialog so ShellSearch skips restoring launcher focus. */
  opensDialog?: boolean
  /** Runs when the user selects this action. */
  run: () => void
}

export interface PaletteContextProvider {
  /** Stable provider identifier (e.g. "write-frame"). */
  id: string
  /** Lower numbers appear higher in the palette; defaults to 100. */
  priority?: number
  /** Resolves the current contextual actions when the palette opens or updates. */
  getActions: () => readonly PaletteContextAction[]
}

export interface PaletteContextGroup {
  group: string
  actions: PaletteContextAction[]
}

interface RegisteredProvider {
  order: number
  provider: PaletteContextProvider
}

const providers = new Map<string, RegisteredProvider>()
const listeners = new Set<() => void>()
let nextOrder = 0
let version = 0

function notify(): void {
  version += 1
  for (const listener of listeners) listener()
}

/** Register a contextual action provider for the unified command palette. */
export function registerPaletteContext(provider: PaletteContextProvider): () => void {
  const order = nextOrder++
  providers.set(provider.id, { order, provider })
  notify()
  return () => {
    const current = providers.get(provider.id)
    if (current?.provider === provider) {
      providers.delete(provider.id)
      notify()
    }
  }
}

/** Subscribe to provider registration changes (compatible with `useSyncExternalStore`). */
export function subscribePaletteContext(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/** Monotonic snapshot version for `useSyncExternalStore`. */
export function getPaletteContextVersion(): number {
  return version
}

/** Read a fresh snapshot of all currently registered contextual actions in priority order. */
export function readPaletteContextActions(): PaletteContextAction[] {
  const ordered = [...providers.values()].sort((a, b) => {
    const priorityDiff = (a.provider.priority ?? 100) - (b.provider.priority ?? 100)
    return priorityDiff !== 0 ? priorityDiff : a.order - b.order
  })
  const seen = new Set<string>()
  const actions: PaletteContextAction[] = []
  for (const entry of ordered) {
    for (const action of entry.provider.getActions()) {
      const key = `${entry.provider.id}:${action.id}`
      if (seen.has(key)) continue
      seen.add(key)
      actions.push(action)
    }
  }
  return actions
}

function splitWords(value: string): string[] {
  return value
    .toLowerCase()
    .split(/[\s·/,-]+/)
    .filter(Boolean)
}

function scoreContextAction(
  action: PaletteContextAction,
  search: string,
  tokens: string[]
): number {
  const label = action.label.toLowerCase()
  const haystack =
    `${action.label} ${action.group} ${action.detail ?? ''} ${action.keywords ?? ''}`.toLowerCase()
  if (!tokens.every((token) => haystack.includes(token))) return -1
  if (label.startsWith(search)) return 0
  if (splitWords(label).some((word) => word.startsWith(search))) return 1
  if (splitWords(haystack).some((word) => word.startsWith(search))) return 2
  if (label.includes(search)) return 3
  return 4
}

/** Filter and rank contextual actions for the current command palette query. */
export function matchPaletteContextActions(
  actions: readonly PaletteContextAction[],
  query: string
): PaletteContextAction[] {
  const search = query.trim().toLowerCase()
  if (!search) return actions.filter((action) => !action.searchOnly)
  const tokens = search.split(/\s+/).filter(Boolean)
  const scored: { action: PaletteContextAction; index: number; score: number }[] = []
  for (let index = 0; index < actions.length; index += 1) {
    const action = actions[index]!
    const score = scoreContextAction(action, search, tokens)
    if (score >= 0) scored.push({ action, index, score })
  }
  scored.sort((a, b) => (a.score !== b.score ? a.score - b.score : a.index - b.index))
  return scored.map((entry) => entry.action)
}

/** Group contextual actions by heading while preserving first-seen group order. */
export function groupPaletteContextActions(
  actions: readonly PaletteContextAction[]
): PaletteContextGroup[] {
  const groups = new Map<string, PaletteContextAction[]>()
  for (const action of actions) {
    const list = groups.get(action.group)
    if (list) list.push(action)
    else groups.set(action.group, [action])
  }
  return [...groups.entries()].map(([group, groupActions]) => ({ group, actions: groupActions }))
}

/** Reset all registered providers; intended for unit tests only. */
export function clearPaletteContexts(): void {
  providers.clear()
  notify()
}
