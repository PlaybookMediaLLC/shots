// Package socialconnect connects social channels inside the product API. It
// runs the social public API's connection routes (social/:integration,
// integrations, integrations/:id/identity, connection-availability,
// social-connect and provider page selection) without the social-api process.
// A tenant's social organization comes from its binding, not an API key.
package socialconnect

import (
	"context"
	stdsql "database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	productent "github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialtenantbinding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/notifications"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/credentialcipher"
	socialdatabase "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/integration"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/organizations"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/instances"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations/social"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/redis"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/temporalx"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/upload"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialapi"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialidentity"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// Tenants resolves social organizations from the product's tenant bindings.
type Tenants interface {
	// Organization is the social organization bound to a secret reference.
	Organization(ctx context.Context, secretReference string) (string, error)
	// StateOrganization is the social organization of the tenant whose OAuth
	// attempt owns state.
	StateOrganization(ctx context.Context, state string) (string, error)
	// WorkspaceOrganization is the social organization bound to a product workspace.
	WorkspaceOrganization(ctx context.Context, workspace string) (string, error)
}

// EntTenants reads bindings and OAuth attempts from the product database.
type EntTenants struct{ Client *productent.Client }

// WorkspaceOrganization implements Tenants.
func (t EntTenants) WorkspaceOrganization(ctx context.Context, workspace string) (string, error) {
	binding, err := t.Client.SocialTenantBinding.Get(ctx, workspace)
	if err != nil {
		return "", err
	}
	return binding.GoOrganizationID, nil
}

// HasWorkspaceOrganization reports whether any workspace in workspaces is bound
// to organization in a single SQL query.
func (t EntTenants) HasWorkspaceOrganization(ctx context.Context, workspaces []string, organization string) (bool, error) {
	if len(workspaces) == 0 {
		return false, nil
	}
	return t.Client.SocialTenantBinding.Query().
		Where(
			socialtenantbinding.IDIn(workspaces...),
			socialtenantbinding.GoOrganizationID(organization),
		).
		Exist(ctx)
}

// Organization implements Tenants.
func (t EntTenants) Organization(ctx context.Context, secretReference string) (string, error) {
	binding, err := t.Client.SocialTenantBinding.Query().Where(socialtenantbinding.SecretReference(secretReference)).Only(ctx)
	if err != nil {
		return "", err
	}
	return binding.GoOrganizationID, nil
}

// StateOrganization implements Tenants.
func (t EntTenants) StateOrganization(ctx context.Context, state string) (string, error) {
	start, err := t.Client.SocialOAuthStart.Get(ctx, state)
	if err != nil {
		return "", err
	}
	return t.Organization(ctx, start.SecretReference)
}

// Connector satisfies the product API's social connection interfaces in process.
type Connector struct {
	tenants       Tenants
	manager       *integrations.Manager
	integrations  *integration.Service
	organizations *organizations.Repository
	store         redis.Store
}

// OpenWithShared reads social tables through an existing shared SQL pool and
// OAuth state through store, avoiding duplicate DB/Redis pools.
func OpenWithShared(sqlDB *stdsql.DB, product *productent.Client, store redis.Store) (*Connector, error) {
	if store == nil {
		store = redis.NewMemory()
	}
	storage, err := upload.CreateStorage()
	if err != nil {
		return nil, err
	}
	db := socialdatabase.WrapSQL(sqlDB)
	manager := social.NewManager(notifications.New(sqlDB, nil))
	return &Connector{
		tenants: EntTenants{Client: product}, manager: manager, store: store,
		integrations:  integration.NewService(integration.NewRepository(db.Client, storage), nil, manager, nil, nil, store, storage),
		organizations: organizations.NewRepository(db.Client),
	}, nil
}

// Open reads social tables from the product database and OAuth state from
// REDIS_URL (in memory when unset). The caller owns the close function.
func Open(ctx context.Context, databaseURL string, product *productent.Client) (*Connector, func() error, error) {
	db, err := socialdatabase.Open(ctx, databaseURL)
	if err != nil {
		return nil, nil, err
	}
	store, err := redis.New()
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	closeAll := func() error {
		var closeErr error
		if closer, ok := store.(io.Closer); ok {
			closeErr = errors.Join(closeErr, closer.Close())
		}
		return errors.Join(closeErr, db.Close())
	}
	storage, err := upload.CreateStorage()
	if err != nil {
		_ = closeAll()
		return nil, nil, err
	}
	manager := social.NewManager(notifications.New(db.SQL, nil))
	return &Connector{
		tenants: EntTenants{Client: product}, manager: manager, store: store,
		integrations:  integration.NewService(integration.NewRepository(db.Client, storage), nil, manager, nil, nil, store, storage),
		organizations: organizations.NewRepository(db.Client),
	}, closeAll, nil
}

var errMismatch = socialapi.NewError(http.StatusConflict, false, "social organization does not match this workspace")

// withSocialTenantViewer attaches or enriches a TenantViewer with the resolved
// social organization ID (goOrganizationId from social_tenant_binding).
// Existing SystemViewer contexts are preserved unchanged.
func withSocialTenantViewer(ctx context.Context, socialOrgID string) context.Context {
	v, ok := tenantctx.FromContext(ctx)
	if ok && v.IsSystem() {
		return ctx
	}
	if ok && v.IsTenant() {
		return tenantctx.WithSocialOrganizationID(ctx, socialOrgID)
	}
	return tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{
		SocialOrganizationID: socialOrgID,
		ActorKind:            tenantctx.ActorKindService,
		Source:               "socialconnect",
	})
}

