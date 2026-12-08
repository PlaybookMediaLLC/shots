---
name: deploy-platform-change
description: Deliver a Shots platform change safely across Docker images, Helm charts, DigitalOcean, Cloud Run (Founder Hub API), PostgreSQL migrations, Temporal workers, GitHub Actions, secrets, and health/readiness probes.
---

# Deploy a Shots Platform Change

Shots deploys via container images, Helm (`infra/charts/screenshot-studio/`), DigitalOcean, and Go/Ent/Temporal workers. Founder Hub API deploys via `.github/workflows/founder-hub-api-deploy.yml`.

## Workflow

1. **Migrations first (expand-and-contract):** Apply additive, zero-downtime SQL migrations (`server/platformmigrations/sql/`) via `server/cmd/platform-migrate` before deploying code that reads new columns. Validate with `make check-queries`.
2. **Temporal replay safety:** Keep existing `workflow.GetVersion` branches active until all in-flight executions finish; verify with `NewWorkflowReplayer()` tests.
3. **Probes & secrets:** Keep liveness on `/api/health` and readiness checks on `/api/readyz` (verifying mandatory production env vars). Never expose server secrets via `NEXT_PUBLIC_*`.
4. **Helm & Docker validation:** Run `helm lint` and `helm template` on `infra/charts/screenshot-studio/`, `python3 -m unittest discover -s infra/digitalocean -p 'test_*.py'`, and verify container builds.
5. **Promotion flow:** Land work on `develop` first, verify CI + staging, then promote `develop` → `main` with a merge commit.
