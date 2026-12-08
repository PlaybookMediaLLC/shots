# ADR-0002: Explicit Architectural Boundaries

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

1. **The web tier and collaboration server never connect to the database.** All product persistence goes through the Go backend via `clients/apps/web/lib/backend/sdk.ts`.
2. **Transport handlers adapt HTTP/tRPC/MCP onto domain services.** Business rules live in `web/lib/{auth,billing,tenant,workspace,core}` and `server/internal/<domain>`, never inside route handlers.
3. **Product and social data layers remain separate.** Customer publishing uses product `scheduled_post` state and invokes Go social provider adapters directly without creating legacy social `Post` rows.
4. **Platform code does not leak into upstream editor files** (`AGENTS.md#keep-upstream-merges-cheap`), and `clients/packages/platejs-editor` imports nothing from `clients/apps/web`.
5. **Core platform routes and shell never statically import heavy ML/FFmpeg/OCR/3D packages.**

## Why It Exists

Clear boundaries keep upstream merges cheap, prevent bypassing Go's authoritative Ent/transaction/audit checks, isolate zero-DB-credential workers (`collab-server`, `videoprocessing`), and keep Next.js bundle sizes fast.

## What Violates It

- Importing `pg`, `postgres`, `@prisma/client`, `drizzle-orm`, `kysely`, `mysql2`, `better-sqlite3`, `@neondatabase/serverless`, or referencing `DATABASE_URL` in `clients/apps/web` or `clients/apps/collab-server` runtime code (including `require()` and dynamic `import()`).
- Adding a platform API route under `clients/apps/web/app/api/` without `route(contract, { auth, handler })` and Zod-derived types.
- Importing `clients/apps/web` from `clients/packages/platejs-editor`.
- Statically importing `three`, `@ffmpeg/*`, `tesseract.js`, `pdfjs-dist`, or `@huggingface/transformers` into platform shell or core platform routes.

## Mechanical Enforcement

- `clients/apps/web/test/web-database-boundary.test.ts`
- `clients/apps/web/test/api-platform-boundary.test.ts`
- `clients/apps/web/test/editor-package-boundary.test.ts`
- `clients/apps/web/test/vibe-guardrails.test.ts`
- `verification/enforce-architecture.mjs` (extended DB-driver / dynamic import / `collab-server` boundary checks)

## Enforcement Tests

- `verification/test/enforcement.test.mjs`, `web-database-boundary.test.ts`, `api-platform-boundary.test.ts`, `vibe-guardrails.test.ts`.

## Authorized Change Process

Boundary exceptions require an ADR amendment and CODEOWNER approval on `docs/adr/`, `verification/`, and the relevant boundary test.
