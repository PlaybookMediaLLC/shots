import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'
import { MAX_LAST_EXPORT_BYTES, useExportProgress } from '@/hooks/useExportProgress'
import {
  ALPHA_WEBM_UNSUPPORTED_MESSAGE,
  exportAnimationVideo,
  exportSlideshowVideo,
} from '@/lib/export-slideshow-video'
import { packageDeliveredFiles } from '@/lib/export/export-design'
import {
  DEFAULT_EXPORT_SETTINGS,
  frameRateFor,
  loadExportSettings,
  resolveInitialExportFormat,
  withCurrentCanvas,
} from '@/lib/export/export-settings'
import {
  extensionFor,
  FORMAT_INFO,
  formatForMimeType,
  formatHasControl,
  isAnimatedFormat,
  mimeTypeFor,
  outputFormatSchema,
} from '@/lib/export/formats'
import {
  batchEntryPath,
  designFileName,
  safeBaseName,
  sizeSlug,
  zipFileName,
} from '@/lib/export/naming'
import {
  canvasTarget,
  customTarget,
  EXPORT_SIZE_PRESETS,
  exportTargetSchema,
  getSizePreset,
  toggleTarget,
} from '@/lib/export/sizes'

test('every format has a unique MIME type and extension that map back to it', () => {
  const mimes = new Set<string>()
  for (const format of outputFormatSchema.options) {
    const info = FORMAT_INFO[format]
    assert.ok(!mimes.has(info.mime), `${format} MIME is unique`)
    mimes.add(info.mime)
    assert.equal(formatForMimeType(mimeTypeFor(format)), format)
    assert.match(extensionFor(format), /^[a-z0-9]+$/)
  }
  assert.equal(formatForMimeType('video/webm; codecs=vp9'), 'webm')
  assert.equal(formatForMimeType('IMAGE/JPEG'), 'jpeg')
  assert.equal(formatForMimeType('text/html'), null)
  assert.equal(extensionFor('jpeg'), 'jpg')
  assert.equal(mimeTypeFor('svg'), 'image/svg+xml')
  assert.equal(mimeTypeFor('pdf'), 'application/pdf')
})

test('each format shows only the controls that change it', () => {
  // Lossless and vector formats have no quality; JPEG, PDF, and MP4 have no transparency.
  assert.ok(!formatHasControl('png', 'quality'))
  assert.ok(!formatHasControl('svg', 'quality'))
  assert.ok(formatHasControl('jpeg', 'quality'))
  assert.ok(!formatHasControl('jpeg', 'transparency'))
  assert.ok(!formatHasControl('pdf', 'transparency'))
  assert.ok(formatHasControl('webm', 'transparency'))
  assert.ok(!formatHasControl('mp4', 'transparency'))
  assert.ok(formatHasControl('pdf', 'compression'))
  // Several sizes come from the render frame, which draws stills only.
  for (const format of outputFormatSchema.options) {
    assert.equal(formatHasControl(format, 'sizes'), !isAnimatedFormat(format), format)
    assert.equal(formatHasControl(format, 'fps'), isAnimatedFormat(format), format)
  }
  assert.ok(formatHasControl('gif', 'width') && !formatHasControl('mp4', 'width'))
})

test('size presets are valid, unique, and include every group', () => {
  const ids = new Set<string>()
  for (const preset of EXPORT_SIZE_PRESETS) {
    assert.doesNotThrow(() => exportTargetSchema.parse(preset))
    assert.ok(!ids.has(preset.id), `${preset.id} is unique`)
    ids.add(preset.id)
  }
  const groups = new Set(EXPORT_SIZE_PRESETS.map((preset) => preset.group))
  for (const group of ['social', 'marketing', 'presentation', 'app-store'] as const)
    assert.ok(groups.has(group))
  assert.deepEqual(getSizePreset('instagram-story'), {
    group: 'social',
    height: 1920,
    id: 'instagram-story',
    label: 'Instagram story',
    width: 1080,
  })
  assert.deepEqual(getSizePreset('ipad-13-m4'), {
    group: 'app-store',
    height: 2752,
    id: 'ipad-13-m4',
    label: 'iPad Pro 13" (M4)',
    width: 2064,
  })
  assert.deepEqual(getSizePreset('macos-desktop'), {
    group: 'app-store',
    height: 1800,
    id: 'macos-desktop',
    label: 'macOS App Store',
    width: 2880,
  })
})

test('custom sizes are validated with a readable error', () => {
  assert.deepEqual(customTarget(800, 600), {
    group: 'custom',
    height: 600,
    id: 'custom-800x600',
    label: '800×600',
    width: 800,
  })
  assert.throws(() => customTarget(10, 600), /between 16 and 8192/)
  assert.throws(() => customTarget(800.5, 600), /whole pixels/)
  assert.throws(() => customTarget(9000, 600), /between 16 and 8192/)
})

