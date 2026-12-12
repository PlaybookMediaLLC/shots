package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"github.com/coder/websocket"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

func init() {
	// The synthetic app serves from loopback; one test puts the real rule back.
	addressAllowed = func(netip.Addr) bool { return true }
}

func validRecipe() Recipe {
	return Recipe{SchemaVersion: 1, Viewport: Viewport{Width: 800, Height: 600}, Steps: []Step{{Kind: StepNavigate, Path: "/dashboard"}}, Markers: []string{"[data-testid=ready]"}}
}

func TestSessionStateDetectsCookieRenewal(t *testing.T) {
	base := &State{Cookies: []*proto.NetworkCookieParam{{Name: "session", Value: "same-token", Domain: "app.example.com", Path: "/", Expires: 2_000_000_000, Secure: true, HTTPOnly: true}}}
	for name, change := range map[string]func(*proto.NetworkCookieParam){
		"expiry":   func(c *proto.NetworkCookieParam) { c.Expires++ },
		"path":     func(c *proto.NetworkCookieParam) { c.Path = "/app" },
		"secure":   func(c *proto.NetworkCookieParam) { c.Secure = false },
		"httpOnly": func(c *proto.NetworkCookieParam) { c.HTTPOnly = false },
		"sameSite": func(c *proto.NetworkCookieParam) { c.SameSite = proto.NetworkCookieSameSiteStrict },
	} {
		t.Run(name, func(t *testing.T) {
			cookie := *base.Cookies[0]
			change(&cookie)
			if base.Same(&State{Cookies: []*proto.NetworkCookieParam{&cookie}}) {
				t.Fatal("changed cookie would not be saved for the next capture")
			}
		})
	}
	other := &proto.NetworkCookieParam{Name: "preferences", Value: "dark", Domain: "app.example.com"}
	first := &State{Cookies: []*proto.NetworkCookieParam{base.Cookies[0], other}}
	second := &State{Cookies: []*proto.NetworkCookieParam{other, base.Cookies[0]}}
	if !first.Same(second) {
		t.Fatal("cookie order alone must not write a new state revision")
	}
	invalid := &State{Cookies: []*proto.NetworkCookieParam{{Expires: proto.TimeSinceEpoch(math.NaN())}}}
	if invalid.Same(invalid) {
		t.Fatal("unserializable state cannot prove equality")
	}
}

// Browser Run reports [::1] for every response through its local proxy, so
// loopback must not fail a run. Measured on the real provider, 2026-11-04.
func TestResponseAddressPolicyToleratesTheProvidersProxy(t *testing.T) {
	rule := func(address netip.Addr) bool { return address.IsLoopback() || publicnet.IsPublic(address) }
	for value, want := range map[string]bool{"::1": true, "127.0.0.1": true, "8.8.8.8": true, "2606:4700:4700::1111": true,
		"10.0.0.1": false, "169.254.169.254": false, "192.168.1.1": false, "100.64.0.1": false, "fd00::1": false} {
		if rule(netip.MustParseAddr(value)) != want {
			t.Errorf("%s = %v", value, !want)
		}
	}
}

