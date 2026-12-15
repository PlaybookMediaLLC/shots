'use client'

import { useQuery, useQueryClient } from '@tanstack/react-query'
import Link from 'next/link'
import { useEffect, useMemo, useState } from 'react'
import { toast } from 'sonner'
import { Group, Row, Section } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { getErrorMessage } from '@/components/workspace/settings-client'
import { SITE_URL } from '@/lib/seo/metadata'
import { useTRPCClient } from '@/lib/trpc/react'
import { ApiDocsCard } from './ApiDocsCard'
import { ConnectAgentHub } from './ConnectAgentHub'
import { ConnectedAgentsCard } from './ConnectedAgentsCard'
import {
  type ConnectedAgentGroup,
  groupConnectedAgents,
  type WorkspaceCredential,
} from './scope-summary'

const EMPTY_KEYS: WorkspaceCredential[] = []

/**
 * Connected AI agents experience (`/settings/ai-agents`):
 * 1. Connected agents (OAuth-only, grouped multi-session + Revoke / Revoke all)
 * 2. Connect an AI agent (13-client OAuth-first hub + "Give this guide" Markdown)
 * 3. Direct handoff to Developer API (`/settings/developers`) — the single canonical
 *    home for REST API keys and outbound webhooks.
 * 4. API Documentation card
 */
export function AgentsAndApiKeysPage({
  canManageKeys,
  mcpUrl,
  organizationId,
}: {
  canManageKeys: boolean
  mcpUrl: string
  organizationId: string
}) {
  const trpcClient = useTRPCClient()
  const queryClient = useQueryClient()
  const keysQueryKey = useMemo(() => ['workspace-api-keys', organizationId] as const, [organizationId])
  const [mutationError, setMutationError] = useState<string | null>(null)
  const [pendingId, setPendingId] = useState<string | null>(null)
  const [origin, setOrigin] = useState(SITE_URL)

  useEffect(() => {
    if (typeof window !== 'undefined' && window.location.origin) {
      setOrigin(window.location.origin)
    }
  }, [])

  const keysQuery = useQuery({
    enabled: canManageKeys,
    queryFn: async (): Promise<WorkspaceCredential[]> => {
      const result = await trpcClient.apiKey.list.query()
      return result.keys
    },
    queryKey: keysQueryKey,
  })

  const keys = keysQuery.data ?? EMPTY_KEYS
  const error = mutationError ?? (keysQuery.error ? getErrorMessage(keysQuery.error) : null)
  const connectedGroups = useMemo(() => groupConnectedAgents(keys), [keys])

  async function refreshKeys(): Promise<void> {
    await queryClient.invalidateQueries({ queryKey: keysQueryKey })
  }

  async function handleRevokeSession(keyId: string): Promise<string | null> {
    setMutationError(null)
    setPendingId(keyId)
    try {
      await trpcClient.apiKey.revoke.mutate({ keyId })
      await refreshKeys()
      toast.success('Access revoked.')
      return null
    } catch (requestError) {
      const message = getErrorMessage(requestError)
      setMutationError(message)
      return message
    } finally {
      setPendingId(null)
    }
  }

  async function handleRevokeGroup(group: ConnectedAgentGroup): Promise<string | null> {
    setMutationError(null)
    setPendingId(group.groupKey)
    try {
      const result = await trpcClient.apiKey.revokeAgentClient.mutate({
        clientId: group.clientId || undefined,
        clientName: group.clientName,
      })
      await refreshKeys()
      toast.success(
        `Revoked ${result.revokedCount} ${result.revokedCount === 1 ? 'session' : 'sessions'} for ${group.clientName}.`
      )
      return null
    } catch (requestError) {
      const message = getErrorMessage(requestError)
      setMutationError(message)
      return message
    } finally {
      setPendingId(null)
    }
  }

  return (
    <div className="flex flex-col gap-10">
      {!canManageKeys ? (
        <Alert>
          <AlertDescription>
            Ask a workspace owner or admin to connect an AI agent, create API keys, or revoke
            sessions.
          </AlertDescription>
        </Alert>
      ) : null}

      {error ? (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      ) : null}

      {canManageKeys ? (
        <ConnectedAgentsCard
          groups={connectedGroups}
          isLoading={keysQuery.isPending}
          onRevokeGroup={handleRevokeGroup}
          onRevokeSession={handleRevokeSession}
          pendingId={pendingId}
        />
      ) : null}

      <ConnectAgentHub canCreateKey={canManageKeys} mcpUrl={mcpUrl} origin={origin} />

      <Section
        description="REST API keys, outbound webhooks, and inbound release sources live in one canonical Developer API page."
        title="API keys & webhooks"
      >
        <Group>
          <Row
            description="Create scoped API keys for the REST API, CLI, or clients without OAuth, and manage outbound webhook destinations."
            label="Developer API & Webhooks"
            layout="inline"
          >
            <Button asChild size="sm" variant="outline">
              <Link href="/settings/developers">Manage in Developer API</Link>
            </Button>
          </Row>
        </Group>
      </Section>

      <ApiDocsCard />
    </div>
  )
}
