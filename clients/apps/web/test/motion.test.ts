import assert from 'node:assert/strict'
import test from 'node:test'
import { planAudioMix, scheduleFrom } from '../lib/animation/audio-mix'
import { normalizeAudioType } from '../lib/animation/audio-type'
import { cubicBezier, easeProgress } from '../lib/animation/bezier'
import {
  addCaption,
  duplicateKeyframe,
  MIN_KEYFRAME_GAP_MS,
  moveKeyframeNonDestructive,
  pasteKeyframeAt,
  removeKeyframe,
  removeKeyframes,
  retimeKeyframesProportionally,
  setKeyframe,
  setScroll,
  translateKeyframes,
  updateKeyframe,
} from '../lib/animation/motion-commands'
import { stepNumericValue } from '../lib/editor-shortcuts'
import { useMotionUI } from '../lib/store/motion-ui'
import {
  captionsAt,
  coverOverflow,
  elementWithMotion,
  IDENTITY_MOTION,
  layerMotionAt,
  revealedUnits,
  revealUnits,
  scrollObjectPosition,
  scrollProgressAt,
  trackValueAt,
} from '../lib/animation/motion-evaluate'
import {
  type AudioClip,
  emptyMotion,
  keyframeTrackSchema,
  type ScrollMotion,
  type TextReveal,
} from '../lib/animation/motion-schema'
import { createElement } from '../lib/editor/elements/schema'
import { useImageStore } from '../lib/store'

const close = (actual: number, expected: number, tolerance = 1e-4, message?: string) =>
  assert.ok(
    Math.abs(actual - expected) <= tolerance,
    message ?? `${actual} is not within ${tolerance} of ${expected}`
  )

/** The curve's y at x, found by brute force: an independent check on the solver. */
function bruteForceBezier(x1: number, y1: number, x2: number, y2: number, x: number) {
  const point = (t: number, a: number, b: number) =>
    3 * (1 - t) ** 2 * t * a + 3 * (1 - t) * t ** 2 * b + t ** 3
  let best = 0
  for (let step = 0; step <= 200_000; step++) {
    const t = step / 200_000
    if (Math.abs(point(t, x1, x2) - x) < Math.abs(point(best, x1, x2) - x)) best = t
  }
  return point(best, y1, y2)
}

test('cubic-bezier matches the CSS curves', () => {
  const ease = cubicBezier({ x1: 0.25, x2: 0.25, y1: 0.1, y2: 1 })
  // CSS `ease` at the halfway point, as browsers compute it.
  close(ease(0.5), 0.8024033877399112, 1e-5)
  const easeInOut = cubicBezier({ x1: 0.42, x2: 0.58, y1: 0, y2: 1 })
  close(easeInOut(0.5), 0.5, 1e-6)
  close(easeInOut(0.2) + easeInOut(0.8), 1, 1e-6, 'a symmetric curve mirrors around the middle')
  const linear = cubicBezier({ x1: 0, x2: 1, y1: 0, y2: 1 })
  for (const x of [0.1, 0.33, 0.9]) close(linear(x), x, 1e-6)
  for (const curve of [
    [0.25, 0.1, 0.25, 1],
    [0.42, 0, 1, 1],
    [0, 0, 0.58, 1],
    [0.68, -0.55, 0.265, 1.55],
  ] as const) {
    const [x1, y1, x2, y2] = curve
    const solve = cubicBezier({ x1, x2, y1, y2 })
    for (const x of [0.05, 0.3, 0.5, 0.75, 0.97])
      close(solve(x), bruteForceBezier(x1, y1, x2, y2, x), 2e-4, `${curve} at ${x}`)
  }
  assert.equal(ease(0), 0)
  assert.equal(ease(1), 1)
  close(
    easeProgress(0.5, 'linear', { x1: 0.42, x2: 0.58, y1: 0, y2: 1 }),
    0.5,
    1e-6,
    'a custom curve wins over the name'
  )
  close(easeProgress(0.5, 'ease-in'), 0.25, 1e-9, 'named easings keep their own curves')
})

