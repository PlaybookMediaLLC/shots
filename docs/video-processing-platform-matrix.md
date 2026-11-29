# Video Processing Capability Audit & Platform Matrix

**Verified on:** 2026-11-28  
**Scope:** End-to-end video preparation, editing, captioning, repurposing, ingestion, validation, and multi-platform publishing across Shots' 11 product channels.

This document establishes:
1. A source-verified classification of every existing video capability in Shots.
2. An authoritative 11-platform capability matrix separating platform app features, official publishing API support, Shots adapter implementation, connected account / app-approval restrictions, and Shots infrastructure limits.
3. The coherent ingestion, processing, and transfer limit architecture across browser WASM/WebCodecs, Shots private object storage (R2/S3), server FFmpeg transcoding, and provider delivery.

---

## 1. Current Codebase Capability Audit

> Existing source files are not proof of deployed functionality or live-provider verification. Connected social accounts are unavailable in this local environment, so live account/app-approval standing is explicitly recorded as **Unknown (no live account access in session)**.

| Capability | Owner / Files | Classification | Notes & Gaps |
| --- | --- | --- | --- |
| Browser FFmpeg video compression | `clients/apps/web/lib/video-compression/`, `components/compress-video/` | **Working end to end** (standalone); **partly connected** to workspace | CRF & 2-pass target-MB H.264/AAC MP4; unpkg WASM core fetch on cold start; `/create/tools/compress-video` previously lacked COOP/COEP headers; previously download-only without workspace lineage save. |
| Browser WebCodecs + FFmpeg WASM encoding | `clients/apps/web/lib/export/{webcodecs-encoder,ffmpeg-encoder,audio-track,formats}.ts`, `lib/export-slideshow-video.ts` | **Working end to end** | H.264/AAC MP4 (`mp4-muxer`, `fastStart: 'in-memory'`) & VP9/Opus WebM (`webm-muxer`). Legacy `video-encoder.ts` MediaRecorder path superseded. |
| Motion timeline, audio mixdown, manual burned-in captions | `clients/apps/web/lib/animation/`, `components/editor/motion/`, `components/timeline/` | **Working end to end** for screenshot/design timelines; **missing** for multi-clip video NLE | `motion-schema.ts` owns `CaptionItem`, `CaptionStyle`, `AudioClip`; `audio-mix.ts` owns 48 kHz `OfflineAudioContext` mixdown. No SRT/VTT import/export, no auto-transcription timestamps, no video-clip trim/split/join. |
| Write composer & bulk tools | `clients/apps/web/components/write/`, `lib/write/{media-rules,publication,batch,grid-render,audio-trim}.ts` | **Working end to end** | Shared `limits.json` preflight; per-platform versions; `CoverUpload` reused for YouTube & Instagram; `AttachmentRow` previously hid all edit actions for videos. |
| Asset upload, multipart resume, lineage, video posters | `clients/apps/web/lib/workspace/{save-export,video-poster}.ts`, `server/internal/product/{assets_media,asset_bytes,assets}.go` | **Working end to end** | `parentAssetId`, `classification`, 16 MiB multipart uploads up to 512 MiB, automatic JPEG poster child asset. `CompleteAssetUpload` previously lacked extended write deadline when streaming full multipart videos for part-digest verification. |
| Shared destination media rules | `server/internal/medialimits/{limits.json,limits.go}`, `clients/apps/web/lib/write/media-rules.ts` | **Working end to end** | Single JSON authority for Go + Web. Previously lacked Pinterest video/cover, LinkedIn cover/captions, YouTube/Bluesky native captions, placement-specific video profiles, and mandatory vs recommended video specs. |
| Video container probing | `server/internal/mediavideo/probe.go` | **Working end to end** (MP4/MOV); **partial** metadata | Pure-Go `abema/go-mp4` stream & range probing (duration, rotated W×H, FourCC codecs). Extended to also report `Faststart`, `FPS`, `HasAudio`, `HasVideo`, `Fragmented`, and WebM/EBML support. |
| Server-side FFmpeg video transcode worker | `server/internal/videoprocessing/{worker,profiles}.go`, `server/cmd/video-worker/`, migration `20261128110000` | **Partly connected** (worker & schema scaffolded; unwired in API/publishing) | Isolated `platform-video` Temporal queue, SSRF-hardened presigned URLs, sandboxed FFmpeg flags, `video_transcode_job` table & `processVideosOnServer` toggle exist. Extended with edit recipes and `/v1/video-jobs` orchestration. |
| RunPod / `MediaProcessor` contracts | `server/internal/social/upload/processor.go` | **Contract-only** | Typed Go structs for `MediaProcessorJob`, `IngestJob`, `ClipJob`, `ClippingTranscript`, and `RunPodMediaProcessor` exist with zero callers in `server/`. |
| Provider publishing & Temporal delivery | `server/internal/postoptions/`, `server/internal/publishing/`, `server/internal/temporalpublishing/`, `server/internal/social/tenantpublishing/` | **Working end to end** for enabled channels; **gaps** on LinkedIn/Pinterest/subtitles/Mastodon | `PostWorkflowV2` durable execution + `UNKNOWN_DELIVERY` safety. `tenantpublishing` invokes synchronous `provider.Post()`. Concrete adapter gaps closed in this work. |
| Brand Kit integration with video | `clients/apps/web/lib/brand/` | **Working end to end** for design editor; **missing** for video tools | Connected to Video Studio caption styling, watermark logo, and intro/outro cards. |
| Dedicated Video Studio, auto-captions, translation, highlight clipping | `clients/apps/web/lib/video-studio/`, `components/video-studio/`, `app/[locale]/create/video/` | **Missing** (being built in this effort) | Unified destination-aware preparation, editing, captioning, highlight clipping, batch variant rendering, and Write/Library/Release Kit handoff. |

