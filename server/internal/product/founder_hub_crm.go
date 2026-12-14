package product

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

type FounderHubCRMProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type FounderHubCRMConnection struct {
	IntegrationID string `json:"integration_id"`
	ConnectionID  string `json:"connection_id"`
	Status        string `json:"status,omitempty"`
	Provider      string `json:"provider,omitempty"`
}

type FounderHubCRMConnectSession struct {
	Token        string    `json:"token"`
	ExpiresAt    time.Time `json:"expires_at"`
	APIURL       string    `json:"api_url"`
	ConnectURL   string    `json:"connect_url"`
	Mode         string    `json:"mode"`
	ConnectionID string    `json:"connection_id,omitempty"`
}

type FounderHubCRMConnectInput struct {
	Provider     string `json:"provider"`
	Mode         string `json:"mode"`
	ConnectionID string `json:"connection_id,omitempty"`
}

type FounderHubCRMRegisterInput struct {
	Provider     string `json:"provider"`
	ConnectionID string `json:"connection_id"`
}

var founderHubCRMProviders = []FounderHubCRMProvider{
	{ID: "hubspot", Name: "HubSpot"},
	{ID: "attio", Name: "Attio"},
	{ID: "salesforce", Name: "Salesforce"},
	{ID: "pipedrive", Name: "Pipedrive"},
	{ID: "close", Name: "Close"},
}

type FounderHubNangoClient struct {
	base       string
	connectURL string
	key        string
	http       *http.Client
}

func NewFounderHubNangoClient(apiKey, apiBase, connectURL string) *FounderHubNangoClient {
	if apiBase == "" {
		apiBase = "https://api.nango.dev"
	}
	if connectURL == "" {
		connectURL = "https://connect.nango.dev"
	}
	return &FounderHubNangoClient{base: strings.TrimRight(apiBase, "/"), connectURL: strings.TrimRight(connectURL, "/"), key: apiKey, http: &http.Client{Timeout: 12 * time.Second}}
}

func (c *Configuration) WithFounderHubNango(client *FounderHubNangoClient) *Configuration {
	c.founderHubNango = client
	return c
}

func FounderHubCRMProviders() []FounderHubCRMProvider {
	return append([]FounderHubCRMProvider(nil), founderHubCRMProviders...)
}

func (c *Configuration) FounderHubCRMConfigured() bool { return c.founderHubNango != nil }

func validFounderHubCRMProvider(id string) bool {
	for _, provider := range founderHubCRMProviders {
		if provider.ID == id {
			return true
		}
	}
	return false
}

func (c *Configuration) founderHubCRMUser(ctx context.Context, actor Actor) (*FounderHubProfile, *string, error) {
	if !actor.IsSession() {
		return nil, nil, publishing.ErrForbidden
	}
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return nil, nil, err
	}
	profile, err := c.GetFounderHubProfile(ctx, actor.UserID)
	if err != nil {
		return nil, nil, err
	}
	if actor.OrganizationID != "" {
		for _, ws := range profile.Workspaces {
			if ws.OrganizationID == actor.OrganizationID {
				wsID := ws.WorkspaceID.String()
				return profile, &wsID, nil
			}
		}
		return nil, nil, publishing.ErrForbidden
	}
	return profile, nil, nil
}

func (c *Configuration) founderHubCRMRequireManage(profile *FounderHubProfile, workspaceID *string) error {
	if workspaceID == nil {
		return nil
	}
	for _, ws := range profile.Workspaces {
		if ws.WorkspaceID.String() == *workspaceID {
			if slices.Contains(ws.Permissions, "connection:manage") {
				return nil
			}
			return publishing.ErrForbidden
		}
	}
	return publishing.ErrForbidden
}

func (c *Configuration) ListFounderHubCRMConnections(ctx context.Context, actor Actor) ([]FounderHubCRMConnection, error) {
	ctx = ensureActorViewer(ctx, actor)
	profile, _, err := c.founderHubCRMUser(ctx, actor)
	if err != nil {
		return nil, err
	}
	if c.founderHubNango == nil {
		return []FounderHubCRMConnection{}, nil
	}
	return c.founderHubNango.listConnections(ctx, profile.AccountUserID.String())
}

