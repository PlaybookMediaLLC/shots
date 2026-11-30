import { z } from 'zod'

/** A native subtitle/caption track (WebVTT or SubRip SRT) attached to a video post. */
export const videoCaptionTrackSchema = z.strictObject({
  assetId: z.string().min(1).max(64),
  /** BCP-47 language tag (e.g. "en", "es", "fr-CA"). */
  language: z.string().regex(/^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8}){0,3}$/),
  name: z.string().max(120).optional(),
})

/** One native subtitle/caption track attached to a video post. */
export type VideoCaptionTrack = z.infer<typeof videoCaptionTrackSchema>

/** Explicit YouTube metadata; incomplete choices may be saved in drafts. */
export const youtubeOptionsSchema = z.strictObject({
  title: z
    .string()
    .max(100)
    .refine((value) => !/[<>]/.test(value)),
  privacy: z.enum(['', 'public', 'private', 'unlisted']),
  madeForKids: z.boolean().optional(),
  /** snippet.tags; Go checks them when the post is scheduled, so a draft always saves. */
  tags: z.array(z.string()).optional(),
  /** status.containsSyntheticMedia: realistic altered or synthetic content. */
  containsSyntheticMedia: z.boolean().optional(),
  /** Set as the custom thumbnail once the video is live, as its own follow-up. */
  thumbnailAssetId: z.string().min(1).max(64).optional(),
  /** Native SRT/WebVTT caption tracks uploaded via YouTube captions.insert after publish. */
  captions: z.array(videoCaptionTrackSchema).max(20).optional(),
})

/** An Instagram username without its @: up to 30 letters, digits, dots and underscores, no dot first, last or twice in a row. */
export const instagramUsernameSchema = z
  .string()
  .max(30)
  .regex(/^[A-Za-z0-9_](?:[A-Za-z0-9_]|\.[A-Za-z0-9_])*$/)

/** Instagram settings beyond the caption, sent as media container parameters. */
export const instagramOptionsSchema = z.strictObject({
  collaborators: z.array(instagramUsernameSchema).max(3).optional(),
  userTags: z.array(instagramUsernameSchema).max(20).optional(),
  /** A reel's cover image. */
  coverAssetId: z.string().min(1).max(64).optional(),
  /** False keeps a reel off the profile grid; unset is Instagram's default. */
  shareToFeed: z.boolean().optional(),
  trialReel: z.boolean().optional(),
  trialGraduation: z.enum(['MANUAL', 'SS_PERFORMANCE']).optional(),
  /** "story": one image or video as a story, with no caption and none of the above. */
  placement: z.enum(['story']).optional(),
})

/** Instagram metadata stored with a scheduled snapshot. */
export type InstagramOptions = z.infer<typeof instagramOptionsSchema>

/**
 * A pin's board, title, link, and video cover image. The board is one of the
 * account's, by its numeric id; Go requires it when the pin is scheduled, and
 * requires coverAssetId for video pins, so a draft always saves.
 */
export const pinterestOptionsSchema = z.strictObject({
  boardId: z
    .string()
    .regex(/^[0-9]{1,30}$/)
    .optional(),
  /** Up to 100 characters, counted as Go counts them (code points). */
  title: z
    .string()
    .refine((value) => [...value].length <= 100)
    .optional(),
  link: z.string().max(2048).optional(),
  /** Required JPEG/PNG cover image for Pinterest video pins. */
  coverAssetId: z.string().min(1).max(64).optional(),
})

/** Pinterest metadata stored with a scheduled snapshot. */
export type PinterestOptions = z.infer<typeof pinterestOptionsSchema>

/** A Facebook Page post's settings: "story" posts one image or video as a Page story, with no text. */
export const facebookOptionsSchema = z.strictObject({
  placement: z.enum(['story']).optional(),
})

/** Facebook metadata stored with a scheduled snapshot. */
export type FacebookOptions = z.infer<typeof facebookOptionsSchema>

/** TikTok settings selected by the creator for direct publishing. */
export const tiktokOptionsSchema = z.strictObject({
  /**
   * Send the video to the TikTok app as a draft, for the person to finish and
   * post there. TikTok takes only the caption then, so the controls below
   * stay unset.
   */
  sendToApp: z.boolean().optional(),
  privacy: z.enum([
    '',
    'PUBLIC_TO_EVERYONE',
    'MUTUAL_FOLLOW_FRIENDS',
    'FOLLOWER_OF_CREATOR',
    'SELF_ONLY',
  ]),
  allowComments: z.boolean(),
  allowDuet: z.boolean(),
  allowStitch: z.boolean(),
  commercialContent: z.boolean().optional(),
  brandOrganic: z.boolean(),
  brandedContent: z.boolean(),
  madeWithAi: z.boolean(),
  consent: z.boolean(),
  /** Millisecond offset into the video for the TikTok Direct Post cover frame. */
  coverTimestampMs: z.number().int().nonnegative().max(3_600_000).optional(),
})

/** YouTube metadata stored with a scheduled snapshot. */
export type YouTubeOptions = z.infer<typeof youtubeOptionsSchema>
/** TikTok metadata stored with a scheduled snapshot. */
export type TikTokOptions = z.infer<typeof tiktokOptionsSchema>

/** Current TikTok controls fetched from the selected account. */
export const tiktokCreatorSchema = z.strictObject({
  nickname: z.string().min(1),
  privacyLevels: z.array(tiktokOptionsSchema.shape.privacy.exclude([''])).min(1),
  maxDurationSeconds: z.number().int().positive(),
  commentDisabled: z.boolean(),
  duetDisabled: z.boolean(),
  stitchDisabled: z.boolean(),
})

/** A confirmed remote identity, retained even while processing is unresolved. */
export const publicationReceiptSchema = z.object({
  remoteId: z.string(),
  url: z.string().url(),
  visibility: z.string().optional(),
})

export type PublicationReceipt = z.infer<typeof publicationReceiptSchema>
