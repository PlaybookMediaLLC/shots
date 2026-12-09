package webhooks

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeResolver map[string][]string

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	values, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	addresses := []netip.Addr{}
	for _, value := range values {
		addresses = append(addresses, netip.MustParseAddr(value))
	}
	return addresses, nil
}

// RFC 024: an endpoint must be HTTPS, carry no credentials and resolve only to
// public addresses.
func TestValidateEndpointRefusesUnsafeDestinations(t *testing.T) {
	resolver := fakeResolver{
		"hooks.example.com":    {"93.184.216.34"},
		"private.example.com":  {"10.0.0.8"},
		"metadata.example.com": {"169.254.169.254"},
		"mixed.example.com":    {"93.184.216.34", "127.0.0.1"},
		"shared.example.com":   {"100.64.1.2"},
		"v6.example.com":       {"::1"},
		"mapped.example.com":   {"::ffff:192.168.1.1"},
	}
	ok, err := ValidateEndpoint(context.Background(), resolver, "https://Hooks.Example.com/shots?x=1")
	if err != nil || ok != "https://hooks.example.com/shots?x=1" {
		t.Fatalf("a public endpoint was refused: %q %v", ok, err)
	}
	for _, raw := range []string{
		"http://hooks.example.com/",
		"https://user:secret@hooks.example.com/",
		"https://hooks.example.com/#frag",
		"https://93.184.216.34/",
		"https://[::1]/",
		"https://localhost/",
		"https://intranet/",
		"https://service.internal/",
		"https://private.example.com/",
		"https://metadata.example.com/",
		"https://mixed.example.com/",
		"https://shared.example.com/",
		"https://v6.example.com/",
		"https://mapped.example.com/",
		"https://missing.example.com/",
		"ftp://hooks.example.com/",
	} {
		if _, err := ValidateEndpoint(context.Background(), resolver, raw); err == nil {
			t.Errorf("%s was accepted", raw)
		}
	}
}

// The delivery client refuses to dial a private address even when DNS says so
// only at delivery time.
func TestHTTPClientRefusesPrivateDial(t *testing.T) {
	client := NewHTTPClient()
	_, err := client.Get("https://127.0.0.1:1/")
	if err == nil || classify(err) != ErrorBlockedDestination || !errors.Is(err, errBlockedDestination) {
		t.Fatalf("loopback dial: %v (%s)", err, classify(err))
	}
	if client.CheckRedirect(&http.Request{}, nil) != http.ErrUseLastResponse {
		t.Fatal("redirects are followed")
	}
}

func TestOperationalWebhookEventsAreKnown(t *testing.T) {
	for _, event := range []string{PostCompleted, ConnectionNeedsReconnect, DraftPublished} {
		if !KnownEvent(event) {
			t.Errorf("KnownEvent(%q) = false, want true", event)
		}
	}
	if KnownEvent(Test) {
		t.Errorf("KnownEvent(%q) = true, want false (test events are not subscribable)", Test)
	}
}

func TestSignatureAndSealing(t *testing.T) {
	key := make([]byte, 32)
	secret, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := Seal(key, secret)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := Open(key, sealed)
	if err != nil || opened != secret {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := Open(make([]byte, 31), sealed); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a short key opened a secret: %v", err)
	}
	body := []byte(`{"id":"evt_1"}`)
	header := Sign("other", "evt_1", "2026-10-20T10:00:00Z", body) + "," + Sign(secret, "evt_1", "2026-10-20T10:00:00Z", body)
	if !Verify(secret, "evt_1", "2026-10-20T10:00:00Z", body, header) {
		t.Fatal("a rotated header did not verify with the new secret")
	}
	if Verify(secret, "evt_2", "2026-10-20T10:00:00Z", body, header) || Verify(secret, "evt_1", "2026-10-20T10:00:01Z", body, header) {
		t.Fatal("the signature does not bind the event ID and timestamp")
	}
	if Verify(secret, "evt_1", "2026-10-20T10:00:00Z", []byte(`{"id":"evt_x"}`), header) {
		t.Fatal("the signature does not bind the body")
	}
}

