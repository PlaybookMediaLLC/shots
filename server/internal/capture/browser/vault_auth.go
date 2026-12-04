package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/totp"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// SecretString holds a credential value that redacts itself in fmt, logs, and
// JSON output so secrets can never accidentally leak into logs or traces.
type SecretString string

func (SecretString) String() string               { return "[REDACTED]" }
func (SecretString) GoString() string             { return "SecretString([REDACTED])" }
func (SecretString) MarshalJSON() ([]byte, error) { return []byte(`"[REDACTED]"`), nil }
func (s SecretString) UnsafeValue() string        { return string(s) }

// VaultLoginRecipe defines the deterministic login form selectors for a Zero-LLM
// credential login run. Selectors are validated with ValidSelector; no arbitrary
// script is ever executed.
type VaultLoginRecipe struct {
	LoginPath        string   `json:"loginPath"`
	UsernameSelector string   `json:"usernameSelector"`
	PasswordSelector string   `json:"passwordSelector"`
	SubmitSelector   string   `json:"submitSelector"`
	ContinueSelector string   `json:"continueSelector,omitempty"` // Optional for 2-step identifier -> password flows
	TOTPSelector     string   `json:"totpSelector,omitempty"`
	TOTPSubmit       string   `json:"totpSubmit,omitempty"`
	SubmitPaths      []string `json:"submitPaths,omitempty"`
}

// Validate checks that every selector and path in VaultLoginRecipe is safe.
func (r VaultLoginRecipe) Validate() error {
	if !ValidPath(r.LoginPath) {
		return errors.New("login path must be a path on the app origin")
	}
	for _, sel := range []string{r.UsernameSelector, r.PasswordSelector, r.SubmitSelector} {
		if !ValidSelector(sel) {
			return errors.New("username, password, and submit selectors must be valid CSS selectors")
		}
	}
	for _, opt := range []string{r.ContinueSelector, r.TOTPSelector, r.TOTPSubmit} {
		if opt != "" && !ValidSelector(opt) {
			return errors.New("optional login selectors must be valid CSS selectors")
		}
	}
	for _, path := range r.SubmitPaths {
		if !ValidPath(path) {
			return errors.New("submit paths must be valid paths")
		}
	}
	return nil
}

// VaultCredentials are decrypted inside the Go worker immediately before CDP
// Input.insertText and cleared immediately afterwards. They never enter an LLM
// prompt, Temporal history, or log message.
type VaultCredentials struct {
	Username SecretString
	Password SecretString
	TOTPUri  SecretString
}

// VaultLoginResult holds the verified exported state and discovered routes.
type VaultLoginResult struct {
	State  *State
	Routes []DiscoveredRoute
}

