---
name: pr-video-evidence
description: Produce narrated, visually annotated PR video evidence for Shots Founder Hub PRs using the canonical PlaybookMediaLLC/shots root pipeline.
---

# PR Video Evidence (`founder-hub/`)

Every pull request in `PlaybookMediaLLC/shots` — including changes under
`founder-hub/` — is validated by the root `.github/workflows/pr-video-evidence.yml`
workflow using the **canonical root camelCase schema** (`dev/pr-video-evidence/schema.mjs`).

## Canonical Commands (run from repository root)

1. Implement, verify all impacted checks (`founder-hub-*.yml` + `make verify-golden-paths`),
   and complete independent review (`Ship` verdict).
2. Record narrated video evidence against the real running app or terminal verification
   using the root CLI:
   - `npm --prefix clients run devx:video-evidence -- ...` or
   - `node dev/pr-video-evidence/cli.mjs ...`
3. Validate manifest & PR metadata locally:
   - `node dev/pr-video-evidence/cli.mjs validate <manifest.json>`
4. Embed the playable MP4 directly in the PR description via:
   - `node dev/pr-video-evidence/cli.mjs publish-pr <manifest.json> --pr <number>`

Follow `.agents/skills/pr-video-evidence/SKILL.md` in the repository root for the
full narration, keyframe inspection, and exemption rules. Do not use legacy
snake_case manifests.
