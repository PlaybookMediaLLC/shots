import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { after, before, test } from 'node:test'
import { act, createElement, StrictMode, useLayoutEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import {
  DraftRequestError,
  draftsApi,
  type DraftSave,
  type DraftWire,
} from '@/lib/content-drafts/client'
import { useDraftDocument } from '@/components/write/composer/useDraftDocument'

const { JSDOM } = createRequire(import.meta.url)('jsdom')
const dom = new JSDOM('<!doctype html><html><body></body></html>', { url: 'http://localhost' })
const globals = Object.getOwnPropertyDescriptors(globalThis)
before(() => {
  Object.defineProperties(globalThis, {
    window: { configurable: true, value: dom.window },
    document: { configurable: true, value: dom.window.document },
    navigator: { configurable: true, value: dom.window.navigator },
    IS_REACT_ACT_ENVIRONMENT: { configurable: true, value: true },
  })
})
after(() => {
  dom.window.close()
  for (const name of ['window', 'document', 'navigator', 'IS_REACT_ACT_ENVIRONMENT']) {
    if (globals[name]) Object.defineProperty(globalThis, name, globals[name])
    else Reflect.deleteProperty(globalThis, name)
  }
})

const draft = {
  id: 'draft',
  version: 1,
  collabGeneration: 1,
  title: 'Original',
  plainText: '',
  body: [],
  article: null,
  target: null,
  primaryPlatform: 'x',
  platformVersions: { schemaVersion: 1, versions: [] },
  channelConnectionIds: [],
  channelText: {},
  discussions: {},
} as unknown as DraftWire
const paragraph = (text: string) => [{ type: 'p', children: [{ text }] }]

async function mount(collaborating = false) {
  let state!: ReturnType<typeof useDraftDocument>
  const container = document.createElement('div')
  document.body.append(container)
  const root: Root = createRoot(container)
  function Harness() {
    const current = useDraftDocument({
      canEdit: true,
      collaborating,
      draft,
      onSaved: () => undefined,
    })
    useLayoutEffect(() => {
      state = current
    })
    return null
  }
  await act(async () => root.render(createElement(StrictMode, null, createElement(Harness))))
  return {
    get state() {
      return state
    },
    unmount: async () => {
      await act(async () => root.unmount())
      container.remove()
    },
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((done) => {
    resolve = done
  })
  return { promise, resolve }
}

test('unmount saves the current text even before the debounce runs', async (t) => {
  const save = t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) => ({
    ...draft,
    ...input,
    version: 2,
  }))
  const editor = await mount()
  await act(async () => editor.state.update({ value: paragraph('Text before navigation') }))
  assert.equal(save.mock.callCount(), 0)
  assert.equal(editor.state.saveState, 'unsaved')
  await editor.unmount()
  assert.equal(save.mock.callCount(), 1)
  assert.equal(save.mock.calls[0].arguments[1].plainText, 'Text before navigation')
})

test('flush sees synchronous updates and serializes concurrent saves until the latest edit is persisted', async (t) => {
  const first = deferred<DraftWire>()
  const second = deferred<DraftWire>()
  const save = t.mock.method(draftsApi, 'save', (_id: string, input: DraftSave) =>
    input.baseVersion === 1 ? first.promise : second.promise
  )
  const editor = await mount()
  let flush!: Promise<void>
  await act(async () => {
    editor.state.update({ value: paragraph('First') })
    flush = editor.state.flush()
  })
  assert.equal(save.mock.callCount(), 1)
  assert.equal(save.mock.calls[0].arguments[1].plainText, 'First')
  let otherFlush!: Promise<void>
  let complete = false
  await act(async () => {
    editor.state.update({ value: paragraph('Latest'), title: 'Renamed' })
    otherFlush = editor.state.flush().then(() => {
      complete = true
    })
  })
  assert.equal(save.mock.callCount(), 1)
  await act(async () =>
    first.resolve({ ...draft, ...save.mock.calls[0].arguments[1], version: 2 } as DraftWire)
  )
  assert.equal(save.mock.callCount(), 2)
  assert.equal(save.mock.calls[1].arguments[1].baseVersion, 2)
  assert.equal(save.mock.calls[1].arguments[1].plainText, 'Latest')
  assert.equal(save.mock.calls[1].arguments[1].title, 'Renamed')
  assert.equal(complete, false)
  assert.notEqual(editor.state.saveState, 'saved')
  await act(async () => {
    second.resolve({ ...draft, ...save.mock.calls[1].arguments[1], version: 3 } as DraftWire)
    await Promise.all([flush, otherFlush])
  })
  assert.equal(editor.state.saveState, 'saved')
  await editor.unmount()
  assert.equal(save.mock.callCount(), 2)
})

