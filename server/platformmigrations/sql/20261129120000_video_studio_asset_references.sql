-- Preserve every prior clause of platform_asset_in_use_v1 from
-- 20261128110000_video_processing_pipeline.sql and add retention protection for
-- Pinterest video covers, LinkedIn video thumbnails/captions, Mastodon video
-- thumbnails, YouTube caption tracks, and Bluesky caption tracks.

CREATE OR REPLACE FUNCTION platform_asset_in_use_v1(org text, asset text, history boolean) RETURNS boolean
LANGUAGE sql STABLE AS $$
 SELECT EXISTS (
   SELECT 1 FROM content_draft d WHERE d."organizationId" = org AND d.status <> 'archived'
     AND (d."assetIds" ? asset OR jsonb_path_exists(jsonb_build_array(d.body, d."platformVersions"),
       '$.** ? (@.assetId == $id || @.coverAssetId == $id || @.thumbnailAssetId == $id || @.videoThumbnailAssetId == $id || @.videoCaptionAssetId == $id || @.mastodonThumbnailAssetId == $id)',
       jsonb_build_object('id', asset))))
 OR EXISTS (
   SELECT 1 FROM scheduled_post p WHERE p."organizationId" = org
     AND (p.status IN ('DRAFT', 'SCHEDULED', 'PROCESSING', 'UNKNOWN_DELIVERY') OR history AND p.status = 'PUBLISHED')
     AND (p."assetId" = asset OR coalesce(p."assetIds", '[]') ? asset
       OR p."publishOptions"->>'documentAssetId' = asset OR p."publishOptions"->>'articleCoverAssetId' = asset
       OR p."publishOptions"->'instagram'->>'coverAssetId' = asset OR p."publishOptions"->'youtube'->>'thumbnailAssetId' = asset
       OR p."publishOptions"->'pinterest'->>'coverAssetId' = asset
       OR p."publishOptions"->>'videoThumbnailAssetId' = asset
       OR p."publishOptions"->>'videoCaptionAssetId' = asset
       OR p."publishOptions"->>'mastodonThumbnailAssetId' = asset
       OR jsonb_path_exists(coalesce(p."publishOptions"->'youtube'->'captions', '[]'), '$[*].assetId ? (@ == $id)', jsonb_build_object('id', asset))
       OR jsonb_path_exists(coalesce(p."publishOptions"->'blueskyCaptions', '[]'), '$[*].assetId ? (@ == $id)', jsonb_build_object('id', asset))
       OR jsonb_path_exists(coalesce(p.replies, '[]'), '$[*].assetIds[*] ? (@ == $id)', jsonb_build_object('id', asset))))
 OR EXISTS (
   SELECT 1 FROM content_batch_item i JOIN content_batch b ON b.id = i."batchId"
   WHERE i."organizationId" = org AND b."archivedAt" IS NULL
     AND (jsonb_path_exists(i.media, '$[*] ? (@.assetId == $id || @.uploadAssetId == $id)', jsonb_build_object('id', asset))
       OR jsonb_path_exists(coalesce(i.grid, '{}'), '$.slots[*] ? (@.assetId == $id)', jsonb_build_object('id', asset))
       OR coalesce(i.grid->>'musicAssetId', '') = asset
       OR coalesce(i.grid->>'closingAssetId', '') = asset))
 OR EXISTS (SELECT 1 FROM platform_release_qualification_asset q WHERE q."organizationId" = org AND q."assetId" = asset)
 OR EXISTS (
   SELECT 1 FROM video_transcode_job j WHERE j."organizationId" = org
     AND j.status IN ('PENDING', 'PROCESSING') AND j."sourceAssetId" = asset)
 OR EXISTS (
   SELECT 1 FROM video_transcode_job j WHERE j."organizationId" = org
     AND j.status IN ('PENDING', 'PROCESSING', 'COMPLETED') AND j."outputAssetId" = asset)
$$;
