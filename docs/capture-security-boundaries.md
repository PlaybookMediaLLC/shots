# Authenticated Capture Security Boundaries & Docs Auto-Refresh

This document records the explicit trust boundaries for Shots' authenticated capture runtimes, AWS KMS envelope encryption, and downstream changelog/documentation webhook refresh flows.

## 1. Browser Runtime Trust Boundaries

| Runtime | Isolation & Network Boundary | Best Used For |
| --- | --- | --- |
| **Browserbase (Default)** | Dedicated per-session isolated cloud VM with encrypted persistent **Browserbase Contexts**. Capture jobs open with `PersistContext: false` for safe concurrent read-only fan-out up to workspace concurrency limits; only auth/vault recovery acquires an exclusive `write:vault:*` lease with `PersistContext: true`. | Staging & production SaaS apps behind Cloudflare WAF, Datadog/Clerk/Auth0 login flows, and ephemeral PR preview environments. |
| **Cloudflare Browser Run** | Edge headless Chrome reached via CDP. Note the `[::1]` loopback proxy trust boundary: Cloudflare Browser Run executes inside Cloudflare's managed edge sandbox and enforces origin-scoped CDP request interception (`Fetch.enable`) plus host allowlists (`target.Hosts`). It does not persist OS-level browser profiles between invocations. | Lightweight public or short-lived edge captures when Browserbase is not configured. |
| **Outbound-Only Private VPC Runner (`shots-runner`)** | Customer-hosted Docker/Kubernetes worker (`ghcr.io/playbookmediallc/shots-runner`) that polls a dedicated tenant Temporal task queue (`platform-capture-private:<org>:<id>`) over outbound HTTPS only (zero inbound firewall ports). Executes Chromium behind a dial-time air-gap proxy restricted strictly to `SHOTS_RUNNER_ALLOWED_HOSTS` / CIDRs, receives **zero** test-account credentials or KMS keys, and uploads PNGs directly to a write-once presigned HTTPS R2 URL. | Firewalled staging clusters, VPN-only admin panels, and strict zero-egress enterprise networks. |

## 2. AWS KMS Envelope Encryption & Tenant Isolation

- **Session state, Vault credentials, Bootstrap secrets, and Origin-Scoped Access Headers** are sealed via AWS KMS `GenerateDataKey` + AES-256-GCM (`server/internal/capture/sessionstate`) with tenant-bound Authenticated Associated Data (AAD): `organizationId`, `connectionId`, `environment`, `generation`, and `purpose`.
- **BYOK (Bring Your Own Key):** Workspaces may configure a tenant-owned AWS KMS Key ARN/alias per connection (`kmsKeyId`). Revoking the KMS key policy immediately renders stored sessions and credentials undecryptable.
- **Cross-origin header & secret safety:** Origin-scoped headers (such as `x-vercel-protection-bypass`, `CF-Access-Client-Id`, or `X-Shots-Verify`) are injected via CDP `Fetch.requestPaused` strictly when the target hostname matches `targetHosts` and stripped from every third-party request.
- **Webhook & frontend source secrets** use tenant-scoped v2 AES-GCM AAD (`shots-tenant-secret-v2:<orgId>:<purpose>`) with seamless backward decryption for legacy v1 records.

## 3. Automated Documentation & Changelog Screenshot Refresh

Shots emits signed outbound webhooks (`X-Shots-Signature`, `X-Shots-Event`) whenever verified product screenshots or approved release kits are published, enabling automated PRs to refresh Mintlify, Docusaurus, ReadMe, or Ferndesk documentation repositories:

- **`capture.updated`**: Emitted on every canonical committed `SurfaceCapture` with `{ captureJobId, surfaceId, assetId, observedSha }`.
- **`release_kit.approved`**: Emitted when a workspace approves a full release kit.
- **`capture.intervention_requested`**: Emitted when unattended vault/bootstrap/email auth cannot recover a session and human Live View sign-in is required (paired with interactive Slack Block Kit alerts).

### Example GitHub Action / Webhook Consumer

1. Subscribe an HTTPS endpoint to `capture.updated` under **Settings → Webhooks**.
2. Verify `X-Shots-Signature` with your workspace webhook secret.
3. Call `POST /api/v1/assets/{assetId}/download-url` with an `artifact:read` API key to fetch the verified, PII-free PNG.
4. Open a pull request in your docs repository replacing the matching screenshot path and referencing `observedSha`.
