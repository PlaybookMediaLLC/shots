import { createHash } from 'node:crypto'
import { founderHubHandoffContract } from '@/lib/api/contracts/founder-hub-handoff'
import { route } from '@/lib/api/route'
import { assertPermission } from '@/lib/auth/access'
import { getAuthBaseUrl } from '@/lib/auth/environment'
import { requireFounderHubMemberAccess } from '@/lib/auth/founder-hub'
import { createContentDraft } from '@/lib/tenant/content-drafts'
import { requireWorkspaceFeature } from '@/lib/tenant/entitlements'
import { createRelease } from '@/lib/tenant/releases'

/**
 * Send a Founder Hub desktop meeting takeaway, quote, or voice memo to Shots
 * as a reviewable content draft, release brief, or Studio editor handoff.
 */
export const POST = route(founderHubHandoffContract, {
  auth: async ({ request }) =>
    requireFounderHubMemberAccess(request.headers, {
      feature: 'content:drafts',
      permission: 'artifact:edit',
      quota: 'api:write:minute',
    }),
  handler: async ({ access, body }) => {
    const baseUrl = getAuthBaseUrl().replace(/\/+$/, '')
    const seedText = body.quote?.trim() || body.content.trim()

    if (body.target === 'draft_post') {
      const scratchpad = body.sessionId
        ? `Source: Shots Founder Hub session ${body.sessionId}\n\n${body.content}`
        : body.content
      const bodyNodes = seedText
        .slice(0, 5_000)
        .split(/\r?\n/)
        .map((line) => ({ children: [{ text: line }], type: 'p' }))
      const draft = await createContentDraft(access, {
        body: bodyNodes,
        scratchpad: scratchpad.slice(0, 20_000),
        title: body.title.slice(0, 120),
      })
      return {
        id: draft.id,
        target: body.target,
        url: `${baseUrl}/publish/${encodeURIComponent(draft.id)}`,
      }
    }

    if (body.target === 'release_evidence') {
      assertPermission(access, 'release:create')
      await requireWorkspaceFeature(access, 'release:create')
      const digest = createHash('sha256')
        .update(
          `${access.organizationId}:${body.sessionId ?? ''}:${body.title}:${seedText.slice(0, 500)}:${body.content.slice(0, 4_000)}`
        )
        .digest('hex')
        .slice(0, 32)
      const { release } = await createRelease(access, {
        benefitStatement: seedText.slice(0, 500),
        description: body.content.slice(0, 4_000),
        idempotencyKey: `fh-handoff-${digest}`,
        title: body.title.slice(0, 160),
      })
      return {
        id: release.id,
        target: body.target,
        url: `${baseUrl}/releases/${encodeURIComponent(release.id)}`,
      }
    }

    const editorParams = new URLSearchParams({
      source: 'founder-hub',
      title: body.title.slice(0, 120),
    })
    if (body.sessionId) {
      editorParams.set('sessionId', body.sessionId)
    }
    return {
      target: body.target,
      url: `${baseUrl}/editor?${editorParams.toString()}`,
    }
  },
})
