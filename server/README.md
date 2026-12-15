# Publishing services

This directory contains Screenshot Studio's Go product API, its Temporal
worker, and the social provider adapters both use in process. The combined
backend image runs the API and worker together in production.

## Layout

| Path | Contents |
| --- | --- |
| `cmd/product-api` | The product API (`:8080`). The web calls it through the SDK. With `PUBLIC_PORT` it also serves the MCP server there. |
| `cmd/product-worker` | The tenant Temporal worker for publishing, onboarding, and maintenance (`:8081`). |
| `cmd/combined` | The production entry point. It starts the two processes above in one container and serves the MCP server on `:3000`. |
| `cmd/platform-migrate` | The one migration command for the product and social SQL. |
| `cmd/social-migrate` | The social SQL only, for isolated social tests. |
| `internal/httpapi` | The product API's HTTP handlers (including internal `POST /v1/graphql`). |
| `internal/<domain>` | The product domain packages. |
| `internal/graphql` | Internal `entgql` + `gqlgen` GraphQL schema, tenant interceptors, Relay node codec, transactional mutations, and query limits. |
| `internal/entext` | Programmatic Ent codegen guardrails extension (`ShotsGuardrailsExtension`) and schema manifest generator. |
| `internal/entmigrate` | Atlas/Ent versioned migration diff hooks, ADR-0006 zero-downtime guard, offline plan writer, and pure-Go `atlas.sum` verifier. |
| `internal/database/dbtest` | PostgreSQL template-cloned DB harness, shared pool, rollback-tx savepoints, failure-only SQL logs, and `QueryBudget` N+1 assertions. |
| `internal/socialconnect` | Channel connections (OAuth start and exchange, identity checks) in process. |
| `internal/social` | The social provider adapters and integration storage the API and worker use. |
| `ent`, `internal/social/ent` | The product and social Ent clients (`ent/entc.go`, `ent/template/`, `ent/migrate/main.go`, `ent/migrate/migratedata/`). |
| `platformmigrations`, `internal/social/migrations`, `atlas.hcl` | The reviewed product and social SQL, `atlas.sum` checksums, upgrade test harness, and Atlas Community config. |

`Dockerfile` builds one image for every environment. Production runs its
default entry point, `/combined-backend`. Compose and kind run one binary for
each service: `/publishing-backend`, `/publishing-orchestrator`, or
`/platform-migrate`.

## Architecture

The services split into a control plane and an execution plane:

- **The product API** is the control plane. It exposes tenant-scoped APIs for the social API
  channel connections and scheduled posts, validates approved creative variants,
  preserves idempotency, and writes audit records.
- **The product worker** is the Temporal execution plane. It runs the versioned post
  workflow, re-checks workspace and approval eligibility, and records
  publication attempts. The direct provider path calls the Go social adapters
  and stores their remote receipt without creating a second social `Post` row.
- **Ent** is the Go data model and query layer for product and social records.
  One PostgreSQL database and its `public` schema hold both. The Next.js app
  calls the published SDK and never opens a database connection.

Each scheduled post maps to one Temporal workflow: workflow ID `post_<post-id>`,
workflow type `PostWorkflowV2`, workflow task queue `main`, and social activity
task queue `social`. `PostWorkflowV1` remains registered for replay safety. The
workflow owns the scheduled timer, `cancel` and `poke` signals, and bounded
provider retry timers. The V2 activity calls the provider adapter directly and
stores its remote receipt on the canonical attempt. An ambiguous failure is
`UNKNOWN_DELIVERY` because retrying could create a duplicate social post.
[Scheduling reliability](../docs/scheduling/reliability.md) documents the
states and the failure model.

## Temporal guarantees

The services make these Temporal guarantees at Screenshot Studio's provider
boundary:

