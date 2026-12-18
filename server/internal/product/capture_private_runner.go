package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/brandkit"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/captureattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/capturejob"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/capturerecipe"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformappconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformenvironmentprofile"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/predicate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/privaterunnernode"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/productsurface"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releaseautomationrun"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/surfacecapture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/pii"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/privaterunner"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/quality"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/media"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/videoprocessing"
	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

const (
	maxPrivateCaptureBytes = 20 << 20
	privateUploadTTL       = 10 * time.Minute
	motionClipURLTTL       = 20 * time.Minute
)

var probeHTTPClient = &http.Client{
	Timeout:   8 * time.Second,
	Transport: publicnet.Transport(),
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func (c *Configuration) probeClient() *http.Client {
	if c.web == nil {
		return probeHTTPClient
	}
	cp := *c.web
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cp
}

type expiringUploadSigner interface {
	SignUploadFor(ctx context.Context, key, mediaType string, expires time.Duration) (string, error)
}

type expiringDownloadSigner interface {
	SignDownloadFor(ctx context.Context, key string, expires time.Duration) (string, error)
}

func (c *Configuration) signUploadFor(ctx context.Context, key, mediaType string, expires time.Duration) (string, error) {
	if s, ok := c.objects.(expiringUploadSigner); ok {
		return s.SignUploadFor(ctx, key, mediaType, expires)
	}
	return c.objects.SignUpload(ctx, key, mediaType)
}

func (c *Configuration) signDownloadFor(ctx context.Context, key string, expires time.Duration) (string, error) {
	if s, ok := c.objects.(expiringDownloadSigner); ok {
		return s.SignDownloadFor(ctx, key, expires)
	}
	return c.objects.SignDownload(ctx, key)
}

// PrivateCaptureDispatch carries the secret-free Temporal dispatch descriptor
// returned by RunCaptureJob when a job targets an outbound-only VPC runner.
type PrivateCaptureDispatch struct {
	TaskQueue     string             `json:"taskQueue"`
	RunnerID      string             `json:"runnerId"`
	AttemptID     string             `json:"attemptId"`
	FencingToken  int64              `json:"fencingToken"`
	StagingObjKey string             `json:"stagingObjKey"`
	Task          privaterunner.Task `json:"task"`
}

// MotionClipDispatcher starts server-side branded MP4 launch clip rendering on
// the isolated video-worker Temporal task queue.
type MotionClipDispatcher interface {
	StartMotionClip(ctx context.Context, workflowID, org, assetID string, req videoprocessing.MotionClipRequest) error
}

// CaptureCompletedSignaler wakes a waiting ReleaseAutomationWorkflow immediately
// (including recovered runs with recoveryAttempt > 0) when a capture job
// transitions to a terminal or parked phase.
type CaptureCompletedSignaler interface {
	SignalCaptureCompleted(ctx context.Context, org, runID string, recoveryAttempt int, jobID string) error
}

// WithBrowserSemaphore attaches an optional cross-service Redis browser
// concurrency governor shared with web design renders.
func (c *Configuration) WithBrowserSemaphore(sem capture.BrowserSemaphore) *Configuration {
	c.browserSemaphore = sem
	return c
}

// WithMotionClipDispatcher enables server-side branded MP4 launch clip workflows.
func (c *Configuration) WithMotionClipDispatcher(d MotionClipDispatcher) *Configuration {
	c.motionClips = d
	return c
}

// WithCaptureCompletedSignaler enables Signal-driven release automation wakeup.
func (c *Configuration) WithCaptureCompletedSignaler(s CaptureCompletedSignaler) *Configuration {
	c.captureSignaler = s
	return c
}

func (c *Configuration) notifyCaptureCompleted(ctx context.Context, job *ent.CaptureJob) {
	if c.captureSignaler == nil || job == nil {
		return
	}
	sigCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	org := job.OrganizationID
	signaled := false
	if job.TriggerRunID != nil && strings.TrimSpace(*job.TriggerRunID) != "" {
		runID := strings.TrimSpace(*job.TriggerRunID)
		run, err := c.client.ReleaseAutomationRun.Query().Where(
			releaseautomationrun.ID(runID),
			releaseautomationrun.OrganizationID(org),
			releaseautomationrun.StatusIn("queued", "running"),
		).Only(sigCtx)
		if err == nil && run != nil {
			signaled = true
			if sErr := c.captureSignaler.SignalCaptureCompleted(sigCtx, org, run.ID, run.RecoveryAttempt, job.ID); sErr != nil {
				slog.Debug("capture completion signal skipped", "job", job.ID, "run", run.ID, "err", sErr)
			}
		}
	}
	// When a deployment-admitted capture job had TriggerRunID == nil and was
	// awaited by one or more active release automation runs, wake them all.
	if !signaled && job.DeploymentEventID != nil {
		runs, err := c.client.ReleaseAutomationRun.Query().Where(
			releaseautomationrun.OrganizationID(org),
			releaseautomationrun.StatusIn("queued", "running"),
		).Order(ent.Desc(releaseautomationrun.FieldCreatedAt)).Limit(10).All(sigCtx)
		if err == nil {
			for _, run := range runs {
				if sErr := c.captureSignaler.SignalCaptureCompleted(sigCtx, org, run.ID, run.RecoveryAttempt, job.ID); sErr != nil {
					slog.Debug("capture completion signal skipped", "job", job.ID, "run", run.ID, "err", sErr)
				}
			}
		}
	}
}

// preparePrivateCapture builds a secret-free PrivateCaptureDispatch for an
// ONLINE private VPC runner bound to the connection's environment profile.
// When a profile pins a specific PrivateRunnerID, it fails closed rather than
// falling back to another VPC runner in the organization.
func (c *Configuration) preparePrivateCapture(ctx context.Context, claim *captureClaim, target browser.Target, recipe browser.Recipe, cached []browser.CompiledStep) (*CaptureJobOutcome, error) {
	if c.objects == nil {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ProviderUnavailable})
	}
	org := claim.job.OrganizationID
	var runner *ent.PrivateRunnerNode
	var err error
	pinned := false
	if claim.connection.EnvironmentProfileID != nil && *claim.connection.EnvironmentProfileID != "" {
		prof, pErr := c.client.PlatformEnvironmentProfile.Query().Where(
			platformenvironmentprofile.ID(*claim.connection.EnvironmentProfileID),
			platformenvironmentprofile.OrganizationID(org),
		).Only(ctx)
		if pErr == nil && prof.PrivateRunnerID != nil && *prof.PrivateRunnerID != "" {
			pinned = true
			runner, err = c.client.PrivateRunnerNode.Query().Where(
				privaterunnernode.ID(*prof.PrivateRunnerID),
				privaterunnernode.OrganizationID(org),
				privaterunnernode.StatusEQ(privaterunnernode.StatusONLINE),
				privaterunnernode.RevokedAtIsNil(),
			).Only(ctx)
		}
	}
	if !pinned && runner == nil && (err == nil || ent.IsNotFound(err)) {
		runner, err = c.client.PrivateRunnerNode.Query().Where(
			privaterunnernode.OrganizationID(org),
			privaterunnernode.StatusEQ(privaterunnernode.StatusONLINE),
			privaterunnernode.RevokedAtIsNil(),
		).Order(ent.Desc(privaterunnernode.FieldLastHeartbeatAt)).First(ctx)
	}
	if err != nil || runner == nil {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ProviderUnavailable})
	}
	// Require a recent heartbeat within the last 5 minutes so jobs fail closed
	// rather than hanging on an offline VPC runner queue.
	if runner.LastHeartbeatAt == nil || time.Since(*runner.LastHeartbeatAt) > 5*time.Minute {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ProviderUnavailable})
	}

	stagingKey := fmt.Sprintf("private-capture/%s/%s.png", org, claim.attempt.ID)
	uploadURL, err := c.signUploadFor(ctx, stagingKey, "image/png", privateUploadTTL)
	if err != nil || strings.TrimSpace(uploadURL) == "" {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ProviderUnavailable})
	}
	expected := ""
	if claim.job.ExpectedRevision != nil {
		expected = *claim.job.ExpectedRevision
	}
	// Record provider identity WITHOUT stamping a synthetic BrowserSessionID so
	// ReclaimCaptureResources never calls Browserbase/Cloudflare Close on it.
	if err := c.client.CaptureAttempt.UpdateOneID(claim.attempt.ID).
		SetProvider("private_runner:" + runner.ID).Exec(ctx); err != nil {
		return nil, err
	}
	return &CaptureJobOutcome{
		Done: false,
		PrivateDispatch: &PrivateCaptureDispatch{
			TaskQueue:     runner.TaskQueue,
			RunnerID:      runner.ID,
			AttemptID:     claim.attempt.ID,
			FencingToken:  claim.token,
			StagingObjKey: stagingKey,
			Task: privaterunner.Task{
				ConnectionID:      claim.connection.ID,
				CachedSteps:       browser.PrivateRoute(cached),
				ReleaseChange:     optionalText(claim.job.ObjectiveEvidence),
				JobID:             claim.job.ID,
				AttemptID:         claim.attempt.ID,
				TargetOrigin:      target.EffectiveOrigin(),
				ProtectedPath:     target.ProtectedPath,
				ExpectedAccount:   target.ExpectedAccount,
				IdentitySelector:  target.IdentitySelector,
				Recipe:            recipe,
				ApprovedHosts:     target.Hosts,
				ExpectedRevision:  expected,
				UploadURL:         uploadURL,
				UploadContentType: "image/png",
			},
		},
	}, nil
}

