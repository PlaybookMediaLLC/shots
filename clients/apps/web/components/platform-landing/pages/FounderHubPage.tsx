import { ArrowUpRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowUpRight'
import { DownloadSimpleIcon } from '@phosphor-icons/react/dist/ssr/DownloadSimple'
import { publicImageUrl } from '@/lib/assets/public-image'
import {
  FOUNDER_HUB_DOWNLOADS,
  type FounderHubReleaseMeta,
} from '@/lib/marketing/founder-hub-downloads'
import { cn } from '@/lib/utils'
import { FaqBlock, LinkCards, MarketingShell, RowTable, type Faq } from '../blocks'
import { FounderHubDownloadStage } from '../FounderHubDownloadStage'
import { MONO, MUTED, Section, SectionIntro } from '../primitives'

const GUARANTEES = [
  {
    title: 'Zero meeting bots',
    detail: 'System audio + mic',
    body: 'Captures audio directly on your machine. Nothing joins your Zoom, Meet, or Teams call and nothing appears in the participant list.',
  },
  {
    title: 'Local SQLite and plain files',
    detail: 'Readable on disk',
    body: 'Sessions, notes, and transcripts live in SQLite on your computer, with local audio files and Markdown export whenever you want it.',
  },
  {
    title: 'On-device or bring your own AI',
    detail: 'Separate STT & LLM',
    body: 'Run built-in Soniqo or Apple Speech on Apple Silicon, or point transcription and summaries at Ollama, LM Studio, your own API key, or hosted providers.',
  },
  {
    title: 'Connected to your Shots workspace',
    detail: 'Desktop + sfh CLI',
    body: 'Sign in with your Shots account to sync device preferences, turn voice notes into drafts, or automate local workflows through the bundled sfh CLI and MCP server.',
  },
] as const

const WHAT_RUNS_WHERE = [
  {
    label: 'Audio capture & recording',
    cells: ['Your device', 'Microphone and system audio captured locally; no meeting bot'],
  },
  {
    label: 'Transcription',
    cells: [
      'Your device or chosen provider',
      'On-device Soniqo / Apple Speech on Apple Silicon, or your configured STT provider',
    ],
  },
  {
    label: 'Notes & transcript storage',
    cells: ['Local SQLite + local files', 'Readable on disk with Markdown export built in'],
  },
  {
    label: 'AI summaries & chat',
    cells: [
      'Your choice',
      'Local OpenAI-compatible server (Ollama, LM Studio), your API key, or optional hosted AI',
    ],
  },
  {
    label: 'Sync & workspace settings',
    cells: [
      'Opt-in via Shots account',
      'Encrypted CloudSync and remote device settings stay off until enabled',
    ],
  },
]

const FAQS: Faq[] = [
  {
    q: 'Should I download Apple Silicon or Intel on macOS?',
    a: 'Open Apple menu → About This Mac. If Chip shows Apple M1, M2, M3, or M4, download Apple Silicon. If Processor says Intel, download Intel. Both builds require macOS 15 or later, are Developer ID signed and Apple notarized, and ship with published SHA-256 checksums and signed Tauri updater manifests.',
  },
  {
    q: 'Why does Windows SmartScreen prompt on the EXE installer?',
    a: 'Windows support is in beta and the installer does not yet carry an Authenticode certificate. Verify the file hash against SHA256SUMS if you like, then choose More info → Run anyway to complete installation.',
  },
  {
    q: 'Which Linux package should I pick?',
    a: 'On Debian or Ubuntu, add the signed APT repository so updates arrive through apt upgrade, or install the matching x64 / ARM64 .deb directly with sudo apt install. For Fedora, Nix, or portable installs, use the x64 or ARM64 AppImage. Arch users can build the maintained shots-founder-hub-bin PKGBUILD.',
  },
  {
    q: 'Does every AI feature run offline after downloading?',
    a: 'Audio capture and local SQLite storage always work offline. Built-in Soniqo, Apple Speech, and on-device file transcription require supported Apple Silicon hardware. On Intel Macs, Windows, and Linux, connect a local server (such as Ollama or LM Studio) or a hosted provider in Settings → Transcription and Settings → Intelligence.',
  },
  {
    q: 'How do automatic updates work?',
    a: 'The desktop app checks the signed Shots Founder Hub updater feed automatically when a new stable release ships. On Debian and Ubuntu using the APT repository, updates also ship through standard apt upgrade.',
  },
  {
    q: 'When are iOS and Android apps coming?',
    a: 'Mobile companion apps for iPhone, iPad, and Android are in active development and not publicly listed on the App Store or Google Play yet. Desktop builds for macOS, Windows, and Linux are available now.',
  },
]

const INLINE_FOCUS =
  'rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/35'

/** /founder-hub: public Shots Founder Hub overview and cross-platform desktop download page. */
export function FounderHubPage({ release }: { release: FounderHubReleaseMeta }) {
  const logoUrl = publicImageUrl('/logo-mark.png')

  return (
    <MarketingShell
      finale={{
        lead: 'Connect Founder Hub',
        trail: 'to your Shots workspace.',
      }}
    >
      <FounderHubDownloadStage logoUrl={logoUrl} release={release} />

      <Section id="all-downloads">
        <SectionIntro
          body="Every desktop installer comes from the same verified release and ships with a matching SHA-256 checksum."
          label="All devices"
          lead="Every supported platform,"
          trail="from one release."
        />
        <div className="mt-20">
          <RowTable
            caption="Shots Founder Hub downloads across all supported devices"
            head={['Platform', 'Architecture', 'Status', 'Installer']}
            rows={FOUNDER_HUB_DOWNLOADS.map((item) => ({
              label: item.label,
              cells: [
                `${item.architecture} · ${item.requirements}`,
                item.badge ?? 'Stable',
                item.available && item.url ? (
                  <span className="inline-flex items-center gap-3 whitespace-nowrap">
                    <a
                      href={item.url}
                      rel="noopener noreferrer"
                      target={item.externalActionLabel ? '_blank' : undefined}
                      aria-label={
                        item.externalActionLabel
                          ? `${item.externalActionLabel} for ${item.label}`
                          : `Download ${item.label} (${item.format})`
                      }
                      className={cn(
                        'inline-flex items-center gap-1.5 text-white underline-offset-4 hover:underline',
                        INLINE_FOCUS
                      )}
                    >
                      {item.externalActionLabel ? (
                        <>
                          <span>{item.externalActionLabel}</span>
                          <ArrowUpRightIcon aria-hidden={true} className="size-3.5" />
                        </>
                      ) : (
                        <>
                          <DownloadSimpleIcon aria-hidden={true} className="size-3.5" />
                          <span>Download {item.format}</span>
                        </>
                      )}
                    </a>
                    {item.checksumUrl ? (
                      <a
                        href={item.checksumUrl}
                        rel="noopener noreferrer"
                        aria-label={`Download SHA-256 checksum for ${item.label}`}
                        className={cn(
                          MONO,
                          'text-[12px] underline-offset-4 hover:text-white hover:underline',
                          MUTED,
                          INLINE_FOCUS
                        )}
                      >
                        SHA-256
                      </a>
                    ) : null}
                  </span>
                ) : (
                  <span className={MUTED}>Coming soon</span>
                ),
              ],
            }))}
          />
          <p className={cn('mt-6 text-[13.5px]', MUTED)}>
            Verify any installer with{' '}
            <a
              href={release.checksumsUrl}
              rel="noopener noreferrer"
              className={cn(
                MONO,
                'text-white/80 underline-offset-4 hover:text-white hover:underline',
                INLINE_FOCUS
              )}
            >
              SHA256SUMS
            </a>{' '}
            or browse tagged builds on{' '}
            <a
              href={release.releasesUrl}
              target="_blank"
              rel="noopener noreferrer"
              className={cn(
                'text-white/80 underline-offset-4 hover:text-white hover:underline',
                INLINE_FOCUS
              )}
            >
              GitHub Releases
            </a>
            .
          </p>
        </div>
      </Section>

      <Section>
        <div className="grid gap-12 lg:grid-cols-[1fr_1.45fr] lg:gap-16">
          <div>
            <h2 className="text-[26px] tracking-[-0.02em] text-white sm:text-[30px]">
              Built for founders
            </h2>
            <p className={cn('mt-3 max-w-[38ch] text-lg leading-[1.55]', MUTED)}>
              Sign in with a free or paid Shots account ($14/mo Founder Hub for Cloud STT, LLM,
              dictation, E2EE sync, and Send-to-Shots). Audio and SQLite notes stay private on your
              computer by default.
            </p>
          </div>
          <ol className="divide-y divide-[#212121] border-t border-[#212121]">
            {GUARANTEES.map((item) => (
              <li
                key={item.title}
                className="grid gap-3 py-8 sm:grid-cols-[1fr_1.35fr] sm:gap-8"
              >
                <div>
                  <h3 className="text-[17px] font-medium tracking-[-0.01em] text-white">
                    {item.title}
                  </h3>
                  <p className={cn(MONO, 'mt-1 text-[12px]', MUTED)}>{item.detail}</p>
                </div>
                <p className={cn('text-[15px] leading-[1.6]', MUTED)}>{item.body}</p>
              </li>
            ))}
          </ol>
        </div>
      </Section>

      <Section>
        <SectionIntro
          body="Audio transcription and language models stay separate, so you decide what stays on-device and what calls a hosted provider."
          label="Architecture"
          lead="What runs on your machine"
          trail="and what runs in the cloud."
        />
        <div className="mt-20">
          <RowTable
            caption="Where each part of Shots Founder Hub runs"
            head={['Stage', 'Where it runs', 'Details']}
            rows={WHAT_RUNS_WHERE}
          />
        </div>
      </Section>

      <FaqBlock items={FAQS} />

      <Section>
        <SectionIntro
          label="Explore Shots"
          lead="Pair Founder Hub with"
          trail="the rest of the Shots platform."
        />
        <div className="mt-20">
          <LinkCards
            columns={4}
            paths={['/product', '/solutions/founders', '/security', '/integrations']}
          />
        </div>
      </Section>
    </MarketingShell>
  )
}
