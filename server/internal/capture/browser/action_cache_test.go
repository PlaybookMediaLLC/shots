package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

func TestNormalizeCompiledStepsAndControlMatching(t *testing.T) {
	raw := []CompiledStep{
		{Kind: "link", Name: "Billing", Selector: "a[href='/billing']", Path: "/billing"},
		{Kind: "unknown", Name: "ignored"},
		{Kind: "tab", Name: "Usage", Selector: "[role=tab]"},
	}
	norm := normalizeCompiledSteps(raw)
	if len(norm) != 2 || norm[0].Name != "Billing" || norm[1].Kind != "tab" {
		t.Fatalf("unexpected normalized steps: %+v", norm)
	}

	controls := []NavigationControl{
		{ID: 0, Kind: "link", Label: "Billing", Path: "/billing-history"},
		{ID: 1, Kind: "link", Label: "Billing", Path: "/billing"},
		{ID: 2, Kind: "tab", Label: "Invoices", Path: ""},
	}
	for _, st := range []CompiledStep{
		{Kind: "link", Name: "Billing", Path: "/gone"},
		{Kind: "link", Name: "Billing"},
		{Kind: "button", Name: "Expand"},
	} {
		if _, ok := findMatchingControl(st, append(controls, NavigationControl{Kind: "button", Label: "Expand"}, NavigationControl{Kind: "button", Label: "expand"})); ok {
			t.Errorf("unsafe fallback for %+v", st)
		}
	}
	if _, ok := findMatchingControl(CompiledStep{Kind: "fill", Name: "Search"}, []NavigationControl{{Kind: "search", Label: "Search"}}); !ok {
		t.Error("compiled fill must bind to observed search field")
	}
	if match, ok := findMatchingControl(CompiledStep{Kind: "link", Name: "billing", Path: "/billing"}, controls); !ok || match.ID != 1 {
		t.Fatalf("expected match on ID 1, got %+v ok=%v", match, ok)
	}
	if match, ok := findMatchingControl(CompiledStep{Kind: "tab", Name: "  INVOICES  "}, controls); !ok || match.ID != 2 {
		t.Fatalf("expected case-insensitive label match on ID 2, got %+v ok=%v", match, ok)
	}
	if _, ok := findMatchingControl(CompiledStep{Kind: "link", Name: "Nonexistent", Path: "/missing"}, controls); ok {
		t.Fatal("unexpected match for missing control")
	}
}

func TestPrivateRouteContainsNoPageText(t *testing.T) {
	view := NavigationObservation{Path: "/analytics", Headings: []string{"Account totals"}, Ready: true}
	steps := []CompiledStep{{Kind: "link", Path: "/analytics", Name: "Analytics", Selector: "#private"}, {Kind: "tab", Name: "Activity", Destination: view.destination()}}
	safe := PrivateRoute(steps)
	if len(safe) != 2 || safe[0].Name != "" || safe[0].Path != "" || safe[0].Selector != "" || safe[1].Name != "" || safe[1].Destination != view.destination() {
		t.Fatal("route contained page data or lost proof")
	}
	controls := []NavigationControl{{Kind: "link", Label: "Analytics", Path: "/wrong"}, {Kind: "link", Label: "New label", Path: "/analytics", ID: 1}}
	if match, ok := findMatchingControl(safe[0], controls); !ok || match.ID != 1 {
		t.Fatal("private path not bound to exact destination")
	}
	if _, ok := findMatchingControl(safe[1], []NavigationControl{{Kind: "tab", Label: "Activity"}, {Kind: "tab", Label: "Activity"}}); ok {
		t.Fatal("duplicate tab replayed")
	}
	if PrivateRoute([]CompiledStep{{Kind: "fill", SearchValue: "private", Destination: view.destination()}}) != nil {
		t.Fatal("search value left the runner")
	}
}

func TestFeatureMarkerEvidence(t *testing.T) {
	for marker, want := range map[string]bool{
		"div": false, "#root": false, "html > body": false, `[role = "main"]`: false, "main, #report": false, "body:not(#report)": false,
		`[data-testid="analytics-report"]`: true, "main #reports": true, ".usage-chart, #reports": true,
	} {
		if (Recipe{Markers: []string{marker}}).HasFeatureMarker() != want {
			t.Errorf("marker %q", marker)
		}
	}
}