func TestRecipeAcceptsOnlyTheTypedLanguage(t *testing.T) {
	if err := validRecipe().Validate(); err != nil {
		t.Fatal(err)
	}
	unicode := validRecipe()
	unicode.Navigation = &Navigation{Objective: strings.Repeat("é", 1000), MaxSteps: 2, CreditLimit: 2}
	if err := unicode.Validate(); err != nil {
		t.Fatalf("valid web objective rejected: %v", err)
	}
	sharp := validRecipe()
	sharp.Viewport.Scale, sharp.Crop = 2, CropMarker
	if err := sharp.Validate(); err != nil {
		t.Fatalf("double-scale crop rejected: %v", err)
	}
	for name, change := range map[string]func(*Recipe){
		"version":                func(r *Recipe) { r.SchemaVersion = 2 },
		"too wide":               func(r *Recipe) { r.Viewport.Width = 4000 },
		"no steps":               func(r *Recipe) { r.Steps = nil },
		"many steps":             func(r *Recipe) { r.Steps = append(r.Steps, make([]Step, MaxSteps)...) },
		"wait first":             func(r *Recipe) { r.Steps[0] = Step{Kind: StepWaitFor, Selector: "a"} },
		"script step":            func(r *Recipe) { r.Steps = append(r.Steps, Step{Kind: "EVALUATE", Selector: "a"}) },
		"other host":             func(r *Recipe) { r.Steps[0].Path = "https://evil.example/x" },
		"network path":           func(r *Recipe) { r.Steps[0].Path = "//evil.example/x" },
		"dot segments":           func(r *Recipe) { r.Steps[0].Path = "/a/../b" },
		"long timeout":           func(r *Recipe) { r.Steps[0].TimeoutMs = MaxStepTimeoutMs + 1 },
		"no marker":              func(r *Recipe) { r.Markers = nil },
		"script marker":          func(r *Recipe) { r.Markers = []string{"a{}</style><script>"} },
		"script mask":            func(r *Recipe) { r.Masks = []string{"a;alert(1)"} },
		"two proofs":             func(r *Recipe) { r.Version = &VersionCheck{Path: "/v", Selector: "a"} },
		"empty proof":            func(r *Recipe) { r.Version = &VersionCheck{} },
		"open post path":         func(r *Recipe) { r.AllowedPostPaths = []string{"/graphql?x=1"} },
		"empty objective":        func(r *Recipe) { r.Navigation = &Navigation{MaxSteps: 2, CreditLimit: 2} },
		"unbounded navigation":   func(r *Recipe) { r.Navigation = &Navigation{Objective: "Reports", MaxSteps: 100, CreditLimit: 2} },
		"unbounded model budget": func(r *Recipe) { r.Navigation = &Navigation{Objective: "Reports", MaxSteps: 2, CreditLimit: 100} },
		"triple scale":           func(r *Recipe) { r.Viewport.Scale = 3 },
		"unknown crop":           func(r *Recipe) { r.Crop = "element" },
		"unknown color scheme":   func(r *Recipe) { r.ColorScheme = "sepia" },
		"unknown mask style":     func(r *Recipe) { r.MaskStyle = "pixelate" },
		"script optional mask":   func(r *Recipe) { r.OptionalMasks = []string{"a;alert(1)"} },
	} {
		recipe := validRecipe()
		recipe.Steps = append([]Step{}, recipe.Steps...)
		change(&recipe)
		if recipe.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	phase2 := validRecipe()
	phase2.ColorScheme = ColorSchemeDark
	phase2.MaskStyle = MaskStyleBlur
	phase2.OptionalMasks = []string{".toast"}
	phase2.VerifyWithVision = true
	if err := phase2.Validate(); err != nil {
		t.Fatalf("valid phase-2 recipe rejected: %v", err)
	}
	first, _ := validRecipe().Hash()
	changed := validRecipe()
	changed.Masks = []string{".email"}
	if second, _ := changed.Hash(); first == second || first == "" {
		t.Fatal("a changed recipe kept its hash")
	}
}

func TestTargetAndRequestPolicy(t *testing.T) {
	good := Target{Origin: "https://app.example.com", Hosts: []string{"app.example.com", "*.cdn.example.com"}, ProtectedPath: "/dashboard", IdentitySelector: "#me", ExpectedAccount: "demo"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	textOnly := good
	textOnly.IdentitySelector, textOnly.ExpectedAccount = "", "demo@example.com"
	if err := textOnly.Validate(); err != nil {
		t.Fatalf("an account named by its text alone was refused: %v", err)
	}
	for name, change := range map[string]func(*Target){
		"http":            func(t *Target) { t.Origin = "http://app.example.com" },
		"path":            func(t *Target) { t.Origin = "https://app.example.com/x" },
		"private":         func(t *Target) { t.Origin = "https://10.0.0.1"; t.Hosts = []string{"10.0.0.1"} },
		"unapproved":      func(t *Target) { t.Hosts = []string{"other.example.com"} },
		"host port":       func(t *Target) { t.Hosts = []string{"app.example.com:443"} },
		"host url":        func(t *Target) { t.Hosts = []string{"https://app.example.com"} },
		"star":            func(t *Target) { t.Hosts = []string{"*"} },
		"identity":        func(t *Target) { t.ExpectedAccount = "" },
		"script selector": func(t *Target) { t.IdentitySelector = "a;alert(1)" },
		"name alone":      func(t *Target) { t.IdentitySelector, t.ExpectedAccount = "", "demo" },
		"bare at sign":    func(t *Target) { t.IdentitySelector, t.ExpectedAccount = "", "@acme" },
	} {
		target := good
		change(&target)
		if target.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	hosts, posts := good.Hosts, []string{"/graphql"}
	for _, c := range []struct {
		method, url string
		want        bool
	}{
		{"GET", "https://app.example.com/x", true}, {"GET", "https://a.cdn.example.com/i.png", true}, {"GET", "data:image/png;base64,AA", true},
		{"GET", "https://cdn.example.com/x", false}, {"GET", "https://evil.example/x", false}, {"GET", "http://app.example.com/x", false},
		{"GET", "https://169.254.169.254/latest", false}, {"GET", "https://user:p@app.example.com/", false}, {"GET", "file:///etc/passwd", false},
		{"POST", "https://app.example.com/graphql", true}, {"POST", "https://app.example.com/mutate", false},
		{"DELETE", "https://app.example.com/graphql", false}, {"PUT", "https://app.example.com/x", false},
		{"GET", "https://app.example.com/logout", false}, {"GET", "https://app.example.com/auth/Sign-Out?next=/", false},
		{"GET", "https://app.example.com/api/session/log_off", false},
		{"GET", "https://app.example.com/catalog", true},
	} {
		if got := requestAllowed(c.method, c.url, hosts, posts); got != c.want {
			t.Errorf("%s %s = %v", c.method, c.url, got)
		}
	}
}

// protectedApp is a synthetic app: a cookie plus a local-storage token sign a
// user in, and it records every host and method that reaches it.
type protectedApp struct {
	server         *httptest.Server
	port           string
	mu             sync.Mutex
	reached        map[string]int
	account        atomic.Value
	commit         atomic.Value
	expired        atomic.Bool
	rotate         atomic.Bool
	renew          atomic.Bool
	cohortsRenamed atomic.Bool
}

func (a *protectedApp) hit(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reached[key]++
}

func (a *protectedApp) count(key string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reached[key]
}

func newProtectedApp(t *testing.T) *protectedApp {
	t.Helper()
	a := &protectedApp{reached: map[string]int{}}
	a.account.Store("acme-demo")
	a.commit.Store("abcdef1234567890")
	a.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.Host)
		a.hit(host)
		if r.Header.Get("Upgrade") != "" {
			a.hit("websocket")
		}
		a.hit(r.Method + " " + r.URL.Path)
		if host != "app.example.test" {
			_, _ = w.Write([]byte("<html>another host</html>"))
			return
		}
		signed := false
		if cookie, err := r.Cookie("session"); err == nil && strings.HasPrefix(cookie.Value, "valid") && !a.expired.Load() {
			signed = true
		}
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/login":
			fmt.Fprint(w, `<form method="post" action="/session"><input id="email" name="email"><input id="password" type="password" name="password"><button id="go">Sign in</button></form>`)
		case "/session":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "valid-1", Path: "/", Secure: true, HttpOnly: true})
			fmt.Fprint(w, `<script>localStorage.setItem('token','local-secret');location='/dashboard'</script>`)
		case "/report-data":
			// Deliberate server latency proves tab selection does not imply loaded content.
			timer := time.NewTimer(300 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
				fmt.Fprint(w, "ready")
			case <-r.Context().Done():
			}
		case "/idb-app":
			// A single-page app whose session lives only in IndexedDB: no cookie, no local storage.
			fmt.Fprint(w, `<body><script>
const req = indexedDB.open('auth', 1);
req.onupgradeneeded = () => req.result.createObjectStore('kv');
req.onsuccess = () => {
  const store = req.result.transaction('kv', 'readwrite').objectStore('kv');
  if (location.hash === '#sign-in') store.put('idb-token', 'token');
  store.get('token').onsuccess = (event) => {
    if (event.target.result) document.body.insertAdjacentHTML('beforeend', '<header><div data-testid="account">acme-demo</div></header><div data-testid="ready">Ready</div>');
    else location = '/login';
  };
};
</script></body>`)
		case "/challenge":
			fmt.Fprint(w, `<html><div id="captcha">Prove you are human</div></html>`)
		case "/dashboard", "/hydrating-account", "/signed-in-tabs", "/assets", "/probe", "/away-link", "/features", "/feature-reports", "/feature-shell", "/feature-shell-detail", "/feature-panel", "/feature-autonomous", "/member-list", "/below-fold":
			if !signed {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			if a.rotate.Load() {
				http.SetCookie(w, &http.Cookie{Name: "session", Value: "valid-2", Path: "/", Secure: true, HttpOnly: true})
			}
			if a.renew.Load() {
				http.SetCookie(w, &http.Cookie{Name: "session", Value: "valid-1", Path: "/", Secure: true, HttpOnly: true, Expires: time.Now().Add(time.Hour).UTC()})
			}
			extra := ""
			switch r.URL.Path {
			case "/hydrating-account":
				extra = `<script>fetch('/report-data').then(()=>{document.querySelector('[data-testid=account]').id='hydrated-account'})</script>`
			case "/feature-shell", "/feature-shell-detail":
				extra = `<h1>Reports</h1><nav><a href="/feature-shell-detail">Detailed report</a></nav>`
			case "/features":
				extra = `<h1>Product overview</h1><nav><a href="/feature-reports">Reports</a><a href="/logout">Sign out</a><a href="/feature-reports?token=private">Private link</a><a href="https://other.example.test/">External</a></nav><h2 data-testid="secret">Hidden private heading</h2><h2>Nested <span data-testid="secret">private heading</span></h2><form><h2>Private form</h2><input value="secret-value"></form>`
			case "/feature-reports":
				extra = `<h1>Reports</h1><nav><a href="/features">Overview</a></nav><button id="detail-tab" role="tab" aria-selected="false" onclick="this.setAttribute('aria-selected','true');document.body.setAttribute('aria-busy','true');fetch('/report-data').then(r=>r.text()).then(()=>{document.querySelector('#report-detail').hidden=false;document.body.removeAttribute('aria-busy')})">Detailed report</button><div class="report-detail" hidden>Inactive duplicate marker</div><div class="report-detail" id="report-detail" style="margin-top:900px;background:#00ee00;height:80px" hidden><h2>Detailed report</h2><p>Verified feature state</p></div><button role="tab" id="repeat-tab" onclick="document.querySelector('h1').textContent+=' again'">Looping tab</button>`
			case "/below-fold":
				extra = `<div id="far" style="margin:1500px auto 700px;width:100px;height:50px;background:#0000ff"></div><span id="empty"></span>`
			case "/member-list":
				// The expected email shown everywhere but the signed-in account's own controls.
				extra = `<header><div hidden>demo@acme.test</div></header><main><table><tr><td>demo@acme.test</td></tr></table></main>` +
					`<section aria-label="Account members"><table data-testid="users-table"><tr><td>demo@acme.test</td></tr></table></section>` +
					`<div data-testid="account-card">demo@acme.test</div><aside><ul><li>demo@acme.test</li></ul></aside>` +
					`<nav><div role="listbox"><div role="option">demo@acme.test</div></div></nav>`
			case "/feature-panel":
				// One control per exclusion, each opening something so only its own rule refuses it.
				extra = `<h1>Reports</h1><button id="export" aria-haspopup="dialog" onclick="document.querySelector('#export-panel').hidden=false">Export</button>` +
					`<button aria-haspopup="dialog" onclick="fetch('/delete')">Delete report</button><button>Plain button</button>` +
					`<button type="submit" aria-haspopup="dialog">Continue</button><form><button aria-expanded="false">Next</button></form><button form="elsewhere" aria-haspopup="menu">Go</button>` +
					`<button role="switch" aria-expanded="false">Dark mode</button><button aria-pressed="false" aria-haspopup="menu">Pinned</button>` +
					`<table><tr><td><button aria-expanded="false">Expand row</button></td></tr></table><button aria-haspopup="menu">ACME-DEMO menu</button><button aria-expanded="true">Filters</button><details open><summary>Advanced</summary>More options</details>` +
					// Open controls the model may not read: one naming the account, one in a form, one in a table.
					`<button aria-expanded="true">ACME-DEMO account</button><form><button aria-expanded="true">Form filters</button></form><table><tr><td><button aria-expanded="true">Row details</button></td></tr></table>` +
					`<button id="relabel" aria-haspopup="dialog" onclick="fetch('/delete')">Details</button>` +
					`<div id="export-panel" class="export-panel" role="dialog" hidden style="background:#00ee00;width:300px;height:120px"><h2>Export as CSV</h2></div>`
			case "/signed-in-tabs":
				extra = `<button id="plain">not a tab</button><button id="tab" role="tab" onclick="document.body.insertAdjacentHTML('beforeend','<div id=tabbed></div>')">Reports</button>`
			case "/feature-autonomous":
				cohorts := "Weekly Cohorts"
				if a.cohortsRenamed.Load() {
					cohorts = "Weekly retention"
				}
				extra = `<main><h1>Analytics</h1>` +
					`<button role="tab" aria-selected="true" id="tab-overview">Overview</button>` +
					`<button role="tab" aria-selected="false" id="tab-cohorts" onclick="this.setAttribute('aria-selected','true');document.querySelector('#tab-overview').setAttribute('aria-selected','false');document.querySelector('#cohorts-panel').hidden=false">` + cohorts + `</button>` +
					`<input id="cohort-filter" type="search" aria-label="Filter cohorts" placeholder="Filter cohorts…" oninput="document.querySelector('#filter-out').textContent='Matching: '+this.value">` +
					`<input id="sensitive-search" type="search" aria-label="Search" placeholder="Enter API key or email">` +
					`<button role="combobox" aria-haspopup="listbox" id="region-combo">Region</button>` +
					`<button aria-label="Delete report" onclick="fetch('/delete')">×</button>` +
					`<div id="cohorts-panel" hidden><h2>Cohort Heatmap</h2><div id="filter-out">Matching: all</div><span data-private="true">ceo@globex.test</span></div>` +
					`<div id="below-fold-attr" style="margin-top:950px;height:120px"><h2>Release Attribution</h2></div></main>`
			case "/assets":
				extra = fmt.Sprintf(`<img src="https://other.example.test:%s/pixel.png"><iframe src="https://other.example.test:%s/frame"></iframe>
<script>alert('blocking dialog');window.open('https://other.example.test:'+location.port+'/popup');fetch('https://other.example.test:%s/fetch').catch(()=>{});try{new WebSocket('wss://app.example.test:%s/socket')}catch(e){};try{new Worker('data:text/javascript,new WebSocket("wss://app.example.test:'+location.port+'/worker-socket")')}catch(e){};fetch('/mutate',{method:'POST'}).catch(()=>{});fetch('/graphql',{method:'POST'}).catch(()=>{})</script>`, a.port, a.port, a.port, a.port)
			}
			fmt.Fprintf(w, `<body style="background:#fff"><script>if(!localStorage.getItem('token'))location='/login'</script><header><div data-testid="account">%s</div></header><div data-testid="ready">Ready</div>
<div data-testid="secret" style="position:absolute;left:100px;top:100px;width:200px;height:100px;background:#0f0">private@acme.test</div><meta name="build" content="%s">%s</body>`, a.account.Load(), a.commit.Load(), extra)
		case "/api/version":
			fmt.Fprintf(w, `{"commit":%q}`, a.commit.Load())
		case "/leave":
			http.Redirect(w, r, fmt.Sprintf("https://other.example.test:%s/landing", a.port), http.StatusFound)
		default:
			fmt.Fprint(w, "<html>ok</html>")
		}
	}))
	t.Cleanup(a.server.Close)
	_, a.port, _ = net.SplitHostPort(a.server.Listener.Addr().String())
	return a
}

