package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	goimage "image"
	_ "image/png"
	"math"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// Code is a safe failure reason: no URL, page text, or provider message.
type Code string

const (
	NeedsAuth            Code = "needs_auth"
	SignInIncomplete     Code = "sign_in_incomplete"
	SessionRestoreFailed Code = "session_restore_failed"
	WrongAccount         Code = "wrong_account"
	WaitingForDeployment Code = "waiting_for_deployment"
	DeploymentUnverified Code = "deployment_unverified"
	MarkerMissing        Code = "marker_missing"
	ForbiddenView        Code = "forbidden_view"
	MaskMissing          Code = "mask_missing"
	OriginRefused        Code = "origin_refused"
	RecipeInvalid        Code = "recipe_invalid"
	ImageInvalid         Code = "image_invalid"
	StorageLimit         Code = "storage_limit"
	CaptureUnverified    Code = "capture_unverified"
	PageFailed           Code = "page_failed"
	ProviderUnavailable  Code = "provider_unavailable"
)

// Failure carries only a safe code, so logs and API responses cannot leak.
type Failure struct{ Code Code }

func (f *Failure) Error() string { return string(f.Code) }

// Retryable reports whether trying again later could succeed on its own.
func (f *Failure) Retryable() bool {
	return f.Code == WaitingForDeployment || f.Code == DeploymentUnverified || f.Code == ProviderUnavailable || f.Code == PageFailed || f.Code == NavigationUnavailable
}

const (
	defaultStepTimeout = 10 * time.Second
	maxImageBytes      = 20 << 20
	maxReportBytes     = 64 << 10
	// RunDeadline bounds one attempt, whatever the recipe or page does.
	RunDeadline = 90 * time.Second
)

// Target says which browser state may run where.
type Target struct {
	// Origin is the app's scheme and host, such as https://staging.example.com.
	Origin string
	// PreviewOrigin optionally overrides Origin for one ephemeral PR preview run
	// when its host matches an approved preview pattern in Hosts.
	PreviewOrigin string
	// Hosts are the approved hosts: the app and its API and CDN.
	Hosts []string
	// AccessHeaders are optional origin-scoped headers (Vercel Protection Bypass,
	// Cloudflare Access service tokens, WAF tokens) injected strictly on requests
	// matching each header's TargetHosts and stripped on all other hosts.
	AccessHeaders []AccessHeader
	// Identity proves the signed-in account: the element's text must contain
	// ExpectedAccount. An app-owned signal, not a generic "dashboard" label.
	// Without a selector the account must appear in the page's header,
	// navigation or account controls; another account is then indistinguishable
	// from none, so it reads as a sign-in to finish rather than WrongAccount.
	IdentitySelector string
	ExpectedAccount  string
	// ProtectedPath is a page only a signed-in user reaches.
	ProtectedPath string
}

// EffectiveOrigin returns PreviewOrigin when configured, else Origin.
func (t Target) EffectiveOrigin() string {
	if trimmed := strings.TrimSpace(t.PreviewOrigin); trimmed != "" {
		return trimmed
	}
	return t.Origin
}

// Validate refuses a target that would let a browser leave its approved hosts.
func (t Target) Validate() error {
	return t.validateWithMode(false)
}

// ValidateWithPrivateMode validates a capture target, permitting private/RFC-1918
// origins strictly when allowPrivate is true (for outbound-only VPC runners) while
// unconditionally blocking cloud instance metadata IP addresses.
func (t Target) ValidateWithPrivateMode(allowPrivate bool) error {
	return t.validateWithMode(allowPrivate)
}

func (t Target) validateWithMode(allowPrivate bool) error {
	origin, err := url.Parse(t.Origin)
	validScheme := origin != nil && (origin.Scheme == "https" || (allowPrivate && origin.Scheme == "http"))
	if err != nil || !validScheme || origin.Host == "" || origin.Path != "" || origin.RawQuery != "" || origin.User != nil {
		return errors.New("Use the app's https origin, such as https://app.example.com.")
	}
	if !allowPrivate && !capture.PublicPageURL(t.Origin) {
		return errors.New("Use the app's https origin, such as https://app.example.com.")
	}
	if addr, aErr := netip.ParseAddr(origin.Hostname()); aErr == nil && isCloudMetadataIP(addr) {
		return errors.New("Cloud metadata IP addresses are never allowed.")
	}
	if len(t.Hosts) == 0 || len(t.Hosts) > MaxHosts {
		return errors.New("Approve 1–10 hosts.")
	}
	for _, host := range t.Hosts {
		if allowPrivate {
			if strings.TrimSpace(host) == "" || strings.TrimSpace(host) == "*" {
				return errors.New("Approved hosts must be explicit hostnames or *.domain patterns.")
			}
			continue
		}
		if !ValidHost(host) {
			return errors.New("Approved hosts must be public host names, such as app.example.com or *.example.com.")
		}
	}
	if !HostApproved(origin.Hostname(), t.Hosts) {
		return errors.New("The app's own host must be approved.")
	}
	if preview := strings.TrimSpace(t.PreviewOrigin); preview != "" {
		pu, err := url.Parse(preview)
		pScheme := pu != nil && (pu.Scheme == "https" || (allowPrivate && pu.Scheme == "http"))
		if err != nil || !pScheme || pu.Host == "" || pu.Path != "" || pu.RawQuery != "" || pu.User != nil || (!allowPrivate && !capture.PublicPageURL(preview)) || !HostApproved(pu.Hostname(), t.Hosts) {
			return errors.New("Preview origin must be an https origin matching an approved host pattern.")
		}
	}
	for _, h := range t.AccessHeaders {
		if !ValidAccessHeader(h) {
			return errors.New("Access headers require a valid header name, value, and approved target hosts.")
		}
	}
	if !ValidPath(t.ProtectedPath) {
		return errors.New("Set a page only a signed-in user can reach.")
	}
	if (t.IdentitySelector != "" && !ValidSelector(t.IdentitySelector)) || strings.TrimSpace(t.ExpectedAccount) == "" || len(t.ExpectedAccount) > 200 {
		return errors.New("Say what the signed-in account shows, such as its email, and optionally the element that shows it.")
	}
	// Text alone must be the account's email: a name or workspace may appear on
	// any page, as a logo or in a list.
	if t.IdentitySelector == "" && strings.Index(strings.TrimSpace(t.ExpectedAccount), "@") < 1 {
		return errors.New("Without an account element, the expected account must be its email address.")
	}
	return nil
}

var (
	cloudMetadataV4Prefix = netip.MustParsePrefix("169.254.0.0/16")
	cloudMetadataV6Prefix = netip.MustParsePrefix("fd00:ec2::/32")
	signOutReplacer       = strings.NewReplacer("-", "", "_", "", ".", "")
)

