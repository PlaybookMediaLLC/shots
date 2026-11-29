import assert from 'node:assert/strict'
import test from 'node:test'
import {
  VIDEO_PLACEMENTS,
  analyzePlacementCompatibility,
  tieredLimitSummary,
} from '@/lib/video-studio/compatibility'
import {
  formatSrt,
  formatVtt,
  parseSubtitles,
  remapCaptionsForSegments,
  transcriptToTimedCues,
  validateNativeCaptionsForChannel,
} from '@/lib/video-studio/subtitles'
import {
  buildVideoStudioPasses,
  createDefaultRecipe,
  resolveOutputDimensions,
} from '@/lib/video-studio/recipe'
import {
  createBatchTasks,
  runVideoBatch,
  type BatchVariantExecutionResult,
} from '@/lib/video-studio/batch-runner'

test('compatibility catalog covers all 11 product channels and keeps Google Business video unsupported', () => {
  const channels = new Set(VIDEO_PLACEMENTS.map((p) => p.channel))
  for (const required of [
    'instagram',
    'facebook',
    'youtube',
    'tiktok',
    'linkedin',
    'x',
    'threads',
    'bluesky',
    'mastodon',
    'pinterest',
    'gmb',
  ]) {
    assert.ok(channels.has(required as never), `missing channel ${required}`)
  }

  const gmb = analyzePlacementCompatibility('gmb', {
    bytes: 5_000_000,
    durationMs: 15_000,
    width: 1920,
    height: 1080,
    mimeType: 'video/mp4',
  })
  assert.equal(gmb.status, 'unsupported')
  assert.equal(gmb.blockers[0]?.code, 'unsupported_destination')
})

test('compatibility separates browser, Shots 512 MiB ingestion, and provider limits', () => {
  const limits = tieredLimitSummary('bluesky', { blueskyVideoMaxBytes: 50_000_000 })
  assert.equal(limits.browserMaxBytes, 1024 * 1024 * 1024)
  assert.equal(limits.shotsIngestionMaxBytes, 512 * 1024 * 1024)
  assert.equal(limits.providerMaxBytes, 50_000_000)
  assert.equal(limits.effectiveMaxBytes, 50_000_000)

  const huge = analyzePlacementCompatibility('youtube-video', {
    bytes: 600 * 1024 * 1024,
    durationMs: 60_000,
    width: 1920,
    height: 1080,
    mimeType: 'video/mp4',
  })
  assert.ok(huge.blockers.some((b) => b.code === 'shots_ingestion_limit'))
})

test('compatibility enforces Pinterest required cover, YouTube Shorts honesty, and Mastodon/Bluesky standing', () => {
  const pinNoCover = analyzePlacementCompatibility('pinterest-video', {
    bytes: 12_000_000,
    durationMs: 25_000,
    width: 1080,
    height: 1920,
    mimeType: 'video/mp4',
  })
  assert.ok(pinNoCover.blockers.some((b) => b.code === 'cover_required'))

  const pinWithCover = analyzePlacementCompatibility(
    'pinterest-video',
    {
      bytes: 12_000_000,
      durationMs: 25_000,
      width: 1080,
      height: 1920,
      mimeType: 'video/mp4',
    },
    { hasCoverSelected: true }
  )
  assert.equal(pinWithCover.blockers.length, 0)

  const ytShort = analyzePlacementCompatibility('youtube-short', {
    bytes: 20_000_000,
    durationMs: 210_000,
    width: 1920,
    height: 1080,
    mimeType: 'video/mp4',
  })
  assert.ok(ytShort.recommendations.some((r) => r.code === 'placement_caveat'))
  assert.ok(ytShort.recommendations.some((r) => r.code === 'provider_duration_max'))

  const bskyBlocked = analyzePlacementCompatibility(
    'bluesky',
    {
      bytes: 10_000_000,
      durationMs: 30_000,
      width: 1280,
      height: 720,
      mimeType: 'video/mp4',
    },
    { standing: { blueskyVideoCanUpload: false } }
  )
  assert.ok(bskyBlocked.blockers.some((b) => b.code === 'account_limit'))

  const mastoSmall = analyzePlacementCompatibility(
    'mastodon',
    {
      bytes: 45_000_000,
      durationMs: 20_000,
      width: 1280,
      height: 720,
      mimeType: 'video/mp4',
    },
    { standing: { mastodonVideoMaxBytes: 40_000_000 } }
  )
  assert.ok(mastoSmall.blockers.some((b) => b.code === 'provider_size'))
})

