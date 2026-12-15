#!/usr/bin/env bash
set -euo pipefail

# Milestone 4 (Shots UX Simplification #809-#819) one-command branch push & PR publisher.
#
# Usage:
#   ./publish-all-prs.sh                     # default: --remote origin (stacked PRs on PlaybookMediaLLC/shots)
#   ./publish-all-prs.sh --remote origin     # push to origin and open stacked PRs on PlaybookMediaLLC/shots
#   ./publish-all-prs.sh --remote fork       # push to fork (yoanyombapro1234/shots), rewrite raw PNG URLs, open PRs -> develop
#   ./publish-all-prs.sh --dry-run           # print commands without pushing or creating PRs

REMOTE="origin"
DRY_RUN=0
UPSTREAM_REPO="PlaybookMediaLLC/shots"
FORK_OWNER="yoanyombapro1234"
REPO_DIR="${SHOTS_REPO_DIR:-/home/antigravity/PlaybookMediaLLC/shots}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ -n "${SHOTS_ASSETS_DIR:-}" ]]; then
  ASSETS_DIR="$SHOTS_ASSETS_DIR"
elif [[ -d "$SCRIPT_DIR/pr-bodies" ]]; then
  ASSETS_DIR="$SCRIPT_DIR"
else
  ASSETS_DIR="/home/antigravity/worktrees/pr-assets"
fi
ASSETS_BRANCH="pr-assets/milestone-4-screenshots"
INTEGRATION_BRANCH="feat/milestone-4-ux-integration"

