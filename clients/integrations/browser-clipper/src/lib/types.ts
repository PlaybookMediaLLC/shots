import { z } from 'zod'
import { DEFAULT_SHOTS_ORIGIN } from './extractors/platform'

export { DEFAULT_SHOTS_ORIGIN }

export const clipPlatformSchema = z.enum([
  'x',
  'linkedin',
  'bluesky',
  'hackernews',
  'reddit',
  'github',
  'web',
])

export type ClipPlatform = z.infer<typeof clipPlatformSchema>

export const clipPostSchema = z.object({
  authorName: z.string().optional(),
  authorHandle: z.string().optional(),
  text: z.string(),
  quotedAuthor: z.string().optional(),
  quotedText: z.string().optional(),
  imageUrls: z.array(z.string()),
})

export type ClipPost = z.infer<typeof clipPostSchema>

export const clipDocumentSchema = z.object({
  platform: clipPlatformSchema,
  title: z.string(),
  authorName: z.string().optional(),
  authorHandle: z.string().optional(),
  sourceUrl: z.string(),
  capturedAt: z.string(),
  selection: z.string().optional(),
  posts: z.array(clipPostSchema),
  excerpt: z.string(),
  tags: z.array(z.string()),
})

export type ClipDocument = z.infer<typeof clipDocumentSchema>

export const voiceSampleItemSchema = z.object({
  id: z.string(),
  title: z.string(),
  text: z.string(),
  sourceUrl: z.string(),
  platform: clipPlatformSchema,
  authorHandle: z.string().optional(),
  savedAt: z.string(),
})

export type VoiceSampleItem = z.infer<typeof voiceSampleItemSchema>

export const storedSettingsSchema = z.object({
  origin: z.string().default(DEFAULT_SHOTS_ORIGIN),
  apiKey: z.string().default(''),
  socialSetId: z.string().default(''),
  obsidianVault: z.string().default(''),
  obsidianFolder: z.string().default('Shots Clips'),
  includeFrontmatter: z.boolean().default(true),
})

export type StoredSettings = z.infer<typeof storedSettingsSchema>

export type RedactionBox = {
  x: number
  y: number
  width: number
  height: number
}

export const elementRectSchema = z.object({
  x: z.number(),
  y: z.number(),
  width: z.number().positive(),
  height: z.number().positive(),
  devicePixelRatio: z.number().positive(),
})

export type ElementRect = z.infer<typeof elementRectSchema>
