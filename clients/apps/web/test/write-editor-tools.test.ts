import assert from 'node:assert/strict'
import test from 'node:test'
import { splitThread } from '@/lib/write/split-thread'
import {
  calculateMetric,
  cleanSpacing,
  firstCaption,
  editorTools,
  localTags,
  moveBoundary,
  openingRange,
  rateFields,
  replaceCaption,
  replaceRange,
  styledText,
  textRange,
  validateChoices,
} from '@/lib/write/editor-tools'
import { postBreak } from '@/lib/write/versions'
import { serializeDraft } from '@/lib/content-drafts/serialize'
const tool = (id: string) => editorTools.find((t) => t.id === id)!
const p = (text: string) => ({ type: 'p', children: [{ text }] })
test('all 23 tools have distinct commands, including six platform-specific rates', () => {
  assert.equal(editorTools.length, 23)
  assert.equal(new Set(editorTools.map((t) => t.id)).size, 23)
  const rates = editorTools.filter((t) => t.kind === 'rate')
  assert.equal(rates.length, 6)
  for (const t of rates) {
    const [fields, bases] = rateFields[t.platform]
    for (const base of bases) {
      const input = Object.fromEntries(fields.map((k) => [k, '20']))
      assert.equal(calculateMetric(t, { ...input, [base]: '100' }, base)?.total, fields.length * 20)
      assert.equal(calculateMetric(t, { ...input, [base]: '0' }, base), null)
      assert.equal(calculateMetric(t, { ...input, [fields[0]]: '-1', [base]: '100' }, base), null)
    }
  }
  assert.equal(
    calculateMetric(
      tool('linkedin-rate'),
      {
        Reactions: '182',
        Comments: '24',
        Reposts: '14',
        Clicks: '30',
        Follows: '0',
        Impressions: '6250',
      },
      'Impressions'
    )?.total,
    4
  )
  assert.deepEqual(
    calculateMetric(tool('value'), { Impressions: '84000', CPM: '12', Posts: '6' }, ''),
    { total: 1008, perPost: 168 }
  )
  assert.equal(
    calculateMetric(tool('value'), { Impressions: '84000', CPM: '12', Posts: '0' }, ''),
    null
  )
})
test('try without mutation, retain media, settings, marks and the remaining thread', () => {
  const body = [
    postBreak({ id: 'abc' }),
    p('Hello world\nSecond line'),
    { type: 'img', assetId: 'f', children: [{ text: '' }] },
    postBreak(),
    p('Another'),
  ]
  const original = structuredClone(body)
  const range = openingRange(body)!
  assert.equal(range.original, 'Hello world')
  const next = replaceRange(body, range, 'Another opening')
  assert.deepEqual(next[1], p('Another opening\nSecond line'))
  assert.deepEqual(next.slice(2), original.slice(2))
  assert.deepEqual(body, original)
  assert.throws(() => replaceRange(next, range, 'stale'))
  assert.deepEqual(replaceCaption(body, 'Caption').slice(2), original.slice(2))
  const rich = [
    {
      type: 'p',
      children: [
        { text: 'one', bold: true },
        { text: 'two', italic: true },
      ],
    },
  ]
  assert.deepEqual(replaceRange(rich, textRange(rich, [0, 1], 0, 3), 'three')[0], {
    type: 'p',
    children: [
      { text: 'one', bold: true },
      { text: 'three', italic: true },
    ],
  })
  assert.throws(() => replaceCaption(rich, 'unsafe'))
})
test('thread adjustments move sentences without losing words or mutating the source', () => {
  const source = [postBreak(), p('One. Two. '), postBreak(), p('Three. Four.')]
  const next = moveBoundary(source, 0, -1)!
  assert.deepEqual(
    serializeDraft(next, 'x').posts.map((t) => t.caption),
    ['One.', 'Two. Three. Four.']
  )
  assert.deepEqual(
    serializeDraft(moveBoundary(next, 0, 1)!, 'x').posts.map((t) => t.caption),
    ['One. Two.', 'Three. Four.']
  )
  assert.deepEqual(source[1], p('One. Two. '))
  assert.equal(moveBoundary(next, 0, -1), null)
})
test('formatting preserves emoji and restores plain letters, spacing is stable, tags avoid duplicates', () => {
  for (const s of [
    'Bold',
    'Italic',
    'Bold italic',
    'Underline',
    'Strike',
    'Checklist',
    'Numbers',
    'Bullets',
    'Arrow',
  ] as const) {
    const sample = 'Hello hZ 👩🏽‍💻\nLaunch'
    assert.equal(styledText(styledText(sample, s), 'Plain'), sample)
  }
  const clean = cleanSpacing('One  \n\nTwo  ')
  assert.equal(clean, 'One\n\u2800\nTwo')
  assert.equal(cleanSpacing(clean), clean)
  assert.deepEqual(localTags('Launch #design launch https://example.com', ['Design', 'Release']), [
    'Release',
    'Launch',
  ])
})
test('generation rejects malformed responses, duplicate choices and unsupported names', () => {
  const lines = Array.from({ length: 10 }, (_, i) => 'Opening ' + i)
  assert.deepEqual(
    validateChoices(tool('hook'), 'linkedin', 3000, { reply: '', proposedDraft: lines }),
    lines
  )
  assert.throws(() =>
    validateChoices(tool('hook'), 'linkedin', 3000, {
      reply: '',
      proposedDraft: [...lines, 'Opening 1'],
    })
  )
  assert.throws(() =>
    validateChoices(tool('hook'), 'linkedin', 3000, {
      reply: '',
      proposedDraft: lines.map(() => 'Same'),
    })
  )
  assert.throws(() =>
    validateChoices(tool('tiktok-username'), 'tiktok', 2000, {
      reply: '',
      proposedDraft: [...lines, ...lines.map((x) => x + '!')],
    })
  )
  assert.throws(() =>
    validateChoices(tool('x-bio'), 'x', 280, {
      reply: '',
      proposedDraft: Array.from({ length: 8 }, (_, i) => 'a'.repeat(160) + i),
    })
  )
})
test('skip unsafe link selections, other posts, and blank spacing', () => {
  const rich = [
    { type: 'p', children: [{ type: 'a', children: [{ text: 'Link' }] }, { text: ' after' }] },
  ]
  assert.equal(openingRange(rich), null)
  assert.throws(() => textRange(rich, [0, 0, 0], 0, 4))
  assert.equal(openingRange([postBreak(), p(''), postBreak(), p('Second')]), null)
  assert.equal(cleanSpacing('  \n '), '')
})

test('moving a split must never concatenate words across paragraphs', () => {
  const parts = splitThread(
    [postBreak(), p('Launch notes are here.'), p('Please read the details.')],
    'x',
    25
  )
  assert.equal(serializeDraft(parts, 'x').posts.length, 2)
  for (const direction of [-1, 1] as const) assert.equal(moveBoundary(parts, 0, direction), null)
})
test('draft titles must satisfy the YouTube options contract', () => {
  for (const bad of ['<30 seconds', '😀'.repeat(51)])
    assert.throws(() =>
      validateChoices(tool('title'), 'youtube', 5000, {
        proposedDraft: Array.from({ length: 8 }, (_, i) => String(i) + bad),
        reply: 'ok',
      })
    )
})
test('spacing a single caption preserves later posts on non-threaded platforms', () => {
  const body = [postBreak(), p('One'), postBreak(), p('Two')]
  const first = firstCaption(body, 'instagram')
  assert.equal(first, 'One')
  assert.deepEqual(replaceCaption(body, cleanSpacing(first)), body)
})
