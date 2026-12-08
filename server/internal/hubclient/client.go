// Package hubclient speaks to Shots Founder Hub's authenticated `/internal/*`
// HTTP API so Shots never opens direct SQL connections into `founder_hub.*`.
package hubclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	// ServiceTokenHeader authenticates Shots -> Founder Hub internal calls.
	ServiceTokenHeader = "x-hub-internal-service"
	maxResponseBytes   = 2 << 20
)

var (
	ErrUnavailable = errors.New("founder hub internal api unavailable")
	ErrForbidden   = errors.New("founder hub internal action forbidden")
	ErrInvalid     = errors.New("founder hub internal request invalid")
	ErrConflict    = errors.New("founder hub internal conflict")
)

// Client talks to Founder Hub's `/internal/*` endpoints.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// FromEnv constructs a Client when HUB_INTERNAL_URL and HUB_INTERNAL_SERVICE_TOKEN
// are configured. Returns (nil, nil) when unconfigured.
func FromEnv() (*Client, error) {
	rawURL := strings.TrimSpace(os.Getenv("HUB_INTERNAL_URL"))
	rawToken := strings.TrimSpace(os.Getenv("HUB_INTERNAL_SERVICE_TOKEN"))
	if rawURL == "" && rawToken == "" {
		return nil, nil
	}
	return New(rawURL, rawToken, nil)
}

// New validates the origin and service token and returns a Client.
func New(origin, serviceToken string, httpClient *http.Client) (*Client, error) {
	serviceToken = strings.TrimSpace(serviceToken)
	if len(serviceToken) < 32 {
		return nil, fmt.Errorf("HUB_INTERNAL_SERVICE_TOKEN must be at least 32 bytes")
	}
	parsed, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("HUB_INTERNAL_URL is invalid")
	}
	host := parsed.Hostname()
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if !(parsed.Scheme == "https" || (parsed.Scheme == "http" && local)) ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("HUB_INTERNAL_URL must be an HTTPS origin (HTTP allowed only on loopback)")
	}
	if httpClient == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.MaxIdleConns = 100
		transport.MaxIdleConnsPerHost = 32
		transport.IdleConnTimeout = 90 * time.Second
		httpClient = &http.Client{
			Timeout:   15 * time.Second,
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &Client{
		baseURL: strings.TrimRight(parsed.String(), "/"),
		token:   serviceToken,
		http:    httpClient,
	}, nil
}

// Principal carries the authenticated Shots user identity forwarded to Hub
// internal endpoints that enforce member-scoped RPCs.
type Principal struct {
	AccountUserID string   `json:"accountUserId"`
	Email         string   `json:"email"`
	Revision      string   `json:"revision"`
	SessionID     string   `json:"sessionId"`
	Entitlements  []string `json:"entitlements"`
}

