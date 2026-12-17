package product

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/captureactioncache"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/captureattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/capturequalityreport"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/featureflagsource"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformappconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformcapturesecret"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformenvironmentprofile"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/privaterunnernode"
	releaseautomationent "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releaseautomation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourceevent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/sourceapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/sessionstate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/totp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/featureflags"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	automation "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releaseautomation"
	"github.com/lucsky/cuid"
)

const (
	// EventCaptureVaultDispatch triggers Tier-2 automated vault login / token
	// exchange recovery when a capture session expires.
	EventCaptureVaultDispatch = "capture_vault.dispatch"
	captureVaultCooldown      = 5 * time.Minute
)

var (
	envSlugPattern   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,46}[a-z0-9])?$`)
	kmsKeyPattern    = regexp.MustCompile(`^(arn:aws(-[a-z]+)?:kms:[a-z0-9-]+:\d{12}:(key|alias)/[A-Za-z0-9/_-]+|alias/[A-Za-z0-9/_-]+|[0-9a-fA-F-]{36})$`)
	privateHostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	blockedCIDRs     = []netip.Prefix{
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("fd00:ec2::/32"),
		netip.MustParsePrefix("::ffff:169.254.0.0/112"),
	}
)

// runtimeCaptureRunner is an optional extension implemented by browser.Runner
// supporting per-connection runtime selection (Browserbase / Cloudflare),
// persistent Browserbase Contexts, and Zero-LLM Vault login.
type runtimeCaptureRunner interface {
	AllocateForRuntime(ctx context.Context, runtime string, opts browser.AllocateOptions) (string, error)
	CreateContext(ctx context.Context, runtime string) (string, error)
	LiveViewForRuntime(ctx context.Context, runtime, sessionID string, connectWithin time.Duration) (string, error)
	CloseForRuntime(ctx context.Context, runtime, sessionID string) error
	OpenLoginForRuntime(ctx context.Context, runtime, sessionID string, target browser.Target) error
	ExportWithRoutesForRuntime(ctx context.Context, runtime, sessionID string, target browser.Target) (*browser.State, []browser.DiscoveredRoute, error)
	VerifyForRuntime(ctx context.Context, runtime, sessionID string, target browser.Target, state *browser.State) error
	RunForRuntime(ctx context.Context, runtime, sessionID string, input browser.RunInput) (*browser.RunResult, error)
	RunVaultLogin(ctx context.Context, runtime, sessionID string, target browser.Target, loginHosts []string, recipe browser.VaultLoginRecipe, creds browser.VaultCredentials) (*browser.VaultLoginResult, error)
	RunTicketLogin(ctx context.Context, runtime, sessionID string, target browser.Target, loginHosts []string, ticketURL string) (*browser.VaultLoginResult, error)
	DiscoverLoginRecipe(ctx context.Context, runtime, sessionID string, target browser.Target, loginHosts []string) (*browser.VaultLoginRecipe, error)
}

func (c *Configuration) openLoginForRuntime(ctx context.Context, runtime, sessionID string, target browser.Target) error {
	if rr, ok := c.captureRunner.(runtimeCaptureRunner); ok {
		return rr.OpenLoginForRuntime(ctx, runtime, sessionID, target)
	}
	return c.captureRunner.OpenLogin(ctx, sessionID, target)
}

func (c *Configuration) liveViewForRuntime(ctx context.Context, runtime, sessionID string, connectWithin time.Duration) (string, error) {
	if rr, ok := c.captureRunner.(runtimeCaptureRunner); ok {
		return rr.LiveViewForRuntime(ctx, runtime, sessionID, connectWithin)
	}
	return c.captureRunner.LiveView(ctx, sessionID, connectWithin)
}

func (c *Configuration) exportWithRoutesForRuntime(ctx context.Context, runtime, sessionID string, target browser.Target) (*browser.State, []browser.DiscoveredRoute, error) {
	if rr, ok := c.captureRunner.(runtimeCaptureRunner); ok {
		return rr.ExportWithRoutesForRuntime(ctx, runtime, sessionID, target)
	}
	return c.captureRunner.ExportWithRoutes(ctx, sessionID, target)
}

func (c *Configuration) verifyForRuntime(ctx context.Context, runtime, sessionID string, target browser.Target, state *browser.State) error {
	if rr, ok := c.captureRunner.(runtimeCaptureRunner); ok {
		return rr.VerifyForRuntime(ctx, runtime, sessionID, target, state)
	}
	return c.captureRunner.Verify(ctx, sessionID, target, state)
}

func (c *Configuration) closeForRuntime(ctx context.Context, runtime, sessionID string) error {
	if rr, ok := c.captureRunner.(runtimeCaptureRunner); ok {
		return rr.CloseForRuntime(ctx, runtime, sessionID)
	}
	return c.captureRunner.Close(ctx, sessionID)
}

type captureVaultDispatcher interface {
	StartCaptureVaultRecovery(ctx context.Context, org, connectionID string) error
}

// EnvironmentProfileRecord is the safe API view of PlatformEnvironmentProfile
// (encrypted access headers are never returned, only configured host scopes).
type EnvironmentProfileRecord struct {
	ID                     string    `json:"id"`
	SourceAppID            *string   `json:"sourceAppId"`
	Slug                   string    `json:"slug"`
	Name                   string    `json:"name"`
	RuntimeProvider        string    `json:"runtimeProvider"`
	AllowEphemeralPreviews bool      `json:"allowEphemeralPreviews"`
	PreviewHostPatterns    []string  `json:"previewHostPatterns"`
	HeaderHostScopes       []string  `json:"headerHostScopes"`
	HasAccessHeaders       bool      `json:"hasAccessHeaders"`
	WafBypassHeaderName    *string   `json:"wafBypassHeaderName,omitempty"`
	PrivateRunnerID        *string   `json:"privateRunnerId,omitempty"`
	CreatedAt              time.Time `json:"createdAt"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

func environmentProfileRecord(row *ent.PlatformEnvironmentProfile) EnvironmentProfileRecord {
	patterns := row.PreviewHostPatterns
	if patterns == nil {
		patterns = []string{}
	}
	scopes := row.HeaderHostScopes
	if scopes == nil {
		scopes = []string{}
	}
	return EnvironmentProfileRecord{
		ID:                     row.ID,
		SourceAppID:            row.SourceAppID,
		Slug:                   row.Slug,
		Name:                   row.Name,
		RuntimeProvider:        string(row.RuntimeProvider),
		AllowEphemeralPreviews: row.AllowEphemeralPreviews,
		PreviewHostPatterns:    patterns,
		HeaderHostScopes:       scopes,
		HasAccessHeaders:       row.AccessHeadersCiphertext != nil && *row.AccessHeadersCiphertext != "",
		WafBypassHeaderName:    row.WafBypassHeaderName,
		PrivateRunnerID:        row.PrivateRunnerID,
		CreatedAt:              row.CreatedAt,
		UpdatedAt:              row.UpdatedAt,
	}
}

// CreateEnvironmentProfileInput defines a reusable staging/production/preview
// environment profile with optional origin-scoped access headers (Vercel
// Protection Bypass, Cloudflare Access Service Token, or WAF allowlist header).
type CreateEnvironmentProfileInput struct {
	SourceAppID            *string                `json:"sourceAppId,omitempty"`
	Slug                   string                 `json:"slug"`
	Name                   string                 `json:"name"`
	RuntimeProvider        string                 `json:"runtimeProvider,omitempty"`
	AllowEphemeralPreviews bool                   `json:"allowEphemeralPreviews,omitempty"`
	PreviewHostPatterns    []string               `json:"previewHostPatterns,omitempty"`
	AccessHeaders          []browser.AccessHeader `json:"accessHeaders,omitempty"`
	WafBypassHeaderName    *string                `json:"wafBypassHeaderName,omitempty"`
	PrivateRunnerID        *string                `json:"privateRunnerId,omitempty"`
}

// UpdateEnvironmentProfileInput updates an existing PlatformEnvironmentProfile.
type UpdateEnvironmentProfileInput struct {
	Name                   *string                 `json:"name,omitempty"`
	RuntimeProvider        *string                 `json:"runtimeProvider,omitempty"`
	AllowEphemeralPreviews *bool                   `json:"allowEphemeralPreviews,omitempty"`
	PreviewHostPatterns    *[]string               `json:"previewHostPatterns,omitempty"`
	AccessHeaders          *[]browser.AccessHeader `json:"accessHeaders,omitempty"`
	ClearAccessHeaders     bool                    `json:"clearAccessHeaders,omitempty"`
	WafBypassHeaderName    *string                 `json:"wafBypassHeaderName,omitempty"`
	PrivateRunnerID        *string                 `json:"privateRunnerId,omitempty"`
}

func validateAccessHeaders(headers []browser.AccessHeader) ([]browser.AccessHeader, []string, error) {
	if len(headers) > 10 {
		return nil, nil, invalid("Configure at most 10 origin-scoped access headers.")
	}
	normalized := make([]browser.AccessHeader, 0, len(headers))
	scopes := []string{}
	seenScope := map[string]bool{}
	for _, h := range headers {
		if !browser.ValidAccessHeader(h) {
			return nil, nil, invalid("Each access header needs a valid header name, non-empty value, and approved public host patterns.")
		}
		targetHosts := make([]string, 0, len(h.TargetHosts))
		for _, host := range h.TargetHosts {
			hostNorm := strings.ToLower(strings.TrimSpace(host))
			if !slices.Contains(targetHosts, hostNorm) {
				targetHosts = append(targetHosts, hostNorm)
			}
			if !seenScope[hostNorm] {
				seenScope[hostNorm] = true
				scopes = append(scopes, hostNorm)
			}
		}
		normalized = append(normalized, browser.AccessHeader{
			Name:        strings.TrimSpace(h.Name),
			Value:       h.Value,
			TargetHosts: targetHosts,
		})
	}
	return normalized, scopes, nil
}

