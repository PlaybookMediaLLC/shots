# ADR-0009: Backward Compatibility and Public API Contracts

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

1. Every public REST API route declares its Zod contract in `clients/apps/web/lib/api/contracts/` and exports `route(contract, { auth, handler })`.
2. `server/internal/shotsapi/openapi.json` and `clients/packages/shots-api-client/src/schema.ts` are strictly generated artifacts (`npm run api:generate`) and never hand-edited.
3. Breaking OpenAPI changes are blocked in CI by `oasdiff breaking` unless explicitly recorded in `server/internal/shotsapi/breaking-changes-allowed.txt`.
4. Ent generated clients (`server/ent/`, `server/internal/social/ent/`) and Vercel API client are strictly generated (`make -C server generate`) and verified clean in CI.
5. Cross-language contracts (roles, permissions, API key scopes, workspace plans, features, quotas, X-Links limits) must remain in parity between TypeScript and Go.

## Why It Exists

External shells (Wanta, OpenWhispr, Founder Hub, CLI, Raycast, Zapier, MCP clients) depend on the OpenAPI contract and typed SDK. Silent schema drift breaks integrations and MCP tool execution.

## What Violates It

- Changing a Zod API contract without regenerating `openapi.json` and `shots-api-client`.
- Introducing a breaking change to `/api/v1/*` without listing it in `breaking-changes-allowed.txt`.
- Adding a Go workspace feature or plan limit without updating `clients/apps/web/lib/billing/plans.ts` (and vice versa).

## Mechanical Enforcement

- `.github/workflows/ci.yml` (`openapi` job: `npm run api:generate`, `git diff --exit-code`, `oasdiff breaking`).
- `clients/apps/web/test/openapi-contracts.test.ts`, `api-platform-boundary.test.ts`, `workspace-plans.test.ts`, `ai-credit-metering.test.ts`.
- `server/internal/mcp/mcp_test.go`, `server/internal/shotsapi/shotsapi_test.go`.

## Enforcement Tests

- `clients/apps/web/test/openapi-contracts.test.ts`, `workspace-plans.test.ts`, `ai-credit-metering.test.ts`.
- `server/internal/workspaceroles/permissions_test.go`, `server/internal/product/agent_keys_test.go`.

## Authorized Change Process

Intentional breaking API changes must be documented in `server/internal/shotsapi/breaking-changes-allowed.txt` with migration guidance and CODEOWNER review.
