# Desktop release procedures

Founder Hub lives at `founder-hub/` in `PlaybookMediaLLC/shots` and releases
through that repository's branch flow (`develop` → `main`). Workflow names
below are in the repository root's `.github/workflows/`. The full design is in
`docs/founder-hub-monorepo-migration.md` at the repository root.

## 1. Version and changelog: Release Please

The version comes from the Conventional Commits that touch `founder-hub/`
(excluding `apps/mobile` and `apps/watch`): `fix:` is a patch, `feat:` a minor,
`feat!:`/`BREAKING CHANGE:` a major. Do not pick or bump it by hand.

- On every push to develop, `release-please.yml` (matrix leg `founder-hub`)
  opens or updates the PR `release-please--branches--develop--components--founder-hub`.
  It writes `version.txt`, `release-version.json`,
  `apps/watch/apple/Version.xcconfig`, the manifest
  `.release-please-manifest.json` and `CHANGELOG.md`, all under `founder-hub/`.
- To force a version, set `"release-as": "<version>"` on the package in
  `founder-hub/release-please-config.json` through a PR, and remove it after
  the release.
- Add the in-app changelog (`packages/changelog/content/desktop/<version>.md`)
  through the `new-changelog` skill in the preparation PR, then check:

```bash
VERSION=$(cat version.txt)
node scripts/release-version.mjs --check "$VERSION"
test -f "packages/changelog/content/desktop/$VERSION.md"
```

Merge the preparation PR into develop. While it is merged and unpublished,
Release Please prepares no further Founder Hub version (Shots is unaffected).

## 2. Verify the candidate

Before promotion, dispatch the native checks on develop's head:
`Founder Hub desktop` (`founder-hub-desktop.yml`, native jobs run on dispatch
and on its daily schedule) and `Founder Hub mobile` when shared crates changed.
Real-hardware QA follows `qa-critical-ux` when requested.

## 3. Publish: promote develop to main

```bash
gh pr create --base main --head develop --title "chore(release): promote develop"
```

Merge with a merge commit. On the push to main, `founder-hub-release.yml`:

1. refuses anything but a merged develop → main PR with an identical tree, and
   does nothing when `founder-hub-v$(cat founder-hub/version.txt)` exists;
2. builds and signs Linux, Windows and macOS from the promoted develop commit
   (`founder-hub-desktop-build.yml`, environment `founder-hub-desktop-release`);
3. publishes `founder-hub-v<version>` on that commit with the CHANGELOG
   section, never marked latest, and uploads the assets;
4. repoints the rolling prerelease `founder-hub-desktop-latest`, whose
   `latest.json` the apps poll through
   `https://shots.playbookmedia.io/founder-hub/updater/latest.json`;
5. opens the signed APT metadata PR into develop. Merge it: the APT proxy
   reads the metadata from develop.

To rehearse without publishing, dispatch `Founder Hub release` from main with
`dry_run` (the default). It builds the version in `version.txt` and verifies
every updater signature against `tauri.conf.json`'s public key.

A failed publication is rerun on the same main commit (`gh run rerun`); the
publisher and uploads are idempotent. Never delete or move a release tag.

## 4. After publication

- `node scripts/update-aur-pkgbuild.mjs --version <version>` and push the AUR
  package.
- Check an installed previous version updates, and that
  `curl -sI https://shots.playbookmedia.io/apt/dists/stable/InRelease` resolves.
- Releases before 1.6.0 (`desktop_v*`) remain in the archived
  `PlaybookMediaLLC/dante-founder-hub`; installed apps up to 1.5.1 reach 1.6.0
  through its bridge release.