| Guarantee | Implementation |
| --- | --- |
| Versioned workflows remain registered | `PostWorkflowV1` and `PostWorkflowV2` are both workers |
| Atomic recovery start | `poke` plus `SignalWithStartWorkflow` and `USE_EXISTING` |
| Searchable ownership | typed `organizationId` and `postId` attributes, registered on self-hosted Temporal |
| Durable scheduling and provider backoff | Temporal timers; classified `429` and safe `5xx` responses retry |
| No automatic retry of provider mutations | submit activity has one attempt; timeout becomes `UNKNOWN_DELIVERY` |
| Pending provider confirmation | V1 keeps read-only status checks for replay; V2 requires a confirmed direct receipt |
| Missing-post recovery | `scheduled-posts` poller dispatches due posts every 30s (`missing-post-workflow` is retired and cancelled on boot; kept registered for replay) |
| Durable outcome writes | receipt, failure and unknown writes retry for 24 hours; the provider ID is logged first |
| Stalled-post recovery | the `scheduled-posts` job settles `PROCESSING` posts whose run closed: `UNKNOWN_DELIVERY` after a possible send, requeued otherwise |
| Late publication window | a post that cannot start within an hour of its time fails as `MISSED_WINDOW` without sending |
| Worker placement controls | `EXCLUDE_QUEUE` and `WORKER_CONCURRENCY_DIVIDER` |
| Namespace readiness | `DescribeNamespace` with a 10-second bound |
| TLS and API-key authentication | both settings apply independently |

The per-network adapters, token refresh, comments, plugs, and repeat posts live
inside the social Go packages. Screenshot Studio's tenant Temporal
activity invokes the LinkedIn, X, or Instagram adapter directly. The social
HTTP API handles OAuth, but customer publishing does not call
`/public/v1/posts` or stage a second media copy. The social backend's autopost,
streak, and email workflows are product domains, not publishing transport, and
remain owned by Screenshot Studio's campaign and email systems.

## Database ownership

`ent/schema` and `internal/social/ent/schema` are the Ent sources for
product and social tables. One ordered `/platform-migrate` command applies
reviewed SQL from `platformmigrations/sql` and
`internal/social/migrations` to the same `public` schema. Prisma and
Drizzle are no longer runtime or migration authorities. Do not call
`client.Schema.Create` from either service. When a table changes, update its
Ent schema and reviewed SQL migration, then run `make generate` and `make
check` in this directory.

The Ent projections for `creative_variant`, `approval`, `asset`,
`workspace_deletion`, and the audit tables intentionally contain only fields the
publishing services read or write.

### Programmatic Ent codegen (`ent/entc.go`, `ent/template/`, `internal/entext`)

- `ent/entc.go` drives product Ent codegen programmatically with
  `entext.NewShotsGuardrailsExtension` (`internal/entext`) and `entgql.NewExtension`.
  `internal/social/ent/entc.go` generates the isolated social client with
  `FeatureVersionedMigration`.
- `ShotsGuardrailsExtension` validates schema conventions (using
  `ent/schema/entmeta` annotations), loads external templates from `ent/template/`
  (`tenant_scope.tmpl` for `.ForOrganization(...)`, `stringer_redacted.tmpl`
  for `GoString()` sensitive-field redaction, `debug_client.tmpl` for per-client
  debug logging, and `helper/`), and emits `ent/schema_manifest_gen.go`
  exposing `ent.OwnedTables()`.

### Versioned migrations, Atlas & data migrations (`internal/entmigrate`, `atlas.hcl`, `ent/migrate/`)

- `internal/entmigrate` provides Atlas/Ent diff hooks (`FilterOwnedTablesDiffHook`,
  `RenameColumnDiffHook`, `ZeroDowntimeGuardDiffHook`, `PlanWriterApplyHook`)
  and pure-Go `atlas.sum` integrity hashing/verification (`VerifyDirChecksum`,
  `WriteDirChecksum`).
- `atlas.hcl` configures PostgreSQL 16 environments (`local`, `ci`,
  `social_local`, `social_ci`) using Atlas Community Edition only (no
  `ATLAS_CLOUD_TOKEN`). No-transaction SQL files carry both
  `-- +migrate no-transaction` (line 1) and `-- atlas:txmode none`.