func (c *Configuration) CreateFounderHubCRMConnectSession(ctx context.Context, actor Actor, input FounderHubCRMConnectInput) (*FounderHubCRMConnectSession, error) {
	ctx = ensureActorViewer(ctx, actor)
	if c.founderHubNango == nil {
		return nil, ErrStorageUnavailable
	}
	if !validFounderHubCRMProvider(input.Provider) || (input.Mode != "connect" && input.Mode != "reconnect") || (input.Mode == "reconnect" && (input.ConnectionID == "" || len(input.ConnectionID) > 200)) || (input.Mode == "connect" && input.ConnectionID != "") {
		return nil, ErrInvalidInput
	}
	profile, workspaceID, err := c.founderHubCRMUser(ctx, actor)
	if err != nil {
		return nil, err
	}
	if err := c.founderHubCRMRequireManage(profile, workspaceID); err != nil {
		return nil, err
	}
	userID := profile.AccountUserID.String()
	if input.Mode == "reconnect" {
		connection, err := c.founderHubNango.getConnection(ctx, userID, workspaceID, input.Provider, input.ConnectionID)
		if err != nil {
			return nil, err
		}
		if connection == nil {
			return nil, publishing.ErrForbidden
		}
	}
	email := ""
	if profile.User != nil {
		email = profile.User.Email
	}
	return c.founderHubNango.createSession(ctx, userID, email, workspaceID, input)
}

func (c *Configuration) DeleteFounderHubCRMConnection(ctx context.Context, actor Actor, provider, connectionID string) error {
	ctx = ensureActorViewer(ctx, actor)
	if c.founderHubNango == nil {
		return ErrStorageUnavailable
	}
	if !validFounderHubCRMProvider(provider) || connectionID == "" || len(connectionID) > 200 {
		return ErrInvalidInput
	}
	profile, workspaceID, err := c.founderHubCRMUser(ctx, actor)
	if err != nil {
		return err
	}
	if err := c.founderHubCRMRequireManage(profile, workspaceID); err != nil {
		return err
	}
	connection, err := c.founderHubNango.getConnection(ctx, profile.AccountUserID.String(), workspaceID, provider, connectionID)
	if err != nil {
		return err
	}
	if connection != nil {
		if err := c.founderHubNango.deleteConnection(ctx, provider, connectionID); err != nil {
			var responseError nangoResponseError
			if !errors.As(err, &responseError) || responseError.status != http.StatusNotFound {
				return err
			}
		}
	}
	return c.deleteFounderHubCRMConnectionRow(ctx, profile.AccountUserID.String(), workspaceID, provider, connectionID)
}

func (c *Configuration) RegisterFounderHubCRMConnection(ctx context.Context, actor Actor, input FounderHubCRMRegisterInput) error {
	ctx = ensureActorViewer(ctx, actor)
	if c.founderHubNango == nil || c.founderHubClient == nil {
		return ErrStorageUnavailable
	}
	if !validFounderHubCRMProvider(input.Provider) || input.ConnectionID == "" || len(input.ConnectionID) > 200 {
		return ErrInvalidInput
	}
	profile, workspaceID, err := c.founderHubCRMUser(ctx, actor)
	if err != nil {
		return err
	}
	if err := c.founderHubCRMRequireManage(profile, workspaceID); err != nil {
		return err
	}
	connection, err := c.founderHubNango.getConnection(ctx, profile.AccountUserID.String(), workspaceID, input.Provider, input.ConnectionID)
	if err != nil {
		return err
	}
	if connection == nil {
		return publishing.ErrForbidden
	}
	if connection.Status != "connected" {
		return publishing.ErrConflict
	}
	if err := c.founderHubClient.UpsertNangoConnection(ctx, hubclient.UpsertNangoConnectionRequest{
		AccountUserID: profile.AccountUserID.String(),
		WorkspaceID:   workspaceID,
		IntegrationID: input.Provider,
		ConnectionID:  input.ConnectionID,
		Provider:      connection.Provider,
	}); err != nil {
		return mapHubClientError(err)
	}
	return nil
}