func normalizeHostPatterns(patterns []string) ([]string, error) {
	if len(patterns) > browser.MaxHosts {
		return nil, invalid("Configure at most 10 preview host patterns.")
	}
	out := make([]string, 0, len(patterns))
	for _, raw := range patterns {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		if !browser.ValidHost(p) {
			return nil, invalid("Preview host patterns must be public hosts or wildcards such as *.vercel.app.")
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func validPrivateHostPattern(h string) bool {
	if h == "" || len(h) > 253 || strings.ContainsAny(h, " /:@") {
		return false
	}
	if strings.HasPrefix(h, "*.") {
		rest := h[2:]
		if !strings.Contains(rest, ".") {
			return false
		}
		h = rest
	} else if strings.Contains(h, "*") {
		return false
	}
	labels := strings.Split(h, ".")
	for _, label := range labels {
		if !privateHostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func mapSealError(err error) error {
	if errors.Is(err, sessionstate.ErrUnavailable) {
		return &browser.Failure{Code: browser.ProviderUnavailable}
	}
	return err
}

// CreateEnvironmentProfile creates a unified staging/production/preview profile.
func (c *Configuration) CreateEnvironmentProfile(ctx context.Context, actor Actor, input CreateEnvironmentProfileInput) (*EnvironmentProfileRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return nil, err
	}
	slug := strings.ToLower(strings.TrimSpace(input.Slug))
	name := strings.TrimSpace(input.Name)
	if !envSlugPattern.MatchString(slug) {
		return nil, invalid("Use a lowercase slug such as staging, production, or pr-preview.")
	}
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return nil, invalid("Name the environment profile.")
	}
	runtime := strings.ToLower(strings.TrimSpace(input.RuntimeProvider))
	if runtime == "" {
		runtime = browser.RuntimeBrowserbase
	}
	if !browser.ValidRuntimeProvider(runtime) {
		return nil, invalid("Runtime provider must be cloudflare, browserbase, or private_runner.")
	}
	patterns, err := normalizeHostPatterns(input.PreviewHostPatterns)
	if err != nil {
		return nil, err
	}
	normalizedHeaders, scopes, err := validateAccessHeaders(input.AccessHeaders)
	if err != nil {
		return nil, err
	}
	if len(normalizedHeaders) > 0 && c.captureKeys == nil {
		return nil, ErrAuthenticatedCaptureUnavailable
	}
	sourceAppID := TrimOptional(input.SourceAppID)
	privateRunnerID := TrimOptional(input.PrivateRunnerID)
	wafHeader := TrimOptional(input.WafBypassHeaderName)

	id := cuid.New()
	var sealedHeaders string
	if len(normalizedHeaders) > 0 {
		raw, err := json.Marshal(normalizedHeaders)
		if err != nil {
			return nil, err
		}
		defer clear(raw)
		sealedHeaders, err = c.captureKeys.SealPurpose(ctx, raw, sessionstate.Binding{
			Organization: actor.OrganizationID,
			Connection:   id,
			Environment:  slug,
			Generation:   1,
		}, sessionstate.PurposeAccessHeaders, "")
		if err != nil {
			return nil, mapSealError(err)
		}
	}

	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if sourceAppID != nil {
		owned, err := tx.SourceApp.Query().Where(sourceapp.ID(*sourceAppID), sourceapp.OrganizationID(actor.OrganizationID)).Exist(ctx)
		if err != nil {
			return nil, err
		}
		if !owned {
			return nil, publishing.ErrNotFound
		}
	}
	if privateRunnerID != nil {
		owned, err := tx.PrivateRunnerNode.Query().Where(
			privaterunnernode.ID(*privateRunnerID),
			privaterunnernode.OrganizationID(actor.OrganizationID),
			privaterunnernode.StatusNEQ(privaterunnernode.StatusREVOKED),
		).Exist(ctx)
		if err != nil {
			return nil, err
		}
		if !owned {
			return nil, publishing.ErrNotFound
		}
	}
	create := tx.PlatformEnvironmentProfile.Create().
		SetID(id).
		SetOrganizationID(actor.OrganizationID).
		SetNillableSourceAppID(sourceAppID).
		SetSlug(slug).
		SetName(name).
		SetRuntimeProvider(platformenvironmentprofile.RuntimeProvider(runtime)).
		SetAllowEphemeralPreviews(input.AllowEphemeralPreviews).
		SetPreviewHostPatterns(patterns).
		SetHeaderHostScopes(scopes).
		SetNillableWafBypassHeaderName(wafHeader).
		SetNillablePrivateRunnerID(privateRunnerID).
		SetCreatedByUserID(actor.UserID)
	if sealedHeaders != "" {
		create.SetAccessHeadersCiphertext(sealedHeaders)
	}
	row, err := create.Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, publishing.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.environment_profile_created", "platform_environment_profile", row.ID, map[string]any{"slug": slug, "runtime": runtime}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rec := environmentProfileRecord(row)
	return &rec, nil
}

// ListEnvironmentProfiles returns all environment profiles for the workspace.
func (c *Configuration) ListEnvironmentProfiles(ctx context.Context, actor Actor) ([]EnvironmentProfileRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	rows, err := c.client.PlatformEnvironmentProfile.Query().
		Where(platformenvironmentprofile.OrganizationID(actor.OrganizationID)).
		Order(ent.Asc(platformenvironmentprofile.FieldName)).
		Limit(200).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]EnvironmentProfileRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, environmentProfileRecord(row))
	}
	return out, nil
}

