'use client'

import { Check, Copy } from '@phosphor-icons/react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useSearchParams } from 'next/navigation'
import { Suspense, useCallback, useEffect, useRef, useState } from 'react'
import { Group, Pill, Row, Section } from '@/components/platform-ui'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { settingsRequest, settingsErrorMessage } from '@/lib/settings/client'
import {
  getFounderHubReferralsContract,
  claimFounderHubReferralContract,
} from '@/lib/api/contracts/founder-hub'
import { useFounderHubUserId } from './settings-context'
import { SettingsPageTitle } from './page-title'

const REWARDED_INVITE_STATUSES = new Set(['accepted', 'applied', 'legacy_applied'])

export function SettingsReferrals() {
  const userId = useFounderHubUserId()
  const client = useQueryClient()
  const [claimResult, setClaimResult] = useState<boolean>()
  const [copied, setCopied] = useState(false)
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const mountedRef = useRef(true)
  const summary = useQuery({
    queryKey: ['founder-hub-referrals', userId],
    queryFn: ({ signal }) =>
      settingsRequest(getFounderHubReferralsContract.path, getFounderHubReferralsContract.output, {
        signal,
      }),
  })
  const claim = useMutation({
    mutationFn: (code: string) =>
      settingsRequest(
        claimFounderHubReferralContract.path,
        claimFounderHubReferralContract.output,
        { method: 'POST', body: { code } }
      ),
    onSuccess: async (result) => {
      setClaimResult(result.claimed)
      await client.invalidateQueries({ queryKey: ['founder-hub-referrals', userId] })
    },
  })
  const [copyError, setCopyError] = useState<string>()

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
    }
  }, [])

  const copy = async () => {
    if (!summary.data?.code) return
    try {
      await navigator.clipboard.writeText(summary.data.code)
      if (!mountedRef.current) return
      setCopyError(undefined)
      setCopied(true)
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
      copyTimerRef.current = setTimeout(() => {
        if (mountedRef.current) setCopied(false)
      }, 2000)
    } catch {
      if (!mountedRef.current) return
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
      setCopied(false)
      setCopyError('Could not copy the referral code. Select and copy it manually.')
    }
  }

  return (
    <div className="flex w-full min-w-0 flex-col gap-6">
      <SettingsPageTitle
        description="Invite friends and track referral rewards for your Shots account."
        title="Referrals"
      />
      {summary.isPending ? (
        <Group>
          <Row>
            <p role="status" className="text-ui text-muted-foreground">
              Loading referral details…
            </p>
          </Row>
        </Group>
      ) : !summary.data && summary.error ? (
        <Group>
          <Row>
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p role="alert" className="text-ui text-destructive">
                {settingsErrorMessage(summary.error)}
              </p>
              <Button
                disabled={summary.isFetching}
                size="sm"
                type="button"
                variant="outline"
                onClick={() => void summary.refetch()}
              >
                Retry
              </Button>
            </div>
          </Row>
        </Group>
      ) : summary.data?.enabled ? (
        <>
          {summary.isError ? (
            <div
              role="alert"
              className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/5 px-4 py-2.5 text-ui text-destructive"
            >
              <span>Could not refresh referrals: {settingsErrorMessage(summary.error)}</span>
              <Button
                disabled={summary.isFetching}
                size="sm"
                type="button"
                variant="outline"
                onClick={() => void summary.refetch()}
              >
                Retry
              </Button>
            </div>
          ) : null}

          <div className="grid w-full min-w-0 divide-y divide-[var(--divider,var(--border))] overflow-hidden rounded-[14.4px] border border-border bg-card sm:grid-cols-3 sm:divide-x sm:divide-y-0">
            <div className="px-5 py-4">
              <p className="text-caption text-muted-foreground">Accepted invites</p>
              <p className="mt-1 text-xl font-medium text-foreground tabular-nums">
                {summary.data.accepted}
              </p>
            </div>
            <div className="px-5 py-4">
              <p className="text-caption text-muted-foreground">Invitations remaining</p>
              <p className="mt-1 text-xl font-medium text-foreground tabular-nums">
                {summary.data.remaining}
              </p>
            </div>
            <div className="px-5 py-4">
              <p className="text-caption text-muted-foreground">Months earned</p>
              <p className="mt-1 text-xl font-medium text-foreground tabular-nums">
                {summary.data.months_earned}
              </p>
            </div>
          </div>

          <Group>
            {summary.data.code ? (
              <Row
                description="Share this 24-character code or link (/invite/<code>) with another founder."
                label="Your referral code"
              >
                <div className="flex w-full max-w-md flex-col gap-1.5">
                  <div className="flex w-full items-center gap-2">
                    <Input
                      readOnly
                      aria-label="Your referral code"
                      className="font-mono text-xs"
                      value={summary.data.code}
                    />
                    <Button
                      className="min-w-[6.75rem] shrink-0"
                      size="sm"
                      type="button"
                      variant="outline"
                      onClick={() => void copy()}
                    >
                      {copied ? (
                        <>
                          <Check aria-hidden="true" className="size-3.5" />
                          Copied
                        </>
                      ) : (
                        <>
                          <Copy aria-hidden="true" className="size-3.5" />
                          Copy code
                        </>
                      )}
                    </Button>
                  </div>
                  {copyError ? (
                    <p role="alert" className="text-caption text-destructive">
                      {copyError}
                    </p>
                  ) : null}
                </div>
              </Row>
            ) : null}

            <ReferralClaim
              onClaim={(code) => {
                setClaimResult(undefined)
                claim.mutate(code)
              }}
              pending={claim.isPending}
              error={claim.error ? settingsErrorMessage(claim.error) : undefined}
              result={claimResult}
            />
          </Group>

          {summary.data.invites.length > 0 ? (
            <Section title="Invitation history">
              <Group>
                {summary.data.invites.map((invite) => (
                  <Row key={invite.id} label={`Invitation ${invite.slot}`} layout="inline">
                    <Pill tone={REWARDED_INVITE_STATUSES.has(invite.status) ? 'green' : 'gray'}>
                      {invite.status}
                    </Pill>
                  </Row>
                ))}
              </Group>
            </Section>
          ) : null}
        </>
      ) : (
        <Group>
          <Row>
            <p role="status" className="text-ui text-muted-foreground">
              Referrals are not available in this Shots environment yet.
            </p>
          </Row>
        </Group>
      )}
    </div>
  )
}

