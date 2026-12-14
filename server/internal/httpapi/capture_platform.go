package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/httpguard"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

func extractRunnerBearerToken(r *http.Request) (string, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	token, hasPrefix := strings.CutPrefix(auth, "Bearer ")
	token = strings.TrimSpace(token)
	if !hasPrefix || len(token) < 16 {
		return "", false
	}
	return token, true
}

// PrivateRunnerHeartbeatHandler serves runner-token-authenticated heartbeats on
// the public API listener so outbound-only VPC runners can report liveness.
func PrivateRunnerHeartbeatHandler(configuration any) http.Handler {
	store, ok := configuration.(capturePlatformStore)
	if !ok {
		return http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := extractRunnerBearerToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "runner bearer token required")
			return
		}
		ctx := context.WithValue(r.Context(), runnerTokenCtxKey{}, token)
		ctx = tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
			Reason:    "httpapi:private-runner",
			Source:    "httpapi",
			RequestID: httpguard.RequestIDFromContext(r.Context()),
		})
		heartbeatPrivateRunner(w, r.WithContext(ctx), store)
	})
}

type capturePlatformStore interface {
	CreateEnvironmentProfile(context.Context, product.Actor, product.CreateEnvironmentProfileInput) (*product.EnvironmentProfileRecord, error)
	ListEnvironmentProfiles(context.Context, product.Actor) ([]product.EnvironmentProfileRecord, error)
	UpdateEnvironmentProfile(context.Context, product.Actor, string, product.UpdateEnvironmentProfileInput) (*product.EnvironmentProfileRecord, error)
	DeleteEnvironmentProfile(context.Context, product.Actor, string) error

	UpdateCaptureConnection(context.Context, product.Actor, string, product.UpdateCaptureConnectionInput) (*product.CaptureConnectionRecord, error)
	UpsertCaptureSecret(context.Context, product.Actor, string, product.UpsertCaptureSecretInput) (*product.CaptureSecretRecord, error)
	ListCaptureSecrets(context.Context, product.Actor, string) ([]product.CaptureSecretRecord, error)
	RevokeCaptureSecret(context.Context, product.Actor, string, string) error
	DiscoverConnectionLoginRecipe(context.Context, product.Actor, string) (*browser.VaultLoginRecipe, error)

	GetCaptureQualityReport(context.Context, product.Actor, string) (*product.CaptureQualityReportRecord, error)
	ListCaptureQualityReportsForJob(context.Context, product.Actor, string) ([]product.CaptureQualityReportRecord, error)

	RegisterPrivateRunner(context.Context, product.Actor, product.RegisterPrivateRunnerInput) (*product.RegisterPrivateRunnerResult, error)
	ListPrivateRunners(context.Context, product.Actor) ([]product.PrivateRunnerRecord, error)
	RevokePrivateRunner(context.Context, product.Actor, string) error
	HeartbeatPrivateRunner(context.Context, string, string, string) (*product.PrivateRunnerRecord, error)

	CreateFeatureFlagSource(context.Context, product.Actor, product.CreateFeatureFlagSourceInput) (*product.FeatureFlagSourceRecord, error)
	ListFeatureFlagSources(context.Context, product.Actor) ([]product.FeatureFlagSourceRecord, error)
	DeleteFeatureFlagSource(context.Context, product.Actor, string) error
	IngestFeatureFlagWebhook(context.Context, string, string, []byte) (bool, error)

	ProbeCaptureURL(context.Context, product.Actor, string) (*product.CaptureProbeResult, error)
	BatchCreateDiscoveredSurfaces(context.Context, product.Actor, string, []product.BatchDiscoveredRouteInput) (*product.BatchDiscoveredSurfacesResult, error)
	RequestCaptureMotionClip(context.Context, product.Actor, string) (*product.MotionClipRequestResult, error)
}

