# ADR-0011: Verification Infrastructure and AGENTS.md Integrity

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

Verification infrastructure (`verification/`, `docs/adr/`, `AGENTS.md`, `.github/workflows/ci.yml`, `dev/guardrails`, `dev/e2e-plan.mjs`, `clients/eslint.config.mjs`, boundary/guardrail tests, and mutation/performance baselines) is protected against silent weakening, deletion, or circumvention.

Specifically:
1. Pre-existing `AGENTS.md` content (lines 1–481, baseline SHA-256 recorded in `verification/agents-md-baseline.json`) and the mandatory verification section must remain intact.
2. Protected test suites may not have tests deleted, skipped (`.skip`, `t.Skip`, `.only`), or stripped of assertions.
3. Mutation baselines (`verification/mutation/baseline.json`) and performance budgets may not be lowered without documented justification and explicit CODEOWNER review.
4. Every CI job must be gated by `CI validation`, and no pull request may silently bypass required verification.

## Why It Exists

Coding agents and rushed changes frequently attempt to make CI green by loosening lint rules, skipping failing tests, lowering budgets, or deleting guardrails instead of fixing root causes.

## What Violates It

- Removing or altering pre-existing `AGENTS.md` instructions or removing the mandatory golden-path verification section.
- Deleting or skipping tests, removing assertions, adding unjustified `eslint-disable` / `@ts-ignore` / `@ts-expect-error` / `//nolint` directives in protected files.
- Removing golden paths, invariants, or regression records from `verification/*.json`.
- Lowering mutation baselines or CI gate checks without explicit review.

## Mechanical Enforcement

- `verification/verify-integrity.mjs` (runs in Tier 0 CI and `./dev/guardrails fast`).
- `clients/apps/web/test/ci-gates.test.ts` and `clients/apps/web/test/vibe-guardrails.test.ts`.
- `.github/CODEOWNERS` protects all verification scripts, registries, ADRs, `AGENTS.md`, CI workflows, and guardrail tests.

## Enforcement Tests

- `verification/test/integrity.test.mjs` (tests every tampering scenario including `AGENTS.md` modification, test skipping, assertion removal, registry weakening, and baseline lowering).
- `clients/apps/web/test/ci-gates.test.ts`.

## Known Governance Limitations Outside Git

`.github/rulesets/develop.json` and `main.json` currently configure `required_approving_review_count: 0` and `require_code_owner_review: false`, and GitHub repository administrators retain platform-level ruleset override privileges. Enabling `require_code_owner_review: true` in GitHub rulesets is recommended so CODEOWNERS approval is enforced server-side by GitHub in addition to `CI validation`.

## Authorized Change Process

Legitimate updates to protected verification files or `AGENTS.md` require explicit justification in the PR description, updating `verification/agents-md-baseline.json` or `verification/mutation/baseline.json` intentionally when approved, and CODEOWNER review.