test('subtitles parse SRT and WebVTT, round-trip losslessly, remap across joined clips, and validate channels', () => {
  const sampleVtt = `\uFEFFWEBVTT

00:01.200 --> 00:03.500 align:start
<i>Welcome</i> to Shots!

00:05.000 --> 00:08.250
Build polished release videos.
`
  const cues = parseSubtitles(sampleVtt)
  assert.equal(cues.length, 2)
  assert.equal(cues[0]?.start, 1200)
  assert.equal(cues[0]?.end, 3500)
  assert.equal(cues[0]?.text, 'Welcome to Shots!')

  const srt = formatSrt(cues)
  assert.match(srt, /00:00:01,200 --> 00:00:03,500/)
  assert.deepEqual(
    parseSubtitles(srt).map((c) => ({ start: c.start, end: c.end, text: c.text })),
    cues.map((c) => ({ start: c.start, end: c.end, text: c.text }))
  )

  const vtt = formatVtt(cues)
  assert.ok(vtt.startsWith('WEBVTT\n\n'))

  // Remap captions when joining [1000..4000] and [5000..9000].
  const remapped = remapCaptionsForSegments(cues, [
    { startMs: 1000, endMs: 4000 },
    { startMs: 5000, endMs: 9000 },
  ])
  assert.equal(remapped.length, 2)
  assert.equal(remapped[0]?.start, 200)
  assert.equal(remapped[0]?.end, 2500)
  assert.equal(remapped[1]?.start, 3000)
  assert.equal(remapped[1]?.end, 6250)

  const generated = transcriptToTimedCues(
    'First feature launched. Second improvement is faster.',
    10_000
  )
  assert.equal(generated.length, 2)
  assert.equal(generated[0]?.start, 0)
  assert.equal(generated[1]?.end, 10_000)

  // Channel caption validation: LinkedIn English SRT only, Bluesky VTT, Instagram burned-in.
  assert.equal(validateNativeCaptionsForChannel('linkedin', cues, 'en').problems.length, 0)
  assert.ok(validateNativeCaptionsForChannel('linkedin', cues, 'es').problems.length > 0)
  assert.equal(validateNativeCaptionsForChannel('bluesky', cues, 'es').preferredFormat, 'vtt')
  assert.equal(validateNativeCaptionsForChannel('instagram', cues, 'en').supported, false)
})