test('toggling targets adds and removes by id, in pick order', () => {
  const story = getSizePreset('instagram-story')!
  const og = getSizePreset('open-graph')!
  const picked = toggleTarget(toggleTarget([], story), og)
  assert.deepEqual(
    picked.map((target) => target.id),
    ['instagram-story', 'open-graph']
  )
  assert.deepEqual(
    toggleTarget(picked, story).map((target) => target.id),
    ['open-graph']
  )
})

test('names are safe for every file system and ZIP', () => {
  assert.equal(safeBaseName('../../etc/passwd'), 'etc-passwd')
  assert.equal(
    safeBaseName('Screen Shot 2026-10-16 at 9.05.10.png'),
    'Screen-Shot-2026-10-16-at-9.05.10'
  )
  assert.equal(safeBaseName('räksmörgås.JPG'), 'räksmörgås')
  assert.equal(safeBaseName('...'), 'shots')
  assert.equal(safeBaseName('a/b\\c:d*e?f"g<h>i|j'), 'a-b-c-d-e-f-g-h-i-j')
  assert.equal(safeBaseName('x'.repeat(200)).length, 60)
})

test('design files carry their size; a PDF holds every size', () => {
  const story = getSizePreset('instagram-story')!
  assert.equal(sizeSlug(story), 'instagram-story-1080x1920')
  assert.equal(sizeSlug(story, 2), 'instagram-story-1080x1920@2x')
  assert.equal(sizeSlug(canvasTarget(1920, 1440)), '1920x1440')
  assert.equal(
    designFileName('launch.png', 'png', canvasTarget(1920, 1440)),
    'launch-1920x1440.png'
  )
  assert.equal(
    designFileName('launch', 'jpeg', story, 2),
    'launch-instagram-story-1080x1920@2x.jpg'
  )
  assert.equal(designFileName('launch', 'pdf', story), 'launch.pdf')
  assert.equal(designFileName('', 'gif'), 'shots.gif')
  assert.equal(zipFileName('launch.png', 'sizes'), 'launch-sizes.zip')
})

test('batch files sit in one folder per size, numbered in import order', () => {
  const og = getSizePreset('open-graph')!
  assert.equal(
    batchEntryPath({ format: 'png', index: 0, name: 'Home page.png', target: og, total: 30 }),
    'open-graph-1200x630/01-Home-page.png'
  )
  assert.equal(
    batchEntryPath({ format: 'webp', index: 9, name: 'b.png', scale: 2, target: og, total: 10 }),
    'open-graph-1200x630@2x/10-b.webp'
  )
  assert.equal(
    batchEntryPath({ format: 'pdf', index: 2, name: 'c.png', target: og, total: 3 }),
    '3-c.pdf'
  )
})

test('stored export settings are read field by field, and bad values fall back', () => {
  const storage = (value: string | null) => ({ getItem: () => value })
  assert.deepEqual(loadExportSettings(storage(null)), DEFAULT_EXPORT_SETTINGS)
  assert.deepEqual(loadExportSettings(storage('{not json')), DEFAULT_EXPORT_SETTINGS)
  const loaded = loadExportSettings(
    storage(
      JSON.stringify({
        format: 'tiff',
        gifWidth: 123,
        quality: 'low',
        scale: 9,
        targets: [{ id: '../x' }],
      })
    )
  )
  assert.equal(loaded.format, DEFAULT_EXPORT_SETTINGS.format)
  assert.equal(loaded.quality, 'low')
  assert.equal(loaded.scale, DEFAULT_EXPORT_SETTINGS.scale)
  assert.equal(loaded.gifWidth, DEFAULT_EXPORT_SETTINGS.gifWidth)
  assert.deepEqual(
    loaded.targets.map((target) => target.id),
    ['canvas']
  )
  const story = getSizePreset('instagram-story')!
  assert.deepEqual(withCurrentCanvas([canvasTarget(1, 1), story], { height: 1080, width: 1920 }), [
    canvasTarget(1920, 1080),
    story,
  ])
  assert.equal(frameRateFor('gif', 60), 15)
  assert.equal(frameRateFor('mp4', 24), 24)
})

test('packageDeliveredFiles handles single file, multi-file ZIP, and empty input', async () => {
  await assert.rejects(() => packageDeliveredFiles([], 'empty'), /No files to package/)

  const singleBlob = new Blob(['png-bytes'], { type: 'image/png' })
  const single = await packageDeliveredFiles([{ blob: singleBlob, name: 'shot.png' }], 'shot')
  assert.equal(single.blob, singleBlob)
  assert.equal(single.name, 'shot.png')

  const multi = await packageDeliveredFiles(
    [
      { blob: new Blob(['a'], { type: 'image/png' }), name: 'shot-1.png' },
      { blob: new Blob(['b'], { type: 'image/png' }), name: 'shot-2.png' },
    ],
    'shot'
  )
  assert.match(multi.name, /\.zip$/)
  assert.ok(multi.blob.size > 0)
})