func isCloudMetadataIP(addr netip.Addr) bool {
	u := addr.Unmap()
	return cloudMetadataV4Prefix.Contains(u) || cloudMetadataV6Prefix.Contains(u)
}

// HostApproved matches a host against exact names and *.example.com patterns.
func HostApproved(host string, approved []string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, rawPattern := range approved {
		pattern := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rawPattern), "."))
		if pattern == "" || pattern == "*" {
			continue
		}
		if suffix, ok := strings.CutPrefix(pattern, "*."); ok {
			if suffix != "" && strings.HasSuffix(host, "."+suffix) && len(host) > len(suffix)+1 {
				return true
			}
		} else if host == pattern {
			return true
		}
	}
	return false
}

// signsOut reports a path that ends the session, such as /logout or
// /auth/sign-out: a GET there would destroy the saved state.
func signsOut(path string) bool {
	for _, segment := range strings.Split(strings.ToLower(path), "/") {
		switch signOutReplacer.Replace(segment) {
		case "logout", "logoff", "signout", "signoff":
			return true
		}
	}
	return false
}

// requestAllowed is the browser's own network policy. Guardrails are the
// outer boundary; this one adds methods, refuses literal private addresses,
// and refuses any request that would sign the session out.
func requestAllowed(method, raw string, hosts, postPaths []string) bool {
	return requestAllowedWithMode(method, raw, hosts, postPaths, false)
}

func requestAllowedWithMode(method, raw string, hosts, postPaths []string, allowPrivate bool) bool {
	target, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch target.Scheme {
	case "data", "blob":
		return true
	case "https":
	case "http":
		if !allowPrivate {
			return false
		}
	default:
		return false
	}
	if target.User != nil {
		return false
	}
	if address, err := netip.ParseAddr(target.Hostname()); err == nil {
		if isCloudMetadataIP(address) || (!allowPrivate && !publicnet.IsPublic(address)) {
			return false
		}
	}
	if !HostApproved(target.Hostname(), hosts) || signsOut(target.Path) {
		return false
	}
	switch method {
	case "GET", "HEAD", "OPTIONS":
		return true
	case "POST":
		for _, path := range postPaths {
			if target.Path == path {
				return true
			}
		}
	}
	return false
}

// lockdown removes the APIs that the request policy below cannot see, before
// any page script runs, in every frame. Chrome's Network.setBlockedURLs was
// tested and does not stop a WebSocket. A worker has its own globals, so workers
// go too. This is a client-side control, not an egress boundary: guardrails and
// network controls outside the browser remain the boundary.
const lockdown = `(function(){
  var refuse = function(){ throw new DOMException('Blocked by capture policy', 'SecurityError') };
  ['WebSocket','WebTransport','RTCPeerConnection','webkitRTCPeerConnection','Worker','SharedWorker'].forEach(function(name){
    try { Object.defineProperty(window, name, {value: refuse, writable: false, configurable: false}) } catch (e) {}
  });
  try { Object.defineProperty(window, 'open', {value: function(){ return null }, writable: false, configurable: false}) } catch (e) {}
  try { if (navigator.serviceWorker) Object.defineProperty(navigator.serviceWorker, 'register', {value: function(){ return Promise.reject(new DOMException('Blocked by capture policy', 'SecurityError')) }, writable: false, configurable: false}) } catch (e) {}
})()`

// addressAllowed judges the address a response actually came from. Browser Run
// reports [::1] for every response, because its browser reaches the network
// through a local proxy, so loopback is no evidence of anything, and on that
// provider this check cannot see a rebinding at all: its guardrails and network
// isolation are the control there. It catches a browser that connects directly.
// A variable so a test can apply the strict rule to its loopback server.
var addressAllowed = func(address netip.Addr) bool { return address.IsLoopback() || publicnet.IsPublic(address) }

// scopeOptions configures optional per-run browser guardrails and headers.
type scopeOptions struct {
	AccessHeaders       []AccessHeader
	SuppressOverlays    bool
	AllowPrivateNetwork bool
}

// overlayBlockedHosts lists common CMP/cookie/chat/dev-toolbar hosts suppressed
// when Recipe.SuppressOverlays is enabled so captures are marketing-clean.
var overlayBlockedHosts = []string{
	"cdn.cookielaw.org",
	"geolocation.onetrust.com",
	"consent.cookiebot.com",
	"consentcdn.cookiebot.com",
	"widget.intercom.io",
	"api-iam.intercom.io",
	"client.crisp.chat",
	"js.driftt.com",
	"js.hs-scripts.com",
	"js.usemessages.com",
	"static.zdassets.com",
	"ekr.zdassets.com",
	"vercel.live",
}

func overlayBlockedRequest(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if strings.Contains(u.Path, "/_next-live/") {
		return true
	}
	for _, blocked := range overlayBlockedHosts {
		if host == blocked || strings.HasSuffix(host, "."+blocked) {
			return true
		}
	}
	return false
}

// applyOriginScopedHeaders returns a FetchContinueRequest header list that
// injects each AccessHeader ONLY when the request host matches its TargetHosts,
// and strips any configured access header on non-matching hosts (such as
// cross-origin redirects) so secret tokens never leak off-origin.
func applyOriginScopedHeaders(reqHeaders proto.NetworkHeaders, reqHost string, accessHeaders []AccessHeader) []*proto.FetchHeaderEntry {
	if len(accessHeaders) == 0 {
		return nil
	}
	managed := make(map[string]AccessHeader, len(accessHeaders))
	for _, h := range accessHeaders {
		managed[strings.ToLower(strings.TrimSpace(h.Name))] = h
	}
	out := make([]*proto.FetchHeaderEntry, 0, len(reqHeaders)+len(accessHeaders))
	for k, v := range reqHeaders {
		if _, isManaged := managed[strings.ToLower(k)]; isManaged {
			continue
		}
		out = append(out, &proto.FetchHeaderEntry{Name: k, Value: v.Str()})
	}
	for _, h := range accessHeaders {
		if HostApproved(reqHost, h.TargetHosts) {
			out = append(out, &proto.FetchHeaderEntry{Name: strings.TrimSpace(h.Name), Value: h.Value})
		}
	}
	return out
}

// Scope is an isolated browser context under the run's network policy.
type scope struct {
	page    *rod.Page
	context *rod.Browser
	refused atomic.Int32
	// httpErrors counts HTTP 4xx/5xx responses observed on document/fetch/xhr requests.
	httpErrors atomic.Int32
	// refusedDocument means a page itself was refused, not just something on it.
	refusedDocument atomic.Bool
	// privateResponse catches DNS rebinding: an approved name that answered from
	// a private address. Names pass the request policy, so this is seen on the
	// response, and a result is then refused rather than prevented in advance.
	privateResponse atomic.Bool
	// seedPathEnabled fulfills /__shots_seed_storage locally during IndexedDB hydration.
	seedPathEnabled atomic.Bool
	close           func()
}

