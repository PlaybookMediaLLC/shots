// Command shots-runner runs an outbound-only private VPC browser capture worker
// inside a customer's own cluster or network. It opens zero inbound ports: it
// authenticates outbound to the Shots API for heartbeats and polls its dedicated
// per-tenant Temporal task queue (`platform-capture-private:<org>:<runnerId>`),
// enforcing an air-gapped CDP Fetch egress policy that allows only approved
// internal hosts/CIDRs while unconditionally blocking cloud instance metadata
// endpoints (169.254.169.254, fd00:ec2::254).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	navmodel "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/navigation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/pii"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/privaterunner"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/platformai"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalpublishing"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
)

const runnerVersion = "shots-runner/1.0.0"

var (
	errRunnerUnauthorized = errors.New("runner token unauthorized or revoked")
	blockedMetadataNets   = []netip.Prefix{
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("fd00:ec2::/32"),
	}
)

// airGapPolicy enforces air-gapped browser egress rules at both URL and dial
// time: only explicitly allowed internal hosts or CIDRs may be reached, and
// cloud metadata ranges (169.254.0.0/16, fd00:ec2::/32, including IPv4-mapped
// IPv6 forms) are unconditionally blocked regardless of configuration.
type airGapPolicy struct {
	AllowedHosts []string
	AllowedCIDRs []netip.Prefix
}

func isMetadataIP(addr netip.Addr) bool {
	u := addr.Unmap()
	for _, prefix := range blockedMetadataNets {
		if prefix.Contains(u) {
			return true
		}
	}
	return false
}

func (p airGapPolicy) cidrAllowed(addr netip.Addr) bool {
	u := addr.Unmap()
	if isMetadataIP(u) {
		return false
	}
	for _, prefix := range p.AllowedCIDRs {
		if prefix.Contains(u) {
			return true
		}
	}
	return false
}

func (p airGapPolicy) AllowsHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" {
		return false
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		if isMetadataIP(addr) {
			return false
		}
		if len(p.AllowedCIDRs) > 0 && p.cidrAllowed(addr) {
			return true
		}
		return browser.HostApproved(h, p.AllowedHosts)
	}
	return browser.HostApproved(h, p.AllowedHosts)
}

func (p airGapPolicy) AllowsAddr(addr netip.Addr) bool {
	u := addr.Unmap()
	if isMetadataIP(u) {
		return false
	}
	if len(p.AllowedCIDRs) > 0 {
		return p.cidrAllowed(u)
	}
	if u.IsLoopback() || u.IsUnspecified() {
		return false
	}
	return true
}

func (p airGapPolicy) AllowsURL(ctx context.Context, rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !p.AllowsHost(host) {
		return false
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return false
	}
	for _, a := range addrs {
		if !p.AllowsAddr(a) {
			return false
		}
	}
	return true
}

func (p airGapPolicy) dialer(blockAddr string) *net.Dialer {
	return &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if blockAddr != "" && address == blockAddr {
				return errors.New("blocked by air-gap policy")
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return errors.New("blocked by air-gap policy")
			}
			addr, err := netip.ParseAddr(host)
			if err != nil || !p.AllowsAddr(addr) {
				return errors.New("blocked by air-gap policy")
			}
			return nil
		},
	}
}

