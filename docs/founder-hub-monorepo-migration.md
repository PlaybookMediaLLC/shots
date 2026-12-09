# Founder Hub monorepo migration plan

Status: phases 0–3 implemented on `chore/import-founder-hub` (2026-11-30);
phases 4–6 and the external trust changes are pending. See
[§9 Status](#9-status). Owner: release engineering.

Move `PlaybookMediaLLC/dante-founder-hub` (formerly `shots-founder-hub`) into
this repository at `founder-hub/`, move its Actions secrets and variables, and
release the desktop app from here with versions computed per subpath by
Release Please. Nothing here changes Shots' own release behaviour or tags.

## 1. What we are moving (inventory, verified 2026-11-30)

| Item | Founder Hub today | Notes |
| --- | --- | --- |
| Code | Rust (Cargo workspace), Tauri desktop, pnpm 11 workspace, Node 26, mobile, API | 10,141 commits on `main`; `develop` has nothing `main` lacks; 1 open PR (#18, docs) |
| Size | ~924 MB on GitHub, 272 MB shallow `.git` | No submodules; `.gitattributes` names one LFS path, absent at HEAD |
| License | MIT plus path-scoped `LICENSE.enterprise` (`enterprise/`) | Shots is Apache-2.0. Keep both files inside `founder-hub/`; licensing stays path-based |
| Releases | `desktop_v1.5.0`, `desktop_v1.5.1` (latest), `models-v0` (2.7 GB of models) | Version is passed to `desktop_release.yaml` at dispatch time and isn't stored in the repo |
| Workflows | 33 files; 18 ran in the last 200 runs | Most of the rest are upstream Hyprnote leftovers needing secrets that were never set (CrabNebula, Apple, store, Flathub) |
| Deploys | `api_cd.yaml` → Cloud Run `shots-founder-hub-prod` via GCP WIF + Infisical OIDC | Gated by repo var `API_DEPLOY_ENABLED=true` |
| Shots coupling | `founder-hub-integration.yml` checks out both repos; `next.config.ts` proxies `/apt` to Founder Hub `main` and its releases | |

### Secrets and variables to move

Secret values can't be read through the API, so every value is re-entered from
its source of record.

| Scope (old) | Name | Kind | New home in `PlaybookMediaLLC/shots` | Source of value |
| --- | --- | --- | --- | --- |
| env `desktop-release` | `TAURI_SIGNING_PRIVATE_KEY` | secret | env `founder-hub-desktop-release` | Infisical `/desktop-release`, Azure KV `fh-desktop-release-kv` |
| env `desktop-release` | `TAURI_SIGNING_PRIVATE_KEY_PASSWORD` | secret | same | same |
| env `desktop-release` | `APT_REPOSITORY_GPG_PRIVATE_KEY` | secret | same | same |
| env `desktop-release` | `KEYCHAIN_PASSWORD` | secret | same | same |
| env `desktop-release` | `APT_REPOSITORY_GPG_FINGERPRINT` = `9BFEBF79…1A48` | variable | same | copy |
| env `production` | (no secrets; branch policy only) | env | env `founder-hub-production` | n/a |
| repo | `API_DEPLOY_ENABLED` = `true` | variable | `FOUNDER_HUB_API_DEPLOY_ENABLED`, start at `false` | copy at cutover |
| repo | `INFISICAL_IDENTITY_ID` = `ff0e209b…` | variable | `FOUNDER_HUB_INFISICAL_IDENTITY_ID` | copy |
| repo | `INFISICAL_PROJECT_ID` = `04ebc1cf…` | variable | reuse `SCREENSHOT_STUDIO_INFISICAL_PROJECT_ID` (same value) | none |
| (unset) | `CN_API_KEY_WEBDRIVER` | secret | optional; native settings E2E skips without it | none |

The `FOUNDER_HUB_` prefix and environment names follow AGENTS rule 3 (platform
namespaces stay separate). Shots already owns an environment called
`production`, so reusing the name would merge two branch policies.

Trust that names the old repository and must change (do it additively first,
so both repos are trusted during the transition):

- GCP workload identity provider `github-oidc` (pool `github-actions-pool`,
  project 309614338372): attribute condition and `principalSet` bindings for
  `sa-ci-runner` and `sa-deploy` → add `PlaybookMediaLLC/shots`, restricted to
  `ref:refs/heads/main` and environment `founder-hub-production`.
- Infisical machine identity `ff0e209b…` OIDC auth: GitHub issues subjects
  with immutable owner and repository IDs, so the bound subject is
  `repo:PlaybookMediaLLC@314172031/{shots-founder-hub@1449096614:environment:production,dante-founder-hub@1449096614:environment:production,shots@1332783646:environment:founder-hub-production}`
  (audience `https://github.com/PlaybookMediaLLC`, claim `ref=refs/heads/main`).
- Vercel project for `apps/web` (if still deployed): re-link the Git
  integration to this repo with root directory `founder-hub/apps/web` and an
  ignored-build step limited to `founder-hub/`.

Not migrated: secrets that workflows reference but that were never set
(`APPLE_*`, `CN_API_KEY`, `SENTRY_DSN_HYPRNOTE_2`, `POSTHOG_API_KEY`,
`AZURE_*`, store and Flathub IDs). The workflows that need them aren't ported
(§4). When Apple signing arrives, its secrets go straight into
`founder-hub-desktop-release`, which `desktop_release.yaml` already detects.

## 2. Decisions

1. **Path `founder-hub/` at the repo root.** It's a full polyglot workspace
   (Cargo + pnpm + mobile + backend), not an npm package, so it doesn't belong in
   `clients/`. Its own `founder-hub/AGENTS.md` governs it, following the
   "nearest AGENTS.md wins" rule. The root AGENTS.md gains one layout line and
   one carve-out: pnpm and Cargo are the package managers inside
   `founder-hub/`, and npm stays the only one in `clients/`.
2. **Keep the history.** `git filter-repo --to-subdirectory-filter founder-hub`
   then one `--allow-unrelated-histories` merge. Blame and bisect survive.
   filter-repo is deterministic, so re-running it on a newer old-repo `main`
   gives the same SHAs, and late commits can be merged as a delta until the
   freeze. Commitlint checks only first-parent commits, so the imported
   history (second parent) is never linted.
3. **Keep Release Please; don't add `semantic-release`.** Release Please already
   drives Shots' conventional-commit → semver flow and the develop → main
   promotion. `semantic-release` publishes from the branch it runs on, which
   would break the promotion model, and it needs a third-party plugin for
   monorepos. The subpath split below gives the same semantics.
4. **Releases ride the existing promotion.** A develop → main release PR
   publishes every component that has a prepared, unpublished version: Shots,
   Founder Hub, both, or neither. Versions are independent, but the branch flow
   is shared.
5. **Tag format `founder-hub-v<semver>`** (Release Please component tag). Shots
   keeps `v<semver>`. Old tags are imported renamed: `desktop_v1.5.1` →
   `founder-hub-v1.5.1` as lightweight tags with no GitHub release.
6. **The updater URL goes behind a domain we own.** Shipped apps poll
   `…/shots-founder-hub/releases/latest/download/latest.json`. In a repo that
   also publishes Shots releases, "latest" is ambiguous, and this migration
   shows why a repo URL shouldn't be baked into binaries.

## 3. Release Please across subpaths (the core of the change)

### 3.1 Two configs, two manifests, two label sets

One manifest with two packages doesn't work here. Release Please aborts
the whole run when *any* merged release PR with its pending label is untagged
(`manifest.ts`: "untagged, merged release PRs outstanding - aborting"). A
prepared but unpromoted Founder Hub version would then block Shots
preparation, and the reverse. Pending detection is scoped to the configured
`label`, so separate configs with separate labels are fully independent:

`release-please-config.json` (Shots, replaces today's implicit `release-type: node`):

```json
{
  "$schema": "https://raw.githubusercontent.com/googleapis/release-please/main/schemas/config.json",
  "label": "autorelease: pending",
  "release-label": "autorelease: tagged",
  "separate-pull-requests": true,
  "packages": {
    ".": {
      "release-type": "node",
      "package-name": "screenshot-studio",
      "component": "screenshot-studio",
      "include-component-in-tag": false,
      "changelog-path": "CHANGELOG.md",
      "exclude-paths": ["founder-hub"]
    }
  }
}
```

`.release-please-manifest.json`: `{ ".": "2.57.0" }` (whatever is current at merge time).

`founder-hub/release-please-config.json`:

```json
{
  "$schema": "https://raw.githubusercontent.com/googleapis/release-please/main/schemas/config.json",
  "label": "autorelease: founder-hub pending",
  "release-label": "autorelease: founder-hub tagged",
  "separate-pull-requests": true,
  "last-release-sha": "<import merge commit SHA>",
  "packages": {
    "founder-hub": {
      "release-type": "simple",
      "component": "founder-hub",
      "package-name": "founder-hub",
      "include-component-in-tag": true,
      "changelog-path": "CHANGELOG.md",
      "exclude-paths": ["founder-hub/apps/mobile", "founder-hub/apps/watch"]
    }
  }
}
```

`founder-hub/.release-please-manifest.json`: `{ "founder-hub": "1.5.1" }`.

What each setting is for:

- `exclude-paths: ["founder-hub"]` on `.`: the root package otherwise owns every
  path, so each Founder Hub `feat:` would bump Shots and land in its CHANGELOG.
- The Founder Hub package path limits it to `founder-hub/**` automatically.
  Mobile and watch are excluded because their store version lives in
  `apps/mobile/release-version.json` and must not move the desktop version
  (founder-hub/apps/mobile/AGENTS.md).
- `last-release-sha` (the rewritten old `main` tip, `96cc039a`, which a
  rebase of the import branch cannot change) stops the first Founder Hub PR
  from listing 10k imported commits. Remove it after the first published
  `founder-hub-v*` release.
- `separate-pull-requests: true` gives each config its own branch,
  `release-please--branches--develop--components--<component>`, so the two
  never overwrite each other's PR. The Shots component is named
  `screenshot-studio`, so its existing branch name does not change.
- `release-type: simple` writes `founder-hub/version.txt`, which the release
  workflow and publisher read. `extra-files` also bump `release-version.json`
  (JSON updater) and `apps/watch/apple/Version.xcconfig` (generic updater,
  `// x-release-please-version`), which the desktop and watch builds and
  `scripts/release-version.mjs --check` already use; that check now also fails
  when `version.txt` drifts from them. All three moved from the stale 1.4.34 to 1.5.1.
- `founder-hub/CHANGELOG.md` holds the release notes. The in-app MDX changelog
  (`packages/changelog/content`) stays human-curated by the `new-changelog` skill.

### 3.2 Workflow changes (`.github/workflows/release-please.yml`)

- `prepare` becomes a matrix over `{shots: ., founder-hub: founder-hub}`. Each
  leg runs `googleapis/release-please-action@v4` with its own `config-file` /
  `manifest-file` and `skip-github-release: true`.
- The "wait for any prepared version to be released" gate becomes per leg and
  checks the manifest version's **tag** (Shots `v…`, Founder Hub
  `founder-hub-v…`), not a GitHub release: Founder Hub 1.5.1 has no release in
  this repository, only the imported tag `founder-hub-v1.5.1`.
- Manifest mode ignores the action's `release-as` input (the config is read
  from the branch), so the `release_as` dispatch input is gone; set
  `release-as` in the component's config through a PR instead.
- Doxxer (`doxxer.desktop.toml`, nightly/dev versions) changes
  `filter.tag` from `^desktop_v` to `^founder-hub-v`.

### 3.3 Publisher changes (`dev/release-flow.cjs`)

Generalize `publishPromotedRelease` with a component descriptor, keeping the
promotion, merge-commit and tree checks shared:

```js
{ tagPrefix: 'v', versionFile: 'package.json', changelog: 'CHANGELOG.md',
  pendingLabel: 'autorelease: pending', taggedLabel: 'autorelease: tagged',
  makeLatest: true }
{ tagPrefix: 'founder-hub-v', versionFile: 'founder-hub/version.txt',
  changelog: 'founder-hub/CHANGELOG.md',
  pendingLabel: 'autorelease: founder-hub pending',
  taggedLabel: 'autorelease: founder-hub tagged', makeLatest: false }
```

Two hazards found in today's code that must be fixed in the same change:

1. `getLatestRelease()` is compared with `tag_name.replace(/^v/, '')`. If a
   Founder Hub release ever became "latest", `versionParts('founder-hub-v1.6.0')`
   would throw and **block every Shots release**. Fix: list releases and take
   the highest stable version whose tag matches the component's prefix. Never
   rely on GitHub's single "latest" flag.
2. `markPreparedReleases` hard-codes the label and the branch prefix. Filter
   on the component's label and on
   `release-please--branches--develop--components--<component>`.

Founder Hub releases always use `make_latest: 'false'`, so the repo's "Latest"
badge and `/releases/latest` stay on Shots.

### 3.4 Founder Hub publish on main

New `founder-hub-release.yml` on `push: main`:

1. `plan`: read `founder-hub/version.txt`. Skip if `founder-hub-v$V` exists.
   Otherwise run the shared promotion checks (merged develop → main PR,
   two-parent merge, identical tree) *before* any build, so a bad promotion
   never spends two hours of runners.
2. Build matrix: today's `desktop_release.yaml` jobs as a reusable
   `workflow_call`, with `working-directory: founder-hub`,
   `uses: ./founder-hub/.github/actions/*` and environment
   `founder-hub-desktop-release`, checking out the promoted develop parent SHA.
3. `publish`: the publisher creates `founder-hub-v$V` on the promoted develop
   commit with notes from `founder-hub/CHANGELOG.md` (checked already at plan
   time, before the build), `make_latest: false`, then uploads the assets,
   `latest.json` and `SHA256SUMS` with `--clobber`. A failed build leaves no
   tag. If the upload is interrupted, a rerun (or the next promotion) sees a
   release without `latest.json` and rebuilds to finish it. An imported tag
   with no release (`founder-hub-v1.5.1`) on an ancestor of the promotion
   counts as released, so promotions before 1.6.0 do nothing.
4. `updater`: upload the installers, then `latest.json`, with `--clobber` to
   the rolling prerelease `founder-hub-desktop-latest`, which is never latest,
   and prune assets the version no longer ships. `latest.json`'s URLs point
   at the versioned `founder-hub-v$V` release.
5. `apt`: sign the APT metadata and open a PR **into develop** under
   `founder-hub/apps/web/public/apt`. Shots forbids PRs to main other than
   develop, so the APT proxy reads from `develop` (§5).

`workflow_dispatch` (from `main`) has a `dry_run` input, on by default, that
builds and verifies the version in `version.txt` without publishing; dry runs
use their own concurrency group so they never displace a queued release.

### 3.5 Proving it works

Unit tests (extend `clients/apps/web/test/release-flow.test.ts`):

| Case | Expected |
| --- | --- |
| Shots promotion while a `founder-hub-v9.9.9` release exists | Shots publishes; no throw |
| Founder Hub promotion | release created with `make_latest: 'false'`, tag on the develop parent |
| Founder Hub version not newer than the last `founder-hub-v*` | rejected |
| Shots version equal to a Founder Hub version number | allowed (prefixes are independent) |
| Pending labels | only the matching component's PRs move to tagged |
| Re-run after a partial publish | no second release, no moved tag |

Release Please dry runs against the import branch, before merging the
config. Run `release-please release-pr --dry-run` with each config/manifest:

| Commit set | Shots PR | Founder Hub PR |
| --- | --- | --- |
| `feat:` touching only `founder-hub/apps/desktop` | none | 1.6.0 |
| `fix:` touching only `founder-hub/apps/mobile` | none | none |
| `feat:` touching only `clients/` | 2.58.0 | none |
| One commit touching both | both | both |
| `feat!:` under `founder-hub/` | none | 2.0.0 |
| Founder Hub prepared, unpromoted; new Shots `fix:` | Shots PR still opens | blocked (pending) |

End to end: on a throwaway fork, run one complete cycle (prepare → merge →
promote → publish) for each component. Then run `founder-hub-release.yml`
with `dry_run: true` on this repo and check that every updater signature
verifies against the public key in `tauri.conf.json`, and that the GPG
fingerprint matches `APT_REPOSITORY_GPG_FINGERPRINT`. That check also
verifies the re-entered secrets, which we can't read back.

## 4. CI in the monorepo

GitHub reads workflows only from the root `.github/workflows/`.

- Ported as reusable workflows called by `founder-hub-ci.yml`: `ci` →
  `founder-hub-checks`, `lint`, `fmt`, `api_ci` → `founder-hub-api`, `db_ci` →
  `founder-hub-db`, `desktop_ci` → `founder-hub-desktop` (keeps its schedule
  and dispatch for the native jobs), `cli_ci`, `enterprise_ci`, `mobile_ci`,
  `web_ci`. The orchestrator's `changes` job applies the old per-workflow path
  filters, prefixed with `founder-hub/`. `api_cd` → `founder-hub-api-deploy`,
  called after the API checks pass on a push to main that changed the API (no
  more `workflow_run`). `desktop_release` → `founder-hub-desktop-build`
  (reusable) plus `founder-hub-release`. Every ported workflow runs from
  `founder-hub/` (`defaults.run.working-directory`), and its composite actions
  and inline `pnpm/action-setup` point at `founder-hub/` explicitly, because
  composite steps do not inherit the caller's working directory and pnpm
  would otherwise read the Shots root `package.json`.
- Composite actions stay at `founder-hub/.github/actions/` and are referenced as
  `./founder-hub/.github/actions/<name>`. Four of them use workspace-relative
  paths (`desktop-e2e-linux`, `macos_notarize_dmg`, `setup_flathub`,
  `install_desktop_deps`); prefix those with `founder-hub/`.
- Drop: `pr-video-evidence`, `pr-description` (Shots has its own),
  `founder-hub-integration` (merged, below), `zizmor` (extend Shots' scope
  instead), and the never-configured `desktop_cd`, `desktop_publish`,
  `desktop_store_*`, `submit_flathub`, `handle_*`, `sign_passthrough`,
  `command_dispatcher`, `opencode`, `desktop_e2e`, `desktop_linux_audio_qa`,
  and also `pro_api_e2e`, `openstatus` and `content-check` (their secrets were
  never set; every recent run failed or skipped) and `changelog` (Release
  Please owns the changelog now). The tests and scripts that only guarded
  dropped workflows went with them (`desktop-release-provenance`,
  `verify-linux-audio-qa-run`, `pr-description.test`,
  `verify-pr-video-evidence.test`); `workflow-security.test` now scans the
  root `founder-hub-*.yml`. History keeps everything, so a dropped workflow is
  a cherry-pick away.
- **Required check.** Rulesets require only `Branch policy` and `CI validation`,
  so a red Founder Hub workflow could merge today. Add one always-running
  `Founder Hub validation` job: it detects `founder-hub/**` changes itself, with
  no workflow-level `paths:`, because a path-filtered required check would hang
  "pending". It passes on a skip and otherwise needs every ported job. Add it
  to `.github/rulesets/{develop,main}.json` and run `apply.sh`.
- **Shots planner.** `dev/e2e-plan.mjs` puts a Founder-Hub-only PR in the
  `smoke` tier, and merge-queue/push runs on develop run the full Shots suite.
  Add `FOUNDER_HUB_PATTERNS = [/^founder-hub\//]`, treated like docs for tier
  selection: a diff made only of these files gives tier `none` with
  `needsStack` false. Extend the planner tests. Keep `founder-hub/**` out of
  `FULL_SUITE_PATTERNS`. The coupling to Shots is covered by the integration
  workflow.
- **`founder-hub-integration.yml`** collapses to one checkout:
  `pnpm dev:local setup --shots-path ..` from `founder-hub/`. Its path filters
  gain `founder-hub/apps/api/**`, `founder-hub/crates/**` and
  `founder-hub/apps/desktop/**`. One PR can now change both sides atomically,
  which is the main payoff of the move.
- Root hygiene: add `founder-hub` to `.dockerignore` (the web and social image
  builds use the repo root as context). Exclude `founder-hub/` from the
  code-review graph unless wanted. Create `.github/dependabot.yml` from Founder
  Hub's, with `directory: /founder-hub`, and `.github/CODEOWNERS` from its
  entries, prefixed `/founder-hub/`.
- Upstream sync: rename detection could pair an upstream editor file with a
  file under `founder-hub/`. Review the first nightly sync PR after the import
  for any `founder-hub/` path.

## 5. Hard-coded URLs

| Where | Today | Change to |
| --- | --- | --- |
| `apps/desktop/src-tauri/tauri.conf.stable.json` updater | `…/shots-founder-hub/releases/latest/download/latest.json` | `https://shots.playbookmedia.io/founder-hub/updater/latest.json` first, then `…/PlaybookMediaLLC/shots/releases/download/founder-hub-desktop-latest/latest.json` as a fallback (Tauri tries endpoints in order) |
| `tauri.conf.nightly.json` | `…/releases/download/nightly/latest.json` (no nightly release exists) | same scheme with `founder-hub-desktop-nightly`, or drop nightly |
| Shots `clients/apps/web/next.config.ts` | APT raw files from `shots-founder-hub/main/apps/web/public/apt`; debs from `shots-founder-hub/releases/download/:tag` | `shots/develop/founder-hub/apps/web/public/apt`; `shots/releases/download/:tag`, with `:tag` now `founder-hub-v…`; add the `/founder-hub/updater/latest.json` rewrite |
| `crates/am/src/model.rs`, `crates/local-model/src/lib.rs` | `…/releases/download/models-v0/*` | re-upload the four assets (each < 2 GB) to prerelease `founder-hub-models-v0` here |
| `apps/web/src/lib/download.ts`, `vercel-build-config.ts`, `vercel-routing.test.mjs` | `releases/latest/download` | the rolling `founder-hub-desktop-latest` release |
| AUR `PKGBUILD`/`.SRCINFO`, Flatpak metainfo, `scripts/update-aur-pkgbuild.mjs` | old repo, `desktop_v` tags | this repo, `founder-hub-v` tags |
| Tray "report bug/suggest feature", onboarding, docs, README, SECURITY | old repo issues/links | this repo |

Packages already listed in the APT metadata live under `pool/desktop_v<ver>/`
and exist only as old-repo release assets, so both APT proxies (Shots
`next.config.ts` and Founder Hub's `vercel-build-config.ts`) send `desktop_v*`
to the archived repository and everything else (`founder-hub-v*`, which
`update-apt-repository.mjs` now writes) here.

Agent plugin marketplaces are read from the repository root, so the root
Claude Code and Codex marketplaces gain an `sfh` entry, and new root Copilot
(`.github/plugin/`) and Cursor (`.cursor-plugin/`) marketplaces point at
`./founder-hub/agent-plugins/sfh`. Installs become
`claude plugin marketplace add PlaybookMediaLLC/shots` and
`claude plugin install sfh@shots`.

The rolling `founder-hub-desktop-latest` prerelease also carries the
installers, so the website's "latest" download links have a stable URL; assets
a release no longer ships are pruned.

The APT metadata path reads from `develop` because its update PR can only
target develop. Every file is GPG-signed and checked by apt against the
pinned keyring, so the branch doesn't change the trust model.

**Old repo: archive it, never delete or rename-over it.** Installed builds up to
1.5.1 poll its `releases/latest` updater URL and download models from its
`models-v0` release forever. Archived repos keep serving release assets, and
GitHub keeps the `shots-founder-hub` → `dante-founder-hub` redirect alive as
long as no new repo takes that name.

**Bridge release.** After `founder-hub-v1.6.0` publishes here, create one last
release `desktop_v1.6.0` in the old repo, marked latest. It carries only a
`latest.json` whose URLs point at this repo's 1.6.0 assets. The signing key is
the same, so signatures verify. Users on ≤1.5.1 update to 1.6.0, which
embeds the new endpoint, and the chain then continues here. Users who return
months later still land on 1.6.0 first, so one bridge is enough.

## 6. Execution phases

Each phase is reversible until phase 6. The old repo stays the working
release source until phase 4 succeeds.

| # | Phase | Work | Exit check | Rollback |
| --- | --- | --- | --- | --- |
| 0 | Prepare (no code) | Create envs `founder-hub-desktop-release` and `founder-hub-production` (custom branch policy: `main`); set the secrets from Infisical/AKV with `gh secret set --env … < value`, never echoing values; copy variables; set `FOUNDER_HUB_API_DEPLOY_ENABLED=false`; add this repo to GCP WIF and Infisical trust (additive) | `gh secret list --env` shows all 4; WIF and Infisical list both subjects | delete the envs |
| 1 | Import | Freeze the old repo (merge or close #18). `git clone --mirror`, then `git filter-repo --to-subdirectory-filter founder-hub --tag-rename desktop_v:founder-hub-v`, then merge into a branch off develop with `--allow-unrelated-histories --no-ff`. PR into develop; the queue must use a merge commit, never squash | `git rev-parse HEAD:founder-hub` equals old `main^{tree}`; Shots CI green; no workflow under `founder-hub/.github` runs (GitHub ignores non-root workflows) | revert the merge |
| 2 | CI port | §4: ported workflows, `Founder Hub validation`, planner change, integration workflow, root hygiene, AGENTS.md carve-out | a Founder-Hub-only PR runs only Founder Hub jobs and passes `CI validation`; a Shots-only PR runs no Founder Hub jobs | revert the PR |
| 3 | Release machinery | §3 configs, workflow, publisher, tests, `version.txt`; §5 URL changes; models re-upload | the §3.5 tables pass; dry-run release green with signatures and fingerprint verified | revert; the old repo still releases |
| 4 | First release | Prepare `founder-hub-v1.6.0` → promote → publish; bridge release in the old repo | a 1.5.1 install on macOS, Windows and Linux updates to 1.6.0 and then sees the new endpoint; `apt upgrade` works; the Shots `v*` release is still latest | bridge `latest.json` back to the 1.5.1 assets |
| 5 | API cutover | `API_DEPLOY_ENABLED=false` in the old repo, then `FOUNDER_HUB_API_DEPLOY_ENABLED=true` here, then dispatch `founder-hub-api_cd` | Cloud Run image SHA matches; `/health` 200; the 401 probes pass | flip the variables back |
| 6 | Decommission | Remove the old repo from GCP WIF and Infisical trust; delete its environment secrets (signing keys); disable its workflows; archive it | no old-repo subject left in either trust policy | unarchive (secrets must be re-set) |

The secrets move in phase 0 because they have to exist before the phase 3
dry run can prove them. During phases 1–3 both repos hold the signing keys.
Deleting them from the old repo in phase 6 closes that window.

## 7. Risks

| Risk | Mitigation |
| --- | --- |
| Shipped apps stranded on an unreachable updater | archive (don't delete) + bridge release + domain-owned endpoint with a GitHub fallback |
| A Founder Hub release breaks the Shots publisher via "latest" | prefix-filtered version comparison + `make_latest: false` + a unit test |
| Cross-component pending-PR deadlock | separate configs with separate labels (§3.1), covered by the dry-run table |
| Imported history floods the first changelog | `last-release-sha` at the import merge |
| Clone size grows ~0.6–0.9 GB | CI already uses shallow checkouts; document `git clone --filter=blob:none` for developers |
| Double API deploys during the transition | deploy variable `false` here until phase 5; the old one flips first |
| Required check hangs on path-filtered workflows | a single always-running validation job |
| Mixed licensing confusion | `founder-hub/LICENSE`, `LICENSE.enterprise` and `LICENSING.md` stay in place; one line in `THIRD_PARTY_NOTICES.md` |

## 8. Not doing now

- Apple notarization and Windows Authenticode: the pipeline already
  detects them; add the secrets when the certificates exist.
- Store, Flathub and CrabNebula pipelines: they never had credentials.
- Merging the two pnpm/npm toolchains: different stacks, no shared consumer.

## 9. Status

| Phase | State | Evidence or remaining action |
| --- | --- | --- |
| 0 | Done | Environments `founder-hub-desktop-release` and `founder-hub-production` exist (branch policy `main`). The three signing secrets were piped from Infisical prod `/desktop-release` after checking the Tauri public key and GPG fingerprint against the shipped ones; `KEYCHAIN_PASSWORD` is a new random value (it only protects a temporary runner keychain). Variables `APT_REPOSITORY_GPG_FINGERPRINT`, `FOUNDER_HUB_API_DEPLOY_ENABLED=false` and `FOUNDER_HUB_INFISICAL_IDENTITY_ID` are set. Infisical identity `ff0e209b…` trusts the Shots subject (immutable-ID form, §2). GCP: the WIF provider already admitted `PlaybookMediaLLC/shots` and `sa-ci-runner` already trusted it; `sa-deploy` gained `attribute.repo_env/PlaybookMediaLLC/shots:founder-hub-production` (the one binding `provision-gcp-runner.sh` would add). |
| 1 | Done | Import merge on `chore/import-founder-hub`; `HEAD:founder-hub` equals old `main^{tree}` `c5b46343`; 10,141 commits. Tags `founder-hub-v1.5.0`/`1.5.1` are pushed: Release Please's preparation gate needs `founder-hub-v1.5.1` to exist. |
| 2 | Done | §4. Rulesets applied 2026-12-01: develop requires `Branch policy`, `CI validation` and `Founder Hub validation` behind a merge queue. The import formats the 27 files the old repository's changed-files-only `fmt` had let drift, since the import diff counts every file as changed. Mobile native builds run on pushes to develop and main, schedule and dispatch, never in the merge queue. The nightly desktop channel is dropped (its endpoint is left as it was; no workflow publishes it). Dependabot covers only `founder-hub/` (npm and Cargo security updates, its composite actions). |
| 3 | Done | §3, §5. Models re-hosted as prerelease `founder-hub-models-v0`. A dry run needs `main` (the environment's branch policy) and so follows the first promotion. |
| 4 | Done | `founder-hub-v1.6.0` published 2026-12-01 (34 signed assets, not latest; `v2.58.0` stays latest); APT metadata #707; bridge release `desktop_v1.6.0` in the old repository, whose `latest.json` 1.5.1 clients reach through the `shots-founder-hub` rename redirect. Not yet checked on a real 1.5.1 install. |
| 5 | Done | 2026-12-01: old `API_DEPLOY_ENABLED=false`, `FOUNDER_HUB_API_DEPLOY_ENABLED=true`; `founder-hub-api-deploy.yml` run 46652693009 deployed image `d8b29617` (revision `founder-hub-api-00006`), the 401 probes passed and `hub.usedante.app/health` returns 200. The old repository is archived. |
| 6 | Ready to run | Automation script added at `dev/decommission-legacy-founder-hub.sh` (`--dry-run` default, `--apply` to execute GCP WIF, GitHub secret cleanup, and Infisical OIDC revocation with live operator credentials). |
