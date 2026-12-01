import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import test from 'node:test'

const { compareVersions, releaseNotes, planPromotedRelease, publishPromotedRelease } =
  createRequire(import.meta.url)('../../../../dev/release-flow.cjs')
const repository = 'PlaybookMediaLLC/screenshot-studio'
const notFound = () => Object.assign(new Error('Not found'), { status: 404 })
const changelog =
  '## [2.37.0](url) (2026-10-24)\n\n### Features\n\n* Approved change\n\n## 2.36.4\n\nOld change'

type FixtureOptions = {
  existing?: boolean
  tagSha?: string
  squash?: boolean
  fork?: boolean
  direct?: boolean
  sourceTree?: string
  latestVersion?: string
  releases?: Array<{ tag_name: string; draft?: boolean; prerelease?: boolean }>
  preparationBranch?: string
  cleanupFailure?: boolean
}

function fixture(options: FixtureOptions = {}) {
  const writes: Array<Record<string, unknown>> = []
  const cleanup: number[] = []
  const tagged: number[] = []
  const labels: { listed: string[]; added: string[]; removed: string[] } = {
    listed: [],
    added: [],
    removed: [],
  }
  const promotion = {
    merged_at: '2026-10-24T17:00:00Z',
    merge_commit_sha: 'main-sha',
    base: { ref: 'main' },
    head: { ref: 'develop', repo: { full_name: options.fork ? 'outsider/fork' : repository } },
  }
  const github = {
    paginate: async (
      method: (params: Record<string, unknown>) => Promise<unknown[]>,
      params: Record<string, unknown>
    ) => method(params),
    rest: {
      repos: {
        getCommit: async ({ ref }: { ref: string }) => ({
          data:
            ref === 'main-sha'
              ? {
                  parents: options.squash
                    ? [{ sha: 'base' }]
                    : [{ sha: 'base' }, { sha: 'promoted-sha' }],
                  commit: { tree: { sha: 'tree' } },
                }
              : { commit: { tree: { sha: options.sourceTree ?? 'tree' } } },
        }),
        listPullRequestsAssociatedWithCommit: async () => (options.direct ? [] : [promotion]),
        getReleaseByTag: async () => {
          if (!options.existing) throw notFound()
          return { data: { draft: false, prerelease: false } }
        },
        listReleases: async () =>
          options.releases ?? [{ tag_name: options.latestVersion ?? 'v2.36.4' }],
        compareCommits: async ({ base }: { base: string }) => ({
          data: { status: base === 'future-sha' ? 'diverged' : 'ahead' },
        }),
        createRelease: async (input: Record<string, unknown>) => {
          writes.push(input)
        },
      },
      git: {
        getRef: async () => {
          const sha = options.tagSha ?? (options.existing ? 'promoted-sha' : null)
          if (!sha) throw notFound()
          return { data: { object: { type: 'commit', sha } } }
        },
      },
      issues: {
        listForRepo: async ({ labels: label }: { labels: string }) => {
          labels.listed.push(label)
          return [
            { number: 10, pull_request: {} },
            { number: 11, pull_request: {} },
            { number: 12 },
          ]
        },
        addLabels: async ({
          issue_number,
          labels: added,
        }: {
          issue_number: number
          labels: string[]
        }) => {
          labels.added.push(...added)
          tagged.push(issue_number)
        },
        removeLabel: async ({ issue_number, name }: { issue_number: number; name: string }) => {
          if (options.cleanupFailure) throw new Error('Provider unavailable after publication')
          labels.removed.push(name)
          cleanup.push(issue_number)
        },
      },
      pulls: {
        get: async ({ pull_number }: { pull_number: number }) => ({
          data: {
            merged_at: '2026-10-24T16:00:00Z',
            base: { ref: 'develop' },
            head: {
              ref:
                options.preparationBranch ??
                'release-please--branches--develop--components--screenshot-studio',
              repo: { full_name: repository },
            },
            merge_commit_sha: pull_number === 10 ? 'prepared-sha' : 'future-sha',
          },
        }),
      },
    },
  }
  const input = {
    github,
    context: {
      ref: 'refs/heads/main',
      sha: 'main-sha',
      repo: { owner: 'PlaybookMediaLLC', repo: 'screenshot-studio' },
    },
    core: { info: () => {} },
    version: '2.37.0',
    changelog,
  }
  return { input, writes, cleanup, tagged, labels }
}

