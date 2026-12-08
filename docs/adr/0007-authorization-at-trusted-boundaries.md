# ADR-0007: Authorization at Trusted Boundaries

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

1. All web authentication, active-organization resolution, role normalization, subtractive permission-group enforcement, and workspace operational checks flow through `clients/apps/web/lib/auth/access.ts` and `route(contract, { auth, handler })`.
2. Go re-validates the service bearer token (constant-time) and re-authorizes session, membership, API key, or support grant against PostgreSQL via Ent on every request.
3. Every tenant query and mutation is strictly scoped to the resolved `organizationId`.
4. Approval decisions and factual clearances are human-session-only (API keys refused).
5. Every Go HTTP handler in `server/internal/httpapi/` must wrap its route with `s.authenticate*` (or an explicitly audited public allowlist entry) and bound request body reads (`http.MaxBytesReader` / `io.LimitReader`).
6. Agent OAuth token exchange must verify `redirect_uri` whenever registered on the grant, enforce single-use code exchange (disabling minted keys on replay), and re-verify the consenting member still holds `owner` or `admin` role.

## Why It Exists

Client-side permission checks are presentation hints only. Trusted server boundaries must reject direct API calls, cross-tenant ID tampering, privilege escalation, and revoked credentials.

## What Violates It

- Registering an unauthenticated `mux.HandleFunc` or unwrapped `mux.Handle` in `server/internal/httpapi/`.
- Checking authorization only in UI components or trusting a client-supplied `organizationId` without membership verification.
- Allowing API keys on `memberAccess` / `shell: true` routes.
- Omitting `redirect_uri` or role checks on OAuth code exchange.

## Mechanical Enforcement

- `server/internal/httpapi/guardrails_test.go`
- `clients/apps/web/test/api-platform-boundary.test.ts`
- `clients/apps/web/test/adversarial-security.test.ts`
- `server/internal/product/adversarial_security_test.go`
- `make tenant-isolation` (`clients/apps/web/scripts/verify-tenant-isolation.ts`)

## Enforcement Tests

- `guardrails_test.go` (`TestServerStaticGuardrailsNegativeControls`), `adversarial-security.test.ts`, `adversarial_security_test.go`, `api-route.test.ts`.

## Authorized Change Process

Adding a public HTTP route requires updating `allowedPublicHandleFuncPatterns` in `server/internal/httpapi/guardrails_test.go` with explicit justification and CODEOWNER review.