func TestJitteredDurationBounds(t *testing.T) {
	if jitteredDuration(0) != 0 || jitteredDuration(-time.Second) != -time.Second {
		t.Fatal("non-positive durations must pass through unchanged")
	}
	if jitteredDuration(3*time.Nanosecond) != 3*time.Nanosecond {
		t.Fatal("sub-4ns duration must pass through unchanged")
	}
	base := 2 * time.Minute
	minWant, maxWant := 90*time.Second, 150*time.Second
	seen := map[time.Duration]bool{}
	for range 100 {
		got := jitteredDuration(base)
		if got < minWant || got > maxWant {
			t.Fatalf("jitteredDuration(%s) = %s, want [%s, %s]", base, got, minWant, maxWant)
		}
		seen[got] = true
	}
	if len(seen) < 2 {
		t.Fatalf("expected jittered spread, got only %d distinct value(s)", len(seen))
	}
}

func TestDrainLoop(t *testing.T) {
	t.Run("exits immediately when idle", func(t *testing.T) {
		passes := 0
		start := time.Now()
		n, err := drainLoop(context.Background(), 5*time.Second,
			func(context.Context) (int, error) { passes++; return 0, nil },
			func(context.Context) (int, int, error) { return 0, 0, nil },
		)
		if err != nil || n != 0 || passes != 1 {
			t.Fatalf("got n=%d passes=%d err=%v, want 0, 1, nil", n, passes, err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("idle drain slept for %v", elapsed)
		}
	})

	t.Run("drains multiple batches including failed deliveries followed by healthy ones", func(t *testing.T) {
		fanoutCounts := []int{2, 0, 0, 0}
		attemptedCounts := []int{2, 50, 3, 0}
		sentCounts := []int{2, 0, 3, 0}
		pass := 0
		n, err := drainLoop(context.Background(), 5*time.Second,
			func(context.Context) (int, error) { return fanoutCounts[pass], nil },
			func(context.Context) (int, int, error) {
				a, s := attemptedCounts[pass], sentCounts[pass]
				pass++
				return a, s, nil
			},
		)
		if err != nil || n != 7 || pass != 4 {
			t.Fatalf("got n=%d pass=%d err=%v, want 7, 4, nil", n, pass, err)
		}
	})

	t.Run("stops at maxDuration without error", func(t *testing.T) {
		passes := 0
		n, err := drainLoop(context.Background(), 0,
			func(context.Context) (int, error) { passes++; return 1, nil },
			func(context.Context) (int, int, error) { return 1, 1, nil },
		)
		if err != nil || n != 2 || passes != 1 {
			t.Fatalf("got n=%d passes=%d err=%v, want 2, 1, nil", n, passes, err)
		}
	})

	t.Run("propagates context cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		n, err := drainLoop(ctx, 5*time.Second,
			func(context.Context) (int, error) { return 1, nil },
			func(context.Context) (int, int, error) { cancel(); return 1, 1, nil },
		)
		if !errors.Is(err, context.Canceled) || n != 2 {
			t.Fatalf("got n=%d err=%v, want 2, context.Canceled", n, err)
		}
	})

	t.Run("aborts on fanout error without calling deliver", func(t *testing.T) {
		boom := errors.New("fanout failed")
		deliverCalled := false
		n, err := drainLoop(context.Background(), 5*time.Second,
			func(context.Context) (int, error) { return 0, boom },
			func(context.Context) (int, int, error) { deliverCalled = true; return 0, 0, nil },
		)
		if !errors.Is(err, boom) || n != 0 || deliverCalled {
			t.Fatalf("got n=%d deliverCalled=%v err=%v", n, deliverCalled, err)
		}
	})

	t.Run("aborts on deliver error", func(t *testing.T) {
		boom := errors.New("deliver failed")
		n, err := drainLoop(context.Background(), 5*time.Second,
			func(context.Context) (int, error) { return 1, nil },
			func(context.Context) (int, int, error) { return 1, 0, boom },
		)
		if !errors.Is(err, boom) || n != 0 {
			t.Fatalf("got n=%d err=%v, want 0, boom", n, err)
		}
	})
}

