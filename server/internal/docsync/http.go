package docsync

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

const (
	// maxDocSyncWriteBodyBytes allows up to 4 MiB Markdown plus JSON escaping
	// overhead and dual-body conflict resolution payloads; NormalizeMarkdown
	// strictly enforces MaxDocumentBytes (4 MiB) on the decoded Markdown body.
	maxDocSyncWriteBodyBytes = (2 * MaxDocumentBytes) + (512 * 1024)
	maxSmallJSONBodyBytes    = 64 * 1024
	maxWebhookBodyBytes      = 1 * 1024 * 1024
)

// RegisterRoutes mounts all direct Go DocSync API and webhook routes on mux
// (keeping Next.js completely out of the Google CASA data path) with defensive
// OWASP ASVS / CASA Tier 2 response headers on every route.
func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	handle := func(pattern string, fn http.HandlerFunc) {
		mux.HandleFunc(pattern, withDocSyncSecurityHeaders(fn))
	}

	handle("GET /v1/docsync/health", s.handleHealth)

	// Per-user authenticated endpoints (dante-creator-studio PKCE JWT + live session/member).
	handle("GET /v1/docsync/connections", s.withAuth(s.handleListConnections))
	handle("POST /v1/docsync/connections/{provider}/start", s.withAuth(s.handleStartOAuth))
	// Native deep-link bounce ONLY — performs zero token exchange to prevent
	// cross-account OAuth CSRF. The signed-in Dante app posts {state, code} to
	// the authenticated POST .../complete endpoint below.
	handle("GET /v1/docsync/connections/{provider}/callback", s.handleOAuthCallbackBounce)
	handle("POST /v1/docsync/connections/{provider}/complete", s.withAuth(s.handleCompleteOAuth))
	handle("DELETE /v1/docsync/connections/{id}", s.withAuth(s.handleDisconnectConnection))
	handle("GET /v1/docsync/connections/{id}/browse", s.withAuth(s.handleBrowseConnection))

	handle("GET /v1/docsync/bindings", s.withAuth(s.handleListBindings))
	handle("POST /v1/docsync/bindings", s.withAuth(s.handleCreateBinding))
	handle("PATCH /v1/docsync/bindings/{id}", s.withAuth(s.handleUpdateBinding))
	handle("DELETE /v1/docsync/bindings/{id}", s.withAuth(s.handleDeleteBinding))
	handle("POST /v1/docsync/bindings/{id}/sync", s.withAuth(s.handleTriggerSync))

	handle("GET /v1/docsync/changes", s.withAuth(s.handleGetChanges))
	handle("POST /v1/docsync/bindings/{bindingId}/items", s.withAuth(s.handleCreateItem))
	handle("PUT /v1/docsync/items/{id}", s.withAuth(s.handlePushItem))
	handle("POST /v1/docsync/items/{id}/resolve", s.withAuth(s.handleResolveConflict))

	// Phase 3 reuse hook (Issue #65): one-click Editor Handoff Pack export to a user's connection.
	handle("POST /v1/docsync/exports", s.withAuth(s.handleExportArtifact))

	// External provider webhook ingress (verified via constant-time signatures / token hashes).
	handle("POST /webhooks/notion", s.handleNotionWebhook)
	handle("POST /webhooks/gdrive", s.handleGoogleDriveWebhook)
}

func withDocSyncSecurityHeaders(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next(w, r)
	}
}

// Handler returns a standalone http.Handler serving all DocSync routes.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	return mux
}

func (s *Service) withAuth(next func(http.ResponseWriter, *http.Request, Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			writeDocSyncError(w, userErr(ErrUnavailable, "AUTH_UNAVAILABLE", "Authentication is not configured."))
			return
		}
		p, err := s.auth.AuthenticateRequest(r)
		if err != nil {
			writeDocSyncError(w, err)
			return
		}
		ctx := tenantctx.WithTenantViewer(r.Context(), tenantctx.TenantViewer{
			OrganizationID: p.OrganizationID,
			UserID:         p.UserID,
			SessionID:      p.SessionID,
			ActorKind:      tenantctx.ActorKindSession,
			Source:         "docsync",
		})
		next(w, r.WithContext(ctx), p)
	}
}

