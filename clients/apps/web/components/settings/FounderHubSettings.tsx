'use client'

import { useMemo, useState, type ComponentType } from 'react'
import { useQuery } from '@tanstack/react-query'
import { setupI18n } from '@lingui/core'
import { I18nProvider } from '@lingui/react'
import { z } from 'zod'
import { founderHubSettingsSchema, founderHubDeviceSchema } from 'screenshot-studio-backend-sdk'
import { Link } from '@/i18n/navigation'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { Pill } from '@/components/platform-ui'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from '@/components/ui/select'
import { settingsRequest, settingsErrorMessage } from '@/lib/settings/client'
import { SettingsBreadcrumb } from './SettingsBreadcrumb'
import { FOUNDER_HUB_PAGE_ICONS } from './founder-hub/page-icons'
import { FOUNDER_HUB_PAGES, type FounderHubPage } from './founder-hub/pages'
import {
  FounderHubSettingsProvider,
  validateFounderHubCatalog,
} from './founder-hub/settings-context'
import { FounderHubDevicesProvider } from './founder-hub/device-context'
import { SettingsApp } from './founder-hub/general/app'
import { SettingsMeetings } from './founder-hub/general/meetings'
import { SettingsAppearance } from './founder-hub/appearance'
import { SettingsDictionary } from './founder-hub/dictionary'
import { SettingsPrivacy } from './founder-hub/privacy'
import { SettingsNotifications } from './founder-hub/notifications'
import { SettingsPermissions } from './founder-hub/permissions'
import { SettingsTemplates } from './founder-hub/templates'
import { SettingsDictation } from './founder-hub/dictation'
import { SettingsAIProvider } from './founder-hub/ai-provider'
import { SettingsAutomations } from './founder-hub/automations'
import { SettingsSync } from './founder-hub/sync'
import { SettingsTodo } from './founder-hub/todo'
import { SettingsDevelopers } from './founder-hub/developers'
import { SettingsCRM } from './founder-hub/crm'
import { WorkspaceBilling } from '@/components/workspace/WorkspaceBilling'
import { SettingsAccount } from './founder-hub/account'
import { SettingsTeam } from './founder-hub/team'
import { SettingsReferrals } from './founder-hub/referrals'
import { SettingsInsights } from './founder-hub/insights'
import { SettingsImports } from './founder-hub/imports'

const PAGE_CONTENT = {
  account: SettingsAccount,
  general: SettingsApp,
  appearance: SettingsAppearance,
  dictionary: SettingsDictionary,
  meetings: SettingsMeetings,
  privacy: SettingsPrivacy,
  notifications: SettingsNotifications,
  permissions: SettingsPermissions,
  templates: SettingsTemplates,
  dictation: SettingsDictation,
  intelligence: () => <SettingsAIProvider kind="llm" />,
  transcription: () => <SettingsAIProvider kind="stt" />,
  automations: SettingsAutomations,
  sync: SettingsSync,
  todo: SettingsTodo,
  developers: () => <SettingsDevelopers canManage={false} />,
  crm: SettingsCRM,
  billing: () => <WorkspaceBilling canManage={false} />,
  team: SettingsTeam,
  referrals: SettingsReferrals,
  imports: SettingsImports,
  insights: SettingsInsights,
} satisfies Record<FounderHubPage, ComponentType>
const founderHubDevicesSchema = z.array(founderHubDeviceSchema)

