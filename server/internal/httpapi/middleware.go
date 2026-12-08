package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/httpguard"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"golang.org/x/time/rate"
)

const (
	defaultInternalMaxBodyBytes = 64 << 20 // 64 MiB hard ceiling (above 50 MiB generated asset upload)
	defaultPublicMaxBodyBytes   = 10 << 20 // 10 MiB hard ceiling (above 8.5 MiB DocSync write payload)
	defaultMaxURILength         = 8192

	defaultInternalMaxInFlight    = 256
	defaultPublicMaxInFlight      = 128
	defaultPublicMediaMaxInFlight = 64

	maxTrackedRateLimitClients = 10_000
	rateLimitPeriodicCleanup   = time.Minute
	rateLimitCapacityCooldown  = 5 * time.Second
	distributedRateLimitBudget = 250 * time.Millisecond
	maxActorHeaderBytes        = 256
)

type rateLimitPolicy struct {
	Requests    int
	Window      time.Duration
	Burst       int
	Distributed bool
}

type publicMiddlewareConfig struct {
	Limiter          product.QuotaCounter
	MaxInFlight      int
	MediaMaxInFlight int
	MaxBodyBytes     int64
	RatePolicies     map[string]rateLimitPolicy
	ClientIPSource   string
	Now              func() time.Time
}

func defaultPublicRatePolicies() map[string]rateLimitPolicy {
	return map[string]rateLimitPolicy{
		"oauth_register": {Requests: 10, Window: 15 * time.Minute, Burst: 5, Distributed: true},
		"oauth_token":    {Requests: 30, Window: time.Minute, Burst: 10, Distributed: true},
		"runner_hb":      {Requests: 120, Window: time.Minute, Burst: 30},
		"provider_media": {Requests: 600, Window: time.Minute, Burst: 120},
		"mcp":            {Requests: 300, Window: time.Minute, Burst: 60},
		"webhook":        {Requests: 1200, Window: time.Minute, Burst: 200},
		"docsync":        {Requests: 240, Window: time.Minute, Burst: 60},
		"default":        {Requests: 240, Window: time.Minute, Burst: 60},
	}
}

func envPositiveInt(name string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

// internalMiddleware wraps the internal product API (:8080) with request-ID
// normalization, OWASP/CASA security headers, structured access logging,
// request hygiene/body ceilings, and in-flight load shedding (bypassing probes).
// Panic recovery is owned by telemetry.Handler outside this chain so OTel
// spans record errors and promote failed traces accurately.
func internalMiddleware(next http.Handler) http.Handler {
	maxInFlight := envPositiveInt("API_MAX_IN_FLIGHT", defaultInternalMaxInFlight)
	h := httpguard.MaxInFlight(next, maxInFlight, isProbePath, nil)
	h = httpguard.RequestHygiene(h, httpguard.HygieneOptions{
		MaxURILength: defaultMaxURILength,
		MaxBodyBytes: defaultInternalMaxBodyBytes,
		RawWriter:    responseWriterFromContext,
	})
	h = requestLogging(h, "internal")
	h = httpguard.SecurityHeaders(h, true)
	h = httpguard.RequestID(h)
	return h
}

// PublicMiddleware wraps the internet-facing PUBLIC_PORT listener with
// request-ID normalization, OWASP/CASA security headers, safe request logging
// (never logging query strings), request hygiene/body ceilings, isolated media
// vs API concurrency shedding, and per-IP route-classified rate limiting.
func PublicMiddleware(next http.Handler, limiter product.QuotaCounter) http.Handler {
	return publicMiddleware(next, publicMiddlewareConfig{
		Limiter:        limiter,
		ClientIPSource: strings.ToLower(strings.TrimSpace(os.Getenv("CLIENT_IP_SOURCE"))),
	})
}

func publicMiddleware(next http.Handler, cfg publicMiddlewareConfig) http.Handler {
	maxInFlight := cfg.MaxInFlight
	if maxInFlight <= 0 {
		maxInFlight = envPositiveInt("PUBLIC_MAX_IN_FLIGHT", defaultPublicMaxInFlight)
	}
	mediaMaxInFlight := cfg.MediaMaxInFlight
	if mediaMaxInFlight <= 0 {
		mediaMaxInFlight = envPositiveInt("PUBLIC_MEDIA_MAX_IN_FLIGHT", defaultPublicMediaMaxInFlight)
	}
	maxBody := cfg.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultPublicMaxBodyBytes
	}
	policies := defaultPublicRatePolicies()
	for k, v := range cfg.RatePolicies {
		policies[k] = v
	}

	h := publicRateLimit(next, cfg.Limiter, policies, cfg.ClientIPSource, cfg.Now)
	h = publicConcurrencyGuard(h, maxInFlight, mediaMaxInFlight)
	h = httpguard.RequestHygiene(h, httpguard.HygieneOptions{
		MaxURILength:        defaultMaxURILength,
		MaxBodyBytes:        maxBody,
		RejectBackslashPath: true,
		OnReject:            applyPublicCORSOnError,
		RawWriter:           responseWriterFromContext,
	})
	h = requestLogging(h, "public")
	h = httpguard.SecurityHeaders(h, false)
	h = httpguard.RequestID(h)
	return h
}

