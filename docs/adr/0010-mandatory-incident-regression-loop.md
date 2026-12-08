# ADR-0010: Mandatory Incident Regression Loop

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

Every confirmed production defect or audit-discovered bug MUST produce a permanent improvement to the verification system following this 9-step loop:
1. Reproduce the defect.
2. Identify the root cause.
3. Add a regression test that fails against the defective implementation.
4. Fix the underlying implementation (never weaken a guarantee).
5. Verify the regression test passes.
6. Identify why existing verification missed the defect.
7. Audit sibling modules for the same failure class.
8. Extend verification (unit, property, adversarial, static rule, or formal spec) across the entire class.
9. Register the defect and its regression test in `verification/incident-regressions.json`, linked to affected golden paths and invariants.

## Why It Exists

Fixing an individual bug without closing its verification gap allows the same defect class to recur under future developers or AI agents.

## What Violates It

- Merging a bug fix for a confirmed defect without a regression test.
- Removing or skipping a registered regression test from `verification/incident-regressions.json`.

## Mechanical Enforcement

- `verification/validate-registry.mjs` verifies every entry in `verification/incident-regressions.json` references existing regression test files, valid golden paths, and valid invariants.
- `verification/verify-integrity.mjs` blocks deletion of entries from `verification/incident-regressions.json`.

## Enforcement Tests

- `verification/test/registry.test.mjs`, `verification/test/integrity.test.mjs`.

## Authorized Change Process

A regression entry may only be retired if the entire feature it tested has been removed, documented in the PR, and approved by CODEOWNERS.