// showsHidden reports whether organization belongs to a workspace exempt from
// HIDDEN_PROVIDERS. A failed lookup keeps the provider hidden.
func (c *Connector) showsHidden(ctx context.Context, organization string) bool {
	workspaces := c.manager.HiddenProviderWorkspaces()
	if len(workspaces) == 0 {
		return false
	}
	if batch, ok := c.tenants.(interface {
		HasWorkspaceOrganization(ctx context.Context, workspaces []string, organization string) (bool, error)
	}); ok {
		matched, err := batch.HasWorkspaceOrganization(ctx, workspaces, organization)
		return err == nil && matched
	}
	for _, workspace := range workspaces {
		if bound, err := c.tenants.WorkspaceOrganization(ctx, workspace); err == nil && bound == organization {
			return true
		}
	}
	return false
}

// organization is the public API's API-key check: the reference's binding
// must name the expected organization.
func (c *Connector) organization(ctx context.Context, secretReference, expected string) (string, error) {
	organization, err := c.tenants.Organization(ctx, secretReference)
	if err != nil || organization == "" || organization != expected {
		return "", errMismatch
	}
	return organization, nil
}

// stateOrganization is the organization a begin stored for state; it must
// belong to the tenant whose OAuth attempt owns state.
func (c *Connector) stateOrganization(ctx context.Context, state string) (*ent.Organization, error) {
	stored, _, err := c.store.Get(ctx, "organization:"+state)
	if err != nil {
		return nil, err
	}
	expected, err := c.tenants.StateOrganization(ctx, state)
	if err != nil || stored == "" || stored != expected {
		return nil, errMismatch
	}
	org, err := c.organizations.GetOrgByID(withSocialTenantViewer(ctx, stored), stored)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, errors.New("organization not found")
	}
	return org, nil
}