test('keyframes interpolate per property, and several tracks animate one layer', () => {
  const text = { id: 'text-1', kind: 'text' } as const
  let motion = emptyMotion()
  motion = setKeyframe(motion, {
    easing: 'linear',
    property: 'x',
    target: text,
    time: 0,
    value: 0,
  }).motion
  motion = setKeyframe(motion, {
    easing: 'linear',
    property: 'x',
    target: text,
    time: 1000,
    value: 0.5,
  }).motion
  motion = setKeyframe(motion, { property: 'opacity', target: text, time: 500, value: 0 }).motion
  const fadeIn = setKeyframe(motion, { property: 'opacity', target: text, time: 1500, value: 1 })
  motion = updateKeyframe(fadeIn.motion, fadeIn.trackId, fadeIn.keyframeId, {
    bezier: { x1: 0.42, x2: 0.58, y1: 0, y2: 1 },
  })
  assert.equal(motion.layerTracks.length, 2, 'one track per property')
  for (const track of motion.layerTracks)
    assert.doesNotThrow(() => keyframeTrackSchema.parse(track))

  const at = (time: number) => layerMotionAt(motion.layerTracks, text, time)
  close(at(250).x, 0.125)
  assert.equal(at(250).opacity, 0, 'the first keyframe holds before it')
  close(at(1000).x, 0.5)
  close(at(1000).opacity, 0.5, 1e-6, 'the arriving keyframe’s curve shapes the change')
  assert.equal(at(5000).x, 0.5, 'the last keyframe holds after it')
  assert.equal(at(5000).opacity, 1)
  assert.equal(at(1000).scale, 1, 'properties without a track keep the identity')
  assert.equal(
    layerMotionAt(motion.layerTracks, { id: 'other', kind: 'text' }, 1000),
    IDENTITY_MOTION
  )
  assert.equal(layerMotionAt(motion.layerTracks, { kind: 'image' }, 1000), IDENTITY_MOTION)
})

test('keyframes are added, moved, duplicated, eased, and removed in time order', () => {
  const spotlight = { id: 'spot', kind: 'element' } as const
  let motion = emptyMotion()
  const first = setKeyframe(motion, { property: 'dim', target: spotlight, time: 1000, value: 0.2 })
  motion = setKeyframe(first.motion, {
    property: 'dim',
    target: spotlight,
    time: 0,
    value: 0.9,
  }).motion
  motion = setKeyframe(motion, {
    property: 'dim',
    target: spotlight,
    time: 1000.4,
    value: 5,
  }).motion
  const track = motion.layerTracks[0]!
  assert.deepEqual(
    track.keyframes.map((keyframe) => [keyframe.time, keyframe.value]),
    [
      [0, 0.9],
      [1000, 1],
    ],
    'a keyframe at the same time is updated, and values stay in range'
  )
  const startId = track.keyframes[0]!.id
  motion = updateKeyframe(motion, track.id, startId, { time: 1500 })
  assert.equal(motion.layerTracks[0]!.keyframes[1]!.id, startId, 'moving re-sorts the track')
  motion = updateKeyframe(motion, track.id, first.keyframeId, { time: -50 })
  assert.equal(motion.layerTracks[0]!.keyframes[0]!.time, 0, 'times never go before the start')
  const copy = duplicateKeyframe(motion, track.id, first.keyframeId, 2000)
  assert.equal(copy.motion.layerTracks[0]!.keyframes.length, 3)
  motion = updateKeyframe(copy.motion, track.id, copy.keyframeId!, {
    bezier: { x1: 0, x2: 1, y1: 0, y2: 1 },
  })
  motion = updateKeyframe(motion, track.id, copy.keyframeId!, { bezier: null, easing: 'ease-out' })
  const updated = motion.layerTracks[0]!.keyframes.find(
    (keyframe) => keyframe.id === copy.keyframeId
  )!
  assert.equal('bezier' in updated, false, 'clearing a custom curve removes it')
  assert.equal(updated.easing, 'ease-out')
  for (const keyframe of [...motion.layerTracks[0]!.keyframes])
    motion = removeKeyframe(motion, track.id, keyframe.id)
  assert.equal(motion.layerTracks.length, 0, 'a track without keyframes goes')
})

