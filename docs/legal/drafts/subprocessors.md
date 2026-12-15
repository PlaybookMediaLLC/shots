# Subprocessors (draft)

> **DRAFT — requires counsel review.** Not legal advice. Do not publish. Shots has no subprocessor
> page today. Updated for AI & capture subprocessor audit (2026-12-14).

## Summary

- This page lists the companies that process personal data for Shots.
- We give `[[NOTICE PERIOD]]` days of notice before we add or replace a subprocessor.
- A customer can subscribe to notices and can object under the
  [Data Processing Addendum](data-processing-addendum.md).
- Rows marked `[[CONFIRM]]` need a check of the live configuration or the vendor contract.
- Counsel confirms the contracting entity of each vendor. It can differ by region.

## Why this page is needed

1. The DPA gives customers a right to know and to object to subprocessors.
2. The live Security page lists ten providers. It omits Stripe, Google AdSense, and the AI model
   providers behind OpenRouter.

---

## Proposed text

**Subprocessors**

Last changed `[[DATE]]`.

### Infrastructure and service providers

| Subprocessor                            | What it does for Shots                                    | Personal data it receives                                       | Location                    | DPA           |
| --------------------------------------- | --------------------------------------------------------- | --------------------------------------------------------------- | --------------------------- | ------------- |
| DigitalOcean, LLC                       | Hosts the web application and the backend                                                     | All data that the service processes                                                                              | United States (New York)         | `[[CONFIRM]]` |
| PlanetScale, Inc.                       | Runs the main PostgreSQL database and its backups                                             | All stored account and workspace data                                                                            | `[[REGION: PlanetScale]]`        | `[[CONFIRM]]` |
| Cloudflare, Inc.                        | Stores files (R2), renders designs, and runs authenticated product capture (Browser Rendering) | Uploaded files, rendered images, design content, authenticated customer app pages and capture cookies            | `[[REGION: Cloudflare]]`         | `[[CONFIRM]]` |
| Upstash, Inc.                           | Runs Redis for rate limits, usage meters, and caches                                          | Hashed client addresses, workspace IDs, usage counts                                                             | `[[REGION: Upstash]]`            | `[[CONFIRM]]` |
| Temporal Technologies, Inc.             | Runs scheduled publishing, onboarding, capture, and maintenance workflows                     | Record IDs and workflow state                                                                                    | United States (AWS US East)      | `[[CONFIRM]]` |
| Resend, Inc.                            | Sends account, invitation, and announcement email; receives inbound capture auth email        | Email addresses, names, message content, capture verification emails                                             | `[[REGION: Resend]]`             | `[[CONFIRM]]` |
| Stripe, Inc.                            | Takes payments and runs the billing portal                                                    | Billing contact, payment method, plan, invoices                                                                  | `[[REGION: Stripe]]`             | `[[CONFIRM]]` |
| OpenRouter, Inc.                        | Routes AI text, image, and audio requests with `data_collection: deny` and `zdr: true`        | Prompts, workspace context, website text, canvas/capture images, voice/video audio for transcription             | `[[REGION: OpenRouter]]`         | `[[CONFIRM]]` |
| Anthropic, PBC (through OpenRouter)     | Runs the default text and vision models (ZDR endpoints)                                       | Prompts, workspace context, website text, screenshots/canvas images                                              | `[[REGION: Anthropic]]`          | `[[CONFIRM]]` |
| Google LLC (through OpenRouter)         | Runs the default image generation and Gemini audio transcription models (ZDR endpoints)       | Image prompts, reference images, audio recordings for transcription                                              | `[[REGION: Google]]`             | `[[CONFIRM]]` |
| Thesys (OpenUI Autofix)                 | Repairs malformed OpenUI structured output syntax when enabled (bypassed for BYOK workspaces) | OpenUI schema, validation errors, and malformed OpenUI block only (excludes raw user prompt text)                | `[[REGION: Thesys]]`             | `[[CONFIRM]]` |
| Exa Labs, Inc.                          | Runs optional product and market enrichment searches during workspace onboarding              | Product name, website domain, and public URLs                                                                    | `[[REGION: Exa]]`                | `[[CONFIRM]]` |
| Browserbase, Inc.                       | Optional enterprise authenticated product capture browser runtime (`logSession: false`)       | Authenticated customer application pages, capture cookies, and persistent browser contexts when enabled          | `[[REGION: Browserbase]]`        | `[[CONFIRM]]` |
| External Capture Agent Sidecar          | Optional authenticated browser navigation sidecar (`PLATFORM_CAPTURE_AGENT_URL`, HTTPS/HMAC)  | Decrypted customer capture session state, access headers, and target application pages when enabled              | `[[REGION: Capture Sidecar]]`    | `[[CONFIRM]]` |
| PostHog, Inc.                           | Product analytics                                                                             | Pseudonymous ID, page views, clicks, product events, IP address                                                  | United States                    | `[[CONFIRM]]` |
| Axiom, Inc.                             | OpenTelemetry trace and metrics observability (`OTEL_EXPORTER_OTLP_*`)                        | Service traces, span attributes, request IDs, and operational metrics                                            | `[[REGION: Axiom]]`              | `[[CONFIRM]]` |
| Functional Software, Inc. (Sentry)      | Application error tracking and crash diagnostics (`PLATFORM_SENTRY_DSN`)                      | Error stack traces, request metadata, and diagnostic context                                                     | `[[REGION: Sentry]]`             | `[[CONFIRM]]` |
| Microlink                               | Captures public screenshots and reads link previews                                           | The public web addresses that you submit                                                                         | `[[REGION: Microlink]]`          | `[[CONFIRM]]` |
| Infisical, Inc.                         | Stores deployment secrets                                                                     | Service credentials. No customer personal data is expected.                                                      | `[[REGION: Infisical]]`          | `[[CONFIRM]]` |
| `[[CONFIRM: support mailbox provider]]` | Receives email to our support address                                                         | Email content and contact details                                                                                | `[[REGION]]`                     | `[[CONFIRM]]` |