func isProbePath(r *http.Request) bool {
	return r.URL.Path == "/healthz" || r.URL.Path == "/readyz"
}

func isPublicCORSRoute(path string) bool {
	return path == "/mcp" ||
		strings.HasPrefix(path, "/mcp/") ||
		strings.HasPrefix(path, "/mcp-oauth-") ||
		path == "/oauth/register" ||
		path == "/oauth/token" ||
		strings.HasPrefix(path, "/.well-known/oauth-") ||
		strings.HasPrefix(path, "/.well-known/openid-configuration/")
}

// applyPublicCORSOnError ensures browser-based MCP/OAuth clients can read
// early 4xx/5xx error statuses and Retry-After headers instead of opaque CORS
// failures.
func applyPublicCORSOnError(w http.ResponseWriter, r *http.Request) {
	if r == nil || r.URL == nil || !isPublicCORSRoute(r.URL.Path) {
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "Retry-After, X-RateLimit-Limit, X-Request-Id")
}

// publicConcurrencyGuard isolates slow /provider-media/ streaming downloads
// from interactive MCP, OAuth, and DocSync API requests.
func publicConcurrencyGuard(next http.Handler, apiLimit, mediaLimit int) http.Handler {
	apiSem := make(chan struct{}, max(1, apiLimit))
	mediaSem := make(chan struct{}, max(1, mediaLimit))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sem := apiSem
		if strings.HasPrefix(r.URL.Path, "/provider-media/") {
			sem = mediaSem
		}
		if !httpguard.AcquireSlot(sem, w, r, applyPublicCORSOnError) {
			return
		}
		defer func() { <-sem }()
		next.ServeHTTP(w, r)
	})
}

// requestLogging records one structured log line per request (including
// panicking requests) with method, path (NEVER query string), status, bytes
// written, duration, requestId, and surface, and injects the underlying
// http.ResponseWriter into ctx for http.MaxBytesReader.
func requestLogging(next http.Handler, surface string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		ctx := context.WithValue(r.Context(), responseWriterContextKey{}, w)
		reqID := httpguard.RequestIDFromContext(ctx)
		if reqID == "" {
			reqID = httpguard.NormalizeRequestID(r.Header.Get("X-Request-Id"))
		}
		panicked := true
		defer func() {
			status := rec.status
			if panicked && !rec.wroteHeader {
				status = http.StatusInternalServerError
			}
			slog.InfoContext(ctx, "http request",
				"surface", surface,
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"bytes", rec.bytes,
				"durationMs", time.Since(started).Milliseconds(),
				"requestId", reqID,
			)
		}()
		next.ServeHTTP(rec, r.WithContext(ctx))
		panicked = false
	})
}

// clientIP resolves the caller's IP address using an explicit proxy trust
// source so internet callers cannot spoof proxy headers by default:
//   - "digitalocean": trusts only Do-Connecting-Ip (matching web's client-identity.ts)
//   - "cloudflare":   trusts only CF-Connecting-Ip
//   - "proxy":        trusts the rightmost valid X-Forwarded-For hop added by the reverse proxy, then X-Real-IP, then RemoteAddr
//   - "" / "direct":  fails closed to r.RemoteAddr only
func clientIP(r *http.Request, source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "digitalocean":
		if ip := parseIPHeader(r.Header.Get("Do-Connecting-Ip")); ip != "" {
			return ip
		}
		return "unknown"
	case "cloudflare":
		if ip := parseIPHeader(r.Header.Get("CF-Connecting-Ip")); ip != "" {
			return ip
		}
		return "unknown"
	case "proxy":
		lines := r.Header.Values("X-Forwarded-For")
		for i := len(lines) - 1; i >= 0; i-- {
			parts := strings.Split(lines[i], ",")
			for j := len(parts) - 1; j >= 0; j-- {
				if ip := parseIPHeader(parts[j]); ip != "" {
					return ip
				}
			}
		}
		if ip := parseIPHeader(r.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
	}
	if ip := parseIPHeader(r.RemoteAddr); ip != "" {
		return ip
	}
	return "unknown"
}

// parseIPHeader parses a single IP address (optionally bracketed IPv6 or
// host:port), rejects IPv6 zone IDs (which would enable rate-limit key
// spoofing), and unmaps IPv4-mapped IPv6 addresses to canonical IPv4 form.
func parseIPHeader(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 64 {
		return ""
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	} else if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		trimmed = trimmed[1 : len(trimmed)-1]
	}
	addr, err := netip.ParseAddr(trimmed)
	if err != nil || addr.Zone() != "" {
		return ""
	}
	return addr.Unmap().String()
}

