# Shots Capture & Clipper

User-triggered Manifest V3 browser extension (Chrome, Arc, Brave, and Firefox) built with [WXT](https://wxt.dev) for clean web & social clipping and authenticated product screenshot capture into Shots.

## What It Does

1. **Clean Web & Social Clipping (Free Local Mode + Shots Swipe File)**
   - Extracts visible posts, self-threads, quote posts, and long-form articles on X (resolving `t.co` display links and preserving emoji/structure), plus clean posts and articles on LinkedIn, Bluesky, Hacker News, Reddit, GitHub Releases, and web pages.
   - **Works with zero account:** Copy clean Markdown, download `.md` with YAML frontmatter, or hand off directly to Obsidian (`obsidian://new`).
   - **Connected to Shots:** Save directly to your workspace **Swipe File** (`POST /api/v1/swipe-items`) with author handle, platform, tags, and Social Set routing, draft in Publish (`/publish?new=`), or repurpose any public URL (`/publish?repurpose=`).

2. **Authenticated Product Screenshot Capture (Studio & Release Kits)**
   - Capture private staging or production SaaS screens straight from your signed-in tab via **Capture Viewport** or **Pick UI Element** (hover-to-highlight + exact DPR-aware crop).
   - **Pre-upload redaction:** Drag across the preview to bake opaque black redaction boxes into the PNG bytes before anything leaves the browser.
   - Uploads directly via Shots' signed asset pipeline (`POST /api/v1/assets/upload-url` → `PUT` → `POST /api/v1/assets/{assetId}/complete`) and opens **Shots Studio** (`/editor?asset=`) or **Release Evidence review** (`/releases/<id>?attachAssetId=`) under your signed-in human session.

3. **Voice DNA Sample Tray & Context Menus**
   - Right-click any page or selection to save to Swipe File, copy clean Markdown, add to your local **Voice DNA Sample Tray** (up to 20 curated posts), or capture a screenshot.
   - Export samples locally (`.md` / `.json`) or open Shots Writing Assistant with a sample prefilled for review.

## Privacy & Safety Design

- **Zero background scraping or cookie/session replay.** No `webRequest` permission, no background `content_scripts`, no alarms, and no auto-posting or auto-replying.
- **Scoped API keys.** Uses a workspace API key (`X-API-Key`) stored only in local browser storage, with strict HTTPS origin validation (`http://localhost` allowed for local development) and `redirect: 'error'`.
  - `draft:write` — save to Swipe File
  - `artifact:read` — list Social Sets and Releases
  - `upload:sign` + `asset:write` — upload authenticated screenshots
- **Human authority preserved.** Retaining release evidence, publishing drafts, and importing Voice DNA samples always happen inside your signed-in Shots browser session.

See [PRIVACY.md](PRIVACY.md) and [store/Permission_justification.txt](store/Permission_justification.txt) for store review details.

## Development & Packaging

```bash
cd clients/integrations/browser-clipper
npm ci
npm run typecheck
npm test
npm run build          # Chrome / Arc / Brave MV3 -> .output/chrome-mv3/
npm run build:firefox  # Firefox MV3 -> .output/firefox-mv3/
npm run zip            # Chrome Web Store archive -> .output/shots-browser-clipper-*-chrome.zip
npm run zip:firefox    # Firefox AMO archive -> .output/shots-browser-clipper-*-firefox.zip
```

### Load Unpacked (Chrome / Arc / Brave)

1. Run `npm run build` in `clients/integrations/browser-clipper`.
2. Open `chrome://extensions` and enable **Developer mode**.
3. Click **Load unpacked** and select `clients/integrations/browser-clipper/.output/chrome-mv3`.
4. Optional: create a workspace API key in Shots under **Settings → Agents & API keys** and click **Save & Verify Key** in the extension Settings panel.

## Chrome Web Store CI/CD Release

Chrome Web Store publishing is automated by [.github/workflows/publish-chrome-extension.yml](../../../.github/workflows/publish-chrome-extension.yml) and [scripts/publish-cws.ts](scripts/publish-cws.ts) using the Chrome Web Store API v2 with keyless Google Cloud Workload Identity Federation (`sa-chrome-webstore@shots-founder-hub-prod.iam.gserviceaccount.com`):

- **Pull requests** touching `clients/integrations/browser-clipper/**` run `typecheck`, `test`, `zip`, and version/archive integrity checks.
- **Pushes to `main`** touching `clients/integrations/browser-clipper/**` check the live item status via `:fetchStatus`, skip cleanly if the current `package.json` version is already published or pending review, and otherwise upload `.output/shots-browser-clipper-<version>-chrome.zip` and submit it for review (`DEFAULT_PUBLISH`).
- **Manual runs (`workflow_dispatch` on `main`)** support `check` (status dry-run), `upload-only` (draft upload), `publish`, and `staged-publish`.
- **Releasing a new version:** bump `version` in `clients/integrations/browser-clipper/package.json` (1–4 dot-separated integers) and merge to `main`.
- **GitHub environment:** `chrome-web-store` (restricted to `main`) stores `CHROME_WEBSTORE_PUBLISHER_ID` and `CHROME_WEBSTORE_ITEM_ID` as environment variables; no static OAuth tokens or service account keys are stored.
