package product

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/brandkit"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/capturejob"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/capturerecipe"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformappconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformcapturesecret"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/privaterunnernode"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourceevent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/privaterunner"
	fd "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/frontenddeploy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/platformai"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	automation "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releaseautomation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/videoprocessing"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

type scriptedRuntimeBrowser struct {
	*scriptedBrowser
	deleteContext func(string, string) error
	closeSession  func(string, string) error
	vaultLoginFn  func(runtime string, target browser.Target, creds browser.VaultCredentials) (*browser.VaultLoginResult, error)
	ticketLoginFn func(runtime string, target browser.Target, ticketURL string) (*browser.VaultLoginResult, error)
}

func (s *scriptedRuntimeBrowser) AllocateForRuntime(ctx context.Context, _ string, opts browser.AllocateOptions) (string, error) {
	return s.Allocate(ctx, opts.Hosts, opts.KeepAlive)
}
func (s *scriptedRuntimeBrowser) DeleteContext(_ context.Context, runtime, id string) error {
	if s.deleteContext != nil {
		return s.deleteContext(runtime, id)
	}
	return nil
}

func (s *scriptedRuntimeBrowser) CreateContext(context.Context, string) (string, error) {
	return "bb_ctx_test_1", nil
}
func (s *scriptedRuntimeBrowser) LiveViewForRuntime(ctx context.Context, _ string, sessionID string, d time.Duration) (string, error) {
	return s.LiveView(ctx, sessionID, d)
}
func (s *scriptedRuntimeBrowser) Close(ctx context.Context, session string) error {
	if s.closeSession != nil {
		return s.closeSession("", session)
	}
	return s.scriptedBrowser.Close(ctx, session)
}
func (s *scriptedRuntimeBrowser) CloseForRuntime(ctx context.Context, runtime string, sessionID string) error {
	if s.closeSession != nil {
		return s.closeSession(runtime, sessionID)
	}
	return s.Close(ctx, sessionID)
}
func (s *scriptedRuntimeBrowser) OpenLoginForRuntime(ctx context.Context, _ string, sessionID string, target browser.Target) error {
	return s.OpenLogin(ctx, sessionID, target)
}
func (s *scriptedRuntimeBrowser) ExportWithRoutesForRuntime(ctx context.Context, _ string, sessionID string, target browser.Target) (*browser.State, []browser.DiscoveredRoute, error) {
	return s.ExportWithRoutes(ctx, sessionID, target)
}
func (s *scriptedRuntimeBrowser) VerifyForRuntime(ctx context.Context, _ string, sessionID string, target browser.Target, state *browser.State) error {
	return s.Verify(ctx, sessionID, target, state)
}
func (s *scriptedRuntimeBrowser) RunForRuntime(ctx context.Context, _ string, sessionID string, input browser.RunInput) (*browser.RunResult, error) {
	return s.Run(ctx, sessionID, input)
}
func (s *scriptedRuntimeBrowser) RunVaultLogin(_ context.Context, runtime, _ string, target browser.Target, _ []string, _ browser.VaultLoginRecipe, creds browser.VaultCredentials) (*browser.VaultLoginResult, error) {
	if s.vaultLoginFn != nil {
		return s.vaultLoginFn(runtime, target, creds)
	}
	return &browser.VaultLoginResult{
		State:  &browser.State{Cookies: []*proto.NetworkCookieParam{{Name: "session", Value: "vault-refreshed", Domain: "app.example.com"}}},
		Routes: []browser.DiscoveredRoute{{Path: "/dashboard", Label: "Dashboard"}},
	}, nil
}
func (s *scriptedRuntimeBrowser) RunTicketLogin(_ context.Context, runtime, _ string, target browser.Target, _ []string, ticketURL string) (*browser.VaultLoginResult, error) {
	if s.ticketLoginFn != nil {
		return s.ticketLoginFn(runtime, target, ticketURL)
	}
	return &browser.VaultLoginResult{
		State:  &browser.State{Cookies: []*proto.NetworkCookieParam{{Name: "session", Value: "ticket-refreshed", Domain: "app.example.com"}}},
		Routes: []browser.DiscoveredRoute{{Path: "/dashboard", Label: "Dashboard"}},
	}, nil
}
func (s *scriptedRuntimeBrowser) DiscoverLoginRecipe(context.Context, string, string, browser.Target, []string) (*browser.VaultLoginRecipe, error) {
	return &browser.VaultLoginRecipe{LoginPath: "/login", UsernameSelector: "#email", PasswordSelector: "", SubmitSelector: "button[type=submit]"}, nil
}

func TestCapturePlatformEnvironmentProfilesAndTenancy(t *testing.T) {
	w := newCaptureWorld(t)
	other := newCaptureWorld(t)

	// Create an environment profile WITHOUT access headers first to prove preview host extension works independently.
	prof, err := w.repo.CreateEnvironmentProfile(w.ctx, w.owner, CreateEnvironmentProfileInput{
		Slug:                   "staging",
		Name:                   "Staging Browserbase",
		RuntimeProvider:        browser.RuntimeBrowserbase,
		AllowEphemeralPreviews: true,
		PreviewHostPatterns:    []string{"*.staging-app.vercel.app"},
	})
	if err != nil {
		t.Fatalf("CreateEnvironmentProfile: %v", err)
	}
	if prof.RuntimeProvider != browser.RuntimeBrowserbase || prof.HasAccessHeaders {
		t.Fatalf("unexpected profile: %+v", prof)
	}

	// Cross-tenant update, delete, and connection binding MUST return ErrNotFound.
	newName := "Hijacked"
	if _, err := other.repo.UpdateEnvironmentProfile(other.ctx, other.owner, prof.ID, UpdateEnvironmentProfileInput{Name: &newName}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("cross-tenant update=%v, want ErrNotFound", err)
	}
	if err := other.repo.DeleteEnvironmentProfile(other.ctx, other.owner, prof.ID); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("cross-tenant delete=%v, want ErrNotFound", err)
	}
	if _, err := other.repo.CreateCaptureConnection(other.ctx, other.owner, CreateCaptureConnectionInput{
		Name:                 "Cross-tenant env bind",
		Environment:          "staging",
		EnvironmentProfileID: &prof.ID,
		Origin:               "https://app.example.com",
		Hosts:                []string{"app.example.com"},
		ProtectedPath:        "/dashboard",
		ExpectedAccount:      "demo@acme.io",
	}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("cross-tenant profile bind=%v, want ErrNotFound", err)
	}

	// Same-tenant connection inherits Browserbase runtime and ephemeral preview patterns without access headers.
	rtRunner := &scriptedRuntimeBrowser{scriptedBrowser: w.browser}
	w.repo.WithAuthenticatedCapture(rtRunner, w.keys)
	conn, err := w.repo.CreateCaptureConnection(w.ctx, w.owner, CreateCaptureConnectionInput{
		Name:                 "Staging App",
		Environment:          "staging",
		EnvironmentProfileID: &prof.ID,
		RuntimeProvider:      browser.RuntimeBrowserbase,
		Origin:               "https://app.example.com",
		Hosts:                []string{"app.example.com"},
		ProtectedPath:        "/dashboard",
		ExpectedAccount:      "demo@acme.io",
	})
	if err != nil {
		t.Fatalf("CreateCaptureConnection: %v", err)
	}
	if !conn.HasBrowserbaseContext {
		t.Fatalf("expected HasBrowserbaseContext=true when browserbase context provisioned: %+v", conn)
	}
	connRow := w.db.Client.PlatformAppConnection.GetX(testFixtureCtx(w.ctx), conn.ID)
	rt, target, err := w.repo.resolveCaptureRuntimeAndTarget(testFixtureCtx(w.ctx), connRow, "https://pr-42.staging-app.vercel.app")
	if err != nil {
		t.Fatalf("resolveCaptureRuntimeAndTarget: %v", err)
	}
	if rt != browser.RuntimeBrowserbase || !slices.Contains(target.Hosts, "*.staging-app.vercel.app") {
		t.Fatalf("expected browserbase runtime & preview host pattern, got rt=%q hosts=%v", rt, target.Hosts)
	}

	// Add encrypted origin-scoped AccessHeaders via UpdateEnvironmentProfile and confirm decryption.
	hdrs := []browser.AccessHeader{{Name: "x-vercel-protection-bypass", Value: "bypass-secret-123", TargetHosts: []string{"*.staging-app.vercel.app"}}}
	updated, err := w.repo.UpdateEnvironmentProfile(w.ctx, w.owner, prof.ID, UpdateEnvironmentProfileInput{AccessHeaders: &hdrs})
	if err != nil || !updated.HasAccessHeaders || len(updated.HeaderHostScopes) != 1 {
		t.Fatalf("UpdateEnvironmentProfile=%+v err=%v", updated, err)
	}
	_, target2, err := w.repo.resolveCaptureRuntimeAndTarget(testFixtureCtx(w.ctx), connRow, "")
	if err != nil || len(target2.AccessHeaders) != 1 || target2.AccessHeaders[0].Value != "bypass-secret-123" {
		t.Fatalf("expected decrypted profile AccessHeaders, got %+v err=%v", target2.AccessHeaders, err)
	}

	// A broken secret must not misattribute a profile-selected browser to the connection default.
	w.signIn(t, conn.ID)
	recipe := w.recipe(t, conn.ID)
	connRow.Update().SetRuntimeProvider(browser.RuntimeCloudflare).SetAccessHeadersCiphertext("corrupt").ExecX(testFixtureCtx(w.ctx))
	job, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	w.run(t, job.ID)
	attempts := w.job(t, job.ID).AttemptHistory
	if len(attempts) != 1 || attempts[0].Provider != browser.RuntimeBrowserbase || attempts[0].FailureStage == nil || *attempts[0].FailureStage != "configuration" {
		t.Fatalf("wrong runtime on target failure: %+v", attempts)
	}
}

