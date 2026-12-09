#!/usr/bin/env bash
set -euo pipefail

# Monorepo Migration Phase 6 — Decommission Legacy `PlaybookMediaLLC/dante-founder-hub`
#
# Safely audits and (with --apply) revokes legacy GCP Workload Identity Federation
# (WIF) trust conditions, Infisical machine-identity bindings, and GitHub secrets on
# the archived `PlaybookMediaLLC/dante-founder-hub` repository after Founder Hub has
# fully migrated into `PlaybookMediaLLC/shots`.
#
# Defaults to --dry-run (read-only audit). Pass --apply to execute mutations.

MODE="dry-run"
FORCE_WIF_CONDITION="false"
LEGACY_REPO="${LEGACY_REPO:-PlaybookMediaLLC/dante-founder-hub}"
NEW_REPO="${NEW_REPO:-PlaybookMediaLLC/shots}"
GCP_PROJECT="${GCP_PROJECT:-shots-founder-hub-prod}"
GCP_WIF_POOL="${GCP_WIF_POOL:-github-actions-pool}"
GCP_WIF_PROVIDER="${GCP_WIF_PROVIDER:-github-oidc}"
INFISICAL_PROJECT_ID="${INFISICAL_PROJECT_ID:-}"

for arg in "$@"; do
  case "$arg" in
    --dry-run) MODE="dry-run" ;;
    --apply) MODE="apply" ;;
    --force-wif-condition) FORCE_WIF_CONDITION="true" ;;
    -h|--help)
      cat <<EOF
Usage: $0 [--dry-run | --apply] [--force-wif-condition]

Audits (default --dry-run) or revokes (--apply) legacy CI trust policies and secrets
for ${LEGACY_REPO} as part of Monorepo Migration Phase 6.

Environment overrides:
  LEGACY_REPO          (default: PlaybookMediaLLC/dante-founder-hub)
  NEW_REPO             (default: PlaybookMediaLLC/shots)
  GCP_PROJECT          (default: shots-founder-hub-prod)
  GCP_WIF_POOL         (default: github-actions-pool)
  GCP_WIF_PROVIDER     (default: github-oidc)
  INFISICAL_PROJECT_ID (optional: Infisical project ID for legacy identity audit)
EOF
      exit 0
      ;;
    *)
      echo "Unknown argument: $arg" >&2
      exit 2
      ;;
  esac
done

REPO_REGEX='^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$'
if [[ ! "$LEGACY_REPO" =~ $REPO_REGEX ]]; then
  echo "Invalid LEGACY_REPO: ${LEGACY_REPO}" >&2
  exit 2
fi
if [[ ! "$NEW_REPO" =~ $REPO_REGEX ]]; then
  echo "Invalid NEW_REPO: ${NEW_REPO}" >&2
  exit 2
fi
LEGACY_REPO_LOWER="$(printf '%s' "$LEGACY_REPO" | tr '[:upper:]' '[:lower:]')"
NEW_REPO_LOWER="$(printf '%s' "$NEW_REPO" | tr '[:upper:]' '[:lower:]')"
if [[ "$LEGACY_REPO_LOWER" == "$NEW_REPO_LOWER" ]]; then
  echo "Refusing to run: LEGACY_REPO and NEW_REPO refer to the same repository (${LEGACY_REPO})." >&2
  exit 2
fi

run_or_plan() {
  if [[ "$MODE" == "apply" ]]; then
    echo "[APPLY] $*"
    "$@"
  else
    echo "[DRY-RUN] would run: $*"
  fi
}

echo "=== Monorepo Phase 6 Decommission (${MODE}) ==="
echo "Legacy repo : ${LEGACY_REPO}"
echo "Monorepo    : ${NEW_REPO}"
echo "GCP project : ${GCP_PROJECT}"
echo

