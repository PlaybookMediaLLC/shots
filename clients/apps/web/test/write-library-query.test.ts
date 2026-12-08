import assert from 'node:assert/strict'
import test from 'node:test'
import {
  datePreset,
  defaultSortForTab,
  draftHref,
  filterQueue,
  libraryQuery,
  libraryRange,
} from '@/lib/write/library'
import {
  contentDraftSortSchema,
  contentDraftViewCountsSchema,
  contentDraftViewSchema,
} from '@/lib/write/wire'

test('FILTER-01: a search typed while a filter removal is in flight does not restore the filter', () => {
  let location = '?set=brand&kind=article'
  const query = libraryQuery(() => location)
  assert.deepEqual(query.change({ kind: undefined }), { navigate: true, search: 'set=brand' })
  // The address bar still shows the removed filter until the router commits.
  assert.deepEqual(query.change({ q: 'QA keyboard' }), {
    navigate: true,
    search: 'set=brand&q=QA+keyboard',
  })
  query.settle()
  location = '?set=brand&q=QA+keyboard'
  // Settled, a search alone filters the loaded drafts without a navigation.
  assert.deepEqual(query.change({ q: 'QA' }), { navigate: false, search: 'set=brand&q=QA' })
  // Back/forward commits another URL; the next change starts from it.
  query.settle()
  location = '?set=brand&kind=thread'
  assert.deepEqual(query.change({ q: undefined, tag: undefined, kind: undefined }), {
    navigate: true,
    search: 'set=brand',
  })
})

test('a lifecycle tab alone switches without a navigation', () => {
  const query = libraryQuery(() => '?set=brand')
  assert.deepEqual(query.change({ tab: 'queue' }), {
    navigate: false,
    search: 'set=brand&tab=queue',
  })
  assert.deepEqual(query.change({ tab: 'scheduled' }), {
    navigate: false,
    search: 'set=brand&tab=scheduled',
  })
  assert.deepEqual(query.change({ tab: 'in_review' }), {
    navigate: false,
    search: 'set=brand&tab=in_review',
  })
  assert.deepEqual(query.change({ kind: 'thread' }), {
    navigate: true,
    search: 'set=brand&kind=thread',
  })
})

test('dismissing the onboarding banner strips onboarding without a server navigation', () => {
  const query = libraryQuery(() => '?set=brand&onboarding=audience')
  assert.deepEqual(query.change({ onboarding: undefined }), {
    navigate: false,
    search: 'set=brand',
  })
})

test('draft view, sort, counts schemas, defaultSortForTab, and draftHref support scheduled and in_review tabs', () => {
  assert.equal(contentDraftViewSchema.parse('scheduled'), 'scheduled')
  assert.equal(contentDraftViewSchema.parse('in_review'), 'in_review')
  assert.equal(contentDraftSortSchema.parse('scheduled_asc'), 'scheduled_asc')
  assert.equal(contentDraftViewSchema.safeParse('bogus').success, false)
  assert.equal(contentDraftSortSchema.safeParse('scheduled_desc').success, false)
  assert.equal(
    contentDraftViewCountsSchema.safeParse({
      all: -1,
      archived: 0,
      drafts: 0,
      failed: 0,
      inReview: 0,
      posted: 0,
      scheduled: 0,
    }).success,
    false
  )
  assert.deepEqual(
    contentDraftViewCountsSchema.parse({
      all: 10,
      archived: 2,
      drafts: 4,
      failed: 1,
      inReview: 1,
      posted: 3,
      scheduled: 2,
    }),
    { all: 10, archived: 2, drafts: 4, failed: 1, inReview: 1, posted: 3, scheduled: 2 }
  )
  assert.equal(defaultSortForTab('scheduled'), 'scheduled_asc')
  assert.equal(defaultSortForTab('drafts'), 'updated_desc')
  assert.equal(defaultSortForTab('all'), 'updated_desc')
  assert.equal(defaultSortForTab('in_review'), 'updated_desc')
  assert.equal(defaultSortForTab('posted'), 'updated_desc')
  assert.equal(
    draftHref('d1', 'set1', undefined, 'scheduled'),
    '/publish/d1?set=set1&tab=scheduled'
  )
  assert.equal(
    draftHref('d1', 'set1', undefined, 'in_review'),
    '/publish/d1?set=set1&tab=in_review'
  )
  assert.equal(draftHref('d1', 'set1', undefined, 'drafts'), '/publish/d1?set=set1')
})

test('filter days become instants in the brand zone, and the last day is whole', () => {
  assert.deepEqual(libraryRange({ from: '2026-11-04', to: '2026-11-04' }, 'America/New_York'), {
    from: '2026-11-04T05:00:00.000Z',
    to: '2026-11-05T05:00:00.000Z',
  })
  // Clocks change on 1 November in New York: that day has 25 hours.
  assert.deepEqual(libraryRange({ from: '2026-11-01', to: '2026-11-01' }, 'America/New_York'), {
    from: '2026-11-01T04:00:00.000Z',
    to: '2026-11-02T05:00:00.000Z',
  })
  assert.deepEqual(libraryRange({ to: '2026-11-04' }, 'UTC'), { to: '2026-11-05T00:00:00.000Z' })
  assert.deepEqual(libraryRange({}, 'UTC'), {})
})

test('date presets cover whole periods and honor the week start', () => {
  const wednesday = '2026-11-04'
  assert.deepEqual(datePreset('today', wednesday, 1), { from: wednesday, to: wednesday })
  assert.deepEqual(datePreset('week', wednesday, 1), { from: '2026-11-02', to: '2026-11-08' })
  assert.deepEqual(datePreset('week', wednesday, 0), { from: '2026-11-01', to: '2026-11-07' })
  assert.deepEqual(datePreset('month', '2028-02-10', 1), { from: '2028-02-01', to: '2028-02-29' })
})

test('the queue filter keeps rows for the account inside [from, to)', () => {
  const rows = [
    { accountIds: ['x'], at: '2026-11-04T05:00:00.000Z', id: 'first' },
    { accountIds: ['li'], at: '2026-11-04T06:00:00.000Z', id: 'other account' },
    { accountIds: ['x', 'li'], at: '2026-11-05T05:00:00.000Z', id: 'at the exclusive end' },
  ]
  const ids = (found: typeof rows) => found.map((row) => row.id)
  assert.equal(filterQueue(rows, undefined, {}).length, 3)
  assert.deepEqual(ids(filterQueue(rows, 'x', {})), ['first', 'at the exclusive end'])
  assert.deepEqual(
    ids(
      filterQueue(rows, 'x', { from: '2026-11-04T05:00:00.000Z', to: '2026-11-05T05:00:00.000Z' })
    ),
    ['first']
  )
})
