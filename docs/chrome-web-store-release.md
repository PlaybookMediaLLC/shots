# Chrome Web Store Release (Shots Capture & Clipper)

- **Chrome Web Store Item ID:** `khiigfbpdhligijbdilacjielpgjamod`
- **Keyless OIDC CI/CD:** `.github/workflows/publish-chrome-extension.yml` +
  `clients/integrations/browser-clipper/scripts/publish-cws.ts` using the
  `main`-only `chrome-web-store` GitHub environment (zero static keys or OAuth tokens).
- **Release process:** Bump `"version"` in
  `clients/integrations/browser-clipper/package.json` and merge to `main`. CI
  automatically builds, verifies, uploads, and submits the new version (and
  cleanly skips unchanged versions).
