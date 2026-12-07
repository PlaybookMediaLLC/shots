# ADR-0012: Safe Dependency, Secret, and SSRF Management

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

1. **Dependencies:** npm is the sole JS package manager outside `founder-hub/`; `go.mod`/`go.sum` must not drift during code generation; heavy client runtimes stay lazy-loaded outside the platform shell.
2. **Secrets:** No credentials, private keys, tokens, or `NEXT_PUBLIC_*` secret variables may enter the repository or client bundle.
3. **SSRF & Outbound Requests:** Every server-side HTTP request to a user- or partner-supplied URL must validate public routability through the canonical SSRF owner (`clients/apps/web/lib/launch/safe-fetch.ts` on web; `server/internal/publicnet` on Go), use an explicit timeout (never `http.DefaultClient` / `http.Get`), and pin/validate resolved IPs against private, loopback, link-local, metadata, CGNAT, and IPv4-mapped IPv6 ranges.

## Why It Exists

Unreviewed dependency changes are supply-chain risks; leaked credentials compromise production; ad-hoc SSRF checks repeatedly miss IPv6 canonicalization (`::ffff:7f00:1`, `[::1]`) and DNS rebinding.

## What Violates It

- Adding `http.DefaultClient`/`http.Get` in Go (`guardrails_test.go`).
- Committing credential patterns (`dev/secret-scan.mjs`) or secret-named `NEXT_PUBLIC_*` vars (`vibe-guardrails.test.ts`).
- Writing ad-hoc `isPrivateIpv4`/`isPrivateIpv6` or hardcoded `['localhost', '127.0.0.1']` SSRF checks instead of calling `safe-fetch.ts` or `publicnet`.

## Mechanical Enforcement

- `dev/secret-scan.mjs`, `clients/apps/web/test/vibe-guardrails.test.ts`, `server/internal/httpapi/guardrails_test.go`, `server/Makefile` (`git diff --exit-code -- go.mod go.sum`), `verification/enforce-architecture.mjs`.

## Enforcement Tests

- `vibe-guardrails.test.ts`, `guardrails_test.go`, `verification/test/enforcement.test.mjs`, `clients/apps/web/test/adversarial-security.test.ts`, `server/internal/product/adversarial_security_test.go`.

## Authorized Change Process

Dependency additions require updating `package-lock.json` or `go.mod`/`go.sum` intentionally in a reviewed PR; SSRF test hooks are gated exclusively through `clients/apps/web/lib/e2e-hooks.ts`.