// startAuthorization stores a single-use attempt and returns only its public fields.
func (c *Connector) startAuthorization(ctx context.Context, organization, name, refresh, instance, handle string) (*integrations.GenerateAuthURLResponse, error) {
	if err := credentialcipher.ValidateKey(); err != nil {
		return nil, socialapi.NewError(http.StatusServiceUnavailable, false, "social credential storage is unavailable")
	}
	if !slices.Contains(c.manager.GetAllowedSocialsIntegrations(), name) {
		return nil, socialapi.NewError(http.StatusBadRequest, false, "integration not allowed")
	}
	// A provider migrated via MIGRATE_PROVIDERS reconnects through its target.
	target := name
	if refresh != "" {
		if migrateTo := c.manager.GetMigrationTarget(name); migrateTo != "" {
			target = migrateTo
		}
	}
	if status, managed := c.manager.ConnectionStatus(target, c.showsHidden(ctx, organization)); managed && status != "available" {
		return nil, socialapi.NewError(http.StatusServiceUnavailable, false, "this social connection is not available")
	}
	provider := c.manager.GetSocialIntegration(target)
	if provider == nil {
		return nil, socialapi.NewError(http.StatusBadRequest, false, "integration not allowed")
	}
	var client *integrations.ClientInformation
	if external, ok := provider.(integrations.ExternalURLer); ok {
		origin, err := instances.Origin(instance)
		if err != nil {
			return nil, socialapi.NewError(http.StatusBadRequest, false, instances.ErrInvalidOrigin.Error())
		}
		if client, err = external.ExternalURL(ctx, origin); err != nil {
			return nil, err
		}
		if client == nil || client.ClientID == "" || client.ClientSecret == "" {
			return nil, errors.New("instance registration did not return credentials")
		}
		client.InstanceURL = origin
	} else if instance != "" {
		return nil, socialapi.NewError(http.StatusBadRequest, false, "this integration does not accept an instance server")
	}
	var generated *integrations.GenerateAuthURLResponse
	var err error
	if handle != "" {
		blue, ok := provider.(interface {
			GenerateBlueskyOAuth(context.Context, string) (*integrations.GenerateAuthURLResponse, error)
		})
		if !ok || target != "bluesky" {
			return nil, errors.New("this integration does not accept a Bluesky handle")
		}
		generated, err = blue.GenerateBlueskyOAuth(ctx, handle)
	} else {
		generated, err = provider.GenerateAuthURL(ctx, client)
	}
	if err != nil {
		return nil, err
	}
	if generated == nil || generated.State == "" || generated.CodeVerifier == "" || generated.URL == "" {
		return nil, errors.New("provider returned incomplete authorization state")
	}
	values := [][2]string{}
	if client != nil {
		data, err := json.Marshal(client)
		if err != nil {
			return nil, err
		}
		sealed, err := credentialcipher.Seal(string(data), "oauth-external:"+generated.State)
		if err != nil {
			return nil, err
		}
		values = append(values, [2]string{"external:", sealed})
	}
	if refresh != "" {
		values = append(values, [2]string{"refresh:", refresh})
	}
	values = append(values, [2]string{"organization:", organization}, [2]string{"connection-provider:", target},
		[2]string{"login:", generated.CodeVerifier})
	entries := make([][2]string, len(values))
	for i, value := range values {
		entries[i] = [2]string{value[0] + generated.State, value[1]}
	}
	if batch, ok := c.store.(interface {
		SetMany(context.Context, [][2]string, time.Duration) error
	}); ok {
		if err := batch.SetMany(ctx, entries, time.Hour); err != nil {
			return nil, err
		}
	} else {
		for _, entry := range entries {
			if err := c.store.Set(ctx, entry[0], entry[1], time.Hour); err != nil {
				return nil, err
			}
		}
	}
	return &integrations.GenerateAuthURLResponse{URL: generated.URL, State: generated.State}, nil
}

// BeginOAuth returns the provider's authorization URL.
func (c *Connector) BeginOAuth(ctx context.Context, input socialapi.BeginOAuthInput) (string, error) {
	organization, err := c.organization(ctx, input.SecretReference, input.ExpectedGoOrganizationID)
	if err != nil {
		return "", err
	}
	start, err := c.startAuthorization(ctx, organization, input.Provider, "", input.InstanceOrigin, "")
	if err != nil {
		return "", err
	}
	return start.URL, nil
}

// BeginBluesky returns an opaque one-use credential state. A reconnect must
// keep the original account's native identity.
func (c *Connector) BeginBluesky(ctx context.Context, input socialapi.BeginBlueskyInput) (string, error) {
	start, err := c.beginBluesky(ctx, input, "")
	if err != nil {
		return "", err
	}
	return start.State, nil
}

// BeginBlueskyOAuth uses the same tenant and reconnect checks as an app password.
func (c *Connector) BeginBlueskyOAuth(ctx context.Context, input socialapi.BeginBlueskyInput, handle string) (string, string, error) {
	normalized, err := socialidentity.BlueskyHandle(handle)
	if err != nil {
		return "", "", err
	}
	start, err := c.beginBluesky(ctx, input, normalized)
	if err != nil {
		return "", "", err
	}
	return start.State, start.URL, nil
}

