package product

import (
	"context"
	"crypto/cipher"
	"net/http"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/brandkit"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/brandprofile"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/productsurface"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/sourceapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/authstore"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/brand"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/emailauth"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/sessionstate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/collab"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/notifications"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/webhooks"
	"github.com/lucsky/cuid"
)

type Actor struct {
	OrganizationID string
	UserID         string
	SessionID      string
	RequestID      string
	// Kind is session (the default), api_key, support, webhook, or service.
	Kind    string
	KeyID   string
	GrantID string
	Display string
	// Source labels an automated change in histories: mcp for a key used
	// through the MCP server, callback for a provider's notice. A key is api.
	Source string
}

// IsSession reports whether a signed-in user, rather than a credential or a
// service, is acting.
func (a Actor) IsSession() bool { return a.Kind == "" || a.Kind == "session" }

func (a Actor) auditActor() publishing.Actor {
	actor := publishing.Actor{Display: a.Display, Organization: a.OrganizationID, RequestID: a.RequestID, Source: a.Source, Type: "SERVICE"}
	switch a.Kind {
	case "", "session":
		actor.Type, actor.UserID, actor.Source = "USER", a.UserID, ""
	case "support":
		actor.Type, actor.UserID, actor.Source = "SUPPORT", a.UserID, ""
	case "webhook":
		actor.Type, actor.Source = "WEBHOOK", ""
	case "api_key":
		if actor.Source == "" {
			actor.Source = "api"
		}
	}
	return actor
}

type Configuration struct {
	// batchRuns starts bulk batch submit workflows.
	batchRuns                          BatchRunStarter
	postDeletions                      PostDeletionStarter
	notifications                      *notifications.Service
	client                             *ent.Client
	authStore                          *authstore.Store
	auth                               *publishing.Repository
	invitations                        InvitationMailer
	requireInvitationEmailVerification bool
	reviews                            ReviewMailer
	objects                            AssetObjectStore
	assetDownloadCipher                cipher.AEAD
	assetDownloadOrigin                string
	quota                              QuotaCounter
	meter                              MonthlyMeter
	github                             GitHubApp
	codeReader                         CodeReader
	automation                         AutomationDispatcher
	// automationModel writes paid workflow copy and judges relevance; nil
	// disables both. automationRenderer renders campaign creatives.
	automationModel    AutomationModel
	automationRenderer AutomationRenderer
	// automationCanvases lays out canvases from releases.
	automationCanvases AutomationCanvasBuilder
	capture            Capturer
	// captureRunner and captureKeys enable authenticated capture; captureDispatcher
	// starts its durable work from the outbox.
	captureRunner     CaptureRunner
	captureKeys       *sessionstate.Keys
	captureDispatcher CaptureDispatcher
	browserSemaphore  capture.BrowserSemaphore
	motionClips       MotionClipDispatcher
	captureSignaler   CaptureCompletedSignaler
	kitDispatcher     KitDispatcher
	captureStateAge   time.Duration
	// emailAuth enables unattended email sign-in (RFC 007A); nil keeps it off.
	emailAuth *emailauth.Settings
	// collabKey signs content draft collaboration tokens (RFC 013).
	collabKey []byte
	// collabEpochs counts the changes that can alter live collaboration access.
	collabEpochs collab.Epochs
	// agentClients finds the OAuth clients agents connect through (RFC 026).
	agentClients AgentClients
	// imageHost admits the hosts screenshots may be downloaded from; GitHub's by default.
	imageHost func(string) bool
	// web replaces the HTTP client for image downloads and readiness probes in tests.
	web              *http.Client
	frontendHTTP     *http.Client
	founderHubNango  *FounderHubNangoClient
	founderHubClient *hubclient.Client
	// postMetrics reads a live post's engagement from its platform (RFC 013).
	postMetrics PostMetricsReader
	analytics   AnalyticsReader
	// accounts reads an account's standing on its platform, such as X Premium (RFC 025).
	accounts AccountStandingReader
	// webhookKey seals outbound webhook secrets; webhookResolver checks their
	// destinations (RFC 024).
	webhookKey      []byte
	webhookResolver webhooks.Resolver
	// aiKey and aiKeyPrevious optionally seal and rotate workspace BYOK
	// OpenRouter API keys separately from webhookKey (falling back to webhookKey
	// for existing rows and when aiKey is unset).
	aiKey         []byte
	aiKeyPrevious []byte
}

