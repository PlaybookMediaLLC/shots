package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// maxIndexedDBBytes caps serialized IndexedDB session data per origin so large
// client caches never bloat encrypted session blobs.
const maxIndexedDBBytes = 2 << 20

// IndexedDBStore holds key/value records from one IndexedDB object store.
type IndexedDBStore struct {
	Name    string            `json:"name"`
	KeyPath any               `json:"keyPath,omitempty"`
	Records []IndexedDBRecord `json:"records,omitempty"`
}

// IndexedDBRecord is one JSON-serializable IndexedDB entry (used by Firebase,
// Amplify, MSAL, and modern SPA auth stores).
type IndexedDBRecord struct {
	Key   any `json:"key,omitempty"`
	Value any `json:"value"`
}

// IndexedDBDatabase captures one origin-scoped IndexedDB database snapshot.
type IndexedDBDatabase struct {
	Name    string           `json:"name"`
	Version int              `json:"version"`
	Stores  []IndexedDBStore `json:"stores,omitempty"`
}

// State is the authentication a connection keeps: cookies, localStorage,
// sessionStorage, and bounded origin-scoped IndexedDB for approved hosts only.
// Broad identity-provider sessions are left behind.
type State struct {
	Cookies        []*proto.NetworkCookieParam    `json:"cookies"`
	LocalStorage   map[string]map[string]string   `json:"localStorage,omitempty"`
	SessionStorage map[string]map[string]string   `json:"sessionStorage,omitempty"`
	IndexedDB      map[string][]IndexedDBDatabase `json:"indexedDB,omitempty"`
}

// Marshal and UnmarshalState keep the format in one place. The bytes are
// secrets: they go to sessionstate.Seal and nowhere else.
func (s *State) Marshal() ([]byte, error) { return json.Marshal(s) }

// UnmarshalState reads state opened by sessionstate.
func UnmarshalState(body []byte) (*State, error) {
	state := &State{}
	if err := json.Unmarshal(body, state); err != nil {
		return nil, errors.New("capture session state is unreadable")
	}
	return state, nil
}

// HasAuthData reports whether state holds any portable browser auth material.
func (s *State) HasAuthData() bool {
	if s == nil {
		return false
	}
	return len(s.Cookies) > 0 || len(s.LocalStorage) > 0 || len(s.SessionStorage) > 0 || len(s.IndexedDB) > 0
}

func (s *State) canonical() (string, error) {
	if s == nil {
		return "", nil
	}
	cookies := make([]string, 0, len(s.Cookies))
	for _, cookie := range s.Cookies {
		body, err := json.Marshal(cookie)
		if err != nil {
			return "", err
		}
		cookies = append(cookies, string(body))
	}
	sort.Strings(cookies)
	body, err := json.Marshal(struct {
		Cookies        []string
		Storage        map[string]map[string]string
		SessionStorage map[string]map[string]string   `json:",omitempty"`
		IndexedDB      map[string][]IndexedDBDatabase `json:",omitempty"`
	}{cookies, s.LocalStorage, s.SessionStorage, s.IndexedDB})
	return string(body), err
}

// Same compares everything restored into the browser, ignoring cookie order.
// Renewed expiry and scope must survive even when the token value is unchanged.
func (s *State) Same(other *State) bool {
	left, leftErr := s.canonical()
	right, rightErr := other.canonical()
	return leftErr == nil && rightErr == nil && left == right
}

// cookieApproved keeps a cookie only if a browser would send it to an approved
// host: the host itself, a matching pattern, or a parent domain of an approved
// host. An identity provider's cookies match none of these.
func cookieApproved(domain string, hosts []string) bool {
	domain = strings.ToLower(strings.TrimPrefix(domain, "."))
	if HostApproved(domain, hosts) {
		return true
	}
	for _, host := range hosts {
		if strings.HasSuffix(strings.TrimPrefix(host, "*"), "."+domain) {
			return true
		}
	}
	return false
}