func (c *Connector) beginBluesky(ctx context.Context, input socialapi.BeginBlueskyInput, handle string) (*integrations.GenerateAuthURLResponse, error) {
	organization, err := c.organization(ctx, input.SecretReference, input.ExpectedGoOrganizationID)
	if err != nil {
		return nil, err
	}
	refresh := ""
	if input.ExpectedDestinationID != "" {
		account, err := c.identity(withSocialTenantViewer(ctx, organization), organization, input.ExpectedDestinationID)
		if err != nil {
			return nil, err
		}
		if account.ID != input.ExpectedDestinationID || account.Provider != "bluesky" || !socialidentity.BlueskyDID(account.NativeID) {
			return nil, socialapi.NewError(http.StatusConflict, false, "the original Bluesky account could not be verified")
		}
		refresh = account.NativeID
	}
	return c.startAuthorization(ctx, organization, "bluesky", refresh, "", handle)
}

// ExchangeBlueskyOAuth consumes the one-use verifier before the token request.
func (c *Connector) ExchangeBlueskyOAuth(ctx context.Context, state, issuer, code string) (socialapi.OAuthExchange, error) {
	data, err := json.Marshal(map[string]string{"iss": issuer, "code": code, "state": state})
	if err != nil {
		return socialapi.OAuthExchange{}, err
	}
	return c.ExchangeOAuth(ctx, "bluesky", string(data), state)
}

// ExchangeBluesky connects a Bluesky account with its app password.
func (c *Connector) ExchangeBluesky(ctx context.Context, state, handle, password string) (socialapi.OAuthExchange, error) {
	data, err := json.Marshal(map[string]string{"identifier": handle, "password": password})
	if err != nil {
		return socialapi.OAuthExchange{}, err
	}
	return c.ExchangeOAuth(ctx, "bluesky", base64.StdEncoding.EncodeToString(data), state)
}

var errExpired = socialapi.NewError(http.StatusBadRequest, false, "This connection link expired or was already used, please connect the channel again")

func scopes(message string) error { return socialapi.NewError(http.StatusConflict, false, message) }