- `ent/migrate/main.go` and `ent/migrate/migratedata/` power the Makefile targets:
  - `make migrate-diff NAME=<slug> DEV_URL=postgres://...` — generates a
    versioned migration via `ModeReplay` + ADR-0006 hooks and verifies `atlas.sum`.
  - `make migrate-inspect [DEV_URL=...]` — offline or live dry-run SQL dump without
    writing files or executing DDL.
  - `make migrate-drift DEV_URL=postgres://...` — replays product + social SQL into
    a clean Postgres 16 DB and verifies all tables against `ent.OwnedTables()`,
    social Ent tables, and the documented SQL-only allowlist.
  - `make migrate-hash` — recomputes `platformmigrations/sql/atlas.sum` and
    `internal/social/migrations/atlas.sum` in pure Go.
  - `make migrate-validate [DEV_URL=...]` / `make migrate-lint [DEV_URL=...]` —
    runs Ariga Atlas checksum/replay validation and ADR-0006 migration linting
    (pass `ATLAS=$(go env GOPATH)/bin/atlas` if MongoDB `atlascli` is earlier on `PATH`).
  - `make migrate-data-new NAME=<slug>` / `make migrate-data-gen FUNC=<name>` —
    scaffolds a manual SQL stub or runs a typed `migratedata` generator via
    `schema.DirWriter` + `schema.NewWriteDriver(dialect.Postgres, ...)`.
- `platformmigrations/upgrade_harness_test.go` provides `ApplyUpTo` and
  `RunDataMigrationTest` so upgrade/backfill tests run under
  `PLATFORM_MIGRATION_TEST_DATABASE_URL` against isolated per-test databases.

## API

The backend listens on `:8080` by default:

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/healthz` | Process health |
| `GET` | `/readyz` | Database and Temporal readiness |
| `GET` / `POST` | `/v1/channel-connections` | List or create social destinations |
| `GET` / `POST` | `/v1/scheduled-posts` | List or create scheduled posts |
| `POST` | `/v1/scheduled-posts/{id}/cancel` | Cancel an unpublished post |
| `POST` | `/v1/graphql` | Internal tenant-scoped GraphQL endpoint (`entgql` + `gqlgen`) |

Service requests use `Authorization: Bearer $PUBLISHING_SERVICE_TOKEN` and
`X-Session-ID` with scoped organization, user, and request headers. The backend
validates the session and membership through Ent. The web server calls this
service through `clients/packages/screenshot-studio-backend-sdk`; browser code uses
the existing same-origin tRPC facade and never receives the service token.

### Internal GraphQL (`POST /v1/graphql`, `internal/graphql`)

- **Internal-only boundary:** `POST /v1/graphql` is mounted strictly on `:8080`
  behind `authenticateProduct` with a 1 MiB body limit (never on `PUBLIC_PORT`
  `:3000`). GET queries, subscriptions, and Playground are disabled; introspection
  is disabled by default (opt-in via `GRAPHQL_ENABLE_INTROSPECTION=true`).
- **Opt-in default-deny exposure:** `defaultDenyEntGQLHook()` in `ent/entc.go`
  marks every non-opted-in Ent schema `entgql.Skip(entgql.SkipAll)` and strips
  `.Sensitive()` fields and edges to non-opted-in types. Only the 8 curated
  entities (`ScheduledPost`, `ChannelConnection`, `PublicationAttempt`,
  `CreativeVariant`, `Approval`, `Asset`, `Campaign`, `Release`) are exposed;
  auth, session, OAuth, API key, billing secret, and `internal/social/ent`
  models are never exposed.
- **Tenant isolation, limits & transactional mutations:** `internal/graphql`
  enforces typed Relay Global IDs (`globalid.go`), fail-closed
  `TenantReadInterceptor` / `TenantMutationInterceptor` (`tenant.go`),
  complexity/depth/pagination caps (`limits.go`: complexity 200, depth 8, max
  page size 100), safe domain error mapping via `internal/product/user_errors.go`
  (`errors.go`), and atomic `entgql.Transactioner` mutations (`tx.go`, with
  PostgreSQL `SAVEPOINT` support) delegating `cancelScheduledPost`,
  `createCampaign`, and `decideCreativeVariant` to existing domain services.

The orchestrator listens on `:8081` only for `/healthz` and `/readyz`.

## Configuration

Both services require `DATABASE_URL` and connect to Temporal with
`TEMPORAL_ADDRESS` (default `127.0.0.1:7233`), `TEMPORAL_NAMESPACE` (default
`default`), `TEMPORAL_API_KEY`, and `TEMPORAL_TLS`. The backend also requires
`PUBLISHING_SERVICE_TOKEN` and refuses to start or authenticate without it. The
orchestrator also requires:

- `R2_ENDPOINT`, `R2_BUCKET_NAME`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY`
  (and optional `R2_REGION`, `R2_BROWSER_ENDPOINT`, `R2_DELIVERY_ENDPOINT`) for private tenant media.
  `R2_DELIVERY_ENDPOINT` overrides only the origin used to sign provider media
  delivery URLs; it defaults to `R2_ENDPOINT`. Use it when internal storage
  access and the public HTTPS delivery origin differ.