func TestTenantScopedSealingAndLegacyFallback(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	sealedV2, err := SealForTenant(key, "org_alpha", "webhook_subscription", "whsec_tenant_alpha_123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealedV2, "v2.") {
		t.Fatalf("expected v2 prefix, got %q", sealedV2)
	}
	got, err := OpenForTenant(key, "org_alpha", "webhook_subscription", sealedV2)
	if err != nil || got != "whsec_tenant_alpha_123" {
		t.Fatalf("OpenForTenant round-trip failed: got=%q err=%v", got, err)
	}
	// Cross-tenant or cross-purpose decryption MUST fail.
	if _, err := OpenForTenant(key, "org_beta", "webhook_subscription", sealedV2); err == nil {
		t.Fatal("cross-tenant AAD tamper was accepted")
	}
	if _, err := OpenForTenant(key, "org_alpha", "frontend_token", sealedV2); err == nil {
		t.Fatal("cross-purpose AAD tamper was accepted")
	}
	// Legacy v1 ciphertext opens seamlessly via OpenForTenant for zero-downtime migration.
	sealedV1, err := Seal(key, "whsec_legacy_v1")
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := OpenForTenant(key, "org_alpha", "webhook_subscription", sealedV1)
	if err != nil || legacy != "whsec_legacy_v1" {
		t.Fatalf("legacy v1 fallback failed: got=%q err=%v", legacy, err)
	}
}

type webhookStubExec struct {
	query string
	args  []driver.NamedValue
}

type webhookStubState struct {
	mu           sync.Mutex
	dueIDs       []string
	claimRow     []driver.Value
	panicOnClaim bool
	execs        []webhookStubExec
}

type webhookStubConnector struct{ state *webhookStubState }

func (c *webhookStubConnector) Connect(context.Context) (driver.Conn, error) {
	return &webhookStubConn{state: c.state}, nil
}
func (c *webhookStubConnector) Driver() driver.Driver { return nil }

type webhookStubConn struct{ state *webhookStubState }

func (c *webhookStubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *webhookStubConn) Close() error                        { return nil }
func (c *webhookStubConn) Begin() (driver.Tx, error)           { return &webhookStubTx{}, nil }
func (c *webhookStubConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &webhookStubTx{}, nil
}
func (c *webhookStubConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	c.state.execs = append(c.state.execs, webhookStubExec{query: query, args: args})
	c.state.mu.Unlock()
	return driver.RowsAffected(1), nil
}
func (c *webhookStubConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	if strings.Contains(query, "SELECT DISTINCT ON") {
		rows := make([][]driver.Value, len(c.state.dueIDs))
		for i, id := range c.state.dueIDs {
			rows[i] = []driver.Value{id}
		}
		return &webhookStubRows{cols: []string{"id"}, rows: rows}, nil
	}
	if strings.Contains(query, "RETURNING d.id") {
		if c.state.panicOnClaim {
			panic("simulated worker panic")
		}
		return &webhookStubRows{
			cols: []string{"id", "org", "sub", "eventId", "eventType", "body", "attempts", "manual", "url", "enc", "prev", "prevExp"},
			rows: [][]driver.Value{c.state.claimRow},
		}, nil
	}
	return &webhookStubRows{cols: []string{"exists"}, rows: [][]driver.Value{{true}}}, nil
}

type webhookStubTx struct{}

func (*webhookStubTx) Commit() error   { return nil }
func (*webhookStubTx) Rollback() error { return nil }

type webhookStubRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *webhookStubRows) Columns() []string { return r.cols }
func (r *webhookStubRows) Close() error      { return nil }
func (r *webhookStubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeliverOneMalformedJSONMarksDeadWithoutHTTP(t *testing.T) {
	key := make([]byte, 32)
	sealed, err := SealForTenant(key, "org_1", "webhook_subscription", "whsec_test")
	if err != nil {
		t.Fatal(err)
	}
	state := &webhookStubState{
		claimRow: []driver.Value{
			"del_1", "org_1", "sub_1", "evt_1", PostCompleted, "{not-valid-json", int64(1), false,
			"https://hooks.example.com/events", sealed, nil, nil,
		},
	}
	db := sql.OpenDB(&webhookStubConnector{state: state})
	defer db.Close()

	var httpCalls atomic.Int32
	d := &Dispatcher{
		DB:  db,
		Key: key,
		HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return nil, errors.New("must not send HTTP for malformed JSON")
		})},
	}
	ok, err := d.deliverOne(context.Background(), "del_1")
	if ok || err != nil {
		t.Fatalf("deliverOne malformed JSON = (%v, %v), want (false, nil)", ok, err)
	}
	if httpCalls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for malformed payload, got %d", httpCalls.Load())
	}
	sawAttemptInvalid := false
	sawDeadUpdate := false
	for _, ex := range state.execs {
		if strings.Contains(ex.query, "INSERT INTO webhook_delivery_attempt") {
			for _, a := range ex.args {
				if a.Value == ErrorInvalidPayload {
					sawAttemptInvalid = true
				}
			}
		}
		if strings.Contains(ex.query, "status = 'DEAD'") {
			sawDeadUpdate = true
		}
	}
	if !sawAttemptInvalid || !sawDeadUpdate {
		t.Fatalf("expected attempt with %q and DEAD delivery update, got attemptInvalid=%v deadUpdate=%v execs=%d",
			ErrorInvalidPayload, sawAttemptInvalid, sawDeadUpdate, len(state.execs))
	}
}

