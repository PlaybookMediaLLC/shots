import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'
import { safeExternalHttpUrl } from '@/lib/openui/detect'

/** Maximum characters in a release email generation brief. */
export const OPENUI_EMAIL_BRIEF_MAX = 4_000

/** Maximum characters in a generated OpenUI email program. */
export const OPENUI_EMAIL_PROGRAM_MAX = 24_000

/** Request payload for generating a Shots release broadcast email in OpenUI Lang. */
export const openUiEmailGenerateRequestSchema = z.object({
  brief: z.string().trim().min(4).max(OPENUI_EMAIL_BRIEF_MAX),
  ctaUrl: z
    .string()
    .trim()
    .max(500)
    .refine(
      (value) => safeExternalHttpUrl(value, { requireHttps: true }) !== null,
      'Enter a valid https:// URL.'
    )
    .optional(),
  tone: z.enum(['concise', 'product-launch', 'technical']).default('product-launch'),
})

/** One of {@link openUiEmailGenerateRequestSchema}. */
export type OpenUiEmailGenerateRequest = z.infer<typeof openUiEmailGenerateRequestSchema>

/** Extracted BroadcastComposer form fields derived from an OpenUI EmailDoc program. */
export const openUiEmailDraftSchema = z.object({
  bodyMarkdown: z.string(),
  ctaLabel: z.string().optional(),
  ctaUrl: z.string().optional(),
  eyebrow: z.string().optional(),
  preview: z.string(),
  subject: z.string(),
})

/** One of {@link openUiEmailDraftSchema}. */
export type OpenUiEmailDraft = z.infer<typeof openUiEmailDraftSchema>

/** Final reply returned by `POST /api/ai/openui/email`. */
export const openUiEmailGenerateResponseSchema = z.object({
  autofixStatus: z.enum(['already_valid', 'fixed', 'invalid_unrepaired', 'no_openui']),
  draft: openUiEmailDraftSchema.nullable(),
  html: z.string().nullable(),
  program: z.string().max(OPENUI_EMAIL_PROGRAM_MAX),
  text: z.string().nullable(),
})

/** One of {@link openUiEmailGenerateResponseSchema}. */
export type OpenUiEmailGenerateResponse = z.infer<typeof openUiEmailGenerateResponseSchema>

/** One newline-delimited stream line emitted by `POST /api/ai/openui/email`. */
export const openUiEmailStreamLineSchema = z.discriminatedUnion('type', [
  z.object({ text: z.string(), type: z.literal('text') }),
  z.object({ reply: openUiEmailGenerateResponseSchema, type: z.literal('reply') }),
  z.object({ error: z.string(), type: z.literal('error') }),
])

/** One of {@link openUiEmailStreamLineSchema}. */
export type OpenUiEmailStreamLine = z.infer<typeof openUiEmailStreamLineSchema>

/** `POST /api/ai/openui/email` */
export const openUiEmailGenerateContract = defineContract({
  body: openUiEmailGenerateRequestSchema,
  method: 'POST',
  name: 'ai.openui.email',
  output: openUiEmailGenerateResponseSchema,
  path: '/api/ai/openui/email',
  summary: 'Generate a release broadcast email in OpenUI Lang with table-based email HTML export',
})
