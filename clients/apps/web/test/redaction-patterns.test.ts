import assert from 'node:assert/strict'
import test from 'node:test'
import {
  classifyToken,
  detectSensitiveText,
  entropy,
  luhn,
  nameConfidence,
  type OcrWord,
} from '../lib/redaction/patterns'

const image = { height: 1000, width: 2000 }

/** OCR words laid out left to right on numbered lines. */
function line(texts: string[], lineIndex: number, confidence = 95): OcrWord[] {
  let x = 10
  return texts.map((text) => {
    const width = text.length * 10
    const word = {
      bbox: { x0: x, x1: x + width, y0: lineIndex * 40, y1: lineIndex * 40 + 20 },
      confidence,
      line: lineIndex,
      text,
    }
    x += width + 10
    return word
  })
}

test('emails and known key formats are found with high confidence', () => {
  assert.equal(classifyToken('jane.doe@example.com')?.kind, 'email')
  assert.equal(
    classifyToken('(ops@acme.io)')?.kind,
    'email',
    'punctuation around a token is ignored'
  )
  for (const key of [
    'AKIAIOSFODNN7EXAMPLE',
    ['ghp', '1234567890abcdefghijABCDEFGHIJ123456'].join('_'),
    ['xoxb', '1234567890', 'abcdefghij'].join('-'),
    ['sk', 'live', '51HabcdefghijklmnopQR'].join('_'),
    ['sk', 'proj', 'abcdefghijklmnopqrstuvwxyz012345'].join('-'),
    ['sk', 'or', 'v1', 'abcdef0123456789abcdef0123456789'].join('-'),
    ['ss', 'live', '1234567890abcdefghij'].join('_'),
    ['AIza', 'SyA1234567890abcdefghijklmnopqrstuv'].join(''),
    ['dop', 'v1', '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef'].join('_'),
    ['re', '1234567890abcdefghij'].join('_'),
    ['npm', '1234567890abcdefghijABCDEFGHIJ'].join('_'),
    ['pypi', 'AgEIcHlwaS5vcmcCJDEyMzQ1Njc4OTA'].join('-'),
    ['hf', '1234567890abcdefghijABCDEFGHIJ'].join('_'),
    ['phc', '1234567890abcdefghijABCDEFGHIJ'].join('_'),
    ['SG', 'abcdefghijklmnopqrstuv', '1234567890abcdefghijABCDEFGHIJ1234567890abc'].join('.'),
    ['pk', 'eyJ1IjoiYWNtZSIsImEiOiJjbGFiYyJ9', 'abcdefghij1234567890'].join('.'),
    ['eyJhbGciOiJIUzI1NiJ9', 'eyJzdWIiOiIxMjM0NTY3ODkwIn0', 'abcdefghij12345'].join('.'),
    ['postgres://', 'admin:supersecret@db.internal:5432/prod'].join(''),
    ['redis://', ':pass123@cache.internal:6379/0'].join(''),
    ['mongodb+srv://', 'user:pass@cluster0.example.net/app'].join(''),
  ]) {
    assert.equal(classifyToken(key)?.kind, 'credential', key)
  }
  assert.equal(classifyToken('password=hunter22')?.kind, 'credential')
  assert.equal(classifyToken('123-45-6789')?.label, 'Social Security number')
  assert.notEqual(classifyToken('000-00-0000')?.label, 'Social Security number')
  assert.equal(classifyToken('192.168.1.42')?.label, 'IP address')
  assert.notEqual(classifyToken('999.168.1.42')?.label, 'IP address')
})

test('multi-word PEM private keys and two-word API key labels are detected across OCR words (AI-28)', () => {
  const words = [
    ...line(['-----BEGIN', 'RSA', 'PRIVATE', 'KEY-----'], 0),
    ...line(['API', 'key:', 'my-custom-opaque-secret'], 1),
    ...line(['Client', 'secret:', 's3cr3tVal'], 2),
  ]
  const findings = detectSensitiveText(words, image)
  assert.equal(findings.length, 3)
  assert.equal(findings[0]!.label, 'Private key')
  assert.equal(findings[1]!.label, 'Secret value')
  assert.equal(findings[2]!.label, 'Secret value')
})

test('withMediaPipeDiagnostics restores console.error cleanly under concurrent calls', async () => {
  const { withMediaPipeDiagnostics } = await import('../lib/redaction/diagnostics')
  const before = console.error
  const seenErrors: unknown[][] = []
  const spy = (...args: unknown[]) => seenErrors.push(args)
  console.error = spy
  try {
    await Promise.all([
      withMediaPipeDiagnostics(async () => {
        await new Promise((r) => setTimeout(r, 10))
        console.error('real error A')
      }),
      withMediaPipeDiagnostics(async () => {
        console.error('real error B')
      }),
    ])
    assert.equal(console.error, spy)
    assert.equal(seenErrors.length, 2)
  } finally {
    console.error = before
  }
})

