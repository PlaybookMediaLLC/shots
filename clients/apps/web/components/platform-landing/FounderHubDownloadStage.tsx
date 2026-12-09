'use client'

import { useEffect, useRef, useState, type ComponentType, type KeyboardEvent } from 'react'
import Image from 'next/image'
import Link from 'next/link'
import { AppleLogoIcon } from '@phosphor-icons/react/dist/ssr/AppleLogo'
import { ArrowUpRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowUpRight'
import { CheckIcon } from '@phosphor-icons/react/dist/ssr/Check'
import { ClockIcon } from '@phosphor-icons/react/dist/ssr/Clock'
import { CopyIcon } from '@phosphor-icons/react/dist/ssr/Copy'
import { DeviceMobileIcon } from '@phosphor-icons/react/dist/ssr/DeviceMobile'
import { DownloadSimpleIcon } from '@phosphor-icons/react/dist/ssr/DownloadSimple'
import { LinuxLogoIcon } from '@phosphor-icons/react/dist/ssr/LinuxLogo'
import { TerminalIcon } from '@phosphor-icons/react/dist/ssr/Terminal'
import { WindowsLogoIcon } from '@phosphor-icons/react/dist/ssr/WindowsLogo'
import { Button } from '@/components/ui/button'
import {
  detectClientDevice,
  downloadsForPlatform,
  LINUX_INSTALL_SNIPPETS,
  platformTabForDevice,
  primaryArtifactForDevice,
  type DetectedDevice,
  type DownloadArtifact,
  type DownloadPlatformTab,
  type FounderHubReleaseMeta,
  type LinuxSnippetKey,
} from '@/lib/marketing/founder-hub-downloads'
import { cn } from '@/lib/utils'
import { CONTAINER, MONO, MUTED, Stage, Window } from './primitives'

type TabIcon = ComponentType<{ className?: string; 'aria-hidden'?: boolean }>

const PLATFORM_TABS: readonly {
  id: DownloadPlatformTab
  label: string
  mobileLabel: string
  icon: TabIcon
  footerNote: string
}[] = [
  {
    id: 'macos',
    label: 'macOS',
    mobileLabel: 'macOS',
    icon: AppleLogoIcon,
    footerNote:
      'macOS 15 or later · Developer ID signed & Apple notarized · SHA-256 checksums · Open the DMG and drag to Applications.',
  },
  {
    id: 'windows',
    label: 'Windows',
    mobileLabel: 'Windows',
    icon: WindowsLogoIcon,
    footerNote:
      'Beta · Windows 10 & 11 (64-bit) · SmartScreen may ask for More info → Run anyway.',
  },
  {
    id: 'linux',
    label: 'Linux',
    mobileLabel: 'Linux',
    icon: LinuxLogoIcon,
    footerNote:
      'Beta · x64 & ARM64 · Signed APT repository, standalone AppImage, DEB, and Arch PKGBUILD.',
  },
  {
    id: 'mobile',
    label: 'iOS & Android',
    mobileLabel: 'Mobile',
    icon: DeviceMobileIcon,
    footerNote:
      'Mobile companions are in development. Use the desktop app on macOS, Windows, or Linux today.',
  },
] as const

const PRIMARY_CTA_CLASS =
  'inline-flex h-12 items-center justify-center gap-2 rounded-full bg-white px-6 text-[15px] font-medium text-[#090909] transition-colors hover:bg-white/90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/50'

const INLINE_LINK_FOCUS =
  'rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/35'

interface NavigatorWithUAData extends Navigator {
  userAgentData?: {
    platform?: string
    getHighEntropyValues?: (hints: string[]) => Promise<{ architecture?: string }>
  }
}

/**
 * Inspects the WebGL unmasked GPU renderer ONLY for non-touch macOS browsers
 * that do not expose `navigator.userAgentData` architecture (Safari/Firefox),
 * and immediately releases the temporary WebGL context.
 */
function readWebGLRenderer(): string {
  const canvas = document.createElement('canvas')
  let gl: WebGLRenderingContext | null = null
  try {
    gl = canvas.getContext('webgl')
    if (!gl) return ''
    const ext = gl.getExtension('WEBGL_debug_renderer_info')
    if (!ext) return ''
    const value = gl.getParameter(ext.UNMASKED_RENDERER_WEBGL)
    return typeof value === 'string' ? value : ''
  } catch {
    return ''
  } finally {
    try {
      gl?.getExtension('WEBGL_lose_context')?.loseContext()
    } catch {
      // Ignore cleanup errors on restricted contexts.
    }
    canvas.width = 0
    canvas.height = 0
  }
}

function shouldProbeMacWebGL(
  ua: string,
  platform: string,
  architecture: string | undefined,
  maxTouchPoints: number
): boolean {
  if (architecture) return false
  if (maxTouchPoints > 1) return false
  return /Macintosh|Mac OS X/i.test(ua) || /Mac/i.test(platform)
}

function detectedBadgeLabel(device: DetectedDevice): string {
  if (device === 'macos-arm64' || device === 'macos-x64') return 'This Mac'
  if (device === 'windows-x64') return 'This PC'
  return 'This device'
}

function fallbackCopyText(text: string): boolean {
  const textarea = document.createElement('textarea')
  try {
    textarea.value = text
    textarea.setAttribute('readonly', '')
    textarea.style.position = 'fixed'
    textarea.style.opacity = '0'
    document.body.appendChild(textarea)
    textarea.select()
    return document.execCommand('copy')
  } catch {
    return false
  } finally {
    textarea.remove()
  }
}

function CopyCommandButton({ command, label }: { command: string; label: string }) {
  const [status, setStatus] = useState<'idle' | 'copied' | 'failed'>('idle')
  const timerRef = useRef<number | null>(null)

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current)
      }
    }
  }, [])

  const scheduleReset = (): void => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current)
    }
    timerRef.current = window.setTimeout(() => {
      setStatus('idle')
      timerRef.current = null
    }, 2_000)
  }

  const handleCopy = async (): Promise<void> => {
    let ok = false
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(command)
        ok = true
      } else {
        ok = fallbackCopyText(command)
      }
    } catch {
      ok = fallbackCopyText(command)
    }
    setStatus(ok ? 'copied' : 'failed')
    scheduleReset()
  }

  return (
    <div className="inline-flex items-center">
      <Button
        variant="custom"
        size={null}
        type="button"
        onClick={handleCopy}
        aria-label={
          status === 'copied'
            ? `Copied ${label} command`
            : status === 'failed'
              ? `Failed to copy ${label} command`
              : `Copy ${label} command`
        }
        className="inline-flex items-center gap-1.5 rounded-md px-2.5 py-1 text-[12px] text-white/70 transition-colors hover:bg-white/[0.06] hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/35"
      >
        {status === 'copied' ? (
          <>
            <CheckIcon aria-hidden={true} className="size-3.5 text-emerald-300" />
            <span className="text-white">Copied</span>
          </>
        ) : status === 'failed' ? (
          <span className="text-amber-300">Copy failed</span>
        ) : (
          <>
            <CopyIcon aria-hidden={true} className="size-3.5" />
            <span>Copy</span>
          </>
        )}
      </Button>
      <span role="status" aria-live="polite" className="sr-only">
        {status === 'copied'
          ? `Copied ${label} command to clipboard`
          : status === 'failed'
            ? `Could not copy ${label} command automatically`
            : ''}
      </span>
    </div>
  )
}