func (a *protectedApp) target() Target {
	return Target{Origin: "https://app.example.test:" + a.port, Hosts: []string{"app.example.test"}, ProtectedPath: "/dashboard", IdentitySelector: "[data-testid=account]", ExpectedAccount: "acme-demo"}
}

// localBrowser launches a separate Chrome process, the way each provider
// session is a separate browser; test hosts resolve to the local app.
func localBrowser(t *testing.T) *rod.Browser {
	t.Helper()
	bin := os.Getenv("CAPTURE_TEST_CHROME")
	if bin == "" {
		bin, _ = launcher.LookPath()
	}
	if bin == "" {
		t.Skip("no Chrome: set CAPTURE_TEST_CHROME")
	}
	l := launcher.New().Bin(bin).Headless(true).Leakless(false).Set("ignore-certificate-errors").
		Set("host-resolver-rules", "MAP app.example.test 127.0.0.1, MAP other.example.test 127.0.0.1")
	control, err := l.Launch()
	if err != nil {
		t.Fatal(err)
	}
	browser := rod.New().ControlURL(control).NoDefaultDevice()
	if err := browser.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = browser.Close(); l.Kill(); l.Cleanup() })
	return browser
}

// signIn plays the person in Live View, then exports what they left behind.
func signIn(t *testing.T, a *protectedApp) *State {
	t.Helper()
	return signInAs(t, a.target())
}

// signInAs signs in the way signIn does, then exports through target's identity check.
func signInAs(t *testing.T, target Target) *State {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	browser := localBrowser(t)
	if err := OpenLogin(ctx, browser, target); err != nil {
		t.Fatal(err)
	}
	pages, err := browser.Pages()
	if err != nil || len(pages) == 0 {
		t.Fatalf("pages=%d err=%v", len(pages), err)
	}
	page := pages.First().Context(ctx)
	if err := page.WaitLoad(); err != nil {
		t.Fatal(err)
	}
	form, err := page.Element("#email")
	if err != nil {
		t.Fatal(err)
	}
	_ = form.Input("demo@acme.test")
	// Submit after the call returns: a CDP call still waiting when the page
	// navigates fails with "Inspected target navigated or closed".
	if _, err := page.Eval(`() => { setTimeout(() => document.querySelector('form').submit()) }`); err != nil {
		t.Fatal(err)
	}
	// The submit and /session's own redirect each navigate; a search that
	// overlaps one fails the same way, so look again until the context ends.
	for {
		_, err := page.Element("[data-testid=ready]")
		if err == nil {
			break
		}
		if !errors.Is(err, &cdp.Error{Code: -32000, Message: "Inspected target navigated or closed"}) {
			t.Fatal(err)
		}
	}
	state, err := ExportConnected(ctx, browser, target)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func failed(t *testing.T, err error, want Code) {
	t.Helper()
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != want {
		t.Fatalf("err=%v, want %s", err, want)
	}
}

func TestExportConnectedChecksTheLiveAccountBeforeSaving(t *testing.T) {
	a := newProtectedApp(t)
	b := localBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	target := a.target()
	if err := OpenLogin(ctx, b, target); err != nil {
		t.Fatal(err)
	}
	pages, err := b.Pages()
	if err != nil {
		t.Fatal(err)
	}
	page := pages.First().Context(ctx)
	if err := page.WaitLoad(); err != nil {
		t.Fatal(err)
	}
	// A cookie's presence does not establish a completed sign-in.
	if err := b.SetCookies([]*proto.NetworkCookieParam{{Name: "preauth", Value: "pending", Domain: "app.example.test"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportConnected(ctx, b, target); err == nil {
		t.Fatal("login page was exported as signed in")
	} else {
		failed(t, err, NeedsAuth)
	}
	if err := page.Navigate(target.Origin + "/session"); err != nil {
		t.Fatal(err)
	}
	live := &scope{page: page}
	if err := live.waitFor(ctx, target.IdentitySelector, 10*time.Second, target.ProtectedPath, NeedsAuth); err != nil {
		t.Fatal(err)
	}
	wrong := target
	wrong.ExpectedAccount = "another-account"
	if _, err := ExportConnected(ctx, b, wrong); err == nil {
		t.Fatal("wrong live account was exported")
	} else {
		failed(t, err, WrongAccount)
	}
	// The account marker belongs to the configured path, not every app page.
	if err := page.Navigate(target.Origin + "/landing"); err != nil {
		t.Fatal(err)
	}
	if err := page.WaitLoad(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{target.ProtectedPath, "/hydrating-account", "/assets"} {
		probeTarget := target
		probeTarget.ProtectedPath = path
		if path == "/hydrating-account" {
			probeTarget.IdentitySelector = "#hydrated-account"
		}
		state, err := ExportConnected(ctx, b, probeTarget)
		if err != nil || len(state.Cookies) == 0 || len(state.LocalStorage) == 0 {
			t.Fatalf("protected path %s not verified from landing page: %v", path, err)
		}
		info, err := page.Info()
		if err != nil || info.URL != target.Origin+"/landing" {
			t.Fatalf("original tab moved: %v", err)
		}
		after, err := b.Pages()
		if err != nil || len(after) != len(pages) {
			t.Fatalf("verification tab was not closed: %v", err)
		}
	}
	if a.count("POST /mutate") != 0 || a.count("POST /graphql") != 0 || a.count("other.example.test") != 0 || a.count("websocket") != 0 {
		t.Fatal("live verification escaped capture policy")
	}
	// Keep an old sign-in tab open while another application tab has the account.
	if err := page.Navigate(target.Origin + "/login"); err != nil {
		t.Fatal(err)
	}
	second, err := b.Page(proto.TargetCreateTarget{URL: target.Origin + target.ProtectedPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Context(ctx).WaitLoad(); err != nil {
		t.Fatal(err)
	}
	state, err := ExportConnected(ctx, b, target)
	if err != nil || len(state.Cookies) == 0 || len(state.LocalStorage) == 0 {
		t.Fatalf("signed-in tab not exported: %v", err)
	}
	if err := (proto.StorageClearCookies{}).Call(b); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Eval(`() => localStorage.clear()`); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportConnected(ctx, b, target); err == nil {
		t.Fatal("unportable state accepted")
	} else {
		failed(t, err, SessionRestoreFailed)
	}
}

func TestRealBrowserNavigatesObservedFeature(t *testing.T) {
	a := newProtectedApp(t)
	state := signIn(t, a)
	b := localBrowser(t)
	recipe := validRecipe()
	recipe.Steps = []Step{{Kind: StepNavigate, Path: "/features"}}
	recipe.Markers = []string{".report-detail"}
	recipe.Masks = []string{"[data-testid=secret]"}
	recipe.Navigation = &Navigation{Objective: "Show the detailed report", MaxSteps: 3, CreditLimit: 5}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	calls := 0
	next := func(_ context.Context, view NavigationObservation) (NavigationChoice, error) {
		calls++
		for _, heading := range view.Headings {
			if strings.Contains(strings.ToLower(heading), "private") || strings.Contains(heading, "secret-value") || strings.Contains(heading, "acme-demo") {
				t.Fatal("private content reached the navigation model")
			}
		}
		for _, control := range view.Controls {
			if strings.Contains(control.Label, "Private") || control.Label == "Sign out" || control.Label == "External" {
				t.Fatal("unsafe navigation was offered")
			}
		}
		if view.Ready {
			if !slices.Equal(view.Current, []string{"Detailed report"}) {
				t.Fatalf("current=%q", view.Current)
			}
			id := -1
			return NavigationChoice{Action: "capture", ControlID: &id}, nil
		}
		wanted := "Reports"
		if view.Path == "/feature-reports" {
			wanted = "Detailed report"
		}
		for _, control := range view.Controls {
			if control.Label == wanted {
				return NavigationChoice{Action: "select", ControlID: &control.ID}, nil
			}
		}
		t.Fatalf("feature navigation control missing: %q", wanted)
		return NavigationChoice{}, nil
	}
	result, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: recipe, State: state, NextNavigation: next})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(result.NavigationActions) != 3 || result.SourcePath != "/feature-reports" || len(result.Image) == 0 {
		t.Fatalf("calls=%d actions=%v path=%q image=%d", calls, result.NavigationActions, result.SourcePath, len(result.Image))
	}
	picture, _, err := image.Decode(bytes.NewReader(result.Image))
	if err != nil {
		t.Fatal(err)
	}
	featurePixels := 0
	for y := picture.Bounds().Min.Y; y < picture.Bounds().Max.Y; y++ {
		for x := picture.Bounds().Min.X; x < picture.Bounds().Max.X; x++ {
			r, g, b, _ := picture.At(x, y).RGBA()
			if r == 0 && g == 0xeeee && b == 0 {
				featurePixels++
			}
		}
	}
	if featurePixels < 10_000 {
		t.Fatalf("target feature is not framed in screenshot: %d pixels", featurePixels)
	}
	for _, path := range []string{"GET /logout", "GET /private"} {
		if a.count(path) != 0 {
			t.Fatalf("unsafe request: %s", path)
		}
	}

	t.Run("revision precedes model", func(t *testing.T) {
		before := calls
		revisionRecipe := recipe
		revisionRecipe.Version = &VersionCheck{Path: "/api/version"}
		a.commit.Store("ffffffffffffffff")
		image, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: revisionRecipe, State: state, ExpectedRevision: "abcdef1234567890", NextNavigation: next})
		a.commit.Store("abcdef1234567890")
		failed(t, err, WaitingForDeployment)
		if image != nil || calls != before {
			t.Fatal("old deployment ran navigation or returned an image")
		}
	})

	t.Run("same shell on another route", func(t *testing.T) {
		routeRecipe := recipe
		routeRecipe.Steps = []Step{{Kind: StepNavigate, Path: "/feature-shell"}}
		routeRecipe.Markers = []string{"[data-testid=ready]"}
		result, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: routeRecipe, State: state, NextNavigation: func(_ context.Context, view NavigationObservation) (NavigationChoice, error) {
			if view.Path == "/feature-shell-detail" {
				return NavigationChoice{Action: "capture", ControlID: new(int(-1))}, nil
			}
			for _, control := range view.Controls {
				if control.Path == "/feature-shell-detail" {
					return NavigationChoice{Action: "select", ControlID: &control.ID}, nil
				}
			}
			t.Fatal("detail route was not offered")
			return NavigationChoice{}, nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		if result.SourcePath != "/feature-shell-detail" || len(result.Image) == 0 || len(result.NavigationActions) != 2 {
			t.Fatal("route change did not produce an attributed capture")
		}
	})

	for name, test := range map[string]struct {
		choice NavigationChoice
		code   Code
	}{
		"invented control": {NavigationChoice{Action: "select", ControlID: new(int(999))}, NavigationInvalid},
		"missing control":  {NavigationChoice{Action: "select"}, NavigationInvalid},
		"false success":    {NavigationChoice{Action: "capture", ControlID: new(int(-1))}, NavigationInvalid},
		"script":           {NavigationChoice{Action: "evaluate", ControlID: new(int(0))}, NavigationInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			image, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: recipe, State: state, NextNavigation: func(context.Context, NavigationObservation) (NavigationChoice, error) { return test.choice, nil }})
			failed(t, err, test.code)
			if image != nil {
				t.Fatal("failed navigation returned an image")
			}
		})
	}
	t.Run("loop", func(t *testing.T) {
		recipe.Steps[0].Path = "/feature-reports"
		_, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: recipe, State: state, NextNavigation: func(_ context.Context, view NavigationObservation) (NavigationChoice, error) {
			for _, control := range view.Controls {
				if control.Label == "Looping tab" {
					return NavigationChoice{Action: "select", ControlID: &control.ID}, nil
				}
			}
			return NavigationChoice{}, nil
		}})
		failed(t, err, NavigationLimit)
	})
}

