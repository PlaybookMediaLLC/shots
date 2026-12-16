package product

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/member"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/session"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacesettings"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

var ErrInvalidInput = errors.New("invalid workspace input")
var ErrRateLimited = errors.New("Too many invitation emails. Please try again later.")
var ErrAIKeyEncryptionUnavailable = errors.New("API key encryption is not configured on this server")
var ErrAIKeyDecryptionFailed = errors.New("The stored OpenRouter API key could not be decrypted. Re-enter it in Settings → Models & usage.")

func (c *Configuration) AuthorizeSession(ctx context.Context, actor Actor) error {
	ctx = ensureActorViewer(ctx, actor)
	_, err := c.auth.AuthorizeSession(ctx, actor.UserID, actor.SessionID)
	return err
}

type ActiveAccess struct {
	// DeniedPermissions is what the member's permission group subtracts from Role.
	DeniedPermissions []string `json:"deniedPermissions"`
	OrganizationID    string   `json:"organizationId"`
	Role              string   `json:"role"`
}

func (c *Configuration) GetActiveAccess(ctx context.Context, actor Actor) (*ActiveAccess, error) {
	ctx = withSystemViewer(ctx, "product:active-access")
	current, err := c.auth.AuthorizeSession(ctx, actor.UserID, actor.SessionID)
	if err != nil {
		return nil, err
	}
	organizationID := ""
	if current.ActiveOrganizationID != nil {
		organizationID = *current.ActiveOrganizationID
	} else {
		membership, err := c.client.Member.Query().Where(member.UserID(actor.UserID)).Order(ent.Asc(member.FieldCreatedAt)).First(ctx)
		if ent.IsNotFound(err) {
			return nil, publishing.ErrForbidden
		}
		if err != nil {
			return nil, err
		}
		organizationID = membership.OrganizationID
		if err := c.SetActiveWorkspace(ctx, actor, organizationID); err != nil {
			return nil, err
		}
	}
	role, err := c.auth.AuthorizedRole(ctx, organizationID, actor.UserID, actor.SessionID, readRoles...)
	if err != nil {
		return nil, err
	}
	if role == "member" {
		role = "viewer"
	}
	denied, err := deniedPermissions(ctx, c.client, organizationID, actor.UserID, role)
	if err != nil {
		return nil, err
	}
	return &ActiveAccess{DeniedPermissions: denied, OrganizationID: organizationID, Role: role}, nil
}

func (c *Configuration) AuthorizeSensitive(ctx context.Context, actor Actor) error {
	ctx = ensureActorViewer(ctx, actor)
	if actor.OrganizationID == "" || actor.UserID == "" || actor.SessionID == "" {
		return publishing.ErrUnauthorized
	}
	type sensitiveRow struct {
		banned           bool
		twoFactorEnabled bool
		activeOrg        sql.NullString
		sessionCreatedAt time.Time
		role             sql.NullString
		deleting         bool
	}
	var rows []sensitiveRow
	err := c.client.PlatformQuery(ctx, `SELECT coalesce(u.banned,false), coalesce(u."twoFactorEnabled",false),
		s."activeOrganizationId", s."createdAt", m.role,
		EXISTS (SELECT 1 FROM workspace_deletion d WHERE d."organizationId"=$1 AND d.status<>'CANCELLED')
		FROM session s
		JOIN "user" u ON u.id=s."userId"
		LEFT JOIN member m ON m."userId"=u.id AND m."organizationId"=$1
		WHERE s.id=$2 AND s."userId"=$3 AND s."expiresAt">$4`,
		[]any{actor.OrganizationID, actor.SessionID, actor.UserID, time.Now().UTC()}, func(row entsql.ColumnScanner) error {
			var item sensitiveRow
			if err := row.Scan(&item.banned, &item.twoFactorEnabled, &item.activeOrg, &item.sessionCreatedAt, &item.role, &item.deleting); err != nil {
				return err
			}
			rows = append(rows, item)
			return nil
		})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return publishing.ErrUnauthorized
	}
	if len(rows) != 1 {
		return publishing.ErrForbidden
	}
	item := rows[0]
	if item.banned {
		return publishing.ErrForbidden
	}
	if item.activeOrg.Valid && item.activeOrg.String != actor.OrganizationID && !publishing.IsDelegatedSession(ctx) {
		return publishing.ErrForbidden
	}
	if !item.role.Valid || item.role.String != "owner" || item.deleting {
		return publishing.ErrForbidden
	}
	if time.Since(item.sessionCreatedAt) > 15*time.Minute {
		return publishing.ErrUnauthorized
	}
	if !item.twoFactorEnabled {
		return publishing.ErrForbidden
	}
	return nil
}

