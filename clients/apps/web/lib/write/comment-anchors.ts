import { bodyPosts } from './versions'
import type { PlateBody, PlatformVersions } from './document'

// Keep the same visible text in the discussion, anchor check and review request.
export function commentText(node: unknown): string {
  if (typeof node === 'string') return node
  if (Array.isArray(node)) return node.map(commentText).join('')
  if (!node || typeof node !== 'object') return ''
  if ('type' in node && node.type === 'mention' && 'value' in node && typeof node.value === 'string') return '@' + node.value
  if ('text' in node && typeof node.text === 'string') return node.text
  return 'children' in node ? commentText(node.children) : ''
}

/** Match a discussion's stable post or captured text without moving it to another post. */
export function commentAnchorExists(
  thread: {scope?: unknown; platform?: unknown; postId?: unknown; documentContent?: unknown},
  primary: PlateBody,
  versions: PlatformVersions,
  primaryPlatform: string
): boolean {
  if (thread.scope === 'draft') return true
  if (thread.scope !== 'post' && thread.scope !== 'text') return false
  let body = primary
  if (thread.platform !== primaryPlatform) {
    const version = versions.versions.find((version) => version.channel === thread.platform)
    if (!version) return false
    if (version.mode === 'manual') body = version.body ?? []
  }
  const post = bodyPosts(body).find((post) => post.id === thread.postId)
  if (!post) return false
  if (thread.scope === 'post') return true
  const text = post.blocks.map(commentText).join('\n')
  return typeof thread.documentContent === 'string' && !!thread.documentContent && text.split(thread.documentContent).length === 2
}
