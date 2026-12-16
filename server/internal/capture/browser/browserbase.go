package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"github.com/coder/websocket"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
)

// Supported browser runtime providers for authenticated capture connections
// and environment profiles.
const (
	RuntimeCloudflare    = "cloudflare"
	RuntimeBrowserbase   = "browserbase"
	RuntimePrivateRunner = "private_runner"
)

// ValidRuntimeProvider reports whether value names a supported runtime provider.
func ValidRuntimeProvider(value string) bool {
	switch strings.TrimSpace(value) {
	case "", RuntimeCloudflare, RuntimeBrowserbase, RuntimePrivateRunner:
		return true
	default:
		return false
	}
}

// AllocateOptions configures isolated remote browser sessions with optional
// persistent browser contexts (e.g. Browserbase Contexts), sticky proxies,
// and browser extensions (such as 1Password).
type AllocateOptions struct {
	Hosts          []string
	KeepAlive      time.Duration
	ContextID      string
	PersistContext bool
	StickyProxy    bool
	ExtensionIDs   []string
}

// SessionProvider extends Provider with context-aware session allocation.
type SessionProvider interface {
	Provider
	AllocateWithOptions(ctx context.Context, opts AllocateOptions) (string, error)
}

// ContextProvider manages durable encrypted browser profile contexts (such as
// Browserbase Contexts). Tab-specific sessionStorage is restored separately
// from Shots' sealed, origin-scoped state.
type ContextProvider interface {
	CreateContext(ctx context.Context) (string, error)
}

const (
	browserbaseConnectURLTTL = 30 * time.Minute
	browserbaseMaxCachedURLs = 1024
)

var defaultBrowserbaseHTTPClient = &http.Client{
	Timeout:   30 * time.Second,
	Transport: publicnet.Transport(),
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type cachedConnectURL struct {
	url       string
	expiresAt time.Time
}

// Browserbase runs isolated remote Chromium sessions over Browserbase API v1
// with optional persistent Contexts (persist: true for writer/auth sessions,
// persist: false for parallel read-only fan-out captures) and Live View URLs.
// API keys never reach tenant rows, Temporal histories, or page contexts.
type Browserbase struct {
	Base      string
	APIKey    string
	ProjectID string
	HTTP      *http.Client

	mu          sync.RWMutex
	connectURLs map[string]cachedConnectURL
}

// BrowserbaseFromEnvironment reads PLATFORM_CAPTURE_BROWSERBASE_API_KEY,
// PLATFORM_CAPTURE_BROWSERBASE_PROJECT_ID, and optional
// PLATFORM_CAPTURE_BROWSERBASE_API_URL. Returns nil when not configured.
func BrowserbaseFromEnvironment() *Browserbase {
	apiKey := strings.TrimSpace(os.Getenv("PLATFORM_CAPTURE_BROWSERBASE_API_KEY"))
	projectID := strings.TrimSpace(os.Getenv("PLATFORM_CAPTURE_BROWSERBASE_PROJECT_ID"))
	if apiKey == "" || projectID == "" {
		return nil
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("PLATFORM_CAPTURE_BROWSERBASE_API_URL")), "/")
	if base == "" {
		base = "https://api.browserbase.com"
	}
	return &Browserbase{
		Base:        base,
		APIKey:      apiKey,
		ProjectID:   projectID,
		HTTP:        defaultBrowserbaseHTTPClient,
		connectURLs: map[string]cachedConnectURL{},
	}
}

func (b *Browserbase) httpClient() *http.Client {
	if b.HTTP != nil {
		return b.HTTP
	}
	return defaultBrowserbaseHTTPClient
}

func (b *Browserbase) baseURL() string {
	if strings.TrimSpace(b.Base) == "" {
		return "https://api.browserbase.com"
	}
	return strings.TrimRight(strings.TrimSpace(b.Base), "/")
}

