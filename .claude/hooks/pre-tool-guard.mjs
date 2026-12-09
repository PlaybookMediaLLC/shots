#!/usr/bin/env node
// Claude Code PreToolUse safety guardrail:
// 1. Blocks direct pushes to develop or main, and blocks git push --force.
// 2. Blocks manual edits to generated code (server/ent/*.go and
//    server/internal/social/ent/*.go outside schema/, shots-api-client/src/schema.ts,
//    openapi.json) and .env* secret files.
import { readFileSync } from 'node:fs'

let input
try {
  input = JSON.parse(readFileSync(0, 'utf8'))
} catch {
  process.exit(0)
}

const toolName = input?.tool_name ?? ''
const toolInput = input?.tool_input ?? {}

function deny(reason) {
  process.stdout.write(
    JSON.stringify({
      hookSpecificOutput: {
        hookEventName: 'PreToolUse',
        permissionDecision: 'deny',
        permissionDecisionReason: reason,
      },
    }) + '\n'
  )
  process.exit(0)
}

if (toolName === 'Edit' || toolName === 'Write' || toolName === 'MultiEdit') {
  const filePath = String(toolInput.file_path ?? toolInput.path ?? '').replaceAll('\\', '/')
  if (/(?:^|\/)\.env(\.[^/]+)?$/.test(filePath) && !filePath.endsWith('.env.example')) {
    deny('Direct edits to .env secret files are blocked by PreToolUse policy.')
  }
  if (/(?:^|\/)server\/(?:ent|internal\/social\/ent)\/(?!schema\/).+\.go$/.test(filePath)) {
    deny('Never hand-edit generated Ent files under server/ent/ or server/internal/social/ent/; edit schema/ and run `make -C server generate`.')
  }
  if (/(?:^|\/)clients\/packages\/shots-api-client\/src\/schema\.ts$/.test(filePath)) {
    deny('Never hand-edit generated shots-api-client/src/schema.ts; edit Zod contracts and run `npm run api:generate`.')
  }
  if (/(?:^|\/)server\/internal\/shotsapi\/openapi\.json$/.test(filePath)) {
    deny('Never hand-edit generated openapi.json; edit Zod contracts and run `npm run api:generate`.')
  }
}

if (toolName === 'Bash') {
  const cmd = String(toolInput.command ?? '')
  if (/\bgit\s+push\b.*(?:--force(?!-with-lease)|-f\b)/.test(cmd)) {
    deny('Force-pushing (`git push --force`) is blocked by PreToolUse policy.')
  }
  if (/\bgit\s+push\b[^\n;|&]*(?:\s|:)(?:refs\/heads\/)?(?:main|develop)(?:\s|$|[;|&])/.test(cmd)) {
    deny('Direct pushes to `main` or `develop` are blocked; push a feature branch and open a PR targeting `develop`.')
  }
}