test('animated spotlights and callouts take their evaluated parameters', () => {
  const spotlight = createElement('spotlight', { aspect: 1, id: 'spot', x: 0.5, y: 0.5 })
  const shown = elementWithMotion(spotlight, {
    ...IDENTITY_MOTION,
    dim: 0.2,
    feather: 0.4,
    scale: 2,
    x: 0.1,
  })
  assert.equal(shown.type, 'spotlight')
  if (shown.type !== 'spotlight') return
  close(shown.x, 0.6)
  close(shown.width, spotlight.width * 2)
  assert.equal(shown.props.dim, 0.2)
  assert.equal(shown.props.feather, 0.4)
  const callout = createElement('callout', { aspect: 1, id: 'call' })
  const zoomed = elementWithMotion(callout, { ...IDENTITY_MOTION, zoom: 4 })
  assert.equal(zoomed.type === 'callout' && zoomed.props.zoom, 4)
})

test('text reveals show whole characters or fading words at given times', () => {
  const reveal: TextReveal = {
    duration: 1000,
    easing: 'linear',
    id: 'r',
    mode: 'typewriter',
    start: 1000,
    targetId: 't',
  }
  const units = revealUnits('Hello', 'typewriter')
  assert.equal(revealedUnits(reveal, units.length, 0), 0, 'hidden before it starts')
  assert.equal(revealedUnits(reveal, units.length, 1000), 0)
  assert.equal(Math.floor(revealedUnits(reveal, units.length, 1500)), 2, 'half way shows “He”')
  assert.equal(revealedUnits(reveal, units.length, 2000), 5)
  assert.equal(revealedUnits(reveal, units.length, 9000), 5, 'complete after it ends')
  assert.deepEqual(
    revealUnits('Hi 👋🏽!', 'typewriter'),
    ['H', 'i', ' ', '👋🏽', '!'],
    'an emoji is one character'
  )
  assert.deepEqual(revealUnits('Ship it  today', 'word'), ['Ship ', 'it  ', 'today'])
  const words = { ...reveal, mode: 'word' as const }
  close(revealedUnits(words, 3, 1500), 1.5, 1e-9, 'the second word is half faded in')
  const eased = { ...reveal, easing: 'ease-in' as const }
  close(revealedUnits(eased, 4, 1500), 1, 1e-9, 'easing shapes the pace')
  // Every frame of a video export lands on the same state for the same time.
  assert.equal(revealedUnits(reveal, 5, 1234.5), revealedUnits(reveal, 5, 1234.5))
})

