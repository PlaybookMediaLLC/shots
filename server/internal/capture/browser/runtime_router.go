package browser

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
)

// RuntimeRouter dispatches browser session calls across configured managed
// runtimes (Cloudflare Browser Run and Browserbase) while implementing Provider
// and SessionProvider for seamless backward compatibility.
type RuntimeRouter struct {
	Default     string
	Cloudflare  Provider
	Browserbase Provider
}

// RouterFromEnvironment constructs a RuntimeRouter from Cloudflare and
// Browserbase environment variables, returning nil when neither is configured.
func RouterFromEnvironment() *RuntimeRouter {
	cf := FromEnvironment()
	bb := BrowserbaseFromEnvironment()
	if cf == nil && bb == nil {
		return nil
	}
	router := &RuntimeRouter{}
	if cf != nil {
		router.Cloudflare = cf
	}
	if bb != nil {
		router.Browserbase = bb
	}
	pref := strings.ToLower(strings.TrimSpace(os.Getenv("PLATFORM_CAPTURE_DEFAULT_RUNTIME")))
	switch pref {
	case RuntimeBrowserbase:
		if router.Browserbase != nil {
			router.Default = RuntimeBrowserbase
		} else {
			router.Default = RuntimeCloudflare
		}
	case RuntimeCloudflare:
		if router.Cloudflare != nil {
			router.Default = RuntimeCloudflare
		} else {
			router.Default = RuntimeBrowserbase
		}
	default:
		if router.Browserbase != nil {
			router.Default = RuntimeBrowserbase
		} else {
			router.Default = RuntimeCloudflare
		}
	}
	return router
}

// ForRuntime returns the Provider for a connection or environment's configured
// runtime, falling back to the router's default ONLY when runtime is empty.
// Explicitly requesting private_runner fails closed (returns nil) so private VPC
// captures never leak onto managed cloud browsers.
func (r *RuntimeRouter) ForRuntime(runtime string) Provider {
	if r == nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(runtime)) {
	case RuntimePrivateRunner:
		// Never fall back to public managed browsers for private VPC targets.
		return nil
	case RuntimeBrowserbase:
		return r.Browserbase
	case RuntimeCloudflare:
		return r.Cloudflare
	case "":
		if r.Default == RuntimeBrowserbase && r.Browserbase != nil {
			return r.Browserbase
		}
		if r.Default == RuntimeCloudflare && r.Cloudflare != nil {
			return r.Cloudflare
		}
		if r.Browserbase != nil {
			return r.Browserbase
		}
		return r.Cloudflare
	default:
		return nil
	}
}

// ContextProviderFor returns a ContextProvider if the selected runtime supports
// persistent browser profile contexts (Browserbase).
func (r *RuntimeRouter) ContextProviderFor(runtime string) ContextProvider {
	p := r.ForRuntime(runtime)
	if cp, ok := p.(ContextProvider); ok {
		return cp
	}
	return nil
}

func (r *RuntimeRouter) Allocate(ctx context.Context, hosts []string, keepAlive time.Duration) (string, error) {
	p := r.ForRuntime("")
	if p == nil {
		return "", &Failure{Code: ProviderUnavailable}
	}
	return p.Allocate(ctx, hosts, keepAlive)
}

func (r *RuntimeRouter) AllocateWithOptions(ctx context.Context, opts AllocateOptions) (string, error) {
	p := r.ForRuntime("")
	if p == nil {
		return "", &Failure{Code: ProviderUnavailable}
	}
	if sp, ok := p.(SessionProvider); ok {
		return sp.AllocateWithOptions(ctx, opts)
	}
	return p.Allocate(ctx, opts.Hosts, opts.KeepAlive)
}

func (r *RuntimeRouter) Connect(ctx context.Context, sessionID string) (*rod.Browser, error) {
	p := r.ForRuntime("")
	if p == nil {
		return nil, &Failure{Code: ProviderUnavailable}
	}
	return p.Connect(ctx, sessionID)
}

func (r *RuntimeRouter) LiveView(ctx context.Context, sessionID string, connectWithin time.Duration) (string, error) {
	p := r.ForRuntime("")
	if p == nil {
		return "", &Failure{Code: ProviderUnavailable}
	}
	return p.LiveView(ctx, sessionID, connectWithin)
}

// Close closes an unqualified session ID across all configured managed
// providers (both treat 404/410 as idempotent success) so reclamation never
// leaks non-default runtime sessions.
func (r *RuntimeRouter) Close(ctx context.Context, sessionID string) error {
	var firstErr error
	for _, p := range []Provider{r.Browserbase, r.Cloudflare} {
		if p == nil {
			continue
		}
		if err := p.Close(ctx, sessionID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// AllocateFor allocates a session on an explicitly chosen runtime provider.
func AllocateFor(ctx context.Context, p Provider, opts AllocateOptions) (string, error) {
	if p == nil {
		return "", &Failure{Code: ProviderUnavailable}
	}
	if sp, ok := p.(SessionProvider); ok {
		return sp.AllocateWithOptions(ctx, opts)
	}
	return p.Allocate(ctx, opts.Hosts, opts.KeepAlive)
}