const pollInterval = 350 * time.Millisecond

const syntheticSeedPath = "/__shots_seed_storage"

func mergeScopeOptions(opts []scopeOptions) scopeOptions {
	var merged scopeOptions
	for _, o := range opts {
		if len(o.AccessHeaders) > 0 {
			merged.AccessHeaders = append(merged.AccessHeaders, o.AccessHeaders...)
		}
		if o.SuppressOverlays {
			merged.SuppressOverlays = true
		}
		if o.AllowPrivateNetwork {
			merged.AllowPrivateNetwork = true
		}
	}
	return merged
}

// open builds a fresh isolated context: no service workers, WebSockets, or
// workers, no downloads, and every HTTP request held against the host and
// method policy.
func open(ctx context.Context, browser *rod.Browser, hosts, postPaths []string, opts ...scopeOptions) (*scope, error) {
	isolated, err := browser.Context(ctx).Incognito()
	if err != nil {
		return nil, &Failure{Code: ProviderUnavailable}
	}
	dispose := func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = proto.TargetDisposeBrowserContext{BrowserContextID: isolated.BrowserContextID}.Call(browser.Context(closeCtx))
	}
	s, err := openPage(ctx, isolated, hosts, postPaths, opts...)
	if err != nil {
		dispose()
		return nil, err
	}
	closePage := s.close
	s.close = func() {
		closePage()
		dispose()
	}
	return s, nil
}

// openPage applies the capture policy to a new tab in an existing context.
func openPage(ctx context.Context, browser *rod.Browser, hosts, postPaths []string, opts ...scopeOptions) (*scope, error) {
	page, err := browser.Context(ctx).Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		return nil, &Failure{Code: ProviderUnavailable}
	}
	closeTab := func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = page.Context(closeCtx).Close()
	}
	s, stop, err := guard(ctx, browser, page, hosts, postPaths, opts...)
	if err != nil {
		closeTab()
		return nil, err
	}
	s.close = func() {
		stop()
		closeTab()
	}
	return s, nil
}

// guard applies the capture policy to a tab, new or already open. stop ends
// the policy's request handling and leaves the tab open.
func guard(ctx context.Context, browser *rod.Browser, page *rod.Page, hosts, postPaths []string, opts ...scopeOptions) (*scope, func(), error) {
	cfg := mergeScopeOptions(opts)
	s := &scope{page: page, context: browser}
	for _, setup := range []func() error{
		func() error { return proto.NetworkEnable{}.Call(page) },
		func() error { return proto.NetworkSetBypassServiceWorker{Bypass: true}.Call(page) },
		func() error { _, err := page.EvalOnNewDocument(lockdown); return err },
		func() error {
			return proto.BrowserSetDownloadBehavior{Behavior: proto.BrowserSetDownloadBehaviorBehaviorDeny, BrowserContextID: browser.BrowserContextID}.Call(browser)
		},
	} {
		if err := setup(); err != nil {
			return nil, nil, &Failure{Code: ProviderUnavailable}
		}
	}
	router := page.HijackRequests()
	enforce := func(hijack *rod.Hijack) {
		rawURL := hijack.Request.URL().String()
		parsedURL := hijack.Request.URL()
		if s.seedPathEnabled.Load() && parsedURL.Path == syntheticSeedPath && HostApproved(parsedURL.Hostname(), hosts) {
			hijack.Response.SetBody("<!doctype html><html><head></head><body></body></html>")
			hijack.Response.Payload().ResponseCode = 200
			hijack.Response.Payload().ResponsePhrase = "OK"
			hijack.Response.SetHeader("Content-Type", "text/html; charset=utf-8")
			return
		}
		if cfg.SuppressOverlays && overlayBlockedRequest(rawURL) {
			s.refused.Add(1)
			hijack.Response.Fail(proto.NetworkErrorReasonBlockedByClient)
			return
		}
		if requestAllowedWithMode(hijack.Request.Method(), rawURL, hosts, postPaths, cfg.AllowPrivateNetwork) {
			req := &proto.FetchContinueRequest{}
			if hdrs := applyOriginScopedHeaders(hijack.Request.Headers(), parsedURL.Hostname(), cfg.AccessHeaders); len(hdrs) > 0 {
				req.Headers = hdrs
			}
			hijack.ContinueRequest(req)
			return
		}
		s.refused.Add(1)
		if hijack.Request.Type() == proto.NetworkResourceTypeDocument {
			s.refusedDocument.Store(true)
		}
		hijack.Response.Fail(proto.NetworkErrorReasonBlockedByClient)
	}
	// Intercept only network HTTP(S) traffic so inline data:/blob:/about: loads skip CDP Fetch round-trips.
	for _, pattern := range []string{"http://*", "https://*"} {
		if err := router.Add(pattern, "", enforce); err != nil {
			return nil, nil, &Failure{Code: ProviderUnavailable}
		}
	}
	go router.Run()
	eventCtx, cancelEvents := context.WithCancel(ctx)
	// A dialog would stall the page until its deadline; nothing here answers yes.
	go page.Context(eventCtx).EachEvent(func(e *proto.NetworkResponseReceived) {
		if address, err := netip.ParseAddr(strings.Trim(e.Response.RemoteIPAddress, "[]")); err == nil {
			if isCloudMetadataIP(address) || (!cfg.AllowPrivateNetwork && !addressAllowed(address)) {
				s.privateResponse.Store(true)
			}
		}
		if e.Response.Status >= 400 && (e.Type == proto.NetworkResourceTypeDocument || e.Type == proto.NetworkResourceTypeXHR || e.Type == proto.NetworkResourceTypeFetch) {
			s.httpErrors.Add(1)
		}
	}, func(*proto.PageJavascriptDialogOpening) {
		_ = proto.PageHandleJavaScriptDialog{Accept: false}.Call(page)
	})()
	return s, func() {
		cancelEvents()
		_ = router.Stop()
	}, nil
}