func TestDeliverOneSIGTERMLeavesLeaseInsteadOfMarkingDead(t *testing.T) {
	key := make([]byte, 32)
	sealed, err := SealForTenant(key, "org_1", "webhook_subscription", "whsec_test")
	if err != nil {
		t.Fatal(err)
	}
	state := &webhookStubState{
		claimRow: []driver.Value{
			"del_manual", "org_1", "sub_1", "evt_1", PostCompleted, `{"id":"evt_1"}`, int64(1), true,
			"https://hooks.example.com/events", sealed, nil, nil,
		},
	}
	db := sql.OpenDB(&webhookStubConnector{state: state})
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	d := &Dispatcher{
		DB:  db,
		Key: key,
		HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cancel()
			return nil, req.Context().Err()
		})},
	}
	ok, err := d.deliverOne(ctx, "del_manual")
	if ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("deliverOne cancelled mid-send = (%v, %v), want (false, context.Canceled)", ok, err)
	}
	if len(state.execs) != 0 {
		t.Fatalf("expected 0 record writes when SIGTERM interrupted send, got %d", len(state.execs))
	}
}

func TestDeliverBatchDoesNotDeadlockOnWorkerPanic(t *testing.T) {
	state := &webhookStubState{
		dueIDs:       []string{"d1", "d2", "d3", "d4", "d5"},
		panicOnClaim: true,
	}
	db := sql.OpenDB(&webhookStubConnector{state: state})
	defer db.Close()

	d := &Dispatcher{DB: db, Workers: 2}
	done := make(chan error, 1)
	go func() {
		_, _, err := d.deliverBatch(context.Background())
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "webhook worker panicked") {
			t.Fatalf("expected panic error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("deliverBatch deadlocked after workers panicked")
	}
}

func TestRecordLeaseFencePreventsStaleWorkerOverwrite(t *testing.T) {
	state := &webhookStubState{
		claimRow: []driver.Value{},
	}
	// Custom connector whose UPDATE webhook_delivery returns 0 rows affected
	// (simulating an expired lease already reclaimed/completed by Worker B).
	db := sql.OpenDB(&staleFenceConnector{state: state})
	defer db.Close()

	d := &Dispatcher{DB: db}
	c := claim{id: "del_stale", org: "org_1", sub: "sub_1", attempts: 1}
	if err := d.record(context.Background(), c, time.Now().UTC(), 500, ErrorHTTPStatus); err != nil {
		t.Fatalf("record failed: %v", err)
	}
	sawFencedUpdate := false
	for _, ex := range state.execs {
		if strings.Contains(ex.query, "UPDATE webhook_delivery SET") {
			if !strings.Contains(ex.query, "status = 'SENDING' AND attempts =") {
				t.Fatalf("expected lease fence predicate in UPDATE webhook_delivery, got: %s", ex.query)
			}
			sawFencedUpdate = true
		}
		if strings.Contains(ex.query, "UPDATE webhook_subscription") {
			t.Fatalf("stale worker with 0 affected rows must not mutate webhook_subscription: %s", ex.query)
		}
	}
	if !sawFencedUpdate {
		t.Fatal("expected fenced UPDATE webhook_delivery statement")
	}
}

type staleFenceConnector struct{ state *webhookStubState }

func (c *staleFenceConnector) Connect(context.Context) (driver.Conn, error) {
	return &staleFenceConn{state: c.state}, nil
}
func (*staleFenceConnector) Driver() driver.Driver { return nil }

type staleFenceConn struct{ state *webhookStubState }

func (*staleFenceConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*staleFenceConn) Close() error                        { return nil }
func (*staleFenceConn) Begin() (driver.Tx, error)           { return &webhookStubTx{}, nil }
func (*staleFenceConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &webhookStubTx{}, nil
}
func (c *staleFenceConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	c.state.execs = append(c.state.execs, webhookStubExec{query: query, args: args})
	c.state.mu.Unlock()
	if strings.Contains(query, "UPDATE webhook_delivery SET") {
		return driver.RowsAffected(0), nil
	}
	return driver.RowsAffected(1), nil
}