// RunVaultLogin executes a deterministic Zero-LLM-Exposure password (+ optional
// RFC 6238 TOTP) sign-in strictly on pinned loginHosts, exports the resulting
// portable session state, and verifies it in a fresh isolated context.
func RunVaultLogin(ctx context.Context, b *rod.Browser, target Target, loginHosts []string, recipe VaultLoginRecipe, creds VaultCredentials) (*VaultLoginResult, error) {
	if err := target.Validate(); err != nil {
		return nil, &Failure{Code: RecipeInvalid}
	}
	if err := recipe.Validate(); err != nil {
		return nil, &Failure{Code: RecipeInvalid}
	}
	if strings.TrimSpace(creds.Username.UnsafeValue()) == "" || creds.Password.UnsafeValue() == "" {
		return nil, &Failure{Code: NeedsAuth}
	}
	allowedHosts := append([]string(nil), target.Hosts...)
	for _, h := range loginHosts {
		if ValidHost(h) && !HostApproved(h, allowedHosts) {
			allowedHosts = append(allowedHosts, h)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, RunDeadline)
	defer cancel()

	// Allow POST submissions on login/auth paths inside this dedicated auth tab.
	s, err := openVaultAuthScope(ctx, b, allowedHosts, target.AccessHeaders, recipe.SubmitPaths)
	if err != nil {
		return nil, err
	}
	defer s.close()

	page := s.page.Context(ctx)
	if err := page.Navigate(target.EffectiveOrigin() + recipe.LoginPath); err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	if err := page.WaitLoad(); err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	if err := verifyPinnedOrigin(s, allowedHosts); err != nil {
		return nil, err
	}

	// Fill username via native CDP focus + Input.insertText (never echoed to JS source).
	if err := s.waitForElementOnly(ctx, recipe.UsernameSelector, defaultStepTimeout); err != nil {
		return nil, &Failure{Code: SignInIncomplete}
	}
	if err := s.insertSecretText(ctx, recipe.UsernameSelector, creds.Username.UnsafeValue()); err != nil {
		return nil, &Failure{Code: SignInIncomplete}
	}

	// Support 2-step identifier-first login flows (e.g. Clerk, Auth0, Google Workspace).
	if recipe.ContinueSelector != "" {
		hasPassword, _ := s.evalBool(ctx, `(sel) => { const e = document.querySelector(sel); return !!e && e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true}); }`, recipe.PasswordSelector)
		if !hasPassword {
			if err := s.clickElement(ctx, recipe.ContinueSelector); err != nil {
				return nil, &Failure{Code: SignInIncomplete}
			}
		}
	}

	if err := verifyPinnedOrigin(s, allowedHosts); err != nil {
		return nil, err
	}
	if err := s.waitForElementOnly(ctx, recipe.PasswordSelector, defaultStepTimeout); err != nil {
		return nil, &Failure{Code: SignInIncomplete}
	}
	if err := s.insertSecretText(ctx, recipe.PasswordSelector, creds.Password.UnsafeValue()); err != nil {
		return nil, &Failure{Code: SignInIncomplete}
	}
	if err := s.clickElement(ctx, recipe.SubmitSelector); err != nil {
		return nil, &Failure{Code: SignInIncomplete}
	}

	// Handle optional RFC 6238 TOTP MFA step deterministically with boundary wait.
	if strings.TrimSpace(creds.TOTPUri.UnsafeValue()) != "" && recipe.TOTPSelector != "" {
		if err := s.waitForElementOnly(ctx, recipe.TOTPSelector, 8*time.Second); err == nil {
			if err := verifyPinnedOrigin(s, allowedHosts); err != nil {
				return nil, err
			}
			cfg, err := totp.Parse(creds.TOTPUri.UnsafeValue())
			if err != nil {
				return nil, &Failure{Code: NeedsAuth}
			}
			defer clear(cfg.Secret)
			code, err := totp.WaitFresh(ctx, cfg, 4*time.Second)
			if err != nil {
				return nil, &Failure{Code: NeedsAuth}
			}
			if err := s.insertSecretText(ctx, recipe.TOTPSelector, code); err != nil {
				return nil, &Failure{Code: SignInIncomplete}
			}
			submitSel := recipe.TOTPSubmit
			if submitSel == "" {
				submitSel = recipe.SubmitSelector
			}
			_ = s.clickElement(ctx, submitSel)
		}
	}

	return finalizeVaultLogin(ctx, b, s, target)
}

// RunTicketLogin executes a Tier-1 Clerk sign-in token or Supabase magic-link
// redirect directly on the full HTTPS ticket URL inside a guarded scope with
// AccessHeaders, waits for redirect back to target, verifies identity, exports
// state, and verifies portability in a fresh incognito context.
func RunTicketLogin(ctx context.Context, b *rod.Browser, target Target, loginHosts []string, ticketURL string) (*VaultLoginResult, error) {
	if err := target.Validate(); err != nil {
		return nil, &Failure{Code: RecipeInvalid}
	}
	parsedTicket, err := url.Parse(strings.TrimSpace(ticketURL))
	if err != nil || parsedTicket.Scheme != "https" || parsedTicket.Host == "" || parsedTicket.User != nil {
		return nil, &Failure{Code: OriginRefused}
	}
	allowedHosts := append([]string(nil), target.Hosts...)
	for _, h := range loginHosts {
		if ValidHost(h) && !HostApproved(h, allowedHosts) {
			allowedHosts = append(allowedHosts, h)
		}
	}
	if !HostApproved(parsedTicket.Hostname(), allowedHosts) {
		return nil, &Failure{Code: OriginRefused}
	}
	ctx, cancel := context.WithTimeout(ctx, RunDeadline)
	defer cancel()

	s, err := openVaultAuthScope(ctx, b, allowedHosts, target.AccessHeaders, nil)
	if err != nil {
		return nil, err
	}
	defer s.close()

	page := s.page.Context(ctx)
	if err := page.Navigate(parsedTicket.String()); err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	if err := page.WaitLoad(); err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	return finalizeVaultLogin(ctx, b, s, target)
}

func finalizeVaultLogin(ctx context.Context, b *rod.Browser, s *scope, target Target) (*VaultLoginResult, error) {
	// Wait for post-login navigation or navigate directly to ProtectedPath to verify identity.
	waitEnd := time.Now().Add(defaultStepTimeout)
	for time.Now().Before(waitEnd) {
		if found, err := s.accountShown(ctx, target); err == nil && found {
			break
		}
		select {
		case <-ctx.Done():
			return nil, &Failure{Code: SignInIncomplete}
		case <-time.After(pollInterval):
		}
	}
	if err := s.navigate(ctx, target, target.ProtectedPath, defaultStepTimeout*2); err != nil {
		return nil, err
	}
	if err := s.checkIdentity(ctx, target, target.ProtectedPath); err != nil {
		return nil, err
	}
	if s.privateResponse.Load() || s.refusedDocument.Load() {
		return nil, &Failure{Code: OriginRefused}
	}

	state, err := exportState(ctx, s.context, s.page, target)
	if err != nil {
		return nil, err
	}
	if !state.HasAuthData() {
		return nil, &Failure{Code: SessionRestoreFailed}
	}
	routes := discoverRoutes(ctx, s.page, target)

	// Prove portability in a brand-new isolated incognito context before persisting.
	if err := Verify(ctx, b, target, state); err != nil {
		return nil, err
	}
	return &VaultLoginResult{State: state, Routes: routes}, nil
}

// openVaultAuthScope creates an incognito tab allowing HTTPS GET/HEAD/OPTIONS/POST
// strictly to pinned login/app hosts with lockdown, private-IP monitoring, and
// automatic JS dialog dismissal.
func openVaultAuthScope(ctx context.Context, b *rod.Browser, allowedHosts []string, accessHeaders []AccessHeader, submitPaths []string) (*scope, error) {
	isolated, err := b.Context(ctx).Incognito()
	if err != nil {
		return nil, &Failure{Code: ProviderUnavailable}
	}
	dispose := func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = proto.TargetDisposeBrowserContext{BrowserContextID: isolated.BrowserContextID}.Call(b.Context(closeCtx))
	}
	page, err := isolated.Context(ctx).Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		dispose()
		return nil, &Failure{Code: ProviderUnavailable}
	}
	s := &scope{page: page, context: isolated}
	for _, setup := range []func() error{
		func() error { return proto.NetworkEnable{}.Call(page) },
		func() error { return proto.NetworkSetBypassServiceWorker{Bypass: true}.Call(page) },
		func() error { _, err := page.EvalOnNewDocument(lockdown); return err },
		func() error {
			return proto.BrowserSetDownloadBehavior{Behavior: proto.BrowserSetDownloadBehaviorBehaviorDeny, BrowserContextID: isolated.BrowserContextID}.Call(isolated)
		},
	} {
		if err := setup(); err != nil {
			_ = page.Close()
			dispose()
			return nil, &Failure{Code: ProviderUnavailable}
		}
	}
	router := page.HijackRequests()
	enforce := func(hijack *rod.Hijack) {
		u := hijack.Request.URL()
		host := u.Hostname()
		ipBlocked := false
		if addr, err := netip.ParseAddr(host); err == nil && !addressAllowed(addr) {
			ipBlocked = true
		}
		if u.Scheme != "https" || u.User != nil || ipBlocked || !HostApproved(host, allowedHosts) || signsOut(u.Path) {
			s.refused.Add(1)
			if hijack.Request.Type() == proto.NetworkResourceTypeDocument {
				s.refusedDocument.Store(true)
			}
			hijack.Response.Fail(proto.NetworkErrorReasonBlockedByClient)
			return
		}
		method := hijack.Request.Method()
		switch method {
		case "GET", "HEAD", "OPTIONS":
		case "POST":
			if len(submitPaths) > 0 {
				allowed := false
				for _, p := range submitPaths {
					if u.Path == p {
						allowed = true
						break
					}
				}
				if !allowed {
					s.refused.Add(1)
					hijack.Response.Fail(proto.NetworkErrorReasonBlockedByClient)
					return
				}
			}
		default:
			s.refused.Add(1)
			hijack.Response.Fail(proto.NetworkErrorReasonBlockedByClient)
			return
		}
		req := &proto.FetchContinueRequest{}
		if hdrs := applyOriginScopedHeaders(hijack.Request.Headers(), host, accessHeaders); len(hdrs) > 0 {
			req.Headers = hdrs
		}
		hijack.ContinueRequest(req)
	}
	for _, pattern := range []string{"http://*", "https://*"} {
		if err := router.Add(pattern, "", enforce); err != nil {
			_ = page.Close()
			dispose()
			return nil, &Failure{Code: ProviderUnavailable}
		}
	}
	go router.Run()
	eventCtx, cancelEvents := context.WithCancel(ctx)
	go page.Context(eventCtx).EachEvent(func(e *proto.NetworkResponseReceived) {
		if address, err := netip.ParseAddr(strings.Trim(e.Response.RemoteIPAddress, "[]")); err == nil && !addressAllowed(address) {
			s.privateResponse.Store(true)
		}
	}, func(*proto.PageJavascriptDialogOpening) {
		_ = proto.PageHandleJavaScriptDialog{Accept: false}.Call(page)
	})()
	s.close = func() {
		cancelEvents()
		_ = router.Stop()
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = page.Context(closeCtx).Close()
		dispose()
	}
	return s, nil
}