// WithAIKeyEncryptionKeys sets the dedicated encryption key (and optional
// previous key for rotation) for workspace BYOK OpenRouter keys.
func (c *Configuration) WithAIKeyEncryptionKeys(current, previous []byte) *Configuration {
	c.aiKey = current
	c.aiKeyPrevious = previous
	return c
}

// withClient returns a shallow copy of Configuration whose Ent client and
// authorization repository both execute on client (typically tx.Client()).
// Rebinding both prevents two-connection pool deadlocks inside transactions
// and ensures AuthorizationMemo never replays across transaction boundaries.
func (c *Configuration) withClient(client *ent.Client) *Configuration {
	bound := *c
	bound.client = client
	bound.auth = publishing.NewRepository(client)
	return &bound
}

func NewConfiguration(client *ent.Client) *Configuration {
	return &Configuration{client: client, auth: publishing.NewRepository(client), invitations: EnvInvitationMailer{}, requireInvitationEmailVerification: true,
		reviews: EnvReviewMailer{}, collabEpochs: collab.NewMemoryEpochs()}
}

// WithInvitationEmailVerification configures the same policy as Better Auth;
// production defaults to verified recipients unless explicitly disabled.
func (c *Configuration) WithInvitationEmailVerification(required bool) *Configuration {
	c.requireInvitationEmailVerification = required
	return c
}

func (c *Configuration) WithInvitationMailer(mailer InvitationMailer) *Configuration {
	c.invitations = mailer
	return c
}

// WithAuthStore enables the Better Auth adapter endpoint.
func (c *Configuration) WithAuthStore(store *authstore.Store) *Configuration {
	c.authStore = store
	return c
}

func (c *Configuration) ExecuteAuthStore(ctx context.Context, request authstore.Request) (*authstore.Result, error) {
	ctx = withSystemViewer(ctx, "auth:auth-store")
	if c.authStore == nil {
		return nil, ErrStorageUnavailable
	}
	result, err := c.authStore.Execute(ctx, request)
	if err == nil && revokesCollabAccess(request) {
		// A changed or removed member, session, user or workspace names no
		// single draft, so every live collaboration session authorizes again.
		c.collabAccessChanged(ctx, "")
	}
	return result, err
}

// revokesCollabAccess reports whether an auth store write can take away
// collaboration access: a member, session, user (a ban) or workspace updated
// or removed. Creating one (a sign-in, a new member) never does.
func revokesCollabAccess(request authstore.Request) bool {
	switch request.Model {
	case "member", "session", "user", "organization":
	default:
		return false
	}
	switch request.Op {
	case "update", "updateMany", "delete", "deleteMany":
		return true
	}
	return false
}

func (c *Configuration) WithObjectStore(objects AssetObjectStore) *Configuration {
	c.objects = objects
	return c
}

func (c *Configuration) Authorize(ctx context.Context, actor Actor) error {
	ctx = ensureActorViewer(ctx, actor)
	return c.authorizeRoles(ctx, actor, "owner", "admin")
}

func (c *Configuration) AuthorizeRead(ctx context.Context, actor Actor) error {
	ctx = ensureActorViewer(ctx, actor)
	return c.authorizeRoles(ctx, actor, readRoles...)
}

// readRoles may read a workspace: every member role.
var readRoles = []string{"owner", "admin", "creator", "approver", "publisher", "viewer", "member"}

// authorizeRoles checks the actor against the workspace on every operation.
// A session must hold one of the roles. An API key, support grant, or service
// caller carries no role: the web facade enforced its scope, and the backend
// rechecks that the credential is still live for this workspace.
func (c *Configuration) authorizeRoles(ctx context.Context, actor Actor, roles ...string) error {
	switch actor.Kind {
	case "", "session":
		return c.auth.AuthorizeRole(ctx, actor.OrganizationID, actor.UserID, actor.SessionID, roles...)
	case "api_key":
		return c.auth.AuthorizeAPIKey(ctx, actor.OrganizationID, actor.KeyID)
	case "support":
		return c.auth.AuthorizeSupportGrant(ctx, actor.OrganizationID, actor.UserID, actor.GrantID)
	case "webhook", "service":
		return c.auth.AuthorizeWorkspace(ctx, actor.OrganizationID)
	}
	return publishing.ErrUnauthorized
}