// AI navigation may press a button that opens a panel, never one that names a
// risky action, submits, or sits in a form.
func TestRealBrowserPressesOnlySafeButtons(t *testing.T) {
	a := newProtectedApp(t)
	state := signIn(t, a)
	b := localBrowser(t)
	recipe := validRecipe()
	recipe.Steps = []Step{{Kind: StepNavigate, Path: "/feature-panel"}}
	recipe.Markers = []string{".export-panel"}
	recipe.Navigation = &Navigation{Objective: "Show the CSV export dialog", MaxSteps: 2, CreditLimit: 5}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	offered := []string{}
	result, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: recipe, State: state, NextNavigation: func(_ context.Context, view NavigationObservation) (NavigationChoice, error) {
		if view.Ready {
			return NavigationChoice{Action: "capture", ControlID: new(int(-1))}, nil
		}
		if !slices.Equal(view.Current, []string{"Filters", "Advanced"}) {
			t.Fatalf("current=%q", view.Current)
		}
		for _, control := range view.Controls {
			if control.Kind == "button" {
				offered = append(offered, control.Label)
			}
		}
		for _, control := range view.Controls {
			if control.Label == "Export" && control.Kind == "button" {
				return NavigationChoice{Action: "select", ControlID: &control.ID}, nil
			}
		}
		t.Fatalf("the export button was not offered: %+v", view.Controls)
		return NavigationChoice{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(offered, []string{"Export", "Details"}) {
		t.Fatalf("offered buttons=%q", offered)
	}
	if len(result.NavigationActions) != 2 || result.NavigationActions[0].Kind != "button" || result.SourcePath != "/feature-panel" || len(result.Image) == 0 || result.Focus == nil {
		t.Fatalf("result=%+v", result.NavigationActions)
	}

	t.Run("relabelled before the press", func(t *testing.T) {
		_, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: recipe, State: state, NextNavigation: func(ctx context.Context, view NavigationObservation) (NavigationChoice, error) {
			for _, control := range view.Controls {
				if control.Label == "Details" {
					// The page renames the control while the model is choosing.
					if _, err := b.MustPages().First().Context(ctx).Eval(`() => { document.querySelector('#relabel').textContent = 'Delete everything' }`); err != nil {
						t.Fatal(err)
					}
					return NavigationChoice{Action: "select", ControlID: &control.ID}, nil
				}
			}
			t.Fatal("details was not offered")
			return NavigationChoice{}, nil
		}})
		failed(t, err, NavigationInvalid)
	})
	t.Run("a recipe that allows a write navigates by links only", func(t *testing.T) {
		writable := recipe
		writable.AllowedPostPaths = []string{"/graphql"}
		_, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: writable, State: state, NextNavigation: func(_ context.Context, view NavigationObservation) (NavigationChoice, error) {
			for _, control := range view.Controls {
				if control.Kind == "button" {
					t.Fatalf("a button was offered beside a write path: %+v", control)
				}
			}
			return NavigationChoice{Action: "stop", ControlID: new(int(-1))}, nil
		}})
		failed(t, err, NavigationFailed)
	})
	if a.count("GET /delete") != 0 {
		t.Fatal("a risky button was pressed")
	}
}

// A double-scale crop is the first marker and its margin, twice as sharp, and
// the focus box says where the marker sat in the viewport.
func TestRealBrowserCropsTheMarkerAtDoubleScale(t *testing.T) {
	a := newProtectedApp(t)
	state := signIn(t, a)
	b := localBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	recipe := validRecipe()
	recipe.Markers = []string{"[data-testid=secret]"}
	recipe.Viewport.Scale = 2
	whole, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: recipe, State: state})
	if err != nil {
		t.Fatal(err)
	}
	if whole.Width != 1600 || whole.Height != 1200 {
		t.Fatalf("double scale=%dx%d", whole.Width, whole.Height)
	}
	if f := whole.Focus; f == nil || math.Abs(f.X-100.0/800) > 0.01 || math.Abs(f.Y-100.0/600) > 0.01 || math.Abs(f.W-200.0/800) > 0.01 || math.Abs(f.H-100.0/600) > 0.01 {
		t.Fatalf("focus=%+v", whole.Focus)
	}
	recipe.Crop = CropMarker
	cropped, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: recipe, State: state})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(float64(cropped.Width)-2*(200+2*cropMargin)) > 2 || math.Abs(float64(cropped.Height)-2*(100+2*cropMargin)) > 2 {
		t.Fatalf("crop=%dx%d", cropped.Width, cropped.Height)
	}
	if r, g, bl := centre(t, cropped.Image); r != 0 || g < 0xee00 || bl != 0 {
		t.Fatalf("the crop does not show its marker: %x %x %x", r, g, bl)
	}
	// Below the fold at scale 1: the crop scrolls to the marker and clips it there.
	far := validRecipe()
	far.Steps, far.Markers, far.Crop = []Step{{Kind: StepNavigate, Path: "/below-fold"}}, []string{"#far"}, CropMarker
	below, err := Run(ctx, b, RunInput{Target: a.target(), Recipe: far, State: state})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(float64(below.Width)-(100+2*cropMargin)) > 2 || math.Abs(float64(below.Height)-(50+2*cropMargin)) > 2 {
		t.Fatalf("below the fold=%dx%d", below.Width, below.Height)
	}
	if r, g, bl := centre(t, below.Image); r != 0 || g != 0 || bl < 0xee00 {
		t.Fatalf("the crop missed the scrolled marker: %x %x %x", r, g, bl)
	}
	// A marker with no area cannot be cropped to.
	far.Markers = []string{"#empty"}
	_, err = Run(ctx, b, RunInput{Target: a.target(), Recipe: far, State: state})
	failed(t, err, MarkerMissing)
}