func (s *scope) restore(ctx context.Context, target Target, state *State) error {
	if state == nil {
		return nil
	}
	if len(state.Cookies) > 0 {
		if err := s.context.SetCookies(state.Cookies); err != nil {
			return &Failure{Code: ProviderUnavailable}
		}
	}
	if len(state.LocalStorage) > 0 || len(state.SessionStorage) > 0 {
		encoded, err := json.Marshal(struct {
			Local   map[string]map[string]string `json:"local,omitempty"`
			Session map[string]map[string]string `json:"session,omitempty"`
		}{Local: state.LocalStorage, Session: state.SessionStorage})
		if err != nil {
			return err
		}
		// Runs before the app's scripts, once per tab, so the app's own rotated
		// tokens are not overwritten on the next navigation.
		if _, err := s.page.EvalOnNewDocument(`(function(s){try{if(sessionStorage.getItem('__shots_restored'))return;var l=s.local&&s.local[location.origin];if(l){for(var k in l)localStorage.setItem(k,l[k])}var ss=s.session&&s.session[location.origin];if(ss){for(var j in ss)sessionStorage.setItem(j,ss[j])}if(l||ss)sessionStorage.setItem('__shots_restored','1')}catch(e){}})(` + string(encoded) + `)`); err != nil {
			return &Failure{Code: ProviderUnavailable}
		}
	}
	if len(state.IndexedDB) > 0 {
		if err := s.restoreIndexedDB(ctx, target, state.IndexedDB); err != nil {
			return err
		}
	}
	return nil
}

func (s *scope) restoreIndexedDB(ctx context.Context, target Target, byOrigin map[string][]IndexedDBDatabase) error {
	s.seedPathEnabled.Store(true)
	defer s.seedPathEnabled.Store(false)
	seedCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for origin, dbs := range byOrigin {
		if len(dbs) == 0 {
			continue
		}
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !HostApproved(u.Hostname(), target.Hosts) {
			continue
		}
		canonicalOrigin := u.Scheme + "://" + u.Host
		page := s.page.Context(seedCtx)
		if err := page.Navigate(canonicalOrigin + syntheticSeedPath); err != nil {
			return &Failure{Code: PageFailed}
		}
		if err := page.WaitLoad(); err != nil {
			return &Failure{Code: PageFailed}
		}
		encoded, err := json.Marshal(dbs)
		if err != nil {
			return &Failure{Code: SessionRestoreFailed}
		}
		res, evalErr := page.Eval(`(expectedOrigin, raw) => new Promise((done) => {
			if (location.origin !== expectedOrigin) { done(false); return; }
			const dbs = JSON.parse(raw);
			(async () => {
				for (const spec of dbs) {
					if (!spec || !spec.name) continue;
					const ok = await new Promise((resolve) => {
						const req = indexedDB.open(spec.name, spec.version || 1);
						req.onupgradeneeded = () => {
							const db = req.result;
							for (const st of (spec.stores || [])) {
								if (!db.objectStoreNames.contains(st.name)) {
									if (st.keyPath) db.createObjectStore(st.name, { keyPath: st.keyPath });
									else db.createObjectStore(st.name);
								}
							}
						};
						req.onsuccess = () => {
							const db = req.result;
							const storeNames = (spec.stores || []).map(st => st.name).filter(n => db.objectStoreNames.contains(n));
							if (storeNames.length === 0) { db.close(); resolve(true); return; }
							const tx = db.transaction(storeNames, 'readwrite');
							for (const st of (spec.stores || [])) {
								if (!db.objectStoreNames.contains(st.name)) continue;
								const os = tx.objectStore(st.name);
								for (const rec of (st.records || [])) {
									try {
										if (st.keyPath || rec.key === undefined || rec.key === null) os.put(rec.value);
										else os.put(rec.value, rec.key);
									} catch (e) {}
								}
							}
							tx.oncomplete = () => { db.close(); resolve(true); };
							tx.onerror = () => { db.close(); resolve(false); };
							tx.onabort = () => { db.close(); resolve(false); };
						};
						req.onerror = () => resolve(false);
						req.onblocked = () => resolve(false);
					});
					if (!ok) { done(false); return; }
				}
				done(true);
			})().catch(() => done(false));
		})`, canonicalOrigin, string(encoded))
		if evalErr != nil || !res.Value.Bool() {
			return &Failure{Code: SessionRestoreFailed}
		}
	}
	return nil
}

func (s *scope) location() (*url.URL, error) {
	info, err := s.page.Info()
	if err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	return url.Parse(info.URL)
}

func (s *scope) evalBool(ctx context.Context, script string, args ...any) (bool, error) {
	result, err := s.page.Context(ctx).Eval(script, args...)
	if err != nil {
		return false, err
	}
	return result.Value.Bool(), nil
}

// signedOut sees a sign-in page however the app got there.
func (s *scope) signedOut(ctx context.Context, requested string) bool {
	if capture.IsSignInPath(requested) {
		return false
	}
	if here, err := s.location(); err == nil && capture.IsSignInPath(here.Path) {
		return true
	}
	password, err := s.evalBool(ctx, `() => !!document.querySelector('input[type=password]')`)
	return err == nil && password
}

// waitFor polls for an element, so a page with persistent connections needs no
// network-idle test. A missing element on a sign-in page means the session is
// gone, not that the recipe is broken.
func (s *scope) waitFor(ctx context.Context, selector string, timeout time.Duration, requested string, missing Code) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		found, err := s.evalBool(waitCtx, `(selector) => !!document.querySelector(selector)`, selector)
		if err == nil && found {
			return nil
		}
		if s.signedOut(waitCtx, requested) {
			return &Failure{Code: NeedsAuth}
		}
		select {
		case <-waitCtx.Done():
			if s.signedOut(ctx, requested) {
				return &Failure{Code: NeedsAuth}
			}
			return &Failure{Code: missing}
		case <-time.After(pollInterval):
		}
	}
}

func stepTimeout(step Step) time.Duration {
	if step.TimeoutMs > 0 {
		return time.Duration(step.TimeoutMs) * time.Millisecond
	}
	return defaultStepTimeout
}

func (s *scope) navigate(ctx context.Context, target Target, path string, timeout time.Duration) error {
	navigateCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	page := s.page.Context(navigateCtx)
	// A redirect to a refused host fails the navigation itself. Refused analytics
	// on a page that merely timed out is a retryable failure, not a refusal.
	failed := func() error {
		if s.refusedDocument.Load() {
			return &Failure{Code: OriginRefused}
		}
		return &Failure{Code: PageFailed}
	}
	if err := page.Navigate(target.EffectiveOrigin() + path); err != nil {
		return failed()
	}
	if err := page.WaitLoad(); err != nil {
		return failed()
	}
	here, err := s.location()
	if err != nil {
		return &Failure{Code: PageFailed}
	}
	// A failed navigation to a blocked host lands on Chrome's error page.
	if here.Scheme == "chrome-error" || (here.Scheme == "https" && !HostApproved(here.Hostname(), target.Hosts)) {
		return failed()
	}
	if s.signedOut(ctx, path) {
		return &Failure{Code: NeedsAuth}
	}
	return nil
}