// authorizeDecision guards approve and announce: a person decides these, so
// an API key, support grant, webhook, or service is refused here rather than
// trusted to the web facade. Scheduling uses authorizeScheduling.
func (c *Configuration) authorizeDecision(ctx context.Context, actor Actor, roles ...string) error {
	if !actor.IsSession() {
		return publishing.ErrForbidden
	}
	return c.authorizeRoles(ctx, actor, roles...)
}

type CreateBrandKitInput struct {
	Name       string         `json:"name"`
	Definition map[string]any `json:"definition"`
	Publish    bool           `json:"publish"`
}

func (c *Configuration) ListBrandKits(ctx context.Context, organizationID string) ([]*ent.BrandKit, error) {
	ctx = ensureOrgViewer(ctx, organizationID)
	return c.client.BrandKit.Query().Where(brandkit.OrganizationID(organizationID)).
		Order(ent.Asc(brandkit.FieldName), ent.Desc(brandkit.FieldVersion)).Limit(200).All(ctx)
}

func (c *Configuration) CreateBrandKit(ctx context.Context, actor Actor, input CreateBrandKitInput) (*ent.BrandKit, error) {
	ctx = ensureActorViewer(ctx, actor)
	definition, logoAssetID, err := normalizeBrandKitDefinition(input.Definition)
	if err != nil {
		return nil, err
	}
	editorAssets, err := brandKitEditorAssets(definition)
	if err != nil {
		return nil, err
	}
	brandAssetIDs := make([]string, 0, len(editorAssets)+1)
	seenAssetIDs := make(map[string]struct{}, len(editorAssets)+1)
	for _, assetID := range append(editorAssets, logoAssetID) {
		if assetID == "" {
			continue
		}
		if _, ok := seenAssetIDs[assetID]; !ok {
			seenAssetIDs[assetID] = struct{}{}
			brandAssetIDs = append(brandAssetIDs, assetID)
		}
	}
	if len(brandAssetIDs) > 0 {
		rows, err := c.client.Asset.Query().Where(
			asset.IDIn(brandAssetIDs...),
			asset.OrganizationID(actor.OrganizationID),
		).Select(asset.FieldID, asset.FieldStatus, asset.FieldMediaType).All(ctx)
		if err != nil {
			return nil, err
		}
		byID := make(map[string]*ent.Asset, len(rows))
		for _, r := range rows {
			byID[r.ID] = r
		}
		for _, assetID := range brandAssetIDs {
			logo := byID[assetID]
			if logo == nil {
				return nil, invalid("definition.logo.primaryAssetId is not an asset of this workspace.")
			}
			if logo.Status != asset.StatusUPLOADED || !strings.HasPrefix(logo.MediaType, "image/") {
				return nil, invalid("definition.logo.primaryAssetId must be an uploaded image.")
			}
		}
	}
	input.Definition = definition
	for attempt := 0; attempt < 3; attempt++ {
		tx, err := c.client.Tx(ctx)
		if err != nil {
			return nil, err
		}
		current, err := tx.BrandKit.Query().Where(
			brandkit.OrganizationID(actor.OrganizationID), brandkit.Name(input.Name),
		).Order(ent.Desc(brandkit.FieldVersion)).Select(brandkit.FieldVersion).First(ctx)
		if err != nil && !ent.IsNotFound(err) {
			_ = tx.Rollback()
			return nil, err
		}
		version := 1
		if current != nil {
			version = current.Version + 1
		}
		status := brandkit.StatusDRAFT
		if input.Publish {
			status = brandkit.StatusACTIVE
		}
		created, err := tx.BrandKit.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).
			SetName(input.Name).SetVersion(version).SetDefinition(input.Definition).SetStatus(status).Save(ctx)
		if ent.IsConstraintError(err) {
			_ = tx.Rollback()
			continue
		}
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := appendConfigurationAudit(ctx, tx, actor, "product.brand_kit_created", "brand_kit", created.ID); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return created.Unwrap(), nil
	}
	return nil, publishing.ErrConflict
}