// CompletePrivateCaptureAttempt ingests the PNG uploaded by a VPC shots-runner
// into R2, runs Stage-1 pixel/PII/dHash quality gates and Stage-2 6-check binary
// VLM verification, and commits or fails the CaptureJob through the canonical path.
// The staging object is deleted ONLY once a terminal outcome is committed (retErr == nil)
// so retryable activity errors never destroy the uploaded screenshot.
func (c *Configuration) CompletePrivateCaptureAttempt(ctx context.Context, org, jobID string, dispatch PrivateCaptureDispatch, res privaterunner.Result) (outcome *CaptureJobOutcome, retErr error) {
	ctx = ensureOrgViewer(ctx, org)
	cleanup := context.WithoutCancel(ctx)
	if dispatch.StagingObjKey != "" && c.objects != nil {
		defer func() {
			if retErr == nil {
				_ = c.objects.Delete(cleanup, dispatch.StagingObjKey)
			}
		}()
	}
	attempt, err := c.client.CaptureAttempt.Query().Where(captureattempt.ID(dispatch.AttemptID), captureattempt.OrganizationID(org), captureattempt.CaptureJobID(jobID), captureattempt.FencingToken(dispatch.FencingToken)).Only(ctx)
	if ent.IsNotFound(err) {
		return captureDone(), nil
	}
	if err != nil {
		return nil, err
	}
	job, err := c.client.CaptureJob.Query().Where(capturejob.ID(jobID), capturejob.OrganizationID(org)).Only(ctx)
	if ent.IsNotFound(err) {
		return captureDone(), nil
	}
	if err != nil {
		return nil, err
	}
	// Temporal can redeliver completion after the commit and staging cleanup.
	// Return the original scheduling decision without re-reading the object.
	if job.AppConnectionID == nil || job.FencingToken != dispatch.FencingToken {
		return captureDone(), nil
	}
	if attempt.Status != captureattempt.StatusRUNNING || job.Phase != capturejob.PhaseRUNNING {
		return completedAttemptOutcome(job, dispatch.FencingToken), nil
	}
	conn, err := c.client.PlatformAppConnection.Query().Where(platformappconnection.ID(*job.AppConnectionID), platformappconnection.OrganizationID(org)).Only(ctx)
	if err != nil {
		return nil, err
	}
	recipeRow, err := c.client.CaptureRecipe.Query().Where(capturerecipe.ID(job.RecipeID), capturerecipe.OrganizationID(org)).Only(ctx)
	if err != nil {
		return nil, err
	}
	claim := &captureClaim{job: job, attempt: attempt, connection: conn, recipe: recipeRow, token: dispatch.FencingToken}
	_ = c.client.CaptureAttempt.UpdateOneID(attempt.ID).SetBrowserClosedAt(time.Now().UTC()).Exec(cleanup)

	if res.FailureCode != "" {
		// The runner is customer-operated. Never persist or log arbitrary error
		// strings from a private environment as public attempt diagnostics.
		code := browser.Code(res.FailureCode)
		if !validCaptureRunnerFailure(code) {
			code = browser.ImageInvalid
		}
		if code == browser.ProviderUnavailable {
			switch stage := captureattempt.FailureStage(res.FailureStage); stage {
			case captureattempt.FailureStageAllocation, captureattempt.FailureStageStorage:
				claim.stage = stage
			}
		}
		return c.failCapture(ctx, claim, &browser.Failure{Code: code})
	}
	if !res.Uploaded || c.objects == nil || dispatch.StagingObjKey == "" {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ImageInvalid})
	}
	rc, err := c.openObject(ctx, dispatch.StagingObjKey)
	if err != nil {
		if errors.Is(err, media.ErrObjectNotFound) {
			return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ImageInvalid})
		}
		return nil, err
	}
	imgBytes, err := io.ReadAll(io.LimitReader(rc, maxPrivateCaptureBytes+1))
	_ = rc.Close()
	if err != nil {
		return nil, err
	}
	if len(imgBytes) == 0 || len(imgBytes) > maxPrivateCaptureBytes {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ImageInvalid})
	}
	recipe, err := decodeCaptureRecipe(recipeRow)
	if err != nil {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.RecipeInvalid})
	}
	result := &browser.RunResult{
		CompiledSteps:    browser.PrivateRoute(res.CompiledSteps),
		CacheHit:         res.CacheHit && len(dispatch.Task.CachedSteps) > 0,
		Image:            imgBytes,
		SourcePath:       res.SourcePath,
		ObservedRevision: res.ObservedRevision,
		Focus:            res.Focus,
		ClickPoints:      res.ClickPoints,
		BrokenImages:     res.BrokenImages,
		HTTPErrors:       res.HTTPErrors,
		RefusedRequests:  res.RefusedRequests,
	}
	return c.evaluateAndCommitCapture(ctx, claim, recipe, result, nil, dispatch.Task.TargetOrigin, false, claim.routeKey(recipe, dispatch.Task.TargetOrigin), res.PIIFindings)
}

