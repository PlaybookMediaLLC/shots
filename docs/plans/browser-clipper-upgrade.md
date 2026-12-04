# Shots Browser Capture & Clipper Upgrade Plan

**Status:** Active implementation  
**Owner:** `clients/integrations/browser-clipper` (with scoped deep-link glue in `clients/apps/web`)  
**Framework:** [WXT](https://wxt.dev) (Vite + React 19 + TypeScript + Manifest V3 for Chrome/Arc/Brave & Firefox)

## Product Objective

Evolve `clients/integrations/browser-clipper` into **Shots Capture & Clipper** — a clean-room, user-triggered Manifest V3 extension serving both of Shots' active tracks:

1. **Free local-first PLG & Audience Growth / Founder Hub:** Clean visible-DOM clipping to Markdown, YAML frontmatter, and Obsidian across X, LinkedIn, Bluesky, Hacker News, Reddit, GitHub Releases, and web articles (zero account required), plus 1-click handoff to Shots **Swipe File**, **Voice DNA sample tray**, and **URL Repurpose**.
2. **B2B Release Readiness bridge ([RFC 007](../rfcs/007-authenticated-product-capture.md)):** User-triggered **authenticated product screenshot capture** (viewport or picked DOM element, with pre-upload client-side redaction boxes) from the user's already-logged-in SaaS tab straight into Shots Assets, Shots Studio (`/editor?asset=`), and Release Evidence review (`/releases/[id]?attachAssetId=`).

## Non-Negotiable Security, Compliance & Licensing Invariants

- **Clean-room IP:** 100% PlaybookMedia-authored code. No code copied from `PlaybookMediaLLC/XClipper` (PolyForm Noncommercial 1.0.0).
- **Zero background scraping or session replay:** User-triggered only (`activeTab`, `scripting`, `storage`, `contextMenus`, `downloads`). Never request `webRequest`, never intercept cookies or third-party session auth headers, never run background polling/alarms, and never auto-post or auto-reply.
- **Least-privilege API keys:** Uses workspace API keys in `X-API-Key` with explicit HTTPS origin validation (`https://`, or `http://localhost` / `http://127.0.0.1` for local dev), `redirect: 'error'`, and optional host permissions for self-hosted origins.
- **Human authority preserved ([RFC 003](../rfcs/003-claim-evidence-and-verification.md)):** `POST /api/v1/releases/{id}/evidence` stays `memberAccess` (human browser session only). Extension screenshot captures upload as tenant assets (`upload:sign` + `asset:write`) and open Shots's Release Evidence review form with the asset pre-selected so a signed-in member reviews and retains it explicitly.

## Phased Delivery

### Phase 1 — WXT Foundation, Multi-Site Clean Extractors & Local PLG Export
- Scaffold WXT (`wxt` + `@wxt-dev/module-react` + `zod` + `vitest` + `jsdom`) targeting both Chrome MV3 and Firefox MV3 (`build`, `build:firefox`, `zip`, `zip:firefox`).
- Pure, fixture-tested DOM extractors:
  - X / Twitter (`x.com`, `twitter.com`): single visible post, visible same-author thread, quote tweet, resolved display URLs, author handle, timestamp, images, and clean Markdown.
  - Generic / multi-platform (`linkedin.com`, `bsky.app`, `news.ycombinator.com`, `reddit.com`, `github.com`, articles/changelogs): highlighted selection, structured post/article body, OpenGraph metadata, and clean Markdown.
- Deterministic Markdown + YAML frontmatter renderer and Obsidian `obsidian://new` URI builder.
- Full Shots API wiring using existing endpoints:
  - `GET /api/v1/auth/me` (verify key, display workspace & granted scopes)
  - `GET /api/v1/social-sets` (optional destination social set)
  - `POST /api/v1/swipe-items` (populate `title`, `content`, `authorHandle`, `platform`, `sourceUrl`, `socialSetId`, `tags`)

### Phase 2 — Authenticated Product Screenshot Capture & Pre-Upload Redaction
- Two user-triggered capture modes:
  - **Visible viewport** (`captureVisibleTab`)
  - **Pick element / region** (temporary in-page overlay highlights hovered element; click captures exact bounding box cropped on offscreen canvas at device pixel ratio)
- In-popup preview with client-side **draw-to-redact boxes** (solid black redaction bars baked into PNG bytes before upload).
- Direct signed upload via existing asset endpoints:
  1. `POST /api/v1/assets/upload-url` (`upload:sign`)
  2. `PUT <uploadUrl>` (`Content-Type: image/png`, `If-None-Match: *`)
  3. `POST /api/v1/assets/{assetId}/complete` (`asset:write`)
- Destination handoffs:
  - **Open in Shots Studio:** `/editor?asset=<assetId>` (reuses existing `WorkspaceAssetLoader`)
  - **Attach to Release Evidence:** list releases via `GET /api/v1/releases` (`artifact:read`), then open `/releases/<releaseId>?attachAssetId=<assetId>&attachSourceUrl=<url>` for human review.

### Phase 3 — Growth Loops (Context Menus, Voice DNA Tray & URL Repurpose)
- MV3 `contextMenus` (user-triggered):
  - *Clip to Shots Swipe File*
  - *Copy clean Markdown*
  - *Add to Shots Voice DNA Tray*
  - *Capture visible screenshot to Shots*
- **Voice DNA sample tray:** Local tray (`chrome.storage.local`) to curate up to 20 clean posts/snippets as the founder browses, export as Markdown/JSON, or open Shots's Writing Assistant (`/settings/publishing-brands/<id>/writing-assistant?sample=...`) to import into Voice DNA.
- **1-click URL Repurpose:** Open Shots Publish with `?repurpose=<url>` to launch the SSRF-safe URL Repurposer inside the user's authenticated session.

### Phase 4 — Web Deep-Links, Catalog Card, Packaging & CI
- Web app deep-link support (preserving all `memberAccess` / `organizationAccess` invariants):
  - Release Evidence form (`/releases/[releaseId]?attachAssetId=&attachSourceUrl=`) pre-selects `ASSET` kind and uploaded asset for human confirmation.
  - Writing Assistant (`/settings/publishing-brands/[id]/writing-assistant?sample=`) prefills the new writing sample textarea for human review/submission.
  - Publish (`/publish?repurpose=`) opens a safe URL-repurpose confirmation screen calling `POST /api/v1/content-drafts/repurpose-url`.
- Add **Browser Capture & Clipper** entry to `clients/apps/web/components/settings/IntegrationCatalog.tsx`.
- Chrome Web Store & Firefox packaging (`dist/chrome.zip`, `dist/firefox.zip`), `PRIVACY.md`, `store/Permission_justification.txt`, and CI checks in `.github/workflows/ci.yml`.