// exportState reads a context's cookies and each approved origin's storage
// (localStorage, sessionStorage, and bounded auth-sized IndexedDB).
func exportState(ctx context.Context, context_ *rod.Browser, page *rod.Page, target Target) (*State, error) {
	cookies, err := context_.Context(ctx).GetCookies()
	if err != nil {
		return nil, &Failure{Code: ProviderUnavailable}
	}
	state := &State{
		Cookies:        []*proto.NetworkCookieParam{},
		LocalStorage:   map[string]map[string]string{},
		SessionStorage: map[string]map[string]string{},
		IndexedDB:      map[string][]IndexedDBDatabase{},
	}
	for _, cookie := range cookies {
		if !cookieApproved(cookie.Domain, target.Hosts) {
			continue
		}
		state.Cookies = append(state.Cookies, &proto.NetworkCookieParam{Name: cookie.Name, Value: cookie.Value, Domain: cookie.Domain, Path: cookie.Path,
			Secure: cookie.Secure, HTTPOnly: cookie.HTTPOnly, SameSite: cookie.SameSite, Expires: cookie.Expires})
	}
	info, infoErr := page.Info()
	if infoErr != nil {
		return state, nil
	}
	here, parseErr := url.Parse(info.URL)
	if parseErr != nil || here.Scheme != "https" || !HostApproved(here.Hostname(), target.Hosts) {
		return state, nil
	}
	originKey := here.Scheme + "://" + here.Host

	const maxWebStorageBytes = 512 << 10
	result, err := page.Context(ctx).Eval(`(maxBytes) => {
		const read = (store) => {
			const out = {};
			let used = 0;
			try {
				for (let i = 0; i < store.length; i++) {
					const k = store.key(i);
					if (!k || k === '__shots_restored') continue;
					const v = store.getItem(k);
					if (typeof v !== 'string') continue;
					const size = k.length + v.length + 16;
					if (used + size > maxBytes) continue;
					used += size;
					out[k] = v;
				}
			} catch (e) {}
			return out;
		};
		return JSON.stringify({ local: read(localStorage), session: read(sessionStorage) });
	}`, maxWebStorageBytes)
	if err == nil {
		var stores struct {
			Local   map[string]string `json:"local"`
			Session map[string]string `json:"session"`
		}
		if json.Unmarshal([]byte(result.Value.Str()), &stores) == nil {
			if len(stores.Local) > 0 {
				state.LocalStorage[originKey] = stores.Local
			}
			if len(stores.Session) > 0 {
				state.SessionStorage[originKey] = stores.Session
			}
		}
	}

	// Export bounded IndexedDB auth databases (e.g. Firebase Auth, MSAL, Amplify).
	// Each object store uses its own readonly transaction because awaiting a cursor
	// across loop iterations auto-commits an enclosing multi-store IDBTransaction.
	idbCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// Leave headroom for outer JSON envelope overhead so len(rawIDB) never exceeds maxIndexedDBBytes.
	idbBudget := maxIndexedDBBytes - (64 << 10)
	if idbBudget < 64<<10 {
		idbBudget = maxIndexedDBBytes
	}
	idbRes, err := page.Context(idbCtx).Eval(`async (maxBytes) => {
		if (!window.indexedDB || typeof indexedDB.databases !== 'function') return '[]';
		try {
			const list = await indexedDB.databases();
			const out = [];
			let used = 0;
			for (const info of (list || []).slice(0, 8)) {
				if (!info || !info.name || used >= maxBytes) continue;
				const db = await new Promise((resolve, reject) => {
					const req = indexedDB.open(info.name);
					req.onsuccess = () => resolve(req.result);
					req.onerror = () => reject(req.error);
					req.onblocked = () => resolve(null);
				}).catch(() => null);
				if (!db) continue;
				const dbSnap = { name: db.name, version: db.version || 1, stores: [] };
				try {
					const names = Array.from(db.objectStoreNames || []).slice(0, 10);
					for (const storeName of names) {
						if (used >= maxBytes) break;
						const storeSnap = await new Promise((resolve) => {
							try {
								const tx = db.transaction([storeName], 'readonly');
								const os = tx.objectStore(storeName);
								const keyPath = typeof os.keyPath === 'string' ? os.keyPath : undefined;
								const items = [];
								let scanned = 0;
								const cur = os.openCursor();
								cur.onsuccess = (ev) => {
									const c = ev.target.result;
									if (!c || items.length >= 64 || scanned >= 256 || used >= maxBytes) {
										resolve({ name: storeName, keyPath, records: items });
										return;
									}
									scanned++;
									try {
										const rec = { key: keyPath ? undefined : c.key, value: c.value };
										const serialized = JSON.stringify(rec);
										if (serialized && used + serialized.length + 32 <= maxBytes) {
											used += serialized.length + 32;
											items.push(JSON.parse(serialized));
										}
									} catch (e) {}
									c.continue();
								};
								cur.onerror = () => resolve({ name: storeName, keyPath, records: items });
								tx.onabort = () => resolve({ name: storeName, keyPath, records: items });
							} catch (e) {
								resolve({ name: storeName, records: [] });
							}
						});
						if (storeSnap && storeSnap.records && storeSnap.records.length > 0) {
							dbSnap.stores.push(storeSnap);
						}
					}
				} finally {
					db.close();
				}
				if (dbSnap.stores.length > 0) out.push(dbSnap);
			}
			return JSON.stringify(out);
		} catch (e) {
			return '[]';
		}
	}`, idbBudget)
	if err == nil {
		rawIDB := idbRes.Value.Str()
		if len(rawIDB) > 2 && len(rawIDB) <= maxIndexedDBBytes {
			var dbs []IndexedDBDatabase
			if json.Unmarshal([]byte(rawIDB), &dbs) == nil && len(dbs) > 0 {
				state.IndexedDB[originKey] = dbs
			}
		}
	}
	if len(state.SessionStorage) == 0 {
		state.SessionStorage = nil
	}
	if len(state.IndexedDB) == 0 {
		state.IndexedDB = nil
	}
	return state, nil
}

