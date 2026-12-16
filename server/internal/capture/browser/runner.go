package browser

import (
	"context"
	"time"

	"github.com/go-rod/rod"
)

// Runner attaches to a provider session for one operation at a time. Dropping
// the connection leaves the session open; only Close ends it.
type Runner struct{ Provider Provider }

func (r Runner) providerFor(runtime string) Provider {
	if router, ok := r.Provider.(*RuntimeRouter); ok {
		return router.ForRuntime(runtime)
	}
	return r.Provider
}

func (r Runner) attachedFor(ctx context.Context, runtime, sessionID string, use func(context.Context, *rod.Browser) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := r.providerFor(runtime)
	if p == nil {
		return &Failure{Code: ProviderUnavailable}
	}
	browser, err := p.Connect(ctx, sessionID)
	if err != nil {
		return err
	}
	return use(ctx, browser)
}

func (r Runner) attached(ctx context.Context, sessionID string, use func(context.Context, *rod.Browser) error) error {
	return r.attachedFor(ctx, "", sessionID, use)
}

// Allocate starts a browser limited to these hosts.
func (r Runner) Allocate(ctx context.Context, hosts []string, keepAlive time.Duration) (string, error) {
	return r.Provider.Allocate(ctx, hosts, keepAlive)
}

// AllocateForRuntime starts a browser on a specific runtime (browserbase or cloudflare)
// with optional persistent context, sticky proxy, and extension settings.
func (r Runner) AllocateForRuntime(ctx context.Context, runtime string, opts AllocateOptions) (string, error) {
	return AllocateFor(ctx, r.providerFor(runtime), opts)
}

// CreateContext allocates a persistent Browserbase Context when supported by runtime.
func (r Runner) CreateContext(ctx context.Context, runtime string) (string, error) {
	if router, ok := r.Provider.(*RuntimeRouter); ok {
		if cp := router.ContextProviderFor(runtime); cp != nil {
			return cp.CreateContext(ctx)
		}
	}
	if cp, ok := r.Provider.(ContextProvider); ok {
		return cp.CreateContext(ctx)
	}
	return "", nil
}

// DeleteContext revokes a remote profile on its owning provider.
func (r Runner) DeleteContext(ctx context.Context, runtime, id string) error {
	p, ok := r.providerFor(runtime).(interface {
		DeleteContext(context.Context, string) error
	})
	if !ok {
		return &Failure{Code: ProviderUnavailable}
	}
	return p.DeleteContext(ctx, id)
}

// LiveViewForRuntime returns the bearer link a person signs in through.
func (r Runner) LiveViewForRuntime(ctx context.Context, runtime, sessionID string, connectWithin time.Duration) (string, error) {
	p := r.providerFor(runtime)
	if p == nil {
		return "", &Failure{Code: ProviderUnavailable}
	}
	return p.LiveView(ctx, sessionID, connectWithin)
}

// CloseForRuntime ends a session on a specific runtime provider.
func (r Runner) CloseForRuntime(ctx context.Context, runtime, sessionID string) error {
	p := r.providerFor(runtime)
	if p == nil {
		return &Failure{Code: ProviderUnavailable}
	}
	return p.Close(ctx, sessionID)
}

// LiveView returns the bearer link a person signs in through.
func (r Runner) LiveView(ctx context.Context, sessionID string, connectWithin time.Duration) (string, error) {
	return r.Provider.LiveView(ctx, sessionID, connectWithin)
}

// Close ends a session and any viewer attached to it.
func (r Runner) Close(ctx context.Context, sessionID string) error {
	return r.Provider.Close(ctx, sessionID)
}

// OpenLogin points the session at the app for the person to sign in.
func (r Runner) OpenLogin(ctx context.Context, sessionID string, target Target) error {
	return r.OpenLoginForRuntime(ctx, "", sessionID, target)
}

// OpenLoginForRuntime points a session on runtime at the app for sign-in.
func (r Runner) OpenLoginForRuntime(ctx context.Context, runtime, sessionID string, target Target) error {
	return r.attachedFor(ctx, runtime, sessionID, func(ctx context.Context, browser *rod.Browser) error { return OpenLogin(ctx, browser, target) })
}