func TestCaptureVisuallyRejectedReplayRelearnsOnce(t *testing.T) {
	w := newCaptureWorld(t)
	verified := true
	w.repo.WithMonthlyMeter(&recordingMonthlyMeter{}).WithAutomationModel(fakeVisionModel{fn: func(_ context.Context, _ platformai.Request, out any) (platformai.Usage, error) {
		raw := fmt.Sprintf(`{"verified":%t,"rubric":{"authenticated_app_visible":true,"no_error_or_bot_challenge":true,"no_loading_spinner_or_skeleton":true,"shows_target_release_change":%t,"clean_unclipped_layout":true,"no_exposed_secrets_or_pii":true}}`, verified, verified)
		return platformai.Usage{}, json.Unmarshal([]byte(raw), out)
	}})
	normal := w.browser.run
	path := "/analytics"
	w.browser.run = func(input browser.RunInput) (*browser.RunResult, error) {
		res, err := normal(input)
		if len(input.CachedSteps) > 0 {
			res.CacheHit = true
			res.CompiledSteps = input.CachedSteps
		} else {
			res.CompiledSteps = []browser.CompiledStep{{Kind: "link", Path: path, Destination: "fixture"}}
		}
		return res, err
	}
	_, recipe := w.ready(t, func(r *browser.Recipe) {
		r.Navigation = &browser.Navigation{Objective: "Analytics", MaxSteps: 2, CreditLimit: 2}
		r.VerifyWithVision = true
		r.Markers = []string{browser.DefaultZeroConfigMarker}
	})
	verified = false
	job := w.request(t, recipe.ID)
	if w.run(t, job.ID).Done {
		t.Fatal("expected bounded rediscovery")
	}
	got := w.job(t, job.ID)
	if got.AssetID != nil || len(got.AttemptHistory) != 1 || !got.AttemptHistory[0].CacheHit || got.AttemptHistory[0].FailureStage == nil || *got.AttemptHistory[0].FailureStage != "verification" {
		t.Fatalf("rejected screen published or lost failure stage: %+v", got)
	}
	discovery := w.browser.run
	w.browser.run = func(input browser.RunInput) (*browser.RunResult, error) {
		if len(input.CachedSteps) > 0 {
			t.Fatal("rejected route returned during outage")
		}
		return nil, &browser.Failure{Code: browser.ProviderUnavailable}
	}
	if w.run(t, job.ID).Done {
		t.Fatal("expected retry after outage")
	}
	w.browser.run = discovery
	verified = true
	path = "/reports/analytics"
	w.run(t, job.ID)
	got = w.job(t, job.ID)
	if got.Phase != "SUCCEEDED" || len(got.AttemptHistory) != 3 || got.AttemptHistory[2].CacheHit {
		t.Fatalf("repair did not discover fresh path: %+v", got)
	}
	w.browser.run = func(input browser.RunInput) (*browser.RunResult, error) {
		if len(input.CachedSteps) != 1 || input.CachedSteps[0].Path != path {
			t.Fatal("repair not promoted")
		}
		return normal(input)
	}
	w.run(t, w.request(t, recipe.ID).ID)
}