/** Original Founder Hub settings pages backed by the authenticated Shots account. */
export function FounderHubSettings({
  userId,
  page = 'general',
  mode = 'settings',
  canManageDeveloper = false,
  canManageBilling = false,
}: {
  userId: string
  page?: FounderHubPage
  mode?: 'settings' | 'hub'
  canManageDeveloper?: boolean
  canManageBilling?: boolean
}) {
  const [selection, setSelection] = useState<{ userId: string; deviceId: string }>()
  const i18n = useMemo(() => setupI18n({ locale: 'en', messages: { en: {} } }), [])
  const settings = useQuery({
    queryKey: ['founder-hub-settings', userId],
    queryFn: async ({ signal }) => {
      const data = await settingsRequest('/api/founder-hub/settings', founderHubSettingsSchema, {
        signal,
      })
      validateFounderHubCatalog(data)
      return data
    },
    refetchInterval: 15_000,
  })
  const devices = useQuery({
    queryKey: ['founder-hub-devices', userId],
    queryFn: ({ signal }) =>
      settingsRequest('/api/founder-hub/devices', founderHubDevicesSchema, { signal }),
    refetchInterval: 15_000,
  })
  const Wrapper = mode === 'hub' ? 'main' : 'div'
  if (settings.isPending || devices.isPending)
    return (
      <Wrapper
        className={
          mode === 'hub'
            ? 'w-full px-4 py-8 text-ui text-muted-foreground md:px-10'
            : 'p-6 text-ui text-muted-foreground'
        }
      >
        <p role="status">Loading Founder Hub settings…</p>
      </Wrapper>
    )
  if (!settings.data || !devices.data)
    return (
      <Wrapper
        className={
          mode === 'hub'
            ? 'flex w-full flex-col items-start gap-3 px-4 py-8 md:px-10'
            : 'flex flex-col items-start gap-3 p-6'
        }
      >
        <p role="alert" className="text-ui text-destructive">
          {settingsErrorMessage(settings.error || devices.error)}
        </p>
        <Button
          size="sm"
          variant="outline"
          onClick={() => {
            void settings.refetch()
            void devices.refetch()
          }}
        >
          Try again
        </Button>
      </Wrapper>
    )
  const deviceIds = new Set([
    ...devices.data.map((device) => device.deviceId),
    ...settings.data.profiles.map((profile) => profile.deviceId).filter(Boolean),
  ])
  const selectedId =
    selection?.userId === userId && deviceIds.has(selection.deviceId)
      ? selection.deviceId
      : (deviceIds.values().next().value ?? '')
  if (selection?.userId !== userId || selection.deviceId !== selectedId) {
    setSelection({ userId, deviceId: selectedId })
  }
  const selected = devices.data.find((device) => device.deviceId === selectedId)
  return (
    <I18nProvider i18n={i18n}>
      <FounderHubSettingsProvider userId={userId} deviceId={selectedId} data={settings.data}>
        <FounderHubDevicesProvider userId={userId} selected={selected} devices={devices.data}>
          <Wrapper
            className={
              mode === 'hub' ? 'flex min-h-full w-full flex-col' : 'flex h-full min-h-0 flex-col'
            }
          >
            {(settings.isError || devices.isError) && (
              <div
                role="alert"
                className={
                  mode === 'hub'
                    ? 'flex shrink-0 items-center gap-3 border-b border-border px-4 py-2.5 text-ui text-destructive md:px-10'
                    : 'flex shrink-0 items-center gap-3 px-4 py-2 text-sm text-destructive'
                }
              >
                <span>
                  Settings could not refresh. Your draft is still here.{' '}
                  {settingsErrorMessage(settings.error || devices.error)}
                </span>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    void settings.refetch()
                    void devices.refetch()
                  }}
                >
                  Retry
                </Button>
              </div>
            )}
            <SettingsSurface
              mode={mode}
              page={page}
              canManageDeveloper={canManageDeveloper}
              canManageBilling={canManageBilling}
              deviceId={selectedId}
              onDeviceChange={(deviceId) => setSelection({ userId, deviceId })}
              devices={devices.data}
            />
          </Wrapper>
        </FounderHubDevicesProvider>
      </FounderHubSettingsProvider>
    </I18nProvider>
  )
}

