# Upstream Sync Runbook

`.github/workflows/sync-upstream.yml` merges upstream `main` into the `upstream`
branch every night and opens a PR against `develop`. Upstream keeps the web app
at its repository root; the fork keeps it in `clients/apps/web/`. Git's rename
detection maps most upstream paths onto the moved files — do not lower its
threshold below 30%.

## Conflict resolution by class

1. **Platform code, tenancy, campaign domain, infra:** the fork wins.
2. **Editor internals the fork never modified:** upstream wins.
3. **Upstream file landing at old root path (`app/`, `components/`, `lib/`, `tests/`):**
   port the change into `clients/apps/web/` (`tests/` → `clients/apps/web/test/`;
   `app/[locale]/page.tsx` → `clients/apps/web/app/[locale]/(editors)/editor/page.tsx`),
   then `git rm` the root copy.
4. **`bun.lock`:** deleted in the fork (npm is the only JS package manager outside
   `founder-hub/`). Resolve modify/delete conflicts with `git rm bun.lock`.
5. **Root `package.json`:** only carries the Release Please version. Keep the
   fork's root file and port upstream dependency changes into
   `clients/apps/web/package.json`. Keep `clients/package.json` workspaces and
   regenerate `clients/package-lock.json` via `npm install` in `clients/`.
6. Run `make verify-golden-paths` and `npm run quality:check` before pushing.
