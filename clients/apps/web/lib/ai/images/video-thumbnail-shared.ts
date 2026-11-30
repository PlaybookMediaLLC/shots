import { z } from 'zod'

/**
 * Shared schemas, constants, and channel mappings for Gemini 3-variant video
 * thumbnail generation. Imported by both server procedures and client UI so
 * credit estimates, aspect ratios, and direction labels stay in sync.
 */

/** Estimated AI credits for a single generated cover variant (~$0.04 list price). */
export const ESTIMATED_THUMBNAIL_CREDITS = 4

/** Estimated AI credits for a 3-variant cover batch (~$0.12 list price). */
export const ESTIMATED_THUMBNAIL_BATCH_CREDITS = ESTIMATED_THUMBNAIL_CREDITS * 3

/** Channels whose publishing APIs accept custom video cover/thumbnail images. */
export const thumbnailChannelSchema = z.enum([
  'youtube',
  'pinterest',
  'instagram',
  'linkedin',
  'mastodon',
])
export type ThumbnailChannel = z.infer<typeof thumbnailChannelSchema>

/** Supported cover aspect ratios. */
export const thumbnailAspectSchema = z.enum(['16:9', '9:16', '2:3', '1:1'])
export type ThumbnailAspect = z.infer<typeof thumbnailAspectSchema>

/** Three complementary art directions generated per batch. */
export const thumbnailDirectionSchema = z.enum(['spotlight', 'bold-hook', 'minimal-studio'])
export type ThumbnailDirection = z.infer<typeof thumbnailDirectionSchema>

/** Vertical safe-zone band for the deterministic sharp headline overlay. */
export const thumbnailHeadlinePositionSchema = z.enum(['top', 'center', 'bottom'])
export type ThumbnailHeadlinePosition = z.infer<typeof thumbnailHeadlinePositionSchema>

export const THUMBNAIL_DIRECTIONS: ReadonlyArray<{
  description: string
  id: ThumbnailDirection
  label: string
}> = [
  {
    description: 'Studio lighting, hero focus on the product, calm breathing room.',
    id: 'spotlight',
    label: 'Product Spotlight',
  },
  {
    description: 'High contrast, crisp rim lighting, punchy feed-stopping framing.',
    id: 'bold-hook',
    label: 'Bold Hook',
  },
  {
    description: 'Clean brand-tinted gradient backdrop, centered subject, zero clutter.',
    id: 'minimal-studio',
    label: 'Minimal Studio',
  },
]

export const DEFAULT_ASPECT_BY_CHANNEL: Record<ThumbnailChannel, ThumbnailAspect> = {
  instagram: '9:16',
  linkedin: '16:9',
  mastodon: '16:9',
  pinterest: '2:3',
  youtube: '16:9',
}

export const THUMBNAIL_ASPECT_OPTIONS: ReadonlyArray<{
  aspect: ThumbnailAspect
  label: string
}> = [
  { aspect: '16:9', label: '16:9 Landscape' },
  { aspect: '9:16', label: '9:16 Vertical' },
  { aspect: '2:3', label: '2:3 Pin' },
  { aspect: '1:1', label: '1:1 Square' },
]

/** Compact JPEG/PNG/WebP data URI (~400 KB decoded max -> ~600 KB base64). */
export const thumbnailFrameDataUriSchema = z
  .string()
  .trim()
  .max(600_000, 'Reference frame is too large.')
  .regex(/^data:image\/(?:jpeg|jpg|png|webp);base64,[a-z0-9+/]+={0,2}$/i, 'Invalid image data URI.')

export const thumbnailReferenceSchema = z.object({
  dataUri: thumbnailFrameDataUriSchema,
  kind: z.literal('frame'),
})
export type ThumbnailReference = z.infer<typeof thumbnailReferenceSchema>

/** Lightweight preflight schema (omits reference frame so preflight never uploads 600 KB). */
export const thumbnailBatchPreflightSchema = z.object({
  channel: thumbnailChannelSchema,
  subject: z.string().trim().min(3, 'Describe what the video is about.').max(300),
})
export type ThumbnailBatchPreflight = z.infer<typeof thumbnailBatchPreflightSchema>

export const thumbnailDirectionInputSchema = z.object({
  aspect: thumbnailAspectSchema.optional(),
  brandKitId: z.string().max(64).optional(),
  channel: thumbnailChannelSchema,
  direction: thumbnailDirectionSchema,
  headline: z.string().trim().max(60).optional(),
  headlinePosition: thumbnailHeadlinePositionSchema.default('bottom'),
  reference: thumbnailReferenceSchema.optional(),
  sourceAssetId: z.string().min(1).max(128).optional(),
  styleNotes: z.string().trim().max(300).optional(),
  subject: z.string().trim().min(3, 'Describe what the video is about.').max(300),
})
export type ThumbnailDirectionInput = z.infer<typeof thumbnailDirectionInputSchema>

export const cropVideoCoverInputSchema = z.object({
  aspect: thumbnailAspectSchema,
  assetId: z.string().min(1).max(128),
  channel: thumbnailChannelSchema,
})
export type CropVideoCoverInput = z.infer<typeof cropVideoCoverInputSchema>

export const storedCoverSchema = z.object({
  assetId: z.string(),
  bytes: z.number().int().positive(),
  height: z.number().int().positive(),
  width: z.number().int().positive(),
})
export type StoredCover = z.infer<typeof storedCoverSchema>

export const thumbnailVariantResultSchema = z.object({
  direction: thumbnailDirectionSchema,
  headline: storedCoverSchema.nullable(),
  plain: storedCoverSchema,
})
export type ThumbnailVariantResult = z.infer<typeof thumbnailVariantResultSchema>

/** Canonical input schema for the unified Assistant's `generateVideoCovers` client tool. */
export const generateVideoCoversToolInputSchema = z.object({
  aspect: thumbnailAspectSchema.optional(),
  autoGenerate: z
    .boolean()
    .optional()
    .describe(
      'Start generating the 3 variants immediately when the user explicitly asked to generate now.'
    ),
  channel: thumbnailChannelSchema.optional(),
  headline: z
    .string()
    .trim()
    .max(60)
    .optional()
    .describe('Optional short headline rendered cleanly on top of the artwork.'),
  headlinePosition: thumbnailHeadlinePositionSchema.optional(),
  styleNotes: z.string().trim().max(300).optional(),
  subject: z
    .string()
    .trim()
    .min(3)
    .max(300)
    .describe('What the video is about and what visual hero the cover should focus on.'),
})
export type GenerateVideoCoversToolInput = z.infer<typeof generateVideoCoversToolInputSchema>

/** Returns the default cover aspect ratio for a cover-supporting channel. */
export function aspectForThumbnailChannel(channel: ThumbnailChannel): ThumbnailAspect {
  return DEFAULT_ASPECT_BY_CHANNEL[channel]
}

/** Type guard for channels that support custom cover image uploads. */
export function isThumbnailChannel(channel: string): channel is ThumbnailChannel {
  return thumbnailChannelSchema.safeParse(channel).success
}