func verifyPinnedOrigin(s *scope, allowedHosts []string) error {
	here, err := s.location()
	if err != nil || here.Scheme != "https" || !HostApproved(here.Hostname(), allowedHosts) {
		return &Failure{Code: OriginRefused}
	}
	return nil
}

func (s *scope) waitForElementOnly(ctx context.Context, selector string, timeout time.Duration) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		found, err := s.evalBool(waitCtx, `(sel) => { const e = document.querySelector(sel); return !!e && e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true}); }`, selector)
		if err == nil && found {
			return nil
		}
		select {
		case <-waitCtx.Done():
			return &Failure{Code: SignInIncomplete}
		case <-time.After(pollInterval):
		}
	}
}

func (s *scope) insertSecretText(ctx context.Context, selector, secret string) error {
	focused, err := s.evalBool(ctx, `(sel) => {
		const e = document.querySelector(sel);
		if (!e) return false;
		e.focus();
		if ('value' in e) {
			const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')?.set;
			if (setter) setter.call(e, ''); else e.value = '';
			e.dispatchEvent(new Event('input', { bubbles: true }));
		}
		return document.activeElement === e;
	}`, selector)
	if err != nil || !focused {
		return &Failure{Code: SignInIncomplete}
	}
	if err := (proto.InputInsertText{Text: secret}).Call(s.page.Context(ctx)); err != nil {
		return &Failure{Code: SignInIncomplete}
	}
	_, _ = s.page.Context(ctx).Eval(`(sel) => {
		const e = document.querySelector(sel);
		if (e) { e.dispatchEvent(new Event('input', {bubbles:true})); e.dispatchEvent(new Event('change', {bubbles:true})); }
	}`, selector)
	return nil
}