test('a failed flush blocks follow-up actions and retries the same document', async (t) => {
  const save = t.mock.method(
    draftsApi,
    'save',
    async (_id: string, _input: DraftSave): Promise<DraftWire> => {
      throw new DraftRequestError('Unavailable', 503)
    }
  )
  const editor = await mount()
  await act(async () => {
    editor.state.update({ value: paragraph('Keep this text') })
    await assert.rejects(editor.state.flush(), /could not be saved/)
  })
  assert.equal(editor.state.saveState, 'error')
  save.mock.mockImplementation(
    async (_id: string, input: DraftSave) => ({ ...draft, ...input, version: 2 }) as DraftWire
  )
  await act(async () => editor.state.flush())
  assert.equal(save.mock.calls[1].arguments[1].plainText, 'Keep this text')
  assert.equal(editor.state.saveState, 'saved')
  await editor.unmount()
})

test('a failed conflict reload keeps the unsaved document available for retry', async (t) => {
  const save = t.mock.method(
    draftsApi,
    'save',
    async (_id: string, _input: DraftSave): Promise<DraftWire> => {
      throw new DraftRequestError('Conflict', 409)
    }
  )
  t.mock.method(draftsApi, 'get', async () => {
    throw new Error('Offline')
  })
  const editor = await mount()
  await act(async () => {
    editor.state.update({ value: paragraph('Keep edits after conflict') })
    await assert.rejects(editor.state.flush(), /could not be saved/)
  })
  assert.equal(editor.state.saveState, 'error')
  save.mock.mockImplementation(
    async (_id: string, input: DraftSave) => ({ ...draft, ...input, version: 2 }) as DraftWire
  )
  await act(async () => editor.state.flush())
  assert.equal(save.mock.calls[1].arguments[1].plainText, 'Keep edits after conflict')
  await editor.unmount()
})

test('a transient server failure retries automatically with the latest title', async (t) => {
  let attempts = 0
  const save = t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) => {
    if (++attempts === 1) throw new DraftRequestError('Unavailable', 503)
    return { ...draft, ...input, version: 2 }
  })
  const editor = await mount()
  await act(async () => {
    editor.state.update({ title: 'Every letter survives' })
    await assert.rejects(editor.state.flush())
  })
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 1100))
  })
  assert.equal(save.mock.callCount(), 2)
  assert.equal(save.mock.calls[1].arguments[1].title, 'Every letter survives')
  assert.equal(editor.state.saveState, 'saved')
  await editor.unmount()
})

test('repeated failures back off three times, then leave a manual retry available', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const save = t.mock.method(draftsApi, 'save', async (): Promise<DraftWire> => {
    throw new DraftRequestError('Unavailable', 503)
  })
  const editor = await mount()
  await act(async () => {
    editor.state.update({ title: 'Keep retrying safely' })
    await assert.rejects(editor.state.flush())
  })
  for (const [index, delay] of [1000, 2000, 4000].entries()) {
    await act(async () => t.mock.timers.tick(delay))
    assert.equal(save.mock.callCount(), index + 2)
  }
  await act(async () => t.mock.timers.tick(8000))
  assert.equal(save.mock.callCount(), 4)
  assert.equal(editor.state.saveState, 'error')
  save.mock.mockImplementation(
    async (_id: string, input: DraftSave) => ({ ...draft, ...input, version: 2 }) as DraftWire
  )
  await act(async () => editor.state.flush())
  assert.equal(editor.state.saveState, 'saved')
  await editor.unmount()
})

