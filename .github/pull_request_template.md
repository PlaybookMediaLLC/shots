## Summary

<!-- Briefly describe what this PR changes and link the issue(s), e.g. Closes #123 -->

## UX Impact Note

<!-- Required when adding or changing any user-facing surface. Check all that apply and explain why the existing surface could not absorb this cleanly. -->

- [ ] No new top-level routes, sidebar items, editor header controls, or Settings sections
- [ ] Adds or modifies a **top-level route** or **sidebar item** (must stay within `<= 4` pillars per mode + `<= 2` core bottom-rail items, zero permanently pinned sub-items)
- [ ] Adds or modifies an **EditorHeader control** or default-open **SectionWrapper** (must stay within `<= 10` header controls, `<= 20` empty-canvas controls, `defaultOpen = false`)
- [ ] Adds or modifies a **Settings section** (solo Pro default visible sections must stay `<= 12`; enterprise/advanced controls belong in collapsed `Advanced & Enterprise`)
- [ ] Introduces new **product copy / terminology** (verified against `docs/product/glossary.md` — zero internal jargon such as `inspectWorkspaceSetup`, `social set`, `surface slug`, `Worker inactive`, `Publish link`, or `Save to workspace`)
- [ ] Touches **analytics / telemetry** (strictly gated by `readConsent()?.analytics`, pseudonymous IDs only, zero PII)

**Rationale (if any structural UX surface was added):**
<!-- Explain what existing control or destination was consolidated/retired to keep Shots calm and focused, or N/A. -->

## Verification

- [ ] `node verification/change-impact.mjs --files ...`
- [ ] `npm --prefix clients run quality:check` (includes `ux-simplicity-guardrails.test.ts` & `analytics-consent.test.ts`)
- [ ] `make verify-golden-paths`
- [ ] Relevant Playwright specs / screenshots verified