// UpdateEnvironmentProfile updates connectivity, preview patterns, runtime, or access headers.
func (c *Configuration) UpdateEnvironmentProfile(ctx context.Context, actor Actor, id string, input UpdateEnvironmentProfileInput) (*EnvironmentProfileRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return nil, err
	}
	snap, err := c.client.PlatformEnvironmentProfile.Query().Where(
		platformenvironmentprofile.ID(id),
		platformenvironmentprofile.OrganizationID(actor.OrganizationID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	var nextName *string
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" || utf8.RuneCountInString(name) > 120 {
			return nil, invalid("Name the environment profile.")
		}
		nextName = &name
	}
	var nextRuntime *string
	if input.RuntimeProvider != nil {
		rp := strings.ToLower(strings.TrimSpace(*input.RuntimeProvider))
		if !browser.ValidRuntimeProvider(rp) || rp == "" {
			return nil, invalid("Runtime provider must be cloudflare, browserbase, or private_runner.")
		}
		nextRuntime = &rp
	}
	var nextPatterns []string
	if input.PreviewHostPatterns != nil {
		nextPatterns, err = normalizeHostPatterns(*input.PreviewHostPatterns)
		if err != nil {
			return nil, err
		}
	}
	var sealedHeaders string
	var nextScopes []string
	clearHeaders := input.ClearAccessHeaders
	if !clearHeaders && input.AccessHeaders != nil {
		if len(*input.AccessHeaders) == 0 {
			clearHeaders = true
		} else {
			if c.captureKeys == nil {
				return nil, ErrAuthenticatedCaptureUnavailable
			}
			var normalized []browser.AccessHeader
			normalized, nextScopes, err = validateAccessHeaders(*input.AccessHeaders)
			if err != nil {
				return nil, err
			}
			raw, err := json.Marshal(normalized)
			if err != nil {
				return nil, err
			}
			defer clear(raw)
			sealedHeaders, err = c.captureKeys.SealPurpose(ctx, raw, sessionstate.Binding{
				Organization: actor.OrganizationID,
				Connection:   snap.ID,
				Environment:  snap.Slug,
				Generation:   1,
			}, sessionstate.PurposeAccessHeaders, "")
			if err != nil {
				return nil, mapSealError(err)
			}
		}
	}

	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	existing, err := tx.PlatformEnvironmentProfile.Query().Where(
		platformenvironmentprofile.ID(id),
		platformenvironmentprofile.OrganizationID(actor.OrganizationID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	upd := tx.PlatformEnvironmentProfile.UpdateOneID(existing.ID)
	if nextName != nil {
		upd.SetName(*nextName)
	}
	if nextRuntime != nil {
		upd.SetRuntimeProvider(platformenvironmentprofile.RuntimeProvider(*nextRuntime))
	}
	if input.AllowEphemeralPreviews != nil {
		upd.SetAllowEphemeralPreviews(*input.AllowEphemeralPreviews)
	}
	if input.PreviewHostPatterns != nil {
		upd.SetPreviewHostPatterns(nextPatterns)
	}
	if input.WafBypassHeaderName != nil {
		if trimmed := strings.TrimSpace(*input.WafBypassHeaderName); trimmed == "" {
			upd.ClearWafBypassHeaderName()
		} else {
			upd.SetWafBypassHeaderName(trimmed)
		}
	}
	if input.PrivateRunnerID != nil {
		if trimmed := strings.TrimSpace(*input.PrivateRunnerID); trimmed == "" {
			upd.ClearPrivateRunnerID()
		} else {
			owned, err := tx.PrivateRunnerNode.Query().Where(
				privaterunnernode.ID(trimmed),
				privaterunnernode.OrganizationID(actor.OrganizationID),
				privaterunnernode.StatusNEQ(privaterunnernode.StatusREVOKED),
			).Exist(ctx)
			if err != nil {
				return nil, err
			}
			if !owned {
				return nil, publishing.ErrNotFound
			}
			upd.SetPrivateRunnerID(trimmed)
		}
	}
	if clearHeaders {
		upd.ClearAccessHeadersCiphertext().SetHeaderHostScopes([]string{})
	} else if sealedHeaders != "" {
		upd.SetAccessHeadersCiphertext(sealedHeaders).SetHeaderHostScopes(nextScopes)
	}
	row, err := upd.Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.environment_profile_updated", "platform_environment_profile", row.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rec := environmentProfileRecord(row)
	return &rec, nil
}

// DeleteEnvironmentProfile deletes an environment profile scoped to actor's org.
func (c *Configuration) DeleteEnvironmentProfile(ctx context.Context, actor Actor, id string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	existing, err := tx.PlatformEnvironmentProfile.Query().Where(
		platformenvironmentprofile.ID(id),
		platformenvironmentprofile.OrganizationID(actor.OrganizationID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return publishing.ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := tx.PlatformEnvironmentProfile.DeleteOneID(existing.ID).Exec(ctx); err != nil {
		return err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.environment_profile_deleted", "platform_environment_profile", existing.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateCaptureConnectionInput edits mutable settings on an existing connection.
// Origin and ExpectedAccount remain immutable so authority cannot silently shift;
// changing Hosts bumps Generation and clears cached session state so older
// session ciphertexts cannot replay.
type UpdateCaptureConnectionInput struct {
	Name                 *string                 `json:"name,omitempty"`
	Hosts                *[]string               `json:"hosts,omitempty"`
	LoginHosts           *[]string               `json:"loginHosts,omitempty"`
	ProtectedPath        *string                 `json:"protectedPath,omitempty"`
	IdentitySelector     *string                 `json:"identitySelector,omitempty"`
	BootstrapURL         *string                 `json:"bootstrapUrl,omitempty"`
	BootstrapSecret      *string                 `json:"bootstrapSecret,omitempty"`
	ClearBootstrap       bool                    `json:"clearBootstrap,omitempty"`
	EnvironmentProfileID *string                 `json:"environmentProfileId,omitempty"`
	RuntimeProvider      *string                 `json:"runtimeProvider,omitempty"`
	AuthStrategy         *string                 `json:"authStrategy,omitempty"`
	KmsKeyID             *string                 `json:"kmsKeyId,omitempty"`
	AccessHeaders        *[]browser.AccessHeader `json:"accessHeaders,omitempty"`
	ClearAccessHeaders   bool                    `json:"clearAccessHeaders,omitempty"`
}

func validateBootstrapURLOnly(rawURL string, hosts []string) (string, error) {
	cleaned := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(cleaned)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || !capture.PublicPageURL(cleaned) || !browser.HostApproved(parsed.Hostname(), hosts) {
		return "", invalid("Bootstrap URL must be an https endpoint on one of the connection's approved hosts.")
	}
	return cleaned, nil
}

// UpdateCaptureConnection edits an existing authenticated capture connection in place.
func (c *Configuration) UpdateCaptureConnection(ctx context.Context, actor Actor, id string, input UpdateCaptureConnectionInput) (*CaptureConnectionRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return nil, err
	}
	snap, err := c.client.PlatformAppConnection.Query().Where(
		platformappconnection.ID(id),
		platformappconnection.OrganizationID(actor.OrganizationID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if snap.Status == platformappconnection.StatusREVOKED {
		return nil, invalid("Revoked connections cannot be edited; create a new connection instead.")
	}

	nextHosts := snap.Hosts
	if input.Hosts != nil {
		nextHosts = *input.Hosts
	}
	nextLoginHosts := snap.LoginHosts
	if input.LoginHosts != nil {
		nextLoginHosts = *input.LoginHosts
	}
	nextProtected := snap.ProtectedPath
	if input.ProtectedPath != nil {
		nextProtected = strings.TrimSpace(*input.ProtectedPath)
	}
	nextSelector := snap.IdentitySelector
	if input.IdentitySelector != nil {
		nextSelector = strings.TrimSpace(*input.IdentitySelector)
	}
	var nextRuntime *string
	if input.RuntimeProvider != nil {
		rp := strings.ToLower(strings.TrimSpace(*input.RuntimeProvider))
		if !browser.ValidRuntimeProvider(rp) || rp == "" {
			return nil, invalid("Runtime provider must be cloudflare, browserbase, or private_runner.")
		}
		nextRuntime = &rp
	}
	effectiveRuntime := snap.RuntimeProvider
	if nextRuntime != nil {
		effectiveRuntime = *nextRuntime
	}
	target := browser.Target{
		Origin:           snap.Origin,
		Hosts:            nextHosts,
		ProtectedPath:    nextProtected,
		IdentitySelector: nextSelector,
		ExpectedAccount:  snap.ExpectedAccount,
	}
	if err := target.ValidateWithPrivateMode(effectiveRuntime == browser.RuntimePrivateRunner); err != nil {
		return nil, invalid(err.Error())
	}
	if len(nextLoginHosts)+len(nextHosts) > browser.MaxHosts+10 {
		return nil, invalid("Approve at most 10 sign-in hosts.")
	}
	for _, host := range nextLoginHosts {
		if !browser.ValidHost(host) {
			return nil, invalid("Sign-in hosts must be public host names, such as accounts.example.com.")
		}
	}
	var nextName *string
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" || utf8.RuneCountInString(name) > 160 {
			return nil, invalid("Name the connection.")
		}
		nextName = &name
	}
	var nextStrategy *string
	if input.AuthStrategy != nil {
		strat := strings.ToLower(strings.TrimSpace(*input.AuthStrategy))
		switch strat {
		case "live_view", "bootstrap_hmac", "password_totp", "email_otp", "clerk_token", "supabase_admin", "browserbase_context":
			nextStrategy = &strat
		default:
			return nil, invalid("Unsupported auth strategy.")
		}
	}
	candKMS := ""
	if snap.KmsKeyID != nil {
		candKMS = *snap.KmsKeyID
	}
	if input.KmsKeyID != nil {
		trimmed := strings.TrimSpace(*input.KmsKeyID)
		if trimmed == "" {
			candKMS = ""
		} else if !kmsKeyPattern.MatchString(trimmed) {
			return nil, invalid("KMS key ID must be a valid AWS KMS ARN, alias, or UUID.")
		} else {
			candKMS = trimmed
		}
	}

	// Validate and seal bootstrap secret & access headers OUTSIDE the DB transaction.
	var nextBootstrapURL *string
	var sealedBootstrap string
	if !input.ClearBootstrap {
		if input.BootstrapSecret != nil {
			urlPtr := input.BootstrapURL
			if urlPtr == nil {
				urlPtr = snap.BootstrapURL
			}
			bURL, bSec, err := validateBootstrapConfig(urlPtr, input.BootstrapSecret, nextHosts)
			if err != nil {
				return nil, err
			}
			if bURL != nil {
				if c.captureKeys == nil {
					return nil, ErrAuthenticatedCaptureUnavailable
				}
				sealedBootstrap, err = c.captureKeys.SealBootstrapContext(ctx, []byte(bSec), sessionstate.Binding{
					Organization: actor.OrganizationID,
					Connection:   snap.ID,
					Environment:  snap.Environment,
				}, candKMS)
				if err != nil {
					return nil, mapSealError(err)
				}
				nextBootstrapURL = bURL
			}
		} else if input.BootstrapURL != nil {
			if strings.TrimSpace(*input.BootstrapURL) == "" {
				input.ClearBootstrap = true
			} else if snap.BootstrapSecretCiphertext != nil {
				cleaned, err := validateBootstrapURLOnly(*input.BootstrapURL, nextHosts)
				if err != nil {
					return nil, err
				}
				nextBootstrapURL = &cleaned
			} else {
				return nil, invalid("Bootstrap signing secret must be at least 16 characters.")
			}
		} else if snap.BootstrapURL != nil && input.Hosts != nil {
			if _, err := validateBootstrapURLOnly(*snap.BootstrapURL, nextHosts); err != nil {
				return nil, invalid("Existing bootstrap URL is no longer on the connection's approved hosts; clear or update it.")
			}
		}
	}

	clearAccessHeaders := input.ClearAccessHeaders
	var sealedAccessHeaders string
	if !clearAccessHeaders && input.AccessHeaders != nil {
		if len(*input.AccessHeaders) == 0 {
			clearAccessHeaders = true
		} else {
			if c.captureKeys == nil {
				return nil, ErrAuthenticatedCaptureUnavailable
			}
			normalized, _, err := validateAccessHeaders(*input.AccessHeaders)
			if err != nil {
				return nil, err
			}
			raw, err := json.Marshal(normalized)
			if err != nil {
				return nil, err
			}
			defer clear(raw)
			sealedAccessHeaders, err = c.captureKeys.SealPurpose(ctx, raw, sessionstate.Binding{
				Organization: actor.OrganizationID,
				Connection:   snap.ID,
				Environment:  snap.Environment,
				Generation:   0,
			}, sessionstate.PurposeAccessHeaders, candKMS)
			if err != nil {
				return nil, mapSealError(err)
			}
		}
	}

	var bbContextID string
	if nextRuntime != nil && *nextRuntime == browser.RuntimeBrowserbase && (snap.BrowserbaseContextID == nil || *snap.BrowserbaseContextID == "") {
		if rr, ok := c.captureRunner.(runtimeCaptureRunner); ok {
			ctxID, ctxErr := rr.CreateContext(ctx, *nextRuntime)
			if ctxErr != nil || ctxID == "" {
				return nil, &browser.Failure{Code: browser.ProviderUnavailable}
			}
			bbContextID = ctxID
			defer func() {
				if bbContextID != "" {
					c.discardBrowserbaseContext(context.WithoutCancel(ctx), bbContextID)
				}
			}()
		}
	}

	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	row, err := lockCaptureConnection(ctx, tx, actor.OrganizationID, id)
	if err != nil {
		return nil, err
	}
	if row.Status == platformappconnection.StatusREVOKED {
		return nil, invalid("Revoked connections cannot be edited; create a new connection instead.")
	}
	if (sealedBootstrap != "" || sealedAccessHeaders != "") && input.KmsKeyID == nil {
		lockedKMS := ""
		if row.KmsKeyID != nil {
			lockedKMS = *row.KmsKeyID
		}
		if lockedKMS != candKMS {
			return nil, publishing.ErrConflict
		}
	}

	upd := row.Update()
	if nextName != nil {
		upd.SetName(*nextName)
	}
	hostsChanged := input.Hosts != nil && !slices.Equal(row.Hosts, nextHosts)
	if input.Hosts != nil {
		upd.SetHosts(nextHosts)
	}
	if hostsChanged {
		upd.SetGeneration(row.Generation + 1).ClearStateCiphertext().ClearStateExpiresAt()
		if row.Status == platformappconnection.StatusREADY {
			upd.SetStatus(platformappconnection.StatusNEEDS_AUTH)
		}
		if !input.ClearBootstrap && nextBootstrapURL == nil && row.BootstrapURL != nil {
			if _, err := validateBootstrapURLOnly(*row.BootstrapURL, nextHosts); err != nil {
				return nil, invalid("Existing bootstrap URL is no longer on the connection's approved hosts; clear or update it.")
			}
		}
	}
	if input.LoginHosts != nil {
		upd.SetLoginHosts(nextLoginHosts)
	}
	if input.ProtectedPath != nil {
		upd.SetProtectedPath(nextProtected)
	}
	if input.IdentitySelector != nil {
		upd.SetIdentitySelector(nextSelector)
	}
	if input.EnvironmentProfileID != nil {
		if trimmed := strings.TrimSpace(*input.EnvironmentProfileID); trimmed == "" {
			upd.ClearEnvironmentProfileID()
		} else {
			owned, err := tx.PlatformEnvironmentProfile.Query().Where(
				platformenvironmentprofile.ID(trimmed),
				platformenvironmentprofile.OrganizationID(actor.OrganizationID),
			).Exist(ctx)
			if err != nil {
				return nil, err
			}
			if !owned {
				return nil, publishing.ErrNotFound
			}
			upd.SetEnvironmentProfileID(trimmed)
		}
	}
	if nextRuntime != nil {
		upd.SetRuntimeProvider(*nextRuntime)
		if bbContextID != "" && (row.BrowserbaseContextID == nil || *row.BrowserbaseContextID == "") {
			upd.SetBrowserbaseContextID(bbContextID)
		}
	}
	if nextStrategy != nil {
		upd.SetAuthStrategy(*nextStrategy)
	}
	if input.KmsKeyID != nil {
		if candKMS == "" {
			upd.ClearKmsKeyID()
		} else {
			upd.SetKmsKeyID(candKMS)
		}
	}
	if input.ClearBootstrap {
		upd.ClearBootstrapURL().ClearBootstrapSecretCiphertext()
	} else {
		if nextBootstrapURL != nil {
			upd.SetBootstrapURL(*nextBootstrapURL)
		}
		if sealedBootstrap != "" {
			upd.SetBootstrapSecretCiphertext(sealedBootstrap)
		}
	}
	if clearAccessHeaders {
		upd.ClearAccessHeadersCiphertext()
	} else if sealedAccessHeaders != "" {
		upd.SetAccessHeadersCiphertext(sealedAccessHeaders)
	}
	saved, err := upd.Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.capture_connection_updated", "platform_app_connection", saved.ID, map[string]any{"hostsChanged": hostsChanged}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if saved.BrowserbaseContextID != nil && *saved.BrowserbaseContextID == bbContextID {
		bbContextID = ""
	}
	rec := captureConnectionRecord(saved)
	return &rec, nil
}

// CaptureSecretRecord is the safe metadata view of a vaulted staging credential.
// Secret values are strictly write-only and never returned.
type CaptureSecretRecord struct {
	ID           string         `json:"id"`
	ConnectionID string         `json:"connectionId"`
	Kind         string         `json:"kind"`
	Label        string         `json:"label"`
	KmsKeyID     *string        `json:"kmsKeyId,omitempty"`
	LoginRecipe  map[string]any `json:"loginRecipe,omitempty"`
	Revision     int            `json:"revision"`
	RotatedAt    *time.Time     `json:"rotatedAt,omitempty"`
	RevokedAt    *time.Time     `json:"revokedAt,omitempty"`
	CreatedAt    time.Time      `json:"createdAt"`
	UpdatedAt    time.Time      `json:"updatedAt"`
}

func captureSecretRecord(row *ent.PlatformCaptureSecret) CaptureSecretRecord {
	return CaptureSecretRecord{
		ID:           row.ID,
		ConnectionID: row.ConnectionID,
		Kind:         string(row.Kind),
		Label:        row.Label,
		KmsKeyID:     row.KmsKeyID,
		LoginRecipe:  row.LoginRecipe,
		Revision:     row.Revision,
		RotatedAt:    row.RotatedAt,
		RevokedAt:    row.RevokedAt,
		CreatedAt:    row.CreatedAt,
		UpdatedAt:    row.UpdatedAt,
	}
}

// UpsertCaptureSecretInput stores a write-only staging test credential encrypted
// under AWS KMS per-tenant envelope encryption.
type UpsertCaptureSecretInput struct {
	Kind        string                    `json:"kind"` // password_totp, clerk_token, supabase_admin
	Label       string                    `json:"label"`
	KmsKeyID    *string                   `json:"kmsKeyId,omitempty"`
	LoginRecipe *browser.VaultLoginRecipe `json:"loginRecipe,omitempty"`
	// Write-only secret material (only the fields matching Kind are stored):
	Username       string `json:"username,omitempty"`
	Password       string `json:"password,omitempty"`
	TOTPUri        string `json:"totpUri,omitempty"`
	ClerkSecretKey string `json:"clerkSecretKey,omitempty"`
	ClerkUserID    string `json:"clerkUserId,omitempty"`
	SupabaseURL    string `json:"supabaseUrl,omitempty"`
	SupabaseKey    string `json:"supabaseServiceRoleKey,omitempty"`
	SupabaseEmail  string `json:"supabaseEmail,omitempty"`
}

type vaultedSecretPayload struct {
	Username       string `json:"username,omitempty"`
	Password       string `json:"password,omitempty"`
	TOTPUri        string `json:"totpUri,omitempty"`
	ClerkSecretKey string `json:"clerkSecretKey,omitempty"`
	ClerkUserID    string `json:"clerkUserId,omitempty"`
	SupabaseURL    string `json:"supabaseUrl,omitempty"`
	SupabaseKey    string `json:"supabaseServiceRoleKey,omitempty"`
	SupabaseEmail  string `json:"supabaseEmail,omitempty"`
}

// UpsertCaptureSecret encrypts and stores (or rotates) a write-only staging credential.
func (c *Configuration) UpsertCaptureSecret(ctx context.Context, actor Actor, connectionID string, input UpsertCaptureSecretInput) (*CaptureSecretRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return nil, err
	}
	if c.captureKeys == nil {
		return nil, ErrAuthenticatedCaptureUnavailable
	}
	kind := strings.ToLower(strings.TrimSpace(input.Kind))
	label := strings.TrimSpace(input.Label)
	if label == "" || utf8.RuneCountInString(label) > 120 {
		return nil, invalid("Provide a label for the staging credential.")
	}
	var payload vaultedSecretPayload
	var recipeMap map[string]any
	switch kind {
	case "password_totp":
		if strings.TrimSpace(input.Username) == "" || input.Password == "" {
			return nil, invalid("Username and password are required for password_totp credentials.")
		}
		if strings.TrimSpace(input.TOTPUri) != "" {
			if _, err := totp.Parse(input.TOTPUri); err != nil {
				return nil, invalid("TOTP secret must be a valid otpauth:// URI or Base32 key.")
			}
		}
		if input.LoginRecipe == nil {
			return nil, invalid("Provide a login recipe with username, password, and submit CSS selectors.")
		}
		if err := input.LoginRecipe.Validate(); err != nil {
			return nil, invalid(err.Error())
		}
		b, _ := json.Marshal(input.LoginRecipe)
		_ = json.Unmarshal(b, &recipeMap)
		payload = vaultedSecretPayload{Username: strings.TrimSpace(input.Username), Password: input.Password, TOTPUri: strings.TrimSpace(input.TOTPUri)}
	case "clerk_token":
		if !strings.HasPrefix(strings.TrimSpace(input.ClerkSecretKey), "sk_") || strings.TrimSpace(input.ClerkUserID) == "" {
			return nil, invalid("Clerk sign-in token exchange requires a Clerk secret key (sk_...) and test userId.")
		}
		payload = vaultedSecretPayload{ClerkSecretKey: strings.TrimSpace(input.ClerkSecretKey), ClerkUserID: strings.TrimSpace(input.ClerkUserID)}
	case "supabase_admin":
		cleanURL := strings.TrimRight(strings.TrimSpace(input.SupabaseURL), "/")
		u, err := url.Parse(cleanURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" ||
			!capture.PublicPageURL(cleanURL) ||
			strings.TrimSpace(input.SupabaseKey) == "" || !strings.Contains(input.SupabaseEmail, "@") {
			return nil, invalid("Supabase admin auth requires a public https project URL, service_role key, and test account email.")
		}
		payload = vaultedSecretPayload{
			SupabaseURL:   cleanURL,
			SupabaseKey:   strings.TrimSpace(input.SupabaseKey),
			SupabaseEmail: strings.TrimSpace(input.SupabaseEmail),
		}
	default:
		return nil, invalid("Secret kind must be password_totp, clerk_token, or supabase_admin.")
	}

	explicitKMS := ""
	if input.KmsKeyID != nil && strings.TrimSpace(*input.KmsKeyID) != "" {
		explicitKMS = strings.TrimSpace(*input.KmsKeyID)
		if !kmsKeyPattern.MatchString(explicitKMS) {
			return nil, invalid("KMS key ID must be a valid AWS KMS ARN, alias, or UUID.")
		}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	defer clear(raw)

	// Seal via KMS outside the DB transaction; retry once if a concurrent rotation
	// changed the revision or KMS key between our snapshot read and connection lock.
	for attempt := 0; attempt < 2; attempt++ {
		snapConn, err := c.client.PlatformAppConnection.Query().Where(
			platformappconnection.ID(connectionID),
			platformappconnection.OrganizationID(actor.OrganizationID),
		).Only(ctx)
		if ent.IsNotFound(err) {
			return nil, publishing.ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if snapConn.Status == platformappconnection.StatusREVOKED {
			return nil, publishing.ErrInvalidState
		}
		kmsKey := explicitKMS
		if kmsKey == "" && snapConn.KmsKeyID != nil {
			kmsKey = *snapConn.KmsKeyID
		}
		snapSecret, err := c.client.PlatformCaptureSecret.Query().Where(
			platformcapturesecret.OrganizationID(actor.OrganizationID),
			platformcapturesecret.ConnectionID(snapConn.ID),
			platformcapturesecret.KindEQ(platformcapturesecret.Kind(kind)),
		).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		candRev := 1
		if snapSecret != nil {
			candRev = snapSecret.Revision + 1
		}
		sealed, err := c.captureKeys.SealPurpose(ctx, raw, sessionstate.Binding{
			Organization: actor.OrganizationID,
			Connection:   snapConn.ID,
			Environment:  kind,
			Generation:   candRev,
		}, sessionstate.PurposeVaultSecret, kmsKey)
		if err != nil {
			return nil, mapSealError(err)
		}

		tx, err := c.client.Tx(ctx)
		if err != nil {
			return nil, err
		}
		conn, err := lockCaptureConnection(ctx, tx, actor.OrganizationID, connectionID)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if conn.Status == platformappconnection.StatusREVOKED {
			_ = tx.Rollback()
			return nil, publishing.ErrInvalidState
		}
		lockedKMS := explicitKMS
		if lockedKMS == "" && conn.KmsKeyID != nil {
			lockedKMS = *conn.KmsKeyID
		}
		existing, err := tx.PlatformCaptureSecret.Query().Where(
			platformcapturesecret.OrganizationID(actor.OrganizationID),
			platformcapturesecret.ConnectionID(conn.ID),
			platformcapturesecret.KindEQ(platformcapturesecret.Kind(kind)),
		).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			_ = tx.Rollback()
			return nil, err
		}
		actualRev := 1
		if existing != nil {
			actualRev = existing.Revision + 1
		}
		if actualRev != candRev || lockedKMS != kmsKey {
			_ = tx.Rollback()
			continue
		}

		now := time.Now().UTC()
		var saved *ent.PlatformCaptureSecret
		if existing != nil {
			upd := tx.PlatformCaptureSecret.UpdateOneID(existing.ID).
				SetLabel(label).
				SetCiphertext(sealed).
				SetRevision(actualRev).
				SetRotatedAt(now).
				ClearRevokedAt()
			if lockedKMS != "" {
				upd.SetKmsKeyID(lockedKMS)
			} else {
				upd.ClearKmsKeyID()
			}
			if recipeMap != nil {
				upd.SetLoginRecipe(recipeMap)
			}
			saved, err = upd.Save(ctx)
		} else {
			create := tx.PlatformCaptureSecret.Create().
				SetID(cuid.New()).
				SetOrganizationID(actor.OrganizationID).
				SetConnectionID(conn.ID).
				SetKind(platformcapturesecret.Kind(kind)).
				SetLabel(label).
				SetCiphertext(sealed).
				SetRevision(1).
				SetCreatedByUserID(actor.UserID)
			if lockedKMS != "" {
				create.SetKmsKeyID(lockedKMS)
			}
			if recipeMap != nil {
				create.SetLoginRecipe(recipeMap)
			}
			saved, err = create.Save(ctx)
		}
		if ent.IsConstraintError(err) {
			_ = tx.Rollback()
			return nil, publishing.ErrConflict
		}
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := tx.PlatformAppConnection.UpdateOneID(conn.ID).
			SetAuthStrategy(kind).
			Exec(ctx); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := appendConfigurationAudit(ctx, tx, actor, "product.capture_secret_upserted", "platform_capture_secret", saved.ID, map[string]any{"connectionId": conn.ID, "kind": kind, "revision": saved.Revision}); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		rec := captureSecretRecord(saved)
		return &rec, nil
	}
	return nil, publishing.ErrConflict
}

// ListCaptureSecrets lists safe credential metadata for one connection (never ciphertexts or values).
func (c *Configuration) ListCaptureSecrets(ctx context.Context, actor Actor, connectionID string) ([]CaptureSecretRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	owned, err := c.client.PlatformAppConnection.Query().Where(
		platformappconnection.ID(connectionID),
		platformappconnection.OrganizationID(actor.OrganizationID),
	).Exist(ctx)
	if err != nil {
		return nil, err
	}
	if !owned {
		return nil, publishing.ErrNotFound
	}
	rows, err := c.client.PlatformCaptureSecret.Query().Where(
		platformcapturesecret.OrganizationID(actor.OrganizationID),
		platformcapturesecret.ConnectionID(connectionID),
	).Order(ent.Asc(platformcapturesecret.FieldKind)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CaptureSecretRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, captureSecretRecord(row))
	}
	return out, nil
}

// RevokeCaptureSecret immediately revokes and wipes a stored vault credential.
func (c *Configuration) RevokeCaptureSecret(ctx context.Context, actor Actor, connectionID, secretID string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := tx.PlatformCaptureSecret.Query().Where(
		platformcapturesecret.ID(secretID),
		platformcapturesecret.OrganizationID(actor.OrganizationID),
		platformcapturesecret.ConnectionID(connectionID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return publishing.ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := tx.PlatformCaptureSecret.DeleteOneID(row.ID).Exec(ctx); err != nil {
		return err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.capture_secret_revoked", "platform_capture_secret", row.ID, map[string]any{"connectionId": connectionID, "kind": string(row.Kind)}); err != nil {
		return err
	}
	return tx.Commit()
}

// DiscoverConnectionLoginRecipe inspects the connection's login screen in an
// unauthenticated remote browser and suggests CSS selectors for VaultLoginRecipe.
func (c *Configuration) DiscoverConnectionLoginRecipe(ctx context.Context, actor Actor, connectionID string) (*browser.VaultLoginRecipe, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return nil, err
	}
	if !c.CaptureAvailable() {
		return nil, ErrAuthenticatedCaptureUnavailable
	}
	rr, ok := c.captureRunner.(runtimeCaptureRunner)
	if !ok {
		return nil, ErrAuthenticatedCaptureUnavailable
	}
	row, err := c.client.PlatformAppConnection.Query().Where(
		platformappconnection.ID(connectionID),
		platformappconnection.OrganizationID(actor.OrganizationID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	runtime, target, err := c.resolveCaptureRuntimeAndTarget(ctx, row, "")
	if err != nil {
		return nil, captureProviderError(err)
	}
	hosts := append(slices.Clone(target.Hosts), row.LoginHosts...)
	sessionID, err := rr.AllocateForRuntime(ctx, runtime, browser.AllocateOptions{Hosts: hosts, KeepAlive: 90 * time.Second})
	if err != nil {
		return nil, captureProviderError(err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = rr.CloseForRuntime(closeCtx, runtime, sessionID)
	}()
	return rr.DiscoverLoginRecipe(ctx, runtime, sessionID, target, row.LoginHosts)
}

// resolveConnectionRuntime returns the browser runtime ("browserbase", "cloudflare", or "private_runner").
func (c *Configuration) resolveConnectionRuntime(ctx context.Context, row *ent.PlatformAppConnection) string {
	if row == nil {
		return browser.RuntimeCloudflare
	}
	if row.RuntimeProvider != "" && row.RuntimeProvider != browser.RuntimeCloudflare {
		return row.RuntimeProvider
	}
	if row.EnvironmentProfileID != nil && *row.EnvironmentProfileID != "" {
		if prof, err := c.client.PlatformEnvironmentProfile.Query().Where(
			platformenvironmentprofile.ID(*row.EnvironmentProfileID),
			platformenvironmentprofile.OrganizationID(row.OrganizationID),
		).Only(ctx); err == nil && prof.RuntimeProvider != "" {
			return string(prof.RuntimeProvider)
		}
	}
	if row.RuntimeProvider != "" {
		return row.RuntimeProvider
	}
	return browser.RuntimeCloudflare
}

// resolveCaptureRuntimeAndTarget fetches the connection's optional EnvironmentProfile
// once, resolves the effective runtime provider, extends approved hosts for verified
// ephemeral previews (even when no access headers are configured), and decrypts
// origin-scoped AccessHeaders while propagating KMS/decryption failures cleanly.
func (c *Configuration) resolveCaptureRuntimeAndTarget(ctx context.Context, row *ent.PlatformAppConnection, previewOrigin string) (string, browser.Target, error) {
	if row == nil {
		return browser.RuntimeCloudflare, browser.Target{}, nil
	}
	runtime := row.RuntimeProvider
	if runtime == "" {
		runtime = browser.RuntimeCloudflare
	}
	t := captureTarget(row)
	t.Hosts = slices.Clone(row.Hosts)
	t.PreviewOrigin = strings.TrimSpace(previewOrigin)

	var prof *ent.PlatformEnvironmentProfile
	if row.EnvironmentProfileID != nil && *row.EnvironmentProfileID != "" {
		var err error
		prof, err = c.client.PlatformEnvironmentProfile.Query().Where(
			platformenvironmentprofile.ID(*row.EnvironmentProfileID),
			platformenvironmentprofile.OrganizationID(row.OrganizationID),
		).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return "", browser.Target{}, err
		}
	}
	if prof != nil {
		if runtime == browser.RuntimeCloudflare && prof.RuntimeProvider != "" {
			runtime = string(prof.RuntimeProvider)
		}
		if t.PreviewOrigin != "" {
			allowPreview := false
			if prof.AllowEphemeralPreviews && len(prof.PreviewHostPatterns) > 0 {
				if parsed, pErr := url.Parse(t.PreviewOrigin); pErr == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && browser.HostApproved(parsed.Hostname(), prof.PreviewHostPatterns) {
					allowPreview = true
				}
			}
			if !allowPreview {
				t.PreviewOrigin = ""
			} else {
				for _, pat := range prof.PreviewHostPatterns {
					if len(t.Hosts) >= browser.MaxHosts {
						break
					}
					if browser.ValidHost(pat) && !slices.Contains(t.Hosts, pat) {
						t.Hosts = append(t.Hosts, pat)
					}
				}
			}
		}
	} else if t.PreviewOrigin != "" {
		t.PreviewOrigin = ""
	}

	headers := []browser.AccessHeader{}
	if prof != nil && prof.AccessHeadersCiphertext != nil && *prof.AccessHeadersCiphertext != "" {
		if c.captureKeys == nil {
			return runtime, browser.Target{}, ErrAuthenticatedCaptureUnavailable
		}
		raw, _, err := c.captureKeys.OpenPurpose(ctx, *prof.AccessHeadersCiphertext, sessionstate.Binding{
			Organization: row.OrganizationID,
			Connection:   prof.ID,
			Environment:  prof.Slug,
			Generation:   1,
		}, sessionstate.PurposeAccessHeaders)
		if err != nil {
			return runtime, browser.Target{}, err
		}
		var profHeaders []browser.AccessHeader
		unmarshalErr := json.Unmarshal(raw, &profHeaders)
		clear(raw)
		if unmarshalErr != nil {
			return runtime, browser.Target{}, unmarshalErr
		}
		headers = append(headers, profHeaders...)
	}
	if row.AccessHeadersCiphertext != nil && *row.AccessHeadersCiphertext != "" {
		if c.captureKeys == nil {
			return runtime, browser.Target{}, ErrAuthenticatedCaptureUnavailable
		}
		raw, _, err := c.captureKeys.OpenPurpose(ctx, *row.AccessHeadersCiphertext, sessionstate.Binding{
			Organization: row.OrganizationID,
			Connection:   row.ID,
			Environment:  row.Environment,
			Generation:   0,
		}, sessionstate.PurposeAccessHeaders)
		if err != nil {
			return runtime, browser.Target{}, err
		}
		var connHeaders []browser.AccessHeader
		unmarshalErr := json.Unmarshal(raw, &connHeaders)
		clear(raw)
		if unmarshalErr != nil {
			return runtime, browser.Target{}, unmarshalErr
		}
		headers = append(headers, connHeaders...)
	}
	if len(headers) > 0 {
		t.AccessHeaders = headers
	}
	return runtime, t, nil
}

// admitVaultRecovery queues a cooldown-protected outbox event for unattended
// Tier-1 (Clerk/Supabase) or Tier-2 (Zero-LLM Password+TOTP) recovery.
func admitVaultRecovery(ctx context.Context, tx *ent.Tx, connection *ent.PlatformAppConnection, now time.Time) (bool, error) {
	if connection == nil || connection.Status == platformappconnection.StatusREVOKED {
		return false, nil
	}
	hasSecret, err := tx.PlatformCaptureSecret.Query().Where(
		platformcapturesecret.OrganizationID(connection.OrganizationID),
		platformcapturesecret.ConnectionID(connection.ID),
		platformcapturesecret.KindIn(
			platformcapturesecret.KindPasswordTotp,
			platformcapturesecret.KindClerkToken,
			platformcapturesecret.KindSupabaseAdmin,
		),
		platformcapturesecret.RevokedAtIsNil(),
	).Exist(ctx)
	if err != nil || !hasSecret {
		return false, err
	}
	bucket := now.UTC().Truncate(captureVaultCooldown).Format("20060102T1504")
	key := fmt.Sprintf("gen:%d:%s", connection.Generation, bucket)
	if _, err := captureOutboxIfAbsent(ctx, tx, connection.OrganizationID, EventCaptureVaultDispatch, "platform_app_connection", connection.ID, key); err != nil {
		return false, err
	}
	return true, nil
}

func (c *Configuration) dispatchCaptureVaultRecovery(ctx context.Context, org, connectionID string) error {
	d, ok := c.captureDispatcher.(captureVaultDispatcher)
	if !ok || d == nil {
		return ErrAuthenticatedCaptureUnavailable
	}
	return d.StartCaptureVaultRecovery(ctx, org, connectionID)
}

// RunCaptureVaultRecovery executes Tier-1 native auth token exchange (Clerk /
// Supabase Admin) or Tier-2 deterministic Zero-LLM CDP Password+TOTP login for
// an expired connection, verifies & seals the refreshed session state, and
// resumes paused NEEDS_AUTH capture jobs and blocked automation runs automatically.
func (c *Configuration) RunCaptureVaultRecovery(ctx context.Context, org, connectionID string) error {
	ctx = ensureOrgViewer(ctx, org)
	if !c.CaptureAvailable() {
		return ErrAuthenticatedCaptureUnavailable
	}
	row, err := c.client.PlatformAppConnection.Query().Where(
		platformappconnection.ID(connectionID),
		platformappconnection.OrganizationID(org),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if row.Status == platformappconnection.StatusREVOKED {
		return nil
	}
	secrets, err := c.client.PlatformCaptureSecret.Query().Where(
		platformcapturesecret.OrganizationID(org),
		platformcapturesecret.ConnectionID(row.ID),
		platformcapturesecret.KindIn(
			platformcapturesecret.KindClerkToken,
			platformcapturesecret.KindSupabaseAdmin,
			platformcapturesecret.KindPasswordTotp,
		),
		platformcapturesecret.RevokedAtIsNil(),
	).Order(ent.Desc(platformcapturesecret.FieldUpdatedAt)).All(ctx)
	if err != nil {
		return err
	}
	if len(secrets) == 0 {
		return nil
	}
	secret := secrets[0]
	for _, candidate := range secrets {
		if strings.EqualFold(string(candidate.Kind), row.AuthStrategy) {
			secret = candidate
			break
		}
	}
	plain, _, err := c.captureKeys.OpenPurpose(ctx, secret.Ciphertext, sessionstate.Binding{
		Organization: org,
		Connection:   row.ID,
		Environment:  string(secret.Kind),
		Generation:   secret.Revision,
	}, sessionstate.PurposeVaultSecret)
	if err != nil {
		return mapSealError(err)
	}
	defer clear(plain)

	var creds vaultedSecretPayload
	if err := json.Unmarshal(plain, &creds); err != nil {
		return err
	}

	rr, ok := c.captureRunner.(runtimeCaptureRunner)
	if !ok {
		return ErrAuthenticatedCaptureUnavailable
	}
	runtime, target, err := c.resolveCaptureRuntimeAndTarget(ctx, row, "")
	if err != nil {
		return captureProviderError(err)
	}
	loginHosts := slices.Clone(row.LoginHosts)
	if secret.Kind == platformcapturesecret.KindSupabaseAdmin {
		if parsed, pErr := url.Parse(strings.TrimSpace(creds.SupabaseURL)); pErr == nil && parsed.Hostname() != "" {
			if h := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), ".")); !slices.Contains(loginHosts, h) {
				loginHosts = append(loginHosts, h)
			}
		}
	}
	// Perform IdP token exchanges and validate the login recipe BEFORE acquiring
	// an exclusive write lease or allocating a billed browser session.
	var loginRecipe browser.VaultLoginRecipe
	var ticketURL string
	switch secret.Kind {
	case platformcapturesecret.KindPasswordTotp:
		b, _ := json.Marshal(secret.LoginRecipe)
		if err := json.Unmarshal(b, &loginRecipe); err != nil {
			return err
		}
		if err := loginRecipe.Validate(); err != nil {
			return &browser.Failure{Code: browser.NeedsAuth}
		}
	case platformcapturesecret.KindClerkToken:
		var tErr error
		ticketURL, tErr = exchangeClerkSignInToken(ctx, creds.ClerkSecretKey, creds.ClerkUserID, target.Origin)
		if tErr != nil {
			return tErr
		}
	case platformcapturesecret.KindSupabaseAdmin:
		var tErr error
		ticketURL, tErr = exchangeSupabaseAdminLink(ctx, creds.SupabaseURL, creds.SupabaseKey, creds.SupabaseEmail, target.Origin+target.ProtectedPath)
		if tErr != nil {
			return tErr
		}
	default:
		return nil
	}

	hosts := append(slices.Clone(target.Hosts), loginHosts...)
	persistContext := row.BrowserbaseContextID != nil && *row.BrowserbaseContextID != ""
	var writeLeaseID string
	if persistContext {
		now := time.Now().UTC()
		leaseTx, lErr := c.client.Tx(ctx)
		if lErr != nil {
			return lErr
		}
		locked, lErr := lockCaptureConnection(ctx, leaseTx, org, row.ID)
		if errors.Is(lErr, publishing.ErrNotFound) {
			_ = leaseTx.Rollback()
			return nil
		}
		if lErr != nil {
			_ = leaseTx.Rollback()
			return lErr
		}
		if locked.Status == platformappconnection.StatusREVOKED || locked.Generation != row.Generation {
			_ = leaseTx.Rollback()
			return nil
		}
		if locked.LeaseJobID != nil && locked.LeaseExpiresAt != nil && locked.LeaseExpiresAt.After(now) {
			_ = leaseTx.Rollback()
			return &browser.Failure{Code: browser.ProviderUnavailable}
		}
		writeLeaseID = "write:vault:" + cuid.New()
		if err := locked.Update().SetLeaseJobID(writeLeaseID).SetLeaseExpiresAt(now.Add(captureLease)).Exec(ctx); err != nil {
			_ = leaseTx.Rollback()
			return err
		}
		if err := leaseTx.Commit(); err != nil {
			return err
		}
		defer func() {
			relCtx, cancel := context.WithTimeout(withSystemViewer(context.Background(), "product:capture-lease-release"), 5*time.Second)
			defer cancel()
			_ = c.client.PlatformAppConnection.Update().Where(
				platformappconnection.ID(row.ID),
				platformappconnection.OrganizationID(org),
				platformappconnection.LeaseJobID(writeLeaseID),
			).ClearLeaseJobID().ClearLeaseExpiresAt().Exec(relCtx)
		}()
	}
	if c.browserSemaphore != nil {
		release, acquired, semErr := c.browserSemaphore.Acquire(ctx, captureLease)
		if semErr == nil && !acquired {
			return &browser.Failure{Code: browser.ProviderUnavailable}
		}
		if semErr == nil && release != nil {
			defer release()
		}
	}
	allocOpts := browser.AllocateOptions{
		Hosts:          hosts,
		KeepAlive:      captureRunKeepAlive,
		PersistContext: persistContext,
	}
	if row.BrowserbaseContextID != nil {
		allocOpts.ContextID = *row.BrowserbaseContextID
	}
	sessionID, err := rr.AllocateForRuntime(ctx, runtime, allocOpts)
	if err != nil {
		return captureProviderError(err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = rr.CloseForRuntime(closeCtx, runtime, sessionID)
	}()

	var exported *browser.State
	var routes []browser.DiscoveredRoute
	switch secret.Kind {
	case platformcapturesecret.KindPasswordTotp:
		res, err := rr.RunVaultLogin(ctx, runtime, sessionID, target, loginHosts, loginRecipe, browser.VaultCredentials{
			Username: browser.SecretString(creds.Username),
			Password: browser.SecretString(creds.Password),
			TOTPUri:  browser.SecretString(creds.TOTPUri),
		})
		if err != nil {
			return err
		}
		exported, routes = res.State, res.Routes
	case platformcapturesecret.KindClerkToken, platformcapturesecret.KindSupabaseAdmin:
		res, err := rr.RunTicketLogin(ctx, runtime, sessionID, target, loginHosts, ticketURL)
		if err != nil {
			return err
		}
		exported, routes = res.State, res.Routes
	}

	actor := Actor{OrganizationID: org, Kind: "service", Display: "capture-vault", RequestID: row.ID}
	expectedGen := row.Generation
	_, oldSession, err := c.commitVerifiedConnectionState(ctx, actor, org, row.ID, exported, commitConnectionOptions{
		auditAction:        "product.capture_vault_recovery_succeeded",
		discovered:         routes,
		expectedGeneration: &expectedGen,
		unattendedAutoAuth: true,
	})
	if err != nil {
		return err
	}
	if oldSession != nil {
		_ = c.closeForRuntime(context.WithoutCancel(ctx), runtime, *oldSession)
	}
	return nil
}

// exchangeClerkSignInToken mints a single-use 5-minute Clerk sign-in ticket URL
// via Clerk Backend API v1 for zero-UI staging authentication.
func exchangeClerkSignInToken(ctx context.Context, secretKey, userID, appOrigin string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"user_id":            userID,
		"expires_in_seconds": 300,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.clerk.com/v1/sign_in_tokens", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+secretKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := bootstrapHTTPClient.Do(req)
	if err != nil {
		return "", &browser.Failure{Code: browser.ProviderUnavailable}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return "", &browser.Failure{Code: browser.ProviderUnavailable}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &browser.Failure{Code: browser.NeedsAuth}
	}
	var out struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", &browser.Failure{Code: browser.NeedsAuth}
	}
	if strings.TrimSpace(out.URL) != "" {
		return strings.TrimSpace(out.URL), nil
	}
	if strings.TrimSpace(out.Token) != "" {
		return strings.TrimRight(appOrigin, "/") + "/?__clerk_ticket=" + url.QueryEscape(out.Token), nil
	}
	return "", &browser.Failure{Code: browser.NeedsAuth}
}

// exchangeSupabaseAdminLink mints a single-use magic-link action_link via
// Supabase Auth Admin API for deterministic staging authentication.
func exchangeSupabaseAdminLink(ctx context.Context, supabaseURL, serviceKey, email, redirectTo string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"type":  "magiclink",
		"email": email,
		"options": map[string]any{
			"redirect_to": redirectTo,
		},
	})
	endpoint := strings.TrimRight(supabaseURL, "/") + "/auth/v1/admin/generate_link"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("apikey", serviceKey)
	req.Header.Set("Authorization", "Bearer "+serviceKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := bootstrapHTTPClient.Do(req)
	if err != nil {
		return "", &browser.Failure{Code: browser.ProviderUnavailable}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return "", &browser.Failure{Code: browser.ProviderUnavailable}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &browser.Failure{Code: browser.NeedsAuth}
	}
	var out struct {
		ActionLink string `json:"action_link"`
		Properties struct {
			ActionLink string `json:"action_link"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", &browser.Failure{Code: browser.NeedsAuth}
	}
	link := strings.TrimSpace(out.ActionLink)
	if link == "" {
		link = strings.TrimSpace(out.Properties.ActionLink)
	}
	if link == "" {
		return "", &browser.Failure{Code: browser.NeedsAuth}
	}
	return link, nil
}

// --- Action Cache Helpers ---

func actionCacheObjectiveHash(objective string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(strings.ToLower(objective))))
	return hex.EncodeToString(sum[:16])
}

func (c *Configuration) loadCachedSteps(ctx context.Context, org, recipeID, recipeHash, objective string) ([]browser.CompiledStep, error) {
	if recipeHash == "" || strings.TrimSpace(objective) == "" {
		return nil, nil
	}
	row, err := c.client.CaptureActionCache.Query().Where(
		captureactioncache.OrganizationID(org),
		captureactioncache.RecipeID(recipeID),
		captureactioncache.RecipeHash(recipeHash),
		captureactioncache.ObjectiveHash(actionCacheObjectiveHash(objective)),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(row.CompiledSteps)
	if err != nil {
		return nil, err
	}
	var steps []browser.CompiledStep
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, err
	}
	return steps, nil
}

func saveCachedSteps(ctx context.Context, tx *ent.Tx, org, recipeID, recipeHash, objective string, steps []browser.CompiledStep, cacheHit bool) error {
	objHash := actionCacheObjectiveHash(objective)
	raw, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	var asMaps []map[string]any
	if err := json.Unmarshal(raw, &asMaps); err != nil {
		return err
	}
	now := time.Now().UTC()
	existing, err := tx.CaptureActionCache.Query().Where(
		captureactioncache.OrganizationID(org),
		captureactioncache.RecipeID(recipeID),
		captureactioncache.RecipeHash(recipeHash),
		captureactioncache.ObjectiveHash(objHash),
	).Only(ctx)
	if err == nil {
		upd := tx.CaptureActionCache.UpdateOneID(existing.ID).
			SetCompiledSteps(asMaps).
			SetLastVerifiedAt(now)
		if cacheHit {
			upd.AddHitCount(1)
		} else {
			upd.AddHealCount(1)
		}
		return upd.Exec(ctx)
	}
	if !ent.IsNotFound(err) {
		return err
	}
	return tx.CaptureActionCache.Create().
		SetID(cuid.New()).
		SetOrganizationID(org).
		SetRecipeID(recipeID).
		SetRecipeHash(recipeHash).
		SetObjectiveHash(objHash).
		SetCompiledSteps(asMaps).
		SetHitCount(0).
		SetHealCount(0).
		SetLastVerifiedAt(now).
		Exec(ctx)
}

// --- Quality Report API ---

// CaptureQualityReportRecord is the safe diagnostic summary for one capture attempt.
type CaptureQualityReportRecord struct {
	ID                       string         `json:"id"`
	CaptureAttemptID         string         `json:"captureAttemptId"`
	PixelBlankPass           bool           `json:"pixelBlankPass"`
	BrokenImagesPass         bool           `json:"brokenImagesPass"`
	HTTPErrorCount           int            `json:"httpErrorCount"`
	PhashHex                 string         `json:"phashHex"`
	BaselineDiffRatio        *float64       `json:"baselineDiffRatio,omitempty"`
	BaselineSurfaceCaptureID *string        `json:"baselineSurfaceCaptureId,omitempty"`
	VLMRubric                map[string]any `json:"vlmRubric,omitempty"`
	PIIFindings              []string       `json:"piiFindings"`
	Passed                   bool           `json:"passed"`
	FailureReasons           []string       `json:"failureReasons"`
	CreatedAt                time.Time      `json:"createdAt"`
}

func captureQualityReportRecord(row *ent.CaptureQualityReport) CaptureQualityReportRecord {
	pii := row.PiiFindings
	if pii == nil {
		pii = []string{}
	}
	reasons := row.FailureReasons
	if reasons == nil {
		reasons = []string{}
	}
	return CaptureQualityReportRecord{
		ID:                       row.ID,
		CaptureAttemptID:         row.CaptureAttemptID,
		PixelBlankPass:           row.PixelBlankPass,
		BrokenImagesPass:         row.BrokenImagesPass,
		HTTPErrorCount:           row.HTTPErrorCount,
		PhashHex:                 row.PhashHex,
		BaselineDiffRatio:        row.BaselineDiffRatio,
		BaselineSurfaceCaptureID: row.BaselineSurfaceCaptureID,
		VLMRubric:                row.VlmRubric,
		PIIFindings:              pii,
		Passed:                   row.Passed,
		FailureReasons:           reasons,
		CreatedAt:                row.CreatedAt,
	}
}

// GetCaptureQualityReport returns the quality report for a single capture attempt.
func (c *Configuration) GetCaptureQualityReport(ctx context.Context, actor Actor, attemptID string) (*CaptureQualityReportRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	row, err := c.client.CaptureQualityReport.Query().Where(
		capturequalityreport.OrganizationID(actor.OrganizationID),
		capturequalityreport.CaptureAttemptID(attemptID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rec := captureQualityReportRecord(row)
	return &rec, nil
}

// ListCaptureQualityReportsForJob returns quality reports for all attempts of a job.
func (c *Configuration) ListCaptureQualityReportsForJob(ctx context.Context, actor Actor, jobID string) ([]CaptureQualityReportRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	attemptIDs, err := c.client.CaptureAttempt.Query().Where(
		captureattempt.OrganizationID(actor.OrganizationID),
		captureattempt.CaptureJobID(jobID),
	).IDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(attemptIDs) == 0 {
		return []CaptureQualityReportRecord{}, nil
	}
	rows, err := c.client.CaptureQualityReport.Query().Where(
		capturequalityreport.OrganizationID(actor.OrganizationID),
		capturequalityreport.CaptureAttemptIDIn(attemptIDs...),
	).Order(ent.Desc(capturequalityreport.FieldCreatedAt)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CaptureQualityReportRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, captureQualityReportRecord(r))
	}
	return out, nil
}

// --- Private VPC Runner Nodes ---

// PrivateRunnerRecord is the safe API view of a customer-hosted shots-runner node.
type PrivateRunnerRecord struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	TaskQueue       string     `json:"taskQueue"`
	AllowedHosts    []string   `json:"allowedHosts"`
	AllowedCIDRs    []string   `json:"allowedCidrs"`
	Status          string     `json:"status"`
	Version         *string    `json:"version,omitempty"`
	LastHeartbeatAt *time.Time `json:"lastHeartbeatAt,omitempty"`
	RevokedAt       *time.Time `json:"revokedAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
}

// RegisterPrivateRunnerResult returns the runner record plus the one-time bearer token.
type RegisterPrivateRunnerResult struct {
	Runner PrivateRunnerRecord `json:"runner"`
	Token  string              `json:"token"`
}

// RegisterPrivateRunnerInput creates an outbound-only VPC runner identity.
type RegisterPrivateRunnerInput struct {
	Name         string   `json:"name"`
	AllowedHosts []string `json:"allowedHosts"`
	AllowedCIDRs []string `json:"allowedCidrs,omitempty"`
}

func privateRunnerRecord(row *ent.PrivateRunnerNode) PrivateRunnerRecord {
	hosts := row.AllowedHosts
	if hosts == nil {
		hosts = []string{}
	}
	cidrs := row.AllowedCidrs
	if cidrs == nil {
		cidrs = []string{}
	}
	return PrivateRunnerRecord{
		ID:              row.ID,
		Name:            row.Name,
		TaskQueue:       row.TaskQueue,
		AllowedHosts:    hosts,
		AllowedCIDRs:    cidrs,
		Status:          string(row.Status),
		Version:         row.Version,
		LastHeartbeatAt: row.LastHeartbeatAt,
		RevokedAt:       row.RevokedAt,
		CreatedAt:       row.CreatedAt,
	}
}

func hashRunnerToken(plain string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(plain))
	return "rt1." + hex.EncodeToString(salt) + "." + hex.EncodeToString(h.Sum(nil)), nil
}

func verifyRunnerToken(stored, candidate string) bool {
	rest, ok := strings.CutPrefix(stored, "rt1.")
	if !ok {
		return false
	}
	saltHex, hashHex, ok := strings.Cut(rest, ".")
	if !ok {
		return false
	}
	salt, err1 := hex.DecodeString(saltHex)
	want, err2 := hex.DecodeString(hashHex)
	if err1 != nil || err2 != nil || len(salt) != 16 || len(want) != sha256.Size {
		return false
	}
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(candidate))
	return subtle.ConstantTimeCompare(h.Sum(nil), want) == 1
}

// RegisterPrivateRunner registers a new outbound-only VPC shots-runner node.
func (c *Configuration) RegisterPrivateRunner(ctx context.Context, actor Actor, input RegisterPrivateRunnerInput) (*RegisterPrivateRunnerResult, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return nil, invalid("Name the private runner node.")
	}
	if len(input.AllowedHosts) == 0 || len(input.AllowedHosts) > 20 {
		return nil, invalid("Allow 1–20 internal or staging host names.")
	}
	hosts := make([]string, 0, len(input.AllowedHosts))
	for _, raw := range input.AllowedHosts {
		h := strings.ToLower(strings.TrimSpace(raw))
		if !validPrivateHostPattern(h) {
			return nil, invalid("Allowed hosts must be exact hostnames or *.domain.tld wildcards.")
		}
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	if len(input.AllowedCIDRs) > 20 {
		return nil, invalid("Configure at most 20 allowed CIDR blocks.")
	}
	cidrs := make([]string, 0, len(input.AllowedCIDRs))
	for _, raw := range input.AllowedCIDRs {
		p, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return nil, invalid("Allowed CIDRs must be valid CIDR blocks such as 10.0.0.0/8.")
		}
		// Never permit link-local or cloud instance metadata CIDRs inside a private runner allowlist.
		blocked := false
		for _, deny := range blockedCIDRs {
			if p.Overlaps(deny) {
				blocked = true
				break
			}
		}
		if !blocked && p.Addr().Is4In6() {
			unmapped := netip.PrefixFrom(p.Addr().Unmap(), max(0, p.Bits()-96))
			if unmapped.Overlaps(blockedCIDRs[0]) {
				blocked = true
			}
		}
		if blocked {
			return nil, invalid("Cloud metadata and link-local IP ranges (169.254.0.0/16, fd00:ec2::/32) are unconditionally blocked.")
		}
		cidrs = append(cidrs, p.String())
	}
	tokenRaw := make([]byte, 32)
	if _, err := rand.Read(tokenRaw); err != nil {
		return nil, err
	}
	plainToken := "shr_" + hex.EncodeToString(tokenRaw)
	tokenHash, err := hashRunnerToken(plainToken)
	if err != nil {
		return nil, err
	}

	id := cuid.New()
	queue := fmt.Sprintf("platform-capture-private:%s:%s", actor.OrganizationID, id)
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	row, err := tx.PrivateRunnerNode.Create().
		SetID(id).
		SetOrganizationID(actor.OrganizationID).
		SetName(name).
		SetTokenHash(tokenHash).
		SetTaskQueue(queue).
		SetAllowedHosts(hosts).
		SetAllowedCidrs(cidrs).
		SetStatus(privaterunnernode.StatusOFFLINE).
		SetCreatedByUserID(actor.UserID).
		Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, publishing.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.private_runner_registered", "private_runner_node", row.ID, map[string]any{"taskQueue": queue}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &RegisterPrivateRunnerResult{
		Runner: privateRunnerRecord(row),
		Token:  plainToken,
	}, nil
}

// ListPrivateRunners lists all registered VPC runners in the workspace.
func (c *Configuration) ListPrivateRunners(ctx context.Context, actor Actor) ([]PrivateRunnerRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	rows, err := c.client.PrivateRunnerNode.Query().
		Where(privaterunnernode.OrganizationID(actor.OrganizationID)).
		Order(ent.Asc(privaterunnernode.FieldName)).
		Limit(200).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PrivateRunnerRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, privateRunnerRecord(r))
	}
	return out, nil
}