test('recipe resolves dimensions without upscaling and builds valid 1-pass and 2-pass FFmpeg args', () => {
  const smallSource = { durationSec: 30, width: 640, height: 360, hasAudio: true }
  const defaultRecipe = createDefaultRecipe({ profileName: 'linkedin' })
  assert.deepEqual(resolveOutputDimensions(smallSource, defaultRecipe), { width: 640, height: 360 })

  const verticalBlur = createDefaultRecipe({
    profileName: 'instagram',
    aspectPreset: '9:16',
    reframeMode: 'blur_pad',
    segments: [
      { id: 's1', startMs: 0, endMs: 5000, label: 'Part 1' },
      { id: 's2', startMs: 10000, endMs: 15000, label: 'Part 2' },
    ],
    rotationDeg: 90,
    audio: {
      mute: false,
      gainDb: 3,
      fadeInMs: 250,
      fadeOutMs: 250,
      normalizeLoudness: true,
      extraAudioGainDb: -12,
      extraAudioStartMs: 500,
    },
  })
  const passes = buildVideoStudioPasses({
    inputPath: '/input/source.mp4',
    info: smallSource,
    recipe: verticalBlur,
    extraAudioPath: '/extra-audio.bin',
    brandOverlayPath: '/brand-overlay.png',
    captionOverlays: [{ path: '/cap-0.png', x: 100, y: 1400, startSec: 0.5, endSec: 2.5 }],
  })
  assert.equal(passes.length, 1)
  const filterIdx = passes[0]!.indexOf('-filter_complex')
  assert.ok(filterIdx >= 0)
  const filterGraph = passes[0]![filterIdx + 1] ?? ''
  assert.ok(filterGraph.includes('concat=n=2:v=1:a=1'))
  assert.ok(filterGraph.includes('gblur=sigma=3'))
  assert.ok(filterGraph.includes('loudnorm=I=-16'))
  assert.ok(filterGraph.includes('amix=inputs=2'))
  assert.ok(filterGraph.includes("overlay=100:1400:enable='between(t,0.500,2.500)'"))

  // avoidUpscale caps reframed dimensions to source bounds instead of upscaling 360p -> 1080x1920.
  const noUpscaleDims = resolveOutputDimensions(smallSource, verticalBlur)
  assert.deepEqual(noUpscaleDims, { width: 360, height: 640 })
  const allowUpscaleDims = resolveOutputDimensions(smallSource, {
    ...verticalBlur,
    avoidUpscale: false,
  })
  assert.equal(allowUpscaleDims.width, 1080)
  assert.equal(allowUpscaleDims.height, 1920)

  // Target-MB 2-pass encoding with segments + audio filters + extra audio MUST keep Pass 1 video-only.
  const targetRecipe = createDefaultRecipe({
    segments: [
      { id: 's1', label: 'A', startMs: 0, endMs: 5_000 },
      { id: 's2', label: 'B', startMs: 10_000, endMs: 20_000 },
    ],
    rateMode: 'target_mb',
    targetMb: 8,
    audio: {
      mute: false,
      gainDb: 2,
      fadeInMs: 200,
      fadeOutMs: 200,
      normalizeLoudness: true,
      extraAudioGainDb: -10,
      extraAudioStartMs: 0,
    },
  })
  const twoPass = buildVideoStudioPasses({
    inputPath: '/input/source.mp4',
    info: smallSource,
    recipe: targetRecipe,
    extraAudioPath: '/extra-audio.bin',
  })
  assert.equal(twoPass.length, 2)
  assert.ok(twoPass[0]!.includes('-pass') && twoPass[0]!.includes('1'))
  assert.ok(twoPass[1]!.includes('-pass') && twoPass[1]!.includes('2'))
  const pass1Graph = twoPass[0]![twoPass[0]!.indexOf('-filter_complex') + 1] ?? ''
  assert.ok(!pass1Graph.includes('loudnorm'), 'Pass 1 must not emit unmapped audio filters')
  assert.ok(!pass1Graph.includes('amix'), 'Pass 1 must not include extra audio mix')
  assert.ok(!twoPass[0]!.includes('/extra-audio.bin'), 'Pass 1 must not attach extra audio input')
  assert.ok(pass1Graph.includes('concat=n=2:v=1:a=0'), 'Pass 1 concat must be video-only')

  // Unachievably small target_mb throws an explicit error.
  assert.throws(
    () =>
      buildVideoStudioPasses({
        inputPath: '/input/source.mp4',
        info: { ...smallSource, durationSec: 3600 },
        recipe: createDefaultRecipe({ rateMode: 'target_mb', targetMb: 1 }),
      }),
    /too small/i
  )
})

test('transcriptToTimedCues guarantees strict ordering on dense short videos and Bluesky rejects >20 KB VTT', () => {
  const dense = transcriptToTimedCues(
    'One! Two! Three! Four! Five! Six! Seven! Eight! Nine! Ten!',
    1_500
  )
  assert.ok(dense.length >= 1)
  for (const cue of dense) {
    assert.ok(cue.start >= 0 && cue.end > cue.start && cue.end <= 1_500)
  }

  const bigCues = Array.from({ length: 400 }, (_, i) => ({
    id: `c-${i}`,
    start: i * 1_000,
    end: i * 1_000 + 800,
    text: 'This is a long subtitle line repeated to exceed twenty kilobytes of WebVTT payload.',
  }))
  const check = validateNativeCaptionsForChannel('bluesky', bigCues, 'en')
  assert.equal(check.supported, true)
  assert.ok(check.problems.some((p) => p.includes('exceeds')))

  const badLang = validateNativeCaptionsForChannel('bluesky', [bigCues[0]!], '12345')
  assert.ok(badLang.problems.some((p) => p.includes('BCP-47')))
})