test('branch policy accepts work into develop and same-repository promotions only', () => {
  const workflow = readFileSync('../../../.github/workflows/branch-policy.yml', 'utf8')
  const script = workflow
    .split('script: |\n')[1]
    .split('\n')
    .map((line) => line.slice(12))
    .join('\n')
  const evaluate = new Function('context', 'core', script)
  for (const [base, head, headRepo, allowed] of [
    ['develop', 'feature/a', repository, true],
    ['develop', 'fix/a', 'outsider/fork', true],
    ['main', 'develop', repository, true],
    ['main', 'feature/a', repository, false],
    ['main', 'develop', 'outsider/fork', false],
    ['main', 'release-please--branches--main', repository, false],
    ['upstream', 'feature/a', repository, false],
  ] as const) {
    const errors: string[] = []
    evaluate(
      {
        payload: {
          pull_request: {
            base: { ref: base, repo: { full_name: repository } },
            head: { ref: head, repo: { full_name: headRepo } },
          },
        },
      },
      { info: () => {}, setFailed: (message: string) => errors.push(message) }
    )
    assert.equal(errors.length === 0, allowed, `${headRepo}:${head} -> ${base}`)
  }
  assert.doesNotMatch(workflow, /actions\/checkout/)
})

test('release versions use numeric ordering and exact changelog sections', () => {
  assert.equal(compareVersions('2.10.0', '2.9.9'), 1)
  assert.equal(compareVersions('2.1.0', '2.1.0'), 0)
  assert.equal(releaseNotes(changelog, '2.37.0'), '### Features\n\n* Approved change')
  assert.throws(() => compareVersions('02.1.0', '2.1.0'))
  assert.throws(() => compareVersions('2.1.0-beta.1', '2.1.0'))
  assert.throws(() => releaseNotes(changelog, '3.0.0'))
})

test('publication pins the promoted commit and clears only included preparation PRs', async () => {
  const state = fixture()
  const result = await publishPromotedRelease(state.input)
  assert.deepEqual(result, { created: true, tag: 'v2.37.0', sha: 'promoted-sha' })
  assert.equal(state.writes[0].target_commitish, 'promoted-sha')
  assert.equal(state.writes[0].tag_name, 'v2.37.0')
  assert.equal(state.writes[0].body, '### Features\n\n* Approved change')
  assert.deepEqual(state.cleanup, [10])
})

for (const [name, options] of [
  ['direct main push', { direct: true }],
  ['fork named develop', { fork: true }],
  ['squashed promotion', { squash: true }],
  ['different promoted tree', { sourceTree: 'unreviewed-tree' }],
  ['version regression', { latestVersion: 'v3.0.0' }],
  ['conflicting existing tag', { tagSha: 'different-sha' }],
] as const) {
  test(`publication rejects ${name} before any release write`, async () => {
    const state = fixture(options)
    await assert.rejects(() => publishPromotedRelease(state.input))
    assert.deepEqual(state.writes, [])
    assert.deepEqual(state.cleanup, [])
  })
}

test('develop can prepare but cannot publish a release', async () => {
  const state = fixture()
  state.input.context.ref = 'refs/heads/develop'
  await assert.rejects(() => publishPromotedRelease(state.input), /only be published from main/)
  assert.deepEqual(state.writes, [])
})

test('retry after successful publication performs cleanup without recreating a release', async () => {
  const first = fixture({ cleanupFailure: true })
  await assert.rejects(() => publishPromotedRelease(first.input), /Provider unavailable/)
  assert.equal(first.writes.length, 1)
  assert.deepEqual(first.tagged, [10])
  const retry = fixture({ existing: true })
  assert.equal((await publishPromotedRelease(retry.input)).created, false)
  assert.deepEqual(retry.writes, [])
  assert.deepEqual(retry.cleanup, [10])
})

test('an existing tag outside promoted history fails without cleanup', async () => {
  const state = fixture({ existing: true, tagSha: 'future-sha' })
  await assert.rejects(() => publishPromotedRelease(state.input), /published ancestor/)
  assert.deepEqual(state.cleanup, [])
})

const founderHubChangelog = '## [1.6.0](url) (2026-12-01)\n\n### Features\n\n* Desktop change'

test('a Founder Hub release marked latest cannot break the Shots version check', async () => {
  const state = fixture({
    releases: [
      { tag_name: 'founder-hub-v9.9.9' },
      { tag_name: 'founder-hub-models-v0', prerelease: true },
      { tag_name: 'v2.36.4' },
    ],
  })
  const result = await publishPromotedRelease(state.input)
  assert.equal(result.tag, 'v2.37.0')
  assert.equal(state.writes[0].make_latest, 'true')
})

