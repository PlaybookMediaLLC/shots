---
name: add-tenant-rpc-feature
description: Add or change a Shots tenant-facing tRPC capability backed by the Go backend SDK. Use for a new internal console procedure, authorization rule, API-key action, brand-kit action, release action, or middleware that reads or writes organization data.
---

# Add or Change a Shots Tenant tRPC Feature

The Next.js web app never touches the database (`clients/apps/web/test/web-database-boundary.test.ts`). Tenant tRPC procedures are thin transport adapters that authenticate/authorize through `clients/apps/web/lib/auth/access.ts` and delegate persistence to Go via `clients/apps/web/lib/backend/sdk.ts`.

## Workflow

1. Implement domain logic and Ent persistence in Go (`server/internal/product/` or domain package + `server/internal/httpapi/`), scoping every query and mutation to the resolved `organizationId`.
2. Add a typed method to `clients/packages/screenshot-studio-backend-sdk/src/index.ts` (with Zod response validation where practical) and expose it via `clients/apps/web/lib/backend/sdk.ts`.
3. Put reusable web domain logic in `clients/apps/web/lib/tenant/` or `clients/apps/web/lib/workspace/`; keep the tRPC router in `clients/apps/web/lib/trpc/routers/` thin.
4. Parse all inputs with Zod schemas, check permissions through `web/lib/auth/access.ts`, and map errors through `web/lib/api/platform-errors.ts`.
5. Register any new critical path in `verification/golden-paths.json` (ADR-0013) and add positive, negative, and cross-tenant tests.
6. Run `npm run quality:check` (in `clients/`) and `make -C server check`.
