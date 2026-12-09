---
name: anarlog-workflow
description: Execute Shots Founder Hub (`founder-hub/`) desktop, web, mobile, CLI, and API work cleanly inside PlaybookMediaLLC/shots.
---

# Shots Founder Hub Workflow

Apply to `founder-hub/` desktop, mobile, CLI, and API work inside `PlaybookMediaLLC/shots`.

- Follow `founder-hub/AGENTS.md` and the root `AGENTS.md` (branches off `develop`,
  Conventional Commits, independent review, and root camelCase PR video evidence).
- Keep implementation decisions, rationale, and verification evidence in commits,
  pull requests, and CI — never post PlaybookMediaLLC context to external
  third-party workspaces.
- Default to direct execution unless the user explicitly asks for planning or
  brainstorming only.
- Run locally reproducible checks from `../.github/workflows/founder-hub-*.yml`
  before committing, including `pnpm fmt:check`, `pnpm lint`, affected
  `typecheck`/`test` scripts, and Rust `cargo test --locked` / `cargo clippy`.
