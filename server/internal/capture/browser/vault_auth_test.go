package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/totp"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

func TestSecretStringRedactionAndVaultRecipeValidation(t *testing.T) {
	sec := SecretString("super-secret-password-123!")
	if sec.String() != "[REDACTED]" || fmt.Sprintf("%s", sec) != "[REDACTED]" {
		t.Fatalf("String() leaked secret: %q", sec.String())
	}
	if fmt.Sprintf("%#v", sec) != "SecretString([REDACTED])" {
		t.Fatalf("GoString() leaked secret: %q", fmt.Sprintf("%#v", sec))
	}
	b, err := json.Marshal(struct {
		Password SecretString `json:"password"`
	}{Password: sec})
	if err != nil || strings.Contains(string(b), "super-secret") {
		t.Fatalf("MarshalJSON leaked secret: %s %v", string(b), err)
	}
	if sec.UnsafeValue() != "super-secret-password-123!" {
		t.Fatal("UnsafeValue() mismatch")
	}

	valid := VaultLoginRecipe{
		LoginPath:        "/login",
		UsernameSelector: "#email",
		PasswordSelector: "#password",
		SubmitSelector:   "button[type=submit]",
		ContinueSelector: "#next",
		TOTPSelector:     "#totp",
		TOTPSubmit:       "#verify",
		SubmitPaths:      []string{"/api/login"},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid recipe failed: %v", err)
	}
	for name, mutate := range map[string]func(*VaultLoginRecipe){
		"missing loginPath":  func(r *VaultLoginRecipe) { r.LoginPath = "" },
		"relative loginPath": func(r *VaultLoginRecipe) { r.LoginPath = "login" },
		"full url loginPath": func(r *VaultLoginRecipe) { r.LoginPath = "https://evil.test/login" },
		"missing username":   func(r *VaultLoginRecipe) { r.UsernameSelector = "" },
		"missing password":   func(r *VaultLoginRecipe) { r.PasswordSelector = "" },
		"missing submit":     func(r *VaultLoginRecipe) { r.SubmitSelector = "" },
		"unsafe submit path": func(r *VaultLoginRecipe) { r.SubmitPaths = []string{"https://evil.test/post"} },
		"oversized selector": func(r *VaultLoginRecipe) { r.UsernameSelector = "#" + strings.Repeat("a", 250) },
	} {
		copyRec := valid
		mutate(&copyRec)
		if err := copyRec.Validate(); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestOriginScopedHeadersAndOverlayBlocking(t *testing.T) {
	headers := []AccessHeader{
		{Name: "x-vercel-protection-bypass", Value: "bypass-secret-123", TargetHosts: []string{"staging.acme.test"}},
		{Name: "CF-Access-Client-Id", Value: "cf-id", TargetHosts: []string{"*.acme.test"}},
	}
	existing := proto.NetworkHeaders{"Accept": gson.New("text/html")}

	// Same approved host receives scoped headers.
	matched := applyOriginScopedHeaders(existing, "staging.acme.test", headers)
	found := map[string]string{}
	for _, h := range matched {
		found[strings.ToLower(h.Name)] = h.Value
	}
	if found["x-vercel-protection-bypass"] != "bypass-secret-123" || found["cf-access-client-id"] != "cf-id" {
		t.Fatalf("expected scoped headers on staging.acme.test, got %+v", found)
	}

	// Third-party host MUST NOT receive any scoped header (even if present in existing!).
	thirdParty := applyOriginScopedHeaders(proto.NetworkHeaders{
		"Accept":                     gson.New("text/html"),
		"x-vercel-protection-bypass": gson.New("should-be-stripped"),
	}, "cdn.thirdparty.test", headers)
	for _, h := range thirdParty {
		if strings.EqualFold(h.Name, "x-vercel-protection-bypass") || strings.EqualFold(h.Name, "CF-Access-Client-Id") {
			t.Fatalf("scoped header leaked to third-party host: %+v", h)
		}
	}

	// Overlay suppression blocks known cookie/chat/dev-toolbar hosts and preserves app requests.
	for _, blocked := range []string{
		"https://cdn.cookielaw.org/scripttemplates/otSDKStub.js",
		"https://widget.intercom.io/widget/abc",
		"https://vercel.live/_next-live/feedback/feedback.js",
		"https://staging.acme.test/_next-live/client.js",
	} {
		if !overlayBlockedRequest(blocked) {
			t.Errorf("expected overlayBlockedRequest(%q) = true", blocked)
		}
	}
	if overlayBlockedRequest("https://staging.acme.test/assets/app.js") {
		t.Fatal("app asset was mistakenly blocked by overlay suppression")
	}
}

func TestAllowPrivateNetworkValidationMode(t *testing.T) {
	priv := Target{
		Origin:           "http://127.0.0.1:8443",
		Hosts:            []string{"127.0.0.1"},
		ProtectedPath:    "/app",
		IdentitySelector: "[data-testid=user]",
		ExpectedAccount:  "demo@internal",
	}
	if err := priv.Validate(); err == nil {
		t.Fatal("default Validate() must reject loopback private IP")
	}
	if err := priv.validateWithMode(true); err != nil {
		t.Fatalf("validateWithMode(true) should allow private VPC target: %v", err)
	}
	// Cloud metadata IP MUST ALWAYS be blocked even in AllowPrivateNetwork mode.
	meta := Target{
		Origin:           "http://169.254.169.254",
		Hosts:            []string{"169.254.169.254"},
		ProtectedPath:    "/latest/meta-data/",
		IdentitySelector: "body",
		ExpectedAccount:  "demo",
	}
	if err := meta.validateWithMode(true); err == nil {
		t.Fatal("cloud metadata IP 169.254.169.254 must be blocked even with AllowPrivateNetwork=true")
	}
}

func TestRealChromeVaultLoginAndTicketAndHygieneAndFailIfContains(t *testing.T) {
	const totpSecret = "JBSWY3DPEHPK3PXP"
	const totpURI = "otpauth://totp/Acme:demo@acme.test?secret=" + totpSecret + "&issuer=Acme"

	var mu sync.Mutex
	var sawHeaderOnApp string
	var sawHeaderOnOther string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if strings.HasPrefix(r.Host, "other.example.test") {
			sawHeaderOnOther = r.Header.Get("X-Shots-Staging")
		} else if h := r.Header.Get("X-Shots-Staging"); h != "" {
			sawHeaderOnApp = h
		}
		mu.Unlock()

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/login-2step":
			_, _ = w.Write([]byte(`<!doctype html><html><body>
				<form id="f" method="POST" action="/auth/step2">
					<input id="email" name="email" type="email" />
					<button id="next" type="button" onclick="document.getElementById('pw-wrap').style.display='block'">Next</button>
					<div id="pw-wrap" style="display:none">
						<input id="password" name="password" type="password" />
						<button id="submit" type="submit">Sign in</button>
					</div>
				</form></body></html>`))
		case "/auth/step2":
			_ = r.ParseForm()
			if r.FormValue("email") != "demo@acme.test" || r.FormValue("password") != "hunter2-demo" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`<html><body>Bad credentials</body></html>`))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "mfa_pending", Value: "1", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/auth/mfa", http.StatusFound)
		case "/auth/mfa":
			_, _ = w.Write([]byte(`<!doctype html><html><body>
				<form id="mfa" method="POST" action="/auth/verify-totp">
					<input id="totp" name="totp" type="text" />
					<button id="verify" type="submit">Verify</button>
				</form></body></html>`))
		case "/auth/verify-totp":
			_ = r.ParseForm()
			c, cErr := r.Cookie("mfa_pending")
			spec, specErr := totp.Parse(totpSecret)
			now := time.Now().UTC()
			wantCode, err := totp.Generate(spec, now)
			prevCode, prevErr := totp.Generate(spec, now.Add(-30*time.Second))
			gotCode := r.FormValue("totp")
			if cErr != nil || c.Value != "1" || specErr != nil || err != nil || prevErr != nil || (gotCode != wantCode && gotCode != prevCode) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`<html><body>Bad TOTP code</body></html>`))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "demo_sid", Value: "vault-ok", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/dashboard", http.StatusFound)
		case "/ticket":
			if r.URL.Query().Get("token") != "clerk-one-time" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "demo_sid", Value: "ticket-ok", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/dashboard", http.StatusFound)
		case "/dashboard":
			c, err := r.Cookie("demo_sid")
			if err != nil || c.Value == "" {
				http.Redirect(w, r, "/login-2step", http.StatusFound)
				return
			}
			_, _ = w.Write([]byte(`<!doctype html><html><body>
				<header><span data-testid="account">demo@acme.test</span></header>
				<nav><a href="/billing">Billing</a><a href="/analytics">Analytics</a></nav>
				<main>
					<h1 id="title">Revenue Overview</h1>
					<div id="metric">Secret Internal Metric</div>
					<div id="banner">Staging Debug Banner</div>
				</main>
			</body></html>`))
		case "/broken":
			_, _ = w.Write([]byte(`<!doctype html><html><body>
				<header><span data-testid="account">demo@acme.test</span></header>
				<main><h1>Something went wrong</h1><p>Please try again later.</p></main>
			</body></html>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	parsed, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port := parsed.Port()
	origin := "https://app.example.test:" + port
	target := Target{
		Origin:           origin,
		Hosts:            []string{"app.example.test"},
		ProtectedPath:    "/dashboard",
		IdentitySelector: "[data-testid=account]",
		ExpectedAccount:  "demo@acme.test",
		AccessHeaders: []AccessHeader{
			{Name: "X-Shots-Staging", Value: "staging-secret-42", TargetHosts: []string{"app.example.test"}},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// 1. 2-step + TOTP RunVaultLogin against real local Chrome.
	b1 := localBrowser(t)
	res, err := RunVaultLogin(ctx, b1, target, nil, VaultLoginRecipe{
		LoginPath:        "/login-2step",
		UsernameSelector: "#email",
		ContinueSelector: "#next",
		PasswordSelector: "#password",
		TOTPSelector:     "#totp",
		TOTPSubmit:       "#verify",
		SubmitSelector:   "#submit",
		SubmitPaths:      []string{"/auth/step2", "/auth/verify-totp"},
	}, VaultCredentials{
		Username: SecretString("demo@acme.test"),
		Password: SecretString("hunter2-demo"),
		TOTPUri:  SecretString(totpURI),
	})
	if err != nil {
		t.Fatalf("RunVaultLogin 2-step + TOTP failed: %v", err)
	}
	if res.State == nil || len(res.State.Cookies) == 0 {
		t.Fatalf("expected exported cookies from RunVaultLogin, got %+v", res)
	}
	if len(res.Routes) < 2 {
		t.Fatalf("expected discovered nav routes, got %+v", res.Routes)
	}
	mu.Lock()
	if sawHeaderOnApp != "staging-secret-42" || sawHeaderOnOther != "" {
		t.Fatalf("origin-scoped header check failed: app=%q other=%q", sawHeaderOnApp, sawHeaderOnOther)
	}
	mu.Unlock()

	// 2. RunTicketLogin (Clerk / Supabase one-time ticket flow).
	b2 := localBrowser(t)
	tRes, err := RunTicketLogin(ctx, b2, target, nil, origin+"/ticket?token=clerk-one-time")
	if err != nil {
		t.Fatalf("RunTicketLogin failed: %v", err)
	}
	if tRes.State == nil || len(tRes.State.Cookies) == 0 {
		t.Fatalf("expected exported state from RunTicketLogin, got %+v", tRes)
	}

	// 3. HygieneRules (replaceText + hide) and FailIfContains against real Chrome Run().
	b3 := localBrowser(t)
	hygieneRes, err := Run(ctx, b3, RunInput{
		Target: target,
		State:  tRes.State,
		Recipe: Recipe{
			SchemaVersion: RecipeSchemaVersion,
			Viewport:      Viewport{Width: 1280, Height: 720},
			Steps:         []Step{{Kind: StepNavigate, Path: "/dashboard"}},
			Markers:       []string{"#title"},
			HygieneRules: []HygieneRule{
				{Selector: "#metric", ReplaceText: "$42,800 MRR"},
				{Selector: "#banner", Hide: true},
			},
		},
	})
	if err != nil {
		t.Fatalf("Run with HygieneRules failed: %v", err)
	}
	if !strings.Contains(hygieneRes.VisibleTextSample, "$42,800 MRR") || strings.Contains(hygieneRes.VisibleTextSample, "Secret Internal Metric") || strings.Contains(hygieneRes.VisibleTextSample, "Staging Debug Banner") {
		t.Fatalf("HygieneRules did not transform text cleanly: %q", hygieneRes.VisibleTextSample)
	}

	// 4. FailIfContains blocks error screen with ForbiddenView.
	b4 := localBrowser(t)
	_, failErr := Run(ctx, b4, RunInput{
		Target: target,
		State:  tRes.State,
		Recipe: Recipe{
			SchemaVersion:  RecipeSchemaVersion,
			Viewport:       Viewport{Width: 1280, Height: 720},
			Steps:          []Step{{Kind: StepNavigate, Path: "/broken"}},
			Markers:        []string{"h1"},
			FailIfContains: []string{"Something went wrong"},
		},
	})
	var failure *Failure
	if !errors.As(failErr, &failure) || failure.Code != ForbiddenView {
		t.Fatalf("expected ForbiddenView for FailIfContains match, got %v", failErr)
	}
}