func (s *scope) clickElement(ctx context.Context, selector string) error {
	clicked, err := s.evalBool(ctx, `(sel) => {
		const e = document.querySelector(sel);
		if (!e || e.disabled) return false;
		e.click();
		return true;
	}`, selector)
	if err != nil || !clicked {
		return &Failure{Code: SignInIncomplete}
	}
	return nil
}

// DiscoverLoginRecipe navigates an unauthenticated isolated tab to target.ProtectedPath
// (following any sign-in redirect within approved hosts) and inspects visible form
// fields to recommend CSS selectors for VaultLoginRecipe without handling secrets.
func DiscoverLoginRecipe(ctx context.Context, b *rod.Browser, target Target, loginHosts []string) (*VaultLoginRecipe, error) {
	if err := target.Validate(); err != nil {
		return nil, &Failure{Code: RecipeInvalid}
	}
	allowedHosts := append([]string(nil), target.Hosts...)
	for _, h := range loginHosts {
		if ValidHost(h) && !HostApproved(h, allowedHosts) {
			allowedHosts = append(allowedHosts, h)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s, err := open(ctx, b, allowedHosts, nil, scopeOptions{AccessHeaders: target.AccessHeaders})
	if err != nil {
		return nil, err
	}
	defer s.close()
	page := s.page.Context(ctx)
	if err := page.Navigate(target.EffectiveOrigin() + target.ProtectedPath); err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	_ = page.WaitLoad()
	here, err := s.location()
	if err != nil || here.Scheme != "https" || !HostApproved(here.Hostname(), allowedHosts) {
		return nil, &Failure{Code: OriginRefused}
	}
	res, err := page.Eval(`() => {
		const pick = (sels) => {
			for (const s of sels) {
				const el = document.querySelector(s);
				if (el && el.checkVisibility({checkOpacity:true,checkVisibilityCSS:true})) return s;
			}
			return '';
		};
		return JSON.stringify({
			usernameSelector: pick(['input[type="email"]','input[name="email"]','input[autocomplete="username"]','input[name="identifier"]','input[name="username"]','input[type="text"]']),
			passwordSelector: pick(['input[type="password"]','input[autocomplete="current-password"]','input[name="password"]']),
			submitSelector: pick(['button[type="submit"]','input[type="submit"]','form button:not([type="button"])']),
			totpSelector: pick(['input[autocomplete="one-time-code"]','input[name="otp"]','input[name="totp"]','input[name="code"]']),
		});
	}`)
	if err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	var found VaultLoginRecipe
	if err := json.Unmarshal([]byte(res.Value.Str()), &found); err != nil {
		return nil, &Failure{Code: PageFailed}
	}
	loginPath := here.EscapedPath()
	if loginPath == "" {
		loginPath = "/"
	}
	if _, err := url.Parse(loginPath); err == nil && ValidPath(loginPath) {
		found.LoginPath = loginPath
	} else {
		found.LoginPath = target.ProtectedPath
	}
	return &found, nil
}
