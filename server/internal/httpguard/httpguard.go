// Package httpguard provides zero-dependency, stdlib-only HTTP transport
// security middlewares shared across Shots Go services (product-api,
// product-worker, combined supervisor, and domain sub-handlers).
package httpguard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

const (
	defaultHealthMaxBodyBytes = 4 << 10
	defaultHealthMaxURILength = 1024
	defaultHealthMaxInFlight  = 64
)

// requestIDPattern matches the web's requestIdSchema and MCP's X-Request-Id rule:
// short, URL/log-safe identifiers free of whitespace and control characters.
var requestIDPattern = regexp.MustCompile(`^[\w.:-]{1,128}$`)

// Pre-allocated single-element header value slices avoid per-request slice
// allocations on hot paths.
var (
	hdrNoSniff           = []string{"nosniff"}
	hdrFrameDeny         = []string{"DENY"}
	hdrNoReferrer        = []string{"no-referrer"}
	hdrDefaultCSP        = []string{"default-src 'none'; frame-ancestors 'none'"}
	hdrPermissionsPolicy = []string{"accelerometer=(), camera=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), payment=(), usb=()"}
	hdrCORPSameOrigin    = []string{"same-origin"}
	hdrNoStore           = []string{"no-store"}
)

type requestIDContextKey struct{}

// RequestIDFromContext returns the canonical request ID attached by RequestID.
func RequestIDFromContext(ctx context.Context) string {
	if id, ok := ctx.Value(requestIDContextKey{}).(string); ok {
		return id
	}
	return ""
}

// NormalizeRequestID keeps a valid inbound X-Request-Id (1..128 safe chars) or
// mints a fresh RFC 4122 UUIDv4 using crypto/rand.
func NormalizeRequestID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if requestIDPattern.MatchString(trimmed) {
		return trimmed
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "req-fallback"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}

// RequestID validates or mints X-Request-Id, normalizes r.Header when needed,
// echoes X-Request-Id on every response, and stores it in r.Context().
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := r.Header.Get("X-Request-Id")
		id := NormalizeRequestID(raw)
		if raw != id {
			r.Header.Set("X-Request-Id", id)
		}
		w.Header().Set("X-Request-Id", id)
		ctx := context.WithValue(r.Context(), requestIDContextKey{}, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// SetSecurityHeaders writes OWASP ASVS / CASA Tier 2 defensive response headers.
func SetSecurityHeaders(h http.Header, sameOriginResourcePolicy bool) {
	h["X-Content-Type-Options"] = hdrNoSniff
	h["X-Frame-Options"] = hdrFrameDeny
	h["Referrer-Policy"] = hdrNoReferrer
	h["Content-Security-Policy"] = hdrDefaultCSP
	h["Permissions-Policy"] = hdrPermissionsPolicy
	if sameOriginResourcePolicy {
		h["Cross-Origin-Resource-Policy"] = hdrCORPSameOrigin
	}
}

// SecurityHeaders emits OWASP ASVS / CASA Tier 2 defensive headers and applies
// a default Cache-Control: no-store unless the handler explicitly sets its own
// Cache-Control directive (including on implicit-200 or Flush-first responses).
func SecurityHeaders(next http.Handler, sameOriginResourcePolicy bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		SetSecurityHeaders(w.Header(), sameOriginResourcePolicy)
		hw := &defaultCacheControlWriter{ResponseWriter: w}
		next.ServeHTTP(hw, r)
		if !hw.wroteHeader {
			hw.applyDefaultCacheControl()
		}
	})
}

type defaultCacheControlWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (d *defaultCacheControlWriter) applyDefaultCacheControl() {
	if d.wroteHeader {
		return
	}
	d.wroteHeader = true
	h := d.Header()
	if h.Get("Cache-Control") == "" {
		h["Cache-Control"] = hdrNoStore
	}
}

func (d *defaultCacheControlWriter) WriteHeader(code int) {
	d.applyDefaultCacheControl()
	d.ResponseWriter.WriteHeader(code)
}

func (d *defaultCacheControlWriter) Write(p []byte) (int, error) {
	d.applyDefaultCacheControl()
	return d.ResponseWriter.Write(p)
}

func (d *defaultCacheControlWriter) Flush() {
	d.applyDefaultCacheControl()
	if flusher, ok := d.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (d *defaultCacheControlWriter) Unwrap() http.ResponseWriter {
	return d.ResponseWriter
}

// HasControlChars reports whether s contains ASCII control bytes (< 0x20 or 0x7f).
func HasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}

