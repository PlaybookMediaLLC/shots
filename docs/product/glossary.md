# Shots Product Glossary

This document is the canonical 1-to-1 vocabulary contract for user-facing copy across Shots (`clients/apps/web`). Every label, heading, button, toast, error message, and pre-filled assistant prompt must follow these mappings so no two distinct product concepts share the same ambiguous English noun or verb.

## 1. Canonical 1-to-1 Noun Map

| Concept | Canonical UI Term | Never Use in UI Copy | Canonical Location |
| --- | --- | --- | --- |
| Signed-in human user | **Account** | `Profile` | Account menu → `/settings/account` |
| Theme, clock format, navigation density | **Appearance** | `Preferences` (reserved for publishing preferences) | Account menu → `/settings/appearance` |
| Company product positioning & claims | **Product brief** (or **Product**) | `Profile`, `Product profile`, `Surface` | `/settings/product` |
| Website URL captured for campaigns | **Product page** | `Surface`, `Product surface`, `Surface slug` | `/settings/product-pages` |
| Social posting brand / channel group | **Publishing profile** (or **Profile** strictly inside Publish context) | `Social set`, `social set` | `/settings/publishing-brands` |
| Reusable visual identity (logos, colours, fonts) | **Visual brand kit** (under **Brand**) | Read-only Settings redirect | `/library?view=brand` (inline create, edit, delete) |
| AI writing tone & copy guidelines | **Brand voice** | Bare `Voice` (collides with Voice memos) | `/settings/brand-kit` (per-profile override labeled explicitly) |
| Audio dictation & recorded voice notes | **Voice memos** / **Voice notes** | Bare `Voice` | `/create/voice`, `/settings/voice-notes` |
| Shareable URL for a rendered design | **Share link** (`Create share link` → `Link ready`) | `Publish link`, `Publishing…`, `Published`, `Publishes this design` | Editor header → **Share** (`ShareDialog`) |
| Creating or scheduling a social media post | **Publish** / **Post** | Conflating with share links | Editor header → **Publish**, `/publish` |
| Saving a rendered export to the team asset library | **Save to Library** (toast: **Saved to Library**) | `Save to workspace`, `Saved to workspace` (for rendered exports) | Editor **Export** panel, Link preview studio (`SaveToWorkspaceButton`) |
| Team collection of projects and saved exports | **Library** | Ambiguous `Recent` destination | `/library` |
| AI assistant area / workflow slot | **AI assistant area** / **feature** | `surface`, `assistant surface` | `/settings/ai-models`, `lib/ai/models/tiers.ts` |

## 2. Output Verb Separation

Every output action in Screenshot Studio and neighboring editors maps to one unmistakable verb:

| User Intent | Canonical Verb / Label | Notes |
| --- | --- | --- |
| Generate a shareable URL, embed code, or Slack/Notion/Figma handoff | **Share** → **Create share link** → **Link ready** | Never uses the word `Publish` or `Published`. |
| Turn the design into a social media post draft | **Publish** (or **Use in post**) | Reserves `Publish` exclusively for social posting. |
| Download an image/video file to disk | **Export** | Still images, PDF, GIF, MP4, WebM. |
| Keep a rendered export in the team asset library | **Save to Library** → **Saved to Library** | Opens `/library?view=assets` from the toast action. |
| Persist editable project state in the cloud | Quiet autosave status (`Saved` / `Saving…` / `Local draft`) | Distinct from saving a flattened export to Library. |

## 3. Single Editable Home for Brand

- **Visual brand kits** live at `/library?view=brand` (promoted to the shared bottom rail as **Brand**).
- Workspace owners and admins create, edit, and delete visual brand kits **inline** via `BrandKitDialog` with zero read-only `Library → Settings` bounce.
- Secondary links from **Brand** point clearly to **Brand settings** (`/settings/brand-kit`, for brand voice and advanced brand settings) and **Product brief** (`/settings/product`) without redirect loops.

## 4. Forbidden Internal & Infrastructure Terms

Never render internal tool identifiers, backend entity names, or raw infrastructure jargon in user-facing UI copy, error messages, or pre-filled assistant prompts:

| Forbidden Term | Why It Leaks | Plain-English Replacement |
| --- | --- | --- |
| `inspectWorkspaceSetup` | Internal AI tool identifier | `"Review my workspace setup, tell me what is still missing..."` |
| `social set` | Internal database/API entity (`SocialSet`) | `publishing profile` |
| `surface` / `surface slug` | Internal model/product-page term (`ProductSurface`) | `product page` / `product` / `AI assistant area` / `feature` |
| `product profile` | Collides with human Account and Publishing profile | `product brief` |
| `enrichment` / `Event enrichment` / `Enriching your profile` | Internal pipeline jargon | `Release details are still loading` / `Setting up your product brief` |
| `Publish link` / `Publishes this design` | Collides with social `Publish` | `Create share link` / `Creates a shareable link to this design` |
| `Save to workspace` (for Library exports) | Ambiguous vs editable project autosave | `Save to Library` |
| `Worker inactive` / `H.264/AAC` | Internal worker/codec status | Plain-English video processing status |
| Unexplained `BYOK` / `AES-256-GCM` | Crypto/infra acronym jargon | `Use your own OpenRouter key` / `encrypted and hidden after saving` |

> **Note on API/internal identifiers:** Backend schemas, tRPC procedure names, REST paths (e.g. `/api/v1/social-sets`), and TypeScript internal types remain unchanged for backwards compatibility. Only user-facing copy, visible prompts, error messages, and UI labels are governed by this glossary.

## 5. Automated Enforcement

- Unit regression suite: [`clients/apps/web/test/vocabulary-glossary.test.ts`](../../clients/apps/web/test/vocabulary-glossary.test.ts) validates canonical labels and asserts zero forbidden internal terms across core UI components, prompts, workflow messages, AI model tier descriptions, and navigation registries.
- Related Milestone 4 work items following this glossary:
  - `UX-2` (`#810`): Glossary contract, `AccountMenu`, `ShareDialog`, `SaveToWorkspaceButton`, `WorkspaceReadinessCard`, `workflow-ui`, `tiers.ts`, `CopilotLaunchers`, `BrandAssets`.
  - `UX-8` (`#816`): `OnboardingProgressCard` plain copy (`Setting up your product brief` / `Product brief ready`).
  - `UX-10` (`#818`): Settings plain-English copy (`settings-sections.ts`, `PublishingPreferencesSettings`, `WorkspaceAiModelsSettings`).
  - `UX-11` (`#819`): Repo-wide CI Simplicity Guardrails enforcing this glossary across all surfaces.