- `PLATFORM_PROVIDER_MEDIA_ORIGIN` optionally serves provider downloads from an
  owned HTTPS origin such as `https://shots.playbookmedia.io`. It takes precedence
  over `R2_DELIVERY_ENDPOINT` for delivery only. The public backend streams
  `/provider-media/media.<ext>?token=...` directly from private storage, with
  GET, HEAD and single byte-range support. The encrypted grant expires after
  24 hours and derives its key from `PUBLISHING_SERVICE_TOKEN`; rotating that
  token invalidates outstanding grants. Downloads have a ten-minute transfer
  deadline. Keep both API and publishing worker configured with the same origin
  and service token. DigitalOcean's consolidation script routes only this path
  on an existing app domain; verify that domain or prefix in the TikTok app
  before enabling hosted-media publishing. Never log the query string or cache
  a grant response. Without this setting, the existing S3 signing path remains.
- `SOCIAL_API_URL` and an allow-listed API key reference for social OAuth and
  destination verification. They are held by the product backend, not the web.
  Without `SOCIAL_API_URL` the product API connects channels in process
  (`internal/socialconnect`) with the social provider settings,
  `PLATFORM_SOCIAL_ENCRYPTION_KEY`, `REDIS_URL`, and `STORAGE_PROVIDER`.
  The publishing worker reads social integration rows from the shared database
  and signs the canonical private asset when due.

Optional workflow controls are `TEMPORAL_TASK_QUEUE`,
`TEMPORAL_SOCIAL_TASK_QUEUE`,
`TEMPORAL_MAX_CONCURRENT_ACTIVITY_TASK_EXECUTORS`,
`EXCLUDE_QUEUE`, `WORKER_CONCURRENCY_DIVIDER`, `RUN_CRON`,
`PUBLISHING_ACTIVITY_TIMEOUT`, `PUBLISHING_RETRY_DELAY`,
`PUBLISHING_MAX_ATTEMPTS`, and `SOCIAL_REQUEST_TIMEOUT`.

## Development

```sh
make generate
make check
make build
```

### Database testing harness (`internal/database/dbtest`)

- **Real PostgreSQL 16 tests (`dbtest/pgtest.go`):**
  - `dbtest.OpenTemplateCloned(t, baseURL)` + `dbtest.CleanupTemplates()`
    applies `platformmigrations.Apply` once per test binary into a disposable
    template database (never `Schema.Create`, requiring `"test"` in the target
    DB name) and clones per-test isolated databases via
    `CREATE DATABASE ... TEMPLATE ...`.
  - `dbtest.OpenSharedPool(t, dsn)` + `dbtest.CloseSharedPools()` shares a
    singleflight pool across tests that isolate via per-workspace cleanup.
  - `dbtest.NewTestClient(t, db)` composes `QueryRecorder` (`QueryBudget` O(1)
    N+1 assertions) and `FailureLogBuffer` (flushing SQL logs to `t.Log` only
    on test failure or `DBTEST_LOG_SQL=1`).
  - `dbtest.WithRollbackTx(t, db, fn)` wraps a test in an outer rolled-back
    transaction with nested `SAVEPOINT` support for `client.Tx` / `BeginTx`.
  - `internal/social/database/dbtest` provides the same template-cloning pattern
    for isolated social tests without importing product `ent` (ADR-0002).
- **Zero-Docker SQLite unit tests (`internal/database/dbtest/entunit`):**
  Test-only helper wrapping `ent/enttest` over pure-Go SQLite strictly for
  sub-second unit tests of Ent hooks, interceptors, templates, and GraphQL
  resolvers. Production binaries (`cmd/...`) never import SQLite, and real
  PostgreSQL 16 remains mandatory for migrations, SQL constraints, `EXPLAIN`,
  locks, and tenant-isolation integration tests.

`./dev/social-gate` (from the repository root) is the end-to-end check: it runs
the web, backend, Temporal worker, private RustFS, and a fake social provider,
and publishes through the direct Go path. The database-gated Go tests cover the
workflow mapping, missing-post and due-post recovery, and Ent compatibility.

