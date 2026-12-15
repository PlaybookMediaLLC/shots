#!/usr/bin/env node
// Scans changed or specified repository files for accidentally committed
// credentials, private keys, or live provider tokens before they leave a local
// branch. Zero external dependencies.
//
// Usage:
//   node dev/secret-scan.mjs [--staged | --diff <base> | <file>...]

import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync, statSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const MAX_SCAN_BYTES = 2 * 1024 * 1024

/**
 * High-confidence secret patterns with negligible false-positive rates.
 * Test fixtures with synthetic tokens may annotate a line with `secret-scan: allow`.
 */
export const SECRET_PATTERNS = [
  {
    name: 'Private key block',
    pattern: /-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP )?PRIVATE KEY-----/,
  },
  {
    name: 'AWS access key ID',
    pattern: /\bAKIA[0-9A-Z]{16}\b/,
  },
  {
    name: 'Stripe live secret key',
    pattern: /\bsk_live_[0-9a-zA-Z]{20,}\b/,
  },
  {
    name: 'Stripe live restricted key',
    pattern: /\brk_live_[0-9a-zA-Z]{20,}\b/,
  },
  {
    name: 'Stripe webhook signing secret',
    pattern: /\bwhsec_[0-9A-Za-z]{24,}\b/,
  },
  {
    name: 'GitHub personal access token',
    pattern: /\b(?:ghp_[0-9a-zA-Z]{36}|github_pat_[0-9a-zA-Z_]{30,})\b/,
  },
  {
    name: 'GitHub OAuth/app token',
    pattern: /\b(?:gho|ghu|ghs|ghr)_[0-9A-Za-z]{36}\b/,
  },
  {
    name: 'Anthropic API key',
    pattern: /\bsk-ant-(?:api03|admin01|oat01)-[0-9A-Za-z_-]{20,}\b/,
  },
  {
    name: 'OpenAI project API key',
    pattern: /\bsk-proj-[0-9a-zA-Z_-]{32,}\b/,
  },
  {
    name: 'OpenAI service-account or admin API key',
    pattern: /\bsk-(?:svcacct|admin)-[0-9A-Za-z_-]{20,}\b/,
  },
  {
    name: 'OpenRouter API key',
    pattern: /\bsk-or-v1-[0-9a-f]{64}\b/,
  },
  {
    name: 'Shots workspace API key',
    pattern: /\bss_[0-9a-zA-Z_-]{24,}\b/,
  },
  {
    name: 'Google / Gemini API key',
    pattern: /\bAIza[0-9A-Za-z_-]{35}\b/,
  },
  {
    name: 'HuggingFace access token',
    pattern: /\bhf_[0-9A-Za-z]{30,}\b/,
  },
  {
    name: 'Resend API key',
    pattern: /\bre_[0-9A-Za-z_]{20,}\b/,
  },
  {
    name: 'Browserbase API key',
    pattern: /\bbb_live_[0-9A-Za-z_-]{20,}\b/,
  },
  {
    name: 'RunPod API key',
    pattern: /\brpa_[0-9A-Za-z_-]{20,}\b/,
  },
  {
    name: 'Slack bot/user token',
    pattern: /\bxox[baprs]-[0-9]{10,}-[0-9a-zA-Z-]{16,}\b/,
  },
  {
    name: 'Database URL with embedded non-local credentials',
    pattern:
      /\bpostgres(?:ql)?:\/\/[^:\s/]+:(?!PASSWORD@|[$<{])[^@\s/]{8,}@(?!localhost(?:[:/?#]|$)|127\.0\.0\.1(?:[:/?#]|$)|postgres(?:[:/?#]|$)|db(?:[:/?#]|$)|host\.docker\.internal(?:[:/?#]|$)|HOST(?:[:/?#]|$))[a-zA-Z0-9.-]+/,
  },
  {
    name: 'Redis URL with embedded non-local credentials',
    pattern:
      /\bredis(?:s)?:\/\/[^:\s/]*:(?!PASSWORD@|[$<{])[^@\s/]{8,}@(?!localhost(?:[:/?#]|$)|127\.0\.0\.1(?:[:/?#]|$)|redis(?:[:/?#]|$)|cache(?:[:/?#]|$)|host\.docker\.internal(?:[:/?#]|$)|HOST(?:[:/?#]|$))[a-zA-Z0-9.-]+/,
  },
  {
    name: 'MongoDB URL with embedded non-local credentials',
    pattern:
      /\bmongodb(?:\+srv)?:\/\/[^:\s/]+:(?!PASSWORD@|[$<{])[^@\s/]{8,}@(?!localhost(?:[:/?#]|$)|127\.0\.0\.1(?:[:/?#]|$)|mongo(?:db)?(?:[:/?#]|$)|db(?:[:/?#]|$)|host\.docker\.internal(?:[:/?#]|$)|HOST(?:[:/?#]|$))[a-zA-Z0-9.-]+/,
  },
]

const SKIP_PATH_PATTERNS = [
  /(^|\/)package-lock\.json$/,
  /(^|\/)go\.sum$/,
  /\.(png|jpe?g|gif|webp|avif|ico|woff2?|ttf|mp4|webm|pdf|zip|gz|tar|onnx|wasm)$/i,
]

const ALLOW_DIRECTIVE = /secret-scan:\s*allow/

function shouldSkipPath(filePath) {
  return SKIP_PATH_PATTERNS.some((pattern) => pattern.test(filePath))
}

function scanSingleLine(filePath, lineNumber, line) {
  if (ALLOW_DIRECTIVE.test(line)) return []
  const findings = []
  for (const { name, pattern } of SECRET_PATTERNS) {
    if (pattern.test(line)) {
      findings.push({ file: filePath, line: lineNumber, rule: name })
    }
  }
  return findings
}

/**
 * Scans `text` line-by-line and returns matching findings without echoing raw
 * secret values to stdout/stderr.
 *
 * @param {string} filePath
 * @param {string} text
 * @returns {{ file: string, line: number, rule: string }[]}
 */
export function scanTextForSecrets(filePath, text) {
  if (shouldSkipPath(filePath)) return []
  const findings = []
  const lines = text.split('\n')
  for (let index = 0; index < lines.length; index++) {
    findings.push(...scanSingleLine(filePath, index + 1, lines[index]))
  }
  return findings
}

/**
 * Scans added lines in a `git diff -U0 --no-color` patch directly from git
 * objects, avoiding working-tree TOCTOU mismatches and untouched legacy lines.
 * Tracks hunk line counters (`remainingOld`/`remainingNew`) so added lines that
 * begin with `++` (rendered as `+++ ...`) are never misparsed as file headers
 * or skipped.
 *
 * @param {string} diffText
 * @returns {{ findings: { file: string, line: number, rule: string }[], filesScanned: Set<string> }}
 */
export function scanUnifiedDiff(diffText) {
  const findings = []
  const filesScanned = new Set()
  let currentFile = null
  let nextLine = 0
  let remainingOld = 0
  let remainingNew = 0

  for (const rawLine of diffText.split('\n')) {
    // Inside a hunk body, consume strictly according to hunk line counts so
    // added lines starting with `++` (rendered as `+++...`) or `@@` are scanned
    // as content rather than parsed as diff headers.
    if (remainingOld > 0 || remainingNew > 0) {
      if (rawLine.startsWith('+')) {
        if (currentFile && !shouldSkipPath(currentFile)) {
          findings.push(...scanSingleLine(currentFile, nextLine, rawLine.slice(1)))
        }
        nextLine++
        if (remainingNew > 0) remainingNew--
        continue
      }
      if (rawLine.startsWith('-')) {
        if (remainingOld > 0) remainingOld--
        continue
      }
      if (rawLine.startsWith(' ')) {
        nextLine++
        if (remainingOld > 0) remainingOld--
        if (remainingNew > 0) remainingNew--
        continue
      }
      if (rawLine.startsWith('\\')) {
        // "\ No newline at end of file" does not consume old/new line counts.
        continue
      }
      // Defensive reset if a truncated/synthetic patch ends a hunk early.
      remainingOld = 0
      remainingNew = 0
    }

    if (rawLine.startsWith('diff --git ')) {
      currentFile = null
      continue
    }
    if (rawLine.startsWith('+++ b/')) {
      currentFile = rawLine.slice('+++ b/'.length)
      if (!shouldSkipPath(currentFile)) {
        filesScanned.add(currentFile)
      }
      continue
    }
    if (rawLine.startsWith('+++ /dev/null')) {
      currentFile = null
      continue
    }
    if (rawLine.startsWith('@@ ')) {
      const match = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/.exec(rawLine)
      if (match) {
        remainingOld = match[2] !== undefined ? Number(match[2]) : 1
        nextLine = Number(match[3])
        remainingNew = match[4] !== undefined ? Number(match[4]) : 1
      }
      continue
    }
  }

  return { findings, filesScanned }
}

function getRepoRoot() {
  return execFileSync('git', ['rev-parse', '--show-toplevel'], { encoding: 'utf8' }).trim()
}

function gitRun(repoRoot, args) {
  return execFileSync(
    'git',
    [
      '-c',
      'core.quotepath=false',
      '-c',
      'diff.noprefix=false',
      '-c',
      'diff.mnemonicPrefix=false',
      '-c',
      'diff.external=',
      ...args,
    ],
    {
      cwd: repoRoot,
      encoding: 'utf8',
      maxBuffer: 64 * 1024 * 1024,
    }
  )
}

function gitDiffArgs(extraArgs) {
  return [
    'diff',
    '--no-color',
    '--no-ext-diff',
    '--no-textconv',
    '-U0',
    '--diff-filter=ACMR',
    ...extraArgs,
  ]
}

function gitRefExists(repoRoot, ref) {
  try {
    execFileSync('git', ['rev-parse', '--verify', '--quiet', `${ref}^{commit}`], {
      cwd: repoRoot,
      stdio: 'ignore',
    })
    return true
  } catch {
    return false
  }
}

function scanDiskFile(displayPath, absPath) {
  if (shouldSkipPath(displayPath)) return { checked: false, findings: [] }
  if (!existsSync(absPath)) return { checked: false, findings: [] }
  const info = statSync(absPath)
  if (!info.isFile() || info.size > MAX_SCAN_BYTES) return { checked: false, findings: [] }
  const buf = readFileSync(absPath)
  // Skip binary files containing NUL bytes.
  if (buf.includes(0)) return { checked: false, findings: [] }
  return { checked: true, findings: scanTextForSecrets(displayPath, buf.toString('utf8')) }
}

function dedupeFindings(findings) {
  const seen = new Set()
  const out = []
  for (const f of findings) {
    const key = `${f.file}:${f.line}:${f.rule}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push(f)
  }
  return out
}

function main() {
  const args = process.argv.slice(2)
  const findings = []
  const checkedFiles = new Set()

  const recordDiff = (diffText) => {
    const result = scanUnifiedDiff(diffText)
    for (const file of result.filesScanned) checkedFiles.add(file)
    findings.push(...result.findings)
  }

  // Reject unknown flags fail-closed so typos like `--dif` never silently skip scanning.
  let mode = 'default'
  let diffBase = null
  const explicitFiles = []
  for (let i = 0; i < args.length; i++) {
    const arg = args[i]
    if (arg === '--staged') {
      mode = 'staged'
    } else if (arg === '--diff') {
      mode = 'diff'
      diffBase = args[i + 1]
      i++
    } else if (arg.startsWith('--')) {
      console.error(`Secret scan failed: unknown option "${arg}".`)
      process.exit(2)
    } else {
      explicitFiles.push(arg)
    }
  }

  if (mode === 'staged') {
    const repoRoot = getRepoRoot()
    recordDiff(gitRun(repoRoot, gitDiffArgs(['--cached'])))
  } else if (mode === 'diff') {
    const repoRoot = getRepoRoot()
    if (!diffBase || diffBase.startsWith('--')) {
      console.error('Secret scan failed: --diff requires a base git revision.')
      process.exit(2)
    }
    if (!gitRefExists(repoRoot, diffBase)) {
      console.error(`Secret scan failed: base revision "${diffBase}" could not be resolved in git.`)
      process.exit(2)
    }
    recordDiff(gitRun(repoRoot, gitDiffArgs([`${diffBase}...HEAD`])))
  } else if (explicitFiles.length > 0) {
    for (const file of explicitFiles) {
      const abs = resolve(file)
      if (!existsSync(abs)) {
        console.error(`Secret scan failed: file not found "${file}".`)
        process.exit(2)
      }
      const res = scanDiskFile(file, abs)
      if (res.checked) checkedFiles.add(file)
      findings.push(...res.findings)
    }
  } else {
    // Default local scan: committed branch diff against origin/develop (when available),
    // staged diff, unstaged working-tree diff, and untracked files.
    const repoRoot = getRepoRoot()
    if (gitRefExists(repoRoot, 'origin/develop')) {
      recordDiff(gitRun(repoRoot, gitDiffArgs(['origin/develop...HEAD'])))
    }
    recordDiff(gitRun(repoRoot, gitDiffArgs(['--cached'])))
    recordDiff(gitRun(repoRoot, gitDiffArgs([])))

    const untracked = gitRun(repoRoot, ['ls-files', '--others', '--exclude-standard'])
      .trim()
      .split('\n')
      .filter(Boolean)
    for (const relPath of untracked) {
      const res = scanDiskFile(relPath, resolve(repoRoot, relPath))
      if (res.checked) checkedFiles.add(relPath)
      findings.push(...res.findings)
    }
  }

  const uniqueFindings = dedupeFindings(findings)
  if (uniqueFindings.length > 0) {
    console.error(`Secret scan failed (${uniqueFindings.length} finding(s)):`)
    for (const finding of uniqueFindings) {
      console.error(`  - ${finding.file}:${finding.line}: ${finding.rule}`)
    }
    console.error(
      'Remove the credential or, for a documented synthetic fixture, annotate the line with `secret-scan: allow`.'
    )
    process.exit(1)
  }

  console.log(`Secret scan passed (${checkedFiles.size} file(s) checked).`)
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) {
  main()
}