// RevokePrivateRunner revokes a VPC runner so it can no longer poll or heartbeat.
func (c *Configuration) RevokePrivateRunner(ctx context.Context, actor Actor, id string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := tx.PrivateRunnerNode.Query().Where(
		privaterunnernode.ID(id),
		privaterunnernode.OrganizationID(actor.OrganizationID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return publishing.ErrNotFound
	}
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := tx.PrivateRunnerNode.UpdateOneID(row.ID).
		SetStatus(privaterunnernode.StatusREVOKED).
		SetRevokedAt(now).
		Exec(ctx); err != nil {
		return err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.private_runner_revoked", "private_runner_node", row.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// HeartbeatPrivateRunner authenticates a shots-runner agent token and marks it ONLINE.
// Missing, revoked, or bad-token runners all return uniform ErrForbidden to prevent ID
// enumeration, and the status update is atomically guarded against concurrent revocation.
func (c *Configuration) HeartbeatPrivateRunner(ctx context.Context, runnerID, bearerToken, version string) (*PrivateRunnerRecord, error) {
	ctx = withSystemViewer(ctx, "httpapi:private-runner-heartbeat")
	row, err := c.client.PrivateRunnerNode.Query().Where(privaterunnernode.ID(runnerID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	if row.Status == privaterunnernode.StatusREVOKED || !verifyRunnerToken(row.TokenHash, bearerToken) {
		return nil, publishing.ErrForbidden
	}
	now := time.Now().UTC()
	upd := c.client.PrivateRunnerNode.Update().
		Where(
			privaterunnernode.ID(row.ID),
			privaterunnernode.StatusNEQ(privaterunnernode.StatusREVOKED),
		).
		SetStatus(privaterunnernode.StatusONLINE).
		SetLastHeartbeatAt(now)
	v := strings.TrimSpace(version)
	if v != "" && len(v) <= 64 {
		upd.SetVersion(v)
	}
	n, err := upd.Save(ctx)
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, publishing.ErrForbidden
	}
	row.Status = privaterunnernode.StatusONLINE
	row.LastHeartbeatAt = &now
	if v != "" && len(v) <= 64 {
		row.Version = &v
	}
	rec := privateRunnerRecord(row)
	return &rec, nil
}

// --- Feature Flag Rollout Sources (LaunchDarkly & PostHog) ---

// FeatureFlagSourceRecord is the safe API view of a feature-flag webhook source.
type FeatureFlagSourceRecord struct {
	ID            string    `json:"id"`
	SourceAppID   *string   `json:"sourceAppId,omitempty"`
	Provider      string    `json:"provider"`
	Name          string    `json:"name"`
	Environment   string    `json:"environment"`
	FlagTagFilter []string  `json:"flagTagFilter"`
	Enabled       bool      `json:"enabled"`
	WebhookPath   string    `json:"webhookPath"`
	CreatedAt     time.Time `json:"createdAt"`
}

// CreateFeatureFlagSourceInput registers a LaunchDarkly or PostHog rollout source.
type CreateFeatureFlagSourceInput struct {
	SourceAppID   *string  `json:"sourceAppId,omitempty"`
	Provider      string   `json:"provider"`
	Name          string   `json:"name"`
	Environment   string   `json:"environment,omitempty"`
	SigningSecret string   `json:"signingSecret"`
	FlagTagFilter []string `json:"flagTagFilter,omitempty"`
}

func featureFlagSourceRecord(row *ent.FeatureFlagSource) FeatureFlagSourceRecord {
	tags := row.FlagTagFilter
	if tags == nil {
		tags = []string{}
	}
	return FeatureFlagSourceRecord{
		ID:            row.ID,
		SourceAppID:   row.SourceAppID,
		Provider:      string(row.Provider),
		Name:          row.Name,
		Environment:   row.Environment,
		FlagTagFilter: tags,
		Enabled:       row.Enabled,
		WebhookPath:   "/api/webhooks/feature-flags/" + row.ID,
		CreatedAt:     row.CreatedAt,
	}
}

// CreateFeatureFlagSource registers a LaunchDarkly or PostHog webhook receiver.
func (c *Configuration) CreateFeatureFlagSource(ctx context.Context, actor Actor, input CreateFeatureFlagSourceInput) (*FeatureFlagSourceRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return nil, err
	}
	if c.captureKeys == nil {
		return nil, ErrAuthenticatedCaptureUnavailable
	}
	provider := strings.ToLower(strings.TrimSpace(input.Provider))
	if !featureflags.ValidProvider(provider) {
		return nil, invalid("Provider must be launchdarkly or posthog.")
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return nil, invalid("Name the feature flag source.")
	}
	secret := strings.TrimSpace(input.SigningSecret)
	if len(secret) < 16 {
		return nil, invalid("Signing secret must be at least 16 characters.")
	}
	env := strings.ToLower(strings.TrimSpace(input.Environment))
	if env == "" {
		env = "production"
	}
	if !slices.Contains([]string{"production", "staging", "demo", "development"}, env) {
		return nil, invalid("Choose a valid environment.")
	}
	if len(input.FlagTagFilter) > 20 {
		return nil, invalid("Configure at most 20 flag tag filters.")
	}
	tags := make([]string, 0, len(input.FlagTagFilter))
	for _, raw := range input.FlagTagFilter {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" || utf8.RuneCountInString(t) > 64 {
			continue
		}
		if !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	sourceAppID := TrimOptional(input.SourceAppID)

	id := cuid.New()
	secretBytes := []byte(secret)
	defer clear(secretBytes)
	sealed, err := c.captureKeys.SealPurpose(ctx, secretBytes, sessionstate.Binding{
		Organization: actor.OrganizationID,
		Connection:   id,
		Environment:  provider,
		Generation:   1,
	}, sessionstate.PurposeVaultSecret, "")
	if err != nil {
		return nil, mapSealError(err)
	}

	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if sourceAppID != nil {
		owned, err := tx.SourceApp.Query().Where(sourceapp.ID(*sourceAppID), sourceapp.OrganizationID(actor.OrganizationID)).Exist(ctx)
		if err != nil {
			return nil, err
		}
		if !owned {
			return nil, publishing.ErrNotFound
		}
	}
	row, err := tx.FeatureFlagSource.Create().
		SetID(id).
		SetOrganizationID(actor.OrganizationID).
		SetNillableSourceAppID(sourceAppID).
		SetProvider(featureflagsource.Provider(provider)).
		SetName(name).
		SetEnvironment(env).
		SetSecretCiphertext(sealed).
		SetFlagTagFilter(tags).
		SetEnabled(true).
		SetCreatedByUserID(actor.UserID).
		Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, publishing.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.feature_flag_source_created", "feature_flag_source", row.ID, map[string]any{"provider": provider, "environment": env}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rec := featureFlagSourceRecord(row)
	return &rec, nil
}

// ListFeatureFlagSources lists configured feature-flag sources for the workspace.
func (c *Configuration) ListFeatureFlagSources(ctx context.Context, actor Actor) ([]FeatureFlagSourceRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	rows, err := c.client.FeatureFlagSource.Query().
		Where(featureflagsource.OrganizationID(actor.OrganizationID)).
		Order(ent.Asc(featureflagsource.FieldName)).
		Limit(200).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]FeatureFlagSourceRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, featureFlagSourceRecord(r))
	}
	return out, nil
}