---

## 2. Channel Availability & Connection Status

In `server/internal/socialidentity/availability.go`, `server/internal/social/integrations/availability.go`, and `server/internal/social/tenantpublishing/direct_platform.go`:

| Product Channel | Adapters Registered | Direct Publish Allowed | Feature Gate / Env Requirement | Live Account Status (This Env) |
| --- | --- | --- | --- | --- |
| **Instagram** | `instagram` (FB Login), `instagram-standalone` (IG Login) | `instagram-standalone` **only** (`instagram` blocked) | `INSTAGRAM_APP_ID`, `INSTAGRAM_APP_SECRET` | Unknown (not connected in env) |
| **Facebook** | `facebook` | Yes | `FACEBOOK_APP_ID`, `FACEBOOK_APP_SECRET` | Unknown |
| **YouTube** | `youtube` | Yes | `YOUTUBE_CLIENT_ID`, `YOUTUBE_CLIENT_SECRET` | Unknown |
| **TikTok** | `tiktok`, `tiktok-business` | `tiktok` **only** (`tiktok-business` excluded) | `TIKTOK_CLIENT_ID`, `TIKTOK_CLIENT_SECRET` | Unknown |
| **LinkedIn** | `linkedin`, `linkedin-page` | Both allowed | `LINKEDIN_CLIENT_ID/SECRET` (+ optional `PLATFORM_LINKEDIN_PAGE_*`) | Unknown |
| **X** | `x` | Yes | `X_API_KEY`, `X_API_SECRET` | Unknown |
| **Threads** | `threads` | Yes | `THREADS_APP_ID`, `THREADS_APP_SECRET` | Unknown |
| **Bluesky** | `bluesky` | Yes | `PLATFORM_SOCIAL_BLUESKY_ENABLED=true` | Unknown |
| **Mastodon** | `mastodon`, `mastodon-custom` | Both allowed | `mastodon-custom` requires `PLATFORM_SOCIAL_CUSTOM_MASTODON_ENABLED=true` | Unknown |
| **Pinterest** | `pinterest` | Yes | `PINTEREST_CLIENT_ID`, `PINTEREST_CLIENT_SECRET` | Unknown |
| **Google Business** | `gmb` | Yes (photos/text only) | `GOOGLE_GMB_CLIENT_ID`, `GOOGLE_GMB_CLIENT_SECRET` | Unknown |

---

## 3. Eleven-Platform Video Capability Matrix (Official APIs vs Shots)