func (s *Server) registerCapturePlatform(mux *http.ServeMux) {
	store, ok := s.configuration.(capturePlatformStore)
	if !ok {
		return
	}
	authed := func(pattern string, fn func(http.ResponseWriter, *http.Request, capturePlatformStore)) {
		mux.Handle(pattern, s.authenticateProduct(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fn(w, r, store)
		})))
	}

	// Environment profiles & URL onboarding auto-probe
	authed("GET /v1/environments", listEnvironmentProfiles)
	authed("POST /v1/environments", createEnvironmentProfile)
	authed("PATCH /v1/environments/{id}", updateEnvironmentProfile)
	authed("DELETE /v1/environments/{id}", deleteEnvironmentProfile)
	authed("POST /v1/capture/probe-url", probeCaptureURL)

	// Editable connections, AWS KMS credential vault, login discovery, batch surfaces, quality reports, motion clips
	authed("PATCH /v1/capture/connections/{id}", updateCaptureConnection)
	authed("GET /v1/capture/connections/{id}/secrets", listCaptureSecrets)
	authed("POST /v1/capture/connections/{id}/secrets", upsertCaptureSecret)
	authed("DELETE /v1/capture/connections/{id}/secrets/{secretId}", revokeCaptureSecret)
	authed("POST /v1/capture/connections/{id}/discover-login", discoverConnectionLogin)
	authed("POST /v1/capture/connections/{id}/batch-surfaces", batchCreateDiscoveredSurfaces)
	authed("GET /v1/capture/quality/{attemptId}", getCaptureQualityReport)
	authed("GET /v1/capture/jobs/{id}/quality", listCaptureJobQualityReports)
	authed("POST /v1/capture/jobs/{id}/motion-clip", requestCaptureMotionClip)

	// Private VPC outbound-only runners
	authed("GET /v1/private-runners", listPrivateRunners)
	authed("POST /v1/private-runners", registerPrivateRunner)
	authed("POST /v1/private-runners/{id}/revoke", revokePrivateRunner)
	// Runner heartbeat authenticates with the runner's own bearer token (never workspace cookie).
	mux.Handle("POST /v1/private-runners/{id}/heartbeat", s.authenticatePrivateRunner(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		heartbeatPrivateRunner(w, r, store)
	})))

	// Feature flag rollout sources (LaunchDarkly & PostHog)
	authed("GET /v1/feature-flag-sources", listFeatureFlagSources)
	authed("POST /v1/feature-flag-sources", createFeatureFlagSource)
	authed("DELETE /v1/feature-flag-sources/{id}", deleteFeatureFlagSource)
	mux.Handle("POST /v1/internal/feature-flag-webhooks/{id}", s.authenticateService(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ingestFeatureFlagWebhook(w, r, store)
	})))
}

func listEnvironmentProfiles(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	items, err := store.ListEnvironmentProfiles(r.Context(), workspaceActor(r))
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"environments": items})
}

func createEnvironmentProfile(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	var input product.CreateEnvironmentProfileInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	item, err := store.CreateEnvironmentProfile(r.Context(), workspaceActor(r), input)
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"environment": item})
}

func updateEnvironmentProfile(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	var input product.UpdateEnvironmentProfileInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	item, err := store.UpdateEnvironmentProfile(r.Context(), workspaceActor(r), r.PathValue("id"), input)
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"environment": item})
}

func deleteEnvironmentProfile(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	if err := store.DeleteEnvironmentProfile(r.Context(), workspaceActor(r), r.PathValue("id")); err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func updateCaptureConnection(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	var input product.UpdateCaptureConnectionInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	conn, err := store.UpdateCaptureConnection(r.Context(), workspaceActor(r), r.PathValue("id"), input)
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": conn})
}

func listCaptureSecrets(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	items, err := store.ListCaptureSecrets(r.Context(), workspaceActor(r), r.PathValue("id"))
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secrets": items})
}

func upsertCaptureSecret(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	var input product.UpsertCaptureSecretInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	item, err := store.UpsertCaptureSecret(r.Context(), workspaceActor(r), r.PathValue("id"), input)
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{"secret": item})
}