func TestRealChromeActionCacheHitAndHealFallback(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/dashboard":
			_, _ = w.Write([]byte(`<!doctype html><html><body>
				<header><span data-testid="account">demo@acme.test</span></header>
				<nav><a href="/billing-history">Billing</a><a id="nav-billing" href="/billing">Billing</a></nav>
				<main><h1>Dashboard</h1><p>other@visitor.com</p></main>
			</body></html>`))
		case "/billing":
			_, _ = w.Write([]byte(`<!doctype html><html><body>
				<header><span data-testid="account">demo@acme.test</span></header>
				<main><h1 id="billing-heading">Billing Plans</h1><p>Pro Plan Active</p></main>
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
	target := Target{
		Origin:           "https://app.example.test:" + parsed.Port(),
		Hosts:            []string{"app.example.test"},
		ProtectedPath:    "/dashboard",
		IdentitySelector: "[data-testid=account]",
		ExpectedAccount:  "demo@acme.test",
	}
	state := &State{Cookies: []*proto.NetworkCookieParam{{Name: "sid", Value: "ok", Domain: "app.example.test", Path: "/"}}}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// 1. Cache HIT: 0 LLM calls made when cached step replays cleanly!
	llmCalls := 0
	b1 := localBrowser(t)
	res1, err := Run(ctx, b1, RunInput{
		Target: target,
		State:  state,
		Recipe: Recipe{
			SchemaVersion: RecipeSchemaVersion,
			Viewport:      Viewport{Width: 1280, Height: 720},
			Steps:         []Step{{Kind: StepNavigate, Path: "/dashboard"}},
			Markers:       []string{"#billing-heading"},
			Navigation:    &Navigation{Objective: "Open billing plans", MaxSteps: 3, CreditLimit: 5},
		},
		CachedSteps: []CompiledStep{
			{Kind: "link", Name: "Billing", Path: "/billing", Selector: "#nav-billing"},
		},
		NextNavigation: func(context.Context, NavigationObservation) (NavigationChoice, error) {
			llmCalls++
			neg := -1
			return NavigationChoice{Action: "capture", ControlID: &neg}, nil
		},
	})
	if err != nil {
		t.Fatalf("Action cache replay failed: %v", err)
	}
	if !res1.CacheHit || llmCalls != 0 {
		t.Fatalf("expected 0-LLM CacheHit=true, got cacheHit=%v llmCalls=%d", res1.CacheHit, llmCalls)
	}

	// 2. Cache MISS / Self-Heal: stale cached step misses and heals via NextNavigation!
	healedCalls := 0
	b2 := localBrowser(t)
	res2, err := Run(ctx, b2, RunInput{
		Target: target,
		State:  state,
		Recipe: Recipe{
			SchemaVersion: RecipeSchemaVersion,
			Viewport:      Viewport{Width: 1280, Height: 720},
			Steps:         []Step{{Kind: StepNavigate, Path: "/dashboard"}},
			Markers:       []string{"#billing-heading"},
			Navigation:    &Navigation{Objective: "Open billing plans", MaxSteps: 3, CreditLimit: 5},
		},
		CachedSteps: []CompiledStep{
			{Kind: "link", Name: "Old Deleted Link", Path: "/deleted-route", Selector: "#deleted"},
		},
		NextNavigation: func(_ context.Context, obs NavigationObservation) (NavigationChoice, error) {
			healedCalls++
			if obs.Path == "/billing" {
				neg := -1
				return NavigationChoice{Action: "capture", ControlID: &neg}, nil
			}
			for _, ctrl := range obs.Controls {
				if ctrl.Path == "/billing" {
					id := ctrl.ID
					return NavigationChoice{Action: "select", ControlID: &id}, nil
				}
			}
			neg := -1
			return NavigationChoice{Action: "stop", ControlID: &neg}, nil
		},
	})
	if err != nil {
		t.Fatalf("Self-heal fallback failed: %v", err)
	}
	if res2.CacheHit || healedCalls == 0 || len(res2.CompiledSteps) == 0 {
		t.Fatalf("expected self-heal compilation after stale cache miss: cacheHit=%v calls=%d compiled=%+v", res2.CacheHit, healedCalls, res2.CompiledSteps)
	}

	if res2.CompiledSteps[0].Destination == "" {
		t.Fatal("missing destination proof")
	}
	input := RunInput{Target: target, State: state, Recipe: Recipe{SchemaVersion: RecipeSchemaVersion, Viewport: Viewport{Width: 1280, Height: 720}, Steps: []Step{{Kind: StepNavigate, Path: "/dashboard"}}, Markers: []string{"#billing-heading"}, SequenceShots: 2, Navigation: &Navigation{Objective: "Open billing plans", MaxSteps: 3, CreditLimit: 5}}, CachedSteps: res2.CompiledSteps}
	offline, err := Run(ctx, b2, input)
	if err != nil || !offline.CacheHit || len(offline.Sequence) != 0 || len(offline.Image) == 0 {
		t.Fatalf("offline replay must omit sensitive intermediate: %v", err)
	}
	input.CachedSteps = []CompiledStep{{Kind: "link", Path: "/gone"}}
	_, err = Run(ctx, b2, input)
	failed(t, err, NavigationUnconfigured)
	input.Recipe.Steps[0].Path = "/billing"
	input.Recipe.SequenceShots = 0
	input.CachedSteps = nil
	input.NextNavigation = func(context.Context, NavigationObservation) (NavigationChoice, error) {
		n := -1
		return NavigationChoice{Action: "capture", ControlID: &n}, nil
	}
	framed, err := Run(ctx, b2, input)
	if err != nil || len(framed.CompiledSteps) != 1 || framed.CompiledSteps[0].Kind != "frame" {
		t.Fatalf("ready page did not compile: %v", err)
	}
	input.NextNavigation = nil
	input.CachedSteps = PrivateRoute(framed.CompiledSteps)
	replayed, err := Run(ctx, b2, input)
	if err != nil || !replayed.CacheHit {
		t.Fatalf("ready page not replayed: %v", err)
	}
	// The destination can drift while the link still exists. A generic
	// marker alone cannot turn a new heading into a replay hit.
	view := NavigationObservation{Path: "/billing", Headings: []string{"Other feature"}, Ready: true}
	if _, ok := replayChoice(res2.CompiledSteps, len(res2.CompiledSteps), view); ok {
		t.Fatal("changed feature replayed")
	}
}