// accountTextScript finds the expected account, in any letter case, as visible
// text whose own element sits in the page's header or navigation. Text in main
// content, articles, sidebars, tables, grids, option lists, dialogs or hidden
// elements never counts, wherever its container is: another account may list
// this one among members or keep it in an account switcher.
const accountTextScript = `(expected) => {
	const wanted = expected.toLowerCase();
	const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
	for (let node = walker.nextNode(); node; node = walker.nextNode()) {
		const e = node.parentElement;
		if (e && node.nodeValue.toLowerCase().includes(wanted) && e.closest('header,nav,[role=banner],[role=navigation]') &&
			!e.closest('main,article,aside,[role=main],[role=complementary],table,[role=table],[role=grid],[role=treegrid],[role=listbox],[role=dialog],[role=tabpanel]') &&
			e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true})) return true;
	}
	return false;
}`

// accountShown reports whether the expected account is on the page, without
// waiting: through the configured element, or the account text.
func (s *scope) accountShown(ctx context.Context, target Target) (bool, error) {
	if target.IdentitySelector == "" {
		return s.evalBool(ctx, accountTextScript, target.ExpectedAccount)
	}
	return s.evalBool(ctx, `(selector) => !!document.querySelector(selector)`, target.IdentitySelector)
}

func (s *scope) checkIdentity(ctx context.Context, target Target, requested string) error {
	if target.IdentitySelector == "" {
		return s.waitAccountText(ctx, target.ExpectedAccount, requested)
	}
	// No account shown at all is a sign-in, MFA, or CAPTCHA screen under another
	// name: only a person can get past it. Another account's name is WrongAccount.
	if err := s.waitFor(ctx, target.IdentitySelector, defaultStepTimeout, requested, NeedsAuth); err != nil {
		return err
	}
	matches, err := s.evalBool(ctx, `(selector, expected) => (document.querySelector(selector).textContent || '').includes(expected)`, target.IdentitySelector, target.ExpectedAccount)
	if err != nil {
		return &Failure{Code: PageFailed}
	}
	if !matches {
		return &Failure{Code: WrongAccount}
	}
	return nil
}

// waitAccountText polls for the account text, as waitFor polls for an element.
func (s *scope) waitAccountText(ctx context.Context, expected, requested string) error {
	waitCtx, cancel := context.WithTimeout(ctx, defaultStepTimeout)
	defer cancel()
	for {
		// A sign-in or code step may show the email in its header; it is not a session.
		if s.signedOut(waitCtx, requested) {
			return &Failure{Code: NeedsAuth}
		}
		if found, err := s.evalBool(waitCtx, accountTextScript, expected); err == nil && found {
			if code, err := s.evalBool(waitCtx, `() => !!document.querySelector('input[autocomplete=one-time-code]')`); err == nil && !code {
				return nil
			}
		}
		select {
		case <-waitCtx.Done():
			return &Failure{Code: NeedsAuth}
		case <-time.After(pollInterval):
		}
	}
}

// proveRevision asks the signed-in app which commit it runs.
func (s *scope) proveRevision(ctx context.Context, check *VersionCheck, sha string) (string, error) {
	var report string
	if check.Path != "" {
		result, err := s.page.Context(ctx).Eval(`(path, limit) => fetch(path, {credentials: 'include', cache: 'no-store'}).then((r) => r.ok ? r.text() : '').then((t) => t.slice(0, limit)).catch(() => '')`, check.Path, maxReportBytes)
		if err != nil {
			return "", &Failure{Code: PageFailed}
		}
		report = result.Value.Str()
	} else {
		result, err := s.page.Context(ctx).Eval(`(selector) => { const e = document.querySelector(selector); return e ? (e.getAttribute('content') || e.textContent || '') : '' }`, check.Selector)
		if err != nil {
			return "", &Failure{Code: PageFailed}
		}
		report = result.Value.Str()
	}
	switch capture.CompareRevision(report, sha) {
	case capture.RevisionMatches:
		return sha, nil
	case capture.RevisionOther:
		return "", &Failure{Code: WaitingForDeployment}
	}
	return "", &Failure{Code: DeploymentUnverified}
}

// settle waits for fonts (with a second check after dynamic font swap),
// visible/non-lazy images (bounded to 2.5s), and busy/progressbar indicators.
func (s *scope) settle(ctx context.Context) {
	settleCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	_, _ = s.page.Context(settleCtx).Eval(`async () => {
		const waitFonts = async () => {
			if (!document.fonts) return;
			await document.fonts.ready;
			await new Promise((r) => setTimeout(r, 120));
			await document.fonts.ready;
		};
		const pendingImgs = Array.from(document.images).filter((i) => {
			if (i.complete) return false;
			if (i.loading === 'lazy') {
				const r = i.getBoundingClientRect();
				if (r.top > window.innerHeight * 1.5 || r.bottom < -window.innerHeight * 0.5) return false;
			}
			return true;
		});
		const waitImages = Promise.race([
			Promise.all(pendingImgs.map((i) => new Promise((done) => {
				i.addEventListener('load', done, { once: true });
				i.addEventListener('error', done, { once: true });
			}))),
			new Promise((r) => setTimeout(r, 2500))
		]);
		await Promise.all([waitFonts(), waitImages]);
		const deadline = Date.now() + 2500;
		while (Date.now() < deadline) {
			const busy = Array.from(document.querySelectorAll('[aria-busy="true"],[role="progressbar"]'))
				.some((e) => e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true}));
			if (!busy) break;
			await new Promise((r) => setTimeout(r, 120));
		}
		return true;
	}`)
}

// injectStabilization injects deterministic CSS to freeze animations/carets/videos
// and/or hide marketing-unfriendly overlays (cookie banners, chat widgets, dev toolbars).
func (s *scope) injectStabilization(ctx context.Context, freezeAnimations, suppressOverlays bool) {
	if !freezeAnimations && !suppressOverlays {
		return
	}
	var css strings.Builder
	if freezeAnimations {
		css.WriteString(`*, *::before, *::after {
			animation-duration: 0s !important;
			animation-delay: 0s !important;
			transition-duration: 0s !important;
			transition-delay: 0s !important;
			caret-color: transparent !important;
			scroll-behavior: auto !important;
		}`)
	}
	if suppressOverlays {
		css.WriteString(`
		#onetrust-consent-sdk, #CybotCookiebotDialog, #CybotCookiebotDialogBodyUnderlay,
		.intercom-lightweight-app, #intercom-container, .crisp-client, #drift-frame-controller,
		#hubspot-messages-iframe-container, #launcher, iframe[title*="chat" i],
		vercel-live-feedback, nextjs-portal, [data-vercel-toolbar], [id*="cookie-banner" i],
		[class*="cookie-consent" i], [aria-label*="cookie consent" i] {
			display: none !important;
			visibility: hidden !important;
			opacity: 0 !important;
		}`)
	}
	_, _ = s.page.Context(ctx).Eval(`(cssText, pauseMedia) => {
		let style = document.querySelector('style[data-shots-stabilize]');
		if (!style) {
			style = document.createElement('style');
			style.setAttribute('data-shots-stabilize', '1');
			document.head.appendChild(style);
		}
		style.textContent = cssText;
		if (pauseMedia) {
			document.querySelectorAll('video').forEach((v) => { try { v.pause(); } catch (e) {} });
		}
	}`, css.String(), freezeAnimations)
}