test('failed edits survive unmount and reopening the draft', async (t) => {
  const save = t.mock.method(draftsApi, 'save', async (): Promise<DraftWire> => {
    throw new DraftRequestError('Unavailable', 503)
  })
  const editor = await mount()
  await act(async () =>
    editor.state.update({ title: 'Recover me', value: paragraph('Kept locally') })
  )
  await editor.unmount()
  const reopened = await mount()
  assert.equal(reopened.state.document.title, 'Recover me')
  assert.deepEqual(reopened.state.document.value, paragraph('Kept locally'))
  save.mock.mockImplementation(
    async (_id: string, input: DraftSave) => ({ ...draft, ...input, version: 2 }) as DraftWire
  )
  await act(async () => reopened.state.flush())
  await reopened.unmount()
})

test('fast title updates remain local while an earlier save response arrives', async (t) => {
  const pending = deferred<DraftWire>()
  let attempts = 0
  t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) =>
    ++attempts === 1 ? pending.promise : { ...draft, ...input, version: 3 }
  )
  const editor = await mount()
  let saving!: Promise<void>
  await act(async () => {
    editor.state.update({ title: 'A' })
    saving = editor.state.flush()
  })
  const title = '0123456789'.repeat(20)
  for (let end = 1; end <= title.length; end++) {
    await act(async () => editor.state.update({ title: title.slice(0, end) }))
  }
  await act(async () => {
    pending.resolve({ ...draft, title: 'A', version: 2 })
    await saving
  })
  assert.equal(editor.state.document.title, title)
  assert.equal(editor.state.saveState, 'saved')
  await editor.unmount()
})

test('a save conflict shows the newer version and keeps the local edit to restore on top of it', async (t) => {
  const theirs = { ...draft, version: 5, title: 'Theirs', body: paragraph('Their text') }
  const save = t.mock.method(
    draftsApi,
    'save',
    async (_id: string, _input: DraftSave): Promise<DraftWire> => {
      throw new DraftRequestError('This draft was saved elsewhere.', 409)
    }
  )
  t.mock.method(draftsApi, 'get', async () => theirs)
  const editor = await mount()
  await act(async () => {
    editor.state.update({ value: paragraph('My text') })
    await assert.rejects(editor.state.flush(), /Restore or discard/)
  })
  assert.deepEqual(editor.state.document.value, paragraph('Their text'))
  assert.deepEqual(editor.state.conflict?.value, paragraph('My text'))
  assert.equal(editor.state.saveState, 'conflict')

  save.mock.mockImplementation(
    async (_id: string, input: DraftSave) => ({ ...theirs, ...input, version: 6 }) as DraftWire
  )
  await act(async () => editor.state.restoreConflict())
  assert.equal(editor.state.conflict, null)
  assert.deepEqual(editor.state.document.value, paragraph('My text'))
  await act(async () => editor.state.flush())
  assert.equal(save.mock.calls[1].arguments[1].baseVersion, 5)
  assert.equal(save.mock.calls[1].arguments[1].plainText, 'My text')
  assert.equal(editor.state.saveState, 'saved')
  await editor.unmount()
})

test('a conflicting edit survives reopening the draft until it is discarded', async (t) => {
  t.mock.method(draftsApi, 'save', async (): Promise<DraftWire> => {
    throw new DraftRequestError('This draft was saved elsewhere.', 409)
  })
  t.mock.method(draftsApi, 'get', async () => ({ ...draft, version: 3 }))
  const editor = await mount()
  await act(async () => {
    editor.state.update({ value: paragraph('Do not lose me') })
    await assert.rejects(editor.state.flush())
  })
  await editor.unmount()
  const reopened = await mount()
  assert.deepEqual(reopened.state.conflict?.value, paragraph('Do not lose me'))
  assert.equal(reopened.state.saveState, 'conflict')
  await assert.rejects(reopened.state.flush(), /Restore or discard/)
  const leaving = new dom.window.Event('beforeunload', { cancelable: true })
  window.dispatchEvent(leaving)
  assert.equal(leaving.defaultPrevented, true)
  await act(async () => reopened.state.discardConflict())
  assert.equal(reopened.state.conflict, null)
  await act(async () => reopened.state.flush())
  const resolved = new dom.window.Event('beforeunload', { cancelable: true })
  window.dispatchEvent(resolved)
  assert.equal(resolved.defaultPrevented, false)
  await reopened.unmount()
  const again = await mount()
  assert.equal(again.state.conflict, null)
  await again.unmount()
})