test('scroll-through eases between pauses and holds at each one', () => {
  const scroll: ScrollMotion = {
    direction: 'vertical',
    duration: 3000,
    easing: 'linear',
    from: 0,
    id: 's',
    pauses: [{ at: 0.5, hold: 1000 }],
    start: 500,
    target: { kind: 'image' },
    to: 1,
    viewport: 1.6,
  }
  assert.equal(scrollProgressAt(scroll, 0), 0, 'holds at the start before it begins')
  close(scrollProgressAt(scroll, 1000), 0.25)
  assert.equal(scrollProgressAt(scroll, 1600), 0.5, 'holds at the pause')
  assert.equal(scrollProgressAt(scroll, 2499), 0.5)
  close(scrollProgressAt(scroll, 3000), 0.75)
  assert.equal(scrollProgressAt(scroll, 3500), 1)
  const back = {
    ...scroll,
    from: 1,
    pauses: [
      { at: 0.25, hold: 500 },
      { at: 0.9, hold: 9 },
    ],
    to: 0,
  }
  close(
    scrollProgressAt(back, 500 + 2500 * 0.75 + 250),
    0.25,
    1e-9,
    'a reverse scroll pauses on its way up'
  )
  const eased = { ...scroll, easing: 'ease-in-out' as const, pauses: [] }
  close(scrollProgressAt(eased, 2000), 0.5, 1e-9)
  assert.ok(scrollProgressAt(eased, 1000) < 1 / 6, 'easing starts slowly')
  assert.equal(
    scrollObjectPosition(0.33333, 'vertical', 300),
    '50% 33.3333%',
    'the offset snaps to a whole pixel'
  )
  assert.equal(scrollObjectPosition(0.25, 'horizontal'), '25% 50%')
  assert.deepEqual(coverOverflow({ height: 4000, width: 1000 }, { height: 500, width: 800 }), {
    x: 0,
    y: 2700,
  })
  const trimmed = setScroll(emptyMotion(), {
    ...scroll,
    pauses: [
      { at: 0.2, hold: 2000 },
      { at: 0.6, hold: 1500 },
    ],
  })
  assert.deepEqual(
    trimmed.scrolls[0]!.pauses,
    [{ at: 0.6, hold: 1500 }],
    'holds never use up the whole scroll'
  )
})

test('captions show from their start until their end', () => {
  let motion = emptyMotion()
  motion = addCaption(motion, { end: 2000, id: 'b', start: 1000, text: 'Second' })
  motion = addCaption(motion, { end: 1000, id: 'a', start: 0, text: 'First' })
  assert.deepEqual(
    motion.captions.items.map((item) => item.id),
    ['a', 'b'],
    'kept in time order'
  )
  assert.deepEqual(
    captionsAt(motion.captions, 999).map((item) => item.text),
    ['First']
  )
  assert.deepEqual(
    captionsAt(motion.captions, 1000).map((item) => item.text),
    ['Second']
  )
  assert.deepEqual(captionsAt(motion.captions, 2000), [])
})

test('the audio mix places, trims, cuts, and gains each clip', () => {
  const clip = (changes: Partial<AudioClip>): AudioClip => ({
    gain: 1,
    id: 'clip',
    muted: false,
    name: 'tone.wav',
    sourceDuration: 10_000,
    src: 'blob:http://localhost/tone',
    start: 0,
    trimEnd: 10_000,
    trimStart: 0,
    ...changes,
  })
  const plan = planAudioMix(
    [
      clip({ gain: 0.5, id: 'a', start: 500, trimEnd: 3000, trimStart: 1000 }),
      clip({ id: 'muted', muted: true }),
      clip({ id: 'silent', gain: 0 }),
      clip({ id: 'late', start: 2500, trimEnd: 5000 }),
      clip({ id: 'after', start: 4000 }),
    ],
    4000
  )
  assert.deepEqual(
    plan.map(({ clipId, duration, gain, offset, when }) => ({
      clipId,
      duration,
      gain,
      offset,
      when,
    })),
    [
      { clipId: 'a', duration: 2, gain: 0.5, offset: 1, when: 0.5 },
      { clipId: 'late', duration: 1.5, gain: 1, offset: 0, when: 2.5 },
    ],
    'muted, silent, and out-of-range clips are left out; the timeline end cuts a clip'
  )
  assert.deepEqual(
    scheduleFrom(plan, 1).map(({ clipId, delay, duration, offset }) => ({
      clipId,
      delay,
      duration,
      offset,
    })),
    [
      { clipId: 'a', delay: 0, duration: 1.5, offset: 1.5 },
      { clipId: 'late', delay: 1.5, duration: 1.5, offset: 0 },
    ],
    'playback from the middle starts the current clip part way in'
  )
  assert.deepEqual(scheduleFrom(plan, 4), [])
})