// centre reads the middle pixel of a PNG.
func centre(t *testing.T, data []byte) (r, g, b uint32) {
	t.Helper()
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	bounds := picture.Bounds()
	r, g, b, _ = picture.At(bounds.Dx()/2, bounds.Dy()/2).RGBA()
	return r, g, b
}

// Without a selector the account is proven by its email in the page's header
// or navigation. Under another sign-in, the email in a members table, an
// account-members section, a sidebar or a hidden switcher proves nothing.
func TestRealBrowserProvesTheAccountWithoutASelector(t *testing.T) {
	a := newProtectedApp(t)
	// Shown in another letter case: an email matches regardless.
	a.account.Store("Demo@Acme.test")
	target := a.target()
	target.IdentitySelector, target.ExpectedAccount = "", "demo@acme.test"
	state := signInAs(t, target)
	b := localBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := Verify(ctx, b, target, state); err != nil {
		t.Fatalf("header account not proven: %v", err)
	}
	listed := validRecipe()
	listed.Steps = []Step{{Kind: StepNavigate, Path: "/member-list"}}
	if result, err := Run(ctx, b, RunInput{Target: target, Recipe: listed, State: state}); err != nil || len(result.Image) == 0 {
		t.Fatalf("the right account on the members page: %v", err)
	}
	a.account.Store("someone@else.test")
	_, err := Run(ctx, b, RunInput{Target: target, Recipe: listed, State: state})
	failed(t, err, NeedsAuth)
}

// IndexedDB-only sessions (used by Firebase Auth, Amplify, and MSAL) are
// exported with origin scoping and restored deterministically before navigation.
func TestRealBrowserExportsAndRestoresIndexedDBOnlySession(t *testing.T) {
	a := newProtectedApp(t)
	b := localBrowser(t)
	target := a.target()
	target.ProtectedPath = "/idb-app"
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	page, err := b.Page(proto.TargetCreateTarget{URL: target.Origin + "/idb-app#sign-in"})
	if err != nil {
		t.Fatal(err)
	}
	if err := page.Context(ctx).WaitElementsMoreThan("[data-testid=account]", 0); err != nil {
		t.Fatalf("the app did not sign in: %v", err)
	}
	state, err := ExportConnected(ctx, b, target)
	if err != nil {
		t.Fatalf("expected IndexedDB export to succeed: %v", err)
	}
	if len(state.IndexedDB) == 0 {
		t.Fatalf("expected IndexedDB snapshot to be populated, got %+v", state)
	}
	if err := Verify(ctx, b, target, state); err != nil {
		raw, _ := json.Marshal(state.IndexedDB)
		t.Fatalf("expected Verify with IndexedDB-only state to succeed: %v (exported=%s)", err, string(raw))
	}
}