// verifyDeploymentTargetReady executes 2 consecutive lightweight readiness
// probes (spaced 2s apart) over the shared publicnet probeHTTPClient before
// opening a billed browser session for ephemeral preview or readiness-gated
// deployment jobs.
func (c *Configuration) verifyDeploymentTargetReady(ctx context.Context, target browser.Target) bool {
	path := strings.TrimSpace(target.ProtectedPath)
	if path == "" {
		path = "/"
	} else if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	probeURL := strings.TrimRight(target.EffectiveOrigin(), "/") + path
	client := c.probeClient()
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false
			case <-timer.C:
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
		if err != nil {
			return false
		}
		req.Header.Set("User-Agent", "Shots-ReadinessProbe/1.0")
		if parsed, pErr := url.Parse(probeURL); pErr == nil {
			for _, h := range target.AccessHeaders {
				if browser.HostApproved(parsed.Hostname(), h.TargetHosts) {
					req.Header.Set(h.Name, h.Value)
				}
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		// Accept 2xx or 3xx (e.g. redirect to sign-in page proves edge deployment is live).
		// Reject 5xx, 404, 408, or 429 (deployment still propagating or rate-limited).
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests {
			return false
		}
	}
	return true
}

// CaptureProbeResult describes what Shots detected when probing a customer's
// staging or production URL during onboarding.
type CaptureProbeResult struct {
	URL                   string `json:"url"`
	Reachable             bool   `json:"reachable"`
	StatusCode            int    `json:"statusCode"`
	DetectedProtection    string `json:"detectedProtection"` // none | vercel_protection | cloudflare_access | waf_challenge | private_network | unreachable
	RecommendedRuntime    string `json:"recommendedRuntime"` // browserbase | cloudflare | private_runner
	RecommendedHeaderType string `json:"recommendedHeaderType,omitempty"`
	RecommendedHeaderName string `json:"recommendedHeaderName,omitempty"`
	Summary               string `json:"summary"`
	SetupSnippet          string `json:"setupSnippet,omitempty"`
}

func isPrivateProbeHost(cleanURL, hostname string) bool {
	if !capture.PublicPageURL(cleanURL) {
		return true
	}
	if addr, err := netip.ParseAddr(strings.Trim(hostname, "[]")); err == nil {
		return !publicnet.IsPublic(addr.Unmap())
	}
	return strings.HasSuffix(strings.ToLower(hostname), ".internal")
}

// ProbeCaptureURL safely probes a staging or production URL via publicnet to
// detect Vercel Deployment Protection, Cloudflare Access, WAF challenges, or
// private/firewalled VPC hosts so onboarding pre-fills the right settings.
func (c *Configuration) ProbeCaptureURL(ctx context.Context, actor Actor, rawURL string) (*CaptureProbeResult, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" || parsed.User != nil {
		return nil, invalid("Enter a valid https:// staging or app URL.")
	}
	cleanURL := parsed.Scheme + "://" + parsed.Host + parsed.Path
	if parsed.Path == "" {
		cleanURL = parsed.Scheme + "://" + parsed.Host + "/"
	}
	res := &CaptureProbeResult{
		URL:                cleanURL,
		DetectedProtection: "none",
		RecommendedRuntime: browser.RuntimeBrowserbase,
	}
	// Check publicness first: non-public / RFC 1918 / internal DNS names immediately
	// recommend the outbound-only Private VPC Runner.
	if c.web == nil && isPrivateProbeHost(cleanURL, parsed.Hostname()) {
		res.DetectedProtection = "private_network"
		res.RecommendedRuntime = browser.RuntimePrivateRunner
		res.Summary = "This host resolves to a private or firewalled network. Deploy the outbound-only Shots Private VPC Runner inside your VPC."
		res.SetupSnippet = "docker run -d --name shots-runner -e SHOTS_API_URL=https://app.shots.so -e SHOTS_RUNNER_ID=<id> -e SHOTS_RUNNER_TOKEN=<token> -e SHOTS_RUNNER_ALLOWED_HOSTS=" + parsed.Hostname() + " ghcr.io/playbookmediallc/shots-runner:latest"
		return res, nil
	}
	client := c.probeClient()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cleanURL, nil)
	if err != nil {
		return nil, ErrInvalidInput
	}
	req.Header.Set("User-Agent", "Shots-OnboardingProbe/1.0")
	resp, err := client.Do(req)
	if err != nil {
		res.DetectedProtection = "unreachable"
		res.RecommendedRuntime = browser.RuntimePrivateRunner
		res.Summary = "Shots could not reach this URL from the public internet. If it sits behind a VPN or VPC firewall, deploy the outbound-only Private VPC Runner."
		return res, nil
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	bodyLower := strings.ToLower(string(bodyBytes))
	location := strings.ToLower(resp.Header.Get("Location"))
	res.Reachable = true
	res.StatusCode = resp.StatusCode

	switch {
	case (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) &&
		(resp.Header.Get("X-Vercel-Id") != "" || strings.Contains(bodyLower, "vercel") || strings.Contains(location, "vercel.com/sso-api")):
		res.DetectedProtection = "vercel_protection"
		res.RecommendedRuntime = browser.RuntimeBrowserbase
		res.RecommendedHeaderType = "vercel_bypass"
		res.RecommendedHeaderName = "x-vercel-protection-bypass"
		res.Summary = "Detected Vercel Deployment Protection. Add your Vercel Protection Bypass secret as an origin-scoped access header."
	case strings.Contains(location, "cloudflareaccess.com") || resp.Header.Get("Cf-Access-Domain") != "":
		res.DetectedProtection = "cloudflare_access"
		res.RecommendedRuntime = browser.RuntimeBrowserbase
		res.RecommendedHeaderType = "cloudflare_access"
		res.RecommendedHeaderName = "CF-Access-Client-Id"
		res.Summary = "Detected Cloudflare Access Zero Trust. Configure a Cloudflare Access Service Token (CF-Access-Client-Id & CF-Access-Client-Secret)."
	case resp.Header.Get("Cf-Mitigated") == "challenge" || (resp.StatusCode == http.StatusForbidden && (strings.Contains(bodyLower, "attention required") || strings.Contains(bodyLower, "just a moment") || strings.Contains(bodyLower, "verify you are human"))):
		res.DetectedProtection = "waf_challenge"
		res.RecommendedRuntime = browser.RuntimeBrowserbase
		res.RecommendedHeaderType = "shots_waf_verify"
		res.RecommendedHeaderName = "X-Shots-Verify"
		res.Summary = "Detected a WAF or bot challenge. Use Browserbase persistent contexts paired with a custom X-Shots-Verify WAF skip rule."
		res.SetupSnippet = `(http.request.headers["x-shots-verify"][0] eq "<your-32-char-secret>")`
	default:
		res.Summary = fmt.Sprintf("Reachable (HTTP %d). Ready to configure Browserbase persistent contexts and test-account credentials.", resp.StatusCode)
	}
	return res, nil
}