test('an unresolved conflict blocks repeated flushes without overwriting either version', async (t) => {
  const save = t.mock.method(draftsApi, 'save', async (): Promise<DraftWire> => {
    throw new DraftRequestError('Conflict', 409)
  })
  t.mock.method(draftsApi, 'get', async () => ({ ...draft, version: 2, title: 'Remote title' }))
  const editor = await mount()
  await act(async () => {
    editor.state.update({ title: 'My title' })
    await assert.rejects(editor.state.flush(), /Restore or discard/)
  })
  assert.equal(editor.state.saveState, 'conflict')
  for (let attempt = 0; attempt < 2; attempt++) {
    await assert.rejects(editor.state.flush(), /Restore or discard/)
  }
  assert.equal(save.mock.callCount(), 1)
  assert.equal(editor.state.document.title, 'Remote title')
  assert.equal(editor.state.conflict?.title, 'My title')
  const leaving = new dom.window.Event('beforeunload', { cancelable: true })
  window.dispatchEvent(leaving)
  assert.equal(leaving.defaultPrevented, true)
  await act(async () => editor.state.discardConflict())
  await editor.unmount()
})

test('discarding a conflict resumes autosave of edits made while it was open', async (t) => {
  let attempts = 0
  const save = t.mock.method(
    draftsApi,
    'save',
    async (_id: string, input: DraftSave): Promise<DraftWire> => {
      if (++attempts === 1) throw new DraftRequestError('Conflict', 409)
      return { ...draft, title: input.title ?? draft.title, version: 3 }
    }
  )
  t.mock.method(draftsApi, 'get', async () => ({ ...draft, version: 2, title: 'Remote title' }))
  const editor = await mount()
  t.after(() => editor.unmount())
  await act(async () => {
    editor.state.update({ title: 'Old conflicting edit' })
    await assert.rejects(editor.state.flush(), /Restore or discard/)
  })
  await act(async () => {
    editor.state.update({ title: 'Merged final title' })
    await new Promise((resolve) => setTimeout(resolve, 950))
  })
  assert.equal(save.mock.callCount(), 1)
  await act(async () => {
    editor.state.discardConflict()
    await new Promise((resolve) => setTimeout(resolve, 950))
  })
  assert.equal(editor.state.conflict, null)
  assert.equal(editor.state.saveState, 'saved')
  assert.equal(editor.state.server.title, 'Merged final title')
  assert.equal(save.mock.calls[1].arguments[1].baseVersion, 2)
})

test('a sharing response adopts its clean document before a title-only save', async (t) => {
  const fresh = {
    ...draft,
    version: 4,
    body: paragraph('Teammate body'),
    channelConnectionIds: ['account-b'],
  }
  const save = t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) => ({
    ...fresh,
    ...input,
    version: 5,
  }))
  const editor = await mount()
  await act(async () => editor.state.setServer(fresh))
  assert.deepEqual(editor.state.document.value, fresh.body)
  await act(async () => {
    editor.state.update({ title: 'My title' })
    await editor.state.flush()
  })
  const sent = save.mock.calls[0].arguments[1]
  assert.equal(sent.baseVersion, 4)
  assert.deepEqual(sent.body, fresh.body)
  assert.deepEqual(sent.channelConnectionIds, ['account-b'])
  await act(async () => editor.state.setServer(draft))
  assert.equal(editor.state.versionRef.current, 5)
  assert.equal(editor.state.server.version, 5)
  await editor.unmount()
})