From the repository root, start the optional Compose profile with:

```sh
make publishing-up
curl --fail http://localhost:8080/healthz
curl --fail http://localhost:8081/healthz
```

The image uses the `server` directory as its Docker build context.

## MCP server

The product API serves the Shots MCP server (RFC 026, `internal/mcp`) on a
second listener, `PUBLIC_PORT`, that serves nothing else: `/mcp`, the OAuth
mounts `/mcp-oauth-claude`, `/mcp-oauth-chatgpt`, and `/mcp-oauth-dynamic`,
their `/.well-known` documents, and `POST /oauth/register` and
`POST /oauth/token` (`httpapi.NewAgentOAuth`). Its tools call
`internal/product`, the same domain the `/v1` API serves, with the caller's
workspace API key as the actor:

- `internal/shotsapi/openapi.json` is the web's OpenAPI document (`npm run
  api:generate` in `clients/`). Each tool's input schema, API-key scope, plan gate, and quota
  come from the operation it is named after; the server refuses to start when
  one is missing.
- A call runs the REST order: per-key limit, scope, `workspace:use`, the
  operation's feature, its quota, then argument validation and the domain call.
  Every call logs one `shots.mcp_call` line with the request ID, client, and
  workspace.
- Scheduling tools need the opt-in `post:schedule` scope and take only
  approved posts and variants. The orchestrator's once-a-minute
  `scheduled-posts` dispatcher starts the workflow of a post an agent
  scheduled, and a cancelled post is never claimed.
- OAuth consent happens on the web (`/oauth/authorize`), recorded through
  `POST /v1/agent-authorizations`; `/oauth/token` exchanges the `shc_` code for
  a workspace API key with the approved scopes. Clients register in the social
  `OAuthApp` table (`internal/agentclients`), their secrets sealed with
  `JWT_SECRET`; `DCR_VERIFIED_DOMAINS` limits web callbacks.

Besides the product API's settings it reads `PUBLIC_PORT`, `PLATFORM_MCP_URL`
(required with `PUBLIC_PORT`), the public MCP URL, which must sit at a host
root for OAuth discovery: production is
`https://shots-mcp.playbookmedia.io/mcp`; `JWT_SECRET` (required, the social
backend's value), `FRONTEND_URL`, `SCREENSHOT_API_URL`, `SCREENSHOT_API_KEY`,
`DCR_VERIFIED_DOMAINS`, `OPENAI_OAUTH_CLIENT_ID`, and `OPENAI_APP_CHALLENGE` (with legacy `OPENAI_APP_CHALLANGE` fallback).
Per-key call limits use the product API's `REDIS_URL`.