// HygieneOptions controls protocol, path, URI-length, and body-size guards.
type HygieneOptions struct {
	MaxURILength        int
	MaxBodyBytes        int64
	RejectBackslashPath bool
	// OnReject is optionally called before writing a 4xx hygiene response
	// (for example, to attach CORS headers on public CORS-open routes).
	OnReject func(http.ResponseWriter, *http.Request)
	// RawWriter optionally resolves the unwrapped http.ResponseWriter for
	// http.MaxBytesReader from request context.
	RawWriter func(context.Context) http.ResponseWriter
}

// RequestHygiene rejects TRACE/CONNECT, oversized URIs, control/backslash path
// characters, and applies a hard http.MaxBytesReader ceiling on non-empty bodies.
func RequestHygiene(next http.Handler, opts HygieneOptions) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reject := func(status int, message string) {
			if opts.OnReject != nil {
				opts.OnReject(w, r)
			}
			writeJSONError(w, status, message)
		}
		if r.Method == http.MethodTrace || r.Method == http.MethodConnect {
			reject(http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if opts.MaxURILength > 0 {
			uriLen := len(r.RequestURI)
			if uriLen == 0 && r.URL != nil {
				uriLen = len(r.URL.RequestURI())
			}
			if uriLen > opts.MaxURILength {
				reject(http.StatusRequestURITooLong, "request URI is too long")
				return
			}
		}
		if r.URL != nil {
			if HasControlChars(r.URL.Path) || (opts.RejectBackslashPath && strings.ContainsRune(r.URL.Path, '\\')) {
				reject(http.StatusBadRequest, "invalid request path")
				return
			}
		}
		if opts.MaxBodyBytes > 0 && r.Body != nil && r.Body != http.NoBody {
			if r.ContentLength > opts.MaxBodyBytes {
				reject(http.StatusRequestEntityTooLarge, "request body is too large")
				return
			}
			rawWriter := w
			if opts.RawWriter != nil {
				if unwrapped := opts.RawWriter(r.Context()); unwrapped != nil {
					rawWriter = unwrapped
				}
			}
			r.Body = http.MaxBytesReader(rawWriter, r.Body, opts.MaxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// MaxInFlight enforces a non-blocking concurrent request cap. Requests matching
// bypass (for example /healthz and /readyz) are never shed.
func MaxInFlight(next http.Handler, limit int, bypass func(*http.Request) bool, onShed func(http.ResponseWriter, *http.Request)) http.Handler {
	if limit <= 0 {
		return next
	}
	sem := make(chan struct{}, limit)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bypass != nil && bypass(r) {
			next.ServeHTTP(w, r)
			return
		}
		if !AcquireSlot(sem, w, r, onShed) {
			return
		}
		defer func() { <-sem }()
		next.ServeHTTP(w, r)
	})
}

// AcquireSlot tries to acquire one concurrency slot from sem without blocking;
// on saturation it writes 503 Service Unavailable with Retry-After: 1.
func AcquireSlot(sem chan struct{}, w http.ResponseWriter, r *http.Request, onShed func(http.ResponseWriter, *http.Request)) bool {
	select {
	case sem <- struct{}{}:
		return true
	default:
		if onShed != nil {
			onShed(w, r)
		}
		w.Header().Set("Retry-After", "1")
		writeJSONError(w, http.StatusServiceUnavailable, "service is temporarily overloaded")
		return false
	}
}

// HealthMiddleware guards internal health/readiness listeners (:8081, :3003)
// with zero external dependencies.
func HealthMiddleware(next http.Handler) http.Handler {
	h := MaxInFlight(next, defaultHealthMaxInFlight, nil, nil)
	h = RequestHygiene(h, HygieneOptions{
		MaxURILength:        defaultHealthMaxURILength,
		MaxBodyBytes:        defaultHealthMaxBodyBytes,
		RejectBackslashPath: true,
	})
	h = SecurityHeaders(h, true)
	h = RequestID(h)
	return h
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body, err := json.Marshal(struct {
		Error string `json:"error"`
	}{Error: message})
	if err != nil {
		_, _ = w.Write([]byte(`{"error":"internal server error"}` + "\n"))
		return
	}
	_, _ = w.Write(append(body, '\n'))
}