function ReferralCodeQuerySync({
  onQueryCode,
}: {
  onQueryCode: (code: string) => void
}) {
  const searchParams = useSearchParams()
  const rawCode = searchParams.get('code')?.trim().toLowerCase() ?? ''
  useEffect(() => {
    if (/^[a-f0-9]{24}$/.test(rawCode)) {
      onQueryCode(rawCode)
    }
  }, [onQueryCode, rawCode])
  return null
}

function ReferralClaim({
  onClaim,
  pending,
  error,
  result,
}: {
  onClaim: (code: string) => void
  pending: boolean
  error?: string
  result?: boolean
}) {
  const [code, setCode] = useState('')
  const editedRef = useRef(false)
  const applyQueryCode = useCallback((next: string) => {
    if (!editedRef.current) {
      setCode(next)
    }
  }, [])

  return (
    <Row
      description="Enter a 24-character code you received from another Shots Founder Hub member."
      label={
        <Label htmlFor="referral-claim-code" className="text-ui-lg font-medium text-foreground">
          Claim a referral code
        </Label>
      }
    >
      <Suspense fallback={null}>
        <ReferralCodeQuerySync onQueryCode={applyQueryCode} />
      </Suspense>
      <div className="flex w-full max-w-md flex-col gap-1.5">
        <div className="flex w-full items-center gap-2">
          <Input
            id="referral-claim-code"
            className="font-mono text-xs"
            value={code}
            onChange={(event) => {
              editedRef.current = true
              setCode(event.target.value)
            }}
            placeholder="24 character code"
          />
          <Button
            className="min-w-[6.75rem] shrink-0"
            size="sm"
            type="button"
            disabled={pending || !/^[a-f0-9]{24}$/i.test(code.trim())}
            onClick={() => onClaim(code.trim().toLowerCase())}
          >
            Claim
          </Button>
        </div>
        {error ? (
          <p role="alert" className="text-caption text-destructive">
            {error}
          </p>
        ) : null}
        {result === true ? (
          <p role="status" className="text-caption text-muted-foreground">
            Referral code claimed.
          </p>
        ) : result === false ? (
          <p role="alert" className="text-caption text-destructive">
            This referral code cannot be claimed by this account.
          </p>
        ) : null}
      </div>
    </Row>
  )
}