func TestRealBrowserFreshSessionCapture(t *testing.T) {
	a := newProtectedApp(t)
	state := signIn(t, a)
	if len(state.Cookies) != 1 || state.Cookies[0].Value != "valid-1" || state.LocalStorage[a.target().Origin]["token"] != "local-secret" {
		t.Fatalf("exported cookies=%d storage=%v", len(state.Cookies), state.LocalStorage)
	}
	// Browser A is gone. A different process restores the state and reaches the
	// protected page as the expected account.
	browser := localBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	target := a.target()
	if err := Verify(ctx, browser, target, state); err != nil {
		t.Fatalf("restore in a fresh browser: %v", err)
	}
	recipe := validRecipe()
	recipe.Masks = []string{"[data-testid=secret]"}
	recipe.Version = &VersionCheck{Path: "/api/version"}
	result, err := Run(ctx, browser, RunInput{Target: target, Recipe: recipe, State: state, ExpectedRevision: "abcdef1234567890"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ObservedRevision != "abcdef1234567890" || result.Width != 800 || result.Height != 600 {
		t.Fatalf("result=%+v", result)
	}
	decoded, _, err := image.Decode(bytes.NewReader(result.Image))
	if err != nil {
		t.Fatal(err)
	}
	// The private field was green; masked, it holds no green at all.
	for x := 100; x < 300; x += 20 {
		for y := 100; y < 200; y += 20 {
			if r, g, b, _ := decoded.At(x, y).RGBA(); r != 0 || g != 0 || b != 0 {
				t.Fatalf("mask leaked at %d,%d: %d %d %d", x, y, r, g, b)
			}
		}
	}
	if r, g, b, _ := decoded.At(700, 500).RGBA(); r == 0 && g == 0 && b == 0 {
		t.Fatal("the screenshot is blank")
	}
	// A DOM build marker proves the version as well as an endpoint.
	recipe.Version = &VersionCheck{Selector: "meta[name=build]"}
	if result, err := Run(ctx, browser, RunInput{Target: target, Recipe: recipe, State: state, ExpectedRevision: "abcdef1234567890"}); err != nil || result.ObservedRevision == "" {
		t.Fatalf("dom proof: %+v %v", result, err)
	}
	// Each run is isolated: the same browser with no state is signed out.
	if err := Verify(ctx, browser, target, nil); err == nil {
		t.Fatal("a fresh context inherited another run's session")
	} else {
		failed(t, err, NeedsAuth)
	}
	// The app rotates its session token: the run hands back the new state.
	a.rotate.Store(true)
	rotated, err := Run(ctx, browser, RunInput{Target: target, Recipe: validRecipe(), State: state})
	if err != nil {
		t.Fatal(err)
	}
	if rotated.State == nil || rotated.State.Same(state) {
		t.Fatalf("rotated state=%+v", rotated.State)
	}
	found := false
	for _, cookie := range rotated.State.Cookies {
		found = found || cookie.Value == "valid-2"
	}
	if !found {
		t.Fatal("the rotated token was not exported")
	}
	a.rotate.Store(false)
	// Unchanged credentials write no new revision.
	if again, err := Run(ctx, browser, RunInput{Target: target, Recipe: validRecipe(), State: rotated.State}); err != nil || again.State != nil {
		t.Fatalf("state=%+v err=%v", again, err)
	}
}

func TestRealBrowserPreservesRenewedCookieExpiry(t *testing.T) {
	a := newProtectedApp(t)
	state := signIn(t, a)
	browser := localBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	a.renew.Store(true)
	result, err := Run(ctx, browser, RunInput{Target: a.target(), Recipe: validRecipe(), State: state})
	if err != nil {
		t.Fatal(err)
	}
	if result.State == nil || len(result.State.Cookies) != 1 {
		t.Fatal("the refreshed cookie expiry was discarded")
	}
	if result.State.Cookies[0].Value != state.Cookies[0].Value || float64(result.State.Cookies[0].Expires) <= float64(time.Now().Unix()) {
		t.Fatal("the same token must retain its renewed expiry")
	}
	a.renew.Store(false)
	if err := Verify(ctx, localBrowser(t), a.target(), result.State); err != nil {
		t.Fatalf("renewed session could not be restored in a fresh browser: %v", err)
	}
}

func TestRealBrowserRefusesWhatItCannotClaim(t *testing.T) {
	a := newProtectedApp(t)
	state := signIn(t, a)
	browser := localBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	target := a.target()
	run := func(change func(*Recipe), revision string) error {
		recipe := validRecipe()
		change(&recipe)
		_, err := Run(ctx, browser, RunInput{Target: target, Recipe: recipe, State: state, ExpectedRevision: revision})
		return err
	}
	// Version proof: another commit waits; no report is unverified; no check at all is refused.
	version := func(r *Recipe) { r.Version = &VersionCheck{Path: "/api/version"} }
	failed(t, run(version, "1111111111111111"), WaitingForDeployment)
	failed(t, run(func(r *Recipe) { r.Version = &VersionCheck{Path: "/nothing"} }, "abcdef1234567890"), DeploymentUnverified)
	failed(t, run(func(*Recipe) {}, "abcdef1234567890"), DeploymentUnverified)
	// The screen itself.
	failed(t, run(func(r *Recipe) {
		r.Markers = []string{"#never"}
		r.Steps = append(r.Steps, Step{Kind: StepWaitFor, Selector: "#never", TimeoutMs: 400})
	}, ""), MarkerMissing)
	failed(t, run(func(r *Recipe) { r.Forbidden = []string{"[data-testid=ready]"} }, ""), ForbiddenView)
	failed(t, run(func(r *Recipe) { r.Masks = []string{"#moved-away"} }, ""), MaskMissing)
	// Only a declared tab can be clicked, and it works.
	failed(t, run(func(r *Recipe) {
		r.Steps = []Step{{Kind: StepNavigate, Path: "/signed-in-tabs"}, {Kind: StepSelectTab, Selector: "#plain"}}
	}, ""), RecipeInvalid)
	if err := run(func(r *Recipe) {
		r.Steps = []Step{{Kind: StepNavigate, Path: "/signed-in-tabs"}, {Kind: StepSelectTab, Selector: "#tab"}, {Kind: StepWaitFor, Selector: "#tabbed"}}
	}, ""); err != nil {
		t.Fatalf("tab: %v", err)
	}
	// The wrong account in the same session.
	a.account.Store("someone-else")
	failed(t, run(func(*Recipe) {}, ""), WrongAccount)
	a.account.Store("acme-demo")
	// An MFA or CAPTCHA screen shows no account: only a person can get past it.
	challenged := target
	challenged.ProtectedPath = "/challenge"
	failed(t, Verify(ctx, browser, challenged, state), NeedsAuth)
	// An expired session lands on the login page: never a screenshot of it.
	a.expired.Store(true)
	failed(t, run(func(*Recipe) {}, ""), NeedsAuth)
	failed(t, Verify(ctx, browser, target, state), NeedsAuth)
	a.expired.Store(false)
}

func TestRealBrowserStaysOnApprovedHosts(t *testing.T) {
	a := newProtectedApp(t)
	state := signIn(t, a)
	browser := localBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	target := a.target()
	recipe := validRecipe()
	recipe.Steps = []Step{{Kind: StepNavigate, Path: "/assets"}}
	recipe.AllowedPostPaths = []string{"/graphql"}
	result, err := Run(ctx, browser, RunInput{Target: target, Recipe: recipe, State: state})
	if err != nil {
		t.Fatal(err)
	}
	// Give the page's fire-and-forget requests time to fail or arrive.
	time.Sleep(500 * time.Millisecond)
	if result.RefusedRequests == 0 {
		t.Fatal("no request was refused")
	}
	if n := a.count("other.example.test"); n != 0 {
		t.Fatalf("an unapproved host was reached %d times", n)
	}
	if n := a.count("websocket"); n != 0 {
		t.Fatalf("a WebSocket connected %d times", n)
	}
	if n := a.count("POST /mutate"); n != 0 {
		t.Fatal("an unapproved POST reached the app")
	}
	if a.count("POST /graphql") != 1 {
		t.Fatalf("the approved read-only POST did not arrive: %d", a.count("POST /graphql"))
	}
	// A redirect off the approved hosts ends the run, and no auth state follows it.
	recipe = validRecipe()
	recipe.Steps = []Step{{Kind: StepNavigate, Path: "/leave"}}
	_, err = Run(ctx, browser, RunInput{Target: target, Recipe: recipe, State: state})
	failed(t, err, OriginRefused)
	if n := a.count("other.example.test"); n != 0 {
		t.Fatalf("a redirect reached an unapproved host %d times", n)
	}
	// DNS rebinding: an approved name that answers from a private address. Here
	// the test's resolver maps the app's name to loopback, as a rebinding would.
	addressAllowed = publicnet.IsPublic
	t.Cleanup(func() { addressAllowed = func(netip.Addr) bool { return true } })
	_, err = Run(ctx, browser, RunInput{Target: target, Recipe: validRecipe(), State: state})
	failed(t, err, OriginRefused)
	failed(t, Verify(ctx, browser, target, state), OriginRefused)
	addressAllowed = func(netip.Addr) bool { return true }
	// Exported state keeps only approved hosts' cookies.
	if cookieApproved("idp.example.org", target.Hosts) || !cookieApproved(".app.example.test", target.Hosts) {
		t.Fatal("cookie host policy")
	}
	// A parent-domain cookie is sent to the approved host, so it is part of the session.
	if !cookieApproved(".example.test", target.Hosts) || cookieApproved(".other.test", target.Hosts) || cookieApproved("ple.test", target.Hosts) {
		t.Fatal("parent domain cookie policy")
	}
}

// A frame that is not a JSON object must not reach rod, whose client panics on
// it. Browser Run really does send such frames.
func TestSocketPassesOnlyJSONObjectsToRod(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for _, frame := range []string{"", "not json", "[1]", `{"partial":`, `{"id":1}`} {
			if err := conn.Write(r.Context(), websocket.MessageText, []byte(frame)); err != nil {
				return
			}
		}
		_, _, _ = conn.Read(r.Context())
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, strings.Replace(server.URL, "http://", "ws://", 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	got, err := (&socket{ctx: ctx, conn: conn}).Read()
	if err != nil || string(got) != `{"id":1}` {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

// A rejected token is an outage: retryable, with no text from the provider.
func TestProviderRefusalIsARetryableOutage(t *testing.T) {
	status := http.StatusUnauthorized
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"errors":[{"message":"secret provider detail"}]}`))
	}))
	defer server.Close()
	provider := &Cloudflare{Base: server.URL, Token: "dummy", HTTP: server.Client()}
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusBadGateway} {
		status = code
		_, err := provider.Allocate(context.Background(), []string{"app.example.com"}, time.Minute)
		var failure *Failure
		if !errors.As(err, &failure) || !failure.Retryable() || strings.Contains(err.Error(), "secret") {
			t.Errorf("%d: %v", code, err)
		}
	}
	status = http.StatusBadRequest
	if _, err := provider.Allocate(context.Background(), []string{"app.example.com"}, time.Minute); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("400: %v", err)
	}
	if _, err := provider.Allocate(context.Background(), nil, time.Minute); err == nil {
		t.Error("a session with no approved hosts was allocated")
	}
}

func TestNavigationPathAllowsSafeQueriesAndBlocksSecrets(t *testing.T) {
	origin := "https://app.example.com"
	for _, tc := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{"https://app.example.com/analytics?tab=cohorts&view=weekly", "/analytics?tab=cohorts&view=weekly", true},
		{"https://app.example.com/reports", "/reports", true},
		{"https://app.example.com/analytics?token=secret", "", false},
		{"https://app.example.com/analytics?access_token=abc", "", false},
		{"https://app.example.com/analytics?state=xyz", "", false},
		{"https://app.example.com/analytics?user=alice@example.com", "", false},
		{"https://app.example.com/analytics?q=" + strings.Repeat("a", 65), "", false},
		{"https://app.example.com/analytics?a=1&b=2&c=3&d=4&e=5&f=6&g=7", "", false},
		{"https://app.example.com/analytics#section", "", false},
		{"https://app.example.com/logout?next=/", "", false},
		{"https://evil.example.com/analytics?tab=cohorts", "", false},
	} {
		got, ok := navigationPath(tc.raw, origin)
		if ok != tc.ok || got != tc.want {
			t.Errorf("navigationPath(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestStateMergePreviousAndBootstrapFilter(t *testing.T) {
	hosts := []string{"app.example.com", "api.example.com"}
	prev := &State{
		LocalStorage: map[string]map[string]string{
			"https://app.example.com": {"a": "old"},
			"https://api.example.com": {"b": "keep"},
			"https://evil.example":    {"c": "drop"},
		},
	}
	cur := &State{
		LocalStorage: map[string]map[string]string{
			"https://app.example.com": {"a": "new"},
		},
	}
	cur.MergePrevious(prev, hosts)
	if cur.LocalStorage["https://app.example.com"]["a"] != "new" {
		t.Fatalf("current origin overwritten: %+v", cur.LocalStorage)
	}
	if cur.LocalStorage["https://api.example.com"]["b"] != "keep" {
		t.Fatalf("sibling approved origin lost: %+v", cur.LocalStorage)
	}
	if _, exists := cur.LocalStorage["https://evil.example"]; exists {
		t.Fatal("unapproved origin leaked during MergePrevious")
	}

	target := Target{Origin: "https://app.example.com", Hosts: hosts, ProtectedPath: "/dashboard", ExpectedAccount: "demo@example.com"}
	filtered, err := FilterBootstrapState(&State{
		Cookies: []*proto.NetworkCookieParam{
			{Name: "session", Value: "ok", Domain: "app.example.com"},
			{Name: "idp", Value: "nope", Domain: "accounts.other.com"},
		},
		LocalStorage: map[string]map[string]string{
			"https://app.example.com": {"k": "v"},
			"https://evil.example":    {"x": "y"},
		},
	}, target)
	if err != nil {
		t.Fatalf("FilterBootstrapState: %v", err)
	}
	if len(filtered.Cookies) != 1 || filtered.Cookies[0].Name != "session" {
		t.Fatalf("unexpected cookies: %+v", filtered.Cookies)
	}
	if len(filtered.LocalStorage) != 1 || filtered.LocalStorage["https://app.example.com"]["k"] != "v" {
		t.Fatalf("unexpected localStorage: %+v", filtered.LocalStorage)
	}
	// Error & empty cases must fail with SessionRestoreFailed.
	for name, raw := range map[string]*State{
		"nil":           nil,
		"empty name":    {Cookies: []*proto.NetworkCookieParam{{Name: "", Value: "v", Domain: "app.example.com"}}},
		"http storage":  {LocalStorage: map[string]map[string]string{"http://app.example.com": {"k": "v"}}},
		"all untrusted": {Cookies: []*proto.NetworkCookieParam{{Name: "s", Value: "v", Domain: "evil.example"}}},
	} {
		var failure *Failure
		if _, err := FilterBootstrapState(raw, target); !errors.As(err, &failure) || failure.Code != SessionRestoreFailed {
			t.Errorf("%s: got %v, want %s", name, err, SessionRestoreFailed)
		}
	}
}

type browserRoundTripFunc func(*http.Request) (*http.Response, error)

func (f browserRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPhase3RecipeValidationSearchValueAndAgentRunner(t *testing.T) {
	r := validRecipe()
	r.SequenceShots = MaxSequenceShots
	r.Navigation = &Navigation{Objective: "Find cohorts", MaxSteps: 3, CreditLimit: 5, UseVision: true, AllowSearchFill: true}
	if err := r.Validate(); err != nil {
		t.Fatalf("valid phase3 recipe failed: %v", err)
	}
	r.SequenceShots = MaxSequenceShots + 1
	if err := r.Validate(); err == nil {
		t.Fatal("expected error for sequenceShots > MaxSequenceShots")
	}
	r.SequenceShots = -1
	if err := r.Validate(); err == nil {
		t.Fatal("expected error for negative sequenceShots")
	}

	// validSearchValue blocks empty, oversized, control chars, emails, and URLs.
	for _, good := range []string{"cohorts", "Q4 revenue", "invoice-2026"} {
		if _, ok := validSearchValue(good); !ok {
			t.Errorf("validSearchValue(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "   ", "alice@example.com", "https://evil.example", "http://127.0.0.1", "line1\nline2", strings.Repeat("x", 81)} {
		if _, ok := validSearchValue(bad); ok {
			t.Errorf("validSearchValue(%q) = true, want false", bad)
		}
	}

	// AgentRunnerFromEnvironment enforces HTTPS + token for non-loopback hosts.
	t.Setenv("PLATFORM_CAPTURE_AGENT_URL", "http://agent.example.com")
	t.Setenv("PLATFORM_CAPTURE_AGENT_TOKEN", "tok")
	if AgentRunnerFromEnvironment(nil) != nil {
		t.Fatal("non-loopback http:// agent URL should be rejected")
	}
	t.Setenv("PLATFORM_CAPTURE_AGENT_URL", "https://agent.example.com")
	t.Setenv("PLATFORM_CAPTURE_AGENT_TOKEN", "")
	if AgentRunnerFromEnvironment(nil) != nil {
		t.Fatal("non-loopback https:// without token should be rejected")
	}
	t.Setenv("PLATFORM_CAPTURE_AGENT_TOKEN", "tok")
	if got := AgentRunnerFromEnvironment(nil); got == nil || got.AgentURL != "https://agent.example.com" {
		t.Fatalf("expected valid https agent runner, got %+v", got)
	}
	t.Setenv("PLATFORM_CAPTURE_AGENT_URL", "http://127.0.0.1:9000/")
	t.Setenv("PLATFORM_CAPTURE_AGENT_TOKEN", "")
	if got := AgentRunnerFromEnvironment(nil); got == nil || got.AgentURL != "http://127.0.0.1:9000" {
		t.Fatalf("expected valid loopback agent runner, got %+v", got)
	}

	// AgentRunner validates external PNGs + dimensions + actions + sequence + focus.
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 800, 600))); err != nil {
		t.Fatal(err)
	}
	b64PNG := base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	var sawAuth string
	var sawAccount string
	agentClient := &http.Client{Transport: browserRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		sawAuth = req.Header.Get("Authorization")
		var sent externalAgentRequest
		_ = json.NewDecoder(req.Body).Decode(&sent)
		sawAccount = sent.ExpectedAccount
		body, _ := json.Marshal(externalAgentResponse{
			ImageBase64:      b64PNG,
			SourcePath:       "/analytics",
			ObservedRevision: "abc123",
			Focus:            &Focus{X: 0.1, Y: 0.2, W: 0.5, H: 0.4},
			Sequence:         []externalAgentSequence{{ImageBase64: b64PNG}, {ImageBase64: "bad"}, {ImageBase64: b64PNG}, {ImageBase64: b64PNG}},
			NavigationActions: []NavigationAction{
				{Kind: "fill", Path: "/analytics"},
				{Kind: "evil", Path: "/analytics"},
				{Kind: "link", Path: "https://evil.example/steal"},
			},
		})
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{}}, nil
	})}
	navRecipe := validRecipe()
	navRecipe.SequenceShots = 3
	navRecipe.Version = &VersionCheck{Path: "/api/version"}
	navRecipe.Navigation = &Navigation{Objective: "Show analytics", MaxSteps: 3, CreditLimit: 5, UseVision: true}
	target := Target{Origin: "https://app.example.com", Hosts: []string{"app.example.com"}, ProtectedPath: "/dashboard", ExpectedAccount: "demo@example.com"}
	runner := &AgentRunner{AgentURL: "https://agent.internal", AgentToken: "secret-tok", HTTP: agentClient}
	// An initial learning attempt may never delegate proof to the sidecar.
	// With no provider configured the controller must fail closed.
	_, localErr := runner.Run(context.Background(), "sess-1", RunInput{Target: target, Recipe: navRecipe, LearnRoute: true, ExpectedRevision: "abc123"})
	failed(t, localErr, ProviderUnavailable)
	failed(t, runner.CloseForRuntime(context.Background(), RuntimeBrowserbase, "sess-1"), ProviderUnavailable)
	reserved := false
	res, err := runner.Run(context.Background(), "sess-1", RunInput{
		Target:             target,
		Recipe:             navRecipe,
		ExpectedRevision:   "abc123",
		ReserveExternalRun: func(context.Context) error { reserved = true; return nil },
	})
	if err != nil {
		t.Fatalf("AgentRunner valid response failed: %v", err)
	}
	if !reserved || sawAuth != "Bearer secret-tok" || sawAccount != "demo@example.com" || res.SourcePath != "/analytics" || res.Focus == nil || len(res.Sequence) != 2 || len(res.NavigationActions) != 1 {
		t.Fatalf("unexpected AgentRunner result: reserved=%v auth=%q acct=%q res=%+v", reserved, sawAuth, sawAccount, res)
	}

	// Mismatched ExpectedRevision returns WaitingForDeployment; missing Version returns DeploymentUnverified.
	if _, err := runner.Run(context.Background(), "sess-1", RunInput{
		Target:           target,
		Recipe:           navRecipe,
		ExpectedRevision: "different-sha",
	}); err == nil {
		t.Fatal("expected WaitingForDeployment on mismatched revision")
	} else {
		failed(t, err, WaitingForDeployment)
	}
	noVerRecipe := navRecipe
	noVerRecipe.Version = nil
	if _, err := runner.Run(context.Background(), "sess-1", RunInput{
		Target:           target,
		Recipe:           noVerRecipe,
		ExpectedRevision: "abc123",
	}); err == nil {
		t.Fatal("expected DeploymentUnverified when ExpectedRevision has no Recipe.Version")
	} else {
		failed(t, err, DeploymentUnverified)
	}

	// ReserveExternalRun failure blocks external sidecar call.
	if _, err := runner.Run(context.Background(), "sess-1", RunInput{
		Target:             target,
		Recipe:             navRecipe,
		ReserveExternalRun: func(context.Context) error { return &Failure{Code: NavigationBudget} },
	}); err == nil {
		t.Fatal("expected NavigationBudget from ReserveExternalRun")
	} else {
		failed(t, err, NavigationBudget)
	}

	// Cancelled parent context returns ProviderUnavailable instead of falling back.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runner.Run(canceledCtx, "sess-1", RunInput{Target: target, Recipe: navRecipe}); err == nil {
		t.Fatal("expected ProviderUnavailable on canceled ctx")
	} else {
		failed(t, err, ProviderUnavailable)
	}

	// Wrong-dimension PNG from agent must be rejected with ImageInvalid.
	var smallBuf bytes.Buffer
	_ = png.Encode(&smallBuf, image.NewRGBA(image.Rect(0, 0, 120, 80)))
	smallBody, _ := json.Marshal(externalAgentResponse{ImageBase64: base64.StdEncoding.EncodeToString(smallBuf.Bytes())})
	wrongDimRunner := &AgentRunner{AgentURL: "https://agent.internal", HTTP: &http.Client{Transport: browserRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(smallBody)), Header: http.Header{}}, nil
	})}}
	if _, err := wrongDimRunner.Run(context.Background(), "sess-1", RunInput{Target: target, Recipe: navRecipe}); err == nil {
		t.Fatal("expected ImageInvalid for wrong viewport dimensions")
	} else {
		failed(t, err, ImageInvalid)
	}

	// Invalid PNG bytes from agent must be rejected with ImageInvalid (never passed through).
	badClient := &http.Client{Transport: browserRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"imageBase64":"bm90LWEtcG5n"}`)), Header: http.Header{}}, nil
	})}
	badRunner := &AgentRunner{AgentURL: "https://agent.internal", HTTP: badClient}
	if _, err := badRunner.Run(context.Background(), "sess-1", RunInput{
		Target: target,
		Recipe: navRecipe,
	}); err == nil {
		t.Fatal("expected AgentRunner to reject invalid image bytes")
	} else {
		failed(t, err, ImageInvalid)
	}
}