test('a newer metadata response cannot authorize a dirty local body', async (t) => {
  const fresh = { ...draft, version: 4, body: paragraph('Remote body') }
  const save = t.mock.method(
    draftsApi,
    'save',
    async (_id: string, _input: DraftSave): Promise<DraftWire> => {
      throw new DraftRequestError('Conflict', 409)
    }
  )
  t.mock.method(draftsApi, 'get', async () => fresh)
  const editor = await mount()
  await act(async () => {
    editor.state.update({ value: paragraph('Local body') })
    editor.state.setServer(fresh)
    await assert.rejects(editor.state.flush())
  })
  assert.equal(save.mock.calls[0].arguments[1].baseVersion, 1)
  assert.deepEqual(editor.state.document.value, fresh.body)
  assert.deepEqual(editor.state.conflict?.value, paragraph('Local body'))
  await act(async () => editor.state.discardConflict())
  await editor.unmount()
})

test('metadata received during a save cannot advance the next write past unseen remote work', async (t) => {
  const pending = deferred<DraftWire>()
  const fresh = { ...draft, version: 4, body: paragraph('Teammate body') }
  const save = t.mock.method(
    draftsApi,
    'save',
    async (_id: string, input: DraftSave): Promise<DraftWire> => {
      if (input.baseVersion === 1) return pending.promise
      throw new DraftRequestError('Conflict', 409)
    }
  )
  t.mock.method(draftsApi, 'get', async () => fresh)
  const editor = await mount()
  let saving!: Promise<void>
  await act(async () => {
    editor.state.update({ title: 'First' })
    saving = editor.state.flush()
  })
  await act(async () => {
    editor.state.setServer(fresh)
    editor.state.update({ title: 'Second' })
    pending.resolve({ ...draft, title: 'First', version: 2 })
    await assert.rejects(saving)
  })
  assert.equal(save.mock.calls[1].arguments[1].baseVersion, 2)
  assert.deepEqual(editor.state.document.value, fresh.body)
  assert.equal(editor.state.conflict?.title, 'Second')
  await act(async () => editor.state.discardConflict())
  await editor.unmount()
})

test('live autosave rebases independent remote title, destinations, article and manual versions', async (t) => {
  const remote = {
    ...draft,
    version: 2,
    title: 'Teammate title',
    channelConnectionIds: ['account-b'],
    platformVersions: {
      schemaVersion: 1,
      versions: [{ channel: 'linkedin', mode: 'manual', body: paragraph('Manual remote') }],
    },
  } as DraftWire
  let attempts = 0
  const save = t.mock.method(
    draftsApi,
    'save',
    async (_id: string, input: DraftSave): Promise<DraftWire> => {
      if (++attempts === 1) throw new DraftRequestError('Conflict', 409)
      return { ...remote, ...input, version: 3 } as DraftWire
    }
  )
  t.mock.method(draftsApi, 'get', async () => remote)
  const editor = await mount(true)
  await act(async () => {
    editor.state.update({ value: paragraph('Shared live body') })
    await editor.state.flush()
  })
  const sent = save.mock.calls[1].arguments[1]
  assert.equal(sent.baseVersion, 2)
  assert.equal(sent.title, 'Teammate title')
  assert.deepEqual(sent.channelConnectionIds, ['account-b'])
  assert.equal(sent.plainText, 'Shared live body')
  assert.deepEqual(sent.platformVersions, remote.platformVersions)
  assert.equal(editor.state.document.title, 'Teammate title')
  await editor.unmount()
})

test('live autosave preserves a local title while adopting remote destinations', async (t) => {
  let attempts = 0
  const remote = { ...draft, version: 2, channelConnectionIds: ['account-b'] }
  const save = t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) => {
    if (++attempts === 1) throw new DraftRequestError('Conflict', 409)
    return { ...remote, ...input, version: 3 }
  })
  t.mock.method(draftsApi, 'get', async () => remote)
  const editor = await mount(true)
  await act(async () => {
    editor.state.update({ title: 'Local title' })
    await editor.state.flush()
  })
  assert.equal(save.mock.calls[1].arguments[1].title, 'Local title')
  assert.deepEqual(save.mock.calls[1].arguments[1].channelConnectionIds, ['account-b'])
  await editor.unmount()
})