func (c *Configuration) deleteFounderHubCRMConnectionRow(ctx context.Context, accountUserID string, workspaceID *string, provider, connectionID string) error {
	if c.founderHubClient == nil {
		return ErrStorageUnavailable
	}
	if err := c.founderHubClient.DeleteNangoConnection(ctx, hubclient.DeleteNangoConnectionRequest{
		AccountUserID: accountUserID,
		WorkspaceID:   workspaceID,
		IntegrationID: provider,
		ConnectionID:  connectionID,
	}); err != nil {
		return mapHubClientError(err)
	}
	return nil
}

type nangoEnvelope[T any] struct {
	Data T `json:"data"`
}

type nangoResponseError struct {
	status int
}

func (e nangoResponseError) Error() string {
	return fmt.Sprintf("Nango request failed with status %d", e.status)
}

type nangoConnection struct {
	ProviderConfigKey string `json:"provider_config_key"`
	Provider          string `json:"provider"`
	ConnectionID      string `json:"connection_id"`
	EndUser           *struct {
		ID   string            `json:"id"`
		Tags map[string]string `json:"tags"`
	} `json:"end_user"`
	Organization *struct {
		ID string `json:"id"`
	} `json:"organization"`
	Tags   map[string]string `json:"tags"`
	Errors []struct {
		Type string `json:"type"`
	} `json:"errors"`
}

func (item nangoConnection) endUserID() string {
	if item.EndUser != nil && item.EndUser.ID != "" {
		return item.EndUser.ID
	}
	return item.Tags["end_user_id"]
}

func (item nangoConnection) organizationID() string {
	if item.Organization != nil && strings.TrimSpace(item.Organization.ID) != "" {
		return strings.TrimSpace(item.Organization.ID)
	}
	for _, tags := range []map[string]string{
		func() map[string]string {
			if item.EndUser != nil {
				return item.EndUser.Tags
			}
			return nil
		}(),
		item.Tags,
	} {
		for _, key := range []string{"end_user_organization_id", "organization_id", "organizationId"} {
			if v := strings.TrimSpace(tags[key]); v != "" {
				return v
			}
		}
	}
	return ""
}

