import assert from 'node:assert/strict'
import test from 'node:test'
import { withDates } from '../lib/backend/sdk'

test('withDates converts valid ISO timestamps and throws on malformed *At timestamps', () => {
  const ok = withDates({ createdAt: '2026-12-08T12:00:00.000Z', name: 'ok' })
  assert.ok(ok.createdAt instanceof Date)
  assert.equal(ok.createdAt.toISOString(), '2026-12-08T12:00:00.000Z')

  assert.throws(
    () => withDates({ createdAt: 'not-a-valid-date' }),
    /Invalid backend timestamp for field "createdAt"/
  )
})