func (b *Browserbase) call(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.baseURL()+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("X-BB-API-Key", b.APIKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.httpClient().Do(req)
	if err != nil {
		return &Failure{Code: ProviderUnavailable}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return &Failure{Code: ProviderUnavailable}
	}
	switch {
	case method == http.MethodDelete && strings.HasPrefix(path, "/v1/contexts/") && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone):
		return nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return &Failure{Code: ProviderUnavailable}
	case (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone) && strings.HasPrefix(path, "/v1/sessions/") && method == http.MethodPost:
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		slog.Error("browserbase refused the capture api key", "status", resp.StatusCode)
		return &Failure{Code: ProviderUnavailable}
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return fmt.Errorf("browserbase refused the request: %d", resp.StatusCode)
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// CreateContext allocates a new persistent Browserbase Context for one tenant
// connection so cookies, storage, IndexedDB, and passkey/profile state survive.
func (b *Browserbase) CreateContext(ctx context.Context) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := b.call(ctx, http.MethodPost, "/v1/contexts", map[string]any{
		"projectId": b.ProjectID,
	}, &out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.ID) == "" {
		return "", errors.New("browserbase returned no context id")
	}
	return out.ID, nil
}

// DeleteContext is idempotent so reclamation can retry after a worker exits.
func (b *Browserbase) DeleteContext(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" || strings.ContainsAny(id, "/.?#") {
		return errors.New("invalid browserbase context id")
	}
	return b.call(ctx, http.MethodDelete, "/v1/contexts/"+url.PathEscape(id), nil, nil)
}

// Allocate starts an ephemeral Browserbase session bound to approved hosts.
func (b *Browserbase) Allocate(ctx context.Context, hosts []string, keepAlive time.Duration) (string, error) {
	return b.AllocateWithOptions(ctx, AllocateOptions{
		Hosts:     hosts,
		KeepAlive: keepAlive,
	})
}

// AllocateWithOptions starts a Browserbase session, optionally attaching a
// persistent Browserbase Context (persist: true only for auth/login writer
// sessions; persist: false for parallel read-only captures).
func (b *Browserbase) AllocateWithOptions(ctx context.Context, opts AllocateOptions) (string, error) {
	if len(opts.Hosts) == 0 {
		return "", errors.New("a browser session needs approved hosts")
	}
	timeoutSec := int(opts.KeepAlive.Seconds())
	if timeoutSec < 60 {
		timeoutSec = 120
	}
	if timeoutSec > 1800 {
		timeoutSec = 1800
	}
	payload := map[string]any{
		"projectId": b.ProjectID,
		"keepAlive": opts.KeepAlive > 0,
		"timeout":   timeoutSec,
	}
	if opts.StickyProxy {
		payload["proxies"] = true
	}
	// Browserbase checks top-level navigations. The CDP guard must still
	// enforce the subresource and request method policy on every page.
	browserSettings := map[string]any{
		"logSession":     false,
		"recordSession":  false,
		"allowedDomains": opts.Hosts,
	}
	if strings.TrimSpace(opts.ContextID) != "" {
		browserSettings["context"] = map[string]any{
			"id":      strings.TrimSpace(opts.ContextID),
			"persist": opts.PersistContext,
		}
	}
	if len(opts.ExtensionIDs) > 0 {
		browserSettings["extensionId"] = strings.TrimSpace(opts.ExtensionIDs[0])
	}
	payload["browserSettings"] = browserSettings
	var out struct {
		ID         string `json:"id"`
		ConnectURL string `json:"connectUrl"`
	}
	if err := b.call(ctx, http.MethodPost, "/v1/sessions", payload, &out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.ID) == "" {
		return "", errors.New("browserbase returned no session")
	}
	if strings.TrimSpace(out.ConnectURL) != "" {
		b.storeConnectURL(out.ID, out.ConnectURL)
	}
	return out.ID, nil
}