Authenticated capture needs the same state key and configured browser provider
on the API and worker. See [verified navigation and provider checks](../docs/verified-capture.md)
for Browserbase, private runners and live comparison. For Cloudflare, set
`PLATFORM_CAPTURE_CDP_URL` (Browser Run's account base,
`https://api.cloudflare.com/client/v4/accounts/<id>/browser-run`),
`PLATFORM_CAPTURE_CDP_TOKEN` (a Cloudflare API token with Browser Rendering - Edit,
separate from the design renderer's), and `PLATFORM_CAPTURE_STATE_KEY` (32 bytes,
base64). `PLATFORM_CAPTURE_STATE_KEY_PREVIOUS` reads state during a key rotation;
state is re-encrypted on its next validated use. `PLATFORM_CAPTURE_STATE_MAX_AGE`
(a Go duration, default `24h`) is how long saved sign-in state is kept without a
successful capture. Each verified capture renews it for that long again, never past
30 days (or the max age, if longer) after the person last signed in; the app's own
session expiry still ends it sooner. The worker registers the `platform-capture` queue only
when capture is configured. See [authenticated capture](../docs/rfcs/authenticated-release-capture-review.md#10-implementation-status).

Unattended email sign-in ([RFC 007A](../docs/rfcs/authenticated-capture-email-authentication.md))
needs authenticated capture and stays off unless the API and the worker both have
`PLATFORM_CAPTURE_EMAIL_AUTH_ENABLED=true`. It then requires
`PLATFORM_CAPTURE_RESEND_DOMAIN` (the verified Resend receiving subdomain),
`PLATFORM_CAPTURE_RESEND_WEBHOOK_SECRET` (the `whsec_` secret of an
`email.received` webhook pointed at the web's `/api/webhooks/resend/capture-auth`),
and `PLATFORM_CAPTURE_RESEND_API_KEY`; a process refuses to start with only some of
them. `PLATFORM_CAPTURE_EMAIL_AUTH_AUTO_RECONNECT=true` lets a job parked on
`needs_auth` start an attempt on its own, and each connection's owner must still opt in.
`PLATFORM_CAPTURE_AUTH_ATTEMPT_TTL` (30s to 4m, default `3m`),
`PLATFORM_CAPTURE_AUTH_RATE_PER_CONNECTION` (default 3 a day) and
`PLATFORM_CAPTURE_AUTH_MAX_ACTIVE_GLOBAL` (default 5) bound the attempts.

## Social code (`internal/social`)

`internal/social` is a library, not a service: the provider adapters, the
social integration storage and its Ent client. The product API connects
channels through it (`internal/socialconnect`) and the product worker
publishes, reads analytics and refreshes channel tokens through it
(`internal/social/tenantpublishing`). There is no separate social API or
social Temporal worker.

- `internal/social/integrations/social/<provider>`: one package per provider.
- `internal/social/database/<domain>`: the social Ent repositories and services.
- `internal/social/ent`: the generated Ent client; `internal/social/migrations`: the DDL.

**Migrations.** Run `/platform-migrate` before the API and worker. It applies
both Ent-backed SQL sets to one database and records their history.
`/social-migrate` remains in the image for isolated social tests; it is not a
second production migration job.

The migration command also configures the fixed `shots-founder-hub` OAuth
client. Set `FOUNDER_HUB_WEB_ORIGIN` to the Founder Hub web origin to register
its exact `/callback/shots/` browser return URL; HTTPS is required except for
loopback development. An unset value keeps native redirects only. Re-running
the command replaces the old browser origin and preserves the client's disabled
state, PKCE requirement, and grants. Every deployment migration must receive the
intended value; preview request headers never register redirect origins.

The Shots web server and Founder Hub API share a separate
`SHOTS_AUTH_SERVICE_TOKEN` of at least 32 bytes for the private Founder Hub
session endpoint. Keep it server-side and separate from
`PUBLISHING_SERVICE_TOKEN`. A user OAuth token alone cannot read the private
workspace authority snapshot.

## Voice capture

The product API serves the voice API at `/v1/voice/...` behind
`authenticateProduct` ([contract](../docs/plans/voice-capture-implementation.md#4-voice-api-contract)).
Notes are private to their owner: another member's note is 404, and API keys
are refused. Audio runs are PCM WAV uploaded straight to private storage with
a signed length and checksum, then verified and decoded in the complete
request. Every voice feature is off per workspace until an owner or admin
turns it on, and each has a server-side switch that turns it off everywhere:
`VOICE_DISABLED`, `VOICE_AUDIO_UPLOAD_DISABLED`, `VOICE_DRAFTS_DISABLED`,
`VOICE_COMMANDS_PARSE_DISABLED` and `VOICE_COMMANDS_CONFIRM_DISABLED` (set to
`true`). `VOICE_MIN_APP_VERSION` (default `0.0.0`) is the oldest phone app
that may sync. The `voice-cleanup` and `voice-commands` maintenance jobs expire
abandoned uploads, purge deleted audio, remove notes of members who left 30
days ago or whose workspace was purged, retry waiting command parses and
expire unconfirmed proposals. Note, audio and transcript deletions are also
written to the R2 deletion ledger.

`PUBLISHING_PAUSED=true` holds every due post before any provider call (and
skips due-post dispatch), and `MAINTENANCE_PAUSED=true` holds all maintenance
pollers and Temporal maintenance jobs, for a database restore
([runbook](../docs/deployment.md)).

The Founder Hub phone app reaches the voice API through the gateway at
`/api/founder-hub/voice/<suffix>`, with the methods, bodies and responses of
`/api/v1/voice/<suffix>`; changing the workspace switches stays browser-only.
The gateway sends its service token, the person's Founder Hub access token and
the Founder Hub workspace id in `X-Shots-Organization-Id`. The web maps that id
to one of the person's organizations and forwards the session with
`X-Principal-Client: shots-founder-hub`; the backend checks that client's live
grant itself and holds the session to the named workspace's membership instead
of the browser's active workspace.

For hosted connectors, set `FOUNDER_HUB_MCP_URL` on both the Shots web server and
Founder Hub sync API to the exact public HTTPS `/mcp` URL (loopback HTTP is
supported locally). Shots then exposes OAuth discovery and public PKCE client
registration restricted to account profile and read-only meeting scopes.
Connector requests recheck current consent, grants, sessions, and workspace
permissions; connector tokens cannot authorize native storage or management.

OAuth refresh retries share a database lease and an encrypted response for 15
seconds. Reuse after that window revokes only the affected Shots session,
including its OAuth grants. If rotation completes but its retry response cannot
be saved, that session may need to sign in again after a lost response.

The server OAuth integration test (`test/founder-hub-oauth.backend.ts`) needs
the Founder Hub gateway, so it runs in the paired stack
(`.github/workflows/founder-hub-integration.yml`), not in `dev/studio e2e`. To
run it against another local stack, set `FOUNDER_HUB_TEST_API_URL`,
`BETTER_AUTH_URL`, `PUBLISHING_SERVICE_TOKEN`, `SHOTS_AUTH_SERVICE_TOKEN`, and
`FOUNDER_HUB_GATEWAY_URL` (the local Hub API's `/cloud` URL, for real storage,
resumable uploads, and gateway revocation checks), then run
`npm run test:founder-hub-auth --workspace screenshot-studio` from `clients/`.

```sh
SOCIAL_TEST_DATABASE_URL=postgresql://postgres@localhost:55432/social_test?sslmode=disable go test ./internal/social/...
```

## DocSync (Dante for Creators)

`internal/docsync` and `internal/temporaldocsync` implement two-way Notion
(`Notion-Version: 2026-03-11`, Markdown v2) and Google Drive/Docs
(`https://www.googleapis.com/auth/drive`) synchronization inside the combined
Go backend (`product-api` + `product-worker`).

- **CASA Tier 2 perimeter:** `/v1/docsync/*`, `/webhooks/notion`, and
  `/webhooks/gdrive` are mounted directly on `PUBLIC_PORT` (`:3000`) and routed
  to `screenshot-studio-backend` via `PLATFORM_DOCSYNC_URL` (e.g.,
  `https://dante-sync.playbookmedia.io`), keeping Next.js completely out of the
  Google Drive data plane. Better Auth issues ES256 JWTs for the registered
  `dante-creator-studio` public PKCE client (`scope: docsync offline_access`),
  and Go verifies them directly against `"jwks"`, `"session"`, `"oauthClient"`,
  `"oauthRefreshToken"`, and `"member"`. OAuth callbacks bounce to the native
  `dante://docsync/callback` deep link without exchanging tokens; the signed-in
  Dante client finishes exchange via authenticated
  `POST /v1/docsync/connections/{provider}/complete`.
- **Per-user isolation:** Every connection, binding, item, conflict, and
  overflow R2 object (>256 KiB) is strictly scoped to `(organization_id,
  owner_user_id)` joined to a live `member` row; non-owners receive `404` and
  org API keys (`ss_...`) receive `403`. OAuth tokens are sealed with
  `internal/crypto/envelope` (`PLATFORM_DOCSYNC_AWS_KMS_KEY_ID` /
  `PLATFORM_DOCSYNC_ENCRYPTION_KEY`) bound to
  `{organization_id, "docsync-user-oauth", owner_user_id + ":" + connection_id, generation}`.
- **Durable work & lifecycle:** Heavy folder/database backfills and Drive
  `changes.list` sweeps run on Temporal task queue `platform-docsync` (using
  `SignalWithStartWorkflow` with `docsync-dirty` so mid-run webhooks trigger a
  follow-up scan). `docsync-reconcile` runs every 15 minutes in
  `maintenance.Scheduler` (6-day Drive `changes.watch` renewal + fallback sync),
  and `docsync-cleanup` runs hourly as a Temporal schedule to record R2
  deletion-ledger entries, hard-delete orphaned rows, purge R2 overflow blobs,
  stop watches, and revoke external OAuth tokens when a member leaves or an
  account/workspace is deleted.