// Export reads the state the person's sign-in left in the session.
func (r Runner) Export(ctx context.Context, sessionID string, target Target) (*State, error) {
	state, _, err := r.ExportWithRoutes(ctx, sessionID, target)
	return state, err
}

// ExportWithRoutes reads the state and safe navigation routes from the sign-in session.
func (r Runner) ExportWithRoutes(ctx context.Context, sessionID string, target Target) (*State, []DiscoveredRoute, error) {
	return r.ExportWithRoutesForRuntime(ctx, "", sessionID, target)
}

// ExportWithRoutesForRuntime reads state and safe navigation routes on runtime.
func (r Runner) ExportWithRoutesForRuntime(ctx context.Context, runtime, sessionID string, target Target) (*State, []DiscoveredRoute, error) {
	var state *State
	var routes []DiscoveredRoute
	err := r.attachedFor(ctx, runtime, sessionID, func(ctx context.Context, browser *rod.Browser) error {
		var err error
		state, routes, err = ExportConnectedWithRoutes(ctx, browser, target)
		return err
	})
	return state, routes, err
}

// Verify proves state reaches the protected page as the expected account.
func (r Runner) Verify(ctx context.Context, sessionID string, target Target, state *State) error {
	return r.VerifyForRuntime(ctx, "", sessionID, target, state)
}

// VerifyForRuntime proves state reaches the protected page on runtime.
func (r Runner) VerifyForRuntime(ctx context.Context, runtime, sessionID string, target Target, state *State) error {
	return r.attachedFor(ctx, runtime, sessionID, func(ctx context.Context, browser *rod.Browser) error { return Verify(ctx, browser, target, state) })
}

// Run executes a recipe in the session.
func (r Runner) Run(ctx context.Context, sessionID string, input RunInput) (*RunResult, error) {
	return r.RunForRuntime(ctx, "", sessionID, input)
}

// RunForRuntime executes a recipe in a session allocated on the named runtime.
func (r Runner) RunForRuntime(ctx context.Context, runtime, sessionID string, input RunInput) (*RunResult, error) {
	var result *RunResult
	err := r.attachedFor(ctx, runtime, sessionID, func(ctx context.Context, browser *rod.Browser) error {
		var err error
		result, err = Run(ctx, browser, input)
		return err
	})
	return result, err
}

// RunVaultLogin executes a deterministic Zero-LLM credential + TOTP login on runtime.
func (r Runner) RunVaultLogin(ctx context.Context, runtime, sessionID string, target Target, loginHosts []string, recipe VaultLoginRecipe, creds VaultCredentials) (*VaultLoginResult, error) {
	var res *VaultLoginResult
	err := r.attachedFor(ctx, runtime, sessionID, func(ctx context.Context, b *rod.Browser) error {
		var err error
		res, err = RunVaultLogin(ctx, b, target, loginHosts, recipe, creds)
		return err
	})
	return res, err
}

// RunTicketLogin navigates directly to a Clerk/Supabase sign-in ticket or magic-link
// URL inside a guarded scope with AccessHeaders, waits for redirect back to target,
// verifies identity, and exports the authenticated session state.
func (r Runner) RunTicketLogin(ctx context.Context, runtime, sessionID string, target Target, loginHosts []string, ticketURL string) (*VaultLoginResult, error) {
	var res *VaultLoginResult
	err := r.attachedFor(ctx, runtime, sessionID, func(ctx context.Context, b *rod.Browser) error {
		var err error
		res, err = RunTicketLogin(ctx, b, target, loginHosts, ticketURL)
		return err
	})
	return res, err
}

// DiscoverLoginRecipe inspects a login page without credentials to suggest form selectors.
func (r Runner) DiscoverLoginRecipe(ctx context.Context, runtime, sessionID string, target Target, loginHosts []string) (*VaultLoginRecipe, error) {
	var res *VaultLoginRecipe
	err := r.attachedFor(ctx, runtime, sessionID, func(ctx context.Context, b *rod.Browser) error {
		var err error
		res, err = DiscoverLoginRecipe(ctx, b, target, loginHosts)
		return err
	})
	return res, err
}
