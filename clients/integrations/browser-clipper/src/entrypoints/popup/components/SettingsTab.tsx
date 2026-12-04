import * as React from 'react'
import {
  CheckCircleIcon,
  CheckIcon,
  CircleIcon,
  FloppyDiskIcon,
  KeyIcon,
} from '@phosphor-icons/react'
import type { KeyInfo } from '../../../lib/api/shots-client'
import { normalizeShotsOrigin } from '../../../lib/extractors/platform'
import type { StoredSettings } from '../../../lib/types'

type SettingsTabProps = {
  settings: StoredSettings
  keyInfo: KeyInfo | null
  requestOriginPermission: (origin: string) => Promise<void>
  onSave: (patch: Partial<StoredSettings>) => Promise<void>
  onVerify: (origin: string, apiKey: string) => Promise<void>
  onClose: () => void
  onStatus: (text: string, tone?: 'neutral' | 'ok' | 'error') => void
}

const RECOMMENDED_SCOPES = [
  { scope: 'draft:write', label: 'Save to Swipe File' },
  { scope: 'artifact:read', label: 'List Social Sets & Releases' },
  { scope: 'upload:sign', label: 'Sign screenshot uploads' },
  { scope: 'asset:write', label: 'Complete screenshot uploads' },
]

export function SettingsTab({
  settings,
  keyInfo,
  requestOriginPermission,
  onSave,
  onVerify,
  onClose,
  onStatus,
}: SettingsTabProps) {
  const [origin, setOrigin] = React.useState(settings.origin)
  const [apiKey, setApiKey] = React.useState(settings.apiKey)
  const [obsidianVault, setObsidianVault] = React.useState(settings.obsidianVault)
  const [obsidianFolder, setObsidianFolder] = React.useState(settings.obsidianFolder)
  const [includeFrontmatter, setIncludeFrontmatter] = React.useState(settings.includeFrontmatter)
  const [busy, setBusy] = React.useState(false)

  const handleSave = async (verifyAfter: boolean) => {
    setBusy(true)
    try {
      const normalized = normalizeShotsOrigin(origin)
      const trimmedKey = apiKey.trim()
      const credentialsChanged =
        normalized !== settings.origin || trimmedKey !== settings.apiKey
      // Dispatch storage save immediately without awaiting so if Chrome's native
      // optional_host_permissions dialog steals focus and closes the popup, the
      // user's origin & API key are still persisted, while preserving Firefox's
      // synchronous user-gesture activation for permissions.request().
      const savePromise = onSave({
        origin: normalized,
        apiKey: trimmedKey,
        ...(credentialsChanged ? { socialSetId: '' } : {}),
        obsidianVault: obsidianVault.trim(),
        obsidianFolder: obsidianFolder.trim(),
        includeFrontmatter,
      })
      if (verifyAfter && trimmedKey) {
        await requestOriginPermission(normalized)
      }
      await savePromise
      if (verifyAfter && trimmedKey) {
        await onVerify(normalized, trimmedKey)
      } else {
        onStatus('Settings saved.', 'ok')
      }
    } catch (error) {
      onStatus(error instanceof Error ? error.message : 'Invalid settings.', 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="panel">
      <div className="meta-row" style={{ justifyContent: 'space-between' }}>
        <strong>Extension Settings</strong>
        <button className="icon-btn" onClick={onClose} type="button">
          <CheckIcon aria-hidden="true" size={13} />
          Done
        </button>
      </div>

      <div className="field">
        <label htmlFor="settings-origin">Shots Origin</label>
        <input
          id="settings-origin"
          className="input"
          type="url"
          value={origin}
          placeholder="https://shots.playbookmedia.io"
          onChange={(e) => setOrigin(e.target.value)}
        />
      </div>

      <div className="field">
        <label htmlFor="settings-key">Workspace API Key (Settings → Agents &amp; API keys)</label>
        <input
          id="settings-key"
          className="input"
          type="password"
          value={apiKey}
          placeholder="shots_..."
          onChange={(e) => setApiKey(e.target.value)}
        />
      </div>

      {keyInfo ? (
        <div className="card">
          <div className="meta-row">
            <span className="pill pill-ok">
              <CheckCircleIcon aria-hidden="true" size={12} weight="fill" />
              Connected
            </span>
            <strong>{keyInfo.workspace.name}</strong>
          </div>
          <div className="meta-row">
            {RECOMMENDED_SCOPES.map(({ scope, label }) => {
              const granted = keyInfo.key.scopes.includes(scope)
              return (
                <span
                  key={scope}
                  className={granted ? 'pill pill-ok' : 'pill pill-warn'}
                  title={label}
                >
                  {granted ? (
                    <CheckCircleIcon aria-hidden="true" size={11} weight="fill" />
                  ) : (
                    <CircleIcon aria-hidden="true" size={11} />
                  )}
                  {scope}
                </span>
              )
            })}
          </div>
        </div>
      ) : null}

      <div className="section-label">Local Markdown &amp; Obsidian</div>
      <div className="field">
        <label htmlFor="settings-vault">Obsidian Vault Name (optional)</label>
        <input
          id="settings-vault"
          className="input"
          value={obsidianVault}
          placeholder="Leave blank for active vault"
          onChange={(e) => setObsidianVault(e.target.value)}
        />
      </div>

      <div className="field">
        <label htmlFor="settings-folder">Obsidian Folder</label>
        <input
          id="settings-folder"
          className="input"
          value={obsidianFolder}
          placeholder="Shots Clips"
          onChange={(e) => setObsidianFolder(e.target.value)}
        />
      </div>

      <label className="checkbox-row">
        <input
          type="checkbox"
          checked={includeFrontmatter}
          onChange={(e) => setIncludeFrontmatter(e.target.checked)}
        />
        Include YAML frontmatter in Markdown &amp; Obsidian exports
      </label>

      <div className="btn-row">
        <button
          className="btn btn-primary"
          disabled={busy}
          onClick={() => void handleSave(true)}
          type="button"
        >
          <KeyIcon aria-hidden="true" size={14} weight="bold" />
          {busy ? 'Verifying…' : 'Save & Verify Key'}
        </button>
        <button
          className="btn btn-sm"
          disabled={busy}
          onClick={() => void handleSave(false)}
          type="button"
        >
          <FloppyDiskIcon aria-hidden="true" size={13} />
          Save Local Only
        </button>
      </div>
    </div>
  )
}