function ArtifactRow({
  artifact,
  highlighted,
  detectedLabel,
}: {
  artifact: DownloadArtifact
  highlighted: boolean
  detectedLabel: string
}) {
  const isExternal = Boolean(artifact.externalActionLabel)

  return (
    <li className="flex flex-col gap-4 px-5 py-5 transition-colors hover:bg-white/[0.018] sm:flex-row sm:items-center sm:justify-between sm:px-7">
      <div className="min-w-0 space-y-1">
        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
          <span className="text-[16px] font-medium tracking-[-0.01em] text-white">
            {artifact.shortLabel}
          </span>
          <span className={cn(MONO, 'text-[12px]', MUTED)}>{artifact.format}</span>
          {highlighted && artifact.available ? (
            <span className="inline-flex items-center gap-1.5 text-[12px] text-white/75">
              <span aria-hidden="true" className="size-1.5 rounded-full bg-emerald-400" />
              <span>{detectedLabel}</span>
            </span>
          ) : null}
        </div>
        <p className={cn('truncate text-[13.5px]', MUTED)}>
          <span>{artifact.architecture}</span>
          {artifact.filename ? (
            <>
              <span aria-hidden="true"> · </span>
              <code className={cn(MONO, 'text-[12px]', MUTED)}>{artifact.filename}</code>
            </>
          ) : (
            <>
              <span aria-hidden="true"> · </span>
              <span>{artifact.requirements}</span>
            </>
          )}
        </p>
      </div>

      <div className="flex shrink-0 items-center gap-4">
        {artifact.checksumUrl ? (
          <a
            href={artifact.checksumUrl}
            rel="noopener noreferrer"
            aria-label={`Download SHA-256 checksum for ${artifact.label}`}
            className={cn(
              MONO,
              'text-[12px] underline-offset-4 transition-colors hover:text-white hover:underline',
              MUTED,
              INLINE_LINK_FOCUS
            )}
          >
            SHA-256
          </a>
        ) : null}

        {artifact.available && artifact.url ? (
          <a
            href={artifact.url}
            rel="noopener noreferrer"
            target={isExternal ? '_blank' : undefined}
            aria-label={
              isExternal
                ? `${artifact.externalActionLabel} for ${artifact.label}`
                : `Download ${artifact.label} (${artifact.format})`
            }
            className={cn(
              'inline-flex h-9 items-center justify-center gap-2 rounded-full px-4 text-[13.5px] font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/40',
              highlighted
                ? 'bg-white text-[#090909] hover:bg-white/90'
                : 'border border-white/15 bg-transparent text-white hover:border-white/30 hover:bg-white/[0.06]'
            )}
          >
            {isExternal ? (
              <>
                <span>{artifact.externalActionLabel}</span>
                <ArrowUpRightIcon aria-hidden={true} className="size-3.5" />
              </>
            ) : (
              <>
                <DownloadSimpleIcon aria-hidden={true} className="size-3.5" />
                <span>Download</span>
              </>
            )}
          </a>
        ) : (
          <span
            className={cn(
              'inline-flex h-9 items-center gap-1.5 rounded-full border border-white/[0.1] px-4 text-[13px]',
              MUTED
            )}
          >
            <ClockIcon aria-hidden={true} className="size-3.5" />
            <span>Coming soon</span>
          </span>
        )}
      </div>
    </li>
  )
}