// ExchangeOAuth is POST /integrations/social-connect/:integration: it
// consumes the attempt's state and saves the connected account.
func (c *Connector) ExchangeOAuth(ctx context.Context, name, code, state string) (socialapi.OAuthExchange, error) {
	fail := socialapi.OAuthExchange{}
	if !slices.Contains(c.manager.GetAllowedSocialsIntegrations(), name) {
		return fail, socialapi.NewError(http.StatusBadRequest, false, "integration not allowed")
	}
	if err := credentialcipher.ValidateKey(); err != nil {
		return fail, err
	}
	provider := c.manager.GetSocialIntegration(name)
	_, hasCustomFields := provider.(integrations.CustomFielder)
	_, isExternal := provider.(integrations.ExternalURLer)
	info := provider.Info()

	bound, _, err := c.store.Get(ctx, "connection-provider:"+state)
	if err != nil {
		return fail, err
	}
	if bound != name {
		return fail, errExpired
	}
	org, err := c.stateOrganization(ctx, state)
	if err != nil {
		return fail, err
	}
	ctx = withSocialTenantViewer(ctx, org.ID)
	// Consume before touching any provider or per-attempt credential state.
	codeVerifier, _, err := c.store.Take(ctx, "login:"+state)
	if err != nil {
		return fail, err
	}
	if codeVerifier == "" {
		return fail, errExpired
	}
	details := ""
	if isExternal {
		if details, _, err = c.store.Take(ctx, "external:"+state); err != nil {
			return fail, err
		}
		if details, err = credentialcipher.Open(details, "oauth-external:"+state); err != nil {
			return fail, err
		}
	}
	refresh, _, err := c.store.Take(ctx, "refresh:"+state)
	if err != nil {
		return fail, err
	}

	auth := authenticate(ctx, name, provider, code, codeVerifier, details, refresh)
	if auth.Error != "" {
		return fail, scopes(auth.Error)
	}
	if auth.ID == "" {
		return fail, scopes("Invalid API key")
	}
	if auth.CredentialDetails != nil && refresh != "" && auth.ID != refresh {
		return fail, scopes("Choose the same account already connected to this social set.")
	}

	// A provider with a destination step lists them before anything is saved:
	// with none, nothing is connected, rather than an account that cannot post.
	var pages []socialapi.OAuthPage
	if info.IsBetweenSteps && refresh == "" {
		if pages, err = destinationPages(ctx, provider, name, auth.AccessToken); err != nil {
			return fail, err
		}
	}

	validName := auth.Name
	if validName == "" {
		if auth.Username != "" {
			validName = strings.Split(auth.Username, ".")[0]
		} else {
			id := []rune(auth.ID)
			validName = "Channel_" + string(id[:min(len(id), 8)])
		}
	}

	if os.Getenv("STRIPE_PUBLISHABLE_KEY") != "" && org.IsTrailing {
		previous, err := c.integrations.CheckPreviousConnections(ctx, org.ID, auth.ID)
		if err != nil {
			return fail, err
		}
		if previous {
			return fail, socialapi.NewError(http.StatusPreconditionFailed, false, "this account was connected before")
		}
	}

	migrationAuth := integrations.AuthTokenDetails{ID: auth.ID, Username: auth.Username}
	if refresh != "" && auth.ID != refresh {
		// A reconnect returning another id is the wrong account or a channel
		// migrating provider (MIGRATE_PROVIDERS); this runs after every check
		// that can reject the connect.
		if _, err := c.integrations.MigrateIntegration(ctx, org.ID, refresh, name, migrationAuth); err != nil {
			return fail, err
		}
	} else if refresh == "" {
		if _, err := c.integrations.MigrateIntegrationOnConnect(ctx, org.ID, name, migrationAuth); err != nil {
			return fail, err
		}
	}

	customInstanceDetails := ""
	switch {
	case auth.CredentialDetails != nil:
		customInstanceDetails, err = credentialcipher.Seal(*auth.CredentialDetails, "custom-instance")
	case details != "":
		customInstanceDetails, err = credentialcipher.Seal(details, "custom-instance")
	case hasCustomFields, info.IsChromeExtension:
		// The product's only credential form is Bluesky's standard base64.
		var decoded []byte
		if decoded, err = base64.StdEncoding.DecodeString(code); err == nil {
			customInstanceDetails, err = credentialcipher.Seal(string(decoded), "custom-instance")
		}
	}
	if err != nil {
		return fail, err
	}

	params := integration.CreateOrUpdateIntegrationParams{
		Verification:          auth.Verification,
		AdditionalSettings:    auth.AdditionalSettings,
		OneTimeToken:          info.OneTimeToken,
		Org:                   org.ID,
		Name:                  strings.TrimSpace(validName),
		Picture:               auth.Picture,
		Type:                  "social",
		InternalID:            auth.ID,
		Provider:              name,
		Token:                 auth.AccessToken,
		RefreshToken:          auth.RefreshToken,
		Username:              &auth.Username,
		IsBetweenSteps:        refresh == "" && info.IsBetweenSteps,
		CustomInstanceDetails: customInstanceDetails,
	}
	if auth.NonExpiring {
		zero := int64(0)
		params.ExpiresIn = &zero
	} else if auth.ExpiresIn != 0 {
		params.ExpiresIn = &auth.ExpiresIn
	}
	created, err := c.integrations.CreateOrUpdateIntegration(ctx, params)
	if err != nil {
		return fail, err
	}
	// The social refreshTokenWorkflow is not started: token refresh moves to a
	// product-worker job.

	result := socialapi.OAuthExchange{ID: created.ID, Pages: pages}
	return result, nil
}

// destinationPages lists the pages, channels or companies a provider's account
// can post as. An account with none cannot be connected.
func destinationPages(ctx context.Context, provider integrations.Provider, name, token string) ([]socialapi.OAuthPage, error) {
	fetch := provider.Functions()["pages"]
	if fetch == nil {
		fetch = provider.Functions()["companies"]
	}
	if fetch == nil {
		return nil, nil
	}
	loaded, err := fetch(ctx, token, nil, "", nil)
	if err != nil {
		return nil, socialapi.NewError(http.StatusBadGateway, false, "provider account discovery failed")
	}
	var pages []socialapi.OAuthPage
	if data, err := json.Marshal(loaded); err != nil || json.Unmarshal(data, &pages) != nil {
		return nil, socialapi.NewError(http.StatusBadGateway, false, "social adapter returned invalid pages")
	}
	if len(pages) == 0 {
		return nil, socialapi.NewError(http.StatusConflict, false, "no eligible account was found for this provider")
	}
	if name == "linkedin-page" || name == "youtube" || name == "facebook" || name == "gmb" {
		for i := range pages {
			pages[i].PageID = pages[i].ID
		}
	}
	return pages, nil
}

