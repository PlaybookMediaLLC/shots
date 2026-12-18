import assert from 'node:assert/strict'
import test from 'node:test'
import { linkedDraftId } from '@/lib/write/linked-quotes'

test('only same-origin links to one workspace draft are eligible for a private quote', () => {
  const origin = 'https://shots.example'
  const draft = 'cm00111110000000002'
  for (const path of [
    `/publish/${draft}`,
    `/fr/publish/${draft}?set=a`,
    `/en-US/publish/${draft}/`,
  ]) {
    assert.equal(linkedDraftId(origin + path, origin), draft)
  }
  for (const value of [
    `${origin}.example/publish/${draft}`,
    `https://me@shots.example/publish/${draft}`,
    `${origin}/publish/${draft}/edit`,
    `${origin}/publish/${draft} as a thread`,
    `${origin}/publish/${draft}\n${origin}/publish/${draft}`,
    `${origin}/publish/batches`,
    `/publish/${draft}`,
    'https://x.com/account/status/123',
    'some text',
  ])
    assert.equal(linkedDraftId(value, origin), null)
})