Every row separates **Mandatory API constraints** from **Quality recommendations**, and distinguishes **(A) Platform app**, **(B) Official Publishing API**, **(C) Shots adapter**, **(D) App approval / account standing**, and **(E) Shots infrastructure**.

### 3.1 Instagram (`instagram-standalone`, Graph API `v25.0`)
- **Official Docs (Verified 2026-11-28):**
  - `https://developers.facebook.com/documentation/instagram-platform/instagram-graph-api/reference/ig-user/media`
  - `https://developers.facebook.com/documentation/instagram-platform/content-publishing`
- **Placements:**
  - **Reels (single video):** `media_type=REELS` (`share_to_feed`, `trial_params`, `collaborators` ≤ 3, `user_tags` ≤ 20).
  - **Carousel (mixed images + videos):** up to 20 items (`media_type=VIDEO`, `is_carousel_item=true`).
  - **Story (single image or video):** `media_type=STORIES` (no caption, collaborators, tags, cover, or first comment).
- **Mandatory Constraints (API):**
  - Container: MP4 or MOV, no edit lists, `moov` atom at front (`+faststart`).
  - Codecs: H.264 or HEVC, progressive scan, closed GOP, 4:2:0 chroma (`yuv420p`); Audio: AAC, ≤ 48 kHz, mono or stereo, 128 kbps.
  - Frame rate: 23–60 FPS. Max width: 1920 px. Max video bitrate: 25 Mbps VBR.
  - Duration: **Reels 3 s – 15 min**; **Stories 3 s – 60 s**.
  - Max File Size: **Reels 300 MB**; **Stories 100 MB**.
  - Aspect Ratio: Reels `0.01:1` to `10:1` (API mandatory); Stories `0.1:1` to `10:1`.
  - Reel Cover: JPEG only, ≤ 8 MB, sRGB (`cover_url`) or `thumb_offset` (ms).