func classifyPublicRoute(r *http.Request) string {
	path := r.URL.Path
	switch {
	case path == "/oauth/register" && r.Method == http.MethodPost:
		return "oauth_register"
	case path == "/oauth/token" && r.Method == http.MethodPost:
		return "oauth_token"
	case strings.HasPrefix(path, "/v1/private-runners/") && strings.HasSuffix(path, "/heartbeat"):
		return "runner_hb"
	case strings.HasPrefix(path, "/provider-media/"):
		return "provider_media"
	case path == "/mcp" || strings.HasPrefix(path, "/mcp/") || strings.HasPrefix(path, "/mcp-oauth-"):
		return "mcp"
	case path == "/webhooks/notion" || path == "/webhooks/gdrive":
		return "webhook"
	case strings.HasPrefix(path, "/v1/docsync/"):
		return "docsync"
	default:
		return "default"
	}
}

type rateLimiterEntry struct {
	limiter  *rate.Limiter
	ttl      time.Duration
	lastSeen atomic.Int64
}

type boundedIPRateLimiter struct {
	mu          sync.RWMutex
	entries     map[string]*rateLimiterEntry
	overflow    map[string]*rate.Limiter
	lastCleanup time.Time
	maxEntries  int
	now         func() time.Time
}

func newBoundedIPRateLimiter(now func() time.Time) *boundedIPRateLimiter {
	if now == nil {
		now = time.Now
	}
	return &boundedIPRateLimiter{
		entries:     make(map[string]*rateLimiterEntry),
		overflow:    make(map[string]*rate.Limiter),
		lastCleanup: now(),
		maxEntries:  maxTrackedRateLimitClients,
		now:         now,
	}
}

func (b *boundedIPRateLimiter) allow(class, key string, policy rateLimitPolicy) (bool, time.Duration) {
	if policy.Requests <= 0 || policy.Window <= 0 {
		return true, 0
	}
	now := b.now()
	nowNano := now.UnixNano()
	perSec := rate.Limit(float64(policy.Requests) / policy.Window.Seconds())
	burst := policy.Burst
	if burst <= 0 {
		burst = max(1, policy.Requests)
	}

	// Fast path: read-lock lookup, atomic timestamp update, AllowN outside mutex.
	b.mu.RLock()
	entry, ok := b.entries[key]
	needsPeriodicCleanup := now.Sub(b.lastCleanup) >= rateLimitPeriodicCleanup
	b.mu.RUnlock()
	if ok {
		entry.lastSeen.Store(nowNano)
		if needsPeriodicCleanup {
			b.mu.Lock()
			if now.Sub(b.lastCleanup) >= rateLimitPeriodicCleanup {
				b.evictLocked(now)
			}
			b.mu.Unlock()
		}
		return allowOne(entry.limiter, now, perSec)
	}

	// Slow path: insert new tracked client under write lock with throttled eviction.
	b.mu.Lock()
	if existing, exists := b.entries[key]; exists {
		b.mu.Unlock()
		existing.lastSeen.Store(nowNano)
		return allowOne(existing.limiter, now, perSec)
	}
	if now.Sub(b.lastCleanup) >= rateLimitPeriodicCleanup ||
		(len(b.entries) >= b.maxEntries && now.Sub(b.lastCleanup) >= rateLimitCapacityCooldown) {
		b.evictLocked(now)
	}
	if len(b.entries) >= b.maxEntries {
		// Capacity saturated by distinct keys: route overflow through a bounded
		// per-class shared limiter so legitimate new callers are throttled
		// gracefully instead of hard-locked out for the full TTL.
		ov := b.overflow[class]
		if ov == nil {
			ov = rate.NewLimiter(perSec, burst)
			b.overflow[class] = ov
		}
		b.mu.Unlock()
		return allowOne(ov, now, perSec)
	}
	ttl := max(2*policy.Window, 2*time.Minute)
	entry = &rateLimiterEntry{
		limiter: rate.NewLimiter(perSec, burst),
		ttl:     ttl,
	}
	entry.lastSeen.Store(nowNano)
	b.entries[key] = entry
	b.mu.Unlock()

	return allowOne(entry.limiter, now, perSec)
}

func allowOne(limiter *rate.Limiter, now time.Time, perSec rate.Limit) (bool, time.Duration) {
	if limiter.AllowN(now, 1) {
		return true, 0
	}
	retryAfter := time.Duration(math.Ceil(1.0/float64(perSec))) * time.Second
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	return false, retryAfter
}

