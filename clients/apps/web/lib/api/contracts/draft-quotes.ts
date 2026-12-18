import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'
import { crossAccountQuoteInputSchema, crossAccountQuoteSchema } from './audience-engage'
import { contentDraftIdSchema } from './content-draft-list'
import { memberDocs } from './workspace-docs'

const draftEntitlement = { 'x-shots-entitlement': { feature: 'content:drafts' } }
const quoteDraft = z.object({ id: contentDraftIdSchema })
const manageQuotes = { feature: 'content:drafts', permission: 'publish:manage' } as const

/** List the quotes visible to this workspace member. */
export const listDraftQuotesContract = defineContract({
  access: { feature: 'content:drafts', permission: 'artifact:read' },
  docs: memberDocs({
    description: 'Read delayed quotes for a visible draft and accessible profiles.',
    extensions: draftEntitlement,
    operationId: 'listDraftQuotes',
    outputName: 'DraftQuoteList',
    responses: { '200': 'Quotes in delay order.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'draft-quotes.list',
  path: '/api/v1/content-drafts/{id}/cross-quotes',
  params: quoteDraft,
  output: z.object({ items: z.array(crossAccountQuoteSchema) }),
  summary: 'List quotes of a draft',
})

/** Explicitly confirm one delayed native quote of a draft. */
export const createDraftQuoteContract = defineContract({
  access: manageQuotes,
  docs: memberDocs({
    description:
      'Confirm a delayed quote on a connected account. For a recovered post, send the quote ID and the exact target returned by the list operation.',
    extensions: draftEntitlement,
    operationId: 'createDraftQuote',
    outputName: 'DraftQuote',
    responses: {
      '201': 'Confirmed quote.',
      '409': 'The source or account cannot accept this quote.',
    },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'draft-quotes.create',
  path: '/api/v1/content-drafts/{id}/cross-quotes',
  status: 201,
  params: quoteDraft,
  body: crossAccountQuoteInputSchema.extend({
    requestKey: z.string().uuid(),
    rootChannelConnectionId: contentDraftIdSchema,
  }),
  output: crossAccountQuoteSchema,
  summary: 'Schedule a quote after publication',
})

/** Remove a quote while delivery can still be cancelled. */
export const deleteDraftQuoteContract = defineContract({
  access: manageQuotes,
  docs: memberDocs({
    description: 'Cancel a pending quote before publishing begins.',
    extensions: draftEntitlement,
    operationId: 'deleteDraftQuote',
    outputName: 'DraftQuoteDeleted',
    responses: { '200': 'Removed quote.', '409': 'The quote is already publishing or complete.' },
    tag: 'Workspace',
  }),
  method: 'DELETE',
  name: 'draft-quotes.delete',
  path: '/api/v1/content-drafts/{id}/cross-quotes/{quoteId}',
  params: quoteDraft.extend({ quoteId: contentDraftIdSchema }),
  output: z.object({ deleted: z.boolean() }),
  summary: 'Cancel a draft quote',
})