// A local HTTPS app and fresh Chrome sessions exercise the same route over
// several deployments. Only the bounded model decisions are scripted.
func TestRealBrowserAnalyticsAcrossDeployments(t *testing.T) {
	app := newProtectedApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	input := RunInput{
		Target:           app.target(),
		State:            signIn(t, app),
		LearnRoute:       true,
		ExpectedRevision: "abcdef1234567890",
		Recipe: Recipe{
			SchemaVersion: RecipeSchemaVersion,
			Viewport:      Viewport{Width: 1024, Height: 700},
			Steps:         []Step{{Kind: StepNavigate, Path: "/feature-autonomous"}},
			Markers:       []string{"#cohorts-panel"},
			Masks:         []string{"[data-testid=secret]"},
			OptionalMasks: []string{"[data-private]"},
			Version:       &VersionCheck{Path: "/api/version"},
			Navigation:    &Navigation{Objective: "Show weekly cohort retention", MaxSteps: 2, CreditLimit: 4},
		},
	}
	// Run creates a new incognito context for each attempt.
	chrome := localBrowser(t)
	calls := 0
	discover := func(_ context.Context, view NavigationObservation) (NavigationChoice, error) {
		calls++
		if view.Ready {
			return NavigationChoice{Action: "capture", ControlID: new(int(-1))}, nil
		}
		for _, control := range view.Controls {
			if control.Kind == "tab" && strings.HasPrefix(control.Label, "Weekly ") {
				return NavigationChoice{Action: "select", ControlID: &control.ID}, nil
			}
		}
		return NavigationChoice{}, errors.New("weekly analytics tab not offered")
	}
	capture := func(wantHit bool, wantCalls int) {
		t.Helper()
		calls = 0
		result, err := Run(ctx, chrome, input)
		if err != nil {
			t.Fatal(err)
		}
		if result.CacheHit != wantHit || calls != wantCalls || result.ObservedRevision != input.ExpectedRevision {
			t.Fatalf("hit=%v calls=%d revision=%q", result.CacheHit, calls, result.ObservedRevision)
		}
		if img, _, err := image.DecodeConfig(bytes.NewReader(result.Image)); err != nil || img.Width != 1024 || img.Height != 700 {
			t.Fatalf("unexpected image %dx%d: %v", img.Width, img.Height, err)
		}
		route := PrivateRoute(result.CompiledSteps)
		if len(route) != 1 || route[0].Kind != "tab" || route[0].Destination == "" {
			t.Fatal("missing verified tab route")
		}
		input.CachedSteps = route
		t.Logf("Analytics revision=%s replay=%t model decisions=%d", result.ObservedRevision, result.CacheHit, calls)
	}
	input.NextNavigation = discover
	capture(false, 2)
	input.ExpectedRevision = "bbbbbbbbbbbbbbbb"
	refuse := func(code Code) {
		t.Helper()
		calls = 0
		result, err := Run(ctx, chrome, input)
		failed(t, err, code)
		if result != nil || calls != 0 {
			t.Fatal("unverified attempt ran discovery or returned evidence")
		}
		t.Logf("Analytics refused=%s no evidence returned", code)
	}
	refuse(WaitingForDeployment)
	app.commit.Store(input.ExpectedRevision)
	capture(true, 0)

	// The old tab fingerprint must miss, then the newly verified route must
	// work in another clean context without a model.
	input.NextNavigation = nil
	app.cohortsRenamed.Store(true)
	input.ExpectedRevision = "cccccccccccccccc"
	app.commit.Store(input.ExpectedRevision)
	refuse(NavigationUnconfigured)
	input.NextNavigation = discover
	capture(false, 2)
	input.NextNavigation = nil
	capture(true, 0)
	app.account.Store("different-account")
	refuse(WrongAccount)
}

