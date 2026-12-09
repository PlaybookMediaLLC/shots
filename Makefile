SHELL := /bin/bash

STUDIO := ./dev/studio
NAMESPACE ?= screenshot-studio
SERVICE ?=
COMPONENT ?= screenshot-studio
TAIL ?= 200
E2E_BASE_URL ?= http://localhost:3000

.DEFAULT_GOAL := help

.PHONY: help up up-production down reset status smoke rate-limit-smoke tenant-isolation e2e e2e-file e2e-onboarding e2e-recovery e2e-quarantine check guardrails guardrails-full check-bundle check-queries verify-golden-paths verify-affected verify-formal verify-mutations verify-impact quality-dashboard video-evidence publishing-up publishing-down publishing-test logs logs-app logs-postgres logs-redis logs-rustfs kind-up kind-down kind-status kind-logs

help: ## Show local development commands.
	@echo "Screenshot Studio local development"
	@echo ""
	@echo "  make up                         Start the hot-reload Compose stack"
	@echo "  make up-production              Start it with the production app image, as the browser suite runs it"
	@echo "  make down                       Stop Compose and ask about local data"
	@echo "  make reset                      Stop Compose and remove local data"
	@echo "  make status                     Show Compose service status"
	@echo "  make smoke                      Verify the running Compose stack"
	@echo "  make rate-limit-smoke           Verify Redis-backed API rate limiting"
	@echo "  make tenant-isolation           Verify two-organization session and API-key isolation"
	@echo "  make e2e                        Run all browser end-to-end flows"
	@echo "  make e2e-file SPEC=test/e2e/x.ts Run one browser end-to-end flow"
	@echo "  make e2e-onboarding             Verify sign-up and workspace onboarding in Chromium"
	@echo "  make e2e-recovery               Verify dependency failure and recovery behavior"
	@echo "  make e2e-quarantine             Run the flows held out for known production-build bugs"
	@echo "  make check                      Run format, lint, type, test, and RFC checks"
	@echo "  make guardrails                 Run fast local vibe-coding guardrails (secrets, lint, types, boundaries, Go static/migration checks)"
	@echo "  make guardrails-full            Run full guardrails including Postgres query perf/N+1, Go race, OpenAPI drift, and bundle budgets"
	@echo "  make check-bundle               Build production Next.js bundle and enforce JS/CSS size budgets"
	@echo "  make check-queries              Run real-PostgreSQL query budget, N+1, EXPLAIN index, and migration idempotency checks"
	@echo "  make verify-golden-paths        Run Tier 0 golden path registry, ADR enforcement, formal verification, and integrity checks"
	@echo "  make verify-affected            Run targeted TS and Go tests for files changed in the current working tree"
	@echo "  make verify-formal              Run exhaustive BFS formal verification and defective controls"
	@echo "  make verify-mutations           Run targeted mutation testing across critical TS and Go modules"
	@echo "  make verify-impact              Compute transitive golden path change-impact plan"
	@echo "  make quality-dashboard          Regenerate the engineering quality dashboard"
	@echo "  make video-evidence ARGS=...    Run the narrated PR video evidence CLI"
	@echo "  make publishing-up              Rebuild and restart the Go backend and orchestrator"
	@echo "  make publishing-down            Stop the Go publishing services"
	@echo "  make publishing-test            Run Go generation, tests, race checks, and vet"
	@echo ""
	@echo "  make logs [SERVICE=app]         Follow Compose logs"
	@echo "  make logs-app                   Follow app logs"
	@echo "  make logs-postgres              Follow Postgres logs"
	@echo "  make logs-redis                 Follow Redis logs"
	@echo "  make logs-rustfs                Follow RustFS logs"
	@echo ""
	@echo "  make kind-up                    Build and install the Kind stack"
	@echo "  make kind-down                  Delete the Kind cluster after confirmation"
	@echo "  make kind-status                Show Kind workloads and jobs"
	@echo "  make kind-logs [COMPONENT=screenshot-studio] [TAIL=200]"

up:
	@$(STUDIO) up

up-production:
	@$(STUDIO) up --lane production

down:
	@$(STUDIO) down

reset:
	@$(STUDIO) reset

status:
	@$(STUDIO) status

smoke:
	@$(STUDIO) smoke

rate-limit-smoke:
	@$(STUDIO) rate-limit-smoke

tenant-isolation:
	@$(STUDIO) tenant-isolation

e2e:
	@E2E_BASE_URL="$(E2E_BASE_URL)" $(STUDIO) e2e

e2e-file:
	@test -n "$(SPEC)" || { echo "Usage: make e2e-file SPEC=test/e2e/example.spec.ts" >&2; exit 2; }
	@E2E_BASE_URL="$(E2E_BASE_URL)" $(STUDIO) e2e-file "$(SPEC)"

e2e-onboarding:
	@E2E_BASE_URL="$(E2E_BASE_URL)" $(STUDIO) e2e-onboarding

e2e-recovery:
	@E2E_BASE_URL="$(E2E_BASE_URL)" $(STUDIO) e2e-recovery

e2e-quarantine:
	@E2E_BASE_URL="$(E2E_BASE_URL)" $(STUDIO) e2e-quarantine

check:
	@$(STUDIO) check

guardrails:
	@./dev/guardrails fast

guardrails-full:
	@./dev/guardrails full

check-bundle:
	@./dev/guardrails bundle

check-queries:
	@./dev/guardrails queries

verify-golden-paths:
	@./dev/guardrails golden-paths

verify-affected:
	@./dev/guardrails affected

verify-formal:
	@node verification/formal/model-checker.mjs

verify-mutations:
	@node verification/mutation/run-mutations.mjs

verify-impact:
	@node verification/change-impact.mjs --base origin/develop

quality-dashboard:
	@node verification/generate-dashboard.mjs

video-evidence:
	@node ./dev/pr-video-evidence/cli.mjs $(ARGS)

publishing-up:
	@docker compose --env-file .local/dev.env --file dev/compose.yaml up --detach --build publishing-backend publishing-orchestrator

publishing-down:
	@docker compose --env-file .local/dev.env --file dev/compose.yaml stop publishing-backend publishing-orchestrator temporal

publishing-test:
	@$(MAKE) --directory server check

logs:
	@$(STUDIO) logs $(SERVICE)

logs-app:
	@$(STUDIO) logs app

logs-postgres:
	@$(STUDIO) logs postgres

logs-redis:
	@$(STUDIO) logs redis

logs-rustfs:
	@$(STUDIO) logs rustfs

kind-up:
	@$(STUDIO) kind-up

kind-down:
	@$(STUDIO) kind-down

kind-status:
	@kubectl --namespace "$(NAMESPACE)" get pods,jobs,services

kind-logs:
	@kubectl --namespace "$(NAMESPACE)" logs "deployment/$(COMPONENT)" --follow --tail="$(TAIL)"