func TestCaptureBrowserbaseRevokeRetriesAndRotation(t *testing.T) {
	w := newCaptureWorld(t)
	rt := &scriptedRuntimeBrowser{scriptedBrowser: w.browser}
	w.repo.WithAuthenticatedCapture(rt, w.keys)
	source := w.source.ID
	conn, err := w.repo.CreateCaptureConnection(w.ctx, w.owner, CreateCaptureConnectionInput{Name: "Reports", Environment: "production", SourceAppID: &source, RuntimeProvider: browser.RuntimeBrowserbase,
		Origin: "https://app.example.com", Hosts: []string{"app.example.com"}, ProtectedPath: "/dashboard", IdentitySelector: "[data-testid=account]", ExpectedAccount: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	w.signIn(t, conn.ID)
	recipe := w.recipe(t, conn.ID)
	job, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	connection := func() *ent.PlatformAppConnection {
		return w.db.Client.PlatformAppConnection.GetX(testFixtureCtx(w.ctx), conn.ID)
	}
	rev := connection().StateRevision
	normal := w.browser.run
	w.browser.run = func(input browser.RunInput) (*browser.RunResult, error) {
		res, err := normal(input)
		res.State = &browser.State{Cookies: []*proto.NetworkCookieParam{{Name: "session", Value: "rotated", Domain: "app.example.com"}}}
		return res, err
	}
	w.run(t, job.ID)
	got := w.job(t, job.ID)
	if got.Phase != "SUCCEEDED" || connection().StateRevision != rev+1 || len(got.AttemptHistory) != 1 || got.AttemptHistory[0].Provider != "browserbase" {
		t.Fatalf("rotation or provider missing: %+v", got)
	}
	// A failed close on finish must fence the intent without discarding the handle.
	rt.closeSession = func(runtime, session string) error {
		if runtime != "" || session == "" {
			t.Fatal("a persisted viewer must be closed through the unqualified router")
		}
		return errors.New("provider timed out")
	}
	start, err := w.repo.StartCaptureConnect(w.ctx, w.owner, conn.ID)
	if err != nil {
		t.Fatal(err)
	}
	connection().Update().SetRuntimeProvider(browser.RuntimeCloudflare).ExecX(testFixtureCtx(w.ctx))
	if _, err := w.repo.StartCaptureConnect(w.ctx, w.owner, conn.ID); err == nil || optionalText(connection().ConnectIntentID) != start.IntentID {
		t.Fatal("reconnect overwrote a viewer whose closure failed")
	}
	w.browser.exported = &browser.Failure{Code: browser.ProviderUnavailable}
	if err := w.repo.FinishCaptureConnect(w.ctx, w.owner, conn.ID, start.IntentID); err != nil {
		t.Fatal(err)
	}
	if err := w.repo.CompleteCaptureConnection(w.ctx, w.org, conn.ID); err != nil {
		t.Fatal(err)
	}
	w.browser.exported = nil
	connection().Update().SetRuntimeProvider(browser.RuntimeBrowserbase).ExecX(testFixtureCtx(w.ctx))
	if row := connection(); row.ConnectSessionID == nil || row.ConnectIntentID != nil || row.ConnectExpiresAt == nil || row.ConnectExpiresAt.After(time.Now()) || row.StateRevision != rev+1 {
		t.Fatal("failed close lost recovery information or rotated the profile")
	}
	rt.closeSession = nil
	if err := w.repo.ReclaimCaptureResources(w.ctx); err != nil || connection().ConnectSessionID != nil {
		t.Fatalf("sign-in cleanup failed: %v", err)
	}
	if _, err := w.repo.StartCaptureConnect(w.ctx, w.owner, conn.ID); err != nil {
		t.Fatal(err)
	}
	viewer := *connection().ConnectSessionID
	// The current runtime may not own a previously persisted live viewer.
	connection().Update().SetRuntimeProvider(browser.RuntimeCloudflare).ExecX(testFixtureCtx(w.ctx))
	closes := 0
	rt.closeSession = func(runtime, session string) error {
		if runtime != "" || session != viewer {
			t.Fatal("wrong interactive browser")
		}
		closes++
		if closes == 1 {
			return errors.New("temporary close failure")
		}
		return nil
	}
	calls := 0
	rt.deleteContext = func(runtime, id string) error {
		if runtime != "browserbase" || id != "bb_ctx_test_1" {
			t.Fatal("wrong context")
		}
		calls++
		if calls == 1 {
			return errors.New("temporary outage")
		}
		return nil
	}
	if err := w.repo.RevokeCaptureConnection(w.ctx, w.owner, conn.ID); err == nil {
		t.Fatal("remote deletion outage hidden")
	}
	if row := connection(); row.Status != platformappconnection.StatusREVOKED || row.StateCiphertext != nil || row.BrowserbaseContextID == nil || row.ConnectIntentID != nil || row.ConnectSessionID == nil {
		t.Fatal("must revoke locally and retain remote cleanup handle")
	}
	for range 2 {
		if err := w.repo.ReclaimCaptureResources(w.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 || closes != 2 || connection().ConnectSessionID != nil || connection().Status != platformappconnection.StatusREVOKED || connection().BrowserbaseContextID != nil {
		t.Fatalf("remote cleanup count %d", calls)
	}
}

func TestCapturePlatformConnectionUpdateHostInvalidationAndVaultFencing(t *testing.T) {
	w := newCaptureWorld(t)
	rtRunner := &scriptedRuntimeBrowser{scriptedBrowser: w.browser}
	w.repo.WithAuthenticatedCapture(rtRunner, w.keys)

	conn, recipe := w.ready(t)
	beforeRow := w.db.Client.PlatformAppConnection.GetX(testFixtureCtx(w.ctx), conn.ID)
	if beforeRow.Status != platformappconnection.StatusREADY || beforeRow.StateCiphertext == nil {
		t.Fatalf("expected READY connection with state ciphertext, got %+v", beforeRow)
	}

	// Changing Hosts MUST bump Generation, wipe StateCiphertext/StateExpiresAt, and move READY -> NEEDS_AUTH.
	nextHosts := []string{"app.example.com", "api.example.com"}
	updatedConn, err := w.repo.UpdateCaptureConnection(w.ctx, w.owner, conn.ID, UpdateCaptureConnectionInput{Hosts: &nextHosts})
	if err != nil {
		t.Fatalf("UpdateCaptureConnection: %v", err)
	}
	afterRow := w.db.Client.PlatformAppConnection.GetX(testFixtureCtx(w.ctx), conn.ID)
	if updatedConn.Generation != beforeRow.Generation+1 || afterRow.Status != platformappconnection.StatusNEEDS_AUTH || afterRow.StateCiphertext != nil {
		t.Fatalf("host change must invalidate session state: gen %d->%d status=%s hasState=%v", beforeRow.Generation, updatedConn.Generation, afterRow.Status, afterRow.StateCiphertext != nil)
	}

	// Store & rotate a write-only password_totp secret in the AWS KMS vault.
	sec1, err := w.repo.UpsertCaptureSecret(w.ctx, w.owner, conn.ID, UpsertCaptureSecretInput{
		Kind:     "password_totp",
		Label:    "Staging Demo",
		Username: "demo@example.com",
		Password: "correct-horse-battery-staple",
		LoginRecipe: &browser.VaultLoginRecipe{
			LoginPath:        "/login",
			UsernameSelector: "#email",
			PasswordSelector: "#password",
			SubmitSelector:   "button[type=submit]",
		},
	})
	if err != nil || sec1.Revision != 1 {
		t.Fatalf("UpsertCaptureSecret v1=%+v err=%v", sec1, err)
	}
	sec2, err := w.repo.UpsertCaptureSecret(w.ctx, w.owner, conn.ID, UpsertCaptureSecretInput{
		Kind:     "password_totp",
		Label:    "Staging Demo Rotated",
		Username: "demo@example.com",
		Password: "rotated-password-2",
		LoginRecipe: &browser.VaultLoginRecipe{
			LoginPath:        "/login",
			UsernameSelector: "#email",
			PasswordSelector: "#password",
			SubmitSelector:   "button[type=submit]",
		},
	})
	if err != nil || sec2.Revision != 2 {
		t.Fatalf("UpsertCaptureSecret v2=%+v err=%v", sec2, err)
	}

	// Calling admitVaultRecovery twice in one PostgreSQL transaction within the same cooldown window
	// MUST NOT abort the transaction (SQLSTATE 25P02).
	tx, err := w.db.Client.Tx(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if ok1, err := admitVaultRecovery(testFixtureCtx(w.ctx), tx, afterRow, now); err != nil || !ok1 {
		_ = tx.Rollback()
		t.Fatalf("first admitVaultRecovery ok=%v err=%v", ok1, err)
	}
	if ok2, err := admitVaultRecovery(testFixtureCtx(w.ctx), tx, afterRow, now); err != nil || !ok2 {
		_ = tx.Rollback()
		t.Fatalf("second duplicate admitVaultRecovery ok=%v err=%v", ok2, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("transaction aborted after duplicate admitVaultRecovery: %v", err)
	}

	// Park a capture job on NEEDS_AUTH, then execute RunCaptureVaultRecovery and verify it resumes the job
	// while preserving ValidatedAt (30-day human anchor).
	job, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.repo.RunCaptureJob(w.ctx, w.org, job.ID); err != nil {
		t.Fatal(err)
	}
	if parked := w.db.Client.CaptureJob.GetX(testFixtureCtx(w.ctx), job.ID); parked.Phase != capturejob.PhaseNEEDS_AUTH {
		t.Fatalf("expected parked NEEDS_AUTH job, got %s", parked.Phase)
	}
	origValidatedAt := afterRow.ValidatedAt
	if err := w.repo.RunCaptureVaultRecovery(w.ctx, w.org, conn.ID); err != nil {
		t.Fatalf("RunCaptureVaultRecovery: %v", err)
	}
	recovered := w.db.Client.PlatformAppConnection.GetX(testFixtureCtx(w.ctx), conn.ID)
	if recovered.Status != platformappconnection.StatusREADY || recovered.StateCiphertext == nil || recovered.LastAutoAuthenticatedAt == nil {
		t.Fatalf("expected READY connection after vault recovery, got %+v", recovered)
	}
	if origValidatedAt != nil && recovered.ValidatedAt != nil && !recovered.ValidatedAt.Equal(*origValidatedAt) {
		t.Fatalf("unattended vault recovery must preserve ValidatedAt human anchor: want %v got %v", *origValidatedAt, *recovered.ValidatedAt)
	}
	resumedJob := w.db.Client.CaptureJob.GetX(testFixtureCtx(w.ctx), job.ID)
	if resumedJob.Phase != capturejob.PhaseQUEUED || resumedJob.ConnectionGeneration != recovered.Generation {
		t.Fatalf("expected parked job resumed at gen %d, got phase=%s gen=%d", recovered.Generation, resumedJob.Phase, resumedJob.ConnectionGeneration)
	}

	// Fencing race: if the connection is revoked WHILE RunCaptureVaultRecovery is executing in the browser,
	// commitVerifiedConnectionState MUST NOT resurrect the revoked connection!
	rtRunner.vaultLoginFn = func(_ string, _ browser.Target, _ browser.VaultCredentials) (*browser.VaultLoginResult, error) {
		if err := w.repo.RevokeCaptureConnection(w.ctx, w.owner, conn.ID); err != nil {
			return nil, err
		}
		return &browser.VaultLoginResult{
			State: &browser.State{Cookies: []*proto.NetworkCookieParam{{Name: "session", Value: "late-state", Domain: "app.example.com"}}},
		}, nil
	}
	if err := w.repo.RunCaptureVaultRecovery(w.ctx, w.org, conn.ID); err != nil {
		t.Fatalf("fenced RunCaptureVaultRecovery should exit cleanly, got %v", err)
	}
	revokedRow := w.db.Client.PlatformAppConnection.GetX(testFixtureCtx(w.ctx), conn.ID)
	if revokedRow.Status != platformappconnection.StatusREVOKED || revokedRow.StateCiphertext != nil {
		t.Fatalf("revoked connection was resurrected by late vault recovery: status=%s hasState=%v", revokedRow.Status, revokedRow.StateCiphertext != nil)
	}
	// Revoking the connection MUST also have wiped its vaulted secrets and refuse new secret upserts.
	if rem := w.db.Client.PlatformCaptureSecret.Query().Where(platformcapturesecret.ConnectionID(conn.ID)).CountX(testFixtureCtx(w.ctx)); rem != 0 {
		t.Fatalf("expected 0 remaining vault secrets after connection revocation, got %d", rem)
	}
	if _, err := w.repo.UpsertCaptureSecret(w.ctx, w.owner, conn.ID, UpsertCaptureSecretInput{
		Kind:           "clerk_token",
		Label:          "Late secret",
		ClerkSecretKey: "sk_test_1234567890", // secret-scan: allow
		ClerkUserID:    "user_1",
	}); !errors.Is(err, publishing.ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState upserting secret on revoked connection, got %v", err)
	}
}

func TestCapturePlatformStage1QualityAndPIIGates(t *testing.T) {
	w := newCaptureWorld(t)
	_, recipe := w.ready(t)

	// 1. Monochrome white blank screen -> blocked with image_invalid & persisted CaptureQualityReport.
	blankImg := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			blankImg.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var blankBuf bytes.Buffer
	_ = png.Encode(&blankBuf, blankImg)
	w.browser.run = func(input browser.RunInput) (*browser.RunResult, error) {
		return &browser.RunResult{Image: blankBuf.Bytes(), Width: 800, Height: 600}, nil
	}
	blankJob := w.request(t, recipe.ID)
	if outcome := w.run(t, blankJob.ID); !outcome.Done {
		t.Fatalf("expected blank job to finish permanently, got %+v", outcome)
	}
	if got := w.job(t, blankJob.ID); got.Phase != "FAILED" || got.FailureCode == nil || *got.FailureCode != string(browser.ImageInvalid) {
		t.Fatalf("expected blank screen failure image_invalid, got %+v", got)
	}
	reports, err := w.repo.ListCaptureQualityReportsForJob(w.ctx, w.owner, blankJob.ID)
	if err != nil || len(reports) != 1 || reports[0].Passed || reports[0].PixelBlankPass {
		t.Fatalf("expected failed blank CaptureQualityReport, got %+v err=%v", reports, err)
	}

	// 2. Exposed AWS key / real customer email -> blocked with forbidden_view & persisted PIIFindings.
	richPNG := makeTestCapturePNG(t)
	w.browser.run = func(input browser.RunInput) (*browser.RunResult, error) {
		return &browser.RunResult{
			Image:             richPNG,
			Width:             800,
			Height:            600,
			VisibleTextSample: "Settings AKIAIOSFODNN7EXAMPLE customer ceo@realcustomer.org", // secret-scan: allow
		}, nil
	}
	piiJob := w.request(t, recipe.ID)
	if outcome := w.run(t, piiJob.ID); !outcome.Done {
		t.Fatalf("expected PII-blocked job to terminate, got %+v", outcome)
	}
	if got := w.job(t, piiJob.ID); got.Phase != "FAILED" || got.FailureCode == nil || *got.FailureCode != string(browser.ForbiddenView) {
		t.Fatalf("expected PII failure forbidden_view, got %+v", got)
	}
	piiReports, err := w.repo.ListCaptureQualityReportsForJob(w.ctx, w.owner, piiJob.ID)
	if err != nil || len(piiReports) != 1 || piiReports[0].Passed || !slices.Contains(piiReports[0].PIIFindings, "aws_access_key") {
		t.Fatalf("expected failed PII CaptureQualityReport, got %+v err=%v", piiReports, err)
	}
}

func TestCapturePlatformPrivateRunnersAndFeatureFlagWebhooks(t *testing.T) {
	w := newCaptureWorld(t)

	// Private runner rejects bare wildcard, invalid wildcard, and any link-local / IMDS / IPv4-mapped metadata CIDR.
	for _, bad := range []RegisterPrivateRunnerInput{
		{Name: "bad-star", AllowedHosts: []string{"*"}},
		{Name: "bad-prefix", AllowedHosts: []string{"*evil.internal"}},
		{Name: "bad-imds-v4", AllowedHosts: []string{"app.internal"}, AllowedCIDRs: []string{"169.254.0.0/16"}},
		{Name: "bad-ecs-meta", AllowedHosts: []string{"app.internal"}, AllowedCIDRs: []string{"169.254.170.2/32"}},
		{Name: "bad-imds-mapped", AllowedHosts: []string{"app.internal"}, AllowedCIDRs: []string{"::ffff:169.254.169.254/128"}},
		{Name: "bad-imds-v6", AllowedHosts: []string{"app.internal"}, AllowedCIDRs: []string{"fd00:ec2::/32"}},
	} {
		if _, err := w.repo.RegisterPrivateRunner(w.ctx, w.owner, bad); err == nil {
			t.Fatalf("expected invalid runner input %+v to be rejected", bad)
		}
	}

	reg, err := w.repo.RegisterPrivateRunner(w.ctx, w.owner, RegisterPrivateRunnerInput{
		Name:         "vpc-us-east",
		AllowedHosts: []string{"staging.internal", "*.preview.internal"},
		AllowedCIDRs: []string{"10.20.0.0/16"},
	})
	if err != nil || reg.Token == "" || reg.Runner.Status != "OFFLINE" {
		t.Fatalf("RegisterPrivateRunner=%+v err=%v", reg, err)
	}
	if _, err := w.repo.HeartbeatPrivateRunner(w.ctx, "nonexistent-runner", reg.Token, "0.1.0"); !errors.Is(err, publishing.ErrForbidden) {
		t.Fatalf("unknown runner heartbeat=%v, want uniform ErrForbidden", err)
	}
	if _, err := w.repo.HeartbeatPrivateRunner(w.ctx, reg.Runner.ID, "wrong-token", "0.1.0"); !errors.Is(err, publishing.ErrForbidden) {
		t.Fatalf("bad token heartbeat=%v, want ErrForbidden", err)
	}
	online, err := w.repo.HeartbeatPrivateRunner(w.ctx, reg.Runner.ID, reg.Token, "0.2.0")
	if err != nil || online.Status != "ONLINE" || online.Version == nil || *online.Version != "0.2.0" {
		t.Fatalf("HeartbeatPrivateRunner=%+v err=%v", online, err)
	}
	if err := w.repo.RevokePrivateRunner(w.ctx, w.owner, reg.Runner.ID); err != nil {
		t.Fatalf("RevokePrivateRunner: %v", err)
	}
	if _, err := w.repo.HeartbeatPrivateRunner(w.ctx, reg.Runner.ID, reg.Token, "0.2.0"); !errors.Is(err, publishing.ErrForbidden) {
		t.Fatalf("revoked runner heartbeat=%v, want ErrForbidden", err)
	}
	if row := w.db.Client.PrivateRunnerNode.GetX(testFixtureCtx(w.ctx), reg.Runner.ID); row.Status != privaterunnernode.StatusREVOKED {
		t.Fatalf("revoked runner status mutated to %s", row.Status)
	}

	// Feature flag source registration, 401 bad signature, tag filtering, and delivery deduplication.
	sourceID := w.source.ID
	signingSecret := "ld_prod_webhook_secret_0123456789"
	ffSrc, err := w.repo.CreateFeatureFlagSource(w.ctx, w.owner, CreateFeatureFlagSourceInput{
		SourceAppID:   &sourceID,
		Provider:      "launchdarkly",
		Name:          "LD Production",
		Environment:   "production",
		SigningSecret: signingSecret,
		FlagTagFilter: []string{"marketing"},
	})
	if err != nil {
		t.Fatalf("CreateFeatureFlagSource: %v", err)
	}
	signLD := func(body []byte) string {
		mac := hmac.New(sha256.New, []byte(signingSecret))
		mac.Write(body)
		return hex.EncodeToString(mac.Sum(nil))
	}

	// Bad signature returns ErrUnauthorized (HTTP 401).
	untaggedBody := []byte(`{"_id":"ld_1","titleVerb":"turned on the flag","accesses":[{"action":"updateOn"}],"target":{"name":"Internal Flag","resources":["proj/p:env/production:flag/internal"],"tags":["ops"]}}`)
	if _, err := w.repo.IngestFeatureFlagWebhook(w.ctx, ffSrc.ID, "bad-sig", untaggedBody); !errors.Is(err, publishing.ErrUnauthorized) {
		t.Fatalf("bad signature=%v, want ErrUnauthorized", err)
	}
	// Valid signature but non-matching FlagTagFilter is cleanly ignored.
	if accepted, err := w.repo.IngestFeatureFlagWebhook(w.ctx, ffSrc.ID, signLD(untaggedBody), untaggedBody); err != nil || accepted {
		t.Fatalf("unmatched tag filter accepted=%v err=%v", accepted, err)
	}
	// Matching tag creates ReleaseSourceEvent and deduplicates duplicate deliveries.
	matchedBody := []byte(`{"_id":"ld_2","titleVerb":"turned on the flag","accesses":[{"action":"updateOn"}],"target":{"name":"Billing V2","resources":["proj/p:env/production:flag/billing-v2"],"tags":["marketing","ga"]}}`)
	if accepted, err := w.repo.IngestFeatureFlagWebhook(w.ctx, ffSrc.ID, signLD(matchedBody), matchedBody); err != nil || !accepted {
		t.Fatalf("matched GA rollout accepted=%v err=%v", accepted, err)
	}
	if accepted, err := w.repo.IngestFeatureFlagWebhook(w.ctx, ffSrc.ID, signLD(matchedBody), matchedBody); err != nil || !accepted {
		t.Fatalf("duplicate GA rollout accepted=%v err=%v", accepted, err)
	}
	count := w.db.Client.ReleaseSourceEvent.Query().Where(
		releasesourceevent.OrganizationID(w.org),
		releasesourceevent.SourceAppID(w.source.ID),
		releasesourceevent.DeliveryID("ld_2"),
	).CountX(testFixtureCtx(w.ctx))
	if count != 1 {
		t.Fatalf("expected exactly 1 deduplicated ReleaseSourceEvent, got %d", count)
	}
}

type recordingMotionClips struct {
	mu      sync.Mutex
	started []struct {
		workflowID string
		org        string
		assetID    string
		req        videoprocessing.MotionClipRequest
	}
}

func (r *recordingMotionClips) StartMotionClip(_ context.Context, workflowID, org, assetID string, req videoprocessing.MotionClipRequest) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started = append(r.started, struct {
		workflowID string
		org        string
		assetID    string
		req        videoprocessing.MotionClipRequest
	}{workflowID: workflowID, org: org, assetID: assetID, req: req})
	return nil
}

type recordingCaptureSignaler struct {
	mu      sync.Mutex
	signals []string
}

func (r *recordingCaptureSignaler) SignalCaptureCompleted(_ context.Context, _, runID string, recoveryAttempt int, jobID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.signals = append(r.signals, fmt.Sprintf("%s:r%d:%s", runID, recoveryAttempt, jobID))
	return nil
}

type fakeBrowserSemaphore struct {
	allow bool
	calls int
}

func (f *fakeBrowserSemaphore) Acquire(_ context.Context, _ time.Duration) (func(), bool, error) {
	f.calls++
	if !f.allow {
		return nil, false, nil
	}
	return func() {}, true, nil
}

func TestCapturePlatformPrivateRunnerDispatchCompleteAndStagingCleanup(t *testing.T) {
	w := newCaptureWorld(t)
	objects := &recordingAssetObjects{}
	signaler := &recordingCaptureSignaler{}
	w.repo.WithObjectStore(objects).WithCaptureCompletedSignaler(signaler)

	// Register TWO VPC runners: reg (pinned, initially OFFLINE) and otherOnline (ONLINE).
	// A profile pinning reg MUST fail closed rather than falling back to otherOnline!
	reg, err := w.repo.RegisterPrivateRunner(w.ctx, w.owner, RegisterPrivateRunnerInput{
		Name:         "vpc-staging-runner",
		AllowedHosts: []string{"internal.vpc.local"},
		AllowedCIDRs: []string{"10.10.0.0/16"},
	})
	if err != nil {
		t.Fatal(err)
	}
	otherRunner, err := w.repo.RegisterPrivateRunner(w.ctx, w.owner, RegisterPrivateRunnerInput{
		Name:         "vpc-other-online-runner",
		AllowedHosts: []string{"internal.vpc.local"},
		AllowedCIDRs: []string{"10.20.0.0/16"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.repo.HeartbeatPrivateRunner(w.ctx, otherRunner.Runner.ID, otherRunner.Token, "1.0.0"); err != nil {
		t.Fatal(err)
	}

	prof, err := w.repo.CreateEnvironmentProfile(w.ctx, w.owner, CreateEnvironmentProfileInput{
		Slug:            "vpc-staging",
		Name:            "VPC Staging",
		RuntimeProvider: browser.RuntimePrivateRunner,
		PrivateRunnerID: &reg.Runner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sourceID := w.source.ID
	// Private VPC connection with a private hostname and NO SaaS Live View signIn (Status=CONNECTING, StateCiphertext=nil).
	conn, err := w.repo.CreateCaptureConnection(w.ctx, w.owner, CreateCaptureConnectionInput{
		Name:                 "Internal Staging",
		SourceAppID:          &sourceID,
		Environment:          "staging",
		EnvironmentProfileID: &prof.ID,
		RuntimeProvider:      browser.RuntimePrivateRunner,
		Origin:               "https://internal.vpc.local",
		Hosts:                []string{"internal.vpc.local"},
		ProtectedPath:        "/dashboard",
		ExpectedAccount:      "demo@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	recipe := w.recipe(t, conn.ID, func(d *browser.Recipe) { d.Version = nil })

	// 1. Pinned offline runner MUST fail closed (no dispatch, zero fallback to otherRunner, zero cloud browser runs).
	offlineJob, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	offlineOutcome, err := w.repo.RunCaptureJob(w.ctx, w.org, offlineJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if offlineOutcome.PrivateDispatch != nil || offlineOutcome.Done || w.browser.runs.Load() != 0 {
		t.Fatalf("pinned offline runner must fail closed with retryable backoff and 0 browser runs: out=%+v runs=%d", offlineOutcome, w.browser.runs.Load())
	}
	offlineRow := w.job(t, offlineJob.ID)
	if offlineRow.FailureCode == nil || *offlineRow.FailureCode != string(browser.ProviderUnavailable) {
		t.Fatalf("expected provider_unavailable on offline pinned runner, got %+v", offlineRow)
	}

	// 2. Online pinned runner after heartbeat receives secret-free PrivateCaptureDispatch (without SaaS signIn!).
	if _, err := w.repo.HeartbeatPrivateRunner(w.ctx, reg.Runner.ID, reg.Token, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	liveJob, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	// Create a real active ReleaseAutomationRun with RecoveryAttempt=2 so CaptureCompletedSignaler wakes it.
	evID := cuid.New()
	runID := "run_vpc_" + cuid.New()
	w.db.Client.ReleaseSourceEvent.Create().
		SetID(evID).
		SetOrganizationID(w.org).
		SetSourceAppID(w.source.ID).
		SetSemanticKey("sem-" + evID).
		SetDeliveryID("del-" + evID).
		SetSnapshot(automation.Event{Family: automation.Deployed, Origin: "live"}).
		SetVersionIds([]string{}).
		SetMode("automation").
		SetDisposition("queued").
		SetReason("test").
		SaveX(testFixtureCtx(w.ctx))
	w.db.Client.ReleaseAutomationRun.Create().
		SetID(runID).
		SetOrganizationID(w.org).
		SetEventID(evID).
		SetWorkflowID("release-automation-" + runID + "-r2").
		SetStatus("running").
		SetRecoveryAttempt(2).
		SaveX(testFixtureCtx(w.ctx))
	w.exec(t, `UPDATE capture_job SET "triggerRunId"=$1 WHERE id=$2`, runID, liveJob.ID)

	dispatchOutcome, err := w.repo.RunCaptureJob(w.ctx, w.org, liveJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if dispatchOutcome.Done || dispatchOutcome.PrivateDispatch == nil {
		t.Fatalf("expected non-done PrivateDispatch for online VPC runner, got %+v", dispatchOutcome)
	}
	disp := *dispatchOutcome.PrivateDispatch
	if disp.TaskQueue != reg.Runner.TaskQueue || disp.Task.UploadURL == "" || disp.StagingObjKey == "" {
		t.Fatalf("unexpected dispatch payload: %+v", disp)
	}
	// Verify no synthetic "private:..." BrowserSessionID was stamped on the CaptureAttempt.
	attRow := w.db.Client.CaptureAttempt.GetX(testFixtureCtx(w.ctx), disp.AttemptID)
	if attRow.BrowserSessionID != nil {
		t.Fatalf("private runner attempt must not set BrowserSessionID, got %q", *attRow.BrowserSessionID)
	}

	// 3. Runner uploads PNG to staging object store and completes the attempt.
	objects.written = makeTestCapturePNG(t)
	finalOutcome, err := w.repo.CompletePrivateCaptureAttempt(w.ctx, w.org, liveJob.ID, disp, privaterunner.Result{
		Uploaded:   true,
		SourcePath: "/dashboard",
	})
	if err != nil || !finalOutcome.Done {
		t.Fatalf("CompletePrivateCaptureAttempt=%+v err=%v", finalOutcome, err)
	}
	doneJob := w.job(t, liveJob.ID)
	if doneJob.Phase != "SUCCEEDED" || doneJob.AssetID == nil {
		t.Fatalf("expected SUCCEEDED job with asset after VPC completion, got %+v", doneJob)
	}
	if promoted := w.db.Client.PlatformAppConnection.GetX(testFixtureCtx(w.ctx), conn.ID); promoted.Status != platformappconnection.StatusREADY {
		t.Fatalf("expected private_runner connection promoted CONNECTING->READY, got %s", promoted.Status)
	}
	if objects.key != disp.StagingObjKey {
		t.Fatalf("expected staging object %q to be cleaned up via Delete, last key=%q", disp.StagingObjKey, objects.key)
	}
	reports, err := w.repo.ListCaptureQualityReportsForJob(w.ctx, w.owner, liveJob.ID)
	if err != nil || len(reports) != 1 || !reports[0].Passed {
		t.Fatalf("expected passing CaptureQualityReport for VPC capture, got %+v err=%v", reports, err)
	}
	signaler.mu.Lock()
	sigs := slices.Clone(signaler.signals)
	signaler.mu.Unlock()
	if !slices.Contains(sigs, runID+":r2:"+liveJob.ID) {
		t.Fatalf("expected CaptureCompletedSignaler notification for %s:r2:%s, got %v", runID, liveJob.ID, sigs)
	}

	// A lost Temporal acknowledgement must not fail a successful upload on redelivery.
	objects.written = nil
	duplicate, err := w.repo.CompletePrivateCaptureAttempt(w.ctx, w.org, liveJob.ID, disp, privaterunner.Result{Uploaded: true})
	if err != nil || !duplicate.Done || w.db.Client.CaptureAttempt.GetX(testFixtureCtx(w.ctx), disp.AttemptID).Status != "SUCCEEDED" {
		t.Fatalf("redelivery corrupted success: %+v %v", duplicate, err)
	}
	retryJob, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	retryDispatch, err := w.repo.RunCaptureJob(w.ctx, w.org, retryJob.ID)
	if err != nil || retryDispatch.PrivateDispatch == nil {
		t.Fatalf("retry dispatch: %v", err)
	}
	for range 2 {
		reaction, err := w.repo.CompletePrivateCaptureAttempt(w.ctx, w.org, retryJob.ID, *retryDispatch.PrivateDispatch, privaterunner.Result{FailureCode: string(browser.ProviderUnavailable), FailureStage: "storage"})
		if err != nil || reaction.Done || w.job(t, retryJob.ID).Phase != "QUEUED" {
			t.Fatalf("lost retry: %+v %v", reaction, err)
		}
	}
	if attempts := w.job(t, retryJob.ID).AttemptHistory; len(attempts) != 1 || attempts[0].FailureStage == nil || *attempts[0].FailureStage != "storage" {
		t.Fatalf("lost private upload stage: %+v", attempts)
	}
	unknown, err := w.repo.RunCaptureJob(w.ctx, w.org, retryJob.ID)
	if err != nil || unknown.PrivateDispatch == nil {
		t.Fatalf("second dispatch: %v", err)
	}
	_, err = w.repo.CompletePrivateCaptureAttempt(w.ctx, w.org, retryJob.ID, *unknown.PrivateDispatch, privaterunner.Result{FailureCode: "synthetic private text", FailureStage: "storage"})
	if got := w.job(t, retryJob.ID); err != nil || got.FailureCode == nil || *got.FailureCode != string(browser.ImageInvalid) || len(got.AttemptHistory) != 2 || *got.AttemptHistory[1].FailureCode != string(browser.ImageInvalid) || got.AttemptHistory[1].FailureStage == nil || *got.AttemptHistory[1].FailureStage != "verification" {
		t.Fatal("untrusted runner text in failure diagnostics")
	}
	expiredJob, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	expired, err := w.repo.RunCaptureJob(w.ctx, w.org, expiredJob.ID)
	if err != nil || expired.PrivateDispatch == nil {
		t.Fatalf("expired dispatch: %v", err)
	}
	past := time.Now().Add(-2 * captureLease)
	w.db.Client.CaptureAttempt.UpdateOneID(expired.PrivateDispatch.AttemptID).SetStartedAt(past).ExecX(testFixtureCtx(w.ctx))
	w.db.Client.PlatformAppConnection.UpdateOneID(conn.ID).SetLeaseExpiresAt(past).ExecX(testFixtureCtx(w.ctx))
	if err := w.repo.ReclaimCaptureResources(w.ctx); err != nil {
		t.Fatal(err)
	}
	late, err := w.repo.CompletePrivateCaptureAttempt(w.ctx, w.org, expiredJob.ID, *expired.PrivateDispatch, privaterunner.Result{Uploaded: true})
	if err != nil || late.Done {
		t.Fatalf("swept attempt stranded a running job: %+v %v", late, err)
	}
	recovered, err := w.repo.RunCaptureJob(w.ctx, w.org, expiredJob.ID)
	if err != nil || recovered.PrivateDispatch == nil || recovered.PrivateDispatch.AttemptID == expired.PrivateDispatch.AttemptID {
		t.Fatalf("lease was not reclaimed: %v", err)
	}
	if _, err := w.repo.CompletePrivateCaptureAttempt(w.ctx, w.org, expiredJob.ID, *recovered.PrivateDispatch, privaterunner.Result{FailureCode: string(browser.ImageInvalid)}); err != nil {
		t.Fatal(err)
	}
	// 4. Pre-scanned PII categories returned by shots-runner block commit with forbidden_view.
	piiJob, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	piiDispatch, err := w.repo.RunCaptureJob(w.ctx, w.org, piiJob.ID)
	if err != nil || piiDispatch.PrivateDispatch == nil {
		t.Fatalf("piiDispatch=%+v err=%v", piiDispatch, err)
	}
	objects.written = makeTestCapturePNG(t)
	piiOutcome, err := w.repo.CompletePrivateCaptureAttempt(w.ctx, w.org, piiJob.ID, *piiDispatch.PrivateDispatch, privaterunner.Result{
		Uploaded:    true,
		SourcePath:  "/dashboard",
		PIIFindings: []string{"aws_access_key"},
	})
	if err != nil || !piiOutcome.Done {
		t.Fatalf("piiOutcome=%+v err=%v", piiOutcome, err)
	}
	if got := w.job(t, piiJob.ID); got.Phase != "FAILED" || got.FailureCode == nil || *got.FailureCode != string(browser.ForbiddenView) {
		t.Fatalf("expected pre-scanned PII failure forbidden_view, got %+v", got)
	}
}

func TestCapturePlatformEphemeralPreviewOriginSharedReadFanoutAndVLMRubric(t *testing.T) {
	w := newCaptureWorld(t)
	rtRunner := &scriptedRuntimeBrowser{scriptedBrowser: w.browser}
	w.repo.WithAuthenticatedCapture(rtRunner, w.keys)
	w.repo.WithAutomationModel(fakeVisionModel{fn: func(_ context.Context, _ platformai.Request, out any) (platformai.Usage, error) {
		raw := `{"verified":true,"reason":"Clean dashboard verified","rubric":{"authenticated_app_visible":true,"no_error_or_bot_challenge":true,"no_loading_spinner_or_skeleton":true,"shows_target_release_change":true,"clean_unclipped_layout":true,"no_exposed_secrets_or_pii":true}}`
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			return platformai.Usage{}, err
		}
		return platformai.Usage{InputTokens: 120, OutputTokens: 30}, nil
	}}).WithMonthlyMeter(&recordingMonthlyMeter{})

	prof, err := w.repo.CreateEnvironmentProfile(w.ctx, w.owner, CreateEnvironmentProfileInput{
		Slug:                   "bb-preview",
		Name:                   "Browserbase PR Previews",
		RuntimeProvider:        browser.RuntimeBrowserbase,
		AllowEphemeralPreviews: true,
		PreviewHostPatterns:    []string{"*.staging.vercel.app"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sourceID := w.source.ID
	conn, err := w.repo.CreateCaptureConnection(w.ctx, w.owner, CreateCaptureConnectionInput{
		Name:                 "Preview App",
		SourceAppID:          &sourceID,
		Environment:          "staging",
		EnvironmentProfileID: &prof.ID,
		RuntimeProvider:      browser.RuntimeBrowserbase,
		Origin:               "https://app.example.com",
		Hosts:                []string{"app.example.com"},
		ProtectedPath:        "/dashboard",
		ExpectedAccount:      "demo@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	w.signIn(t, conn.ID)
	recipe := w.recipe(t, conn.ID, func(d *browser.Recipe) {
		d.Version = nil
		d.VerifyWithVision = true
	})

	// 1. Ephemeral PR preview URL binding: matching preview host sets TargetOriginOverride;
	// non-matching host is ignored (fails closed back to canonical connection.Origin).
	connRow := w.db.Client.PlatformAppConnection.GetX(testFixtureCtx(w.ctx), conn.ID)
	recipeRow := w.db.Client.CaptureRecipe.GetX(testFixtureCtx(w.ctx), recipe.ID)
	previewURL := "https://pr-42.staging.vercel.app/ignored-path?x=1"
	depMatch := w.db.Client.DeploymentEvent.Create().
		SetID(cuid.New()).
		SetOrganizationID(w.org).
		SetSourceAppID(w.source.ID).
		SetExternalID("ext-match-" + cuid.New()).
		SetEnvironment("staging").
		SetURL(previewURL).
		SetDeployedAt(time.Now().UTC()).
		SaveX(testFixtureCtx(w.ctx))
	tx1, err := w.db.Client.Tx(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	previewJob, err := admitCaptureJob(testFixtureCtx(w.ctx), tx1, w.owner, recipeRow, connRow, capturejob.KindDeployment, depMatch, "dep:preview:1", nil, nil)
	if err != nil {
		_ = tx1.Rollback()
		t.Fatal(err)
	}
	if err := tx1.Commit(); err != nil {
		t.Fatal(err)
	}
	if previewJob.TargetOriginOverride == nil || *previewJob.TargetOriginOverride != "https://pr-42.staging.vercel.app" {
		t.Fatalf("expected TargetOriginOverride=https://pr-42.staging.vercel.app, got %v", previewJob.TargetOriginOverride)
	}

	evilURL := "https://evil.attacker.test/"
	depEvil := w.db.Client.DeploymentEvent.Create().
		SetID(cuid.New()).
		SetOrganizationID(w.org).
		SetSourceAppID(w.source.ID).
		SetExternalID("ext-evil-" + cuid.New()).
		SetEnvironment("staging").
		SetURL(evilURL).
		SetDeployedAt(time.Now().UTC().Add(time.Second)).
		SaveX(testFixtureCtx(w.ctx))
	tx2, err := w.db.Client.Tx(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	evilJob, err := admitCaptureJob(testFixtureCtx(w.ctx), tx2, w.owner, recipeRow, connRow, capturejob.KindDeployment, depEvil, "dep:evil:1", nil, nil)
	if err != nil {
		_ = tx2.Rollback()
		t.Fatal(err)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatal(err)
	}
	if evilJob.TargetOriginOverride != nil {
		t.Fatalf("unapproved preview host must NOT set TargetOriginOverride, got %v", *evilJob.TargetOriginOverride)
	}

	// 2. Browserbase shared read fan-out: TWO concurrent jobs claim simultaneously on the
	// same Browserbase persistent context while an exclusive "write:vault:" lease blocks new readers
	// AND requeues in-flight readers cleanly on commit instead of stranding them in RUNNING!
	j1, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	j2, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	claim1, out1, err := w.repo.claimCaptureJob(testFixtureCtx(w.ctx), w.org, j1.ID)
	if err != nil || claim1 == nil || !claim1.readShared || out1 != nil {
		t.Fatalf("first Browserbase read claim failed: claim=%+v out=%+v err=%v", claim1, out1, err)
	}
	claim2, out2, err := w.repo.claimCaptureJob(testFixtureCtx(w.ctx), w.org, j2.ID)
	if err != nil || claim2 == nil || !claim2.readShared || out2 != nil {
		t.Fatalf("second concurrent Browserbase read claim should succeed: claim=%+v out=%+v err=%v", claim2, out2, err)
	}
	// Place an exclusive "write:vault:" lease and prove:
	// (a) a 3rd reader backs off, and
	// (b) claim1 attempting commitCapture gets requeued to QUEUED (not stranded in RUNNING!).
	w.db.Client.PlatformAppConnection.UpdateOneID(conn.ID).
		SetLeaseJobID("write:vault:test").
		SetLeaseExpiresAt(time.Now().UTC().Add(time.Minute)).
		ExecX(testFixtureCtx(w.ctx))
	j3, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	claim3, out3, err := w.repo.claimCaptureJob(testFixtureCtx(w.ctx), w.org, j3.ID)
	if err != nil || claim3 != nil || out3 == nil || out3.Done {
		t.Fatalf("write:vault: lease must block concurrent Browserbase readers: claim=%+v out=%+v err=%v", claim3, out3, err)
	}
	fencedOut, err := w.repo.commitCapture(testFixtureCtx(w.ctx), claim1, nil, uuid.NewString(), nil, nil, false, nil)
	if err != nil || fencedOut == nil || fencedOut.Done {
		t.Fatalf("write-lease fenced shared read must requeue cleanly, got out=%+v err=%v", fencedOut, err)
	}
	if j1Row := w.db.Client.CaptureJob.GetX(testFixtureCtx(w.ctx), j1.ID); j1Row.Phase != capturejob.PhaseQUEUED {
		t.Fatalf("expected fenced read job reset to QUEUED, got %s", j1Row.Phase)
	}

	// Clear the write lease and finish j3 end-to-end to verify VLM 6-check rubric persistence!
	w.db.Client.PlatformAppConnection.UpdateOneID(conn.ID).ClearLeaseJobID().ClearLeaseExpiresAt().ExecX(testFixtureCtx(w.ctx))
	w.db.Client.CaptureAttempt.UpdateOneID(claim2.attempt.ID).SetStatus("CANCELLED").ExecX(testFixtureCtx(w.ctx))
	if outcome, err := w.repo.RunCaptureJob(w.ctx, w.org, j3.ID); err != nil || !outcome.Done {
		t.Fatalf("RunCaptureJob with VLM rubric failed: out=%+v err=%v", outcome, err)
	}
	reports, err := w.repo.ListCaptureQualityReportsForJob(w.ctx, w.owner, j3.ID)
	if err != nil || len(reports) != 1 || !reports[0].Passed || reports[0].VLMRubric == nil || reports[0].VLMRubric["authenticated_app_visible"] != true || reports[0].VLMRubric["no_exposed_secrets_or_pii"] != true {
		t.Fatalf("expected persisted 6-check binary VLM rubric on CaptureQualityReport, got %+v err=%v", reports, err)
	}

	// 3. BrowserSemaphore contention backs off without allocating any remote browser!
	sem := &fakeBrowserSemaphore{allow: false}
	w.repo.WithBrowserSemaphore(sem)
	runsBefore := w.browser.runs.Load()
	jSem, err := w.repo.RequestCaptureJob(w.ctx, w.owner, recipe.ID, CaptureJobRequest{Test: true})
	if err != nil {
		t.Fatal(err)
	}
	semOut, err := w.repo.RunCaptureJob(w.ctx, w.org, jSem.ID)
	if err != nil || semOut == nil || semOut.Done || sem.calls == 0 || w.browser.runs.Load() != runsBefore {
		t.Fatalf("saturated browser semaphore must back off with 0 browser runs: out=%+v err=%v calls=%d", semOut, err, sem.calls)
	}
}

func TestCapturePlatformProbeBatchSurfacesCodePathGlobsAutoDraftAndMotionClip(t *testing.T) {
	w := newCaptureWorld(t)
	other := newCaptureWorld(t)
	motionDispatcher := &recordingMotionClips{}
	w.repo.WithMotionClipDispatcher(motionDispatcher)
	other.repo.WithMotionClipDispatcher(motionDispatcher)

	// 1. ProbeCaptureURL detects Vercel Protection, Cloudflare Access, and WAF challenge;
	// verifyDeploymentTargetReady accepts 200/302 and rejects 404/429/503.
	probeSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/vercel":
			rw.Header().Set("X-Vercel-Id", "sfo1::test")
			rw.WriteHeader(http.StatusUnauthorized)
			_, _ = rw.Write([]byte("Vercel Authentication Required"))
		case "/cf-access":
			rw.Header().Set("Location", "https://acme.cloudflareaccess.com/cdn-cgi/access/login")
			rw.WriteHeader(http.StatusFound)
		case "/waf":
			rw.Header().Set("Cf-Mitigated", "challenge")
			rw.WriteHeader(http.StatusForbidden)
			_, _ = rw.Write([]byte("Just a moment..."))
		case "/ready-redirect":
			rw.Header().Set("Location", "/login")
			rw.WriteHeader(http.StatusFound)
		case "/not-ready-404":
			rw.WriteHeader(http.StatusNotFound)
		case "/not-ready-429":
			rw.WriteHeader(http.StatusTooManyRequests)
		case "/not-ready-503":
			rw.WriteHeader(http.StatusServiceUnavailable)
		default:
			rw.WriteHeader(http.StatusOK)
			_, _ = rw.Write([]byte("OK"))
		}
	}))
	defer probeSrv.Close()
	w.repo.web = probeSrv.Client()

	vRes, err := w.repo.ProbeCaptureURL(w.ctx, w.owner, probeSrv.URL+"/vercel")
	if err != nil || vRes.DetectedProtection != "vercel_protection" || vRes.RecommendedHeaderName != "x-vercel-protection-bypass" {
		t.Fatalf("vercel probe=%+v err=%v", vRes, err)
	}
	cfRes, err := w.repo.ProbeCaptureURL(w.ctx, w.owner, probeSrv.URL+"/cf-access")
	if err != nil || cfRes.DetectedProtection != "cloudflare_access" || cfRes.RecommendedHeaderName != "CF-Access-Client-Id" {
		t.Fatalf("cf access probe=%+v err=%v", cfRes, err)
	}
	wafRes, err := w.repo.ProbeCaptureURL(w.ctx, w.owner, probeSrv.URL+"/waf")
	if err != nil || wafRes.DetectedProtection != "waf_challenge" || wafRes.RecommendedHeaderName != "X-Shots-Verify" {
		t.Fatalf("waf probe=%+v err=%v", wafRes, err)
	}
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"/ok", true},
		{"/ready-redirect", true},
		{"/not-ready-404", false},
		{"/not-ready-429", false},
		{"/not-ready-503", false},
	} {
		if got := w.repo.verifyDeploymentTargetReady(w.ctx, browser.Target{Origin: probeSrv.URL, ProtectedPath: tc.path}); got != tc.want {
			t.Fatalf("verifyDeploymentTargetReady(%s)=%v, want %v", tc.path, got, tc.want)
		}
	}

	// 2. BatchCreateDiscoveredSurfaces creates linked surfaces & DRAFT recipes + CodePathGlobs CRUD.
	conn, activeRecipe := w.ready(t)
	batch, err := w.repo.BatchCreateDiscoveredSurfaces(w.ctx, w.owner, conn.ID, []BatchDiscoveredRouteInput{
		{Path: "/analytics", Label: "Analytics"},
		{Path: "/settings/billing", Label: "Billing Settings"},
	})
	if err != nil || len(batch.SurfaceIDs) != 2 || len(batch.RecipeIDs) != 2 {
		t.Fatalf("BatchCreateDiscoveredSurfaces=%+v err=%v", batch, err)
	}
	globs := []string{"apps/web/app/analytics/**", "apps/web/components/charts/*"}
	updatedSurf, err := w.repo.UpdateProductSurface(w.ctx, w.owner, batch.SurfaceIDs[0], UpdateProductSurfaceInput{
		CodePathGlobs: &globs,
	})
	if err != nil || len(updatedSurf.CodePathGlobs) != 2 || updatedSurf.CodePathGlobs[0] != globs[0] {
		t.Fatalf("UpdateProductSurface CodePathGlobs=%+v err=%v", updatedSurf, err)
	}
	surfRow := w.db.Client.ProductSurface.GetX(testFixtureCtx(w.ctx), batch.SurfaceIDs[0])
	if !slices.Equal(surfRow.CodePathGlobs, globs) {
		t.Fatalf("persisted ProductSurface.CodePathGlobs=%v, want %v", surfRow.CodePathGlobs, globs)
	}

	// 3. autoDraftUnmatchedRouteRecipes drafts a DRAFT recipe linked to a real ProductSurface so test capture works.
	w.db.Client.PlatformAppConnection.UpdateOneID(conn.ID).SetDiscoveredRoutes([]map[string]string{
		{"path": "/invoices", "label": "Invoices"},
	}).ExecX(testFixtureCtx(w.ctx))
	prEvent := &ent.ReleaseSourceEvent{
		OrganizationID: w.org,
		SourceAppID:    w.source.ID,
		Snapshot: automation.Event{
			Fields: map[string]automation.Value{
				"pr.files": {Values: []string{"apps/web/app/invoices/page.tsx"}},
			},
		},
	}
	w.repo.autoDraftUnmatchedRouteRecipes(testFixtureCtx(w.ctx), w.org, prEvent)
	drafted, err := w.db.Client.CaptureRecipe.Query().Where(
		capturerecipe.OrganizationID(w.org),
		capturerecipe.AppConnectionID(conn.ID),
		capturerecipe.StatusEQ(capturerecipe.StatusDRAFT),
		capturerecipe.NameContainsFold("Invoices"),
	).First(testFixtureCtx(w.ctx))
	if err != nil || drafted.SurfaceID == nil || *drafted.SurfaceID == "" {
		t.Fatalf("expected auto-drafted recipe with linked SurfaceID, got %+v err=%v", drafted, err)
	}
	if _, err := w.repo.RequestCaptureJob(w.ctx, w.owner, drafted.ID, CaptureJobRequest{Test: true}); err != nil {
		t.Fatalf("auto-drafted recipe should admit a test capture job cleanly: %v", err)
	}

	// 4. RequestCaptureMotionClip + idempotency + UUID AssetID + org/<org>/derived/ key + CompleteMotionClipAsset.
	w.db.Client.BrandKit.Create().
		SetID(cuid.New()).
		SetOrganizationID(w.org).
		SetName("Acme Brand").
		SetVersion(2).
		SetStatus(brandkit.StatusACTIVE).
		SetDefinition(map[string]any{"colors": map[string]any{"background": "#0B0D17", "accent": "#7C3AED"}}).
		SaveX(testFixtureCtx(w.ctx))
	goodJob := w.request(t, activeRecipe.ID)
	if out := w.run(t, goodJob.ID); !out.Done {
		t.Fatalf("expected active capture job to succeed, got %+v", out)
	}
	clipRes, err := w.repo.RequestCaptureMotionClip(w.ctx, w.owner, goodJob.ID)
	if err != nil || clipRes.AssetID == "" || clipRes.WorkflowID == "" {
		t.Fatalf("RequestCaptureMotionClip=%+v err=%v", clipRes, err)
	}
	if _, err := uuid.Parse(clipRes.AssetID); err != nil {
		t.Fatalf("motion clip AssetID must be a valid UUID for download route, got %q: %v", clipRes.AssetID, err)
	}
	// Repeat call while PENDING returns existing clip idempotently without dispatching a second workflow.
	clipRes2, err := w.repo.RequestCaptureMotionClip(w.ctx, w.owner, goodJob.ID)
	if err != nil || clipRes2.AssetID != clipRes.AssetID {
		t.Fatalf("repeat RequestCaptureMotionClip=%+v err=%v, want same AssetID %q", clipRes2, err, clipRes.AssetID)
	}
	motionDispatcher.mu.Lock()
	started := slices.Clone(motionDispatcher.started)
	motionDispatcher.mu.Unlock()
	if len(started) != 1 || started[0].req.BackgroundHex != "#0B0D17" || len(started[0].req.FrameURLs) == 0 {
		t.Fatalf("unexpected MotionClipRequest dispatched: %+v", started)
	}
	if err := w.repo.CompleteMotionClipAsset(w.ctx, w.org, clipRes.AssetID, 524288, true); err != nil {
		t.Fatalf("CompleteMotionClipAsset: %v", err)
	}
	clipAsset := w.db.Client.Asset.GetX(testFixtureCtx(w.ctx), clipRes.AssetID)
	wantPrefix := "org/" + w.org + "/derived/"
	if clipAsset.Status != asset.StatusUPLOADED || clipAsset.Bytes != 524288 || !strings.HasPrefix(clipAsset.MediaType, "video/mp4") || !strings.HasPrefix(clipAsset.ObjectKey, wantPrefix) {
		t.Fatalf("unexpected completed motion clip asset: %+v (want key prefix %q)", clipAsset, wantPrefix)
	}
	jobRow := w.db.Client.CaptureJob.GetX(testFixtureCtx(w.ctx), goodJob.ID)
	if jobRow.MotionClipAssetID == nil || *jobRow.MotionClipAssetID != clipRes.AssetID {
		t.Fatalf("expected MotionClipAssetID=%q on job, got %v", clipRes.AssetID, jobRow.MotionClipAssetID)
	}

	// 5. Cross-tenant isolation: other workspace gets ErrNotFound on surfaces, batch surfaces, and motion clip.
	if _, err := other.repo.UpdateProductSurface(other.ctx, other.owner, batch.SurfaceIDs[0], UpdateProductSurfaceInput{CodePathGlobs: &globs}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("cross-tenant UpdateProductSurface=%v, want ErrNotFound", err)
	}
	if _, err := other.repo.BatchCreateDiscoveredSurfaces(other.ctx, other.owner, conn.ID, []BatchDiscoveredRouteInput{{Path: "/x", Label: "X"}}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("cross-tenant BatchCreateDiscoveredSurfaces=%v, want ErrNotFound", err)
	}
	if _, err := other.repo.RequestCaptureMotionClip(other.ctx, other.owner, goodJob.ID); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("cross-tenant RequestCaptureMotionClip=%v, want ErrNotFound", err)
	}

	// 6. Webhook-only frontend providers (gitlab, render) save cleanly with secret and NO API token.
	w.repo.WithWebhooks(bytes.Repeat([]byte{0x42}, 32), nil)
	for _, prov := range []string{"gitlab", "render"} {
		saved, err := w.repo.SaveFrontendSource(w.ctx, w.owner, FrontendSourceInput{
			Name:      "Deploy " + prov,
			Provider:  prov,
			AccountID: "acct-" + prov,
			ProjectID: "proj-" + prov,
			Secret:    "webhook-secret-1234567890",
			Enabled:   true,
			Policy:    fd.Policy{SchemaVersion: 1, Environments: []string{"production"}},
		})
		if err != nil {
			t.Fatalf("SaveFrontendSource(%s): %v", prov, err)
		}
		if saved.Health != "webhooks_only" || !saved.HasSecret || saved.HasToken {
			t.Fatalf("SaveFrontendSource(%s)=%+v, want health=webhooks_only hasSecret=true hasToken=false", prov, saved)
		}
	}
}