test('a Founder Hub release is tagged on the promoted commit and never marked latest', async () => {
  const state = fixture({
    releases: [{ tag_name: 'v2.36.4' }, { tag_name: 'founder-hub-v1.5.1' }],
    preparationBranch: 'release-please--branches--develop--components--founder-hub',
  })
  const result = await publishPromotedRelease({
    ...state.input,
    component: 'founder-hub',
    version: '1.6.0',
    changelog: founderHubChangelog,
  })
  assert.deepEqual(result, { created: true, tag: 'founder-hub-v1.6.0', sha: 'promoted-sha' })
  assert.equal(state.writes[0].make_latest, 'false')
  assert.equal(state.writes[0].name, 'Shots Founder Hub 1.6.0')
  assert.equal(state.writes[0].body, '### Features\n\n* Desktop change')
  assert.deepEqual(state.cleanup, [10])
})

test('component versions are independent: Founder Hub 2.36.4 is not a Shots regression', async () => {
  const state = fixture({ releases: [{ tag_name: 'v2.36.4' }, { tag_name: 'founder-hub-v1.5.1' }] })
  const plan = await planPromotedRelease({
    ...state.input,
    component: 'founder-hub',
    version: '2.0.0',
    changelog: '## 2.0.0\n\n* Major change',
  })
  assert.equal(plan.exists, false)
  assert.equal(plan.tag, 'founder-hub-v2.0.0')
})

test('a Founder Hub version not newer than its last release is rejected', async () => {
  const state = fixture({ releases: [{ tag_name: 'v9.0.0' }, { tag_name: 'founder-hub-v1.6.0' }] })
  await assert.rejects(
    () =>
      publishPromotedRelease({
        ...state.input,
        component: 'founder-hub',
        version: '1.6.0',
        changelog: founderHubChangelog,
      }),
    /newer than the latest/
  )
  assert.deepEqual(state.writes, [])
})

test('each component moves only its own preparation PRs to tagged', async () => {
  const shots = fixture({
    preparationBranch: 'release-please--branches--develop--components--founder-hub',
  })
  await publishPromotedRelease(shots.input)
  assert.deepEqual(shots.cleanup, [])
  const founderHub = fixture({ releases: [] })
  await publishPromotedRelease({
    ...founderHub.input,
    component: 'founder-hub',
    version: '1.6.0',
    changelog: founderHubChangelog,
  })
  assert.deepEqual(founderHub.cleanup, [])
})

test('planning a release writes nothing and reports an existing release', async () => {
  const state = fixture({ existing: true })
  const plan = await planPromotedRelease({ ...state.input, component: 'founder-hub' })
  assert.equal(plan.exists, true)
  assert.deepEqual(state.writes, [])
  assert.deepEqual(state.tagged, [])
})

test('an unknown component is refused', async () => {
  const state = fixture()
  await assert.rejects(
    () => publishPromotedRelease({ ...state.input, component: 'mobile' }),
    /Unknown release component/
  )
})

test('each component reads and moves only its own Release Please labels', async () => {
  const shots = fixture()
  await publishPromotedRelease(shots.input)
  assert.deepEqual(shots.labels, {
    listed: ['autorelease: pending'],
    added: ['autorelease: tagged'],
    removed: ['autorelease: pending'],
  })
  const founderHub = fixture({
    releases: [],
    preparationBranch: 'release-please--branches--develop--components--founder-hub',
  })
  await publishPromotedRelease({
    ...founderHub.input,
    component: 'founder-hub',
    version: '1.6.0',
    changelog: founderHubChangelog,
  })
  assert.deepEqual(founderHub.labels, {
    listed: ['autorelease: founder-hub pending'],
    added: ['autorelease: founder-hub tagged'],
    removed: ['autorelease: founder-hub pending'],
  })
})

test('an imported Founder Hub tag with no release, behind the promotion, is already released', async () => {
  // founder-hub-v1.5.1 came over from dante-founder-hub as a tag only.
  const state = fixture({ tagSha: 'imported-sha', releases: [{ tag_name: 'v2.36.4' }] })
  const plan = await planPromotedRelease({
    ...state.input,
    component: 'founder-hub',
    version: '1.5.1',
  })
  assert.equal(plan.exists, true)
  assert.equal(plan.sha, 'imported-sha')
  const publish = await publishPromotedRelease({
    ...state.input,
    component: 'founder-hub',
    version: '1.5.1',
  })
  assert.equal(publish.created, false)
  assert.deepEqual(state.writes, [])
})

test('a Shots tag with no release on another commit still fails', async () => {
  const state = fixture({ tagSha: 'imported-sha' })
  await assert.rejects(
    () => planPromotedRelease(state.input),
    /already points to a different commit/
  )
})

test('a release without a changelog section fails at planning, before any build', async () => {
  const state = fixture({ releases: [] })
  await assert.rejects(
    () =>
      planPromotedRelease({
        ...state.input,
        component: 'founder-hub',
        version: '1.6.0',
        changelog: '## 1.5.9\n\n* Older',
      }),
    /no section for 1\.6\.0/
  )
  assert.deepEqual(state.writes, [])
})
