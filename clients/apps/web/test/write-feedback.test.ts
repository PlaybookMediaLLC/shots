import assert from 'node:assert/strict'
import test from 'node:test'
import { feedbackForDraft, reviewedChanges, selectedFeedback } from '@/lib/write/review-feedback'

const body = [
  { type: 'post_break', id: 'a', children: [{ text: '' }] },
  { type: 'p', children: [{ text: 'First' }] },
  { type: 'post_break', id: 'b', children: [{ text: '' }] },
  { type: 'p', children: [{ text: 'Next' }] },
]
const thread = {
  id: 'c1',
  userId: 'u',
  platform: 'x',
  scope: 'text',
  postId: 'b',
  documentContent: 'Next',
  createdAt: new Date(),
  isResolved: false,
  comments: [
    {
      id: 'r',
      userId: 'u',
      createdAt: new Date(),
      contentRich: [{ children: [{ text: 'Make this concrete' }] }],
    },
  ],
}
test('feedback keeps author and post identity, omits closed, stale and other platform threads', () => {
  const selection = feedbackForDraft(
    [
      thread,
      { ...thread, id: 'c2', isResolved: true },
      { ...thread, id: 'c3', platform: 'threads' },
      { ...thread, id: 'c4', postId: 'missing' },
      { ...thread, id: 'c5', documentContent: 'stale' },
    ],
    body,
    'x',
    { u: { id: 'u', name: 'Morgan' } }
  )
  assert.deepEqual(
    selection.map((item) => item.id),
    ['c1']
  )
  assert.match(selection[0].text, /Morgan.*Make this concrete/)
  assert.equal(selection[0].post, 1)
})
test('only selected feedback with an actual change to its own post resolves', () => {
  const feedback = [
    { id: 'wrong', text: 'one', post: 0 },
    { id: 'right', text: 'two', post: 1 },
    { id: 'question', text: 'three', post: 1 },
  ]
  assert.deepEqual(
    reviewedChanges(['First', 'Next'], ['First', 'Second'], feedback, [0, 1, 1, 77]),
    ['right']
  )
  assert.deepEqual(reviewedChanges(['First', 'Next'], ['First'], feedback, [1]), [])
  assert.deepEqual(reviewedChanges(['First', 'Next'], ['First', 'Next'], feedback, [1]), [])
})

test('feedback keeps a reviewer mention and matches the displayed mention in a post', () => {
  const mention = { type: 'mention', value: 'Morgan', children: [{ text: '' }] }
  const [feedback] = feedbackForDraft(
    [
      {
        ...thread,
        documentContent: '@Morgan',
        comments: [
          { ...thread.comments[0], contentRich: [{ children: [{ text: 'Ask ' }, mention] }] },
        ],
      },
    ],
    [...body.slice(0, 3), { type: 'p', children: [mention] }],
    'x',
    {}
  )
  assert.equal(feedback?.post, 1)
  assert.match(feedback.text, /Ask @Morgan/)
})

test('selected threads keep their review indices and require the same open comments', () => {
  const open = Array.from({ length: 24 }, (_, i) => ({
    id: String(i),
    text: 'Request ' + i,
    post: i % 2,
  }))
  const choices = open.map((item, i) => ({ ...item, selected: i === 23 || i === 4 }))
  const selected = selectedFeedback(open, choices)
  assert.ok(selected)
  assert.deepEqual(selected, [open[4], open[23]])
  assert.deepEqual(reviewedChanges(['A', 'B'], ['A', 'C'], selected, [1]), ['23'])
  assert.equal(selectedFeedback(open.slice(0, -1), choices), null)
  assert.equal(
    selectedFeedback([...open.slice(0, -1), { ...open[23], text: 'New reply' }], choices),
    null
  )
  assert.equal(selectedFeedback([...open.slice(0, -1), { ...open[23], post: 0 }], choices), null)
  assert.deepEqual(selectedFeedback(open, null), open)
  assert.deepEqual(selectedFeedback(open, []), [])
})