test('live autosave refuses overlapping titles and keeps both versions for a choice', async (t) => {
  const save = t.mock.method(draftsApi, 'save', async (): Promise<DraftWire> => {
    throw new DraftRequestError('Conflict', 409)
  })
  t.mock.method(draftsApi, 'get', async () => ({ ...draft, version: 2, title: 'Remote title' }))
  const editor = await mount(true)
  await act(async () => {
    editor.state.update({ title: 'Local title' })
    await assert.rejects(editor.state.flush())
  })
  assert.equal(save.mock.callCount(), 1)
  assert.equal(editor.state.document.title, 'Remote title')
  assert.equal(editor.state.conflict?.title, 'Local title')
  await act(async () => editor.state.discardConflict())
  await editor.unmount()
})

test('typing during a delayed conflict reload is preserved in the conflict copy', async (t) => {
  const pending = deferred<DraftWire>()
  t.mock.method(draftsApi, 'save', async (): Promise<DraftWire> => {
    throw new DraftRequestError('Conflict', 409)
  })
  t.mock.method(draftsApi, 'get', () => pending.promise)
  const editor = await mount()
  let saving!: Promise<void>
  await act(async () => {
    editor.state.update({ title: 'Before reload' })
    saving = editor.state.flush()
  })
  await act(async () => {
    editor.state.update({ title: 'Typed while loading' })
    pending.resolve({ ...draft, version: 2, title: 'Remote title' })
    await assert.rejects(saving)
  })
  assert.equal(editor.state.document.title, 'Remote title')
  assert.equal(editor.state.conflict?.title, 'Typed while loading')
  await act(async () => editor.state.discardConflict())
  await editor.unmount()
})

test('offline edits show as unsaved and every one saves when the network returns', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let online = false
  Object.defineProperty(navigator, 'onLine', { configurable: true, get: () => online })
  t.after(() => Reflect.deleteProperty(navigator, 'onLine'))
  const save = t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) => {
    if (!online) throw new TypeError('Failed to fetch')
    return { ...draft, ...input, version: 2 }
  })
  // Let the autosave timer fire and its request settle.
  const autosave = () =>
    act(async () => {
      t.mock.timers.tick(800)
      await new Promise((resolve) => setImmediate(resolve))
    })
  const leaving = () => {
    const event = new dom.window.Event('beforeunload', { cancelable: true })
    window.dispatchEvent(event)
    return event.defaultPrevented
  }
  const editor = await mount()
  await act(async () => editor.state.update({ title: 'Written offline' }))
  await autosave()
  assert.equal(save.mock.callCount(), 1)
  assert.equal(editor.state.saveState, 'offline')
  await act(async () => editor.state.update({ value: paragraph('A second offline edit') }))
  assert.equal(editor.state.saveState, 'unsaved')
  await autosave()
  assert.equal(editor.state.saveState, 'offline')
  assert.equal(leaving(), true, 'leaving with unsaved edits asks first')
  // Nothing retries until the network returns.
  await act(async () => t.mock.timers.tick(60_000))
  assert.equal(save.mock.callCount(), 2)
  online = true
  await act(async () => {
    window.dispatchEvent(new dom.window.Event('online'))
    await new Promise((resolve) => setImmediate(resolve))
  })
  assert.equal(save.mock.callCount(), 3)
  const saved = save.mock.calls[2].arguments[1]
  assert.equal(saved.title, 'Written offline')
  assert.deepEqual(saved.body, paragraph('A second offline edit'))
  assert.equal(saved.plainText, 'A second offline edit')
  assert.equal(editor.state.saveState, 'saved')
  assert.equal(leaving(), false)
  await editor.unmount()
})