usage() {
  cat <<'EOF'
Usage: publish-all-prs.sh [--remote origin|fork] [--dry-run] [--repo-dir PATH] [--assets-dir PATH]

Options:
  --remote origin|fork  Target git remote for pushing branches (default: origin).
                        origin: pushes directly to PlaybookMediaLLC/shots and opens stacked PRs.
                        fork:   pushes to yoanyombapro1234/shots, rewrites raw screenshot URLs,
                                and opens PRs against PlaybookMediaLLC/shots (--base develop).
  --dry-run             Print git push and gh pr create actions without executing them.
  --repo-dir PATH       Path to local PlaybookMediaLLC/shots git repository.
  --assets-dir PATH     Path to pr-assets/milestone-4-screenshots worktree containing pr-bodies/.
  -h, --help            Show this help message.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --remote)
      [[ $# -ge 2 ]] || { echo "Error: --remote requires a value (origin or fork)" >&2; exit 2; }
      REMOTE="$2"
      shift 2
      ;;
    --remote=*)
      REMOTE="${1#*=}"
      shift
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --repo-dir)
      [[ $# -ge 2 ]] || { echo "Error: --repo-dir requires a path" >&2; exit 2; }
      REPO_DIR="$2"
      shift 2
      ;;
    --assets-dir)
      [[ $# -ge 2 ]] || { echo "Error: --assets-dir requires a path" >&2; exit 2; }
      ASSETS_DIR="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [[ "$REMOTE" != "origin" && "$REMOTE" != "fork" ]]; then
  echo "Error: --remote must be 'origin' or 'fork' (got '$REMOTE')" >&2
  exit 2
fi

if [[ ! -d "$REPO_DIR/.git" && ! -f "$REPO_DIR/.git" ]]; then
  echo "Error: repo dir not found: $REPO_DIR" >&2
  exit 1
fi

if [[ ! -d "$ASSETS_DIR/pr-bodies" ]]; then
  echo "Error: pr-bodies/ directory not found in $ASSETS_DIR" >&2
  exit 1
fi

if ! command -v gh >/dev/null 2>&1; then
  echo "Error: gh CLI not found on PATH" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

# Format: id|branch|origin_base|title
PR_SPECS=(
  "ux-1|feat/ux-1-global-navigation|develop|feat(web): consolidate global navigation, retire redundant routes, and add breadcrumbs (#809)"
  "ux-2|feat/ux-2-product-vocabulary|develop|feat(web): unify product vocabulary and add canonical glossary (#810)"
  "ux-4|feat/ux-4-editor-declutter|develop|feat(editor): declutter Screenshot Studio with progressive disclosure and calm empty state (#812)"
  "ux-8|feat/ux-8-onboarding-calm-home|develop|feat(onboarding): calm day-1 home, opt-in tour, and streamlined onboarding (#816)"
  "ux-10|feat/ux-10-settings-simplification|develop|feat(web): simplify Settings nav, deduplicate controls, and plain-English copy (#818)"
  "ux-3|feat/ux-3-unified-command-palette|feat/ux-1-global-navigation|feat(web): unify ⌘K command palette and index all creation tools (#811)"
  "ux-5|feat/ux-5-editor-presets-controls|feat/ux-4-editor-declutter|feat(editor): consolidate presets/themes and reorganize split editor controls (#813)"
  "ux-6|feat/ux-6-editor-output-flows|feat/ux-4-editor-declutter|feat(editor): unify Save, Share, Publish, and Export output flows (#814)"
  "ux-7|feat/ux-7-multi-editor-architecture|feat/ux-5-editor-presets-controls|feat(web): establish multi-editor architecture and inline editor tools (#815)"
  "ux-9|feat/ux-9-streamlined-workflows|feat/ux-6-editor-output-flows|feat(workflows): streamline Screenshot-to-Post, Calendar, Fast Launch, and Automate (#817)"
  "ux-11|feat/ux-11-telemetry-and-guardrails|feat/milestone-4-ux-integration|feat(web): instrument UX activation funnels, usability benchmark, and simplicity guardrails (#819)"
)

push_branch() {
  local workdir="$1"
  local branch="$2"
  if [[ "$DRY_RUN" -eq 1 ]]; then
    echo "[dry-run] git -C $workdir push -u $REMOTE $branch"
  else
    echo "==> Pushing $branch to $REMOTE..."
    git -C "$workdir" push -u "$REMOTE" "$branch"
  fi
}

echo "==> Step 1/3: Pushing screenshot asset branch ($ASSETS_BRANCH) and integration branch ($INTEGRATION_BRANCH)"
push_branch "$ASSETS_DIR" "$ASSETS_BRANCH"
push_branch "$REPO_DIR" "$INTEGRATION_BRANCH"

echo "==> Step 2/3: Pushing all 11 Milestone 4 feature branches to $REMOTE"
for spec in "${PR_SPECS[@]}"; do
  IFS='|' read -r _id branch _base _title <<<"$spec"
  push_branch "$REPO_DIR" "$branch"
done

echo "==> Step 3/3: Creating GitHub PRs on $UPSTREAM_REPO (idempotent)"
for spec in "${PR_SPECS[@]}"; do
  IFS='|' read -r id branch origin_base title <<<"$spec"
  body_src="$ASSETS_DIR/pr-bodies/${id}.md"
  if [[ ! -f "$body_src" ]]; then
    echo "Error: missing PR body $body_src" >&2
    exit 1
  fi

  if [[ "$REMOTE" == "fork" ]]; then
    base_branch="develop"
    head_ref="${FORK_OWNER}:${branch}"
    body_file="$TMP_DIR/${id}.md"
    sed "s|https://raw.githubusercontent.com/${UPSTREAM_REPO}/|https://raw.githubusercontent.com/${FORK_OWNER}/shots/|g" \
      "$body_src" >"$body_file"
  else
    base_branch="$origin_base"
    head_ref="$branch"
    body_file="$body_src"
  fi

  if [[ "$DRY_RUN" -eq 1 ]]; then
    echo "[dry-run] gh pr create --repo $UPSTREAM_REPO --base $base_branch --head $head_ref --title \"$title\" --body-file $body_file"
    continue
  fi

  existing_url="$(gh pr list --repo "$UPSTREAM_REPO" --head "$head_ref" --state all --json url --jq '.[0].url // empty')"
  if [[ -n "$existing_url" ]]; then
    echo "SKIP [$id]: PR already exists for $head_ref -> $existing_url"
    continue
  fi

  echo "CREATE [$id]: $head_ref -> $base_branch"
  pr_url="$(gh pr create \
    --repo "$UPSTREAM_REPO" \
    --base "$base_branch" \
    --head "$head_ref" \
    --title "$title" \
    --body-file "$body_file")"
  echo "OPENED [$id]: $pr_url"
done

echo "==> Done! All Milestone 4 branches and PRs processed."