// ResourceActionRequest mirrors FounderHubResourceActionInput.
type ResourceActionRequest struct {
	Principal    Principal       `json:"principal"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resourceType,omitempty"`
	SourceID     string          `json:"sourceId,omitempty"`
	Title        string          `json:"title,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	WorkspaceID  *string         `json:"workspaceId,omitempty"`
	ShareID      *string         `json:"shareId,omitempty"`
	Email        string          `json:"email,omitempty"`
	GuestID      *string         `json:"guestId,omitempty"`
}

// UpsertNangoConnectionRequest registers a personal or workspace-managed Nango connection.
type UpsertNangoConnectionRequest struct {
	AccountUserID string  `json:"accountUserId"`
	WorkspaceID   *string `json:"workspaceId,omitempty"`
	IntegrationID string  `json:"integrationId"`
	ConnectionID  string  `json:"connectionId"`
	Provider      string  `json:"provider"`
}

// DeleteNangoConnectionRequest removes a personal or workspace-managed Nango connection.
type DeleteNangoConnectionRequest struct {
	AccountUserID string  `json:"accountUserId"`
	WorkspaceID   *string `json:"workspaceId,omitempty"`
	IntegrationID string  `json:"integrationId"`
	ConnectionID  string  `json:"connectionId"`
}

// DeletionBlocker names a shared workspace holding retained attachments for a deleting user.
type DeletionBlocker struct {
	WorkspaceID    string `json:"workspaceId"`
	OrganizationID string `json:"organizationId"`
}

// DeletionBlockersResponse lists retained attachment blockers.
type DeletionBlockersResponse struct {
	Blockers []DeletionBlocker `json:"blockers"`
}

// AccountDeletionResponse reports the Hub cleanup state for a deleting account.
type AccountDeletionResponse struct {
	State    string            `json:"state"`
	Blockers []DeletionBlocker `json:"blockers,omitempty"`
}

// ResourceAction forwards a shared-resource RPC to Hub's `/internal/resources`.
func (c *Client) ResourceAction(ctx context.Context, req ResourceActionRequest) (json.RawMessage, error) {
	var raw json.RawMessage
	if err := c.doJSON(ctx, http.MethodPost, "/internal/resources", req, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// UpsertNangoConnection registers a Nango connection in Founder Hub.
func (c *Client) UpsertNangoConnection(ctx context.Context, req UpsertNangoConnectionRequest) error {
	return c.doJSON(ctx, http.MethodPost, "/internal/nango/connections", req, nil)
}

// DeleteNangoConnection removes a Nango connection from Founder Hub.
func (c *Client) DeleteNangoConnection(ctx context.Context, req DeleteNangoConnectionRequest) error {
	return c.doJSON(ctx, http.MethodDelete, "/internal/nango/connections", req, nil)
}

// DeletionBlockers returns workspaces blocking account deletion due to retained attachments.
func (c *Client) DeletionBlockers(ctx context.Context, accountUserID string) ([]DeletionBlocker, error) {
	var out DeletionBlockersResponse
	path := fmt.Sprintf("/internal/accounts/%s/deletion-blockers", url.PathEscape(accountUserID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Blockers, nil
}

// BeginAccountDeletion idempotently starts Hub cleanup for an account.
func (c *Client) BeginAccountDeletion(ctx context.Context, accountUserID string) (*AccountDeletionResponse, error) {
	var out AccountDeletionResponse
	path := fmt.Sprintf("/internal/accounts/%s/deletion", url.PathEscape(accountUserID))
	if err := c.doJSON(ctx, http.MethodPost, path, map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AccountDeletionStatus polls whether Hub account cleanup has completed.
func (c *Client) AccountDeletionStatus(ctx context.Context, accountUserID string) (*AccountDeletionResponse, error) {
	var out AccountDeletionResponse
	path := fmt.Sprintf("/internal/accounts/%s/deletion", url.PathEscape(accountUserID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	req.Header.Set(ServiceTokenHeader, c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	if out == nil && res.StatusCode >= 200 && res.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil
	}
	payload, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if len(payload) > maxResponseBytes {
		return fmt.Errorf("%w: hub response exceeded limit", ErrUnavailable)
	}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		if out != nil {
			if len(payload) == 0 {
				return fmt.Errorf("%w: empty response body", ErrUnavailable)
			}
			if err := json.Unmarshal(payload, out); err != nil {
				return fmt.Errorf("%w: invalid json: %v", ErrUnavailable, err)
			}
		}
		return nil
	case res.StatusCode == http.StatusBadRequest:
		return fmt.Errorf("%w: %s", ErrInvalid, strings.TrimSpace(string(payload)))
	case res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrForbidden, strings.TrimSpace(string(payload)))
	case res.StatusCode == http.StatusConflict:
		return fmt.Errorf("%w: %s", ErrConflict, strings.TrimSpace(string(payload)))
	default:
		return fmt.Errorf("%w: HTTP %d", ErrUnavailable, res.StatusCode)
	}
}