// applyHygieneRules applies deterministic cosmetic marketing polish immediately
// before screenshot capture (text replacement or hiding on matched non-input elements).
func (s *scope) applyHygieneRules(ctx context.Context, rules []HygieneRule) {
	if len(rules) == 0 {
		return
	}
	for _, rule := range rules {
		if !ValidSelector(rule.Selector) {
			continue
		}
		_, _ = s.page.Context(ctx).Eval(`(selector, hide, replaceText) => {
			for (const e of document.querySelectorAll(selector)) {
				if (e.matches('input,textarea,select')) continue;
				if (hide) {
					e.style.setProperty('display', 'none', 'important');
				} else if (replaceText) {
					e.textContent = replaceText;
				}
			}
		}`, rule.Selector, rule.Hide, rule.ReplaceText)
	}
}

type pageDiagnostics struct {
	BrokenImages      int    `json:"brokenImages"`
	FailIfContainsHit string `json:"failIfContainsHit"`
	VisibleTextSample string `json:"visibleTextSample"`
}

// collectDiagnostics checks for broken visible images, FailIfContains phrases,
// and samples unmasked visible text (excluding recipe Masks, OptionalMasks, and
// IdentitySelector so properly masked secrets never false-positive fail PII checks).
func (s *scope) collectDiagnostics(ctx context.Context, failIfContains, excludeSelectors []string) pageDiagnostics {
	var out pageDiagnostics
	res, err := s.page.Context(ctx).Eval(`(forbiddenPhrases, maskedSelectors) => {
		let broken = 0;
		for (const img of Array.from(document.images)) {
			if (img.checkVisibility({checkOpacity:true,checkVisibilityCSS:true}) && (!img.complete || img.naturalWidth === 0)) {
				broken++;
			}
		}
		const masked = (maskedSelectors || []).filter(Boolean).join(',');
		let text = '';
		if (document.body) {
			if (!masked) {
				text = (document.body.innerText || '').replace(/\s+/g, ' ').trim();
			} else {
				const parts = [];
				let total = 0;
				const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
				let node;
				while ((node = walker.nextNode()) && total < 16000) {
					const el = node.parentElement;
					if (!el || el.matches('script,style,noscript')) continue;
					if (!el.checkVisibility({checkOpacity:true,checkVisibilityCSS:true})) continue;
					try { if (el.closest(masked)) continue; } catch (e) {}
					const chunk = (node.nodeValue || '').replace(/\s+/g, ' ').trim();
					if (!chunk) continue;
					parts.push(chunk);
					total += chunk.length + 1;
				}
				text = parts.join(' ');
			}
		}
		const lower = text.toLowerCase();
		let hit = '';
		for (const phrase of (forbiddenPhrases || [])) {
			const needle = String(phrase || '').trim().toLowerCase();
			if (needle && lower.includes(needle)) {
				hit = phrase;
				break;
			}
		}
		return JSON.stringify({
			brokenImages: broken,
			failIfContainsHit: hit,
			visibleTextSample: text.slice(0, 16000)
		});
	}`, failIfContains, excludeSelectors)
	if err != nil {
		return out
	}
	_ = json.Unmarshal([]byte(res.Value.Str()), &out)
	return out
}

func (s *scope) applyMasks(ctx context.Context, masks []string, style string, required bool) error {
	script := `(selector) => {
		const found = Array.from(document.querySelectorAll(selector));
		found.forEach((e) => { e.style.setProperty('background', '#000', 'important'); e.style.setProperty('color', '#000', 'important');
			e.style.setProperty('filter', 'brightness(0)', 'important'); e.style.setProperty('border-color', '#000', 'important') });
		return found.length > 0 }`
	if style == MaskStyleBlur {
		script = `(selector) => {
			const found = Array.from(document.querySelectorAll(selector));
			found.forEach((e) => { e.style.setProperty('filter', 'blur(12px)', 'important');
				e.style.setProperty('user-select', 'none', 'important') });
			return found.length > 0 }`
	}
	for _, selector := range masks {
		painted, err := s.evalBool(ctx, script, selector)
		if err != nil {
			return &Failure{Code: MaskMissing}
		}
		if required && !painted {
			return &Failure{Code: MaskMissing}
		}
	}
	return nil
}

// RunInput is one attempt at one recipe. ExpectedRevision is empty only for a
// capture explicitly labeled as the current state.
type RunInput struct {
	Target             Target
	Recipe             Recipe
	State              *State
	ExpectedRevision   string
	NextNavigation     NextNavigationAction
	ReserveExternalRun func(context.Context) error
	// CachedSteps optionally holds compiled semantic navigation steps from a
	// prior successful run so AI navigation replays at 0 LLM tokens unless healed.
	CachedSteps []CompiledStep
	// AllowPrivateNetwork permits RFC-1918/internal VPC targets ONLY when invoked
	// by shots-runner behind its local dial-time air-gap egress proxy (cloud
	// metadata IPs 169.254.0.0/16 and fd00:ec2::/32 remain unconditionally blocked).
	AllowPrivateNetwork bool
}

// SequenceShot is one intermediate masked frame captured during a multi-shot AI
// navigation flow (e.g. before click -> menu open -> final state).
type SequenceShot struct {
	Image         []byte
	Width, Height int
}

// RunResult is a verified image and, when the app rotated tokens, new state.
type RunResult struct {
	Image             []byte
	Width, Height     int
	ObservedRevision  string
	State             *State
	RefusedRequests   int
	SourcePath        string
	NavigationActions []NavigationAction
	// Focus is where the first marker sat in the captured viewport, as fractions.
	Focus *Focus
	// Sequence holds optional intermediate frames when Recipe.SequenceShots > 1.
	Sequence []SequenceShot
	// ClickPoints capture normalized (0..1) coordinates of executed navigation clicks.
	ClickPoints []ClickPoint
	// CompiledSteps record semantic navigation steps for zero-LLM Action Cache replay.
	CompiledSteps []CompiledStep
	// CacheHit reports whether CachedSteps replayed cleanly without invoking an LLM.
	CacheHit bool
	// Deterministic Stage-1 diagnostics collected right before screenshotting.
	BrokenImages      int
	HTTPErrors        int
	VisibleTextSample string
}