// startAirGapProxy launches a loopback HTTP/CONNECT proxy passed to Chromium
// via --proxy-server so every navigation, redirect, subresource fetch, and DNS
// resolution is checked against airGapPolicy at TCP dial time.
func startAirGapProxy(policy airGapPolicy) (string, func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	proxyAddr := ln.Addr().String()
	dialer := policy.dialer(proxyAddr)
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		MaxIdleConns:          32,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				host, port, err := net.SplitHostPort(r.Host)
				if err != nil || port == "" || !policy.AllowsHost(host) {
					http.Error(w, "blocked by air-gap policy", http.StatusForbidden)
					return
				}
				up, err := dialer.DialContext(r.Context(), "tcp", net.JoinHostPort(host, port))
				if err != nil {
					http.Error(w, "blocked by air-gap policy", http.StatusForbidden)
					return
				}
				hj, ok := w.(http.Hijacker)
				if !ok {
					_ = up.Close()
					http.Error(w, "hijack unsupported", http.StatusInternalServerError)
					return
				}
				clientConn, _, err := hj.Hijack()
				if err != nil {
					_ = up.Close()
					return
				}
				_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
				go func() {
					_, _ = io.Copy(up, clientConn)
					_ = up.Close()
				}()
				go func() {
					_, _ = io.Copy(clientConn, up)
					_ = clientConn.Close()
				}()
				return
			}
			targetHost := r.URL.Hostname()
			if targetHost == "" {
				targetHost = r.Host
				if h, _, splitErr := net.SplitHostPort(targetHost); splitErr == nil {
					targetHost = h
				}
			}
			if !policy.AllowsHost(targetHost) {
				http.Error(w, "blocked by air-gap policy", http.StatusForbidden)
				return
			}
			outReq := r.Clone(r.Context())
			outReq.RequestURI = ""
			resp, err := transport.RoundTrip(outReq)
			if err != nil {
				http.Error(w, "blocked by air-gap policy", http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			for k, vals := range resp.Header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	stop := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		transport.CloseIdleConnections()
	}
	return ln.Addr().String(), stop, nil
}

// Runner-local session mounts are bound to exactly one authorized connection.
// No task can select a filesystem path or supply cookies.
func runnerState(task privaterunner.Task, target browser.Target) (*browser.State, error) {
	path := os.Getenv("SHOTS_RUNNER_SESSION_FILE")
	if path == "" {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, &browser.Failure{Code: browser.NeedsAuth}
	}
	defer file.Close()
	var mount struct {
		ConnectionID string         `json:"connectionId"`
		Origin       string         `json:"origin"`
		Account      string         `json:"account"`
		State        *browser.State `json:"state"`
	}
	if json.NewDecoder(io.LimitReader(file, 4<<20)).Decode(&mount) != nil || task.ConnectionID == "" || mount.ConnectionID != task.ConnectionID || mount.Origin != target.Origin || mount.Account != target.ExpectedAccount {
		return nil, &browser.Failure{Code: browser.NeedsAuth}
	}
	return browser.FilterBootstrapState(mount.State, target)
}