### Independent third parties on our website

These companies act as independent controllers. They are not our subprocessors.

| Company              | Where                     | What they receive                  |
| -------------------- | ------------------------- | ---------------------------------- |
| Google LLC (AdSense) | Public content pages only | Cookies, IP address, pages visited |

### Files that your browser downloads from third parties

Your browser downloads these files directly. The provider receives your IP address and a standard
file request. It does not receive your files.

| Provider                        | When                                                     |
| ------------------------------- | -------------------------------------------------------- |
| Hugging Face                    | First use of browser-local background removal            |
| unpkg                           | First browser video export or video compression          |
| jsDelivr                        | First use of browser-local OCR redaction scan (WASM)     |
| Tesseract CDN (`projectnaptha`) | First use of browser-local OCR redaction scan (tessdata) |
| Google Fonts                    | When the editor shows a Google font                      |

⚑ Product change P14 can remove these rows by serving the files from our own domain.

### Services that you connect

When you connect one of these services, we send it the content that you choose. Each one is your
choice and follows its own terms. They are not our subprocessors.

- Social networks: X, Instagram, Facebook (for Instagram), and LinkedIn.
- Delivery: Slack, Notion, and Figma.
- Store uploads: App Store Connect and Google Play.
- Source intake: GitHub.
- Audit log destinations: Splunk, Datadog, or your own endpoint.

### Change notices

1. To get notices, email `[[PRIVACY EMAIL]]` with the subject "Subprocessor notices", or
   `[[SUBSCRIBE MECHANISM]]`.
2. We email subscribers at least `[[NOTICE PERIOD]]` days before a new subprocessor starts.
3. In an emergency, for example a provider outage, we can make a change at once. We then send
   notice as soon as we can.
4. Each change appears in the table below.

| Date       | Change                     |
| ---------- | -------------------------- |
| `[[DATE]]` | First version of this page |