test('audio files are recognised by type or extension', () => {
  assert.equal(normalizeAudioType('audio/x-wav', 'a.wav'), 'audio/wav')
  assert.equal(normalizeAudioType('audio/mp3', 'a.mp3'), 'audio/mpeg')
  assert.equal(normalizeAudioType('', 'voice.M4A'), 'audio/mp4')
  assert.equal(normalizeAudioType('image/png', 'a.png'), null)
  assert.equal(normalizeAudioType('', 'notes.txt'), null)
})

test('track values hold at the ends of a single keyframe', () => {
  const keyframes = [{ easing: 'linear' as const, id: 'k', time: 500, value: 0.3 }]
  assert.equal(trackValueAt(keyframes, 0), 0.3)
  assert.equal(trackValueAt(keyframes, 900), 0.3)
})

test('motion edits are undoable steps that grow the timeline to fit', () => {
  useImageStore.getState().clearImage()
  useImageStore.temporal.getState().clear()
  const before = useImageStore.getState().timeline.duration
  useImageStore
    .getState()
    .updateMotion((motion) =>
      addCaption(motion, { end: before + 2000, id: 'c', start: 500, text: 'Hi' })
    )
  assert.equal(useImageStore.getState().motion.captions.items.length, 1)
  assert.equal(useImageStore.getState().timeline.duration, before + 2000, 'the timeline holds it')
  useImageStore.temporal.getState().undo()
  assert.equal(useImageStore.getState().motion.captions.items.length, 0)
  assert.equal(useImageStore.getState().timeline.duration, before)
})

test('non-destructive keyframe moves preserve neighbors and enforce minimum spacing', () => {
  const target = { kind: 'image' as const }
  let motion = emptyMotion()
  const a = setKeyframe(motion, { property: 'x', target, time: 1000, value: 0 })
  motion = a.motion
  const b = setKeyframe(motion, { property: 'x', target, time: 2000, value: 1 })
  motion = b.motion

  // Dragging A directly onto B separates by MIN_KEYFRAME_GAP_MS without deleting B.
  const onto = moveKeyframeNonDestructive(motion, a.trackId, a.keyframeId, 2000, 5000)
  assert.equal(onto.motion.layerTracks[0]!.keyframes.length, 2)
  assert.ok(Math.abs(onto.time - 2000) >= MIN_KEYFRAME_GAP_MS)

  // Dragging A past B reorders cleanly with original values intact.
  const past = moveKeyframeNonDestructive(onto.motion, a.trackId, a.keyframeId, 2600, 5000)
  const times = past.motion.layerTracks[0]!.keyframes.map((k) => [k.id, k.time, k.value])
  assert.deepEqual(times, [
    [b.keyframeId, 2000, 1],
    [a.keyframeId, 2600, 0],
  ])
})