// Phase 3 real-Chrome regression test: Set-of-Mark JPEG previews, safe search fill,
// combobox & destructive icon-button exclusions, scroll action, blur masking,
// dark color scheme, zero-duplicate pre-action sequence frames, and overlay cleanup.
func TestRealBrowserPhase3AutonomousVisionFillSequenceAndScroll(t *testing.T) {
	a := newProtectedApp(t)
	state := signIn(t, a)
	b := localBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	recipe := Recipe{
		SchemaVersion: RecipeSchemaVersion,
		Viewport:      Viewport{Width: 1024, Height: 700, Scale: 2},
		Steps:         []Step{{Kind: StepNavigate, Path: "/feature-autonomous"}},
		Markers:       []string{DefaultZeroConfigMarker},
		// The account fixture includes a second email outside the cohort panel.
		// Require that mask on every frame, including before the panel opens.
		Masks:         []string{"[data-testid=secret]"},
		OptionalMasks: []string{"[data-private]"},
		MaskStyle:     MaskStyleBlur,
		ColorScheme:   ColorSchemeDark,
		SequenceShots: 3,
		Navigation: &Navigation{
			Objective:       "Open Weekly Cohorts, filter by Enterprise, scroll down, and capture",
			MaxSteps:        5,
			CreditLimit:     10,
			UseVision:       true,
			AllowSearchFill: true,
		},
	}
	step := 0
	res, err := Run(ctx, b, RunInput{
		Target: a.target(),
		Recipe: recipe,
		State:  state,
		NextNavigation: func(_ context.Context, view NavigationObservation) (NavigationChoice, error) {
			defer func() { step++ }()
			if _, decErr := jpeg.DecodeConfig(bytes.NewReader(view.ViewportPNG)); decErr != nil {
				return NavigationChoice{}, fmt.Errorf("step %d: expected JPEG SoM preview, got %w", step, decErr)
			}
			for _, c := range view.Controls {
				lower := strings.ToLower(c.Label)
				if strings.Contains(lower, "delete") || c.Label == "×" {
					return NavigationChoice{}, fmt.Errorf("destructive icon button exposed under UseVision: %+v", c)
				}
				if strings.Contains(lower, "api key") || strings.Contains(lower, "email") || (c.Kind == "search" && lower == "search") {
					return NavigationChoice{}, fmt.Errorf("sensitive search input exposed: %+v", c)
				}
				if c.Kind == "search" && strings.Contains(lower, "region") {
					return NavigationChoice{}, fmt.Errorf("non-<input> combobox button tagged as search: %+v", c)
				}
			}
			switch step {
			case 0:
				for _, c := range view.Controls {
					if c.Kind == "tab" && c.Label == "Weekly Cohorts" {
						id := c.ID
						return NavigationChoice{Action: "select", ControlID: &id}, nil
					}
				}
				return NavigationChoice{}, fmt.Errorf("Weekly Cohorts tab missing: %+v", view.Controls)
			case 1:
				for _, c := range view.Controls {
					if c.Kind == "search" && strings.Contains(c.Label, "Filter cohorts") {
						id := c.ID
						return NavigationChoice{Action: "fill", ControlID: &id, Value: "Enterprise"}, nil
					}
				}
				return NavigationChoice{}, fmt.Errorf("Filter cohorts search input missing: %+v", view.Controls)
			case 2:
				if !view.CanScroll {
					return NavigationChoice{}, errors.New("expected CanScroll=true on /feature-autonomous")
				}
				return NavigationChoice{Action: "scroll", ControlID: new(int(-1))}, nil
			default:
				return NavigationChoice{Action: "capture", ControlID: new(int(-1))}, nil
			}
		},
	})
	if err != nil {
		t.Fatalf("autonomous phase3 run failed: %v", err)
	}
	if a.count("GET /delete") != 0 {
		t.Fatal("destructive icon button was clicked")
	}
	if strings.Contains(res.VisibleTextSample, "private@acme.test") || strings.Contains(res.VisibleTextSample, "ceo@globex.test") {
		t.Fatal("sequence masks left a visible email in diagnostics")
	}
	if res.Width != 2048 || res.Height != 1400 || len(res.Sequence) != 2 {
		t.Fatalf("dims=%dx%d seq=%d actions=%+v", res.Width, res.Height, len(res.Sequence), res.NavigationActions)
	}
	wantKinds := []string{"tab", "fill", "scroll", "frame"}
	gotKinds := make([]string, 0, len(res.NavigationActions))
	for _, act := range res.NavigationActions {
		gotKinds = append(gotKinds, act.Kind)
	}
	if !slices.Equal(gotKinds, wantKinds) {
		t.Fatalf("actions=%v, want %v", gotKinds, wantKinds)
	}

	// Zero actions must produce zero intermediate frames (no duplicate final frame).
	zeroRes, err := Run(ctx, b, RunInput{
		Target: a.target(),
		Recipe: recipe,
		State:  state,
		NextNavigation: func(_ context.Context, _ NavigationObservation) (NavigationChoice, error) {
			return NavigationChoice{Action: "capture", ControlID: new(int(-1))}, nil
		},
	})
	if err != nil {
		t.Fatalf("zero-action run failed: %v", err)
	}
	if len(zeroRes.Sequence) != 0 {
		t.Fatalf("expected 0 intermediate frames for 0-action capture, got %d", len(zeroRes.Sequence))
	}

	// AllowedPostPaths disables search fill controls.
	writable := recipe
	writable.AllowedPostPaths = []string{"/graphql"}
	_, err = Run(ctx, b, RunInput{
		Target: a.target(),
		Recipe: writable,
		State:  state,
		NextNavigation: func(_ context.Context, view NavigationObservation) (NavigationChoice, error) {
			for _, c := range view.Controls {
				if c.Kind == "search" {
					t.Fatalf("search control offered beside AllowedPostPaths: %+v", c)
				}
			}
			return NavigationChoice{Action: "stop", ControlID: new(int(-1))}, nil
		},
	})
	failed(t, err, NavigationFailed)
}