function SettingsSurface({
  mode,
  page,
  canManageDeveloper,
  canManageBilling,
  deviceId,
  onDeviceChange,
  devices,
}: {
  mode: 'settings' | 'hub'
  page: FounderHubPage
  canManageDeveloper: boolean
  canManageBilling: boolean
  deviceId: string
  onDeviceChange: (value: string) => void
  devices: z.infer<typeof founderHubDeviceSchema>[]
}) {
  const [search, setSearch] = useState('')
  const Component = PAGE_CONTENT[page]
  const currentMeta = FOUNDER_HUB_PAGES.find((item) => item.id === page)
  const visible = FOUNDER_HUB_PAGES.filter((item) =>
    item.title.toLowerCase().includes(search.trim().toLowerCase())
  )
  const isHubMode = mode === 'hub'
  const CurrentIcon = FOUNDER_HUB_PAGE_ICONS[page]
  return (
    <div
      className={
        isHubMode ? 'flex min-h-0 w-full flex-1 flex-col' : 'flex min-h-0 flex-1 flex-col p-2'
      }
    >
      <div
        className={
          isHubMode
            ? 'relative flex min-h-0 w-full flex-1 flex-col bg-card text-foreground'
            : 'relative flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border bg-background text-foreground'
        }
      >
        <div
          className={
            isHubMode
              ? 'sticky top-0 z-10 flex min-h-13 shrink-0 flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-border bg-card/90 px-4 py-2.5 backdrop-blur-md md:px-10'
              : 'flex min-h-12 shrink-0 flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b px-6 py-2.5'
          }
        >
          {isHubMode ? (
            <h1 className="sr-only">
              {currentMeta ? `${currentMeta.title} · Founder Hub` : 'Founder Hub'}
            </h1>
          ) : null}
          <div className="flex min-w-0 flex-wrap items-center gap-3">
            {!isHubMode ? (
              <>
                <SettingsBreadcrumb
                  items={[
                    { href: '/settings', label: 'Settings' },
                    { href: '/settings/founder-hub', label: 'Shots Founder Hub' },
                    ...(currentMeta ? [{ label: currentMeta.title }] : []),
                  ]}
                />
                <ButtonLink className="h-7 shrink-0 text-xs" href="/hub" size="sm" variant="ghost">
                  Open Founder Hub
                </ButtonLink>
              </>
            ) : (
              <nav
                aria-label="Founder Hub breadcrumb"
                className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground"
              >
                <Link
                  className="shrink-0 whitespace-nowrap font-medium text-muted-foreground transition-colors hover:text-foreground"
                  href="/hub"
                >
                  Founder Hub
                </Link>
                {currentMeta?.group ? (
                  <>
                    <span aria-hidden="true" className="hidden text-muted-foreground/50 sm:inline">
                      /
                    </span>
                    <span className="hidden sm:inline">{currentMeta.group}</span>
                  </>
                ) : null}
                {currentMeta ? (
                  <>
                    <span aria-hidden="true" className="text-muted-foreground/50">
                      /
                    </span>
                    <span
                      aria-current="page"
                      className="inline-flex min-w-0 items-center gap-1.5 font-medium text-foreground"
                    >
                      <CurrentIcon aria-hidden="true" className="size-3.5 shrink-0" />
                      <span className="truncate">{currentMeta.title}</span>
                    </span>
                  </>
                ) : null}
              </nav>
            )}
          </div>
          {devices.length ? (
            <Select value={deviceId} onValueChange={onDeviceChange}>
              <SelectTrigger aria-label="Computer settings" className="h-8 w-52">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {devices.map((device) => (
                  <SelectItem key={device.deviceId} value={device.deviceId}>
                    {device.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : (
            <div className="flex flex-wrap items-center gap-2.5">
              <Pill tone="gray">No desktop linked</Pill>
              <ButtonLink className="h-7 shrink-0 text-xs" href="/founder-hub" size="sm" variant="outline">
                Download desktop app
              </ButtonLink>
            </div>
          )}
        </div>
        <div className={isHubMode ? 'flex min-h-0 flex-1 flex-col' : 'flex min-h-0 flex-1'}>
          {!isHubMode ? (
            <nav
              aria-label="Founder Hub settings"
              className="scrollbar-hide flex w-52 shrink-0 flex-col gap-5 overflow-y-auto p-2"
            >
              <Input
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder="Search settings"
                aria-label="Search Founder Hub settings"
                className="h-8"
              />
              {[...new Set(visible.map((item) => item.group))].map((group) => (
                <div key={group} className="flex flex-col gap-0.5">
                  <span className="text-muted-foreground/60 px-3 pb-1 text-[0.6875rem] font-medium tracking-wider uppercase">
                    {group}
                  </span>
                  {visible
                    .filter((item) => item.group === group)
                    .map((item) => {
                      const Icon = FOUNDER_HUB_PAGE_ICONS[item.id]
                      return (
                        <Link
                          href={`/settings/founder-hub/${item.id}`}
                          key={item.id}
                          aria-current={page === item.id ? 'page' : undefined}
                          className={`flex w-full items-center gap-2 rounded-full px-3 py-2 text-left text-sm transition-colors ${page === item.id ? 'bg-sidebar-accent text-foreground font-medium' : 'text-muted-foreground hover:bg-sidebar-accent/50 hover:text-foreground'}`}
                        >
                          <Icon size={15} className="shrink-0" />
                          <span>{item.title}</span>
                        </Link>
                      )
                    })}
                </div>
              ))}
            </nav>
          ) : null}
          <div
            className={
              isHubMode
                ? 'min-h-0 min-w-0 flex-1 bg-card'
                : 'bg-card min-h-0 min-w-0 flex-1 overflow-hidden rounded-tl-xl'
            }
          >
            <div
              className={
                isHubMode
                  ? 'w-full min-w-0 px-4 pt-7 pb-[max(4rem,env(safe-area-inset-bottom))] md:px-10'
                  : 'scrollbar-hide h-full min-h-0 w-full min-w-0 overflow-x-hidden overflow-y-auto px-6 pt-6 pb-10'
              }
            >
              <fieldset
                disabled={
                  !deviceId &&
                  ![
                    'account',
                    'appearance',
                    'templates',
                    'billing',
                    'developers',
                    'crm',
                    'team',
                    'referrals',
                  ].includes(page)
                }
                className="min-w-0 border-0 p-0"
              >
                {page === 'developers' ? (
                  <SettingsDevelopers canManage={canManageDeveloper} />
                ) : page === 'crm' ? (
                  <SettingsCRM />
                ) : page === 'billing' ? (
                  <WorkspaceBilling canManage={canManageBilling} />
                ) : (
                  <Component key={`${page}:${deviceId}`} />
                )}
              </fieldset>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}