// The customer opts into a local compatible model. The task can neither
// choose its endpoint nor make the client follow redirects out of the VPC.
func runnerNavigation(task privaterunner.Task) browser.NextNavigationAction {
	model := strings.TrimSpace(os.Getenv("SHOTS_RUNNER_NAVIGATION_MODEL"))
	if task.Recipe.Navigation == nil || model == "" {
		return nil
	}
	port, err := strconv.ParseUint(os.Getenv("SHOTS_RUNNER_NAVIGATION_PORT"), 10, 16)
	if err != nil || port == 0 {
		return nil
	}
	client := &platformai.Client{BaseURL: fmt.Sprintf("http://127.0.0.1:%d/v1", port), Models: map[platformai.Role]string{platformai.RoleFast: model},
		HTTP: &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	return func(ctx context.Context, view browser.NavigationObservation) (browser.NavigationChoice, error) {
		var choice browser.NavigationChoice
		prompt, ok := navmodel.Prompt(task.Recipe.Navigation.Objective, task.ReleaseChange, view)
		if !ok {
			return choice, &browser.Failure{Code: browser.NavigationInvalid}
		}
		if _, err := client.Structured(ctx, navmodel.Request(prompt), &choice); err != nil {
			return choice, &browser.Failure{Code: browser.NavigationUnavailable}
		}
		return choice, nil
	}
}

func executePrivateCapture(ctx context.Context, chromeBin string, policy airGapPolicy, uploadClient *http.Client, task privaterunner.Task) (*privaterunner.Result, error) {
	target := browser.Target{
		Origin:           strings.TrimSpace(task.TargetOrigin),
		Hosts:            task.ApprovedHosts,
		ProtectedPath:    strings.TrimSpace(task.ProtectedPath),
		ExpectedAccount:  strings.TrimSpace(task.ExpectedAccount),
		IdentitySelector: strings.TrimSpace(task.IdentitySelector),
	}
	startPath := target.ProtectedPath
	if !strings.HasPrefix(startPath, "/") {
		startPath = "/" + startPath
	}
	if !policy.AllowsURL(ctx, strings.TrimRight(target.EffectiveOrigin(), "/")+startPath) {
		return &privaterunner.Result{FailureCode: string(browser.OriginRefused)}, nil
	}
	proxyAddr, stopProxy, err := startAirGapProxy(policy)
	if err != nil {
		return &privaterunner.Result{FailureCode: string(browser.ProviderUnavailable), FailureStage: "allocation"}, nil
	}
	defer stopProxy()

	l := launcher.New().
		Headless(true).
		Leakless(false).
		Proxy("http://"+proxyAddr).
		Set("proxy-bypass-list", "<-loopback>").
		NoSandbox(os.Getenv("SHOTS_RUNNER_NO_SANDBOX") == "true")
	if chromeBin != "" {
		l = l.Bin(chromeBin)
	}
	controlURL, err := l.Launch()
	if err != nil {
		return &privaterunner.Result{FailureCode: string(browser.ProviderUnavailable), FailureStage: "allocation"}, nil
	}
	// LIFO defer order: Kill Chromium first, then clean up its temp user-data-dir.
	defer l.Cleanup()
	defer l.Kill()

	b := rod.New().ControlURL(controlURL).Context(ctx).NoDefaultDevice()
	if err := b.Connect(); err != nil {
		return &privaterunner.Result{FailureCode: string(browser.ProviderUnavailable), FailureStage: "allocation"}, nil
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = b.Context(closeCtx).Close()
	}()

	if err := (proto.BrowserSetDownloadBehavior{Behavior: proto.BrowserSetDownloadBehaviorBehaviorDeny}).Call(b); err != nil {
		return &privaterunner.Result{FailureCode: string(browser.ProviderUnavailable), FailureStage: "allocation"}, nil
	}
	state, err := runnerState(task, target)
	if err != nil {
		return &privaterunner.Result{FailureCode: string(browser.NeedsAuth)}, nil
	}
	runRes, runErr := browser.Run(ctx, b, browser.RunInput{
		State:               state,
		CachedSteps:         browser.PrivateRoute(task.CachedSteps),
		NextNavigation:      runnerNavigation(task),
		Target:              target,
		Recipe:              task.Recipe,
		ExpectedRevision:    task.ExpectedRevision,
		AllowPrivateNetwork: true,
	})
	if runErr != nil {
		var failure *browser.Failure
		if errors.As(runErr, &failure) {
			return &privaterunner.Result{FailureCode: string(failure.Code)}, nil
		}
		return &privaterunner.Result{FailureCode: string(browser.ProviderUnavailable)}, nil
	}
	if len(runRes.Image) == 0 {
		return &privaterunner.Result{FailureCode: string(browser.ImageInvalid)}, nil
	}
	if err := uploadCapturedImage(ctx, uploadClient, task.UploadURL, task.UploadContentType, runRes.Image); err != nil {
		return &privaterunner.Result{FailureCode: string(browser.ProviderUnavailable), FailureStage: "storage"}, nil
	}
	// Scan visible text locally inside the VPC so raw customer page text or
	// leaked secrets never enter Temporal workflow history.
	piiFindings := pii.ScanText(runRes.VisibleTextSample, pii.ScanOptions{
		AllowedEmails: []string{task.ExpectedAccount},
	})
	for i := range runRes.ClickPoints {
		runRes.ClickPoints[i].Label = ""
	}
	return &privaterunner.Result{
		CompiledSteps:    browser.PrivateRoute(runRes.CompiledSteps),
		CacheHit:         runRes.CacheHit,
		Uploaded:         true,
		AssetBytes:       len(runRes.Image),
		SourcePath:       runRes.SourcePath,
		ObservedRevision: runRes.ObservedRevision,
		Focus:            runRes.Focus,
		ClickPoints:      runRes.ClickPoints,
		BrokenImages:     runRes.BrokenImages,
		HTTPErrors:       runRes.HTTPErrors,
		RefusedRequests:  runRes.RefusedRequests,
		PIIFindings:      piiFindings,
	}, nil
}

func uploadCapturedImage(ctx context.Context, client *http.Client, uploadURL, contentType string, imageBytes []byte) error {
	parsed, err := url.Parse(strings.TrimSpace(uploadURL))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return errors.New("invalid upload url")
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && os.Getenv("SHOTS_RUNNER_ALLOW_LOCAL_UPLOAD") == "true") {
		return errors.New("upload url must use https")
	}
	if client == nil {
		tr := publicnet.Transport()
		if os.Getenv("SHOTS_RUNNER_ALLOW_LOCAL_UPLOAD") == "true" {
			tr = http.DefaultTransport.(*http.Transport).Clone()
		}
		client = &http.Client{Timeout: 30 * time.Second, Transport: tr}
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "image/png"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, bytes.NewReader(imageBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("If-None-Match", "*")
	req.ContentLength = int64(len(imageBytes))
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("upload returned status %d", resp.StatusCode)
	}
	return nil
}

func sendHeartbeat(ctx context.Context, client *http.Client, apiBase, runnerID, token string) error {
	body, _ := json.Marshal(map[string]string{"version": runnerVersion})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(apiBase, "/")+"/v1/private-runners/"+url.PathEscape(runnerID)+"/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w: status %d", errRunnerUnauthorized, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("heartbeat rejected with status %d", resp.StatusCode)
	}
	return nil
}

