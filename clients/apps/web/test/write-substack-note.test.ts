import { serializeDraft } from '@/lib/content-drafts/serialize'
import assert from 'node:assert/strict'
import test from 'node:test'
import type { SerializedMedia } from '@/lib/content-drafts/serialize'
import {
  nativeNote,
  noteDraft,
  noteProfiles,
  noteQuote,
  noteSelection,
  profileAtCaret,
} from '@/lib/write/substack-note'

const attachment = (id: number, kind: SerializedMedia['kind'] = 'image'): SerializedMedia => ({
  id: String(id),
  assetId: 'asset' + id,
  alt: 'image ' + id,
  photoTags: [],
  processingStatus: 'ready',
  kind,
})

test('a thread becomes a single note in post order, with all omissions accounted for', () => {
  const images = Array.from({ length: 8 }, (_, index) => attachment(index))
  const video = attachment(10, 'video')
  const note = nativeNote([
    { caption: 'First', media: images.slice(0, 3) },
    { caption: '', media: [video] },
    { caption: 'Last', media: images.slice(3) },
  ])
  assert.equal(note.text, 'First\n\nLast')
  assert.equal(note.media.length, 9)
  assert.deepEqual(note.selected, [3])
  const carried = noteSelection(note.media, note.selected, 900)
  assert.deepEqual(carried.included, [video])
  assert.equal(carried.omitted.length, 8)
  assert.equal(carried.problem, null)
  const six = noteSelection(note.media, [0, 1, 2, 4, 5, 6], null)
  assert.deepEqual(six.included, images.slice(0, 6))
  assert.equal(six.omitted.length, 3)
  assert.match(noteSelection(note.media, [0, 1, 2, 4, 5, 6, 7], null).problem ?? '', /six images/i)
  assert.match(noteSelection(note.media, [3, 1], 30).problem ?? '', /one video/i)
  assert.match(noteSelection(note.media, [3], 900.01).problem ?? '', /15 minutes/)
  assert.match(noteSelection(note.media, [3], NaN).problem ?? '', /duration/)
})

test('the handoff preserves the source selection order and only usable media', () => {
  const images = Array.from({ length: 8 }, (_, i) => attachment(i))
  const note = nativeNote([{ caption: '', media: images }])
  assert.deepEqual(note.selected, [0, 1, 2, 3, 4, 5])
  assert.deepEqual(noteSelection(images, [1, 0], null).included, images.slice(0, 2))
  assert.deepEqual(noteSelection(images, [], null).omitted, images)
  assert.match(
    noteSelection([{ ...images[0]!, processingStatus: 'failed' }], [0], null).problem ?? '',
    /ready/
  )
  assert.match(
    noteSelection([attachment(0, 'video'), attachment(1, 'video')], [0, 1], 5).problem ?? '',
    /one video/i
  )
})

test('native mentions only suggest profiles previously linked in visible content', () => {
  const known = noteProfiles([
    '@unrelated https://substack.com/@Ada https://substack.com/@ada/note/c-12345',
    'https://substack.com.fake/@bob https://other.test/@ada https://substack.com/@creator',
  ])
  assert.deepEqual(known, ['ada', 'creator'])
  assert.deepEqual(profileAtCaret('Ask @ad please', 7, known), {
    start: 4,
    end: 7,
    matches: ['ada'],
  })
  assert.equal(profileAtCaret('person@ad', 9, known), null)
  assert.equal(profileAtCaret('Ask @zz', 7, known), null)
  assert.equal(
    noteQuote('https://substack.com/@ada/note/c-12345?utm_medium=share'),
    'https://substack.com/@ada/note/c-12345'
  )
  for (const value of [
    'https://substack.com.test/@ada/note/c-12',
    'http://substack.com/@ada/note/c-1',
    'https://evil@substack.com/@ada/note/c-1',
    'https://substack.com/@ada',
    'https://substack.com/@ada/note/c-1/other',
  ])
    assert.equal(noteQuote(value), null)
})

test('a planned Note is a single account-free draft with only the selected assets and clean restack URL', () => {
  const images = [attachment(4), attachment(1)]
  const text = 'Our launch\n---\nThe details'
  const note = noteDraft(text, images, 'https://substack.com/@cori/note/c-412?utm_source=shared')
  assert.equal(note.kind, 'substack')
  assert.deepEqual(note.channelConnectionIds, [])
  assert.equal(note.target?.url, 'https://substack.com/@cori/note/c-412')
  assert.deepEqual(note.assetIds, ['asset4', 'asset1'])
  const result = serializeDraft(note.body, 'x')
  assert.equal(result.posts.length, 1)
  assert.deepEqual(
    result.posts[0]?.media.map((item) => item.alt),
    ['image 4', 'image 1']
  )
  assert.deepEqual(result.assetIds, note.assetIds)
  assert.equal(note.plainText, text)
  assert.equal(noteDraft('No restack', [], '').target, undefined)
  assert.throws(() => noteDraft(text, [], 'https://substack.com/redirect?to=https://example.com'))
})
