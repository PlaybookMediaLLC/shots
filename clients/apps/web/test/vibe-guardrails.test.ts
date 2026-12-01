import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import {
  existsSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  statSync,
  writeFileSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { join, relative, resolve } from 'node:path'
import test from 'node:test'
import ts from 'typescript'
import { scanTextForSecrets, scanUnifiedDiff } from '../../../../dev/secret-scan.mjs'

/**
 * Static safety, speed, and vibe-coding guardrails for the Next.js web app.
 *
 * Runs on every `npm test` and CI `client-unit` job so common regressions are
 * caught in milliseconds before any build or E2E run:
 *
 * 1. Shared platform shell, root layouts, and core platform routes never
 *    statically import heavy editor, 3D, FFmpeg, OCR, or ML packages (including subpaths).
 * 2. Client-exposed NEXT_PUBLIC_* variables never carry secret/token/password segments.
 * 3. List pagination `limit`/`pageSize` Zod schemas declare a `.max()` / `.lte()`
 *    upper bound (AST-checked across multiline chains).
 * 4. Platform app code never uses raw `dangerouslySetInnerHTML` outside
 *    `<script type="application/ld+json">` JSON-LD serializers and explicitly
 *    allowlisted sanitized owners (AST-checked via TypeScript TSX parser).
 * 5. No test file commits `.only(...)`.
 * 6. `dev/secret-scan.mjs` catches all 9 credential patterns across text, unified
 *    diffs (including hunk `++` lines), and CLI invocations under non-default git config.
 */

const ROOT = process.cwd()

const HEAVY_CLIENT_IMPORT_PATTERN =
  /\b(?:from|import)\s+['"]((?:three|@huggingface\/transformers|tesseract\.js|pdfjs-dist|modern-screenshot|highlight\.js|shiki)(?:\/[^'"]+)?|@react-three\/[^'"]+|@ffmpeg\/[^'"]+|@mediapipe\/[^'"]+)['"]/g

const PLATFORM_SHELL_ROOTS = [
  'components/platform-shell',
  'components/platform-ui',
  'lib/platform',
  'app/layout.tsx',
  'app/[locale]/layout.tsx',
  'app/[locale]/home',
  'app/[locale]/publish',
  'app/[locale]/library',
  'app/[locale]/settings',
  'app/[locale]/campaigns',
  'app/[locale]/workflows',
]

const PAGINATION_SCHEMA_ROOTS = [
  'lib/api/contracts',
  'lib/trpc',
  'lib/projects/schema.ts',
  'lib/tenant/schemas.ts',
]

/** Public analytics/client keys whose names end in KEY/TOKEN by vendor convention. */
const ALLOWED_PUBLIC_KEY_VARS = new Set(['NEXT_PUBLIC_POSTHOG_KEY'])

/** Non-JSON-LD owners whose HTML is explicitly sanitized or static recovery code. */
const ALLOWED_RAW_HTML_FILES: Record<string, string> = {
  'app/layout.tsx': 'Static deployment-chunk recovery bootstrap function (no user input).',
  'components/write/composer/preview.tsx':
    'Sanitized social preview HTML built internally by the composer preview formatter.',
}

function walkSourceFiles(target: string): string[] {
  const full = join(ROOT, target)
  if (!existsSync(full)) return []
  const info = statSync(full)
  if (info.isFile()) return /\.(ts|tsx|js|mjs)$/.test(full) ? [full] : []
  const found: string[] = []
  for (const entry of readdirSync(full)) {
    if (entry === 'node_modules' || entry === 'dist' || entry.startsWith('.')) continue
    const childRel = join(target, entry)
    const childFull = join(full, entry)
    if (statSync(childFull).isDirectory()) {
      found.push(...walkSourceFiles(childRel))
    } else if (/\.(ts|tsx|js|mjs)$/.test(entry)) {
      found.push(childFull)
    }
  }
  return found
}

function findHeavyImports(source: string): string[] {
  return [...source.matchAll(HEAVY_CLIENT_IMPORT_PATTERN)].map((m) => m[1]!)
}

function findSecretPublicEnvVars(source: string): string[] {
  const bad: string[] = []
  for (const match of source.matchAll(/\b(NEXT_PUBLIC_[A-Z0-9_]+)\b/g)) {
    const name = match[1]!
    if (ALLOWED_PUBLIC_KEY_VARS.has(name)) continue
    if (
      /(?:^|_)(SECRET|TOKEN|PASSWORD|PRIVATE_KEY|API_KEY|SIGNING_KEY|CREDENTIALS?)(?:_|$)/.test(
        name
      )
    ) {
      bad.push(name)
    }
  }
  return [...new Set(bad)]
}

/**
 * Unwinds a Zod fluent call chain (e.g. `z.coerce.number().int().min(1).max(100)`)
 * into its base call text and all chained method names, handling multiline formatting.
 */
function inspectZodNumberChain(expr: ts.Expression): {
  isZodNumber: boolean
  methods: string[]
} {
  const methods: string[] = []
  let current: ts.Expression = expr
  while (ts.isCallExpression(current)) {
    if (ts.isPropertyAccessExpression(current.expression)) {
      const methodName = current.expression.name.text
      const receiver = current.expression.expression
      // Base `z.number()` or `z.coerce.number()`
      if (
        methodName === 'number' &&
        ((ts.isIdentifier(receiver) && receiver.text === 'z') ||
          (ts.isPropertyAccessExpression(receiver) &&
            ts.isIdentifier(receiver.expression) &&
            receiver.expression.text === 'z' &&
            receiver.name.text === 'coerce'))
      ) {
        return { isZodNumber: true, methods }
      }
      methods.push(methodName)
      current = receiver
      continue
    }
    break
  }
  return { isZodNumber: false, methods }
}

function isOutputOrCapacitySchemaNode(node: ts.Node): boolean {
  let current: ts.Node | undefined = node.parent
  while (current) {
    if (
      ts.isPropertyAssignment(current) &&
      (ts.isIdentifier(current.name) || ts.isStringLiteral(current.name)) &&
      (current.name.text === 'output' || current.name.text === 'responses')
    ) {
      return true
    }
    if (
      ts.isVariableDeclaration(current) &&
      ts.isIdentifier(current.name) &&
      /(?:Capacity|Output|Response|Usage|Quota)Schema$/i.test(current.name.text)
    ) {
      return true
    }
    current = current.parent
  }
  return false
}

function findUnboundedQueryLimits(source: string, filename = 'schema.ts'): string[] {
  const sf = ts.createSourceFile(filename, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS)
  const violations: string[] = []

  const visit = (node: ts.Node) => {
    if (ts.isPropertyAssignment(node)) {
      const propName =
        ts.isIdentifier(node.name) || ts.isStringLiteral(node.name) ? node.name.text : null
      if (
        (propName === 'limit' || propName === 'pageSize') &&
        !isOutputOrCapacitySchemaNode(node)
      ) {
        const { isZodNumber, methods } = inspectZodNumberChain(node.initializer)
        if (isZodNumber && !methods.includes('max') && !methods.includes('lte')) {
          const { line } = sf.getLineAndCharacterOfPosition(node.getStart(sf))
          violations.push(
            `line ${line + 1}: ${node.getText(sf).replace(/\s+/g, ' ').slice(0, 120)}`
          )
        }
      }
    }
    ts.forEachChild(node, visit)
  }
  visit(sf)
  return violations
}

function isAllowedJsonLdCall(expr: ts.Expression): boolean {
  if (!ts.isCallExpression(expr)) return false
  if (ts.isIdentifier(expr.expression) && expr.expression.text === 'serializeJsonLd') {
    return true
  }
  if (
    ts.isPropertyAccessExpression(expr.expression) &&
    ts.isIdentifier(expr.expression.expression) &&
    expr.expression.expression.text === 'JSON' &&
    expr.expression.name.text === 'stringify'
  ) {
    return true
  }
  return false
}

function isJsonLdScriptAttribute(attr: ts.JsxAttribute): boolean {
  const attrs = attr.parent
  if (!attrs || !ts.isJsxAttributes(attrs)) return false
  const elem = attrs.parent
  if (!elem || (!ts.isJsxOpeningElement(elem) && !ts.isJsxSelfClosingElement(elem))) return false
  if (!ts.isIdentifier(elem.tagName) || elem.tagName.text !== 'script') return false
  for (const prop of attrs.properties) {
    if (
      ts.isJsxAttribute(prop) &&
      ts.isIdentifier(prop.name) &&
      prop.name.text === 'type' &&
      prop.initializer
    ) {
      if (ts.isStringLiteral(prop.initializer) && prop.initializer.text === 'application/ld+json') {
        return true
      }
      if (
        ts.isJsxExpression(prop.initializer) &&
        prop.initializer.expression &&
        ts.isStringLiteral(prop.initializer.expression) &&
        prop.initializer.expression.text === 'application/ld+json'
      ) {
        return true
      }
    }
  }
  return false
}

function findUnsafeInnerHTML(file: string, source: string): string[] {
  if (ALLOWED_RAW_HTML_FILES[file]) return []
  if (!source.includes('dangerouslySetInnerHTML')) return []
  const sf = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
  const violations: string[] = []

  const visit = (node: ts.Node) => {
    if (
      ts.isJsxAttribute(node) &&
      ts.isIdentifier(node.name) &&
      node.name.text === 'dangerouslySetInnerHTML'
    ) {
      let safe = false
      if (
        isJsonLdScriptAttribute(node) &&
        node.initializer &&
        ts.isJsxExpression(node.initializer) &&
        node.initializer.expression
      ) {
        const expr = node.initializer.expression
        if (ts.isObjectLiteralExpression(expr) && expr.properties.length === 1) {
          const prop = expr.properties[0]!
          if (
            ts.isPropertyAssignment(prop) &&
            (ts.isIdentifier(prop.name) || ts.isStringLiteral(prop.name)) &&
            prop.name.text === '__html' &&
            isAllowedJsonLdCall(prop.initializer)
          ) {
            safe = true
          }
        }
      }
      if (!safe) {
        const { line } = sf.getLineAndCharacterOfPosition(node.getStart(sf))
        violations.push(`line ${line + 1}: ${node.getText(sf).replace(/\s+/g, ' ').slice(0, 100)}`)
      }
    }
    ts.forEachChild(node, visit)
  }
  visit(sf)
  return violations
}

function findFocusedTests(source: string): string[] {
  return [...source.matchAll(/\b(?:test|it|describe)\.only\s*\(/g)].map((m) => m[0])
}

test('shared platform shell, root layouts, and core platform routes never statically import heavy editor/ML packages', () => {
  for (const root of PLATFORM_SHELL_ROOTS) {
    assert.ok(
      existsSync(join(ROOT, root)),
      `configured platform shell root does not exist: ${root}`
    )
  }
  const files = PLATFORM_SHELL_ROOTS.flatMap((dir) => walkSourceFiles(dir))
  assert.ok(files.length > 30, `platform shell scan found too few files (${files.length})`)
  const offenders = files.flatMap((file) =>
    findHeavyImports(readFileSync(file, 'utf8')).map(
      (pkg) => `${relative(ROOT, file)} statically imports heavy package ${pkg}`
    )
  )
  assert.deepEqual(offenders, [])
})

test('NEXT_PUBLIC_ environment variables never expose secrets or private tokens', () => {
  const files = ['app', 'components', 'lib', 'hooks'].flatMap((dir) => walkSourceFiles(dir))
  assert.ok(files.length > 100, 'NEXT_PUBLIC scan found too few files')
  const offenders = files.flatMap((file) =>
    findSecretPublicEnvVars(readFileSync(file, 'utf8')).map(
      (name) => `${relative(ROOT, file)} exposes ${name}`
    )
  )
  assert.deepEqual(offenders, [])
})

test('API contract, tRPC, and domain pagination limit schemas always declare an upper .max()/.lte() bound', () => {
  for (const root of PAGINATION_SCHEMA_ROOTS) {
    assert.ok(existsSync(join(ROOT, root)), `configured pagination schema root missing: ${root}`)
  }
  const files = PAGINATION_SCHEMA_ROOTS.flatMap((root) => walkSourceFiles(root))
  assert.ok(files.length > 10, 'contract scan found too few files')
  const offenders = files.flatMap((file) => {
    const rel = relative(ROOT, file)
    return findUnboundedQueryLimits(readFileSync(file, 'utf8'), rel).map(
      (hit) => `${rel}: unbounded pagination limit (${hit})`
    )
  })
  assert.deepEqual(offenders, [])
})

test('app code never uses raw dangerouslySetInnerHTML outside JSON-LD or allowlisted owners', () => {
  const files = ['app', 'components'].flatMap((dir) => walkSourceFiles(dir))
  const offenders = files.flatMap((file) => {
    const rel = relative(ROOT, file)
    return findUnsafeInnerHTML(rel, readFileSync(file, 'utf8')).map((hit) => `${rel}: ${hit}`)
  })
  assert.deepEqual(offenders, [])

  for (const file of Object.keys(ALLOWED_RAW_HTML_FILES)) {
    assert.ok(existsSync(join(ROOT, file)), `allowlisted HTML owner ${file} no longer exists`)
  }
})

test('no unit, server, or end-to-end test commits .only()', () => {
  const files = walkSourceFiles('test').filter((file) => !file.endsWith('vibe-guardrails.test.ts'))
  assert.ok(files.length > 50, 'test scan found too few files')
  const offenders = files.flatMap((file) =>
    findFocusedTests(readFileSync(file, 'utf8')).map(
      (hit) => `${relative(ROOT, file)} contains ${hit}`
    )
  )
  assert.deepEqual(offenders, [])
})

test('vibe guardrail AST and regex detectors catch real violations (negative controls)', () => {
  assert.deepEqual(
    findHeavyImports(
      "import * as THREE from 'three'\nimport { OrbitControls } from 'three/addons/controls/OrbitControls'\nimport { FFmpeg } from '@ffmpeg/ffmpeg'\nimport 'pdfjs-dist/webpack'"
    ),
    ['three', 'three/addons/controls/OrbitControls', '@ffmpeg/ffmpeg', 'pdfjs-dist/webpack']
  )
  assert.deepEqual(
    findSecretPublicEnvVars(
      [
        'const a = process.env.NEXT_PUBLIC_STRIPE_SECRET',
        'const b = process.env.NEXT_PUBLIC_STRIPE_SECRET_KEY',
        'const c = process.env.NEXT_PUBLIC_AWS_SECRET_ACCESS_KEY',
        'const d = process.env.NEXT_PUBLIC_POSTHOG_KEY',
      ].join('\n')
    ),
    [
      'NEXT_PUBLIC_STRIPE_SECRET',
      'NEXT_PUBLIC_STRIPE_SECRET_KEY',
      'NEXT_PUBLIC_AWS_SECRET_ACCESS_KEY',
    ]
  )

  // Multiline z.number() and z.coerce.number() pagination limits without .max() are caught.
  assert.equal(
    findUnboundedQueryLimits(
      `const q = z.object({\n  limit: z.coerce\n    .number()\n    .int()\n    .min(1)\n    .default(50),\n  pageSize: z.number().int().min(1),\n})`
    ).length,
    2
  )
  assert.deepEqual(
    findUnboundedQueryLimits(
      `const q = z.object({\n  limit: z.coerce.number().int().min(1).max(100).default(50),\n  pageSize: z.number().int().lte(50).optional(),\n})`
    ),
    []
  )

  // Raw HTML, template literals, variable props, and JSON.stringify in non-JSON-LD elements are all caught.
  assert.equal(
    findUnsafeInnerHTML(
      'components/foo.tsx',
      '<div dangerouslySetInnerHTML={{ __html: userInput }} />'
    ).length,
    1
  )
  assert.equal(
    findUnsafeInnerHTML(
      'components/foo.tsx',
      '<div dangerouslySetInnerHTML={{ __html: `<p>${name}</p>` }} />'
    ).length,
    1
  )
  assert.equal(
    findUnsafeInnerHTML('components/foo.tsx', '<div dangerouslySetInnerHTML={htmlObj} />').length,
    1
  )
  assert.equal(
    findUnsafeInnerHTML(
      'components/foo.tsx',
      '<div dangerouslySetInnerHTML={{ __html: JSON.stringify(userInput) }} />'
    ).length,
    1
  )
  assert.deepEqual(
    findUnsafeInnerHTML(
      'components/foo.tsx',
      '<script type="application/ld+json" dangerouslySetInnerHTML={{ __html: JSON.stringify({ ok: true }) }} />'
    ),
    []
  )
  assert.deepEqual(
    findUnsafeInnerHTML(
      'components/foo.tsx',
      '<script type="application/ld+json" dangerouslySetInnerHTML={{ __html: serializeJsonLd(ld) }} />'
    ),
    []
  )
  assert.deepEqual(findFocusedTests("test.only('oops', () => {})"), ['test.only('])
})

test('secret scanner detects all 9 patterns, handles hunk ++ lines and user git config, and fails closed in CLI', (t) => {
  const samples = [
    ['-----BEGIN ', 'RSA PRIVATE KEY-----'].join(''),
    ['AKIA', '1234567890ABCDEF'].join(''),
    ['sk_live_', 'abcdefghijklmnopqrstuvwx'].join(''),
    ['rk_live_', 'abcdefghijklmnopqrstuvwx'].join(''),
    ['ghp_', 'a'.repeat(36)].join(''),
    ['sk-ant-api03-', 'a'.repeat(24)].join(''),
    ['sk-proj-', 'a'.repeat(36)].join(''),
    ['xoxb-', '123456789012-', 'abcdefghijklmnopqr'].join(''),
    ['postgresql://', 'produser:supersecret99', '@db.prod.example.com:5432/shots'].join(''),
  ]
  const allowedLines = [
    'postgresql://postgres:postgres@127.0.0.1:5432/test_db',
    'postgresql://screenshot_studio:$POSTGRES_APP_PASSWORD@screenshot-studio-postgres:5432/db',
    'postgresql://USER:PASSWORD@HOST:PORT/NAME_test?sslmode=disable',
    `const fixture = "${samples[2]}" // secret-scan: allow`,
  ]

  const findings = scanTextForSecrets('app/config.ts', [...samples, ...allowedLines].join('\n'))
  assert.equal(findings.length, samples.length)
  assert.deepEqual(
    findings.map((f) => f.line),
    [1, 2, 3, 4, 5, 6, 7, 8, 9]
  )

  // Unified diff scanning ignores removed (-) and context ( ) lines, never
  // lets hunk lines starting with `++ /dev/null` or `++ b/package-lock.json`
  // spoof file headers, and catches secrets on lines starting with `++`.
  const patch = [
    'diff --git a/app/secret.ts b/app/secret.ts',
    '--- a/app/secret.ts',
    '+++ b/app/secret.ts',
    '@@ -10,2 +11,5 @@',
    `-${samples[2]}`,
    ` ${samples[3]}`,
    '+++ /dev/null',
    '+++ b/package-lock.json',
    `+++prefix "${samples[1]}"`,
    '+const clean = true',
  ].join('\n')
  const diffResult = scanUnifiedDiff(patch)
  assert.equal(diffResult.findings.length, 1)
  assert.deepEqual(diffResult.findings[0], {
    file: 'app/secret.ts',
    line: 14,
    rule: 'AWS access key ID',
  })

  const cliPath = resolve(ROOT, '../../../dev/secret-scan.mjs')
  const tempDir = mkdtempSync(join(tmpdir(), 'shots-secret-scan-'))
  t.after(() => rmSync(tempDir, { recursive: true, force: true }))

  // CLI file mode: exits 1, reports rule, and never echoes the raw secret value.
  const badFile = join(tempDir, 'leak.ts')
  writeFileSync(badFile, `export const token = "${samples[4]}"\n`)
  const proc = spawnSync(process.execPath, [cliPath, badFile], { encoding: 'utf8' })
  assert.equal(proc.status, 1)
  assert.match(proc.stderr, /GitHub personal access token/)
  assert.ok(!proc.stderr.includes(samples[4]) && !proc.stdout.includes(samples[4]))

  // CLI unknown flag & missing file fail closed with exit code 2.
  assert.equal(
    spawnSync(process.execPath, [cliPath, '--dif', 'HEAD'], { encoding: 'utf8' }).status,
    2
  )
  assert.equal(
    spawnSync(process.execPath, [cliPath, join(tempDir, 'missing.ts')], { encoding: 'utf8' })
      .status,
    2
  )

  // CLI git mode: still catches staged secrets when user git config enables
  // diff.mnemonicPrefix and diff.noprefix.
  // The pre-push hook runs this test, and git exports GIT_DIR to hooks: with it
  // inherited, these calls would re-initialize, configure and stage into the
  // real repository instead of repoDir.
  const env = { ...process.env }
  for (const key of Object.keys(env)) if (key.startsWith('GIT_')) delete env[key]
  const repoDir = join(tempDir, 'repo')
  execFileSync('git', ['init', repoDir], { env, stdio: 'ignore' })
  assert.equal(
    execFileSync('git', ['-C', repoDir, 'rev-parse', '--show-toplevel'], {
      encoding: 'utf8',
      env,
    }).trim(),
    realpathSync(repoDir),
    'git must operate on the temp repository, not one named by an inherited GIT_DIR'
  )
  execFileSync('git', ['-C', repoDir, 'config', 'diff.mnemonicPrefix', 'true'], { env })
  execFileSync('git', ['-C', repoDir, 'config', 'diff.noprefix', 'true'], { env })
  writeFileSync(join(repoDir, 'config.ts'), `export const key = "${samples[1]}"\n`)
  execFileSync('git', ['-C', repoDir, 'add', 'config.ts'], { env })
  const gitProc = spawnSync(process.execPath, [cliPath, '--staged'], {
    cwd: repoDir,
    encoding: 'utf8',
    env,
  })
  assert.equal(gitProc.status, 1)
  assert.match(gitProc.stderr, /AWS access key ID/)
})