// authenticate resolves the provider's tokens, folding every failure into
// AuthTokenDetails.Error.
func authenticate(ctx context.Context, name string, provider integrations.Provider, code, codeVerifier, details, refresh string) integrations.AuthTokenDetails {
	failed := func(message string) integrations.AuthTokenDetails {
		return integrations.AuthTokenDetails{Error: message, AdditionalSettings: []integrations.AdditionalSetting{}}
	}
	var client *integrations.ClientInformation
	if details != "" {
		if err := json.Unmarshal([]byte(details), &client); err != nil {
			slog.Error("Authentication failed for "+name+":", "error", err)
			return failed("Authentication failed")
		}
	}
	auth, err := provider.Authenticate(ctx, integrations.AuthenticateParams{Code: code, CodeVerifier: codeVerifier}, client)
	if err != nil {
		var message integrations.AuthMessage
		if errors.As(err, &message) {
			return failed(string(message))
		}
		var scopes *integrations.NotEnoughScopes
		if errors.As(err, &scopes) {
			return failed(scopes.Message)
		}
		slog.Error("Authentication failed for "+name+":", "error", err)
		return failed("Authentication failed")
	}
	if auth == nil {
		return failed("Authentication failed")
	}
	if reconnector, ok := provider.(integrations.Reconnector); ok && refresh != "" {
		newAuth, err := reconnector.ReConnect(ctx, auth.ID, refresh, auth.AccessToken)
		if err != nil {
			return failed(temporalx.FailureMessage(err))
		}
		// Keep the fresh refresh token and expiration from the new authentication.
		merged := integrations.AuthTokenDetails{}
		if newAuth != nil {
			merged = *newAuth
		}
		merged.RefreshToken = auth.RefreshToken
		merged.ExpiresIn = auth.ExpiresIn
		return merged
	}
	return *auth
}

// SelectInstagramPage is POST /integrations/public/provider/:id/connect.
func (c *Connector) SelectInstagramPage(ctx context.Context, integrationID, accountID, pageID, state string) error {
	org, err := c.stateOrganization(ctx, state)
	if err != nil {
		return err
	}
	ctx = withSocialTenantViewer(ctx, org.ID)
	data, err := json.Marshal(map[string]string{"id": accountID, "page": pageID, "pageId": pageID, "state": state})
	if err != nil {
		return err
	}
	result, err := c.integrations.SaveProviderPage(ctx, org.ID, integrationID, data)
	if err != nil {
		return err
	}
	if result == nil || !result.Success {
		return socialapi.NewError(http.StatusBadGateway, false, "social adapter did not connect the page")
	}
	return nil
}

// identity is GET integrations/:id/identity.
func (c *Connector) identity(ctx context.Context, organization, id string) (*socialidentity.Connection, error) {
	in, err := c.integrations.GetIntegrationByID(ctx, organization, id)
	if err != nil {
		return nil, err
	}
	if in == nil {
		return nil, socialapi.NewError(http.StatusNotFound, false, "Integration not found")
	}
	value := &socialidentity.Connection{ID: in.ID, Provider: in.ProviderIdentifier, NativeID: in.InternalID, Name: in.Name,
		Active:     in.DeletedAt == nil && !in.Disabled && !in.RefreshNeeded && !in.InBetweenSteps && (in.TokenExpiration == nil || in.TokenExpiration.After(time.Now())),
		VerifiedAt: in.IdentityVerifiedAt}
	if in.Profile != nil {
		value.Handle = *in.Profile
	}
	if in.Picture != nil {
		value.AvatarURL = *in.Picture
	}
	if in.VerifiedAccountKey != nil && in.VerifiedAccountKind != nil && in.VerifiedCapabilities != nil {
		proof := &socialidentity.Verification{AccountKey: *in.VerifiedAccountKey, AccountKind: *in.VerifiedAccountKind, GrantedScopes: in.VerifiedScopes, Capabilities: *in.VerifiedCapabilities}
		if proof.Validate(in.ProviderIdentifier, in.InternalID) == nil {
			value.Verification = proof
		}
	}
	return value, nil
}