test('multi-keyframe translate, proportional retime, and batch delete preserve rhythm and bounds', () => {
  const target = { kind: 'image' as const }
  let motion = emptyMotion()
  const k1 = setKeyframe(motion, { property: 'x', target, time: 1000, value: 0 })
  motion = k1.motion
  const k2 = setKeyframe(motion, { property: 'x', target, time: 1500, value: 50 })
  motion = k2.motion
  const k3 = setKeyframe(motion, { property: 'x', target, time: 3000, value: 100 })
  motion = k3.motion
  const y1 = setKeyframe(motion, { property: 'y', target, time: 2000, value: 25 })
  motion = y1.motion

  const refs = [
    { keyframeId: k1.keyframeId, trackId: k1.trackId },
    { keyframeId: k2.keyframeId, trackId: k2.trackId },
    { keyframeId: k3.keyframeId, trackId: k3.trackId },
    { keyframeId: y1.keyframeId, trackId: y1.trackId },
  ]

  // Translate clamps group so no keyframe leaves [0, 4000] while preserving exact gaps.
  const shifted = translateKeyframes(motion, refs, 1500, 4000)
  assert.deepEqual(
    shifted.layerTracks[0]!.keyframes.map((k) => k.time),
    [2000, 2500, 4000]
  )
  assert.deepEqual(
    shifted.layerTracks[1]!.keyframes.map((k) => k.time),
    [3000]
  )

  // Proportional retime doubles span [1000..3000] -> [1000..5000] keeping 25% ratio at k2.
  const stretched = retimeKeyframesProportionally(motion, refs, 1000, 4000, 6000)
  assert.deepEqual(
    stretched.layerTracks[0]!.keyframes.map((k) => k.time),
    [1000, 2000, 5000]
  )
  assert.deepEqual(
    stretched.layerTracks[1]!.keyframes.map((k) => k.time),
    [3000]
  )

  // Extreme compression keeps all 3 keys separated by at least MIN_KEYFRAME_GAP_MS.
  const compressed = retimeKeyframesProportionally(motion, refs, 1000, 1, 6000)
  const ct = compressed.layerTracks[0]!.keyframes.map((k) => k.time)
  assert.equal(ct.length, 3)
  assert.ok(ct[1]! - ct[0]! >= MIN_KEYFRAME_GAP_MS)
  assert.ok(ct[2]! - ct[1]! >= MIN_KEYFRAME_GAP_MS)

  // Batch delete removes only the chosen refs and prunes empty tracks.
  const pruned = removeKeyframes(motion, [
    { keyframeId: k2.keyframeId, trackId: k2.trackId },
    { keyframeId: y1.keyframeId, trackId: y1.trackId },
  ])
  assert.equal(pruned.layerTracks.length, 1)
  assert.deepEqual(
    pruned.layerTracks[0]!.keyframes.map((k) => k.id),
    [k1.keyframeId, k3.keyframeId]
  )
})

test('stepNumericValue applies normal, Shift×10, and Alt×0.1 increments with clamping', () => {
  assert.equal(stepNumericValue(1.2, 1, 0.05, {}, 0, 10), 1.25)
  assert.equal(stepNumericValue(1.2, 1, 0.05, { shiftKey: true }, 0, 10), 1.7)
  assert.equal(stepNumericValue(1.2, 1, 0.1, { altKey: true }, 0, 10), 1.21)
  assert.equal(stepNumericValue(9.8, 1, 0.5, { shiftKey: true }, 0, 10), 10)
  assert.equal(stepNumericValue(0.2, -1, 0.5, { shiftKey: true }, 0, 10), 0)
})

