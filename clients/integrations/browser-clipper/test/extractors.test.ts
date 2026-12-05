import { describe, expect, it } from 'vitest'
import { extractDocument } from '../src/lib/extractors/generic'
import {
  buildObsidianUri,
  buildSafeFilename,
  buildSwipeContent,
  renderClipMarkdown,
} from '../src/lib/extractors/markdown'
import {
  cleanSourceUrl,
  detectPlatform,
  normalizeShotsOrigin,
  originToHostPattern,
} from '../src/lib/extractors/platform'

function parseHtml(html: string): Document {
  return new DOMParser().parseFromString(html, 'text/html')
}

describe('platform & URL safety helpers', () => {
  it('detects supported platforms accurately including mobile subdomains', () => {
    expect(detectPlatform('https://x.com/founder/status/123')).toBe('x')
    expect(detectPlatform('https://twitter.com/founder/status/123')).toBe('x')
    expect(detectPlatform('https://mobile.twitter.com/founder/status/123')).toBe('x')
    expect(detectPlatform('https://www.linkedin.com/posts/abc')).toBe('linkedin')
    expect(detectPlatform('https://bsky.app/profile/alice.bsky.social/post/1')).toBe('bluesky')
    expect(detectPlatform('https://news.ycombinator.com/item?id=42')).toBe('hackernews')
    expect(detectPlatform('https://www.reddit.com/r/SaaS/comments/1/test/')).toBe('reddit')
    expect(detectPlatform('https://github.com/PlaybookMediaLLC/shots/releases/tag/v1')).toBe('github')
    expect(detectPlatform('https://shots.playbookmedia.io/changelog')).toBe('web')
  })

  it('strips tracking parameters without breaking semantic query params on non-X sites', () => {
    expect(cleanSourceUrl('https://x.com/alice/status/99?s=20&t=abc&utm_source=x')).toBe(
      'https://x.com/alice/status/99'
    )
    expect(cleanSourceUrl('https://news.ycombinator.com/item?id=12345&utm_medium=social')).toBe(
      'https://news.ycombinator.com/item?id=12345'
    )
    expect(cleanSourceUrl('https://youtube.com/watch?v=123&t=45s&s=1')).toBe(
      'https://youtube.com/watch?v=123&t=45s&s=1'
    )
    expect(cleanSourceUrl('javascript:alert(1)')).toBe('')
  })

  it('enforces https or localhost/127.0.0.1 for Shots origin and strips ports for host patterns', () => {
    expect(normalizeShotsOrigin('   ')).toBe('https://shots.playbookmedia.io')
    expect(normalizeShotsOrigin('https://shots.playbookmedia.io/publish')).toBe(
      'https://shots.playbookmedia.io'
    )
    expect(normalizeShotsOrigin('http://localhost:3000/')).toBe('http://localhost:3000')
    expect(normalizeShotsOrigin('http://127.0.0.1:3000')).toBe('http://127.0.0.1:3000')
    expect(originToHostPattern('http://localhost:3000')).toBe('http://localhost/*')
    expect(originToHostPattern('https://shots.corp.example:8443')).toBe(
      'https://shots.corp.example/*'
    )
    expect(() => normalizeShotsOrigin('http://[::1]:3000')).toThrow(/https:\/\//i)
    expect(() => normalizeShotsOrigin('http://example.com')).toThrow(/https:\/\//i)
    expect(() => normalizeShotsOrigin('javascript:alert(1)')).toThrow()
  })
})

describe('X visible-DOM extractor', () => {
  it('extracts a visible self-thread, resolves t.co links, isolates quote tweets, and stops at other authors', () => {
    const html = `
      <main>
        <article data-testid="tweet">
          <div data-testid="User-Name">
            <span>Alice Founder</span><span>@alice</span>
          </div>
          <div data-testid="tweetText">Shipped release kits <img alt="🚀" src="emoji.png" /> read <a href="https://t.co/xyz">shots.playbookmedia.io/docs</a></div>
          <div role="link">
            <span>@bob</span>
            <div data-testid="tweetText">Release handoffs are broken.</div>
          </div>
          <div data-testid="tweetPhoto"><img src="https://pbs.twimg.com/media/abc.png" /></div>
        </article>
        <article data-testid="tweet">
          <div data-testid="User-Name"><span>Alice Founder</span><span>@alice</span></div>
          <div data-testid="tweetText">2/ Every claim links back to verified screenshots.</div>
        </article>
        <article data-testid="tweet">
          <div data-testid="User-Name"><span>Charlie</span><span>@charlie</span></div>
          <div data-testid="tweetText">Nice launch!</div>
        </article>
      </main>
    `
    const doc = extractDocument(
      parseHtml(html),
      'https://x.com/alice/status/1001?s=20',
      '',
      '2026-12-04T10:10:00.000Z'
    )

    expect(doc.platform).toBe('x')
    expect(doc.authorHandle).toBe('@alice')
    expect(doc.authorName).toBe('Alice Founder')
    expect(doc.sourceUrl).toBe('https://x.com/alice/status/1001')
    expect(doc.posts).toHaveLength(2)
    expect(doc.posts[0]?.text).toContain(
      'Shipped release kits 🚀 read https://shots.playbookmedia.io/docs'
    )
    expect(doc.posts[0]?.text).not.toContain('Release handoffs are broken.')
    expect(doc.posts[0]?.quotedAuthor).toBe('@bob')
    expect(doc.posts[0]?.quotedText).toBe('Release handoffs are broken.')
    expect(doc.posts[0]?.imageUrls).toEqual(['https://pbs.twimg.com/media/abc.png'])
    expect(doc.posts[1]?.text).toBe('2/ Every claim links back to verified screenshots.')
    expect(doc.tags).toEqual(['clipper', 'x', 'thread'])

    const markdown = renderClipMarkdown(doc, { includeFrontmatter: true })
    expect(markdown).toContain('---')
    expect(markdown).toContain('author_handle: "@alice"')
    expect(markdown).toContain('> **Quoted @bob:**')
    expect(markdown).toContain('![Attachment 1](https://pbs.twimg.com/media/abc.png)')
    expect(markdown).toContain('\n---\n')

    // User edits via bodyOverride must override multi-post threads too.
    const editedMd = renderClipMarkdown(doc, {
      includeFrontmatter: false,
      bodyOverride: 'Custom edited thread summary',
    })
    expect(editedMd).not.toContain('captured_at:')
    expect(editedMd).toContain('Custom edited thread summary')
    expect(editedMd).not.toContain('2/ Every claim')
  })

  it('extracts only the first tweet on non-status timeline pages and handles X long-form articles', () => {
    const timelineHtml = `
      <article data-testid="tweet">
        <div data-testid="User-Name"><span>Alice</span><span>@alice</span></div>
        <div data-testid="tweetText">First feed post</div>
      </article>
      <article data-testid="tweet">
        <div data-testid="User-Name"><span>Bob</span><span>@bob</span></div>
        <div data-testid="tweetText">Second feed post</div>
      </article>
    `
    const timelineDoc = extractDocument(
      parseHtml(timelineHtml),
      'https://x.com/home',
      '',
      '2026-12-04T10:10:00.000Z'
    )
    expect(timelineDoc.posts).toHaveLength(1)
    expect(timelineDoc.posts[0]?.text).toBe('First feed post')

    const articleHtml = `
      <div data-testid="twitterArticleReadView">
        <h1>Why Release Readiness Beats Ad-Hoc Changelogs</h1>
        <p>First paragraph of the article.</p>
        <h2>Key Takeaways</h2>
        <ul><li><p>Verify claims before publishing</p></li></ul>
      </div>
    `
    const articleDoc = extractDocument(
      parseHtml(articleHtml),
      'https://x.com/alice/status/2001',
      '',
      '2026-12-04T10:10:00.000Z'
    )
    expect(articleDoc.title).toBe('Why Release Readiness Beats Ad-Hoc Changelogs')
    expect(articleDoc.posts[0]?.text).toContain('## Key Takeaways')
    expect(articleDoc.posts[0]?.text).toContain('- Verify claims before publishing')
    expect(articleDoc.posts[0]?.text.match(/Verify claims before publishing/g)).toHaveLength(1)
    expect(articleDoc.tags).toContain('article')
  })
})

describe('multi-platform extractors & local exports', () => {
  it('extracts LinkedIn, Bluesky (via sourceUrl handle), Reddit, Hacker News, GitHub, and generic web', () => {
    const liDoc = extractDocument(
      parseHtml(`
        <div class="feed-shared-update-v2">
          <div class="update-components-actor__name"><span aria-hidden="true">Jane PMM</span></div>
          <div class="update-components-text">B2B launches fail on stale screenshots.</div>
        </div>
      `),
      'https://www.linkedin.com/posts/janepmm-123',
      '',
      '2026-12-04T10:00:00.000Z'
    )
    expect(liDoc.platform).toBe('linkedin')
    expect(liDoc.authorName).toBe('Jane PMM')
    expect(liDoc.posts[0]?.text).toBe('B2B launches fail on stale screenshots.')

    const bskyDoc = extractDocument(
      parseHtml('<div data-testid="postText">Launching v2 on Bluesky today!</div>'),
      'https://bsky.app/profile/alice.bsky.social/post/abc123',
      '',
      '2026-12-04T10:00:00.000Z'
    )
    expect(bskyDoc.platform).toBe('bluesky')
    expect(bskyDoc.authorHandle).toBe('@alice.bsky.social')
    expect(bskyDoc.posts[0]?.text).toBe('Launching v2 on Bluesky today!')

    const redditDoc = extractDocument(
      parseHtml(`
        <shreddit-post author="saas_founder">
          <h1>How we cut launch prep time in half</h1>
          <div slot="text-body">We stopped pasting screenshots into five docs.</div>
        </shreddit-post>
      `),
      'https://www.reddit.com/r/SaaS/comments/1/how_we_cut/',
      '',
      '2026-12-04T10:00:00.000Z'
    )
    expect(redditDoc.platform).toBe('reddit')
    expect(redditDoc.authorHandle).toBe('u/saas_founder')
    expect(redditDoc.posts[0]?.text).toContain('We stopped pasting screenshots into five docs.')

    const hnDoc = extractDocument(
      parseHtml(`
        <table class="fatitem">
          <tr class="athing"><td class="title"><span class="titleline"><a href="https://example.com">Show HN: Shots</a></span></td></tr>
          <tr><td><a class="hnuser">dyomba</a></td></tr>
          <tr><td><div class="toptext">We built release kits for B2B SaaS teams.</div></td></tr>
        </table>
      `),
      'https://news.ycombinator.com/item?id=999',
      '',
      '2026-12-04T10:00:00.000Z'
    )
    expect(hnDoc.platform).toBe('hackernews')
    expect(hnDoc.authorHandle).toBe('dyomba')
    expect(hnDoc.posts[0]?.text).toContain('We built release kits for B2B SaaS teams.')

    const ghDoc = extractDocument(
      parseHtml(`
        <title>Release v2.0 · PlaybookMediaLLC/shots</title>
        <a class="author">yoanyombapro1234</a>
        <div class="markdown-body"><h2>Added</h2><ul><li><p>Browser Clipper</p></li></ul></div>
      `),
      'https://github.com/PlaybookMediaLLC/shots/releases/tag/v2.0',
      '',
      '2026-12-04T10:00:00.000Z'
    )
    expect(ghDoc.platform).toBe('github')
    expect(ghDoc.authorHandle).toBe('@yoanyombapro1234')
    expect(ghDoc.posts[0]?.text).toContain('## Added')
    expect(ghDoc.posts[0]?.text.match(/Browser Clipper/g)).toHaveLength(1)

    const webWithBadOgImage = extractDocument(
      parseHtml(`
        <meta property="og:title" content="Changelog: Q4" />
        <meta property="og:image" content="javascript:alert(1)" />
        <article><p>Long text</p></article>
      `),
      'https://shots.playbookmedia.io/docs',
      'Highlighted quote for Swipe File',
      '2026-12-04T10:00:00.000Z'
    )
    expect(webWithBadOgImage.posts[0]?.imageUrls).toEqual([])
    expect(webWithBadOgImage.selection).toBe('Highlighted quote for Swipe File')
    expect(buildSwipeContent(webWithBadOgImage)).toBe('Highlighted quote for Swipe File')
    expect(renderClipMarkdown(webWithBadOgImage)).toContain('title: "Changelog: Q4"')
  })

  it('builds safe filenames, Obsidian URIs, and caps swipe content at 5000 chars', () => {
    const longText = 'A'.repeat(15_000)
    const doc = extractDocument(
      parseHtml(`<title>Big Release Note!</title><article><p>${longText}</p></article>`),
      'https://shots.playbookmedia.io/blog/big-release',
      '',
      '2026-12-04T10:00:00.000Z'
    )

    expect(buildSafeFilename(doc)).toBe('2026-12-04-big-release-note.md')
    expect(buildSwipeContent(doc).length).toBe(5_000)

    const { uri, truncated } = buildObsidianUri(doc, {
      vault: 'FounderVault',
      folder: 'Shots Clips',
    })
    expect(truncated).toBe(true)
    expect(uri.startsWith('obsidian://new?')).toBe(true)
    expect(uri).toContain('vault=FounderVault')
    expect(uri).toContain('file=Shots+Clips%2F2026-12-04-big-release-note')
  })
})