// BatchDiscoveredRouteInput names one discovered route selected during onboarding
// to turn into a linked ProductSurface + DRAFT CaptureRecipe.
type BatchDiscoveredRouteInput struct {
	Path  string `json:"path"`
	Label string `json:"label"`
}

// BatchDiscoveredSurfacesResult reports how many pages & draft recipes were created.
type BatchDiscoveredSurfacesResult struct {
	SurfaceIDs []string `json:"surfaceIds"`
	RecipeIDs  []string `json:"recipeIds"`
}

// BatchCreateDiscoveredSurfaces converts selected discovered routes on an
// authenticated connection into linked ProductSurface + DRAFT CaptureRecipe
// rows in one transaction (zero manual DevTools CSS selectors).
func (c *Configuration) BatchCreateDiscoveredSurfaces(ctx context.Context, actor Actor, connectionID string, routes []BatchDiscoveredRouteInput) (*BatchDiscoveredSurfacesResult, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeAutomationAdmin(ctx, actor); err != nil {
		return nil, err
	}
	if len(routes) == 0 || len(routes) > 20 {
		return nil, invalid("Choose between 1 and 20 discovered routes.")
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	conn, err := tx.PlatformAppConnection.Query().Where(
		platformappconnection.ID(connectionID),
		platformappconnection.OrganizationID(actor.OrganizationID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if conn.Status == platformappconnection.StatusREVOKED {
		return nil, publishing.ErrInvalidState
	}
	out := &BatchDiscoveredSurfacesResult{SurfaceIDs: []string{}, RecipeIDs: []string{}}
	seenPath := map[string]bool{}
	type preparedRoute struct {
		path     string
		label    string
		fullURL  string
		baseSlug string
	}
	prepared := make([]preparedRoute, 0, len(routes))
	baseSlugPreds := make([]predicate.ProductSurface, 0, len(routes)*2)
	seenBaseSlug := make(map[string]struct{}, len(routes))
	labels := make([]string, 0, len(routes))
	seenLabel := make(map[string]struct{}, len(routes))
	for _, rt := range routes {
		p := strings.TrimSpace(rt.Path)
		if p == "" || !strings.HasPrefix(p, "/") || strings.Contains(p, "://") || len(p) > 256 || seenPath[p] {
			continue
		}
		seenPath[p] = true
		label := strings.TrimSpace(rt.Label)
		if label == "" {
			label = strings.Trim(p, "/")
			if label == "" {
				label = "Home"
			}
		}
		if utf8.RuneCountInString(label) > 80 {
			label = string([]rune(label)[:80])
		}
		base := surfaceSlug(label)
		prepared = append(prepared, preparedRoute{
			path:     p,
			label:    label,
			fullURL:  strings.TrimRight(conn.Origin, "/") + p,
			baseSlug: base,
		})
		if _, ok := seenBaseSlug[base]; !ok {
			seenBaseSlug[base] = struct{}{}
			baseSlugPreds = append(baseSlugPreds, productsurface.Slug(base), productsurface.SlugHasPrefix(base+"-"))
		}
		if _, ok := seenLabel[label]; !ok {
			seenLabel[label] = struct{}{}
			labels = append(labels, label)
		}
	}
	if len(prepared) == 0 {
		return nil, invalid("No valid route paths were selected.")
	}
	existingSlugs, sErr := tx.ProductSurface.Query().Where(
		productsurface.OrganizationID(actor.OrganizationID),
		productsurface.Or(baseSlugPreds...),
	).Select(productsurface.FieldSlug).Strings(ctx)
	if sErr != nil {
		return nil, sErr
	}
	takenSlugs := make(map[string]bool, len(existingSlugs)+len(prepared))
	for _, s := range existingSlugs {
		takenSlugs[s] = true
	}
	var maxVersionRows []struct {
		Name string `sql:"name"`
		Max  int    `sql:"max"`
	}
	if err := tx.CaptureRecipe.Query().Where(
		capturerecipe.OrganizationID(actor.OrganizationID),
		capturerecipe.NameIn(labels...),
	).GroupBy(capturerecipe.FieldName).Aggregate(ent.Max(capturerecipe.FieldVersion)).Scan(ctx, &maxVersionRows); err != nil {
		return nil, err
	}
	nextVersion := make(map[string]int, len(maxVersionRows))
	for _, r := range maxVersionRows {
		nextVersion[r.Name] = r.Max
	}

	ownerUserID := projectActor(actor)
	surfaceBuilders := make([]*ent.ProductSurfaceCreate, 0, len(prepared))
	recipeBuilders := make([]*ent.CaptureRecipeCreate, 0, len(prepared))
	for _, item := range prepared {
		slug := item.baseSlug
		for n := 2; takenSlugs[slug]; n++ {
			slug = item.baseSlug + "-" + strconv.Itoa(n)
		}
		takenSlugs[slug] = true

		surfaceID := cuid.New()
		surfaceCreate := tx.ProductSurface.Create().
			SetID(surfaceID).
			SetOrganizationID(actor.OrganizationID).
			SetNillablePlatformOwnerUserID(ownerUserID).
			SetName(item.label).
			SetSlug(slug).
			SetURL(item.fullURL).
			SetEnvironment(conn.Environment).
			SetFeatureTags([]string{strings.ToLower(slug)}).
			SetScreenshotAssetIds([]string{})
		if conn.EnvironmentProfileID != nil {
			surfaceCreate.SetEnvironmentProfileID(*conn.EnvironmentProfileID)
		}
		surfaceBuilders = append(surfaceBuilders, surfaceCreate)

		def := browser.Recipe{
			SchemaVersion:    browser.RecipeSchemaVersion,
			Steps:            []browser.Step{{Kind: browser.StepNavigate, Path: item.path}},
			Markers:          []string{browser.DefaultZeroConfigMarker},
			MaskStyle:        "blur",
			SuppressOverlays: true,
			VerifyWithVision: true,
			Viewport:         browser.Viewport{Width: 1440, Height: 900, Scale: 2},
		}
		defBytes, _ := json.Marshal(def)
		var defMap map[string]any
		_ = json.Unmarshal(defBytes, &defMap)
		recipeHash, hErr := def.Hash()
		if hErr != nil {
			return nil, hErr
		}
		nextVersion[item.label]++
		recipeID := cuid.New()
		recipeBuilders = append(recipeBuilders, tx.CaptureRecipe.Create().
			SetID(recipeID).
			SetOrganizationID(actor.OrganizationID).
			SetName(item.label).
			SetVersion(nextVersion[item.label]).
			SetStatus(capturerecipe.StatusDRAFT).
			SetAppConnectionID(conn.ID).
			SetSurfaceID(surfaceID).
			SetNillableSourceAppID(conn.SourceAppID).
			SetDefinition(defMap).
			SetDefinitionHash(recipeHash))
		out.SurfaceIDs = append(out.SurfaceIDs, surfaceID)
		out.RecipeIDs = append(out.RecipeIDs, recipeID)
	}
	if _, sErr := tx.ProductSurface.CreateBulk(surfaceBuilders...).Save(ctx); sErr != nil {
		return nil, sErr
	}
	if _, rErr := tx.CaptureRecipe.CreateBulk(recipeBuilders...).Save(ctx); rErr != nil {
		return nil, rErr
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.capture_batch_surfaces_created", "platform_app_connection", conn.ID, map[string]any{
		"count": len(out.SurfaceIDs),
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// MotionClipRequestResult reports the queued motion clip workflow and asset ID.
type MotionClipRequestResult struct {
	JobID      string `json:"jobId"`
	WorkflowID string `json:"workflowId"`
	AssetID    string `json:"assetId"`
	Status     string `json:"status"`
}

// RequestCaptureMotionClip triggers server-side branded MP4 launch clip
// rendering via MotionClipOrchestratorWorkflow on the isolated video-worker
// queue from a verified CaptureJob's frames and focus box.
func (c *Configuration) RequestCaptureMotionClip(ctx context.Context, actor Actor, jobID string) (*MotionClipRequestResult, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeRoles(ctx, actor, launchEditRoles...); err != nil {
		return nil, err
	}
	if c.motionClips == nil || c.objects == nil {
		return nil, ErrAuthenticatedCaptureUnavailable
	}
	org := actor.OrganizationID
	job, err := c.client.CaptureJob.Query().Where(capturejob.ID(jobID), capturejob.OrganizationID(org)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if job.Phase != capturejob.PhaseSUCCEEDED {
		return nil, invalid("Only a completed capture job can be turned into a motion launch clip.")
	}
	// Idempotency: if a motion clip asset is already queued or ready on this job,
	// return it rather than launching duplicate FFmpeg encodes.
	if job.MotionClipAssetID != nil && *job.MotionClipAssetID != "" {
		if existing, eErr := c.client.Asset.Query().Where(asset.ID(*job.MotionClipAssetID), asset.OrganizationID(org)).Only(ctx); eErr == nil && existing != nil {
			if existing.Status == asset.StatusPENDING || existing.Status == asset.StatusUPLOADED {
				st := "queued"
				if existing.Status == asset.StatusUPLOADED {
					st = "ready"
				}
				return &MotionClipRequestResult{
					JobID:      job.ID,
					WorkflowID: "capture-motion-clip-" + job.ID + "-" + existing.ID,
					AssetID:    existing.ID,
					Status:     st,
				}, nil
			}
		}
	}
	frameIDs := slices.Clone(job.SequenceAssetIds)
	if len(frameIDs) == 0 && job.AssetID != nil && *job.AssetID != "" {
		frameIDs = []string{*job.AssetID}
	}
	if len(frameIDs) == 0 {
		return nil, invalid("Capture job has no verified frames.")
	}
	if len(frameIDs) > 6 {
		frameIDs = frameIDs[:6]
	}
	rows, err := c.client.Asset.Query().Where(asset.IDIn(frameIDs...), asset.OrganizationID(org)).All(ctx)
	if err != nil {
		return nil, err
	}
	keyByID := make(map[string]string, len(rows))
	for _, row := range rows {
		keyByID[row.ID] = row.ObjectKey
	}
	frameURLs := make([]string, 0, len(frameIDs))
	for _, id := range frameIDs {
		if key := keyByID[id]; key != "" {
			dlURL, sErr := c.signDownloadFor(ctx, key, motionClipURLTTL)
			if sErr != nil || strings.TrimSpace(dlURL) == "" {
				return nil, captureProviderError(sErr)
			}
			frameURLs = append(frameURLs, dlURL)
		}
	}
	if len(frameURLs) == 0 {
		return nil, invalid("Capture frame objects are no longer available in storage.")
	}
	var focusBox *videoprocessing.MotionFocusBox
	if attempt, aErr := c.client.CaptureAttempt.Query().Where(
		captureattempt.CaptureJobID(job.ID),
		captureattempt.OrganizationID(org),
		captureattempt.StatusEQ(captureattempt.StatusSUCCEEDED),
	).Order(ent.Desc(captureattempt.FieldAttemptNumber)).First(ctx); aErr == nil && len(attempt.FocusBox) > 0 {
		focusBox = &videoprocessing.MotionFocusBox{
			X: attempt.FocusBox["x"],
			Y: attempt.FocusBox["y"],
			W: attempt.FocusBox["w"],
			H: attempt.FocusBox["h"],
		}
	}
	bgHex := ""
	if kit, kErr := c.client.BrandKit.Query().Where(brandkit.OrganizationID(org), brandkit.StatusEQ(brandkit.StatusACTIVE)).Order(ent.Desc(brandkit.FieldVersion)).First(ctx); kErr == nil && kit != nil {
		if colors, ok := kit.Definition["colors"].(map[string]any); ok {
			if bg, ok := colors["background"].(string); ok {
				bgHex = bg
			}
		}
	}

	// Asset IDs MUST be UUIDs (enforced by httpapi/assets.go & assetIdSchema)
	// and object keys MUST live under org/<org>/... (enforced by TenantObjects).
	assetID := uuid.NewString()
	outputKey := fmt.Sprintf("org/%s/derived/%s.mp4", org, assetID)
	outputPutURL, err := c.signUploadFor(ctx, outputKey, "video/mp4", motionClipURLTTL)
	if err != nil || strings.TrimSpace(outputPutURL) == "" {
		return nil, captureProviderError(err)
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Asset.Create().
		SetID(assetID).
		SetOrganizationID(org).
		SetMediaType("video/mp4").
		SetBytes(0).
		SetObjectKey(outputKey).
		SetStatus(asset.StatusPENDING).
		Save(ctx); err != nil {
		return nil, err
	}
	if err := tx.CaptureJob.UpdateOneID(job.ID).SetMotionClipAssetID(assetID).Exec(ctx); err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.capture_motion_clip_requested", "capture_job", job.ID, map[string]any{
		"assetId": assetID,
		"frames":  len(frameURLs),
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	wfID := "capture-motion-clip-" + job.ID + "-" + assetID
	req := videoprocessing.MotionClipRequest{
		JobID:          job.ID,
		OrganizationID: org,
		FrameURLs:      frameURLs,
		OutputPutURL:   outputPutURL,
		BackgroundHex:  bgHex,
		FocusBox:       focusBox,
		SecondsPerShot: 3.2,
		Width:          1920,
		Height:         1080,
	}
	if err := c.motionClips.StartMotionClip(ctx, wfID, org, assetID, req); err != nil {
		_ = c.CompleteMotionClipAsset(context.WithoutCancel(ctx), org, assetID, 0, false)
		return nil, captureProviderError(err)
	}
	return &MotionClipRequestResult{
		JobID:      job.ID,
		WorkflowID: wfID,
		AssetID:    assetID,
		Status:     "queued",
	}, nil
}

// CompleteMotionClipAsset transitions a motion clip Asset from PENDING to UPLOADED
// (or FAILED) after the isolated video-worker finishes rendering and uploading.
func (c *Configuration) CompleteMotionClipAsset(ctx context.Context, org, assetID string, sizeBytes int64, ready bool) error {
	ctx = ensureOrgViewer(ctx, org)
	upd := c.client.Asset.Update().Where(asset.ID(assetID), asset.OrganizationID(org))
	if ready {
		upd.SetStatus(asset.StatusUPLOADED).SetBytes(int(max(int64(0), sizeBytes)))
	} else {
		upd.SetStatus(asset.StatusFAILED)
	}
	return upd.Exec(ctx)
}

// evaluateAndCommitCapture runs Stage-1 pixel/dHash/PII checks, Stage-2 6-check
// binary VLM rubric verification, Action Cache persistence, storage, and commit.
// Shared cleanly by cloud browser runs and VPC private-runner completions.
func (c *Configuration) evaluateAndCommitCapture(ctx context.Context, claim *captureClaim, recipe browser.Recipe, result *browser.RunResult, state *browser.State, targetOrigin string, stale bool, objectiveKey string, preScannedPII []string) (*CaptureJobOutcome, error) {
	org := claim.job.OrganizationID
	cleanup := context.WithoutCancel(ctx)
	if strings.TrimSpace(targetOrigin) == "" {
		targetOrigin = claim.connection.Origin
	}

	if result == nil {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ImageInvalid})
	}
	claim.attempt.CacheHit = result.CacheHit
	if claim.job.ExpectedRevision != nil && (result.ObservedRevision == "" || !strings.EqualFold(result.ObservedRevision, *claim.job.ExpectedRevision)) {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.DeploymentUnverified})
	}
	claim.stage = captureattempt.FailureStageVerification
	prevHash := ""
	var prevCaptureID *string
	if claim.job.SurfaceID != nil {
		if prev, err := c.client.SurfaceCapture.Query().Where(
			surfacecapture.OrganizationID(org),
			surfacecapture.SurfaceID(*claim.job.SurfaceID),
			surfacecapture.PhashNotNil(),
		).Order(ent.Desc(surfacecapture.FieldCapturedAt)).First(ctx); err == nil && prev.Phash != nil {
			prevHash = *prev.Phash
			prevCaptureID = &prev.ID
		}
	}
	pixelStats, analyzeErr := quality.AnalyzePNG(result.Image, prevHash)
	if analyzeErr != nil || pixelStats == nil {
		_ = c.client.CaptureQualityReport.Create().
			SetID(cuid.New()).
			SetOrganizationID(org).
			SetCaptureAttemptID(claim.attempt.ID).
			SetPixelBlankPass(false).
			SetBrokenImagesPass(result.BrokenImages == 0).
			SetHTTPErrorCount(result.HTTPErrors).
			SetPhashHex("").
			SetPassed(false).
			SetFailureReasons([]string{"invalid_image_bytes"}).
			Exec(cleanup)
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ImageInvalid})
	}
	piiSet := map[string]bool{}
	piiCategories := []string{}
	for _, cat := range preScannedPII {
		if cat != "" && !piiSet[cat] {
			piiSet[cat] = true
			piiCategories = append(piiCategories, cat)
		}
	}
	for _, cat := range pii.ScanText(result.VisibleTextSample, pii.ScanOptions{
		AllowedEmails: []string{claim.connection.ExpectedAccount},
	}) {
		if cat != "" && !piiSet[cat] {
			piiSet[cat] = true
			piiCategories = append(piiCategories, cat)
		}
	}
	failureReasons := []string{}
	if !pixelStats.BlankPass {
		failureReasons = append(failureReasons, "blank_or_monochrome_screen")
	}
	if len(piiCategories) > 0 {
		failureReasons = append(failureReasons, "exposed_secret_or_pii:"+strings.Join(piiCategories, ","))
	}
	stage1Pass := len(failureReasons) == 0
	var baselineDiff *float64
	if prevHash != "" {
		baselineDiff = pixelStats.BaselineDiffRatio
	}
	qualityReportID := cuid.New()
	_ = c.client.CaptureQualityReport.Create().
		SetID(qualityReportID).
		SetOrganizationID(org).
		SetCaptureAttemptID(claim.attempt.ID).
		SetPixelBlankPass(pixelStats.BlankPass).
		SetBrokenImagesPass(result.BrokenImages == 0).
		SetHTTPErrorCount(result.HTTPErrors).
		SetPhashHex(pixelStats.DHashHex).
		SetNillableBaselineDiffRatio(baselineDiff).
		SetNillableBaselineSurfaceCaptureID(prevCaptureID).
		SetPiiFindings(piiCategories).
		SetPassed(stage1Pass).
		SetFailureReasons(failureReasons).
		Exec(cleanup)

	if !pixelStats.BlankPass {
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ImageInvalid})
	}
	if len(piiCategories) > 0 {
		slog.Warn("capture blocked due to detected secret/PII category", "job", claim.job.ID, "categories", piiCategories)
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ForbiddenView})
	}

	aiFocus, rubric, err := c.verifyCaptureWithVision(ctx, claim, recipe, result.Image)
	if len(rubric) > 0 {
		rubricAny := make(map[string]any, len(rubric))
		for k, v := range rubric {
			rubricAny[k] = v
		}
		qUpd := c.client.CaptureQualityReport.UpdateOneID(qualityReportID).SetVlmRubric(rubricAny)
		if err != nil {
			qUpd.SetPassed(false).SetFailureReasons(append(failureReasons, "vision_verification_failed"))
		}
		_ = qUpd.Exec(cleanup)
	} else if err != nil {
		_ = c.client.CaptureQualityReport.UpdateOneID(qualityReportID).
			SetPassed(false).
			SetFailureReasons(append(failureReasons, "vision_verification_failed")).
			Exec(cleanup)
	}
	if err != nil {
		var failure *browser.Failure
		showsFeature, checked := rubric["shows_target_release_change"]
		claim.replayRejected = result.CacheHit && checked && !showsFeature && rubric["authenticated_app_visible"] && rubric["no_exposed_secrets_or_pii"] &&
			errors.As(err, &failure) && failure.Code == browser.CaptureUnverified
		return c.failCapture(ctx, claim, err)
	}
	if aiFocus != nil && recipe.Crop != browser.CropMarker && (result.Focus == nil || (len(recipe.Markers) > 0 && recipe.Markers[0] == browser.DefaultZeroConfigMarker) || result.Focus.W*result.Focus.H >= 0.72) {
		result.Focus = aiFocus
	}
	claim.stage = captureattempt.FailureStageStorage
	actor := Actor{OrganizationID: org, Kind: "service", Display: "capture", RequestID: claim.job.ID}
	if claim.job.RequestedByUserID != nil {
		actor.UserID = *claim.job.RequestedByUserID
	}
	storeFailure := func(err error) (*CaptureJobOutcome, error) {
		var entitlement *FeatureNotEntitledError
		if errors.Is(err, ErrInvalidInput) || errors.Is(err, ErrStorageQuota) || errors.Is(err, ErrQuotaExceeded) || errors.Is(err, publishing.ErrForbidden) || errors.As(err, &entitlement) {
			return c.failCapture(ctx, claim, &browser.Failure{Code: browser.StorageLimit})
		}
		return c.failCapture(ctx, claim, &browser.Failure{Code: browser.ProviderUnavailable})
	}
	stored, err := c.storeImage(ctx, actor, result.Image, http.DetectContentType(result.Image), "capture-"+claim.job.ID)
	if err != nil {
		return storeFailure(err)
	}
	var sequenceAssetIDs []string
	var intermediateAssetIDs []string
	if len(result.Sequence) > 0 {
		for idx, frame := range result.Sequence {
			if len(frame.Image) == 0 {
				continue
			}
			if stats, err := quality.AnalyzePNG(frame.Image, ""); err != nil || stats == nil || !stats.BlankPass {
				continue
			}
			if recipe.VerifyWithVision {
				if _, _, seqVerifyErr := c.verifyCaptureWithVision(ctx, claim, recipe, frame.Image); seqVerifyErr != nil {
					slog.Info("dropping unverified intermediate capture frame", "job", claim.job.ID, "frame", idx+1)
					continue
				}
			}
			frameID, frameErr := c.storeImage(ctx, actor, frame.Image, http.DetectContentType(frame.Image), fmt.Sprintf("capture-%s-seq-%d", claim.job.ID, idx+1))
			if frameErr != nil {
				slog.Warn("intermediate sequence frame not stored", "job", claim.job.ID, "frame", idx+1, "err", frameErr)
				break
			}
			intermediateAssetIDs = append(intermediateAssetIDs, frameID)
		}
		if len(intermediateAssetIDs) > 0 {
			sequenceAssetIDs = append(append([]string{}, intermediateAssetIDs...), stored)
		}
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	update := tx.CaptureAttempt.UpdateOneID(claim.attempt.ID).SetAssetID(stored).SetRefusedRequests(result.RefusedRequests).SetCacheHit(result.CacheHit)
	if result.Focus != nil {
		update.SetFocusBox(map[string]float64{"x": result.Focus.X, "y": result.Focus.Y, "w": result.Focus.W, "h": result.Focus.H})
	}
	if len(result.ClickPoints) > 0 {
		clicks := make([]map[string]float64, 0, len(result.ClickPoints))
		for _, pt := range result.ClickPoints {
			clicks = append(clicks, map[string]float64{"stepIndex": float64(pt.StepIndex), "x": pt.X, "y": pt.Y})
		}
		update.SetClickPoints(clicks)
	}
	if len(result.NavigationActions) > 0 {
		trace := make([]map[string]string, 0, len(result.NavigationActions))
		for _, action := range result.NavigationActions {
			trace = append(trace, map[string]string{"kind": action.Kind, "path": action.Path})
		}
		update.SetNavigationActions(trace)
	}
	if result.SourcePath != "" {
		update.SetSourceURL(strings.TrimRight(targetOrigin, "/") + result.SourcePath)
	}
	var observed *string
	if result.ObservedRevision != "" {
		observed = &result.ObservedRevision
		update.SetObservedRevision(result.ObservedRevision)
	}
	if err := update.Exec(ctx); err != nil {
		return nil, err
	}
	allLinkedAssets := append([]string{stored}, intermediateAssetIDs...)
	if err := tx.Asset.Update().Where(asset.OrganizationID(org), asset.IDIn(allLinkedAssets...)).SetCaptureID(claim.attempt.ID).Exec(ctx); err != nil {
		return nil, err
	}
	if recipe.Navigation != nil {
		if err := appendConfigurationAudit(ctx, tx, actor, "product.capture_navigation_completed", "capture", claim.attempt.ID,
			map[string]any{"captureJobId": claim.job.ID, "recipeId": claim.recipe.ID, "assetId": stored, "sequenceCount": len(sequenceAssetIDs), "path": result.SourcePath, "actions": result.NavigationActions, "focus": result.Focus, "cacheHit": result.CacheHit, "steered": claim.job.ObjectiveEvidence != nil}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	var rotated *browser.State
	if result.State != nil {
		rotated = result.State
	} else if stale && state != nil {
		rotated = state
	}
	qMeta := &captureQualityMeta{
		objectiveKey: objectiveKey, steps: result.CompiledSteps, cacheHit: result.CacheHit,
		phashHex:          pixelStats.DHashHex,
		baselineDiffRatio: baselineDiff,
		baselineCaptureID: prevCaptureID,
	}
	return c.commitCapture(ctx, claim, rotated, stored, sequenceAssetIDs, observed, stale, qMeta)
}