test('multi-keyframe edits avoid unselected collisions, handle right-anchor retime, paste snapshots, and guard NaN', () => {
  const target = { kind: 'image' as const }
  let motion = emptyMotion()
  const k1 = setKeyframe(motion, { property: 'x', target, time: 0, value: 0 })
  motion = k1.motion
  const k2 = setKeyframe(motion, { property: 'x', target, time: 500, value: 0.5 })
  motion = k2.motion
  const k3 = setKeyframe(motion, { property: 'x', target, time: 1000, value: 1 })
  motion = k3.motion

  // Moving [k1, k2] by +500 must not stack k2 onto unselected k3 at 1000ms.
  const partialRefs = [
    { keyframeId: k1.keyframeId, trackId: k1.trackId },
    { keyframeId: k2.keyframeId, trackId: k2.trackId },
  ]
  const shifted = translateKeyframes(motion, partialRefs, 500, 5000)
  const shiftedTimes = shifted.layerTracks[0]!.keyframes.map((k) => k.time)
  assert.equal(shiftedTimes.length, 3)
  assert.ok(shiftedTimes[1]! - shiftedTimes[0]! >= MIN_KEYFRAME_GAP_MS)
  assert.ok(shiftedTimes[2]! - shiftedTimes[1]! >= MIN_KEYFRAME_GAP_MS)

  // Right-anchored proportional retime around 1000ms keeps k3 fixed and scales left keys.
  const allRefs = [...partialRefs, { keyframeId: k3.keyframeId, trackId: k3.trackId }]
  const rightAnchored = retimeKeyframesProportionally(motion, allRefs, 1000, 500, 5000)
  assert.deepEqual(
    rightAnchored.layerTracks[0]!.keyframes.map((k) => k.time),
    [500, 750, 1000]
  )

  // Non-finite inputs are ignored cleanly without corrupting keyframe times.
  assert.equal(translateKeyframes(motion, partialRefs, Number.NaN, 5000), motion)
  assert.equal(retimeKeyframesProportionally(motion, allRefs, 0, Number.NaN, 5000), motion)
  assert.equal(
    moveKeyframeNonDestructive(motion, k1.trackId, k1.keyframeId, Number.NaN, 5000).motion,
    motion
  )

  // Non-10ms-aligned boundary slot (limit = 10, other = 0, desired = 5) resolves to 10.
  let tight = emptyMotion()
  const t1 = setKeyframe(tight, { property: 'x', target, time: 0, value: 0 })
  tight = t1.motion
  const t2 = setKeyframe(tight, { property: 'x', target, time: 10, value: 1 })
  tight = t2.motion
  const movedTight = moveKeyframeNonDestructive(tight, t2.trackId, t2.keyframeId, 5, 10)
  assert.equal(movedTight.time, 10)
  assert.equal(movedTight.motion, tight)

  // Pasting a snapshot works non-destructively even after the original keyframe is removed.
  const withoutK2 = removeKeyframe(motion, k2.trackId, k2.keyframeId)
  const pasted = pasteKeyframeAt(
    withoutK2,
    { easing: 'ease-out', trackId: k1.trackId, value: 0.75 },
    1000,
    5000
  )
  assert.ok(pasted.keyframeId)
  assert.equal(pasted.motion.layerTracks[0]!.keyframes.length, 3)

  // useMotionUI toggle adds and removes refs cleanly.
  useMotionUI.getState().selectKeyframe({ keyframeId: k1.keyframeId, trackId: k1.trackId })
  useMotionUI.getState().toggleKeyframeSelection({ keyframeId: k2.keyframeId, trackId: k2.trackId })
  assert.equal(useMotionUI.getState().selectedKeyframes.length, 2)
  useMotionUI.getState().toggleKeyframeSelection({ keyframeId: k1.keyframeId, trackId: k1.trackId })
  assert.deepEqual(useMotionUI.getState().selectedKeyframes, [
    { keyframeId: k2.keyframeId, trackId: k2.trackId },
  ])
  useMotionUI.getState().selectKeyframe(null)
})

test('unified motion presets populate standard state.motion tracks with finite keyframes', async () => {
  const { applyMotionPreset, MOTION_PRESETS } = await import('../lib/animation/motion-presets')
  const { hasMotionContent } = await import('../lib/animation/motion-schema')

  assert.equal(new Set(MOTION_PRESETS.map((preset) => preset.id)).size, MOTION_PRESETS.length)
  const target = { kind: 'image' } as const

  for (const preset of MOTION_PRESETS) {
    const startMs = 250
    const next = applyMotionPreset(emptyMotion(), target, preset.id, startMs)
    assert.equal(hasMotionContent(next), true, preset.id)
    assert.ok(next.layerTracks.length >= 1, preset.id)
    for (const track of next.layerTracks) {
      assert.deepEqual(track.target, target)
      assert.ok(track.keyframes.length >= 2)
      assert.equal(track.keyframes[0]!.time, startMs)
      assert.ok(track.keyframes.at(-1)!.time <= startMs + preset.durationMs)
    }
    for (const time of [0, startMs, startMs + preset.durationMs / 2, startMs + preset.durationMs]) {
      const evaluated = layerMotionAt(next.layerTracks, target, time)
      assert.ok(Object.values(evaluated).every(Number.isFinite), preset.id)
    }
  }
})