- **Quality Recommendations:** 9:16 (1080×1920), 30 fps, H.264 + AAC 128 kbps; Reels shared to feed crop cover to center 1:1.
- **Native Caption Tracks:** Not supported in Instagram Content Publishing API (use burned-in captions).
- **Upload Lifecycle & Quotas:** URL pull via `POST /{igId}/media` -> poll `GET /{containerId}?fields=status_code,status` -> `POST /{igId}/media_publish`. Quota: 50 API-published posts per rolling 24 hours.
- **Layer Distinction:**
  - Platform app: Interactive stickers, music library, Stories captions, collaborative editing.
  - Publishing API: Reels, Stories, Carousels, `cover_url`/`thumb_offset`, Trial Reels, collaborators/tags. No Story stickers or native SRT tracks.
  - Shots adapter: `instagram-standalone` supports Reels, Stories, mixed Carousels, `cover_url`, `share_to_feed`, `trial_params`, `collaborators`, `user_tags`. (`instagram` Facebook-Login path is blocked at `directPlatformAllowed`.)
  - App approval / Account: Requires Business or Creator account; `instagram_content_publish` approved. Live status: **Unknown**.
  - Shots infra: 512 MiB ingestion cap (above IG's 300 MB/100 MB), 8 min blocking poll cap.

### 3.2 Facebook Pages (`facebook`, Graph API `v25.0`)
- **Official Docs (Verified 2026-11-28):**
  - `https://developers.facebook.com/docs/video-api/guides/publishing`
  - `https://developers.facebook.com/documentation/video-api/page-stories-api`
- **Placements:**
  - **Page Feed Video:** `POST /{pageId}/videos` (alone, no mixed photos).
  - **Page Story Video:** `POST /{pageId}/video_stories` (no text, no first comment; cannot reuse a previously published video).
  - **Page Reels API (`/{pageId}/video_reels`):** Exists in Meta API, **not yet implemented** in Shots adapter (Feed videos go to `/{pageId}/videos`).
- **Mandatory Constraints (API):**
  - Container: MP4 (Shots adapter & `limits.json` enforce `video/mp4`).
  - Codecs: H.264 / H.265 (Stories also accept VP9/AV1), 4:2:0, progressive scan, closed GOP (2–5 s), fixed FPS; Audio: AAC-LC, stereo, 48 kHz, ≥ 128 kbps.
  - Frame rate: 24–60 FPS (Stories). Resolution: Stories min 540×960.
  - Duration: Feed up to 20 min (Shots `limits.json`; Meta Graph supports longer via resumable upload); **Stories 3 s – 60 s** (API explicitly caps Page video stories at 60 s).
  - Max File Size: 1 GB (API); **512 MiB in Shots ingestion**.
- **Quality Recommendations:** Feed 16:9 (1920×1080) or 4:5 (1080×1350) / 1:1; Stories 9:16 (1080×1920), 30 fps.
- **Covers & Native Captions:** Meta Video API supports `/{videoId}/thumbnails` and `/{videoId}/captions` (SRT), **not implemented in Shots adapter** (explicitly unsupported in UI until wired).
- **Upload Lifecycle:** Feed: synchronous URL pull (`file_url`); Story: 3-phase `start` -> `rupload` (`file_url`) -> status poll -> `finish`.
- **App approval / Account:** Requires `pages_manage_posts` / `pages_read_engagement` on Meta app. Live status: **Unknown**.

### 3.3 YouTube (`youtube`, YouTube Data API v3)
- **Official Docs (Verified 2026-11-28):**
  - `https://developers.google.com/youtube/v3/docs/videos/insert`
  - `https://developers.google.com/youtube/v3/docs/thumbnails/set`
  - `https://developers.google.com/youtube/data/reference/rest/v3/captions/insert`
  - `https://developers.google.com/youtube/data/revision_history`
- **Placements:**
  - **Regular Videos & Shorts:** YouTube Data API v3 has **no explicit `isShort` API parameter**. YouTube automatically classifies vertical/square videos (≤ 3 minutes in YouTube's current Shorts eligibility rules) as Shorts; Shots MUST NOT promise guaranteed Shorts placement.
- **Mandatory Constraints (API):**
  - Container: MP4 (Shots enforces `video/mp4`; YouTube API accepts MP4/MOV/WebM/etc.). Alone, `requiresMedia: true`, no images.
  - Metadata required by Shots: explicit `title` (2–100 UTF-16 chars, no `<`/`>`), `privacy` (`public|private|unlisted`), `madeForKids` boolean; optional `tags` (≤ 500 YouTube-counted chars), `containsSyntheticMedia`.
  - Max File Size: YouTube supports up to 256 GB / 12 h (verified channels; 15 min unverified); **Shots ingestion ceiling is 512 MiB**.
  - Custom Thumbnail (`thumbnails.set`): JPEG or PNG, max **50 MB** (raised from 2 MB on 2026-09-14; Shots paid image upload cap is **20 MB**). Supports Shorts custom thumbnails after video processing completes (added 2026-11-03). Requires a phone-verified YouTube channel.
  - Native Caption Tracks (`captions.insert`): SRT / VTT / SBV / TTML / SCC, max **100 MB**, `snippet.videoId`, `snippet.language` (BCP-47), `snippet.name` (≤ 150 chars); `sync` parameter deprecated (timing must be included). Quota cost: **400 units** per insert; requires `youtube.force-ssl` scope (already requested by Shots OAuth!).
- **Quality Recommendations:** 16:9 (1920×1080) for regular demos; 9:16 (1080×1920, ≤ 60 s or ≤ 3 min) for Shorts-style vertical clips; H.264 High, yuv420p, 30 or 60 fps, AAC-LC 192 kbps @ 48 kHz, `+faststart`.
- **Upload Lifecycle & Quotas:** Resumable 8 MiB chunked stream (`POST /upload/youtube/v3/videos?uploadType=resumable`) -> `ConfirmVideo` polling (`videos.list`) -> follow-up `thumbnails.set` and follow-up `captions.insert` (follow-up failures never fail the published video). Video upload quota: ~100 units (updated 2025-12-04, granular bucket 2026-06-01).
- **App approval / Account:** Unverified API projects are no longer forced to private viewing mode as of 2026-11-02 (per official revision history), though creator defaults and channel verification (for thumbnails & >15 min videos) still apply. Live status: **Unknown**.

### 3.4 TikTok (`tiktok`, Content Posting API v2)
- **Official Docs (Verified 2026-11-28):**
  - `https://developers.tiktok.com/doc/content-posting-api-reference-direct-post`
  - `https://developers.tiktok.com/doc/content-posting-api-reference-upload-video`
  - `https://developers.tiktok.com/doc/content-posting-api-media-transfer-guide`
- **Placements:**
  - **Direct Post (`DIRECT_POST`):** Requires live `creator_info/query` privacy levels, explicit creator consent, interaction toggles (`comment`, `duet`, `stitch`), commercial disclosure (`brand_organic_toggle`, `brand_content_toggle`), and AI disclosure (`video_made_with_ai`).
  - **Send to TikTok App (`UPLOAD`):** Inbox draft (`/v2/post/publish/inbox/video/init/`) — takes only video + caption; privacy, interactions, and disclosures are chosen in TikTok app (`SENT_TO_APP` receipt).
- **Mandatory Constraints (API):**
  - Container: MP4 (WebM/MOV also in TikTok docs; Shots enforces `video/mp4`). Alone, `requiresMedia: true`.
  - Duration: Dynamic per-creator `max_video_post_duration_sec` from `creator_info/query` (typically 3 min, 5 min, or 10 min; API max 10 min for inbox/upload).
  - Max File Size: TikTok `FILE_UPLOAD` supports up to 4 GB (chunks 5–64 MB, final chunk up to 128 MB); **Shots ingestion ceiling is 512 MiB**. `PULL_FROM_URL` requires a verified domain/URL prefix (`PLATFORM_PROVIDER_MEDIA_ORIGIN`).
  - Cover Selection: Frame timestamp `video_cover_timestamp_ms` (Direct Post only; custom image cover is NOT in Content Posting API v2).
- **Quality Recommendations:** 9:16 (1080×1920), H.264, 30 or 60 fps, AAC 160 kbps, `+faststart`.
- **Native Caption Tracks:** Not supported in Content Posting API v2 (use burned-in captions).
- **App approval / Account:** Unaudited TikTok apps are restricted to `SELF_ONLY` private posts; TikTok withholds `publicaly_available_post_id` for private/friends posts. Live status: **Unknown**.

### 3.5 LinkedIn (`linkedin` & `linkedin-page`, Marketing/Community REST API `202601`+)
- **Official Docs (Verified 2026-11-28):**
  - `https://learn.microsoft.com/en-us/linkedin/marketing/community-management/shares/videos-api?view=li-lms-2026-10`
- **Placements:** Personal Profile (`urn:li:person:...`) & Company Page (`urn:li:organization:...`) feed posts (`MAIN_FEED`). Visibility: `PUBLIC` or `CONNECTIONS`.
- **Mandatory Constraints (API):**
  - Container: MP4 (`video/mp4`). Alone (`alone: true`, no mixed images).
  - Duration: **3 seconds – 30 minutes** (`3000`–`1800000` ms).
  - Max File Size: **75 KB – 500 MB** (`500_000_000` bytes; Videos API schema allows up to 5 GB for ads, organic feed specification is 500 MB).
  - Upload Lifecycle: `initializeUpload` -> PUT each byte range to its corresponding `uploadInstructions[i].uploadUrl` (4 MiB parts) -> optional PUT thumbnail to `thumbnailUploadUrl` (`media-type-family: STILLIMAGE`) -> optional POST SRT captions multipart to `captionsUploadUrl` -> `finalizeUpload` with `uploadToken` + ordered `uploadedPartIds` (ETags) -> poll `GET /rest/videos/{urn}` until `AVAILABLE` -> `POST /rest/posts`.
  - Custom Thumbnail (`uploadThumbnail: true`): JPEG or PNG, ≤ 5 MB.
  - Native Caption Track (`uploadCaptions: true`): **SRT format only**, **1 track max**, **English-language only** (`locale: EN/US`), uploaded as `multipart/form-data` (`metadata` JSON + `file=@captions.srt;type=text/plain`).
- **Quality Recommendations:** 16:9 (1920×1080), 1:1 (1080×1080), 4:5 (1080×1350), or 9:16 (1080×1920); H.264, 30 fps, AAC 160 kbps, `+faststart`.
- **Deprecation Note:** LinkedIn Marketing Version `202601` sunsets Jan 15, 2027 (plan version header bump when migrating).
- **App approval / Account:** Personal uses `w_member_social`; Pages require Community Management `w_organization_social`. Live status: **Unknown**.

### 3.6 X (`x`, X API v2)
- **Official Docs (Verified 2026-11-28):**
  - `https://docs.x.com/x-api/media/introduction`
  - `https://docs.x.com/x-api/media/quickstart/best-practices`
  - `https://docs.x.com/changelog`
- **Placements:** Standard/Long Post, Replies/Threads, Communities (`community_id`). (Articles take images only.)
- **Mandatory Constraints (API):**
  - Container & Codecs: Non-fragmented MP4 (`moof` refused by Shots X validator), H.264 (`avc1`), AAC-LC (`mp4a`, mono or stereo; HE-AAC rejected), progressive scan, `yuv420p`, ≤ 60 FPS, aspect ratio `1:3` to `3:1`.
  - Duration & Account Tier (verified live via `GET /2/users/me?user.fields=subscription_type`):
    - Standard (`None`): **0.5 s – 20 min**, up to 8 GB at X (**512 MiB in Shots**).
    - Premium / Verified (`Basic|Premium|PremiumPlus`): **0.5 s – 125 min**, up to 16 GB at X (**512 MiB in Shots**).
    - Unknown `subscription_type`: video refused until reconnected.
  - Alone (`alone: true`, cannot mix with photos or GIF).
- **Quality Recommendations:** 16:9 (1920×1080 or 1280×720), 1:1, or 9:16; H.264 High, 30 or 60 fps, AAC-LC 160 kbps.
- **Covers & Native Subtitles:** X API v2 supports `POST /2/media/subtitles/create` for `amplify_video`/`tweet_video` SRT tracks, **not yet wired in Shots X adapter** (explicitly marked unavailable for native delivery; use burned-in captions). No custom video thumbnail API on standard posts.
- **Upload Lifecycle:** Chunked v2 (`/2/media/upload/initialize` -> `/append` -> `/finalize` -> `STATUS` poll -> `POST /2/tweets`).
- **App approval / Account:** Pay-per-use / tier limits on X developer app; live status: **Unknown**.

### 3.7 Threads (`threads`, Threads Graph API `v1.0`)
- **Official Docs (Verified 2026-11-28):**
  - `https://developers.facebook.com/documentation/threads/overview`
  - `https://developers.facebook.com/docs/threads/posts`
- **Placements:** Single video post, mixed carousel (up to 20 images + videos), thread replies.
- **Mandatory Constraints (API):**
  - Container: MP4 or MOV, no edit lists, `+faststart` (`moov` at front).
  - Codecs: H.264 or HEVC, progressive scan, closed GOP, 4:2:0; Audio: AAC, ≤ 48 kHz, mono/stereo, 128 kbps.
  - Frame rate: 23–60 FPS. Max width: 1920 px. Max bitrate: 100 Mbps VBR. Aspect ratio: `0.01:1` to `10:1`.
  - Duration: **> 0 s to 5 min (`300000` ms)**.
  - Max File Size: 1 GB (API); **512 MiB in Shots ingestion**.
- **Quality Recommendations:** 9:16 (1080×1920) or 4:5 (1080×1350) / 16:9; H.264, 30 fps, AAC 128 kbps.
- **Covers & Native Captions:** Not supported in Threads Publishing API.
- **Quotas:** 250 published posts & 1,000 replies per rolling 24 hours. Live account status: **Unknown**.

### 3.8 Bluesky (`bluesky`, AT Protocol XRPC / `video.bsky.app`)
- **Official Docs (Verified 2026-11-28):**
  - `https://github.com/bluesky-social/atproto/tree/main/lexicons/app/bsky/embed`
  - `app.bsky.embed.video`, `app.bsky.video.getUploadLimits`, `app.bsky.video.uploadVideo`
- **Placements:** Feed post, thread replies, quote-with-video (`recordWithMedia`).
- **Mandatory Constraints (API):**
  - Container: MP4 (`video/mp4`) only. Alone (`alone: true`).
  - Max File Size: **300 MB (`300_000_000` bytes)** lexicon cap, further bounded by PDS `blobUploadLimit` and live `app.bsky.video.getUploadLimits` (`canUpload`, `remainingDailyVideos`, `remainingDailyBytes`).
  - Duration: Up to **3 minutes (`180_000` ms)** on `video.bsky.app` (verified live by video service; checked in preflight).
  - Native Caption Tracks (`app.bsky.embed.video#caption`): **WebVTT (`text/vtt`)** blobs uploaded via `com.atproto.repo.uploadBlob`, up to **20 tracks**, each **≤ 20,000 bytes**, each tagged with BCP-47 `lang`.
  - Aspect Ratio: Optional `aspectRatio: {width, height}` on `app.bsky.embed.video` prevents layout shift.
- **Quality Recommendations:** 16:9 (1920×1080), 1:1, or 9:16 (1080×1920); H.264, 30 fps, AAC 128–160 kbps.
- **Covers:** Not supported by `app.bsky.embed.video`.
- **Upload Lifecycle:** `getUploadLimits` -> service auth token -> `POST video.bsky.app/xrpc/app.bsky.video.uploadVideo` -> poll `getJobStatus` (`409 already_exists` returns existing `jobId`) -> optional WebVTT `uploadBlob` -> `com.atproto.repo.createRecord`.
- **App approval / Account:** Requires verified email on Bluesky-hosted accounts; behind `PLATFORM_SOCIAL_BLUESKY_ENABLED=true`. Live status: **Unknown**.

### 3.9 Mastodon (`mastodon` & `mastodon-custom`, Mastodon API v2)
- **Official Docs (Verified 2026-11-28):**
  - `https://docs.joinmastodon.org/entities/Instance/`
  - `https://docs.joinmastodon.org/methods/media/`
  - `https://docs.joinmastodon.org/user/posting/`
- **Placements:** Feed status, thread replies.
- **Mandatory Constraints (Instance-Dynamic via `GET /api/v2/instance`):**
  - Default (`mastodon.social`): MP4, MOV, WebM; alone (`alone: true`); `video_size_limit`: **~99 MiB (`103_809_024` bytes)**; `video_frame_rate_limit`: 60–120 fps (instance-defined); `video_matrix_limit`: pixel ceiling per instance.
  - Custom instances (`mastodon-custom`): Read from `configuration.media_attachments` (`video_size_limit`, `video_frame_rate_limit`, `video_matrix_limit`, `supported_mime_types`) and enforced against connected account capabilities.
  - Custom Thumbnail: Supported via `thumbnail` multipart file field on `POST /api/v2/media` (JPEG/PNG).
- **Quality Recommendations:** H.264/AAC MP4, ≤ 1920 px, 30 fps, ≤ 95 MB for broad instance compatibility.
- **Native Caption Tracks:** Not supported in Mastodon Media API (alt-text `description` supported up to `description_limit`).
- **Upload Lifecycle:** Async `POST /api/v2/media` (202 Accepted) -> poll `GET /api/v1/media/{id}` (206 -> 200) -> `POST /api/v1/statuses` with `Idempotency-Key`.

### 3.10 Pinterest (`pinterest`, Pinterest API v5)
- **Official Docs (Verified 2026-11-28):**
  - `https://developers.pinterest.com/docs/work-with-organic-content-and-users/create-boards-and-pins/`
  - `https://developers.pinterest.com/docs/api/v5/pins-create/`
  - `https://developers.pinterest.com/docs/api/v5/media-get/`
- **Placements:** Organic Image Pin & **Organic Video Pin** on a user-selected Board (`board_id` required).
- **Mandatory Constraints (API):**
  - Container: MP4, MOV, or M4V (Shots validates `video/mp4`, `video/quicktime`). Alone (`alone: true`).
  - Duration: **4 seconds – 15 minutes** (`4000`–`900000` ms).
  - Max File Size: Pinterest API supports up to 2 GB; **Shots ingestion ceiling is 512 MiB**.
  - **Required Cover Image:** Every Video Pin MUST provide a valid cover image (`cover_image_url` — JPEG or PNG, ≤ 20 MB in Shots) and a valid `board_id` (numeric ID from account's boards).
  - Encoding: H.264 or H.265.
- **Quality Recommendations:** 2:3 (1000×1500), 9:16 (1080×1920), or 1:1 (1080×1080); H.264, 30 fps, AAC 128 kbps.
- **Native Caption Tracks:** Not supported in Pinterest Pins v5 API (use burned-in captions).
- **Upload Lifecycle:** `POST /v5/media` (`{"media_type":"video"}`) -> multipart S3 `POST <upload_url>` with `upload_parameters` + `file` (no Bearer header) -> poll `GET /v5/media/{media_id}` until `succeeded` -> `POST /v5/pins` with `media_source: {source_type: "video_id", media_id, cover_image_url}`.
- **App approval / Account:** Requires Standard access for public Pin creation (`boards:read`, `pins:write`); Trial access creates sandbox/private pins. Live status: **Unknown**.

### 3.11 Google Business Profile (`gmb`, Business Profile Local Posts API v4)
- **Official Docs (Verified 2026-11-28):**
  - `https://developers.google.com/my-business/reference/rest/v4/accounts.locations.localPosts`
  - `https://developers.google.com/my-business/reference/rest/v4/accounts.locations.media`
- **Video Support Status:** **EXPLICITLY UNSUPPORTED for Local Posts.**
  - Platform app: Business owners can upload location videos directly in the Google Business Profile dashboard.
  - Publishing API: `accounts.locations.localPosts` officially documents `PHOTO` only for local posts (`mediaFormat: PHOTO`, `sourceUrl`); video uploads via Local Posts API are not supported.
  - Shots behavior: Explicitly refused across `limits.json`, Go scheduling validation, browser preflight, and Video Studio destination picker (with clear explanation).

---

## 4. Separation of Limits: Browser, Shots Ingestion/Storage, and Providers

Shots treats three limit domains independently and surfaces each transparently to the user:

| Limit Domain | Current Bound | Bottlenecks & Coherent Controls |
| --- | --- | --- |
| **1. Browser Processing** (FFmpeg WASM / WebCodecs) | Up to 1 GiB input (`MAX_FILE_BYTES`), `WORKERFS` zero-copy mount (400 MiB memory-copy fallback), COOP/COEP `SharedArrayBuffer` enabled on `/compress-video`, `/create/tools/compress-video`, and `/create/video` | Never forces full-file copies into JS heap when `WORKERFS` is available; falls back to single-threaded core if cross-origin isolation is unavailable; warns clearly on very large files (>400 MiB) in browser mode. |
| **2. Shots Ingestion, Storage & Delivery** (Go API + R2/S3) | **512 MiB (`536_870_912` B)** per video (`limits.json: videoBytes`), 16 MiB multipart parts (32 parts max), per-workspace storage quota (`pro: 50 GiB`, `business: 250 GiB`, `enterprise: 5 TiB`) serialized via Postgres advisory lock | **Hardening applied:** `CompleteAssetUpload` extends HTTP write deadline (`5m`) via `http.ResponseController` so full-file multipart verification never trips the global 30s `WriteTimeout`; `provider-media` streaming keeps a 10m transfer deadline with range support and zero RAM buffering. Raising ingestion past 512 MiB in the future requires updating `limits.json` (`videoBytes`), `uploadPartBytes` / part-signing batch size, `CompleteAssetUpload` async verification (avoiding sync HTTP stream >512 MiB), `videoprocessing` `downloadFile` cap & temp disk volume, `provider-media` transfer deadline, and `MediaReadTimeout` in provider adapters together. |
| **3. Destination Providers** | Per-platform & per-account (e.g. Mastodon ~99 MiB / instance dynamic, IG Story 100 MiB, IG Reel / Bluesky 300 MiB, LinkedIn 500 MiB, TikTok creator duration, X Standard 20m vs Premium 125m) | Enforced identically in browser preflight (`media-rules.ts`), Video Studio compatibility planner (`compatibility.ts`), Go scheduling (`content_draft_media.go`), and publish-time rechecks (`LoadPublishJob`). Variants are generated from the preserved original (`parentAssetId`) only with user preview and approval — never silently trimmed, cropped, muted, or overwritten. |