// DiscoveredRoute is a safe, same-origin navigation link observed after sign-in.
type DiscoveredRoute struct {
	Path  string `json:"path"`
	Label string `json:"label"`
}

const maxMergedOrigins = 5

func mergeOriginMap(dst *map[string]map[string]string, prev map[string]map[string]string, hosts []string) {
	if len(prev) == 0 {
		return
	}
	if *dst == nil {
		*dst = map[string]map[string]string{}
	}
	for origin, entries := range prev {
		if len(*dst) >= maxMergedOrigins {
			break
		}
		if _, exists := (*dst)[origin]; exists || len(entries) == 0 {
			continue
		}
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Scheme != "https" || !HostApproved(parsed.Hostname(), hosts) {
			continue
		}
		copied := make(map[string]string, len(entries))
		for k, v := range entries {
			copied[k] = v
		}
		(*dst)[origin] = copied
	}
}

// MergePrevious retains localStorage, sessionStorage, and IndexedDB entries
// from other approved origins that were present before this run, bounded to
// maxMergedOrigins so rotating preview subdomains never grow state unboundedly.
func (s *State) MergePrevious(prev *State, hosts []string) {
	if s == nil || prev == nil {
		return
	}
	mergeOriginMap(&s.LocalStorage, prev.LocalStorage, hosts)
	mergeOriginMap(&s.SessionStorage, prev.SessionStorage, hosts)
	if len(prev.IndexedDB) > 0 {
		if s.IndexedDB == nil {
			s.IndexedDB = map[string][]IndexedDBDatabase{}
		}
		for origin, dbs := range prev.IndexedDB {
			if len(s.IndexedDB) >= maxMergedOrigins {
				break
			}
			if _, exists := s.IndexedDB[origin]; exists || len(dbs) == 0 {
				continue
			}
			parsed, err := url.Parse(origin)
			if err != nil || parsed.Scheme != "https" || !HostApproved(parsed.Hostname(), hosts) {
				continue
			}
			s.IndexedDB[origin] = append([]IndexedDBDatabase(nil), dbs...)
		}
	}
}