type CreateWorkspaceInput struct {
	Name                          string         `json:"name"`
	Slug                          string         `json:"slug"`
	TimeZone                      string         `json:"timeZone,omitempty"`
	IdempotencyKey                string         `json:"idempotencyKey,omitempty"`
	KeepCurrentActiveOrganization bool           `json:"keepCurrentActiveOrganization,omitempty"`
	Logo                          *string        `json:"logo,omitempty"`
	Metadata                      map[string]any `json:"metadata,omitempty"`
	// Where the creator heard about Shots. Optional; kept once per person.
	HeardAbout *SignupSourceInput `json:"heardAbout,omitempty"`
}

// SignupSourceInput is one platform_signup_source value, and a short detail
// that only "other" takes.
type SignupSourceInput struct {
	Source string `json:"source"`
	Detail string `json:"detail,omitempty"`
}

// WorkspaceCreationMember is the actual membership returned by atomic creation
// or authorized replay, including a role changed after the original request.
type WorkspaceCreationMember struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organizationId"`
	UserID         string    `json:"userId"`
	Role           string    `json:"role"`
	CreatedAt      time.Time `json:"createdAt"`
}

type Workspace struct {
	ID                string                   `json:"id"`
	CreatedAt         time.Time                `json:"createdAt"`
	Logo              *string                  `json:"logo"`
	Name              string                   `json:"name"`
	Slug              string                   `json:"slug"`
	WorkspaceSettings *ent.WorkspaceSettings   `json:"workspaceSettings"`
	Metadata          *string                  `json:"metadata,omitempty"`
	CreationMember    *WorkspaceCreationMember `json:"creationMember,omitempty"`
}

type ListedWorkspaceDeletion struct {
	RequestedByUserID string    `json:"requestedByUserId"`
	ScheduledFor      time.Time `json:"scheduledFor"`
	Status            string    `json:"status"`
}

type ListedWorkspace struct {
	ID                     string                   `json:"id"`
	IsScheduledForDeletion bool                     `json:"isScheduledForDeletion"`
	Name                   string                   `json:"name"`
	Role                   string                   `json:"role"`
	Slug                   string                   `json:"slug"`
	WorkspaceDeletion      *ListedWorkspaceDeletion `json:"workspaceDeletion,omitempty"`
}