func parsePolicyFromEnv() (airGapPolicy, error) {
	var p airGapPolicy
	for _, h := range strings.Split(os.Getenv("SHOTS_RUNNER_ALLOWED_HOSTS"), ",") {
		trimmed := strings.ToLower(strings.TrimSpace(h))
		if trimmed == "" {
			continue
		}
		if trimmed == "*" || (strings.HasPrefix(trimmed, "*") && !strings.HasPrefix(trimmed, "*.")) {
			return p, fmt.Errorf("invalid SHOTS_RUNNER_ALLOWED_HOSTS wildcard %q", trimmed)
		}
		p.AllowedHosts = append(p.AllowedHosts, trimmed)
	}
	for _, c := range strings.Split(os.Getenv("SHOTS_RUNNER_ALLOWED_CIDRS"), ",") {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			prefix, err := netip.ParsePrefix(trimmed)
			if err != nil {
				return p, fmt.Errorf("invalid SHOTS_RUNNER_ALLOWED_CIDRS entry %q: %w", trimmed, err)
			}
			p.AllowedCIDRs = append(p.AllowedCIDRs, prefix)
		}
	}
	if len(p.AllowedHosts) == 0 && len(p.AllowedCIDRs) == 0 {
		return p, errors.New("SHOTS_RUNNER_ALLOWED_HOSTS or SHOTS_RUNNER_ALLOWED_CIDRS is required")
	}
	return p, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	apiBase := strings.TrimSpace(os.Getenv("SHOTS_API_URL"))
	runnerID := strings.TrimSpace(os.Getenv("SHOTS_RUNNER_ID"))
	token := strings.TrimSpace(os.Getenv("SHOTS_RUNNER_TOKEN"))
	taskQueue := strings.TrimSpace(os.Getenv("SHOTS_RUNNER_TASK_QUEUE"))
	temporalAddr := strings.TrimSpace(os.Getenv("TEMPORAL_ADDRESS"))
	temporalNS := strings.TrimSpace(os.Getenv("TEMPORAL_NAMESPACE"))
	temporalKey := strings.TrimSpace(os.Getenv("TEMPORAL_API_KEY"))
	chromeBin := strings.TrimSpace(os.Getenv("SHOTS_RUNNER_CHROME_BIN"))

	if apiBase == "" || runnerID == "" || token == "" || taskQueue == "" || temporalAddr == "" {
		slog.Error("shots-runner requires SHOTS_API_URL, SHOTS_RUNNER_ID, SHOTS_RUNNER_TOKEN, SHOTS_RUNNER_TASK_QUEUE, and TEMPORAL_ADDRESS")
		os.Exit(1)
	}
	policy, err := parsePolicyFromEnv()
	if err != nil {
		slog.Error("invalid shots-runner network policy", "error", err)
		os.Exit(1)
	}

	httpClient := &http.Client{Timeout: 15 * time.Second}
	if err := sendHeartbeat(ctx, httpClient, apiBase, runnerID, token); err != nil {
		slog.Error("initial shots-runner heartbeat failed", "error", err)
		os.Exit(1)
	}

	tc, err := temporalpublishing.Dial(ctx, temporalpublishing.ConnectionConfig{
		Address:   temporalAddr,
		Namespace: temporalNS,
		APIKey:    temporalKey,
		TLS:       os.Getenv("TEMPORAL_TLS") == "true",
	})
	if err != nil {
		slog.Error("shots-runner could not connect to Temporal", "error", err)
		os.Exit(1)
	}
	defer tc.Close()

	var revoked atomic.Bool
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := sendHeartbeat(ctx, httpClient, apiBase, runnerID, token); err != nil {
					if errors.Is(err, errRunnerUnauthorized) {
						slog.Error("shots-runner token revoked or unauthorized; shutting down", "error", err)
						revoked.Store(true)
						stop()
						return
					}
					slog.Warn("shots-runner heartbeat failed", "error", err)
				}
			}
		}
	}()

	w := worker.New(tc, taskQueue, worker.Options{
		DisableWorkflowWorker:              true,
		MaxConcurrentActivityExecutionSize: 2,
		BackgroundActivityContext:          ctx,
		WorkerStopTimeout:                  30 * time.Second,
		OnFatalError:                       func(err error) { slog.Error("shots-runner worker failed", "error", err); stop() },
	})
	uploadTr := publicnet.Transport()
	if os.Getenv("SHOTS_RUNNER_ALLOW_LOCAL_UPLOAD") == "true" {
		uploadTr = http.DefaultTransport.(*http.Transport).Clone()
	}
	uploadClient := &http.Client{Timeout: 30 * time.Second, Transport: uploadTr}
	w.RegisterActivityWithOptions(func(actCtx context.Context, task privaterunner.Task) (*privaterunner.Result, error) {
		hbDone := make(chan struct{})
		defer close(hbDone)
		go func() {
			ticker := time.NewTicker(10 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-hbDone:
					return
				case <-actCtx.Done():
					return
				case <-ticker.C:
					activity.RecordHeartbeat(actCtx)
				}
			}
		}()
		return executePrivateCapture(actCtx, chromeBin, policy, uploadClient, task)
	}, activity.RegisterOptions{Name: privaterunner.ActivityName})

	slog.Info("shots-runner online", "runnerId", runnerID, "taskQueue", taskQueue, "version", runnerVersion)
	interrupt := make(chan any, 1)
	go func() {
		<-ctx.Done()
		interrupt <- struct{}{}
	}()
	if err := w.Run(interrupt); err != nil {
		slog.Error("shots-runner exited with error", "error", err)
		os.Exit(1)
	}
	if revoked.Load() {
		os.Exit(1)
	}
}