// FilterBootstrapState validates and filters a customer-bootstrapped session
// payload so only cookies and storage for approved hosts are retained.
func FilterBootstrapState(raw *State, target Target) (*State, error) {
	if raw == nil {
		return nil, &Failure{Code: SessionRestoreFailed}
	}
	out := &State{Cookies: []*proto.NetworkCookieParam{}, LocalStorage: map[string]map[string]string{}}
	for _, cookie := range raw.Cookies {
		if cookie == nil || strings.TrimSpace(cookie.Name) == "" || !cookieApproved(cookie.Domain, target.Hosts) {
			continue
		}
		c := *cookie
		out.Cookies = append(out.Cookies, &c)
	}
	filterMap := func(src map[string]map[string]string) map[string]map[string]string {
		res := map[string]map[string]string{}
		for origin, entries := range src {
			parsed, err := url.Parse(origin)
			if err != nil || parsed.Scheme != "https" || !HostApproved(parsed.Hostname(), target.Hosts) || len(entries) == 0 {
				continue
			}
			canonical := parsed.Scheme + "://" + parsed.Host
			copied := make(map[string]string, len(entries))
			for k, v := range entries {
				copied[k] = v
			}
			res[canonical] = copied
		}
		return res
	}
	out.LocalStorage = filterMap(raw.LocalStorage)
	if ss := filterMap(raw.SessionStorage); len(ss) > 0 {
		out.SessionStorage = ss
	}
	if len(raw.IndexedDB) > 0 {
		idb := map[string][]IndexedDBDatabase{}
		for origin, dbs := range raw.IndexedDB {
			parsed, err := url.Parse(origin)
			if err != nil || parsed.Scheme != "https" || !HostApproved(parsed.Hostname(), target.Hosts) || len(dbs) == 0 {
				continue
			}
			encoded, err := json.Marshal(dbs)
			if err != nil || len(encoded) > maxIndexedDBBytes {
				continue
			}
			idb[parsed.Scheme+"://"+parsed.Host] = append([]IndexedDBDatabase(nil), dbs...)
		}
		if len(idb) > 0 {
			out.IndexedDB = idb
		}
	}
	if !out.HasAuthData() {
		return nil, &Failure{Code: SessionRestoreFailed}
	}
	return out, nil
}

// discoverRoutes extracts up to 25 safe same-origin navigation links from the
// signed-in page without leaking emails or account identifiers.
func discoverRoutes(ctx context.Context, page *rod.Page, target Target) []DiscoveredRoute {
	result, err := page.Context(ctx).Eval(`(identity, account) => {
		const visible = e => !!e && e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true});
		const excluded = e => identity ? (!!e.closest(identity) || !!e.querySelector(identity)) : false;
		const accountPattern = account ? new RegExp(account.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'gi') : null;
		const clean = raw => {
			let label = (raw || '').trim().replace(/\s+/g, ' ').replace(/[^\s@]+@[^\s@]+/g, '').trim();
			if (accountPattern) label = label.replace(accountPattern, '').trim();
			return label.slice(0, 80);
		};
		const links = Array.from(document.querySelectorAll('nav a[href],[role=navigation] a[href],aside a[href],header a[href]'));
		const out = [];
		for (const a of links) {
			if (out.length >= 40) break;
			if (!visible(a) || excluded(a) || a.hasAttribute('download')) continue;
			const label = clean(a.innerText || a.getAttribute('aria-label') || '');
			if (!label || !a.href) continue;
			out.push({href: a.href, label});
		}
		return JSON.stringify(out);
	}`, target.IdentitySelector, target.ExpectedAccount)
	if err != nil {
		return nil
	}
	var raw []struct {
		Href  string `json:"href"`
		Label string `json:"label"`
	}
	if err := json.Unmarshal([]byte(result.Value.Str()), &raw); err != nil {
		return nil
	}
	seen := map[string]bool{}
	routes := []DiscoveredRoute{}
	for _, item := range raw {
		path, ok := navigationPath(item.Href, target.Origin)
		if !ok || seen[path] {
			continue
		}
		seen[path] = true
		routes = append(routes, DiscoveredRoute{Path: path, Label: item.Label})
		if len(routes) >= 25 {
			break
		}
	}
	return routes
}