// Focus is a box in fractions of the viewport, from its top left corner.
type Focus struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Run restores state into a fresh context and executes the recipe, refusing
// sign-in pages, the wrong account, an unproven version, missing markers and
// missing masks. No browser is left open between steps of a person's waiting.
func Run(ctx context.Context, browser *rod.Browser, input RunInput) (*RunResult, error) {
	if err := input.Target.validateWithMode(input.AllowPrivateNetwork); err != nil {
		return nil, &Failure{Code: RecipeInvalid}
	}
	if err := input.Recipe.Validate(); err != nil {
		return nil, &Failure{Code: RecipeInvalid}
	}
	if input.ExpectedRevision != "" && input.Recipe.Version == nil {
		return nil, &Failure{Code: DeploymentUnverified}
	}
	ctx, cancel := context.WithTimeout(ctx, RunDeadline)
	defer cancel()
	s, err := open(ctx, browser, input.Target.Hosts, input.Recipe.AllowedPostPaths, scopeOptions{
		AccessHeaders:       input.Target.AccessHeaders,
		SuppressOverlays:    input.Recipe.SuppressOverlays,
		AllowPrivateNetwork: input.AllowPrivateNetwork,
	})
	if err != nil {
		return nil, err
	}
	defer s.close()
	scale := input.Recipe.Viewport.DeviceScale()
	if err := s.page.Context(ctx).SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: input.Recipe.Viewport.Width, Height: input.Recipe.Viewport.Height, DeviceScaleFactor: float64(scale)}); err != nil {
		return nil, &Failure{Code: ProviderUnavailable}
	}
	if input.Recipe.ColorScheme != "" {
		if err := (proto.EmulationSetEmulatedMedia{
			Features: []*proto.EmulationMediaFeature{{Name: "prefers-color-scheme", Value: input.Recipe.ColorScheme}},
		}).Call(s.page.Context(ctx)); err != nil {
			return nil, &Failure{Code: ProviderUnavailable}
		}
	}
	if err := s.restore(ctx, input.Target, input.State); err != nil {
		return nil, err
	}
	requested := ""
	identified := false
	for _, step := range input.Recipe.Steps {
		switch step.Kind {
		case StepNavigate:
			requested = step.Path
			if err := s.navigate(ctx, input.Target, step.Path, stepTimeout(step)); err != nil {
				return nil, err
			}
			if !identified {
				if err := s.checkIdentity(ctx, input.Target, requested); err != nil {
					return nil, err
				}
				identified = true
			}
		case StepWaitFor:
			if err := s.waitFor(ctx, step.Selector, stepTimeout(step), requested, MarkerMissing); err != nil {
				return nil, err
			}
		case StepSelectTab:
			if err := s.selectTab(ctx, step, requested, ""); err != nil {
				return nil, err
			}
		}
	}
	result := &RunResult{}
	if input.Recipe.Navigation != nil {
		// A path-based revision is available before feature navigation; do not pay to explore old UI.
		if input.ExpectedRevision != "" && input.Recipe.Version.Path != "" {
			if _, err := s.proveRevision(ctx, input.Recipe.Version, input.ExpectedRevision); err != nil {
				return nil, err
			}
		}
		var partialActions []NavigationAction
		var partialSeq []SequenceShot
		var partialClicks []ClickPoint
		var partialCompiled []CompiledStep
		if len(input.CachedSteps) > 0 {
			cActions, cSeq, cClicks, cCompiled, hit := s.replayCachedNavigation(ctx, input)
			if hit {
				result.NavigationActions = cActions
				result.Sequence = cSeq
				result.ClickPoints = cClicks
				result.CompiledSteps = cCompiled
				result.CacheHit = true
			} else {
				partialActions = cActions
				partialSeq = cSeq
				partialClicks = cClicks
				partialCompiled = cCompiled
			}
		}
		if !result.CacheHit {
			hActions, hSeq, hClicks, hCompiled, err := s.navigateFeature(ctx, input)
			if err != nil {
				return nil, err
			}
			// Preserve steps already executed by partial cache replay so healed
			// entries always replay cleanly from the starting page.
			result.NavigationActions = append(partialActions, hActions...)
			result.Sequence = append(partialSeq, hSeq...)
			result.ClickPoints = append(partialClicks, hClicks...)
			result.CompiledSteps = append(partialCompiled, hCompiled...)
		}
		if err := s.checkIdentity(ctx, input.Target, requested); err != nil {
			return nil, err
		}
	}
	if input.ExpectedRevision != "" {
		if result.ObservedRevision, err = s.proveRevision(ctx, input.Recipe.Version, input.ExpectedRevision); err != nil {
			return nil, err
		}
	}
	for _, marker := range input.Recipe.Markers {
		if err := s.waitFor(ctx, marker, defaultStepTimeout, requested, MarkerMissing); err != nil {
			return nil, err
		}
	}
	crop := input.Recipe.Crop == CropMarker
	// A crop scrolls to its marker first, so what scrolling reveals is checked and masked too.
	if crop {
		if _, err := s.markerBox(ctx, input.Recipe.Markers[0], true); err != nil {
			return nil, &Failure{Code: PageFailed}
		}
	}
	for _, selector := range input.Recipe.Forbidden {
		present, err := s.evalBool(ctx, `(selector) => !!document.querySelector(selector)`, selector)
		if err != nil || present {
			return nil, &Failure{Code: ForbiddenView}
		}
	}
	s.injectStabilization(ctx, input.Recipe.FreezeAnimations, input.Recipe.SuppressOverlays)
	s.settle(ctx)
	if s.privateResponse.Load() {
		return nil, &Failure{Code: OriginRefused}
	}
	if err := s.applyMasks(ctx, input.Recipe.Masks, input.Recipe.MaskStyle, true); err != nil {
		return nil, err
	}
	if len(input.Recipe.OptionalMasks) > 0 {
		if err := s.applyMasks(ctx, input.Recipe.OptionalMasks, input.Recipe.MaskStyle, false); err != nil {
			return nil, err
		}
	}
	if len(input.Recipe.HygieneRules) > 0 {
		s.applyHygieneRules(ctx, input.Recipe.HygieneRules)
	}
	diagExcludes := make([]string, 0, len(input.Recipe.Masks)+len(input.Recipe.OptionalMasks)+1)
	diagExcludes = append(diagExcludes, input.Recipe.Masks...)
	diagExcludes = append(diagExcludes, input.Recipe.OptionalMasks...)
	if input.Target.IdentitySelector != "" {
		diagExcludes = append(diagExcludes, input.Target.IdentitySelector)
	}
	diag := s.collectDiagnostics(ctx, input.Recipe.FailIfContains, diagExcludes)
	if diag.FailIfContainsHit != "" {
		return nil, &Failure{Code: ForbiddenView}
	}
	result.BrokenImages = diag.BrokenImages
	result.HTTPErrors = int(s.httpErrors.Load())
	result.VisibleTextSample = diag.VisibleTextSample

	here, err := s.location()
	if err != nil || here.Scheme+"://"+here.Host != input.Target.EffectiveOrigin() {
		return nil, &Failure{Code: OriginRefused}
	}
	result.SourcePath = here.EscapedPath()
	box, err := s.markerBox(ctx, input.Recipe.Markers[0], false)
	if err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	if !crop {
		result.Focus = box.focus()
	}
	request := &proto.PageCaptureScreenshot{Format: proto.PageCaptureScreenshotFormatPng}
	width, height := float64(input.Recipe.Viewport.Width), float64(input.Recipe.Viewport.Height)
	if crop {
		clip := box.crop(cropMargin)
		if clip == nil {
			return nil, &Failure{Code: MarkerMissing}
		}
		request.Clip, width, height = clip, clip.Width, clip.Height
	}
	// Belt-and-suspenders: strip any transient navigation overlays before final capture.
	_, _ = s.page.Context(ctx).Eval(`() => document.querySelectorAll('[data-shots-som],[data-shots-seq-mask]').forEach(n => n.remove())`)
	shot, err := s.page.Context(ctx).Screenshot(false, request)
	if err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	config, _, err := goimage.DecodeConfig(bytes.NewReader(shot))
	if err != nil || len(shot) > maxImageBytes*scale || math.Abs(float64(config.Width)-width*float64(scale)) > 2 || math.Abs(float64(config.Height)-height*float64(scale)) > 2 {
		return nil, &Failure{Code: ImageInvalid}
	}
	result.Image, result.Width, result.Height = shot, config.Width, config.Height
	result.RefusedRequests = int(s.refused.Load())
	// A failed export keeps the state already stored; the capture still stands.
	if rotated, err := exportState(ctx, s.context, s.page, input.Target); err == nil {
		rotated.MergePrevious(input.State, input.Target.Hosts)
		if !rotated.Same(input.State) {
			result.State = rotated
		}
	}
	return result, nil
}