/**
 * Hero + cross-platform desktop download window for Shots Founder Hub.
 * Detects the visitor's OS and chip on mount while keeping every desktop build
 * one click away in a hairline-divided ledger.
 */
export function FounderHubDownloadStage({
  release,
  logoUrl,
}: {
  release: FounderHubReleaseMeta
  logoUrl: string
}) {
  const [detectedDevice, setDetectedDevice] = useState<DetectedDevice | null>(null)
  const [activeTab, setActiveTab] = useState<DownloadPlatformTab>('macos')
  const [linuxSnippet, setLinuxSnippet] = useState<LinuxSnippetKey>('apt')
  const userSelectedTabRef = useRef(false)

  const selectTab = (tab: DownloadPlatformTab): void => {
    userSelectedTabRef.current = true
    setActiveTab(tab)
  }

  useEffect(() => {
    let cancelled = false

    const applyDetection = (architecture?: string): void => {
      if (cancelled) return
      const nav = window.navigator as NavigatorWithUAData
      const platform = nav.userAgentData?.platform || nav.platform || ''
      const maxTouchPoints = nav.maxTouchPoints ?? 0
      const webglRenderer = shouldProbeMacWebGL(
        nav.userAgent,
        platform,
        architecture,
        maxTouchPoints
      )
        ? readWebGLRenderer()
        : ''
      const detected = detectClientDevice({
        userAgent: nav.userAgent,
        platform,
        architecture,
        maxTouchPoints,
        webglRenderer,
      })
      setDetectedDevice(detected)
      if (detected !== null && !userSelectedTabRef.current) {
        setActiveTab(platformTabForDevice(detected))
      }
    }

    const nav = window.navigator as NavigatorWithUAData
    if (nav.userAgentData?.getHighEntropyValues) {
      try {
        nav.userAgentData
          .getHighEntropyValues(['architecture'])
          .then((values) => applyDetection(values.architecture))
          .catch(() => applyDetection(undefined))
      } catch {
        applyDetection(undefined)
      }
    } else {
      applyDetection(undefined)
    }

    return () => {
      cancelled = true
    }
  }, [])

  const effectiveDevice: DetectedDevice = detectedDevice ?? 'macos-arm64'
  const hasDetected = detectedDevice !== null
  const primaryArtifact = primaryArtifactForDevice(effectiveDevice)
  const isMobileVisitor = detectedDevice === 'ios' || detectedDevice === 'android'
  const currentTabConfig =
    PLATFORM_TABS.find((tab) => tab.id === activeTab) ?? PLATFORM_TABS[0]!
  const visibleArtifacts = downloadsForPlatform(activeTab)
  const activeLinuxRecipe =
    LINUX_INSTALL_SNIPPETS.find((snippet) => snippet.id === linuxSnippet) ??
    LINUX_INSTALL_SNIPPETS[0]!
  const versionLine = `v${release.version}${release.publishedDate ? ` · ${release.publishedDate}` : ''}`

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number): void => {
    let nextIndex: number | null = null
    if (event.key === 'ArrowRight') nextIndex = (index + 1) % PLATFORM_TABS.length
    else if (event.key === 'ArrowLeft')
      nextIndex = (index - 1 + PLATFORM_TABS.length) % PLATFORM_TABS.length
    else if (event.key === 'Home') nextIndex = 0
    else if (event.key === 'End') nextIndex = PLATFORM_TABS.length - 1
    if (nextIndex === null) return
    event.preventDefault()
    const nextId = PLATFORM_TABS[nextIndex]!.id
    selectTab(nextId)
    document.getElementById(`fh-tab-${nextId}`)?.focus()
  }

  return (
    <section className={cn(CONTAINER, 'pb-24 pt-16 sm:pb-32 sm:pt-24')}>
      <div className="grid gap-10 lg:grid-cols-[1.25fr_1fr] lg:items-end lg:gap-16">
        <div>
          <div className="mb-8 flex items-center gap-3.5">
            <Image
              src={logoUrl}
              alt=""
              width={44}
              height={44}
              className="size-11 rounded-xl border border-white/10"
            />
            <div className="space-y-0.5">
              <p className="text-[15px] font-medium tracking-[-0.01em] text-white">
                Shots Founder Hub
              </p>
              <p className={cn(MONO, 'text-[12px] tabular-nums', MUTED)}>{versionLine}</p>
            </div>
          </div>

          <h1 className="text-balance text-[40px] leading-[1.02] tracking-[-0.035em] sm:text-[56px] lg:text-[64px]">
            <span className="block text-white">Capture every meeting.</span>
            <span className={cn('block', MUTED)}>Ship every takeaway.</span>
          </h1>
        </div>

        <div className="lg:pb-2">
          <p className="max-w-[46ch] text-lg leading-[1.55] text-white/65">
            The local-first desktop app for Shots. Record calls without bots, keep notes and
            transcripts in local SQLite, and turn real customer conversations into reviewed posts.
          </p>

          <div className="mt-8 flex flex-wrap items-center gap-3">
            {!isMobileVisitor && primaryArtifact.url ? (
              <a href={primaryArtifact.url} rel="noopener noreferrer" className={PRIMARY_CTA_CLASS}>
                <DownloadSimpleIcon aria-hidden={true} className="size-4" />
                <span>Download for {primaryArtifact.label}</span>
              </a>
            ) : (
              <a href="#downloads" className={PRIMARY_CTA_CLASS}>
                <DownloadSimpleIcon aria-hidden={true} className="size-4" />
                <span>Browse desktop downloads</span>
              </a>
            )}

            <a
              href="#all-downloads"
              className="inline-flex h-12 items-center justify-center rounded-full border border-white/15 px-5 text-[15px] text-white/85 transition-colors hover:border-white/30 hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/40"
            >
              All platforms
            </a>
          </div>

          <p className={cn('mt-4 flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px]', MUTED)}>
            <span>
              {hasDetected && !isMobileVisitor
                ? `Matched to ${primaryArtifact.label}`
                : 'macOS 15+, Windows 10/11, Linux x64 & ARM64'}
            </span>
            <span aria-hidden="true">·</span>
            <a
              href={release.checksumsUrl}
              rel="noopener noreferrer"
              className={cn(
                'text-white/70 underline-offset-4 transition-colors hover:text-white hover:underline',
                INLINE_LINK_FOCUS
              )}
            >
              SHA256SUMS
            </a>
            <span aria-hidden="true">·</span>
            <a
              href={release.releasesUrl}
              target="_blank"
              rel="noopener noreferrer"
              className={cn(
                'text-white/70 underline-offset-4 transition-colors hover:text-white hover:underline',
                INLINE_LINK_FOCUS
              )}
            >
              Release notes
            </a>
          </p>
        </div>
      </div>

      <div className="mt-16 scroll-mt-24 sm:mt-20" id="downloads">
        <Stage className="items-center px-4 py-12 sm:px-12 sm:py-20" variant={1}>
          <Window
            className="w-full max-w-[920px]"
            meta={<span className={cn(MONO, 'text-[11.5px] tabular-nums')}>{versionLine}</span>}
            title={
              <>
                <Image
                  src={logoUrl}
                  alt=""
                  width={16}
                  height={16}
                  className="size-4 shrink-0 rounded-[3px]"
                />
                <span className="truncate">
                  Shots Founder Hub
                  <span className="hidden sm:inline"> · Desktop Installers</span>
                </span>
              </>
            }
          >
            <div className="overflow-hidden rounded-xl">
              <div
                role="tablist"
                aria-label="Choose your device platform"
                className="flex flex-nowrap items-center gap-0.5 overflow-x-auto border-b border-white/[0.08] px-2.5 sm:gap-1 sm:px-6"
              >
                {PLATFORM_TABS.map((tab, index) => {
                  const Icon = tab.icon
                  const selected = activeTab === tab.id
                  return (
                    <Button
                      key={tab.id}
                      id={`fh-tab-${tab.id}`}
                      variant="custom"
                      size={null}
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      aria-controls={selected ? `fh-panel-${tab.id}` : undefined}
                      tabIndex={selected ? 0 : -1}
                      onClick={() => selectTab(tab.id)}
                      onKeyDown={(event) => handleTabKeyDown(event, index)}
                      className={cn(
                        'relative inline-flex shrink-0 items-center gap-1.5 px-2.5 py-3 text-[13px] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-white/35 sm:gap-2 sm:px-3.5 sm:py-3.5 sm:text-[14px]',
                        selected
                          ? 'font-medium text-white'
                          : 'text-white/55 hover:text-white/85'
                      )}
                    >
                      <Icon aria-hidden={true} className="hidden size-4 sm:block" />
                      <span className="sm:hidden">{tab.mobileLabel}</span>
                      <span className="hidden sm:inline">{tab.label}</span>
                      {selected ? (
                        <span
                          aria-hidden="true"
                          className="absolute inset-x-2.5 bottom-0 h-[1.5px] bg-white sm:inset-x-3.5"
                        />
                      ) : null}
                    </Button>
                  )
                })}
              </div>

              <div
                id={`fh-panel-${activeTab}`}
                role="tabpanel"
                aria-labelledby={`fh-tab-${activeTab}`}
              >
                <ul className="min-h-[188px] divide-y divide-white/[0.07]">
                  {visibleArtifacts.map((artifact) => (
                    <ArtifactRow
                      key={artifact.id}
                      artifact={artifact}
                      detectedLabel={detectedBadgeLabel(effectiveDevice)}
                      highlighted={
                        hasDetected &&
                        !isMobileVisitor &&
                        artifact.id === primaryArtifact.id
                      }
                    />
                  ))}
                </ul>

                {activeTab === 'linux' ? (
                  <div className="border-t border-white/[0.07] bg-[#0b0b0b]">
                    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-white/[0.06] px-5 py-2.5 sm:px-7">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <TerminalIcon aria-hidden={true} className={cn('size-3.5', MUTED)} />
                        <div
                          role="group"
                          aria-label="Linux install commands"
                          className="flex flex-wrap items-center gap-1"
                        >
                          {LINUX_INSTALL_SNIPPETS.map((snippet) => (
                            <Button
                              key={snippet.id}
                              variant="custom"
                              size={null}
                              type="button"
                              aria-pressed={linuxSnippet === snippet.id}
                              onClick={() => setLinuxSnippet(snippet.id)}
                              className={cn(
                                'rounded-md px-2.5 py-1 text-[12px] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/35',
                                linuxSnippet === snippet.id
                                  ? 'bg-white/[0.09] text-white'
                                  : 'text-white/55 hover:text-white'
                              )}
                            >
                              {snippet.label}
                            </Button>
                          ))}
                        </div>
                      </div>
                      <CopyCommandButton
                        key={activeLinuxRecipe.id}
                        command={activeLinuxRecipe.command}
                        label={activeLinuxRecipe.label}
                      />
                    </div>
                    <pre
                      className={cn(
                        MONO,
                        'overflow-x-auto px-5 py-4 text-[12px] leading-[1.65] text-white/80 sm:px-7'
                      )}
                    >
                      <code>{activeLinuxRecipe.command}</code>
                    </pre>
                    <p
                      className={cn(
                        'border-t border-white/[0.05] px-5 py-3 text-[12.5px] sm:px-7',
                        MUTED
                      )}
                    >
                      {activeLinuxRecipe.note}
                    </p>
                  </div>
                ) : null}

                <div className="flex flex-col gap-2 border-t border-white/[0.07] bg-white/[0.015] px-5 py-3.5 sm:flex-row sm:items-center sm:justify-between sm:px-7">
                  <p className={cn('text-[12.5px] leading-[1.5]', MUTED)}>
                    {currentTabConfig.footerNote}
                  </p>
                  <Link
                    href="/settings/founder-hub"
                    className={cn(
                      'inline-flex shrink-0 items-center gap-1 text-[12.5px] text-white/65 transition-colors hover:text-white',
                      INLINE_LINK_FOCUS
                    )}
                  >
                    <span>Manage connected computers</span>
                    <ArrowUpRightIcon aria-hidden={true} className="size-3.5" />
                  </Link>
                </div>
              </div>
            </div>
          </Window>
        </Stage>
      </div>
    </section>
  )
}