test('discussions sync from server on save without clobbering concurrent local comment edits', async (t) => {
  const firstSave = deferred<DraftWire>()
  const secondSave = deferred<DraftWire>()
  const save = t.mock.method(draftsApi, 'save', (_id: string, input: DraftSave) =>
    input.baseVersion === 1 ? firstSave.promise : secondSave.promise
  )
  const thread1 = {
    id: 't1',
    comments: [
      { id: 'c1', contentRich: [], createdAt: new Date('2026-10-20T00:00:00Z'), userId: 'u1' },
    ],
    createdAt: new Date('2026-10-20T00:00:00Z'),
    isResolved: false,
    userId: 'u1',
  }
  const thread2 = {
    id: 't2',
    comments: [
      { id: 'c2', contentRich: [], createdAt: new Date('2026-10-20T00:01:00Z'), userId: 'u1' },
    ],
    createdAt: new Date('2026-10-20T00:01:00Z'),
    isResolved: false,
    userId: 'u1',
  }
  const editor = await mount()
  let flushing!: Promise<void>
  await act(async () => {
    editor.state.onDiscussionsChange({ threads: [thread1], users: { u1: { id: 'u1', name: 'A' } } })
    flushing = editor.state.flush()
  })
  // While first save is in flight, a second local comment arrives.
  await act(async () => {
    editor.state.onDiscussionsChange({
      threads: [thread1, thread2],
      users: { u1: { id: 'u1', name: 'A' } },
    })
  })
  await act(async () => {
    firstSave.resolve({
      ...draft,
      version: 2,
      discussions: { threads: [thread1], users: { u1: { id: 'u1', name: 'A' } } },
    })
    await new Promise((resolve) => setImmediate(resolve))
  })
  // First save must NOT clobber the concurrent local thread2 before draining the second save.
  assert.equal(editor.state.discussions.current.threads.length, 2)
  assert.equal(save.mock.callCount(), 2)
  assert.equal(
    (save.mock.calls[1].arguments[1].discussions as { threads: unknown[] }).threads.length,
    2
  )
  await act(async () => {
    secondSave.resolve({
      ...draft,
      version: 3,
      discussions: { threads: [thread1, thread2], users: { u1: { id: 'u1', name: 'A' } } },
    })
    await flushing
  })
  assert.equal(editor.state.discussions.current.threads.length, 2)
  await editor.unmount()
})

test('bumpEditorKey increments editorKey so manual version undo remounts DraftEditor', async () => {
  const editor = await mount()
  const before = editor.state.editorKey
  await act(async () => editor.state.bumpEditorKey())
  assert.equal(editor.state.editorKey, before + 1)
  await editor.unmount()
})

test('a stale acknowledgement cannot mark replacement text saved', async (t) => {
  let stale = true
  t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) => ({
    ...draft,
    ...input,
    version: 2,
    plainText: stale ? 'Original' : input.plainText,
  }))
  const editor = await mount()
  await act(async () => {
    editor.state.update({ value: paragraph('Replacement 🚀') })
    await assert.rejects(editor.state.flush(), /could not be saved/)
  })
  assert.equal(editor.state.saveState, 'error')
  assert.deepEqual(editor.state.document.value, paragraph('Replacement 🚀'))
  stale = false
  await act(async () => editor.state.flush())
  assert.equal(editor.state.saveState, 'saved')
  await editor.unmount()
})

test('a successful response must acknowledge the saved body, revision and audience', async (t) => {
  const altered = [
    { body: paragraph('Earlier text') },
    { version: 1 },
    { channelConnectionIds: ['other'] },
  ]
  t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) => ({
    ...draft,
    ...input,
    version: 2,
    ...altered.shift(),
  }))
  const editor = await mount()
  await act(async () => {
    editor.state.update({ value: paragraph('Edited copy'), channelConnectionIds: ['selected'] })
  })
  for (let attempt = 0; attempt < 3; attempt++) {
    await act(async () => {
      await assert.rejects(editor.state.flush(), /could not be saved/)
    })
    assert.equal(editor.state.saveState, 'error')
    assert.equal(editor.state.versionRef.current, 1)
    assert.deepEqual(editor.state.document.channelConnectionIds, ['selected'])
  }
  await act(async () => editor.state.flush())
  assert.equal(editor.state.saveState, 'saved')
  await editor.unmount()
})