func (s *Service) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"service": "docsync",
	})
}

func (s *Service) handleListConnections(w http.ResponseWriter, r *http.Request, p Principal) {
	items, err := s.ListConnections(r.Context(), p)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": items})
}

func (s *Service) handleStartOAuth(w http.ResponseWriter, r *http.Request, p Principal) {
	provider, err := ParseProvider(r.PathValue("provider"))
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	var body struct {
		ReconnectConnectionID string `json:"reconnectConnectionId"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeBoundedJSON(w, r, maxSmallJSONBodyBytes, &body); err != nil && !errors.Is(err, io.EOF) {
			writeDocSyncError(w, err)
			return
		}
	}
	authorizeURL, err := s.StartOAuth(r.Context(), p, provider, strings.TrimSpace(body.ReconnectConnectionID))
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":     provider,
		"authorizeUrl": authorizeURL,
	})
}

// handleOAuthCallbackBounce hands the OAuth callback parameters back to Dante's
// native ASWebAuthenticationSession deep link WITHOUT exchanging any OAuth code
// or modifying database state. Token exchange happens only on the authenticated
// POST /v1/docsync/connections/{provider}/complete endpoint, preventing
// cross-account OAuth CSRF / account-linking takeover.
func (s *Service) handleOAuthCallbackBounce(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	provider, err := ParseProvider(r.PathValue("provider"))
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	u, err := url.Parse(s.danteRedirectURL)
	if err != nil {
		writeDocSyncError(w, userErr(ErrUnavailable, "INVALID_REDIRECT_CONFIG", "OAuth redirect URI is invalid."))
		return
	}
	q := u.Query()
	q.Set("provider", provider.URLSlug())
	if oauthErr := strings.TrimSpace(r.URL.Query().Get("error")); oauthErr != "" {
		if len(oauthErr) > 128 {
			oauthErr = "access_denied"
		}
		q.Set("error", oauthErr)
		u.RawQuery = q.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if len(state) < 32 || len(state) > 128 || code == "" || len(code) > 4096 {
		writeDocSyncError(w, userErr(ErrInvalid, "INVALID_OAUTH_CALLBACK", "OAuth callback parameters are invalid."))
		return
	}
	q.Set("state", state)
	q.Set("code", code)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Service) handleCompleteOAuth(w http.ResponseWriter, r *http.Request, p Principal) {
	provider, err := ParseProvider(r.PathValue("provider"))
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	var body struct {
		State string `json:"state"`
		Code  string `json:"code"`
	}
	if err := decodeBoundedJSON(w, r, maxSmallJSONBodyBytes, &body); err != nil {
		writeDocSyncError(w, err)
		return
	}
	conn, err := s.CompleteOAuth(r.Context(), p, provider, strings.TrimSpace(body.State), strings.TrimSpace(body.Code))
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": conn})
}

func (s *Service) handleDisconnectConnection(w http.ResponseWriter, r *http.Request, p Principal) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeDocSyncError(w, userErr(ErrInvalid, "INVALID_ID", "Connection ID is required."))
		return
	}
	if err := s.DisconnectConnection(r.Context(), p, id); err != nil {
		writeDocSyncError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleBrowseConnection(w http.ResponseWriter, r *http.Request, p Principal) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeDocSyncError(w, userErr(ErrInvalid, "INVALID_ID", "Connection ID is required."))
		return
	}
	q := r.URL.Query()
	result, err := s.BrowseConnection(r.Context(), p, id, q.Get("parentId"), q.Get("query"), q.Get("cursor"))
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Service) handleListBindings(w http.ResponseWriter, r *http.Request, p Principal) {
	items, err := s.ListBindings(r.Context(), p)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bindings": items})
}

func (s *Service) handleCreateBinding(w http.ResponseWriter, r *http.Request, p Principal) {
	var input CreateBindingInput
	if err := decodeBoundedJSON(w, r, maxSmallJSONBodyBytes, &input); err != nil {
		writeDocSyncError(w, err)
		return
	}
	binding, err := s.CreateBinding(r.Context(), p, input)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, binding)
}

func (s *Service) handleUpdateBinding(w http.ResponseWriter, r *http.Request, p Principal) {
	id := strings.TrimSpace(r.PathValue("id"))
	var patch UpdateBindingInput
	if err := decodeBoundedJSON(w, r, maxSmallJSONBodyBytes, &patch); err != nil {
		writeDocSyncError(w, err)
		return
	}
	binding, err := s.UpdateBinding(r.Context(), p, id, patch)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, binding)
}

func (s *Service) handleDeleteBinding(w http.ResponseWriter, r *http.Request, p Principal) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.DeleteBinding(r.Context(), p, id); err != nil {
		writeDocSyncError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleTriggerSync(w http.ResponseWriter, r *http.Request, p Principal) {
	id := strings.TrimSpace(r.PathValue("id"))
	queued, err := s.TriggerManualSync(r.Context(), p, id)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	status := http.StatusOK
	if queued {
		status = http.StatusAccepted
	}
	writeJSON(w, status, map[string]any{"queued": queued, "bindingId": id})
}

func (s *Service) handleGetChanges(w http.ResponseWriter, r *http.Request, p Principal) {
	q := r.URL.Query()
	var cursor int64
	if raw := strings.TrimSpace(q.Get("cursor")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			writeDocSyncError(w, userErr(ErrInvalid, "INVALID_CURSOR", "cursor must be a non-negative integer."))
			return
		}
		cursor = parsed
	}
	limit := defaultChangesLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > maxChangesLimit {
			writeDocSyncError(w, userErr(ErrInvalid, "INVALID_LIMIT", "limit must be between 1 and 200."))
			return
		}
		limit = parsed
	}
	resp, err := s.GetChanges(r.Context(), p, cursor, limit)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handleCreateItem(w http.ResponseWriter, r *http.Request, p Principal) {
	bindingID := strings.TrimSpace(r.PathValue("bindingId"))
	var input CreateItemInput
	if err := decodeBoundedJSON(w, r, maxDocSyncWriteBodyBytes, &input); err != nil {
		writeDocSyncError(w, err)
		return
	}
	if input.IdempotencyKey == "" {
		input.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	item, err := s.CreateItemInBinding(r.Context(), p, bindingID, input)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Service) handlePushItem(w http.ResponseWriter, r *http.Request, p Principal) {
	itemID := strings.TrimSpace(r.PathValue("id"))
	var input PushItemInput
	if err := decodeBoundedJSON(w, r, maxDocSyncWriteBodyBytes, &input); err != nil {
		writeDocSyncError(w, err)
		return
	}
	if input.IdempotencyKey == "" {
		input.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	res, err := s.PushItem(r.Context(), p, itemID, input)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) handleResolveConflict(w http.ResponseWriter, r *http.Request, p Principal) {
	itemID := strings.TrimSpace(r.PathValue("id"))
	var input ResolveConflictInput
	if err := decodeBoundedJSON(w, r, maxDocSyncWriteBodyBytes, &input); err != nil {
		writeDocSyncError(w, err)
		return
	}
	if input.IdempotencyKey == "" {
		input.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	res, err := s.ResolveConflict(r.Context(), p, itemID, input)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) handleExportArtifact(w http.ResponseWriter, r *http.Request, p Principal) {
	var input ExportArtifactInput
	if err := decodeBoundedJSON(w, r, maxDocSyncWriteBodyBytes, &input); err != nil {
		writeDocSyncError(w, err)
		return
	}
	if input.IdempotencyKey == "" {
		input.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	res, err := s.ExportArtifactToConnection(r.Context(), p, input)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Service) handleNotionWebhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeDocSyncError(w, userErr(ErrPayloadTooLarge, "WEBHOOK_TOO_LARGE", "Webhook payload exceeds size limit."))
			return
		}
		writeDocSyncError(w, userErr(ErrInvalid, "INVALID_WEBHOOK_PAYLOAD", "Failed to read webhook payload."))
		return
	}
	res, err := s.HandleNotionWebhook(r.Context(), body, r.Header.Get("X-Notion-Signature"))
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) handleGoogleDriveWebhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 4096))
	_, err := s.HandleGoogleDriveWebhook(
		r.Context(),
		r.Header.Get("X-Goog-Channel-ID"),
		r.Header.Get("X-Goog-Resource-ID"),
		r.Header.Get("X-Goog-Resource-State"),
		r.Header.Get("X-Goog-Channel-Token"),
	)
	if err != nil {
		writeDocSyncError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeBoundedJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if r.Body == nil {
		return io.EOF
	}
	if r.ContentLength > maxBytes {
		return userErr(ErrPayloadTooLarge, "PAYLOAD_TOO_LARGE", "Request body exceeds maximum allowed size.")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return io.EOF
		}
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return userErr(ErrPayloadTooLarge, "PAYLOAD_TOO_LARGE", "Request body exceeds maximum allowed size.")
		}
		return userErr(ErrInvalid, "INVALID_JSON", "Invalid JSON request body.")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeDocSyncError(w http.ResponseWriter, err error) {
	var conflictErr *ConflictError
	if errors.As(err, &conflictErr) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":    conflictErr.Error(),
			"code":     "SYNC_CONFLICT",
			"conflict": conflictErr.Conflict,
		})
		return
	}

	status := http.StatusInternalServerError
	code := "INTERNAL_ERROR"
	message := "Internal DocSync error."

	var ue *UserError
	if errors.As(err, &ue) {
		if ue.Code != "" {
			code = ue.Code
		}
		if ue.Message != "" {
			message = ue.Message
		}
	}

	switch {
	case errors.Is(err, ErrUnauthorized):
		status = http.StatusUnauthorized
		if code == "INTERNAL_ERROR" {
			code = "UNAUTHORIZED"
			message = "Unauthorized."
		}
	case errors.Is(err, ErrForbidden):
		status = http.StatusForbidden
		if code == "INTERNAL_ERROR" {
			code = "FORBIDDEN"
			message = "Forbidden."
		}
	case errors.Is(err, ErrNotFound):
		status = http.StatusNotFound
		if code == "INTERNAL_ERROR" {
			code = "NOT_FOUND"
			message = "Not found."
		}
	case errors.Is(err, ErrPayloadTooLarge):
		status = http.StatusRequestEntityTooLarge
		if code == "INTERNAL_ERROR" {
			code = "PAYLOAD_TOO_LARGE"
			message = "Request payload too large."
		}
	case errors.Is(err, ErrInvalid):
		status = http.StatusBadRequest
		if code == "INTERNAL_ERROR" {
			code = "INVALID_INPUT"
			message = "Invalid request."
		}
	case errors.Is(err, ErrIdempotencyDiff):
		status = http.StatusConflict
		if code == "INTERNAL_ERROR" {
			code = "IDEMPOTENCY_KEY_REUSED"
			message = "Idempotency key was already used with a different request."
		}
	case errors.Is(err, ErrConflict):
		status = http.StatusConflict
		if code == "INTERNAL_ERROR" {
			code = "CONFLICT"
			message = "Conflict."
		}
	case errors.Is(err, ErrReadOnly):
		status = http.StatusUnprocessableEntity
		if code == "INTERNAL_ERROR" {
			code = "READ_ONLY"
			message = "Document is read-only."
		}
	case errors.Is(err, ErrProviderRevoked):
		status = http.StatusFailedDependency
		if code == "INTERNAL_ERROR" {
			code = "NEEDS_RECONNECT"
			message = "Provider connection expired or was revoked. Reconnect to continue syncing."
		}
	case errors.Is(err, ErrRateLimited):
		status = http.StatusTooManyRequests
		if code == "INTERNAL_ERROR" {
			code = "RATE_LIMITED"
			message = "Rate limit exceeded."
		}
	case errors.Is(err, ErrUnavailable):
		status = http.StatusServiceUnavailable
		if code == "INTERNAL_ERROR" {
			code = "SERVICE_UNAVAILABLE"
			message = "DocSync service is temporarily unavailable."
		}
	}

	writeJSON(w, status, map[string]any{
		"error": message,
		"code":  code,
	})
}