func revokeCaptureSecret(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	if err := store.RevokeCaptureSecret(r.Context(), workspaceActor(r), r.PathValue("id"), r.PathValue("secretId")); err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

func discoverConnectionLogin(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(45 * time.Second))
	recipe, err := store.DiscoverConnectionLoginRecipe(r.Context(), workspaceActor(r), r.PathValue("id"))
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"loginRecipe": recipe})
}

func getCaptureQualityReport(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	report, err := store.GetCaptureQualityReport(r.Context(), workspaceActor(r), r.PathValue("attemptId"))
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": report})
}

func listCaptureJobQualityReports(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	reports, err := store.ListCaptureQualityReportsForJob(r.Context(), workspaceActor(r), r.PathValue("id"))
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reports": reports})
}

func listPrivateRunners(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	items, err := store.ListPrivateRunners(r.Context(), workspaceActor(r))
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runners": items})
}

func registerPrivateRunner(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	var input product.RegisterPrivateRunnerInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	res, err := store.RegisterPrivateRunner(r.Context(), workspaceActor(r), input)
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, res)
}

func revokePrivateRunner(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	if err := store.RevokePrivateRunner(r.Context(), workspaceActor(r), r.PathValue("id")); err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

type runnerTokenCtxKey struct{}

func (s *Server) authenticatePrivateRunner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := extractRunnerBearerToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "missing runner bearer token")
			return
		}
		ctx := context.WithValue(r.Context(), runnerTokenCtxKey{}, token)
		ctx = tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
			Reason:    "httpapi:private-runner",
			Source:    "httpapi",
			RequestID: httpguard.RequestIDFromContext(r.Context()),
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func heartbeatPrivateRunner(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	token, _ := r.Context().Value(runnerTokenCtxKey{}).(string)
	if token == "" {
		writeError(w, http.StatusUnauthorized, "missing runner bearer token")
		return
	}
	var body struct {
		Version string `json:"version"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeDecodeError(w, err, "invalid heartbeat payload")
		return
	}
	runner, err := store.HeartbeatPrivateRunner(r.Context(), r.PathValue("id"), token, body.Version)
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runner": runner})
}

func listFeatureFlagSources(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	items, err := store.ListFeatureFlagSources(r.Context(), workspaceActor(r))
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": items})
}

func createFeatureFlagSource(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	var input product.CreateFeatureFlagSourceInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	item, err := store.CreateFeatureFlagSource(r.Context(), workspaceActor(r), input)
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"source": item})
}

func deleteFeatureFlagSource(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	if err := store.DeleteFeatureFlagSource(r.Context(), workspaceActor(r), r.PathValue("id")); err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func ingestFeatureFlagWebhook(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	var envelope struct {
		Signature string `json:"signature"`
		Body      string `json:"body"`
	}
	if err := decodeJSON(r, &envelope); err != nil {
		writeError(w, http.StatusBadRequest, "invalid webhook envelope")
		return
	}
	if len(envelope.Body) > 256<<10 {
		writeError(w, http.StatusRequestEntityTooLarge, "webhook payload too large")
		return
	}
	accepted, err := store.IngestFeatureFlagWebhook(r.Context(), r.PathValue("id"), strings.TrimSpace(envelope.Signature), []byte(envelope.Body))
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"accepted": accepted})
}

func probeCaptureURL(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	var body struct {
		URL string `json:"url"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	result, err := store.ProbeCaptureURL(r.Context(), workspaceActor(r), body.URL)
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"probe": result})
}

func batchCreateDiscoveredSurfaces(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	var body struct {
		Routes []product.BatchDiscoveredRouteInput `json:"routes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	result, err := store.BatchCreateDiscoveredSurfaces(r.Context(), workspaceActor(r), r.PathValue("id"), body.Routes)
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func requestCaptureMotionClip(w http.ResponseWriter, r *http.Request, store capturePlatformStore) {
	result, err := store.RequestCaptureMotionClip(r.Context(), workspaceActor(r), r.PathValue("id"))
	if err != nil {
		writeCaptureError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}