func (b *Browserbase) storeConnectURL(sessionID, connectURL string) {
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.connectURLs == nil {
		b.connectURLs = map[string]cachedConnectURL{}
	}
	// Evict expired entries and enforce bounded cache size.
	for id, entry := range b.connectURLs {
		if now.After(entry.expiresAt) {
			delete(b.connectURLs, id)
		}
	}
	if len(b.connectURLs) >= browserbaseMaxCachedURLs {
		var oldestID string
		var oldestExp time.Time
		for id, entry := range b.connectURLs {
			if oldestID == "" || entry.expiresAt.Before(oldestExp) {
				oldestID = id
				oldestExp = entry.expiresAt
			}
		}
		if oldestID != "" {
			delete(b.connectURLs, oldestID)
		}
	}
	b.connectURLs[sessionID] = cachedConnectURL{
		url:       connectURL,
		expiresAt: now.Add(browserbaseConnectURLTTL),
	}
}

func (b *Browserbase) resolveConnectURL(ctx context.Context, sessionID string) (string, error) {
	now := time.Now()
	b.mu.RLock()
	cached, ok := b.connectURLs[sessionID]
	b.mu.RUnlock()
	if ok && cached.url != "" && now.Before(cached.expiresAt) {
		return cached.url, nil
	}
	var out struct {
		ConnectURL string `json:"connectUrl"`
	}
	if err := b.call(ctx, http.MethodGet, "/v1/sessions/"+url.PathEscape(sessionID), nil, &out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.ConnectURL) != "" {
		b.storeConnectURL(sessionID, out.ConnectURL)
		return out.ConnectURL, nil
	}
	return "", &Failure{Code: ProviderUnavailable}
}

func validBrowserbaseWSURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "wss" {
		return true
	}
	return u.Scheme == "ws" && isLoopbackHost(u.Hostname())
}

// Connect attaches a CDP client to a Browserbase session via its WebSocket connectUrl.
func (b *Browserbase) Connect(ctx context.Context, sessionID string) (*rod.Browser, error) {
	address, err := b.resolveConnectURL(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if !validBrowserbaseWSURL(address) {
		return nil, &Failure{Code: ProviderUnavailable}
	}
	headers := http.Header{}
	if !strings.Contains(address, "signingKey=") {
		headers.Set("X-BB-API-Key", b.APIKey)
	}
	conn, _, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		return nil, &Failure{Code: ProviderUnavailable}
	}
	conn.SetReadLimit(maxSocketMessage)
	stopClose := context.AfterFunc(ctx, func() { _ = conn.CloseNow() })
	browser := rod.New().Context(ctx).Client(cdp.New().Start(&socket{ctx: ctx, conn: conn, stopClose: stopClose})).NoDefaultDevice()
	if err := browser.Connect(); err != nil {
		stopClose()
		_ = conn.CloseNow()
		return nil, &Failure{Code: ProviderUnavailable}
	}
	return browser, nil
}

// LiveView retrieves the Browserbase fullscreen interactive debugger URL for
// zero-trust human sign-in or CAPTCHA/MFA takeover. Never log or persist it.
func (b *Browserbase) LiveView(ctx context.Context, sessionID string, _ time.Duration) (string, error) {
	var out struct {
		DebuggerFullscreenURL string `json:"debuggerFullscreenUrl"`
		DebuggerURL           string `json:"debuggerUrl"`
	}
	if err := b.call(ctx, http.MethodGet, "/v1/sessions/"+url.PathEscape(sessionID)+"/debug", nil, &out); err != nil {
		return "", err
	}
	target := strings.TrimSpace(out.DebuggerFullscreenURL)
	if target == "" {
		target = strings.TrimSpace(out.DebuggerURL)
	}
	if target == "" {
		return "", errors.New("browserbase returned no live view")
	}
	return target, nil
}

// Close requests immediate release of the Browserbase session. Safe to repeat.
func (b *Browserbase) Close(ctx context.Context, sessionID string) error {
	b.mu.Lock()
	delete(b.connectURLs, sessionID)
	b.mu.Unlock()
	return b.call(ctx, http.MethodPost, "/v1/sessions/"+url.PathEscape(sessionID), map[string]any{
		"projectId": b.ProjectID,
		"status":    "REQUEST_RELEASE",
	}, nil)
}
