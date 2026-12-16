import { Metadata } from 'next'
import Link from 'next/link'
import { Navigation } from '@/components/landing/Navigation'
import { Footer } from '@/components/landing/Footer'

export const metadata: Metadata = {
  title: 'Privacy Policy',
  description:
    'Privacy Policy for Shots. What stays on your device, what is sent to our server, how ads and analytics use cookies, and how to opt out.',
  alternates: {
    canonical: '/privacy-policy',
  },
}

const CONTACT_EMAIL = 'team@playbookmedia.io'

const linkClassName =
  'text-foreground underline decoration-foreground/30 underline-offset-4 transition-colors hover:decoration-foreground/60'

const INTER =
  "Inter, ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"

function Section({
  id,
  title,
  children,
}: {
  id?: string
  title: string
  children: React.ReactNode
}) {
  return (
    <section id={id} className="scroll-mt-28">
      <h2
        className="mb-3 text-xl font-semibold tracking-[-0.02em] text-foreground"
        style={{ fontFamily: INTER }}
      >
        {title}
      </h2>
      {children}
    </section>
  )
}

function ExternalLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <Link href={href} target="_blank" rel="noopener noreferrer" className={linkClassName}>
      {children}
    </Link>
  )
}

function Code({ children }: { children: React.ReactNode }) {
  return <code className="rounded bg-muted px-1.5 py-0.5 text-[13px]">{children}</code>
}

const THIRD_PARTY_COOKIES = [
  {
    name: 'Google AdSense',
    purpose:
      'Serving ads, limiting how often you see the same ad, measuring ad performance, fraud prevention, and (only where you allow it) ad personalization.',
    policy: 'https://policies.google.com/technologies/ads',
  },
  {
    name: 'PostHog',
    purpose:
      'Product analytics for feature usage when the deployment configures a PostHog key. May store a first-party identifier so repeat visits are recognized.',
    policy: 'https://posthog.com/privacy',
  },
]