func (c *Configuration) ListWorkspaces(ctx context.Context, actor Actor) ([]ListedWorkspace, error) {
	ctx = withSystemViewer(ctx, "product:list-workspaces")
	items := []ListedWorkspace{}
	err := c.client.PlatformQuery(ctx, `SELECT m."organizationId", m.role, o.name, o.slug,
		d.status, d."requestedByUserId", d."scheduledFor"
		FROM member m
		JOIN organization o ON o.id = m."organizationId"
		LEFT JOIN workspace_deletion d ON d."organizationId" = o.id
		WHERE m."userId" = $1
		ORDER BY m."createdAt" ASC`,
		[]any{actor.UserID},
		func(row entsql.ColumnScanner) error {
			var (
				orgID, role, name, slug string
				delStatus               sql.NullString
				delRequestedBy          sql.NullString
				delScheduledFor         sql.NullTime
			)
			if err := row.Scan(&orgID, &role, &name, &slug, &delStatus, &delRequestedBy, &delScheduledFor); err != nil {
				return err
			}
			if delStatus.Valid && delStatus.String != string(workspacedeletion.StatusCANCELLED) &&
				(delStatus.String != string(workspacedeletion.StatusPENDING) || delRequestedBy.String != actor.UserID) {
				return nil
			}
			if role == "member" {
				role = "viewer"
			}
			isPending := delStatus.Valid && delStatus.String == string(workspacedeletion.StatusPENDING)
			item := ListedWorkspace{
				ID:                     orgID,
				IsScheduledForDeletion: isPending,
				Name:                   name,
				Role:                   role,
				Slug:                   slug,
			}
			if isPending {
				item.WorkspaceDeletion = &ListedWorkspaceDeletion{
					RequestedByUserID: delRequestedBy.String,
					ScheduledFor:      delScheduledFor.Time,
					Status:            delStatus.String,
				}
			}
			items = append(items, item)
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (c *Configuration) SetActiveWorkspace(ctx context.Context, actor Actor, organizationID string) error {
	ctx = withSystemViewer(ctx, "product:set-active-workspace")
	membership, err := c.client.Member.Query().Where(member.OrganizationID(organizationID), member.UserID(actor.UserID)).Only(ctx)
	if ent.IsNotFound(err) {
		return publishing.ErrNotFound
	}
	if err != nil {
		return err
	}
	deletion, err := c.client.WorkspaceDeletion.Query().Where(workspacedeletion.OrganizationID(membership.OrganizationID)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	if deletion != nil && (deletion.Status == workspacedeletion.StatusPROCESSING || deletion.Status == workspacedeletion.StatusPURGED ||
		(deletion.Status == workspacedeletion.StatusPENDING && deletion.RequestedByUserID != actor.UserID)) {
		return forbidden("This workspace is scheduled for deletion.")
	}
	_, err = c.client.Session.Update().Where(session.ID(actor.SessionID), session.UserID(actor.UserID)).
		SetActiveOrganizationID(organizationID).Save(ctx)
	return err
}

func (c *Configuration) GetWorkspace(ctx context.Context, organizationID string) (*Workspace, error) {
	ctx = ensureOrgViewer(ctx, organizationID)
	org, err := c.client.Organization.Query().Where(organization.ID(organizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	settings, err := c.client.WorkspaceSettings.Query().Where(workspacesettings.ID(org.ID)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	return &Workspace{ID: org.ID, CreatedAt: org.CreatedAt, Logo: org.Logo, Name: org.Name, Slug: org.Slug, WorkspaceSettings: settings}, nil
}

// NullableString distinguishes an omitted field from a deliberate null.
type NullableString struct {
	Set   bool
	Value *string
}

func (n *NullableString) UnmarshalJSON(data []byte) error {
	n.Set = true
	if bytes.Equal(data, []byte("null")) {
		n.Value = nil
		return nil
	}
	return json.Unmarshal(data, &n.Value)
}

type UpdateWorkspaceInput struct {
	// AIAgentEnabled is the AI kill switch; changing it is audited.
	AIAgentEnabled          *bool          `json:"aiAgentEnabled"`
	ReleaseReadinessEnabled *bool          `json:"releaseReadinessEnabled"`
	DefaultPublishTime      *string        `json:"defaultPublishTime"`
	Description             NullableString `json:"description"`
	Locale                  *string        `json:"locale"`
	Logo                    NullableString `json:"logo"`
	Name                    string         `json:"name"`
	Slug                    string         `json:"slug"`
	TimeZone                *string        `json:"timeZone"`
}

func (c *Configuration) UpdateWorkspace(ctx context.Context, actor Actor, input UpdateWorkspaceInput) (*Workspace, error) {
	ctx = ensureActorViewer(ctx, actor)
	name, err := NormalizeWorkspaceName(input.Name)
	if err != nil {
		return nil, err
	}
	input.Name = name
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if input.ReleaseReadinessEnabled != nil {
		if err := workspaceAdministrator(ctx, tx, actor, "workspace:update"); err != nil {
			return nil, err
		}
	}
	org, err := tx.Organization.Query().Where(organization.ID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	update := tx.Organization.UpdateOneID(org.ID).SetName(input.Name).SetSlug(input.Slug)
	if input.Logo.Set {
		if input.Logo.Value == nil {
			update.ClearLogo()
		} else {
			update.SetLogo(*input.Logo.Value)
		}
	}
	org, err = update.Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, conflict("This workspace slug is already taken.")
	}
	if err != nil {
		return nil, err
	}
	settings, err := tx.WorkspaceSettings.Query().Where(workspacesettings.ID(org.ID)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if settings == nil {
		settings, err = tx.WorkspaceSettings.Create().SetID(org.ID).Save(ctx)
		if err != nil {
			return nil, err
		}
	}
	settingsUpdate := tx.WorkspaceSettings.UpdateOneID(org.ID)
	readinessChanged := input.ReleaseReadinessEnabled != nil && *input.ReleaseReadinessEnabled != settings.ReleaseReadinessEnabled
	if input.ReleaseReadinessEnabled != nil {
		settingsUpdate.SetReleaseReadinessEnabled(*input.ReleaseReadinessEnabled)
	}
	aiAgentChanged := input.AIAgentEnabled != nil && *input.AIAgentEnabled != settings.AiAgentEnabled
	if input.AIAgentEnabled != nil {
		settingsUpdate.SetAiAgentEnabled(*input.AIAgentEnabled)
	}
	if input.DefaultPublishTime != nil {
		settingsUpdate.SetDefaultPublishTime(*input.DefaultPublishTime)
	}
	if input.Description.Set {
		if input.Description.Value == nil || *input.Description.Value == "" {
			settingsUpdate.ClearDescription()
		} else {
			settingsUpdate.SetDescription(*input.Description.Value)
		}
	}
	if input.Locale != nil {
		settingsUpdate.SetLocale(*input.Locale)
	}
	if input.TimeZone != nil {
		settingsUpdate.SetTimeZone(*input.TimeZone)
	}
	settings, err = settingsUpdate.Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.workspace_updated", "organization", org.ID); err != nil {
		return nil, err
	}
	if aiAgentChanged {
		action := "product.workspace_ai_agent_disabled"
		if *input.AIAgentEnabled {
			action = "product.workspace_ai_agent_enabled"
		}
		if err := appendConfigurationAudit(ctx, tx, actor, action, "organization", org.ID); err != nil {
			return nil, err
		}
	}
	if readinessChanged {
		if err := appendConfigurationAudit(ctx, tx, actor, "product.workspace_release_readiness_changed", "organization", org.ID,
			map[string]any{"enabled": *input.ReleaseReadinessEnabled}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Workspace{ID: org.ID, CreatedAt: org.CreatedAt, Logo: org.Logo, Name: org.Name, Slug: org.Slug, WorkspaceSettings: settings.Unwrap()}, nil
}

// UpdateWorkspaceAISettingsInput updates workspace-wide AI preferences without
// touching organization identity fields (name, slug, logo).
type UpdateWorkspaceAISettingsInput struct {
	AIAgentEnabled   *bool          `json:"aiAgentEnabled"`
	AIModelDefaults  map[string]any `json:"aiModelDefaults"`
	AIInstructions   NullableString `json:"aiInstructions"`
	AIProviderAPIKey NullableString `json:"aiProviderApiKey"`
}

func validAIProviderAPIKey(key string) bool {
	if !strings.HasPrefix(key, "sk-or-") || len(key) < 16 || len(key) > 512 {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7e {
			return false
		}
	}
	return true
}

func (c *Configuration) workspaceAISealKey() []byte {
	if len(c.aiKey) == 32 {
		return c.aiKey
	}
	return c.webhookKey
}

func (c *Configuration) openWorkspaceAIKeyWithFallback(organizationID, sealed string) (string, error) {
	candidates := [][]byte{c.aiKey, c.aiKeyPrevious, c.webhookKey}
	tried := 0
	for _, key := range candidates {
		if len(key) != 32 {
			continue
		}
		tried++
		plain, err := openWorkspaceAIKey(key, organizationID, sealed)
		if err == nil {
			return plain, nil
		}
		if !errors.Is(err, ErrAIKeyDecryptionFailed) {
			return "", err
		}
	}
	if tried == 0 {
		return "", ErrAIKeyEncryptionUnavailable
	}
	return "", ErrAIKeyDecryptionFailed
}

func formatAPIKeyHint(apiKey string) string {
	suffix := apiKey[len(apiKey)-4:]
	switch {
	case strings.HasPrefix(apiKey, "sk-or-"):
		return "sk-or-…" + suffix
	case strings.HasPrefix(apiKey, "sk-"):
		return "sk-…" + suffix
	default:
		return "…" + suffix
	}
}

func deriveWorkspaceAIKey(root []byte) []byte {
	sum := sha256.Sum256(append([]byte("shots-workspace-ai-key-v1:"), root...))
	return sum[:]
}

func sealWorkspaceAIKey(key []byte, organizationID, secret string) (string, error) {
	if len(key) != 32 {
		return "", ErrAIKeyEncryptionUnavailable
	}
	block, err := aes.NewCipher(deriveWorkspaceAIKey(key))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	aad := []byte("workspace-ai-key-v1:" + organizationID)
	sealed := gcm.Seal(nil, nonce, []byte(secret), aad)
	return base64.RawURLEncoding.EncodeToString(nonce) + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func openWorkspaceAIKey(key []byte, organizationID, sealed string) (string, error) {
	if len(key) != 32 {
		return "", ErrAIKeyEncryptionUnavailable
	}
	parts := strings.Split(sealed, ".")
	if len(parts) != 2 {
		return "", ErrAIKeyDecryptionFailed
	}
	nonce, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", ErrAIKeyDecryptionFailed
	}
	ciphertext, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", ErrAIKeyDecryptionFailed
	}
	block, err := aes.NewCipher(deriveWorkspaceAIKey(key))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(nonce) != gcm.NonceSize() {
		return "", ErrAIKeyDecryptionFailed
	}
	aad := []byte("workspace-ai-key-v1:" + organizationID)
	plain, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return "", ErrAIKeyDecryptionFailed
	}
	return string(plain), nil
}

func aiDefaultsContainBYOKTier(defaults map[string]any) bool {
	for _, raw := range defaults {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if tier, _ := entry["tier"].(string); tier != "" && tier != "fast" {
			return true
		}
	}
	return false
}

func stripBYOKTiersFromDefaults(defaults map[string]any) map[string]any {
	cleaned := make(map[string]any, len(defaults))
	for slot, raw := range defaults {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if tier, _ := entry["tier"].(string); tier == "fast" {
			cleaned[slot] = entry
		}
	}
	return cleaned
}

func (c *Configuration) UpdateWorkspaceAISettings(ctx context.Context, actor Actor, input UpdateWorkspaceAISettingsInput) (*Workspace, error) {
	ctx = ensureActorViewer(ctx, actor)
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := workspaceAdministrator(ctx, tx, actor, "workspace:update"); err != nil {
		return nil, err
	}
	org, err := tx.Organization.Query().Where(organization.ID(actor.OrganizationID), func(s *entsql.Selector) { s.ForUpdate() }).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	settings, err := tx.WorkspaceSettings.Query().Where(workspacesettings.ID(org.ID), func(s *entsql.Selector) { s.ForUpdate() }).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if settings == nil {
		settings, err = tx.WorkspaceSettings.Create().SetID(org.ID).Save(ctx)
		if err != nil {
			return nil, err
		}
	}
	settingsUpdate := tx.WorkspaceSettings.UpdateOneID(org.ID)
	aiAgentChanged := input.AIAgentEnabled != nil && *input.AIAgentEnabled != settings.AiAgentEnabled
	if input.AIAgentEnabled != nil {
		settingsUpdate.SetAiAgentEnabled(*input.AIAgentEnabled)
	}
	hasExistingKey := settings.AiProviderKeyEncrypted != nil && *settings.AiProviderKeyEncrypted != ""
	hasKeyAfter := hasExistingKey
	keyAuditAction := ""
	if input.AIProviderAPIKey.Set {
		if input.AIProviderAPIKey.Value == nil || strings.TrimSpace(*input.AIProviderAPIKey.Value) == "" {
			settingsUpdate.ClearAiProviderKeyEncrypted().ClearAiProviderKeyHint()
			hasKeyAfter = false
			if hasExistingKey {
				keyAuditAction = "product.workspace_ai_provider_key_removed"
			}
		} else {
			trimmed := strings.TrimSpace(*input.AIProviderAPIKey.Value)
			if !validAIProviderAPIKey(trimmed) {
				return nil, invalid("Enter a valid OpenRouter API key.")
			}
			sealed, err := sealWorkspaceAIKey(c.workspaceAISealKey(), org.ID, trimmed)
			if err != nil {
				return nil, err
			}
			settingsUpdate.SetAiProviderKeyEncrypted(sealed).SetAiProviderKeyHint(formatAPIKeyHint(trimmed))
			hasKeyAfter = true
			keyAuditAction = "product.workspace_ai_provider_key_updated"
		}
	}
	if input.AIModelDefaults != nil {
		if !hasKeyAfter && aiDefaultsContainBYOKTier(input.AIModelDefaults) {
			return nil, invalid("Balanced and Deep models require your own OpenRouter API key.")
		}
		settingsUpdate.SetAiModelDefaults(input.AIModelDefaults)
	} else if !hasKeyAfter && aiDefaultsContainBYOKTier(settings.AiModelDefaults) {
		// Removing the workspace BYOK key resets any Balanced/Deep defaults back to Haiku.
		settingsUpdate.SetAiModelDefaults(stripBYOKTiersFromDefaults(settings.AiModelDefaults))
	}
	if input.AIInstructions.Set {
		if input.AIInstructions.Value == nil || strings.TrimSpace(*input.AIInstructions.Value) == "" {
			settingsUpdate.ClearAiInstructions()
		} else {
			settingsUpdate.SetAiInstructions(strings.TrimSpace(*input.AIInstructions.Value))
		}
	}
	settings, err = settingsUpdate.Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.workspace_ai_settings_updated", "organization", org.ID); err != nil {
		return nil, err
	}
	if keyAuditAction != "" {
		if err := appendConfigurationAudit(ctx, tx, actor, keyAuditAction, "organization", org.ID); err != nil {
			return nil, err
		}
	}
	if aiAgentChanged {
		action := "product.workspace_ai_agent_disabled"
		if *input.AIAgentEnabled {
			action = "product.workspace_ai_agent_enabled"
		}
		if err := appendConfigurationAudit(ctx, tx, actor, action, "organization", org.ID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Workspace{ID: org.ID, CreatedAt: org.CreatedAt, Logo: org.Logo, Name: org.Name, Slug: org.Slug, WorkspaceSettings: settings.Unwrap()}, nil
}

// GetWorkspaceAIProviderKey decrypts the workspace's BYOK OpenRouter API key
// for server-side assistant execution. Never exposed to browser clients.
func (c *Configuration) GetWorkspaceAIProviderKey(ctx context.Context, actor Actor) (*string, error) {
	ctx = ensureActorViewer(ctx, actor)
	if !actor.IsSession() {
		return nil, publishing.ErrForbidden
	}
	if err := c.authorizeRoles(ctx, actor, launchEditRoles...); err != nil {
		return nil, err
	}
	if err := requireNotDenied(ctx, c.client, actor, "workspace:read"); err != nil {
		return nil, err
	}
	if err := requireNotDenied(ctx, c.client, actor, "artifact:edit"); err != nil {
		return nil, err
	}
	if err := c.requireWorkspaceFeature(ctx, actor.OrganizationID, "workspace:use"); err != nil {
		return nil, err
	}
	settings, err := c.client.WorkspaceSettings.Query().
		Where(workspacesettings.ID(actor.OrganizationID)).
		Select(workspacesettings.FieldAiAgentEnabled, workspacesettings.FieldAiProviderKeyEncrypted).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !settings.AiAgentEnabled {
		return nil, publishing.ErrForbidden
	}
	if settings.AiProviderKeyEncrypted == nil || *settings.AiProviderKeyEncrypted == "" {
		return nil, nil
	}
	plain, err := c.openWorkspaceAIKeyWithFallback(actor.OrganizationID, *settings.AiProviderKeyEncrypted)
	if err != nil {
		return nil, err
	}
	if err := c.appendAudit(ctx, actor, "product.workspace_ai_provider_key_accessed", "organization", actor.OrganizationID, nil); err != nil {
		return nil, err
	}
	return &plain, nil
}
