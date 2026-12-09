# Changelog

## [1.9.0](https://github.com/PlaybookMediaLLC/shots/compare/founder-hub-v1.8.0...founder-hub-v1.9.0) (2026-12-09)


### Features

* **founder-hub:** complete Phases 0-3 ($14 tier, dedicated /hub UX, web migration, separate-DB) ([#836](https://github.com/PlaybookMediaLLC/shots/issues/836)) ([e794769](https://github.com/PlaybookMediaLLC/shots/commit/e794769b85d74553cf2224828b11215438e61d89))
* **guardrails:** harden architecture, runtime invariants, formal checks, and agent instructions ([#834](https://github.com/PlaybookMediaLLC/shots/issues/834)) ([c3b0ecc](https://github.com/PlaybookMediaLLC/shots/commit/c3b0ecc05d1cd495aea2803ef74120903ca77c92))

## [1.8.0](https://github.com/PlaybookMediaLLC/shots/compare/founder-hub-v1.7.3...founder-hub-v1.8.0) (2026-12-08)


### Features

* **founder-hub:** ship reworked desktop shell and workspace layout architecture ([#829](https://github.com/PlaybookMediaLLC/shots/issues/829)) ([83c0f72](https://github.com/PlaybookMediaLLC/shots/commit/83c0f72397106962c4c14e3a5925db0899a4a122))

## [1.7.3](https://github.com/PlaybookMediaLLC/shots/compare/founder-hub-v1.7.2...founder-hub-v1.7.3) (2026-12-06)


### Bug Fixes

* **founder-hub:** align CSS with Shots console and fix PgBouncer pooler startup ([#821](https://github.com/PlaybookMediaLLC/shots/issues/821)) ([43140fd](https://github.com/PlaybookMediaLLC/shots/commit/43140fd5db60a81f1195dd8da7f2c98f7fc4d58b))

## [1.7.2](https://github.com/PlaybookMediaLLC/shots/compare/founder-hub-v1.7.1...founder-hub-v1.7.2) (2026-12-05)


### Bug Fixes

* **founder-hub:** require Shots sign-in on desktop, wire DO auth secret, align Shots CSS ([#804](https://github.com/PlaybookMediaLLC/shots/issues/804)) ([7c6ee86](https://github.com/PlaybookMediaLLC/shots/commit/7c6ee86a98d00e70b14b4bcda3c37bc9f911c30e))

## [1.7.1](https://github.com/PlaybookMediaLLC/shots/compare/founder-hub-v1.7.0...founder-hub-v1.7.1) (2026-12-05)


### Bug Fixes

* **founder-hub:** update stale mobile-bridge attachment and transcription tests ([#721](https://github.com/PlaybookMediaLLC/shots/issues/721)) ([b467863](https://github.com/PlaybookMediaLLC/shots/commit/b4678637903d41bf9aa17535b0dfd7f2c9704e88))

## [1.7.0](https://github.com/PlaybookMediaLLC/shots/compare/founder-hub-v1.6.0...founder-hub-v1.7.0) (2026-12-02)


### Features

* **founder-hub:** redesign the macOS DMG installer window ([2a53e15](https://github.com/PlaybookMediaLLC/shots/commit/2a53e15c5ea52fada47018974c49e90f759b31d4))
* **founder-hub:** redesign the macOS DMG installer window ([3bf886c](https://github.com/PlaybookMediaLLC/shots/commit/3bf886c815284fbc7f5829dca88fe8574c2fa0c0))


### Bug Fixes

* **api,server:** remediate memory, task, and resource leaks ([9fb3c44](https://github.com/PlaybookMediaLLC/shots/commit/9fb3c44529185c07a4f6b8338d297452f3ad0f20))
* **api,server:** remediate memory, task, and resource leaks ([1e1f656](https://github.com/PlaybookMediaLLC/shots/commit/1e1f656b828611f9fa2b21ace9ec563b328e865f))
* **founder-hub:** add reqwest dep to api-meeting-import and format llm-proxy ([aff677f](https://github.com/PlaybookMediaLLC/shots/commit/aff677fd1af22883cbf1b6e33479bdbcfde41685))
* **founder-hub:** fix test compile errors in api proxy and api-sync ([306f4af](https://github.com/PlaybookMediaLLC/shots/commit/306f4af716294593bc14372586cbcef17e3b736b))

## [1.6.0](https://github.com/PlaybookMediaLLC/shots/compare/founder-hub-v1.5.1...founder-hub-v1.6.0) (2026-11-30)


### Features

* **founder-hub:** integrate Founder Hub into the monorepo with subpath releases ([807c7d8](https://github.com/PlaybookMediaLLC/shots/commit/807c7d86102768f2687fadd38c8f1470137c60ec))
* **founder-hub:** serve releases, updates and plugins from the Shots repository ([33740b4](https://github.com/PlaybookMediaLLC/shots/commit/33740b43255577ed3710a46ba1057ee5b7c38b82))


### Bug Fixes

* **founder-hub:** give the Shots hub roles the access their grants intend ([5021f93](https://github.com/PlaybookMediaLLC/shots/commit/5021f93d3cc424b5d200a692a02914396c49e97a))
* **founder-hub:** harden the release and CI paths found in review ([27ca1f6](https://github.com/PlaybookMediaLLC/shots/commit/27ca1f646fe9a023d5214e83a27f85592df70073))
* **founder-hub:** keep live recovery through snapshot outages and aborted starts ([a729117](https://github.com/PlaybookMediaLLC/shots/commit/a7291175a8c55f55f2f94adbbb282a8310f4fd9d))
* **founder-hub:** keep Nango connection registration service-only ([d68ff16](https://github.com/PlaybookMediaLLC/shots/commit/d68ff16f027cc873b635ca050a2b84c1ea0d3be7))
* **founder-hub:** re-apply a changed bootstrap and stop adopted sessions on abort ([2ce7ec8](https://github.com/PlaybookMediaLLC/shots/commit/2ce7ec804d482c96d970380e16a7ca08e390f866))
* **founder-hub:** regenerate the API OpenAPI document ([bb9d221](https://github.com/PlaybookMediaLLC/shots/commit/bb9d2210e0f475f3cdc03904cceadfde3e1b2a4d))