// DeleteFeatureFlagSource removes a feature-flag rollout source.
func (c *Configuration) DeleteFeatureFlagSource(ctx context.Context, actor Actor, id string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := tx.FeatureFlagSource.Query().Where(
		featureflagsource.ID(id),
		featureflagsource.OrganizationID(actor.OrganizationID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return publishing.ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := tx.FeatureFlagSource.DeleteOneID(row.ID).Exec(ctx); err != nil {
		return err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.feature_flag_source_deleted", "feature_flag_source", row.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func matchesFlagTagFilter(filter, eventTags []string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, wanted := range filter {
		w := strings.ToLower(strings.TrimSpace(wanted))
		if w == "" {
			continue
		}
		for _, tag := range eventTags {
			if strings.EqualFold(strings.TrimSpace(tag), w) {
				return true
			}
		}
	}
	return false
}

// IngestFeatureFlagWebhook verifies an inbound LaunchDarkly or PostHog webhook,
// normalizes a GA rollout, and records a ReleaseSourceEvent to trigger Shots workflows.
func (c *Configuration) IngestFeatureFlagWebhook(ctx context.Context, sourceID, signatureHeader string, body []byte) (bool, error) {
	ctx = withSystemViewer(ctx, "webhook:feature-flag")
	if c.captureKeys == nil {
		return false, ErrAuthenticatedCaptureUnavailable
	}
	src, err := c.client.FeatureFlagSource.Query().Where(featureflagsource.ID(sourceID)).Only(ctx)
	if ent.IsNotFound(err) {
		return false, publishing.ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if !src.Enabled {
		return false, nil
	}
	secretBytes, _, err := c.captureKeys.OpenPurpose(ctx, src.SecretCiphertext, sessionstate.Binding{
		Organization: src.OrganizationID,
		Connection:   src.ID,
		Environment:  string(src.Provider),
		Generation:   1,
	}, sessionstate.PurposeVaultSecret)
	if err != nil {
		if errors.Is(err, sessionstate.ErrUnavailable) {
			return false, &browser.Failure{Code: browser.ProviderUnavailable}
		}
		return false, publishing.ErrUnauthorized
	}
	defer clear(secretBytes)
	if err := featureflags.VerifySignature(string(src.Provider), string(secretBytes), signatureHeader, body); err != nil {
		return false, publishing.ErrUnauthorized
	}
	ev, err := featureflags.ParseRollout(string(src.Provider), body, src.Environment)
	if errors.Is(err, featureflags.ErrNotGARollout) {
		return false, nil
	}
	if err != nil {
		return false, invalid(err.Error())
	}
	if !matchesFlagTagFilter(src.FlagTagFilter, ev.Tags) {
		return false, nil
	}
	if src.SourceAppID == nil || *src.SourceAppID == "" {
		return true, nil
	}
	delivery := ev.DeliveryID
	if delivery == "" {
		sum := sha256.Sum256(body)
		delivery = hex.EncodeToString(sum[:12])
	}
	dedupeKey := fmt.Sprintf("ff:%s:%s:%s", src.Provider, src.ID, delivery)
	snapshot := automation.Event{
		Family:      automation.Deployed,
		SemanticKey: dedupeKey,
		ObjectID:    ev.FlagKey,
		OccurredAt:  ev.OccurredAt,
		Origin:      "live",
		Title:       fmt.Sprintf("Feature flag rollout: %s (%s)", ev.FlagName, ev.FlagKey),
		Notes:       ev.Description,
		Fields: map[string]automation.Value{
			"deploy.environment": {State: "available", Values: []string{ev.Environment}},
			"flag.key":           {State: "available", Values: []string{ev.FlagKey}},
			"flag.provider":      {State: "available", Values: []string{ev.Provider}},
		},
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	prior, err := tx.ReleaseSourceEvent.Query().Where(
		releasesourceevent.OrganizationID(src.OrganizationID),
		releasesourceevent.SourceAppID(*src.SourceAppID),
		releasesourceevent.SemanticKey(dedupeKey),
	).Exist(ctx)
	if err != nil {
		return false, err
	}
	if prior {
		return true, nil
	}
	definitions, err := tx.ReleaseAutomation.Query().Where(
		releaseautomationent.OrganizationID(src.OrganizationID),
		releaseautomationent.SourceAppID(*src.SourceAppID),
		releaseautomationent.Family(string(automation.Deployed)),
		releaseautomationent.Enabled(true),
	).Order(ent.Asc(releaseautomationent.FieldActivePriority), ent.Asc(releaseautomationent.FieldID)).
		Select(releaseautomationent.FieldActiveVersionID).All(ctx)
	if err != nil {
		return false, err
	}
	versions := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		if definition.ActiveVersionID != nil {
			versions = append(versions, *definition.ActiveVersionID)
		}
	}
	status, reason := "queued", "Feature flag 100% rollout matched active deployment workflows."
	if len(versions) == 0 {
		status, reason = "skipped", "No active deployment workflow handles this feature flag rollout."
	}
	eventID, runID := cuid.New(), cuid.New()
	if _, err := tx.ReleaseSourceEvent.Create().
		SetID(eventID).
		SetOrganizationID(src.OrganizationID).
		SetSourceAppID(*src.SourceAppID).
		SetSemanticKey(dedupeKey).
		SetDeliveryID(delivery).
		SetSnapshot(snapshot).
		SetVersionIds(versions).
		SetMode("automation").
		SetDisposition(status).
		SetReason(reason).
		Save(ctx); err != nil {
		if ent.IsConstraintError(err) {
			return true, nil
		}
		return false, err
	}
	runCreate := tx.ReleaseAutomationRun.Create().
		SetID(runID).
		SetOrganizationID(src.OrganizationID).
		SetEventID(eventID).
		SetWorkflowID("release-automation-" + runID).
		SetStatus(status).
		SetReason(reason)
	if status == "skipped" {
		runCreate.SetCompletedAt(time.Now().UTC())
	}
	if _, err := runCreate.Save(ctx); err != nil {
		return false, err
	}
	if status == "queued" {
		if err := automationOutbox(ctx, tx, src.OrganizationID, runID, EventReleaseAutomationDispatch, 0); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
