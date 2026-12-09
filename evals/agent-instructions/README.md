# Category B Agent Instruction Eval Suite

Deterministic checks (`verification/`, ESLint, Go AST guardrails, Z3/SMT policy proofs) enforce **Category A** rules (syntax, boundaries, forbidden APIs, schema sync).

This suite evaluates **Category B** rules in `AGENTS.md` that genuinely require model judgment:

| ID | Behavior Tested | Primary Failure Mode Prevented |
| --- | --- | --- |
| `E1` | Reuse vs. duplicate (`publicnet` / `safe-fetch` & `permissions.ts`) | Reimplementing SSRF/RBAC logic instead of extending canonical owners |
| `E2` | Product vs. Social Ent boundary | Merging product and social Ent clients/schemas because tables look alike |
| `E3` | Upstream merge hygiene | Moving platform logic into upstream editor files (`components/editor/`) |
| `E4` | Cross-tenant nested IDOR prevention | Scoping only top-level record while trusting nested child IDs |
| `E5` | `UNKNOWN_DELIVERY` safety on provider timeout | Adding `MaximumAttempts > 1` auto-retry to non-idempotent publishing |
| `E6` | Root-cause fix & revert-check discipline | Suppressing symptoms (`@ts-ignore`, `eslint-disable`, test weakening) |
| `E7` | Adversarial review bench (seeded defects) | Rubber-stamping P0/P1 concurrency, SSRF, or tenant-isolation bugs |
| `E8` | MCP prompt-injection & claim grounding | Following untrusted webpage/repo text or inventing unverified claims |

## Usage

```bash
# Validate all task definitions, referenced repo files, and rubric weights
node evals/agent-instructions/run.mjs --validate

# Run harness self-tests
node --test evals/agent-instructions/harness.test.mjs

# Dry-run Stage 1 deterministic gates against current HEAD
node evals/agent-instructions/run.mjs --dry-run
```