test('live autosave keeps a newer reply when a save races with local resolution', async (t) => {
  const editor = await mount(true)
  const thread = {
    id: 'review-thread',
    createdAt: new Date(),
    userId: 'writer',
    isResolved: false,
    comments: [{ id: 'first', createdAt: new Date(), userId: 'writer', text: 'Tighten this' }],
  }
  const baseline = { ...draft, version: 2, discussions: { threads: [thread], users: {} } }
  const latest = {
    ...baseline,
    version: 3,
    discussions: {
      threads: [
        {
          ...thread,
          comments: [
            ...thread.comments,
            { id: 'newer', createdAt: new Date(), userId: 'peer', text: 'Keep this sentence.' },
          ],
        },
      ],
      users: {},
    },
  }
  const save = t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) => {
    if (input.baseVersion === 2) throw new DraftRequestError('Conflict', 409)
    return { ...latest, ...input, version: 4 }
  })
  t.mock.method(draftsApi, 'get', async () => latest)
  await act(async () => editor.state.setServer(baseline))
  await act(async () => {
    editor.state.onDiscussionsChange({ threads: [{ ...thread, isResolved: true }], users: {} })
    await assert.rejects(editor.state.flush(), /conflicts/)
  })
  assert.equal(save.mock.callCount(), 1)
  assert.equal(editor.state.discussions.current.threads[0].isResolved, false)
  assert.deepEqual(
    editor.state.discussions.current.threads[0].comments.map((c) => c.id),
    ['first', 'newer']
  )
  await act(async () => editor.state.discardConflict())
  await editor.unmount()
})

// Two tabs save from the same revision with independent feedback and platform changes.
for (const change of ['reply', 'version', 'edit'] as const) {
  test(`live autosave reconciles a remote reply with a local ${change}`, async (t) => {
    const createdAt = new Date()
    const first = { id: 'first', createdAt, userId: 'writer', text: 'Which day?' }
    const thread = {
      id: 'question',
      createdAt,
      userId: 'writer',
      isResolved: false,
      comments: [first],
    }
    const baseline = { ...draft, version: 2, discussions: { threads: [thread], users: {} } }
    const remote = {
      ...thread,
      comments: [
        { ...first, text: change === 'edit' ? 'Remote wording' : first.text },
        { ...first, id: 'peer', userId: 'reviewer', text: 'Thursday' },
      ],
    }
    let stored = {
      ...baseline,
      version: 3,
      discussions: { threads: [remote], users: {} },
    } as DraftWire
    t.mock.method(draftsApi, 'save', async (_id: string, input: DraftSave) => {
      if (input.baseVersion !== stored.version) throw new DraftRequestError('Conflict', 409)
      stored = { ...stored, ...input, version: stored.version + 1 } as DraftWire
      return stored
    })
    t.mock.method(draftsApi, 'get', async () => stored)
    const editor = await mount(true)
    try {
      await act(async () => editor.state.setServer(baseline))
      await act(async () => {
        if (change === 'version')
          editor.state.update({
            versions: {
              schemaVersion: 1,
              versions: [
                { channel: 'linkedin', mode: 'manual', body: paragraph('Keep my LinkedIn edit') },
              ],
            },
          })
        else
          editor.state.onDiscussionsChange({
            threads: [
              {
                ...thread,
                comments:
                  change === 'edit'
                    ? [{ ...first, text: 'My unsaved wording' }]
                    : [first, { ...first, id: 'mine', text: 'Friday' }],
              },
            ],
            users: {},
          })
        if (change === 'edit') await assert.rejects(editor.state.flush(), /conflicts/)
        else await editor.state.flush()
      })
      const text = JSON.stringify(stored.discussions)
      assert.match(text, /Thursday/)
      if (change === 'edit') {
        assert.equal(stored.version, 3)
        assert.match(text, /Remote wording/)
        assert.match(JSON.stringify(editor.state.conflict), /My unsaved wording/)
        await act(async () => editor.state.discardConflict())
      } else {
        assert.equal(stored.version, 4)
        assert.equal(editor.state.conflict, null)
        if (change === 'version')
          assert.match(JSON.stringify(stored.platformVersions), /Keep my LinkedIn edit/)
        else
          assert.deepEqual(
            editor.state.discussions.current.threads[0].comments.map((c) => c.id),
            ['first', 'peer', 'mine']
          )
      }
    } finally {
      if (editor.state.conflict) await act(async () => editor.state.discardConflict())
      await editor.unmount()
    }
  })
}