test('resilient batch runner isolates failures, retries only failed work, reuses cache, and honors AbortSignal', async () => {
  const r1 = createDefaultRecipe({
    profileName: 'instagram',
    aspectPreset: '9:16',
    reframeMode: 'blur_pad',
  })
  const r2 = createDefaultRecipe({
    profileName: 'linkedin',
    aspectPreset: '16:9',
    reframeMode: 'contain',
  })
  const tasks = createBatchTasks('src-1', [
    {
      id: 't1',
      label: 'Instagram Reel',
      placementId: 'instagram-reel',
      fileName: 'ig.mp4',
      recipe: r1,
    },
    { id: 't2', label: 'LinkedIn', placementId: 'linkedin', fileName: 'li.mp4', recipe: r2 },
  ])

  const cache = new Map<string, BatchVariantExecutionResult>()
  let attemptsT1 = 0
  let attemptsT2 = 0

  const firstRun = await runVideoBatch({
    tasks,
    completedCache: cache,
    execute: async (task, onProgress) => {
      onProgress(0.5)
      if (task.id === 't1') {
        attemptsT1++
        throw new Error('transient wasm failure')
      }
      attemptsT2++
      return {
        bytes: 2_000_000,
        width: 1920,
        height: 1080,
        durationMs: 15_000,
        meetsTargetSize: true,
      }
    },
  })

  assert.equal(firstRun.tasks[0]?.status, 'failed')
  assert.equal(firstRun.tasks[1]?.status, 'completed')
  assert.equal(attemptsT1, 1)
  assert.equal(attemptsT2, 1)

  // Retry only failed work — t2 is untouched and reused from cache!
  const retryRun = await runVideoBatch({
    tasks: firstRun.tasks,
    completedCache: cache,
    onlyIncomplete: true,
    execute: async (task) => {
      if (task.id === 't1') attemptsT1++
      if (task.id === 't2') attemptsT2++
      return {
        bytes: 1_500_000,
        width: 1080,
        height: 1920,
        durationMs: 15_000,
        meetsTargetSize: true,
      }
    },
  })

  assert.equal(retryRun.tasks[0]?.status, 'completed')
  assert.equal(retryRun.tasks[1]?.status, 'completed')
  assert.equal(attemptsT1, 2)
  assert.equal(attemptsT2, 1)

  // Re-running a fresh batch with identical source+recipe reuses cache with zero re-encodes.
  const freshTasks = createBatchTasks('src-1', [
    {
      id: 't1-again',
      label: 'Instagram Reel',
      placementId: 'instagram-reel',
      fileName: 'ig.mp4',
      recipe: r1,
    },
  ])
  const cachedRun = await runVideoBatch({
    tasks: freshTasks,
    completedCache: cache,
    execute: async () => {
      throw new Error('should not execute cached variant')
    },
  })
  assert.equal(cachedRun.tasks[0]?.status, 'completed')
  assert.equal(cachedRun.tasks[0]?.reused, true)

  // Pre-aborted AbortSignal cancels queued tasks without executing them.
  const controller = new AbortController()
  controller.abort()
  const abortedRun = await runVideoBatch({
    tasks: createBatchTasks('src-2', [
      { id: 't-abort', label: 'Abort test', placementId: 'x', fileName: 'x.mp4', recipe: r1 },
    ]),
    completedCache: new Map(),
    signal: controller.signal,
    execute: async () => {
      throw new Error('must not execute after abort')
    },
  })
  assert.equal(abortedRun.tasks[0]?.status, 'cancelled')
})
