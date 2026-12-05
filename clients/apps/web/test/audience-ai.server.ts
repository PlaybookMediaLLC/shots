import assert from 'node:assert/strict'
import test from 'node:test'
import { extractReadableText } from '@/lib/write/audience-ai'

test('extractReadableText extracts title, strips script/style/noscript, and decodes entities', () => {
  const html = `<!doctype html>
    <html>
      <head>
        <title>  Postgres   Partitioning &amp; Indexing  </title>
        <style>.hero { color: red; }</style>
        <script type="module">alert("secret_js_token")</script>
      </head>
      <body>
        <noscript>Enable JavaScript</noscript>
        <article><h1>Results</h1><p>Dropped latency from 400ms &rarr; 42ms &amp; saved 30% RAM.</p></article>
      </body>
    </html>`
  const result = extractReadableText(html)
  assert.equal(result.title, 'Postgres Partitioning &amp; Indexing')
  assert.ok(result.text.includes('Results'))
  assert.ok(result.text.includes('Dropped latency from 400ms'))
  assert.ok(!result.text.includes('secret_js_token'))
  assert.ok(!result.text.includes('color: red'))
  assert.ok(!result.text.includes('Enable JavaScript'))
})

test('extractReadableText runs in linear time on large malformed HTML without ReDoS', () => {
  const adversarial = `${'<script '.repeat(64_000)}<p>safe tail</p>`
  const started = performance.now()
  const result = extractReadableText(adversarial)
  const elapsedMs = performance.now() - started
  assert.ok(elapsedMs < 500, `expected < 500ms, took ${elapsedMs.toFixed(1)}ms`)
  assert.equal(result.text, '')
})