func (b *boundedIPRateLimiter) evictLocked(now time.Time) {
	b.lastCleanup = now
	nowNano := now.UnixNano()
	for k, e := range b.entries {
		if time.Duration(nowNano-e.lastSeen.Load()) > e.ttl {
			delete(b.entries, k)
		}
	}
}

func publicRateLimit(next http.Handler, distributed product.QuotaCounter, policies map[string]rateLimitPolicy, ipSource string, now func() time.Time) http.Handler {
	local := newBoundedIPRateLimiter(now)
	if now == nil {
		now = time.Now
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		class := classifyPublicRoute(r)
		policy, ok := policies[class]
		if !ok {
			policy = policies["default"]
		}
		if policy.Requests <= 0 || policy.Window <= 0 {
			next.ServeHTTP(w, r)
			return
		}
		ip := clientIP(r, ipSource)
		bucketKey := class + ":" + ip

		allowed, retryAfter := local.allow(class, bucketKey, policy)
		if !allowed {
			applyPublicCORSOnError(w, r)
			writeRateLimited(w, policy.Requests, retryAfter)
			return
		}

		if windowMs := policy.Window.Milliseconds(); distributed != nil && policy.Distributed && windowMs > 0 {
			windowIdx := now().UnixMilli() / windowMs
			digest := sha256.Sum256([]byte(ip))
			redisKey := fmt.Sprintf("shots:public-rl:%s:%s:%d", class, hex.EncodeToString(digest[:16]), windowIdx)
			rlCtx, cancel := context.WithTimeout(r.Context(), distributedRateLimitBudget)
			count, err := distributed.Increment(rlCtx, redisKey, 1, policy.Window)
			cancel()
			if err != nil {
				slog.WarnContext(r.Context(), "distributed public rate limit unavailable; local limiter active",
					"policy", class, "error", err)
			} else if count > policy.Requests {
				remaining := policy.Window - (time.Duration(now().UnixMilli()%windowMs) * time.Millisecond)
				if remaining < time.Second {
					remaining = time.Second
				}
				applyPublicCORSOnError(w, r)
				writeRateLimited(w, policy.Requests, remaining)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func writeRateLimited(w http.ResponseWriter, limit int, retryAfter time.Duration) {
	secs := int(math.Ceil(retryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	writeError(w, http.StatusTooManyRequests, "too many requests")
}

// extractBearerToken requires an explicit "Bearer " prefix so raw credentials
// without a scheme are never accepted.
func extractBearerToken(header string) (string, bool) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return "", false
	}
	return token, true
}

// validateActorHeaders enforces structural hygiene and principal-kind /
// credential-header consistency on forwarded facade headers before any backend
// authorization query runs.
func validateActorHeaders(r *http.Request, actor product.Actor) (int, string) {
	for _, value := range []string{
		actor.OrganizationID,
		actor.UserID,
		actor.SessionID,
		actor.RequestID,
		actor.Kind,
		actor.KeyID,
		actor.GrantID,
		actor.Display,
		r.Header.Get("X-Principal-Client"),
	} {
		if len(value) > maxActorHeaderBytes || httpguard.HasControlChars(value) {
			return http.StatusBadRequest, "invalid actor header"
		}
	}
	switch actor.Kind {
	case "", "session":
		if actor.KeyID != "" || actor.GrantID != "" {
			return http.StatusUnauthorized, "conflicting authentication headers"
		}
	case "api_key":
		if actor.KeyID == "" || actor.GrantID != "" || actor.SessionID != "" || actor.UserID != "" {
			return http.StatusUnauthorized, "invalid api_key principal headers"
		}
	case "support":
		if actor.GrantID == "" || actor.UserID == "" || actor.KeyID != "" || actor.SessionID != "" {
			return http.StatusUnauthorized, "invalid support principal headers"
		}
	case "webhook", "service":
		if actor.KeyID != "" || actor.GrantID != "" || actor.SessionID != "" || actor.UserID != "" {
			return http.StatusUnauthorized, "conflicting authentication headers"
		}
	default:
		return http.StatusBadRequest, "unsupported principal kind"
	}
	return 0, ""
}

// validateJSONContentType rejects non-JSON Content-Type headers (such as
// text/plain or application/x-www-form-urlencoded) on JSON-only endpoints while
// permitting omitted Content-Type headers from internal callers and unit tests.
func validateJSONContentType(r *http.Request) error {
	raw := strings.TrimSpace(r.Header.Get("Content-Type"))
	if raw == "" {
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return errors.New("invalid Content-Type header")
	}
	mediaType = strings.ToLower(mediaType)
	if mediaType == "application/json" ||
		(strings.HasPrefix(mediaType, "application/") && strings.HasSuffix(mediaType, "+json") && len(mediaType) > len("application/+json")) {
		return nil
	}
	return fmt.Errorf("unsupported Content-Type %q", mediaType)
}
