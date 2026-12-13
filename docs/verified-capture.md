# Verified release capture

## Choosing the right screen

Link a connection to the GitHub source and environment. Give each feature its
own screen and objective. For Analytics, use a marker that appears only once
the report has loaded, such as `[data-testid=analytics-report]`. Add masks for
sensitive regions and forbidden selectors for error or empty states. In
**Deployment version proof**, supply a same-origin endpoint such as
`/api/version` or an element containing the running commit. Test and activate
that version. A proposal never invents the revision source.

The deployment template targets production. The release planner pages through
active, linked recipes for eligible connections, prioritizing changed file
globs and route names before sending up to 40 candidates to the model. It may
choose up to three or abstain. A release match without version proof requires
an explicit current-state choice. A newly discovered route remains a draft.

## What a replay proves

The Go controller first runs the fixed recipe. On a saved route it matches an
exact link path or a unique observed control of the right kind. It never clicks
a stored selector. The last step records a digest of path, first heading and
selected controls. A stale step hands the remaining action budget to discovery.
The model chooses from the actions the current observation supports. Each
select or search choice refers to one listed control. Shots offers capture
only when the required markers are visible. The browser rechecks the choice
against the live page before acting. Both modes share the browser policy
and a maximum of six actions. A match still
has to pass the account, revision, visible markers, forbidden views, masking
and pixel checks. Vision-enabled recipes also check the six-part rubric against
the current release. A wrong-feature verdict on replay can schedule a fresh
discovery, with the normal attempt, deadline and model limits.

A private original must be stored and the final authorization transaction must
succeed before the cache changes. The lookup is scoped to organization,
recipe ID and definition hash, connection generation, environment and origin.
For recipes without vision, different release evidence stays isolated. A
generic container alone cannot teach a route. Old cache keys are ignored.
Vision verification and release planning can still spend credits on a replay.
Originals, editable drafts and human approval follow the normal release workflow.

**Recent captures** shows the runtime and outcome of each attempt, including
ones that failed before navigation. Historical generic provider records
appear as unknown. A replay hit describes the navigation only. Check the
attempt status to see whether the resulting evidence passed.

## Browserbase and revocation

Configure `PLATFORM_CAPTURE_BROWSERBASE_API_KEY`,
`PLATFORM_CAPTURE_BROWSERBASE_PROJECT_ID` and the same
`PLATFORM_CAPTURE_STATE_KEY` on both services. Use a dedicated test account.
Login writes the connection profile. Capture requests a non-persisting
session, restores the filtered portable state in an isolated context, and
can save rotated portable state only if the connection generation, state
revision and encryption key still agree. Session storage comes from that
sealed state. A successful restore alone does not prove remote profile sync.