test('useExportProgress bounds lastExport size and clears it on new export', () => {
  const progress = useExportProgress.getState()
  const small = new Blob(['ok'], { type: 'image/png' })
  progress.recordLastExport({ blob: small, fileName: 'shot.png' })
  assert.equal(useExportProgress.getState().lastExport?.fileName, 'shot.png')

  // Starting a new export clears the prior blob immediately to avoid doubling heap.
  useExportProgress.getState().start()
  assert.equal(useExportProgress.getState().lastExport, null)
  useExportProgress.getState().done()

  // Oversized deliverables are not retained in memory.
  const oversized = { size: MAX_LAST_EXPORT_BYTES + 1 } as Blob
  useExportProgress.getState().recordLastExport({ blob: oversized, fileName: 'huge.mp4' })
  assert.equal(useExportProgress.getState().lastExport, null)
})

test('transparent WebM fails fast when WebCodecs is unavailable without mutating store', async () => {
  const { useImageStore } = await import('@/lib/store')
  useImageStore.getState().clearImage()
  useImageStore.temporal.getState().clear()
  const opacityBefore = useImageStore.getState().backgroundConfig.opacity
  const pastBefore = useImageStore.temporal.getState().pastStates.length

  await assert.rejects(
    () => exportSlideshowVideo({ format: 'webm', transparent: true }),
    (error: unknown) => error instanceof Error && error.message === ALPHA_WEBM_UNSUPPORTED_MESSAGE
  )
  await assert.rejects(
    () => exportAnimationVideo({ encoder: 'ffmpeg', format: 'webm', transparent: true }),
    (error: unknown) => error instanceof Error && error.message === ALPHA_WEBM_UNSUPPORTED_MESSAGE
  )

  assert.equal(useImageStore.getState().backgroundConfig.opacity, opacityBefore)
  assert.equal(useImageStore.temporal.getState().pastStates.length, pastBefore)
})

test('resolveInitialExportFormat auto-selects MP4 from Timeline/animated views while keeping animated choices', () => {
  for (const still of ['png', 'jpeg', 'webp', 'svg', 'pdf'] as const) {
    assert.equal(resolveInitialExportFormat(still, true), 'mp4', `${still} switches to mp4`)
    assert.equal(resolveInitialExportFormat(still, false), still, `${still} stays still`)
  }
  for (const animated of ['gif', 'mp4', 'webm'] as const) {
    assert.equal(
      resolveInitialExportFormat(animated, true),
      animated,
      `${animated} stays selected in animated view`
    )
    assert.equal(resolveInitialExportFormat(animated, false), animated)
  }
})

test('editor output flows retire ExportSlideshowDialog and enforce 3 non-overlapping verbs', () => {
  const webRoot = process.cwd()
  assert.equal(
    existsSync(resolve(webRoot, 'lib/export-slideshow-dialog.tsx')),
    false,
    'legacy ExportSlideshowDialog must be deleted'
  )

  const editorHeader = readFileSync(resolve(webRoot, 'components/editor/EditorHeader.tsx'), 'utf8')
  assert.ok(!editorHeader.includes('ExportSlideshowDialog'))
  assert.ok(!editorHeader.includes('Export video…'))
  assert.ok(!editorHeader.includes('Embed or share a link'))

  const exportPanel = readFileSync(resolve(webRoot, 'components/export/ExportPanel.tsx'), 'utf8')
  assert.ok(!exportPanel.includes('UseInPostButton'))
  assert.ok(!exportPanel.includes('PrepareScreenshotPost'))
  assert.ok(!exportPanel.includes('embed?:'))

  const shareDialog = readFileSync(
    resolve(webRoot, 'components/editor/share/ShareDialog.tsx'),
    'utf8'
  )
  assert.ok(shareDialog.includes('Create share link'))
  assert.ok(shareDialog.includes('Creating link…'))
  assert.ok(shareDialog.includes('Link ready'))
  for (const banned of ['Publish link', 'Publishing…', 'Published', 'Publishes this design']) {
    assert.ok(!shareDialog.includes(banned), `ShareDialog must not include "${banned}"`)
  }

  const saveButton = readFileSync(
    resolve(webRoot, 'components/workspace/SaveToWorkspaceButton.tsx'),
    'utf8'
  )
  assert.ok(saveButton.includes('Save to Library'))
  assert.ok(saveButton.includes('Saved to Library'))
  assert.ok(!saveButton.includes('Save to workspace'))
})