func (c *FounderHubNangoClient) getConnection(ctx context.Context, userID string, workspaceID *string, provider, connectionID string) (*FounderHubCRMConnection, error) {
	endpoint, err := url.Parse(c.base + "/connections/" + url.PathEscape(connectionID))
	if err != nil {
		return nil, err
	}
	query := endpoint.Query()
	query.Set("provider_config_key", provider)
	endpoint.RawQuery = query.Encode()
	var wrapped struct {
		Data *nangoConnection `json:"data"`
		nangoConnection
	}
	if err := c.request(ctx, http.MethodGet, endpoint.String(), nil, &wrapped); err != nil {
		var responseError nangoResponseError
		if errors.As(err, &responseError) && responseError.status == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	item := wrapped.nangoConnection
	if wrapped.Data != nil {
		item = *wrapped.Data
	}
	if item.ConnectionID != connectionID || item.ProviderConfigKey != provider {
		return nil, publishing.ErrForbidden
	}
	if workspaceID != nil && *workspaceID != "" {
		orgTag := item.organizationID()
		// Authorize workspace-managed connections by workspace org tag so any workspace
		// admin with connection:manage can reconnect/delete; also tolerate legacy personal-tagged
		// connections owned by the same user during migration.
		if orgTag != "" {
			if orgTag != *workspaceID {
				return nil, publishing.ErrForbidden
			}
		} else if item.endUserID() != userID {
			return nil, publishing.ErrForbidden
		}
	} else if item.organizationID() != "" || item.endUserID() != userID {
		return nil, publishing.ErrForbidden
	}
	status := "connected"
	if len(item.Errors) > 0 {
		status = "reconnect_required"
	}
	return &FounderHubCRMConnection{IntegrationID: item.ProviderConfigKey, ConnectionID: item.ConnectionID, Status: status, Provider: item.Provider}, nil
}

type nangoConnectionsResponse struct {
	Connections []nangoConnection `json:"connections"`
}

func (c *FounderHubNangoClient) listConnections(ctx context.Context, userID string) ([]FounderHubCRMConnection, error) {
	endpoint, err := url.Parse(c.base + "/connections")
	if err != nil {
		return nil, err
	}
	query := endpoint.Query()
	query.Set("endUserId", userID)
	query.Set("limit", "100")
	endpoint.RawQuery = query.Encode()
	var wrapped nangoConnectionsResponse
	if err := c.request(ctx, http.MethodGet, endpoint.String(), nil, &wrapped); err != nil {
		return nil, err
	}
	if wrapped.Connections == nil {
		return nil, errors.New("Nango response omitted the connections list")
	}
	connections := make([]FounderHubCRMConnection, 0, len(wrapped.Connections))
	for _, item := range wrapped.Connections {
		if item.organizationID() != "" || item.endUserID() != userID || !validFounderHubCRMProvider(item.ProviderConfigKey) || item.ConnectionID == "" {
			continue
		}
		status := "connected"
		if len(item.Errors) > 0 {
			status = "reconnect_required"
		}
		connections = append(connections, FounderHubCRMConnection{IntegrationID: item.ProviderConfigKey, ConnectionID: item.ConnectionID, Status: status, Provider: item.Provider})
	}
	return connections, nil
}

func (c *FounderHubNangoClient) createSession(ctx context.Context, userID, email string, workspaceID *string, input FounderHubCRMConnectInput) (*FounderHubCRMConnectSession, error) {
	endpoint := c.base + "/connect/sessions"
	path := endpoint
	payload := map[string]any{}
	if input.Mode == "reconnect" {
		path = c.base + "/connect/sessions/reconnect"
		payload = map[string]any{"connection_id": input.ConnectionID, "integration_id": input.Provider}
	} else {
		tags := map[string]string{"end_user_id": userID}
		endUser := map[string]any{"id": userID, "email": email, "tags": tags}
		payload = map[string]any{
			"end_user":             endUser,
			"allowed_integrations": []string{input.Provider},
		}
		if workspaceID != nil && *workspaceID != "" {
			tags["end_user_organization_id"] = *workspaceID
			payload["organization"] = map[string]any{"id": *workspaceID}
		}
	}
	var wrapped nangoEnvelope[FounderHubCRMConnectSession]
	if err := c.request(ctx, http.MethodPost, path, payload, &wrapped); err != nil {
		return nil, err
	}
	wrapped.Data.Mode = input.Mode
	wrapped.Data.APIURL = c.base
	wrapped.Data.ConnectURL = c.connectURL
	if input.Mode == "reconnect" {
		wrapped.Data.ConnectionID = input.ConnectionID
	}
	if wrapped.Data.Token == "" || wrapped.Data.ExpiresAt.IsZero() {
		return nil, errors.New("Nango returned an incomplete connect session")
	}
	return &wrapped.Data, nil
}

func (c *FounderHubNangoClient) deleteConnection(ctx context.Context, provider, connectionID string) error {
	endpoint := c.base + "/connections/" + url.PathEscape(connectionID) + "?provider_config_key=" + url.QueryEscape(provider)
	return c.request(ctx, http.MethodDelete, endpoint, nil, nil)
}

func (c *FounderHubNangoClient) request(ctx context.Context, method, endpoint string, input, output any) error {
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.key)
	request.Header.Set("Accept", "application/json")
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("Nango request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nangoResponseError{status: response.StatusCode}
	}
	if output == nil {
		return nil
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 1<<20))
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("decode Nango response: %w", err)
	}
	return nil
}
