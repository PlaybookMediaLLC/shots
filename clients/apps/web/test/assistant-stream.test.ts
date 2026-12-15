import assert from 'node:assert/strict'
import test from 'node:test'
import { streamLines } from '@/lib/api/stream-lines'

test('a failure before the first line rejects, so the route can answer with a status', async () => {
  await assert.rejects(
    streamLines(async () => {
      throw new Error('quota')
    }),
    /quota/
  )
})

test('a failure after the first line ends the stream with an error line and no detail', async (t) => {
  t.mock.method(console, 'error', () => {})
  const response = await streamLines(async (send) => {
    send({ text: 'Hel', type: 'text' })
    throw new Error('provider detail')
  })
  const lines = (await response.text()).trim().split('\n')
  assert.equal(lines.length, 2)
  assert.equal(JSON.parse(lines[1]!).type, 'error')
  assert.ok(!lines[1]!.includes('provider detail'))
})

test('a mid-stream WorkspaceQuotaError surfaces a clear credit message', async (t) => {
  t.mock.method(console, 'error', () => {})
  const quotaError = Object.assign(new Error('credits exhausted'), {
    name: 'WorkspaceQuotaError',
  })
  const response = await streamLines(async (send) => {
    send({ text: 'Working…', type: 'text' })
    throw quotaError
  })
  const lines = (await response.text()).trim().split('\n')
  assert.equal(lines.length, 2)
  const last = JSON.parse(lines[1]!) as { error: string; type: string }
  assert.equal(last.type, 'error')
  assert.match(last.error, /credits/i)
})

test('cancelling the response stream aborts the cancelSignal passed to run', async () => {
  let observedSignal: AbortSignal | undefined
  let aborted = false
  const response = await streamLines(async (send, cancelSignal) => {
    observedSignal = cancelSignal
    cancelSignal.addEventListener('abort', () => {
      aborted = true
    })
    send({ text: 'First chunk', type: 'text' })
    await new Promise<void>((resolve) => {
      cancelSignal.addEventListener('abort', () => resolve(), { once: true })
    })
  })
  const reader = response.body!.getReader()
  await reader.read()
  assert.equal(observedSignal?.aborted, false)
  await reader.cancel('client-left')
  assert.equal(observedSignal?.aborted, true)
  assert.equal(aborted, true)
})

test('mid-stream 429 and 403 failures return clear user-facing errors without leaking raw details', async (t) => {
  t.mock.method(console, 'error', () => {})
  const rateErr = Object.assign(new Error('secret upstream 429 body'), { statusCode: 429 })
  const rateRes = await streamLines(async (send) => {
    send({ text: 'Working…', type: 'text' })
    throw rateErr
  })
  const rateLast = JSON.parse((await rateRes.text()).trim().split('\n')[1]!) as {
    error: string
    type: string
  }
  assert.equal(rateLast.type, 'error')
  assert.match(rateLast.error, /too many ai requests/i)
  assert.ok(!rateLast.error.includes('secret upstream'))

  const authErr = Object.assign(new Error('secret upstream 403 body'), { status: 403 })
  const authRes = await streamLines(async (send) => {
    send({ text: 'Working…', type: 'text' })
    throw authErr
  })
  const authLast = JSON.parse((await authRes.text()).trim().split('\n')[1]!) as {
    error: string
    type: string
  }
  assert.equal(authLast.type, 'error')
  assert.match(authLast.error, /permissions/i)
  assert.ok(!authLast.error.includes('secret upstream'))
})