test('ordinary interface text is not flagged', () => {
  for (const word of [
    'Dashboard',
    'Settings',
    'Welcome',
    'v2.4.1',
    '2026',
    'https://example.com/docs',
    'Projects',
  ]) {
    assert.equal(classifyToken(word), null, word)
  }
  assert.equal(nameConfidence('Sign', 'Out'), 0)
  assert.equal(nameConfidence('Open', 'Settings'), 0)
})

test('cards pass the Luhn check and random tokens have high entropy', () => {
  assert.equal(luhn('4242424242424242'), true)
  assert.equal(luhn('4242424242424241'), false)
  assert.ok(entropy('aB3xQ9pL2mZ7vK4nR8tY1wC6') > 4)
  assert.ok(entropy('aaaaaaaaaaaaaaaaaaaaaaaa') < 1)
})

test('a page of OCR words yields boxed, confidence-ranked findings', () => {
  const words = [
    ...line(['Contact', 'jane.doe@example.com', 'today'], 0),
    ...line(['API', 'key', 'AKIAIOSFODNN7EXAMPLE'], 1),
    ...line(['password:', 'hunter22'], 2),
    ...line(['Card', '4242', '4242', '4242', '4242'], 3),
    ...line(['Signed', 'by', 'Sarah', 'Connor'], 4),
    ...line(['Open', 'Settings'], 5),
  ]
  const findings = detectSensitiveText(words, image)
  const kinds = findings.map((finding) => finding.kind).sort()
  assert.deepEqual(kinds, ['card', 'credential', 'credential', 'email', 'name'])
  const email = findings.find((finding) => finding.kind === 'email')!
  assert.ok(email.box.x > 0 && email.box.x + email.box.width <= 1)
  assert.ok(email.confidence > 0.8)
  const name = findings.find((finding) => finding.kind === 'name')!
  assert.ok(name.confidence < email.confidence, 'names are less certain than emails')
  const card = findings.find((finding) => finding.kind === 'card')!
  assert.ok(card.box.width > 0.05, 'the whole card number is covered')
})

test('low OCR confidence lowers a finding', () => {
  const sure = detectSensitiveText(line(['ops@acme.io'], 0, 95), image)[0]!
  const unsure = detectSensitiveText(line(['ops@acme.io'], 0, 30), image)[0]!
  assert.ok(unsure.confidence < sure.confidence)
})

test('redactions are strong enough to be unreadable and stay inside the image', async () => {
  const { redactionStrength, regionPixels } = await import('../lib/redaction/apply')
  assert.equal(redactionStrength('pixelate', 300, 30), 10, 'small text still gets 10px blocks')
  assert.equal(redactionStrength('pixelate', 600, 90), 30)
  assert.equal(redactionStrength('blur', 600, 90), 45)
  assert.equal(redactionStrength('cover', 600, 90), 0)
  assert.deepEqual(regionPixels({ height: 0.5, width: 0.6, x: 0.7, y: -0.1 }, 1000, 200), {
    height: 80,
    width: 300,
    x: 700,
    y: 0,
  })
})

test('face tiles cover the whole image at every scale and duplicates merge', async () => {
  const { faceTiles, overlap } = await import('../lib/redaction/scan')
  const tiles = faceTiles(1400, 800)
  for (const grid of [800, Math.ceil(1400 / 2 / 0.75)]) {
    const level = tiles.filter((tile) => tile.size === Math.min(800, grid))
    assert.ok(level.length > 0)
    assert.ok(level.some((tile) => tile.x === 0 && tile.y === 0))
    assert.ok(
      level.some((tile) => tile.x + tile.size >= 1400),
      'tiles reach the right edge'
    )
    assert.ok(
      level.some((tile) => tile.y + tile.size >= 800),
      'tiles reach the bottom edge'
    )
  }
  assert.ok(Math.min(...tiles.map((tile) => tile.size)) < 400, 'small tiles find small faces')
  assert.ok(overlap({ height: 1, width: 1, x: 0, y: 0 }, { height: 1, width: 1, x: 0, y: 0 }) === 1)
  assert.equal(overlap({ height: 1, width: 1, x: 0, y: 0 }, { height: 1, width: 1, x: 2, y: 2 }), 0)
})