# 1. Revoke remaining repo & environment secrets BEFORE archiving the legacy repository.
if command -v gh >/dev/null 2>&1; then
  echo "--- 1. GitHub repository & secrets (${LEGACY_REPO}) ---"
  archived="$(gh api "repos/${LEGACY_REPO}" --jq '.archived')"
  echo "Archived status: ${archived}"

  secrets="$(gh secret list --repo "${LEGACY_REPO}" --json name --jq '.[].name')"
  if [[ -n "$secrets" ]]; then
    if [[ "$archived" == "true" ]]; then
      echo "Legacy repo is already archived while repository secrets remain; unarchive temporarily to delete secrets." >&2
      exit 1
    fi
    while IFS= read -r secret_name; do
      [[ -n "$secret_name" ]] || continue
      echo "Found legacy GitHub repo secret: ${secret_name}"
      run_or_plan gh secret delete "$secret_name" --repo "${LEGACY_REPO}"
    done <<< "$secrets"
  else
    echo "No legacy GitHub repository secrets found."
  fi

  environments="$(gh api "repos/${LEGACY_REPO}/environments" --jq '.environments[].name')"
  if [[ -n "$environments" ]]; then
    while IFS= read -r env_name; do
      [[ -n "$env_name" ]] || continue
      env_secrets="$(gh secret list --repo "${LEGACY_REPO}" --env "$env_name" --json name --jq '.[].name')"
      if [[ -n "$env_secrets" ]]; then
        if [[ "$archived" == "true" ]]; then
          echo "Legacy repo is archived while environment '${env_name}' secrets remain; unarchive temporarily to delete them." >&2
          exit 1
        fi
        while IFS= read -r env_secret; do
          [[ -n "$env_secret" ]] || continue
          echo "Found legacy GitHub env (${env_name}) secret: ${env_secret}"
          run_or_plan gh secret delete "$env_secret" --repo "${LEGACY_REPO}" --env "$env_name"
        done <<< "$env_secrets"
      fi
    done <<< "$environments"
  fi

  if [[ "$archived" != "true" ]]; then
    run_or_plan gh repo archive "${LEGACY_REPO}" --yes
  fi
else
  echo "[SKIP] gh CLI not installed — audit GitHub repo/secrets manually."
fi
echo

# 2. Restrict GCP WIF provider condition strictly to NEW_REPO without weakening stricter branch/ref guards.
if command -v gcloud >/dev/null 2>&1; then
  echo "--- 2. GCP Workload Identity Federation (${GCP_PROJECT}) ---"
  desired_condition="assertion.repository=='${NEW_REPO}'"
  current_condition="$(gcloud iam workload-identity-pools providers describe "${GCP_WIF_PROVIDER}" \
    --project="${GCP_PROJECT}" \
    --location="global" \
    --workload-identity-pool="${GCP_WIF_POOL}" \
    --format='value(attributeCondition)')"
  echo "Current attributeCondition : ${current_condition}"
  echo "Desired attributeCondition : ${desired_condition}"
  if [[ "$current_condition" == "$desired_condition" ]]; then
    echo "WIF provider already restricted to ${NEW_REPO}."
  elif [[ "$current_condition" == *"assertion.repository=='${NEW_REPO}'"* && "$current_condition" != *"||"* && "$current_condition" != *"${LEGACY_REPO}"* && "$FORCE_WIF_CONDITION" != "true" ]]; then
    echo "[KEEP] Existing attributeCondition already restricts assertion.repository to ${NEW_REPO} with additional AND guards."
    echo "       Pass --force-wif-condition to overwrite it."
  else
    run_or_plan gcloud iam workload-identity-pools providers update-oidc "${GCP_WIF_PROVIDER}" \
      --project="${GCP_PROJECT}" \
      --location="global" \
      --workload-identity-pool="${GCP_WIF_POOL}" \
      --attribute-condition="${desired_condition}"
  fi
else
  echo "[SKIP] gcloud CLI not installed — restrict WIF provider condition to assertion.repository=='${NEW_REPO}' manually."
fi
echo

# 3. Infisical legacy secrets / machine identity check.
if command -v infisical >/dev/null 2>&1 && [[ -n "$INFISICAL_PROJECT_ID" ]]; then
  echo "--- 3. Infisical legacy bindings (project: ${INFISICAL_PROJECT_ID}) ---"
  echo "[INFO] Verify in Infisical that only ${NEW_REPO} OIDC subjects hold access to project ${INFISICAL_PROJECT_ID}."
else
  echo "--- 3. Infisical ---"
  echo "[MANUAL] Revoke legacy ${LEGACY_REPO} machine-identity OIDC trust in Infisical UI/CLI."
fi

echo
echo "Phase 6 ${MODE} complete."
