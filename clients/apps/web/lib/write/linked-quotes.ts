import { contentDraftIdSchema } from '@/lib/api/contracts/content-draft-list'

/** Only recognize a single link produced by draftHref on this installation. */
export function linkedDraftId(text: string, origin: string): string | null {
  const value = text.trim()
  if (!/^https?:\/\//i.test(value) || /\s/.test(value)) return null
  const url = URL.parse(value)
  if (!url || url.origin !== origin || url.username || url.password) return null
  const match = /^\/(?:[a-z]{2}(?:-[a-zA-Z]{2})?\/)?publish\/([^/]+)\/?$/.exec(url.pathname)
  const id = contentDraftIdSchema.safeParse(match?.[1])
  return id.success ? id.data : null
}