export default function PrivacyPolicyPage() {
  return (
    <div className="flex min-h-screen flex-col bg-background text-foreground">
      <Navigation />

      <main className="mx-auto max-w-3xl flex-1 px-6 pb-16 pt-28 sm:pb-24">
        <h1
          className="mb-2 text-3xl font-semibold tracking-[-0.03em] text-foreground sm:text-4xl"
          style={{ fontFamily: INTER }}
        >
          Privacy Policy
        </h1>
        <p className="mb-12 text-sm text-muted-foreground">Last updated: December 14, 2026</p>

        <div className="max-w-none space-y-8">
          <Section title="Overview">
            <p className="mb-3 leading-relaxed text-muted-foreground">
              Shots combines a browser-based image editor with a workspace platform. An
              account and workspace membership are required to use the editor and tools. We store the
              identity, session, membership, and workspace data needed to provide that service.
            </p>
            <p className="leading-relaxed text-muted-foreground">
              Editing, compositing, and preview rendering happen on your device in the browser
              canvas. Several operations do send data off your device. Account and workspace
              operations, export compression, URL capture, tweet import, and remote-image import
              send the data needed for those operations to our servers or the named providers below.
              Public content pages are funded by advertising. We do not sell your personal
              information.
            </p>
          </Section>

          <Section title="What Stays On Your Device">
            <p className="mb-3 leading-relaxed text-muted-foreground">
              Images you import from your device are read in the browser and are never uploaded to
              us for editing. The editor also stores your work in your own browser:
            </p>
            <ul className="list-inside list-disc space-y-2 text-muted-foreground">
              <li>
                <strong className="text-foreground">Drafts:</strong> your in-progress canvas is
                autosaved to IndexedDB and deleted automatically after 7 days.
              </li>
              <li>
                <strong className="text-foreground">Images:</strong> imported images under 500KB are
                kept in local storage so a reload does not lose them. Larger images are held in
                memory only.
              </li>
              <li>
                <strong className="text-foreground">Preferences:</strong> aspect ratio, export
                settings, custom presets, theme, and recent exports.
              </li>
              <li>
                <strong className="text-foreground">Image tools:</strong> the compress, convert,
                resize, crop, rotate, background removal, and video compression tools process files in your browser tab
                and write the result straight to your downloads. Re-encoding also drops embedded
                EXIF metadata such as camera details and GPS location.
              </li>
            </ul>
            <p className="mt-3 leading-relaxed text-muted-foreground">
              None of this reaches our servers. Clearing site data in your browser removes all of
              it.
            </p>
          </Section>

          <Section title="What Leaves Your Device">
            <ul className="list-inside list-disc space-y-3 text-muted-foreground">
              <li>
                <strong className="text-foreground">Account and workspace data:</strong> we store
                your name, email address, authentication and session records, workspace
                memberships, organization settings, audit records, and the releases and assets your
                workspace creates. Access to tenant data is scoped to workspace membership and role.
              </li>
              <li>
                <strong className="text-foreground">Export compression:</strong> when you export,
                the rendered image is sent to our <Code>/api/export</Code> endpoint, recompressed in
                memory with Sharp, and returned to you. It is not written to disk, not stored, and
                not logged. Images above 4MB, and any failure or timeout, fall back to compression
                inside your browser.
              </li>
              <li>
                <strong className="text-foreground">AI generation, assistance, and transcription:</strong>{' '}
                when you use AI features (assistant, release specs, campaign copy, image
                backgrounds, video covers, or audio/video transcription), the prompts, workspace
                brand and product context, screenshots, or audio you submit are sent through{' '}
                <ExternalLink href="https://openrouter.ai">OpenRouter</ExternalLink> to Anthropic
                and Google text, vision, image, and audio models with{' '}
                <Code>data_collection: deny</Code> and Zero Data Retention (<Code>zdr: true</Code>)
                requested so inputs are not used to train models. Workspace administrators can
                supply their own OpenRouter API key (BYOK) or turn off AI features in workspace
                settings.
              </li>
              <li>
                <strong className="text-foreground">OpenUI syntax repair (when enabled):</strong>{' '}
                for managed (non-BYOK) workspaces when an Autofix key is configured on the
                deployment, invalid generated OpenUI blocks and their schema validation errors —
                excluding your raw prompt text — may be sent to{' '}
                <ExternalLink href="https://thesys.dev">Thesys</ExternalLink> OpenUI Autofix solely
                to repair UI markup syntax. BYOK workspaces opt out automatically.
              </li>
              <li>
                <strong className="text-foreground">Onboarding research:</strong> when you run
                automated workspace onboarding, your product name, domain, and submitted public URLs
                may be queried via <ExternalLink href="https://exa.ai">Exa</ExternalLink> to gather
                publicly available product context.
              </li>
              <li>
                <strong className="text-foreground">Automated and authenticated product captures:</strong>{' '}
                for public URL captures, the URL you submit is sent to{' '}
                <ExternalLink href="https://microlink.io">Microlink</ExternalLink>, which loads that
                page and captures it. When your workspace configures automated or signed-in captures
                of your own product surfaces, target URLs and any session cookies, storage state, or
                access headers you explicitly configure for that connection are processed by the
                deployment&apos;s configured capture runner —{' '}
                <ExternalLink href="https://www.cloudflare.com">Cloudflare Browser Run</ExternalLink>
                ,{' '}
                <ExternalLink href="https://www.browserbase.com">Browserbase</ExternalLink> (with
                session logging and recording disabled), or a deployment-configured External Capture
                Sidecar over authenticated HTTPS. Captured screenshots are stored in Cloudflare R2
                scoped to your workspace (or cached by normalized URL hash for public captures).
              </li>
              <li>
                <strong className="text-foreground">Importing a tweet:</strong> the numeric post id
                is sent to X&apos;s public syndication API to fetch the post content that gets
                rendered on your canvas.
              </li>
              <li>
                <strong className="text-foreground">Browser-local ML tools (background removal &amp; PII redaction):</strong>{' '}
                background removal, OCR text scanning, and face detection run entirely inside your
                browser tab — your images are never uploaded. On first use, your browser downloads
                model weights and WebAssembly runtimes from{' '}
                <ExternalLink href="https://huggingface.co">Hugging Face</ExternalLink> (background
                removal weights),{' '}
                <ExternalLink href="https://www.jsdelivr.com">jsDelivr</ExternalLink> (MediaPipe
                face-detection runtime), and{' '}
                <ExternalLink href="https://github.com/naptha/tesseract.js">Tesseract</ExternalLink>{' '}
                language data CDNs. Those hosts receive standard HTTP file requests (including your
                IP address and browser user agent) and never receive your image data.
              </li>
              <li>
                <strong className="text-foreground">Compressing a video:</strong> the video is
                compressed entirely in your browser and is never uploaded. The first time you use
                it, or export a video from the editor, your browser downloads the FFmpeg engine from
                the <ExternalLink href="https://unpkg.com">unpkg</ExternalLink> CDN, which receives
                a standard file request (including your IP address) but no video data. The engine
                is then cached in your browser.
              </li>
              <li>
                <strong className="text-foreground">Remote images:</strong> images referenced by URL
                are fetched through our image proxy, which is restricted to an allowlist of hosts.
              </li>
            </ul>
          </Section>

          <Section id="advertising" title="Advertising">
            <p className="mb-3 leading-relaxed text-muted-foreground">
              Shots shows ads served by Google AdSense on content
              pages such as guides, comparisons, and tool pages. The images you edit are never
              shared with Google or any ad partner.
            </p>
            <ul className="list-inside list-disc space-y-3 text-muted-foreground">
              <li>
                Third-party vendors, including Google, use cookies to serve ads based on your prior
                visits to this website or other websites.
              </li>
              <li>
                Google&apos;s use of advertising cookies enables it and its partners to serve ads to
                you based on your visit to this site and/or other sites on the Internet.
              </li>
              <li>
                You may opt out of personalized advertising by visiting{' '}
                <ExternalLink href="https://www.google.com/settings/ads">
                  Google Ads Settings
                </ExternalLink>{' '}
                or <ExternalLink href="https://myadcenter.google.com">My Ad Center</ExternalLink>.
                You can also opt out of some third-party vendors&apos; use of cookies for
                personalized advertising at{' '}
                <ExternalLink href="https://optout.aboutads.info">aboutads.info</ExternalLink> (US)
                or{' '}
                <ExternalLink href="https://www.youronlinechoices.eu">
                  youronlinechoices.eu
                </ExternalLink>{' '}
                (EU).
              </li>
              <li>
                Google may also work with other certified ad vendors when serving ads here. The list
                of these vendors is available in{' '}
                <ExternalLink href="https://support.google.com/admanager/answer/9012903">
                  Google&apos;s ad technology providers list
                </ExternalLink>
                .
              </li>
              <li>
                Learn more about{' '}
                <ExternalLink href="https://policies.google.com/technologies/partner-sites">
                  how Google uses information from sites or apps that use its services
                </ExternalLink>
                .
              </li>
            </ul>
            <p className="mt-3 leading-relaxed text-muted-foreground">
              If you opt out, you will still see ads, but they will not be personalized based on
              your browsing.
            </p>
          </Section>

          <Section title="Analytics">
            <p className="mb-3 leading-relaxed text-muted-foreground">
              We use analytics to learn which pages and features are useful and to find bugs. We
              look at aggregate numbers, not at individuals.
            </p>
            <ul className="list-inside list-disc space-y-3 text-muted-foreground">
              <li>
                <strong className="text-foreground">PostHog:</strong> when the deployment configures
                a PostHog key, feature usage events, such as which editor controls are used and
                whether an export succeeded. Events never contain your images.
              </li>
            </ul>
          </Section>

          <Section title="Hosting and Security">
            <ul className="list-inside list-disc space-y-3 text-muted-foreground">
              <li>
                <strong className="text-foreground">Hosting and network:</strong> the
                deployment&apos;s hosting, storage, and network providers may process standard
                request metadata, including IP addresses, for security and reliability.
              </li>
              <li>
                <strong className="text-foreground">Rate limiting:</strong> the screenshot API
                stores a one-way hash derived from your client address in Redis for up to 60 seconds
                to enforce its per-minute limit. The raw address is not used as the rate-limit key.
              </li>
            </ul>
          </Section>

          <Section id="cookies" title="Cookies">
            <p className="mb-3 leading-relaxed text-muted-foreground">
              We use secure authentication and session cookies for signed-in users. We also set{' '}
              <Code>NEXT_LOCALE</Code> to remember your language choice.
            </p>
            <p className="mb-3 leading-relaxed text-muted-foreground">
              The following third parties may set cookies or similar identifiers when you visit the
              site:
            </p>
            <ul className="list-inside list-disc space-y-3 text-muted-foreground">
              {THIRD_PARTY_COOKIES.map((vendor) => (
                <li key={vendor.name}>
                  <strong className="text-foreground">{vendor.name}:</strong> {vendor.purpose}{' '}
                  <ExternalLink href={vendor.policy}>Policy</ExternalLink>.
                </li>
              ))}
            </ul>
            <p className="mt-3 leading-relaxed text-muted-foreground">
              You can block or delete cookies in your browser settings. Signing in requires the
              authentication cookies; the other cookies are optional.
            </p>
          </Section>

          <Section title="Consent in the EEA, UK, and Switzerland">
            <p className="leading-relaxed text-muted-foreground">
              If you visit from the European Economic Area, the United Kingdom, or Switzerland, a
              consent message from a Google-certified consent management platform asks for your
              choice before Google and its ad partners use cookies or your data for personalized
              ads. If you decline, Google may still show non-personalized ads, which use cookies
              only for frequency capping, aggregated reporting, and fraud prevention. You can change
              your choice at any time from the &quot;Privacy and cookie settings&quot; link at the
              bottom of the page.
            </p>
          </Section>

          <Section title="Legal Bases">
            <p className="leading-relaxed text-muted-foreground">
              Where data protection laws such as the GDPR apply, we process data on these bases:
              your consent for personalized advertising and non-essential cookies; our legitimate
              interest in keeping the site secure, reliable, and improving it, for request logs,
              rate limiting, and aggregate analytics; and performance of the service you ask for,
              when you use URL capture, tweet import, or export compression.
            </p>
          </Section>

          <Section title="Data Retention">
            <ul className="list-inside list-disc space-y-2 text-muted-foreground">
              <li>
                Images you edit: not stored on our servers unless you save them to your workspace.
                Export compression happens in memory
                and is discarded immediately.
              </li>
              <li>
                Cached URL screenshots: kept so repeat captures are fast, and removed on request for
                pages you control.
              </li>
              <li>
                Account and workspace data: kept while your workspace is active, then deleted after
                the displayed recovery period, except records we must retain for security or legal
                obligations.
              </li>
              <li>Rate-limit entries: up to 60 seconds in Redis.</li>
              <li>
                Analytics and advertising data: retained by each provider under its own policy and
                retention settings.
              </li>
            </ul>
          </Section>

          <Section title="Your Rights">
            <p className="mb-3 leading-relaxed text-muted-foreground">
              Depending on where you live, you may have the right to access, correct, delete, or
              port your personal data, to object to or restrict processing, and to withdraw consent
              at any time. We will help with any request we can act on.
            </p>
            <p className="mb-3 leading-relaxed text-muted-foreground">
              California and other US state residents: we do not sell personal information for
              money. Personalized advertising by Google may be considered &quot;sharing&quot; under
              some state laws; you can opt out using the advertising links above or by emailing us.
            </p>
            <p className="leading-relaxed text-muted-foreground">
              To make a request, email{' '}
              <Link href={`mailto:${CONTACT_EMAIL}`} className={linkClassName}>
                {CONTACT_EMAIL}
              </Link>
              . You also have the right to complain to your local data protection authority.
            </p>
          </Section>

          <Section title="Your Choices">
            <ul className="list-inside list-disc space-y-2 text-muted-foreground">
              <li>
                Clear site data in your browser to remove every draft, image, and preference stored
                locally.
              </li>
              <li>
                Opt out of personalized ads with Google Ads Settings, and block cookies or use a
                content blocker. The editor works without analytics and without ads.
              </li>
              <li>
                Skip URL capture and tweet import if you do not want those requests made. Importing
                images from your device never leaves the browser.
              </li>
              <li>Email us to have a cached screenshot of a page you control removed.</li>
              <li>
                Use the workspace administration controls to request deletion of workspace data,
                subject to the displayed recovery period and records we must retain for security or
                legal obligations.
              </li>
            </ul>
          </Section>

          <Section title="Children">
            <p className="leading-relaxed text-muted-foreground">
              Shots is not directed at children under 13 (or under 16 in the EEA and
              UK), and we do not knowingly collect information from them. Ads on this site are not
              intended for children.
            </p>
          </Section>

          <Section title="Open Source">
            <p className="leading-relaxed text-muted-foreground">
              Shots is open source under the Apache 2.0 license, so every claim on
              this page about how the editor handles your images can be checked
              against its source code.
            </p>
          </Section>

          <Section title="Changes">
            <p className="leading-relaxed text-muted-foreground">
              We update this policy when the site changes, for example when we add or remove a
              third-party service. Changes are reflected on this page with an updated date.
            </p>
          </Section>

          <Section id="google-user-data" title="Google Account and API Data">
            <p className="mb-3 leading-relaxed text-muted-foreground">
              Google integrations are optional and available when enabled in your Shots deployment.
              Google asks for your permission before you sign in, connect an account, or import
              files. We use the data you authorize to provide the following features:
            </p>
            <ul className="mb-3 list-inside list-disc space-y-2 text-muted-foreground">
              <li>
                <strong>Google sign-in:</strong> your Google account ID, name, email address, and
                profile picture identify your Shots account and let you sign in.
              </li>
              <li>
                <strong>YouTube:</strong> channel IDs, names, profile images, video details, and
                performance statistics identify the channel you connect and show its performance in
                your workspace. Shots sends the videos, titles, descriptions, thumbnails, and
                publishing settings you choose to YouTube to publish your posts.
              </li>
              <li>
                <strong>Google Business Profile:</strong> account and location IDs, names,
                addresses, profile images, and performance metrics let you select a business
                location, publish posts to it, and view its performance. Shots sends your post
                content and media to Google for the location you select.
              </li>
              <li>
                <strong>Google Calendar (Shots Founder Hub):</strong> the read-only{' '}
                <Code>calendar.readonly</Code> and <Code>calendar.events.readonly</Code> permissions
                list your calendars and upcoming events so Founder Hub can link meetings to your
                notes. Founder Hub cannot create, edit, or delete Google Calendar events.
              </li>
              <li>
                <strong>Google Drive (Shots &amp; Founder Hub):</strong> the{' '}
                <Code>drive.file</Code> permission accesses only the specific files or folder you
                select through Google Picker (Shots) or Google OnePick (Founder Hub) — to import
                selected media into your Shots workspace or export meeting summaries from Founder
                Hub into your chosen folder. It never reads, edits, or deletes the rest of your
                Google Drive.
              </li>
              <li>
                <strong>Google Meet (Shots Founder Hub):</strong> the read-only{' '}
                <Code>meetings.space.readonly</Code> permission (along with basic OpenID profile and
                email details identifying the connected account) imports transcripts for meetings
                you authorize.
              </li>
            </ul>
            <p className="mb-3 leading-relaxed text-muted-foreground">
              <strong>Storage and retention.</strong> YouTube and Business Profile connections store
              account and location details, publishing records, and collected analytics in your
              workspace. Their access and refresh tokens are encrypted in our database so authorized
              publishing and reporting can run without you keeping a browser open. Shots web Drive
              import keeps its access token in your browser and does not send that token to Shots
              servers; imported file copies are stored as workspace assets. For Shots Founder Hub
              Calendar, Drive, and Meet integrations, OAuth tokens are stored encrypted in Nango and
              fetched meeting context stays local on your device unless you enable end-to-end
              encrypted CloudSync, share a note, or invoke an AI feature. Stored connection data and
              imported content follow the workspace retention described above; disconnecting alone
              does not erase them.
            </p>
            <p className="mb-3 leading-relaxed text-muted-foreground">
              <strong>Use and sharing.</strong> Authorized workspace members can use the connected
              accounts, imported assets, and reports according to their roles. Content you publish
              is sent to the destination you choose, and our hosting and storage providers process
              data to operate Shots. If you choose an AI feature and include imported content, that
              content is sent to OpenRouter and the selected model provider to produce the result
              you request. We do not sell Google user data, use it for advertising, or use it to
              develop, improve, or train generalized AI or ML models. Shots&apos; use and transfer of
              information received from Google APIs adheres to the{' '}
              <ExternalLink href="https://developers.google.com/terms/api-services-user-data-policy">
                Google API Services User Data Policy
              </ExternalLink>
              , including its Limited Use requirements.
            </p>
            <p className="leading-relaxed text-muted-foreground">
              <strong>Revocation and deletion.</strong> You can revoke Shots&apos; authorization in
              your{' '}
              <ExternalLink href="https://myaccount.google.com/connections">
                Google Account connections
              </ExternalLink>{' '}
              to stop further authorized access to Google APIs. Removing a publishing account in
              Shots disables it and cancels its queued posts, and disconnecting a Founder Hub
              Google integration revokes and removes its Nango connection; disconnecting does not
              automatically delete local notes on your device, stored workspace analytics, imported
              file copies, or content already published on Google. To request deletion of Google
              data stored by Shots, email{' '}
              <Link href={`mailto:${CONTACT_EMAIL}`} className={linkClassName}>
                {CONTACT_EMAIL}
              </Link>
              . The workspace retention and legal or security exceptions described above also apply.
            </p>
          </Section>

          <Section title="Instagram and Threads">
            <p className="mb-3 leading-relaxed text-muted-foreground">
              When you connect an Instagram or Threads account, Shots receives its account ID, name,
              username, and profile picture, along with tokens that let it publish the posts you
              approve and read their comments, replies, and insights. Shots stores those tokens
              encrypted.
            </p>
            <p className="leading-relaxed text-muted-foreground">
              To remove this access, remove Shots in your Instagram or Threads account settings, or
              ask Meta to delete your data. Shots then disconnects the account in every workspace,
              cancels the posts waiting to publish on it, and erases its stored tokens, profile, and
              the analytics collected for it. Posts already published and their records stay with
              the workspace that created them.
              Read{' '}
              <Link href="/data-deletion" className={linkClassName}>
                how data deletion works
              </Link>
              .
            </p>
          </Section>

          <Section title="Contact">
            <p className="mb-3 leading-relaxed text-muted-foreground">
              Shots is operated by Playbook Interactive Media, LLC, a Delaware limited liability
              company.
            </p>
            <p className="leading-relaxed text-muted-foreground">
              Questions about this policy or your data: email{' '}
              <Link href={`mailto:${CONTACT_EMAIL}`} className={linkClassName}>
                {CONTACT_EMAIL}
              </Link>{' '}
              or use our{' '}
              <Link href="/contact" className={linkClassName}>
                contact page
              </Link>
              .
            </p>
          </Section>
        </div>
      </main>

      <Footer brandName="Shots" />
    </div>
  )
}