// ExportConnected reads the state a person's sign-in left in the session's
// default context, from the tab they signed in with.
func ExportConnected(ctx context.Context, browser *rod.Browser, target Target) (*State, error) {
	state, _, err := ExportConnectedWithRoutes(ctx, browser, target)
	return state, err
}

// ExportConnectedWithRoutes exports the verified sign-in state and also collects
// safe top-level navigation routes observed on the signed-in page for guided setup.
func ExportConnectedWithRoutes(ctx context.Context, browser *rod.Browser, target Target) (*State, []DiscoveredRoute, error) {
	if err := target.Validate(); err != nil {
		return nil, nil, &Failure{Code: RecipeInvalid}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pages, err := browser.Context(ctx).Pages()
	if err != nil {
		return nil, nil, &Failure{Code: ProviderUnavailable}
	}
	if len(pages) == 0 {
		return nil, nil, ErrNoPages
	}
	var signedIn *rod.Page
	for _, page := range pages {
		info, err := page.Info()
		if err != nil {
			continue
		}
		if here, err := url.Parse(info.URL); err == nil && here.Scheme == "https" && HostApproved(here.Hostname(), target.Hosts) {
			live := &scope{page: page}
			// Another tab may still show sign-in; inspect the account before exporting.
			found, err := live.accountShown(ctx, target)
			if err != nil {
				return nil, nil, &Failure{Code: ProviderUnavailable}
			}
			if !found {
				continue
			}
			if err := live.checkIdentity(ctx, target, target.ProtectedPath); err != nil {
				continue
			}
			signedIn = page
			break
		}
	}
	if signedIn == nil {
		// Login may land elsewhere; verify the configured path without moving the person's tab.
		probe, err := openPage(ctx, browser, target.Hosts, nil, scopeOptions{AccessHeaders: target.AccessHeaders})
		if err != nil {
			return nil, nil, err
		}
		defer probe.close()
		if err := probe.navigate(ctx, target, target.ProtectedPath, defaultStepTimeout*2); err != nil {
			return nil, nil, err
		}
		if err := probe.checkIdentity(ctx, target, target.ProtectedPath); err != nil {
			return nil, nil, err
		}
		if probe.privateResponse.Load() {
			return nil, nil, &Failure{Code: OriginRefused}
		}
		signedIn = probe.page
	}
	state, err := exportState(ctx, browser, signedIn, target)
	if err != nil {
		return nil, nil, err
	}
	if !state.HasAuthData() {
		return nil, nil, &Failure{Code: SessionRestoreFailed}
	}
	routes := discoverRoutes(ctx, signedIn, target)
	return state, routes, nil
}

// OpenLogin points the session's browser at the app, ready for the person.
func OpenLogin(ctx context.Context, browser *rod.Browser, target Target) error {
	pages, err := browser.Context(ctx).Pages()
	if err != nil {
		return &Failure{Code: ProviderUnavailable}
	}
	var page *rod.Page
	if len(pages) > 0 {
		page = pages.First()
	} else if page, err = browser.Context(ctx).Page(proto.TargetCreateTarget{URL: "about:blank"}); err != nil {
		return &Failure{Code: ProviderUnavailable}
	}
	if err := page.Context(ctx).Navigate(target.EffectiveOrigin() + target.ProtectedPath); err != nil {
		return &Failure{Code: PageFailed}
	}
	return nil
}
