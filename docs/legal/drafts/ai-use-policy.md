# AI Use Policy (draft)

> **DRAFT — requires counsel review.** Not legal advice. Do not publish. Shots has no AI policy
> today. Updated for AI privacy, ZDR, BYOK, and control audit (2026-12-14).

## Summary

- Shots uses AI to read releases and websites, draft posts, make visuals, edit designs, and write
  captions.
- AI requests go to model providers through OpenRouter.
- AI never approves or publishes a post. A teammate approves each post.
- You review AI output before you publish it, and you label it where a law or a platform requires.
- A workspace owner or admin can turn off AI features.

## What the code does today

| Topic                 | Behavior in code                                                                                                                                           |
| --------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Providers             | OpenRouter (default Anthropic text/vision, Google Gemini image & audio transcription); optional Thesys OpenUI Autofix; optional Exa onboarding enrichment. |
| ZDR & no-training     | OpenRouter requests send `data_collection: deny` and `zdr: true` across text, image, and audio transcription calls.                                        |
| BYOK routing          | Workspaces may supply an OpenRouter API key encrypted at rest (`PLATFORM_AI_KEY_ENCRYPTION_KEY`); BYOK calls bypass external Thesys Autofix.               |
| Inputs                | Prompts, workspace context, release sources, website text, canvas/capture images, and voice/video audio submitted for transcription.                       |
| Storage               | AI conversations, assistant threads, and step summaries stay in the workspace and are purged on workspace deletion.                                        |
| Approval              | Publishing requires an approved variant. AI tools, voice commands, and MCP agents can draft or submit for review but can never approve or publish.         |
| Off switch            | Workspace `aiAgentEnabled` setting turns off AI features across web routes, Go background workflows, voice AI, capture AI, and MCP tools.                  |
| Untrusted sources     | Release text, website scrapes, and client page context are fenced as untrusted data outside system prompts.                                                |
| Autonomous publishing | Not built (RFC 044 is not started).                                                                                                                        |
| Output labels         | None in the product yet (P13).                                                                                                                             |

---

## Proposed text

**AI Use Policy**

Version `[[VERSION]]`. Effective `[[EFFECTIVE DATE]]`.

This policy is part of the [Terms of Service](terms-of-service.md).

### 1. What AI does in Shots

AI features can:

- turn a release, a changelog, or your website into a product profile and a launch brief;
- propose a campaign plan and draft posts for each channel;
- create and critique visuals and backgrounds;
- edit a design in the editor when you ask;
- write captions and alt text.

### 2. Where your data goes

1. AI features send your prompt and the context that the feature needs to OpenRouter with
   `data_collection: deny` and Zero Data Retention (`zdr: true`) enabled across text, image, and
   audio transcription requests. OpenRouter routes each request to a ZDR-eligible model provider
   (Anthropic for default text/vision models; Google Gemini for default image generation and audio
   transcription). See the [subprocessor list](subprocessors.md).
2. The context can include brand data, release notes, text from websites that you ask us to read,
   images of your canvas, drafts, or product captures, and audio recordings submitted for
   transcription.
3. **Bring Your Own Key (BYOK):** If your workspace configures its own OpenRouter API key, Shots
   encrypts that key at rest using dedicated AI key encryption (`PLATFORM_AI_KEY_ENCRYPTION_KEY`)
   and routes eligible workspace requests through your key under your OpenRouter account terms.
   Workspaces using BYOK bypass external Thesys OpenUI Autofix.
4. **OpenUI Autofix (Thesys):** For platform-billed interactive UI replies when OpenUI Autofix is
   configured, Shots may send malformed OpenUI output and schema metadata to Thesys to repair
   syntax errors. BYOK workspaces are excluded from external Autofix.
5. **Onboarding enrichment (Exa):** During workspace onboarding (when AI features are enabled),
   Shots may send your product name, domain, and public website URL to Exa to gather public product
   and market context.
6. We do not use your content to train AI models. `[[COUNSEL: confirm the OpenRouter ZDR, Anthropic, Google, Thesys, and Exa DPAs and retention terms, and state them here.]]`

### 3. Human control

1. AI does not approve, schedule, or publish a post on its own. Every AI surface — including the
   web assistant, background release automation, voice commands, and connected MCP agents — is
   blocked from approval and publication; a human teammate with the `release:approve` permission
   must approve each post.
2. A workspace owner or admin can turn off AI features (`aiAgentEnabled`) in workspace settings.
   Turning AI off stops web AI endpoints, Go automation/onboarding/capture/voice AI workflows, and
   connected MCP agent tools.
3. If we add features that act with less human review, we will update this policy and the Terms
   first, and we will make those features opt-in.

### 4. Your responsibilities

1. Check AI output for accuracy before you use it. AI can state wrong facts, misquote sources, or
   show a product feature that does not exist.
2. Make sure that AI output does not infringe the rights of others.
3. Label AI-generated or AI-altered content where a law or a platform requires it. ⚑ Product change
   P13 adds labels in the product.
4. Do not use AI features to create content that the [Acceptable Use Policy](acceptable-use-policy.md)
   prohibits.
5. Do not try to make the AI ignore its instructions or reveal other workspaces' data.

### 5. Ownership

As between you and us, you own the AI output that you create in Shots, to the extent the law allows.
Other users can receive similar output.

### 6. Credits

AI features use AI credits from your plan. The [pricing page](https://shots.playbookmedia.io/pricing)
shows the allowances.

### 7. Report a problem

Report harmful or wrong AI output to `[[SUPPORT EMAIL]]`.