func (c *Connector) verifiedIdentity(ctx context.Context, input socialapi.VerifyDestinationInput, provider string) (*socialidentity.Connection, error) {
	organization, err := c.organization(ctx, input.SecretReference, input.ExpectedGoOrganizationID)
	if err != nil {
		return nil, err
	}
	account, err := c.identity(withSocialTenantViewer(ctx, organization), organization, input.DestinationID)
	if err != nil {
		return nil, err
	}
	if account.Validate(provider, input.DestinationID) != nil {
		return nil, socialapi.NewError(http.StatusConflict, false, "account identity, grant or capabilities could not be verified")
	}
	return account, nil
}

// VerifyX reads the X account's native identity and observed OAuth grant.
func (c *Connector) VerifyX(ctx context.Context, input socialapi.VerifyDestinationInput) (*socialidentity.Connection, error) {
	if input.Platform != "x" || input.DestinationID == "" {
		return nil, socialapi.NewError(http.StatusConflict, false, "invalid X destination")
	}
	return c.verifiedIdentity(ctx, input, "x")
}

// VerifyBluesky reads the Bluesky account's native identity and publishing facts.
func (c *Connector) VerifyBluesky(ctx context.Context, input socialapi.VerifyDestinationInput) (*socialidentity.Connection, error) {
	if input.Platform != "bluesky" {
		return nil, socialapi.NewError(http.StatusConflict, false, "invalid Bluesky destination")
	}
	return c.verifiedIdentity(ctx, input, "bluesky")
}

// VerifyDestination requires an enabled integration of this platform in the
// tenant's organization.
func (c *Connector) VerifyDestination(ctx context.Context, input socialapi.VerifyDestinationInput) error {
	if input.Platform == "x" {
		_, err := c.VerifyX(ctx, input)
		return err
	}
	organization, err := c.organization(ctx, input.SecretReference, input.ExpectedGoOrganizationID)
	if err != nil {
		return err
	}
	found, err := c.integrations.HasActiveIntegration(withSocialTenantViewer(ctx, organization), organization, input.DestinationID, input.Platform)
	if err != nil {
		return err
	}
	if found {
		return nil
	}
	return socialapi.NewError(http.StatusNotFound, false, "Social destination was not found")
}

// Profiles reads every destination's name, handle and picture, by id.
func (c *Connector) Profiles(ctx context.Context, secretReference string) (map[string]socialapi.DestinationProfile, error) {
	organization, err := c.tenants.Organization(ctx, secretReference)
	if err != nil || organization == "" {
		return nil, errMismatch
	}
	list, err := c.integrations.GetIntegrationProfiles(withSocialTenantViewer(ctx, organization), organization)
	if err != nil {
		return nil, err
	}
	profiles := make(map[string]socialapi.DestinationProfile, len(list))
	for _, in := range list {
		profile := socialapi.DestinationProfile{Name: in.Name}
		if in.CustomName != nil && *in.CustomName != "" {
			profile.Name = *in.CustomName
		}
		// Only an absolute https picture can be shown; uploads paths are the social API's own.
		if in.Picture != nil && strings.HasPrefix(*in.Picture, "https://") {
			profile.AvatarURL = *in.Picture
		}
		if in.Profile != nil {
			profile.Handle = strings.TrimPrefix(*in.Profile, "@")
		}
		profiles[in.ID] = profile
	}
	return profiles, nil
}

// ConnectionAvailability reports which providers can be connected, after
// checking the reference belongs to organization.
func (c *Connector) ConnectionAvailability(ctx context.Context, organization, reference string) (*socialidentity.ConnectionAvailability, error) {
	if _, err := c.organization(ctx, reference, organization); err != nil {
		return nil, err
	}
	result := c.manager.ConnectionAvailability(c.showsHidden(ctx, organization))
	if result.Validate() != nil {
		return nil, socialapi.NewError(http.StatusBadGateway, false, "social connection availability could not be verified")
	}
	return &result, nil
}
