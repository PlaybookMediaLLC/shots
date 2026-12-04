# Privacy Policy — Shots Capture & Clipper

**Last updated:** 2026-12-04  
**Publisher:** PlaybookMedia LLC

## Core Principles

1. **User-triggered only.** Shots Capture & Clipper never runs background scraping, never injects persistent content scripts on webpages, never uses `webRequest`, and never reads or transmits cookies or session tokens from third-party websites.
2. **Local-first by default.** Markdown export, Obsidian handoff, local PNG download, and the Voice DNA sample tray work entirely inside your browser with no Shots account and zero outbound network requests.
3. **Explicit workspace transmission.** Data is sent to your configured Shots workspace (`https://shots.playbookmedia.io` or a self-hosted HTTPS origin you explicitly authorize) **only** when you click a Shots action (such as **Save to Swipe File**, **Open in Shots Studio**, or **Upload & Review in Release**).
4. **Pre-upload redaction.** When you draw redaction boxes on a captured screenshot, those boxes are permanently painted onto the PNG pixels locally before any upload begins. Unredacted bytes are never uploaded.
5. **Local credential storage.** Your optional Shots workspace API key is stored only in `browser.storage.local` on your device and is sent exclusively in the `X-API-Key` header to your configured Shots origin with `redirect: 'error'`.
6. **No analytics, ads, or third-party trackers.** The extension contains zero telemetry SDKs, zero advertising libraries, and sells no user data.

## Contact

Questions or security reports: team@playbookmedia.io