// cropMargin keeps a little context around a cropped marker, in CSS pixels.
const cropMargin = 24

// markerBox is where the first visible marker is in the viewport, or not found.
type markerBox struct {
	Found                    bool
	Left, Top, Right, Bottom float64
	ScrollX, ScrollY         float64
	Width, Height            float64
}

// markerBox measures the first visible element matching selector. Only a crop
// scrolls it into view, before masking: an uncropped capture keeps the page as it is.
func (s *scope) markerBox(ctx context.Context, selector string, scroll bool) (markerBox, error) {
	var box markerBox
	result, err := s.page.Context(ctx).Eval(`(selector, scroll) => {
		const e = Array.from(document.querySelectorAll(selector)).find((e) => e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true}));
		if (!e) return {found:false};
		if (scroll) e.scrollIntoView({block:'center',inline:'nearest',behavior:'instant'});
		const r = e.getBoundingClientRect();
		return {found:true,left:r.left,top:r.top,right:r.right,bottom:r.bottom,scrollX:scrollX,scrollY:scrollY,width:innerWidth,height:innerHeight};
	}`, selector, scroll)
	if err != nil {
		return box, err
	}
	return box, json.Unmarshal([]byte(result.Value.JSON("", "")), &box)
}

// visible is the part of the box inside the viewport, grown by margin.
func (b markerBox) visible(margin float64) (left, top, right, bottom float64, ok bool) {
	left, top = math.Max(0, b.Left-margin), math.Max(0, b.Top-margin)
	right, bottom = math.Min(b.Width, b.Right+margin), math.Min(b.Height, b.Bottom+margin)
	return left, top, right, bottom, b.Found && right-left >= 1 && bottom-top >= 1
}

// focus is the visible marker in fractions of the viewport.
func (b markerBox) focus() *Focus {
	left, top, right, bottom, ok := b.visible(0)
	if !ok {
		return nil
	}
	return &Focus{X: left / b.Width, Y: top / b.Height, W: (right - left) / b.Width, H: (bottom - top) / b.Height}
}

// crop is the screenshot clip around the visible marker, in page coordinates.
// A marker with no visible area of its own has nothing to crop to.
func (b markerBox) crop(margin float64) *proto.PageViewport {
	if _, _, _, _, ok := b.visible(0); !ok {
		return nil
	}
	left, top, right, bottom, _ := b.visible(margin)
	return &proto.PageViewport{X: left + b.ScrollX, Y: top + b.ScrollY, Width: right - left, Height: bottom - top, Scale: 1}
}

// selectTab clicks only an element that declares itself a tab.
func (s *scope) selectTab(ctx context.Context, step Step, requested, expectedLabel string) error {
	if err := s.waitFor(ctx, step.Selector, stepTimeout(step), requested, MarkerMissing); err != nil {
		return err
	}
	clicked, err := s.evalBool(ctx, `(selector, expected) => {
		const e = document.querySelector(selector);
		if (!e || (e.getAttribute('role') !== 'tab' && !e.hasAttribute('aria-selected'))) return false;
		if (expected && ((e.innerText || e.getAttribute('aria-label') || '').trim().replace(/\s+/g,' ').replace(/[^\s@]+@[^\s@]+/g,'[private]').slice(0,120) !== expected ||
			!e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true}) || e.disabled || e.getAttribute('aria-disabled')==='true')) return false;
		e.click(); return true;
	}`, step.Selector, expectedLabel)
	if err != nil {
		return &Failure{Code: PageFailed}
	}
	if !clicked {
		return &Failure{Code: RecipeInvalid}
	}
	return nil
}

// Verify restores state into a fresh context and proves it reaches a protected
// page as the expected account. Only this makes a connection ready: a person's
// "Done" alone is not proof.
func Verify(ctx context.Context, browser *rod.Browser, target Target, state *State) error {
	if err := target.Validate(); err != nil {
		return &Failure{Code: RecipeInvalid}
	}
	ctx, cancel := context.WithTimeout(ctx, RunDeadline)
	defer cancel()
	s, err := open(ctx, browser, target.Hosts, nil, scopeOptions{AccessHeaders: target.AccessHeaders})
	if err != nil {
		return err
	}
	defer s.close()
	if err := s.restore(ctx, target, state); err != nil {
		return err
	}
	if err := s.navigate(ctx, target, target.ProtectedPath, defaultStepTimeout*2); err != nil {
		return err
	}
	if err := s.checkIdentity(ctx, target, target.ProtectedPath); err != nil {
		return err
	}
	if s.privateResponse.Load() {
		return &Failure{Code: OriginRefused}
	}
	return nil
}

// ErrNoPages means the person closed the browser before finishing.
var ErrNoPages = fmt.Errorf("the sign-in browser has no open page")