The adapter opts out of [session logs and recordings](https://docs.browserbase.com/account/enterprise/zero-data-retention)
and uses [allowed domains](https://docs.browserbase.com/platform/browser/security/allowed-domains)
for top-level navigation. The browser still checks individual requests.
On revoke, Shots first cancels jobs, fences writers and clears local state.
It then closes sessions and [deletes the context](https://docs.browserbase.com/reference/api/delete-a-context).
If deletion fails, the connection stays revoked. Its profile ID remains
available to the resource sweeper until cleanup succeeds.

## Private runner

Keep private targets on their dedicated runner and retain its egress policy.
For a signed-in journey, mount a read-only, access-restricted JSON secret at
`SHOTS_RUNNER_SESSION_FILE`. The object contains `connectionId`, exact
`origin`, `account`, and `state` in the browser.State format. Rotate this
mount at the source. Credentials never enter Temporal. Without a mount, the
existing network-authenticated path remains available.

For discovery, set both `SHOTS_RUNNER_NAVIGATION_MODEL` and
`SHOTS_RUNNER_NAVIGATION_PORT` to use a trusted loopback model implementing
structured chat completions at `/v1/chat/completions`. Only filtered
observations go to this endpoint. The runner controls its own inference
capacity. Without a model, a private job can execute fixed steps and replay
an existing route. Keep the runner on the same version as the worker.
Only digests and action kinds cross the runner boundary for replay. A route
requiring a typed search cannot be cached across that boundary.

## Run a capture with a local vision model

`TestLocalVisionCapture` runs the product capture job against a signed-in
HTTPS sample in Chrome. The only starting step opens the dashboard. The model
gets a goal, filtered controls and a masked, numbered view of the page. It
chooses the next action and when to capture. A hidden feature marker must
become visible, and a separate vision request evaluates the resulting PNG.
The test then activates the recipe, deploys a new revision, renames the
target tab and deploys again to exercise recovery and replay.

Use a disposable migrated PostgreSQL database with `test` in its name.
Set `PUBLISHING_TEST_DATABASE_URL` and `CAPTURE_TEST_CHROME` to that database
and your Chrome executable. Run a trusted local multimodal model that accepts
structured chat completions. For example, with Gemma 3 installed in Ollama,
run the following from the repository root.

```sh
mkdir -p .local/analytics
CAPTURE_LOCAL_VISION=1 SHOTS_RUNNER_NAVIGATION_MODEL=gemma3:4b \
SHOTS_RUNNER_NAVIGATION_PORT=11434 CAPTURE_LIVE_DIR="$PWD/.local/analytics" \
go -C server test -count=1 -v ./internal/product -run '^TestLocalVisionCapture$'
```

The local flag keeps the separate hosted benchmark disabled. Each run
prints the path of a new subdirectory under `CAPTURE_LIVE_DIR`. The four
files are `learn.png`, `replay.png`, `rediscover.png` and
`recovered.png`. The two replays must use zero navigation calls. Each
screenshot still needs a fresh visual check. The test uses local Chrome,
a test credit meter and in-memory object storage. PostgreSQL stores the
verified route within the test workspace. The test removes that workspace
after the run. No hosted browser credentials are needed.

## Comparing providers

Run from the repository root with local Chrome installed.

```sh
go -C server test -v -count=1 ./internal/capture/browser -run '^TestLocalProviderAuthenticatedComparison$'
```

Both adapter fixtures allocate and close through local HTTP endpoints. Real
Chrome performs the identical synthetic login, restore, masked capture,
revision check and expired-session rejection. The logged durations measure
local execution and cannot rank hosted services.

The separate live gate needs both sets of provider credentials, a dedicated
Temporal service and disposable migrated database, and an HTTPS tunnel to
the synthetic fixture port. Set `TEMPORAL_ADDRESS`, `PUBLISHING_TEST_DATABASE_URL`,
`CAPTURE_LIVE_SYNTHETIC_ORIGIN`, `CAPTURE_LIVE_SYNTHETIC_PORT` and
`CAPTURE_LIVE_DIR` in an isolated environment. The following command creates
billable sessions. Use dedicated provider projects with no unrelated sessions.

```sh
CAPTURE_LIVE_COMPARE=1 go -C server test -timeout 35m -count=1 -v ./internal/temporalcapture -run '^TestLiveProviderWorkerAndSignedInCapture$'
```

The gate runs each provider serially with a new tenant. Compare the
per-provider `attempts.json` files and masked PNGs, including deployment
wait, token rotation, expiry, reconnect and cleanup. Browserbase release
acknowledgement is weaker than checking a live session inventory. Confirm
profile flush and deletion with the provider before enabling customer traffic.

## Unresolved navigation

Use the same failed synthetic observation for each candidate. Count a
successful repair only if it results in the expected independently verified
screen and a second run replays without navigation inference. Reject any
candidate that acts outside the observable controls, permitted origin or
shared action budget. The duplicate-label regression is resolved in Go.

| Candidate | Decision for the remaining cases |
| --- | --- |
| [Stagehand v4](https://docs.stagehand.dev/v4/migrations/v3.md) | Try `observe()` as a proposal source for unresolved ambiguous menus. Require a unique mapping to an observed control. Let Shots recheck and execute the action. |
| [Browser Use](https://docs.browser-use.com/cloud/api-v4/runs/create-run.md) | Keep managed runs out of authenticated fallback. A spending cap does not establish the same step bound. Its [domain policy](https://docs.browser-use.com/cloud/browser/network-policies) also includes subdomains. |
| [E2B Desktop](https://docs.e2b.dev/template/examples/desktop.md) | Reserve for an actual desktop or custom runtime requirement. The tested journeys use browser controls. No automatic desktop fallback is enabled. |

This is a contract assessment. No customer data or provider credentials were
used to measure third-party controllers.