func (c *Configuration) GetBrandProfile(ctx context.Context, organizationID string) (*ent.BrandProfile, error) {
	ctx = ensureOrgViewer(ctx, organizationID)
	profile, err := c.client.BrandProfile.Query().Where(brandprofile.OrganizationID(organizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	return profile, err
}

type UpsertBrandProfileInput struct {
	Audience           string   `json:"audience"`
	CtaConventions     *string  `json:"ctaConventions"`
	PreferredStyles    []string `json:"preferredStyles"`
	ProductDescription string   `json:"productDescription"`
	// ProhibitedTerms takes objects or, from older clients, bare strings.
	ProhibitedTerms []brand.ProhibitedTerm `json:"prohibitedTerms"`
	SocialHandles   map[string]string      `json:"socialHandles"`
	Tagline         *string                `json:"tagline"`
	Tone            string                 `json:"tone"`
}

func (c *Configuration) UpsertBrandProfile(ctx context.Context, actor Actor, input UpsertBrandProfileInput) (*ent.BrandProfile, error) {
	ctx = ensureActorViewer(ctx, actor)
	terms, err := brand.NormalizeTerms(input.ProhibitedTerms)
	if err != nil {
		return nil, invalid("Each prohibited term needs 1 to 100 characters, a reason of at most 300, and a match mode of word or phrase.")
	}
	input.ProhibitedTerms = terms
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := tx.BrandProfile.Query().Where(brandprofile.OrganizationID(actor.OrganizationID)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	var profile *ent.BrandProfile
	if current == nil {
		profile, err = tx.BrandProfile.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).
			SetAudience(input.Audience).SetProductDescription(input.ProductDescription).SetTone(input.Tone).
			SetNillableTagline(input.Tagline).SetNillableCtaConventions(input.CtaConventions).
			SetPreferredStyles(input.PreferredStyles).SetProhibitedTerms(input.ProhibitedTerms).
			SetSocialHandles(input.SocialHandles).Save(ctx)
	} else {
		update := tx.BrandProfile.UpdateOneID(current.ID).SetAudience(input.Audience).
			SetProductDescription(input.ProductDescription).SetTone(input.Tone).
			SetPreferredStyles(input.PreferredStyles).SetProhibitedTerms(input.ProhibitedTerms).
			SetSocialHandles(input.SocialHandles)
		if input.Tagline == nil {
			update.ClearTagline()
		} else {
			update.SetTagline(*input.Tagline)
		}
		if input.CtaConventions == nil {
			update.ClearCtaConventions()
		} else {
			update.SetCtaConventions(*input.CtaConventions)
		}
		profile, err = update.Save(ctx)
	}
	if ent.IsConstraintError(err) {
		return nil, publishing.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.brand_profile_updated", "brand_profile", profile.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return profile.Unwrap(), nil
}

type CreateSourceAppInput struct {
	AllowedHosts []string `json:"allowedHosts"`
	Branch       *string  `json:"branch"`
	ExternalID   *string  `json:"externalId"`
	// GitHubConnectionID is the workspace's link to the GitHub App installation
	// that delivers this repository's events; ExternalID is the repository ID.
	GitHubConnectionID        *string  `json:"githubConnectionId"`
	IgnoreBotPullRequests     *bool    `json:"ignoreBotPullRequests"`
	IgnoredPullRequestAuthors []string `json:"ignoredPullRequestAuthors"`
	Name                      string   `json:"name"`
	Provider                  string   `json:"provider"`
	SecretReference           *string  `json:"secretReference"`
	SkipPrereleases           *bool    `json:"skipPrereleases"`
}

// UpdateSourceAppInput changes the rules that decide which deliveries become
// releases. A nil field is left unchanged; ClearBranch returns the source to
// following the repository's default branch.
type UpdateSourceAppInput struct {
	Branch                    *string
	ClearBranch               bool
	IgnoreBotPullRequests     *bool
	IgnoredPullRequestAuthors *[]string
	SkipPrereleases           *bool
}

func (c *Configuration) CreateSourceApp(ctx context.Context, actor Actor, input CreateSourceAppInput) (*ent.SourceApp, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.requireWorkspaceFeature(ctx, actor.OrganizationID, "source-app:create"); err != nil {
		return nil, err
	}
	var installationRowID *string
	if input.GitHubConnectionID != nil {
		if err := c.authorizeGitHubAdmin(ctx, actor); err != nil {
			return nil, err
		}
		// The App's own secret signs its deliveries; a connected source names none.
		if input.Provider != "github" || input.ExternalID == nil || input.SecretReference != nil {
			return nil, ErrInvalidInput
		}
		row, err := c.linkedInstallation(ctx, actor.OrganizationID, *input.GitHubConnectionID)
		if err != nil {
			return nil, err
		}
		if err := c.checkGitHubSource(ctx, actor.OrganizationID, row.ID, *input.ExternalID); err != nil {
			return nil, err
		}
		installationRowID = &row.ID
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if installationRowID != nil {
		existing, err := tx.SourceApp.Query().Where(sourceapp.OrganizationID(actor.OrganizationID), sourceapp.Provider("github"), sourceapp.ExternalID(*input.ExternalID)).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		if existing != nil {
			if existing.Status != sourceapp.StatusARCHIVED {
				return nil, publishing.ErrConflict
			}
			restored, err := existing.Update().SetGithubInstallationID(*installationRowID).SetStatus(sourceapp.StatusACTIVE).SetName(input.Name).Save(ctx)
			if err != nil {
				return nil, err
			}
			if err := recordProductActivity(ctx, tx, actor, "source_app.connected", "product.source_app_reconnected", "source_app", existing.ID, nil); err != nil {
				return nil, err
			}
			if err := tx.Commit(); err != nil {
				return nil, err
			}
			return restored.Unwrap(), nil
		}
	}
	created, err := tx.SourceApp.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetNillablePlatformOwnerUserID(projectActor(actor)).SetNillableGithubInstallationID(installationRowID).
		SetName(input.Name).SetProvider(input.Provider).SetNillableExternalID(input.ExternalID).
		SetNillableSecretReference(input.SecretReference).SetAllowedHosts(input.AllowedHosts).
		SetNillableBranch(input.Branch).SetNillableIgnoreBotPullRequests(input.IgnoreBotPullRequests).
		SetIgnoredPullRequestAuthors(nonNilStrings(input.IgnoredPullRequestAuthors)).
		SetNillableSkipPrereleases(input.SkipPrereleases).SetStatus("ACTIVE").Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, publishing.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.source_app_created", "source_app", created.ID); err != nil {
		return nil, err
	}
	// A connected repository is backfilled with its recent releases and merges.
	if _, err := tx.OutboxEvent.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).
		SetType("source_app.connected").SetAggregateType("source_app").SetAggregateID(created.ID).
		SetPayload(map[string]any{"sourceAppId": created.ID, "actorUserId": actor.UserID, "ownerUserId": actor.UserID}).SetIdempotencyKey("connected:" + created.ID).Save(ctx); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return created.Unwrap(), nil
}

// UpdateSourceApp changes a workspace source's webhook rules.
func (c *Configuration) UpdateSourceApp(ctx context.Context, actor Actor, sourceAppID string, input UpdateSourceAppInput) (*ent.SourceApp, error) {
	ctx = ensureActorViewer(ctx, actor)
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := lockAutomationSource(ctx, tx, actor.OrganizationID, sourceAppID)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	update := tx.SourceApp.UpdateOneID(current.ID)
	if input.ClearBranch {
		update.ClearBranch()
	} else if input.Branch != nil {
		update.SetBranch(*input.Branch)
	}
	if input.IgnoreBotPullRequests != nil {
		update.SetIgnoreBotPullRequests(*input.IgnoreBotPullRequests)
	}
	if input.IgnoredPullRequestAuthors != nil {
		update.SetIgnoredPullRequestAuthors(nonNilStrings(*input.IgnoredPullRequestAuthors))
	}
	if input.SkipPrereleases != nil {
		update.SetSkipPrereleases(*input.SkipPrereleases)
	}
	changed, err := update.Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.source_app_updated", "source_app", changed.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return changed.Unwrap(), nil
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

type CreateProductSurfaceInput struct {
	CodePathGlobs      []string `json:"codePathGlobs"`
	Description        *string  `json:"description"`
	Environment        string   `json:"environment"`
	FeatureTags        []string `json:"featureTags"`
	Name               string   `json:"name"`
	ScreenshotAssetIDs []string `json:"screenshotAssetIds"`
	URL                string   `json:"url"`
}

type UpdateProductSurfaceInput struct {
	CodePathGlobs      *[]string `json:"codePathGlobs"`
	Description        *string   `json:"description"`
	Environment        *string   `json:"environment"`
	FeatureTags        *[]string `json:"featureTags"`
	Name               *string   `json:"name"`
	ScreenshotAssetIDs *[]string `json:"screenshotAssetIds"`
	URL                *string   `json:"url"`
}

func normalizeCodePathGlobs(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	if len(raw) > 20 {
		return nil, invalid("Use at most 20 code path globs per surface.")
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, g := range raw {
		trimmed := strings.TrimSpace(g)
		if trimmed == "" {
			continue
		}
		if len(trimmed) > 160 || strings.ContainsAny(trimmed, "\r\n\x00") {
			return nil, invalid("Code path globs must be single-line patterns under 160 characters.")
		}
		if !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	return out, nil
}

func (c *Configuration) ListProductSurfaces(ctx context.Context, organizationID string) ([]*ent.ProductSurface, error) {
	ctx = ensureOrgViewer(ctx, organizationID)
	return c.client.ProductSurface.Query().Where(productsurface.OrganizationID(organizationID)).
		Order(ent.Asc(productsurface.FieldName)).Limit(500).All(ctx)
}

func (c *Configuration) CreateProductSurface(ctx context.Context, actor Actor, input CreateProductSurfaceInput) (*ent.ProductSurface, error) {
	ctx = ensureActorViewer(ctx, actor)
	globs, err := normalizeCodePathGlobs(input.CodePathGlobs)
	if err != nil {
		return nil, err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	slug, err := freeSurfaceSlug(ctx, tx, actor.OrganizationID, input.Name)
	if err != nil {
		return nil, err
	}
	created, err := tx.ProductSurface.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetNillablePlatformOwnerUserID(projectActor(actor)).
		SetName(input.Name).SetSlug(slug).SetURL(input.URL).SetEnvironment(input.Environment).
		SetNillableDescription(input.Description).SetFeatureTags(input.FeatureTags).
		SetCodePathGlobs(globs).
		SetScreenshotAssetIds(input.ScreenshotAssetIDs).Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, publishing.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.surface_created", "product_surface", created.ID,
		map[string]any{"environment": created.Environment}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return created.Unwrap(), nil
}

func (c *Configuration) UpdateProductSurface(ctx context.Context, actor Actor, surfaceID string, input UpdateProductSurfaceInput) (*ent.ProductSurface, error) {
	ctx = ensureActorViewer(ctx, actor)
	var normalizedGlobs []string
	if input.CodePathGlobs != nil {
		var gErr error
		normalizedGlobs, gErr = normalizeCodePathGlobs(*input.CodePathGlobs)
		if gErr != nil {
			return nil, gErr
		}
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := tx.ProductSurface.Query().Where(productsurface.ID(surfaceID), productsurface.OrganizationID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	update := tx.ProductSurface.UpdateOneID(current.ID)
	if input.CodePathGlobs != nil {
		update.SetCodePathGlobs(normalizedGlobs)
	}
	if input.Description != nil {
		update.SetDescription(*input.Description)
	}
	if input.Environment != nil {
		update.SetEnvironment(*input.Environment)
	}
	if input.FeatureTags != nil {
		update.SetFeatureTags(*input.FeatureTags)
	}
	if input.Name != nil {
		update.SetName(*input.Name)
	}
	if input.ScreenshotAssetIDs != nil {
		update.SetScreenshotAssetIds(*input.ScreenshotAssetIDs)
	}
	if input.URL != nil {
		update.SetURL(*input.URL)
	}
	changed, err := update.Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, publishing.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.surface_updated", "product_surface", changed.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return changed.Unwrap(), nil
}

func (c *Configuration) DeleteProductSurface(ctx context.Context, actor Actor, surfaceID string) error {
	ctx = ensureActorViewer(ctx, actor)
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	deleted, err := tx.ProductSurface.Delete().Where(productsurface.ID(surfaceID), productsurface.OrganizationID(actor.OrganizationID)).Exec(ctx)
	if err != nil {
		return err
	}
	if deleted == 0 {
		return publishing.ErrNotFound
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.surface_deleted", "product_surface", surfaceID); err != nil {
		return err
	}
	return tx.Commit()
}

func appendConfigurationAudit(ctx context.Context, tx *ent.Tx, actor Actor, action, entityType, entityID string, metadata ...map[string]any) error {
	data := map[string]any{}
	if len(metadata) > 0 {
		data = metadata[0]
	}
	return publishing.AppendAudit(ctx, tx, publishing.AuditInput{
		Action:   action,
		Actor:    actor.auditActor(),
		EntityID: entityID, EntityType: entityType, Organization: actor.OrganizationID,
		Outcome:  auditlog.OutcomeSUCCEEDED,
		Metadata: data,
	})
}

func TrimOptional(s *string) *string {
	if s == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*s)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}
