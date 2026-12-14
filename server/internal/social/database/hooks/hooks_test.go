package hooks_test

import (
	"bytes"
	"context"
	stdsql "database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/credentialcipher"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/integration"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/google/uuid"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// recordedQuery captures a SQL statement and its arguments executed through mockDriver.
type recordedQuery struct {
	query string
	args  []any
}

type mockRows struct {
	cols   []string
	data   [][]any
	cursor int
}

func (r *mockRows) Close() error                               { return nil }
func (r *mockRows) ColumnTypes() ([]*stdsql.ColumnType, error) { return nil, nil }
func (r *mockRows) Columns() ([]string, error)                 { return r.cols, nil }
func (r *mockRows) Err() error                                 { return nil }
func (r *mockRows) NextResultSet() bool                        { return false }
func (r *mockRows) Next() bool {
	if r.cursor >= len(r.data) {
		return false
	}
	r.cursor++
	return true
}

func (r *mockRows) Scan(dest ...any) error {
	row := r.data[r.cursor-1]
	for i := range dest {
		if i >= len(row) {
			break
		}
		assignScanValue(dest[i], row[i])
	}
	return nil
}

func assignScanValue(dst, src any) {
	switch d := dst.(type) {
	case *stdsql.NullString:
		if src == nil {
			d.Valid = false
		} else if s, ok := src.(string); ok {
			d.String = s
			d.Valid = true
		}
	case *stdsql.NullBool:
		if src == nil {
			d.Valid = false
		} else if b, ok := src.(bool); ok {
			d.Bool = b
			d.Valid = true
		}
	case *stdsql.NullInt64:
		if src == nil {
			d.Valid = false
		} else if n, ok := src.(int64); ok {
			d.Int64 = n
			d.Valid = true
		} else if n, ok := src.(int); ok {
			d.Int64 = int64(n)
			d.Valid = true
		}
	case *stdsql.NullTime:
		if src == nil {
			d.Valid = false
		} else if ts, ok := src.(time.Time); ok {
			d.Time = ts
			d.Valid = true
		}
	case *string:
		if s, ok := src.(string); ok {
			*d = s
		}
	case *int64:
		if n, ok := src.(int64); ok {
			*d = n
		}
	case *[]byte:
		if b, ok := src.([]byte); ok {
			*d = b
		}
	}
}

type mockDriver struct {
	mu           sync.Mutex
	queries      []recordedQuery
	execs        []recordedQuery
	queryHandler func(query string, args []any) (*mockRows, error)
	execHandler  func(query string, args []any) (int64, error)
	commitErr    error
	lastTx       *mockTx
}

func (d *mockDriver) Dialect() string { return dialect.Postgres }
func (d *mockDriver) Close() error    { return nil }

func (d *mockDriver) Exec(_ context.Context, query string, args, v any) error {
	d.mu.Lock()
	argSlice, _ := args.([]any)
	d.execs = append(d.execs, recordedQuery{query: query, args: append([]any(nil), argSlice...)})
	handler := d.execHandler
	d.mu.Unlock()

	var affected int64 = 1
	if handler != nil {
		var err error
		affected, err = handler(query, argSlice)
		if err != nil {
			return err
		}
	}
	if res, ok := v.(*stdsql.Result); ok {
		*res = mockResult(affected)
	}
	return nil
}

func (d *mockDriver) Query(_ context.Context, query string, args, v any) error {
	d.mu.Lock()
	argSlice, _ := args.([]any)
	d.queries = append(d.queries, recordedQuery{query: query, args: append([]any(nil), argSlice...)})
	handler := d.queryHandler
	d.mu.Unlock()

	rows := &mockRows{}
	if handler != nil {
		var err error
		rows, err = handler(query, argSlice)
		if err != nil {
			return err
		}
	}
	if target, ok := v.(*entsql.Rows); ok {
		target.ColumnScanner = rows
	}
	return nil
}

func (d *mockDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	return d.BeginTx(ctx, nil)
}

func (d *mockDriver) BeginTx(_ context.Context, _ *entsql.TxOptions) (dialect.Tx, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx := &mockTx{drv: d, commitErr: d.commitErr}
	d.lastTx = tx
	return tx, nil
}

type mockTx struct {
	drv        *mockDriver
	commitErr  error
	committed  bool
	rolledBack bool
}

func (t *mockTx) Exec(ctx context.Context, query string, args, v any) error {
	return t.drv.Exec(ctx, query, args, v)
}

func (t *mockTx) Query(ctx context.Context, query string, args, v any) error {
	return t.drv.Query(ctx, query, args, v)
}

func (t *mockTx) Commit() error {
	if t.commitErr != nil {
		return t.commitErr
	}
	t.committed = true
	return nil
}

func (t *mockTx) Rollback() error {
	t.rolledBack = true
	return nil
}

type mockResult int64

func (r mockResult) LastInsertId() (int64, error) { return 0, nil }
func (r mockResult) RowsAffected() (int64, error) { return int64(r), nil }

func newTestClient(drv dialect.Driver, hks ...ent.Hook) *ent.Client {
	c := ent.NewClient(ent.Driver(drv))
	if len(hks) > 0 {
		c.Use(hks...)
	}
	return c
}

func sysCtx() context.Context {
	return tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{
		Reason: "test:social-hooks",
		Source: "hooks_test",
	})
}

func setTestEncryptionKey(t *testing.T) {
	t.Helper()
	t.Setenv("PLATFORM_SOCIAL_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
}

func TestObservabilityHookEmitsSpanAndSlowWarningWithoutLeakingSecrets(t *testing.T) {
	setTestEncryptionKey(t)

	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	step := 0
	clock := func() time.Time {
		step++
		if step == 1 {
			return base
		}
		return base.Add(350 * time.Millisecond) // exceeds 250ms default threshold
	}

	drv := &mockDriver{}
	client := newTestClient(drv, hooks.ObservabilityHook(
		hooks.WithObservabilityTracer(tp.Tracer("test")),
		hooks.WithObservabilityLogger(logger),
		hooks.WithObservabilityClock(clock),
	))

	secretToken := "super-secret-oauth-token-xyz123"
	secretRefresh := "super-secret-refresh-token-abc789"
	secretDetails := `{"password":"top-secret-password-999"}`

	ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID:       "plat_org_1",
		SocialOrganizationID: "soc_org_1",
		UserID:               "user_1",
		RequestID:            "req_obs_1",
	})

	_, err := client.Integration.Create().
		SetOrganizationID("soc_org_1").
		SetInternalID("ext_1").
		SetName("X").
		SetProviderIdentifier("x").
		SetType("social").
		SetToken(secretToken).
		SetRefreshToken(&secretRefresh).
		SetCustomInstanceDetails(secretDetails).
		Save(ctx)
	if err != nil {
		t.Fatalf("unexpected create error: %v", err)
	}

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	if spans[0].Name != "ent.mutate.social.Integration.OpCreate" {
		t.Errorf("span name = %q, want ent.mutate.social.Integration.OpCreate", spans[0].Name)
	}
	attrMap := map[string]any{}
	for _, a := range spans[0].Attributes {
		attrMap[string(a.Key)] = a.Value.AsInterface()
	}
	if attrMap["ent.domain"] != "social" || attrMap["ent.entity"] != "Integration" || attrMap["ent.org_id"] != "soc_org_1" {
		t.Errorf("unexpected span attributes: %+v", attrMap)
	}

	logged := logBuf.String()
	if !strings.Contains(logged, "slow social ent mutation") {
		t.Fatalf("expected slow-mutation warning log, got: %s", logged)
	}
	if !strings.Contains(logged, "req_obs_1") || !strings.Contains(logged, "token[redacted]") {
		t.Errorf("expected request_id and redacted field label in log, got: %s", logged)
	}
	for _, leaked := range []string{secretToken, secretRefresh, secretDetails, "top-secret-password"} {
		if strings.Contains(logged, leaked) {
			t.Fatalf("sensitive value %q leaked into slow-mutation log: %s", leaked, logged)
		}
	}
}

func TestObservabilityHookSanitizesSensitiveValuesInErrors(t *testing.T) {
	setTestEncryptionKey(t)

	secretToken := "very-secret-access-token-value"
	drv := &mockDriver{
		execHandler: func(string, []any) (int64, error) {
			return 0, errors.New("driver error leaking " + secretToken)
		},
	}
	client := newTestClient(drv, hooks.ObservabilityHook())

	_, err := client.Integration.Create().
		SetOrganizationID("soc_org_1").
		SetInternalID("ext_1").
		SetName("X").
		SetProviderIdentifier("x").
		SetType("social").
		SetToken(secretToken).
		Save(sysCtx())
	if err == nil {
		t.Fatal("expected error from driver")
	}
	if strings.Contains(err.Error(), secretToken) {
		t.Fatalf("sensitive token leaked in returned error: %v", err)
	}
	if !strings.Contains(err.Error(), hooks.RedactedPlaceholder) || !hooks.IsRedactedError(err) {
		t.Fatalf("expected redacted error placeholder, got: %v", err)
	}
}

func TestTenantGuardHookEnforcesOrgIDAndShortOrgIDAndBlocksCrossOrgReassignment(t *testing.T) {
	setTestEncryptionKey(t)

	t.Run("rejects blank organization_id on create even without viewer", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.TenantGuardHook())

		_, err := client.Post.Create().
			SetOrganizationID("   ").
			SetIntegrationID("int_1").
			SetContent("hello").
			SetGroup("g1").
			SetPublishDate(time.Now().UTC()).
			Save(context.Background())
		if !errors.Is(err, hooks.ErrEmptyOrganizationID) {
			t.Fatalf("expected ErrEmptyOrganizationID, got %v", err)
		}
	})

	t.Run("rejects blank org_id on Tags create even without viewer", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.TenantGuardHook())

		_, err := client.Tags.Create().
			SetName("launch").
			SetColor("#000").
			SetOrgID("").
			Save(context.Background())
		if !errors.Is(err, hooks.ErrEmptyOrganizationID) {
			t.Fatalf("expected ErrEmptyOrganizationID for Tags.org_id, got %v", err)
		}
	})

	t.Run("enforces TenantViewer SocialOrganizationID on organization_id and org_id create", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.TenantGuardHook())

		ctxA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
			OrganizationID:       "plat_A",
			SocialOrganizationID: "soc_A",
		})

		// Mismatched organization_id -> rejected
		_, err := client.Media.Create().
			SetName("pic.png").
			SetPath("/pic.png").
			SetOrganizationID("soc_B").
			Save(ctxA)
		if !errors.Is(err, hooks.ErrTenantMismatch) {
			t.Fatalf("expected ErrTenantMismatch on Media, got %v", err)
		}

		// Mismatched org_id -> rejected
		_, err = client.Customer.Create().
			SetName("Client B").
			SetOrgID("soc_B").
			Save(ctxA)
		if !errors.Is(err, hooks.ErrTenantMismatch) {
			t.Fatalf("expected ErrTenantMismatch on Customer.org_id, got %v", err)
		}

		// Matching org_id -> allowed
		_, err = client.Customer.Create().
			SetName("Client A").
			SetOrgID("soc_A").
			Save(ctxA)
		if err != nil {
			t.Fatalf("expected matching org_id to succeed, got %v", err)
		}
	})

	t.Run("blocks cross-org reassignment on UpdateOne but allows same-org rewrite and OrgTransfer", func(t *testing.T) {
		drv := &mockDriver{
			queryHandler: func(query string, _ []any) (*mockRows, error) {
				if strings.HasPrefix(query, "SELECT ") && strings.Contains(query, `FROM "Integration"`) {
					return &mockRows{
						cols: []string{"id", "organizationId"},
						data: [][]any{{"int_1", "soc_A"}},
					}, nil
				}
				return &mockRows{
					cols: []string{"id", "organizationId"},
					data: [][]any{{"int_1", "soc_A"}},
				}, nil
			},
		}
		client := newTestClient(drv, hooks.TenantGuardHook())

		// Reassigning soc_A -> soc_B without OrgTransfer is blocked (even for SystemViewer).
		_, err := client.Integration.UpdateOneID("int_1").
			SetOrganizationID("soc_B").
			Save(sysCtx())
		if !errors.Is(err, hooks.ErrCrossOrgReassignment) {
			t.Fatalf("expected ErrCrossOrgReassignment, got %v", err)
		}

		// Re-setting same org soc_A -> soc_A is permitted (preserves integration/repository.go UpdateIntegration).
		_, err = client.Integration.UpdateOneID("int_1").
			SetOrganizationID("soc_A").
			SetName("Renamed").
			Save(sysCtx())
		if err != nil {
			t.Fatalf("expected same-org update to succeed, got %v", err)
		}

		// Explicit OrgTransfer permits cross-org move.
		transferCtx := tenantctx.WithOrgTransfer(sysCtx())
		_, err = client.Integration.UpdateOneID("int_1").
			SetOrganizationID("soc_B").
			Save(transferCtx)
		if err != nil {
			t.Fatalf("expected OrgTransfer to permit reassignment, got %v", err)
		}
	})

	t.Run("scopes delete predicates to TenantViewer SocialOrganizationID", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.TenantGuardHook())

		ctxA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
			OrganizationID:       "plat_A",
			SocialOrganizationID: "soc_A",
		})
		if err := client.Customer.DeleteOneID("cust_1").Exec(ctxA); err != nil {
			t.Fatalf("unexpected delete error: %v", err)
		}
		if len(drv.execs) != 1 || !strings.Contains(drv.execs[0].query, `"orgId"`) {
			t.Fatalf("expected delete SQL to be scoped by orgId, got: %+v", drv.execs)
		}
	})

	t.Run("fails closed when TenantViewer has empty SocialOrganizationID even with platform OrganizationID", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.TenantGuardHook())

		emptySocialCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
			OrganizationID:       "plat_A",
			SocialOrganizationID: "",
		})
		_, err := client.Integration.Create().
			SetOrganizationID("plat_A").
			SetInternalID("ext_1").
			SetName("X").
			SetProviderIdentifier("x").
			SetType("social").
			SetToken("tok").
			Save(emptySocialCtx)
		if !errors.Is(err, tenantctx.ErrMissingSocialOrganizationID) {
			t.Fatalf("expected ErrMissingSocialOrganizationID, got %v", err)
		}
		if len(drv.execs) != 0 {
			t.Fatalf("expected zero SQL execs on empty SocialOrganizationID, got %d", len(drv.execs))
		}
	})
}

func TestInputHygieneHookIDGenerationUTCNormalizationAndNULRejection(t *testing.T) {
	setTestEncryptionKey(t)

	t.Run("generates CUID for Integration and UUID for Webhooks when unset, preserves explicit ID", func(t *testing.T) {
		drv := &mockDriver{}
		var capturedIntID, capturedWebhookID, capturedExplicitID string
		client := newTestClient(drv,
			hooks.InputHygieneHook(),
			func(next ent.Mutator) ent.Mutator {
				return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
					if idm, ok := m.(interface{ ID() (string, bool) }); ok {
						id, _ := idm.ID()
						switch m.Type() {
						case ent.TypeIntegration:
							capturedIntID = id
						case ent.TypeWebhooks:
							if capturedWebhookID == "" {
								capturedWebhookID = id
							} else {
								capturedExplicitID = id
							}
						}
					}
					return next.Mutate(ctx, m)
				})
			},
		)

		_, err := client.Integration.Create().
			SetOrganizationID("soc_1").
			SetInternalID("ext_1").
			SetName("X").
			SetProviderIdentifier("x").
			SetType("social").
			SetToken("tok").
			Save(sysCtx())
		if err != nil {
			t.Fatalf("integration create: %v", err)
		}
		if capturedIntID == "" || !strings.HasPrefix(capturedIntID, "c") {
			t.Errorf("expected generated CUID for Integration, got %q", capturedIntID)
		}

		_, err = client.Webhooks.Create().
			SetOrganizationID("soc_1").
			SetName("wh").
			SetURL("https://hooks.example.com/events").
			Save(sysCtx())
		if err != nil {
			t.Fatalf("webhook create: %v", err)
		}
		if _, parseErr := uuid.Parse(capturedWebhookID); parseErr != nil {
			t.Errorf("expected generated UUID for Webhooks, got %q (%v)", capturedWebhookID, parseErr)
		}

		_, err = client.Webhooks.Create().
			SetID("custom-webhook-id").
			SetOrganizationID("soc_1").
			SetName("wh2").
			SetURL("https://hooks.example.com/events2").
			Save(sysCtx())
		if err != nil {
			t.Fatalf("webhook create explicit id: %v", err)
		}
		if capturedExplicitID != "custom-webhook-id" {
			t.Errorf("explicit ID was overwritten: got %q", capturedExplicitID)
		}
	})

	t.Run("normalizes non-UTC timestamps to UTC", func(t *testing.T) {
		drv := &mockDriver{}
		est := time.FixedZone("EST", -5*3600)
		nonUTC := time.Date(2026, 5, 10, 8, 30, 0, 0, est)
		var observedCreated, observedPublish time.Time

		client := newTestClient(drv,
			hooks.InputHygieneHook(),
			func(next ent.Mutator) ent.Mutator {
				return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
					if pm, ok := m.(*ent.PostMutation); ok {
						observedCreated, _ = pm.CreatedAt()
						observedPublish, _ = pm.PublishDate()
					}
					return next.Mutate(ctx, m)
				})
			},
		)

		_, err := client.Post.Create().
			SetOrganizationID("soc_1").
			SetIntegrationID("int_1").
			SetContent("launch").
			SetGroup("g1").
			SetCreatedAt(nonUTC).
			SetPublishDate(nonUTC).
			Save(sysCtx())
		if err != nil {
			t.Fatalf("post create: %v", err)
		}
		if observedCreated.Location() != time.UTC || !observedCreated.Equal(nonUTC) {
			t.Errorf("created_at not normalized to UTC: %v (%v)", observedCreated, observedCreated.Location())
		}
		if observedPublish.Location() != time.UTC || !observedPublish.Equal(nonUTC) {
			t.Errorf("publish_date not normalized to UTC: %v (%v)", observedPublish, observedPublish.Location())
		}
	})

	t.Run("rejects NUL bytes without echoing sensitive values", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.InputHygieneHook())

		secretWithNUL := "secret-value-\x00-payload"
		_, err := client.Integration.Create().
			SetOrganizationID("soc_1").
			SetInternalID("ext_1").
			SetName("X").
			SetProviderIdentifier("x").
			SetType("social").
			SetToken(secretWithNUL).
			Save(context.Background())
		if !errors.Is(err, hooks.ErrNULByte) {
			t.Fatalf("expected ErrNULByte, got %v", err)
		}
		if strings.Contains(err.Error(), "secret-value") {
			t.Fatalf("sensitive value leaked in NUL-byte error: %v", err)
		}
	})
}

func TestIntegrationLifecycleHookGuardsIdentityAndActiveTokenClearing(t *testing.T) {
	setTestEncryptionKey(t)

	t.Run("rejects empty provider_identifier and internal_id on create", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.IntegrationLifecycleHook())

		_, err := client.Integration.Create().
			SetOrganizationID("soc_1").
			SetInternalID("ext_1").
			SetName("X").
			SetProviderIdentifier("   ").
			SetType("social").
			SetToken("tok").
			Save(context.Background())
		if !errors.Is(err, hooks.ErrInvalidIntegration) {
			t.Fatalf("expected ErrInvalidIntegration for blank provider_identifier, got %v", err)
		}

		_, err = client.Integration.Create().
			SetOrganizationID("soc_1").
			SetInternalID("").
			SetName("X").
			SetProviderIdentifier("x").
			SetType("social").
			SetToken("tok").
			Save(context.Background())
		if !errors.Is(err, hooks.ErrInvalidIntegration) {
			t.Fatalf("expected ErrInvalidIntegration for blank internal_id, got %v", err)
		}
	})

	t.Run("blocks blanking token on active integration but allows disabled or deleted integration", func(t *testing.T) {
		oldDisabled := false
		var oldDeletedAt any
		countSelects := func(qs []recordedQuery) int {
			n := 0
			for _, q := range qs {
				if strings.HasPrefix(q.query, "SELECT ") {
					n++
				}
			}
			return n
		}
		drv := &mockDriver{
			queryHandler: func(query string, _ []any) (*mockRows, error) {
				if strings.HasPrefix(query, "SELECT ") && strings.Contains(query, `FROM "Integration"`) {
					return &mockRows{
						cols: []string{"id", "disabled", "deletedAt"},
						data: [][]any{{"int_1", oldDisabled, oldDeletedAt}},
					}, nil
				}
				return &mockRows{
					cols: []string{"id"},
					data: [][]any{{"int_1"}},
				}, nil
			},
		}
		client := newTestClient(drv, hooks.IntegrationLifecycleHook())

		// Active non-disabled integration -> clearing/blanking token MUST fail.
		_, err := client.Integration.UpdateOneID("int_1").
			SetToken("").
			Save(sysCtx())
		if !errors.Is(err, hooks.ErrTokenRequired) {
			t.Fatalf("expected ErrTokenRequired on active integration, got %v", err)
		}

		// Simultaneous SetDisabled(true) -> allowed without extra OldField SELECT
		// (only Ent's single post-update node reload SELECT executes; 0 OldField SELECTs).
		drv.queries = nil
		err = client.Integration.UpdateOneID("int_1").
			SetDisabled(true).
			SetToken("").
			Exec(sysCtx())
		if err != nil {
			t.Fatalf("expected blanking token while disabling to succeed, got %v", err)
		}
		if got := countSelects(drv.queries); got != 1 {
			t.Errorf("expected exactly 1 post-update reload SELECT (0 OldField SELECTs) when SetDisabled(true), got %d", got)
		}

		// Already-disabled integration -> allowed (performs 1 OldField SELECT + 1 post-update reload SELECT = 2).
		oldDisabled = true
		drv.queries = nil
		err = client.Integration.UpdateOneID("int_1").
			SetToken("").
			Exec(sysCtx())
		if err != nil {
			t.Fatalf("expected blanking token on already-disabled integration to succeed, got %v", err)
		}
		if got := countSelects(drv.queries); got != 2 {
			t.Errorf("expected 2 SELECTs (1 OldField + 1 reload) when blanking token without SetDisabled, got %d", got)
		}

		// Unrelated update (SetName) triggers ZERO OldField SELECTs (only 1 post-update reload SELECT).
		oldDisabled = false
		drv.queries = nil
		err = client.Integration.UpdateOneID("int_1").
			SetName("New Name").
			Exec(sysCtx())
		if err != nil {
			t.Fatalf("expected unrelated update to succeed, got %v", err)
		}
		if got := countSelects(drv.queries); got != 1 {
			t.Errorf("unrelated update triggered unexpected OldField SELECT: got %d SELECTs, want 1 reload SELECT", got)
		}
	})

	t.Run("preserves credential.go ValueScannerFunc encryption on Integration token writes", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.DefaultHooks()...)

		plainToken := "plain-oauth-access-token"
		plainRefresh := "plain-oauth-refresh-token"
		_, err := client.Integration.Create().
			SetOrganizationID("soc_1").
			SetInternalID("ext_1").
			SetName("X").
			SetProviderIdentifier("x").
			SetType("social").
			SetToken(plainToken).
			SetRefreshToken(&plainRefresh).
			Save(sysCtx())
		if err != nil {
			t.Fatalf("create failed: %v", err)
		}
		if len(drv.execs) == 0 {
			t.Fatal("expected INSERT SQL execution")
		}
		var foundSealedToken, foundSealedRefresh bool
		for _, arg := range drv.execs[0].args {
			s, ok := arg.(string)
			if !ok {
				continue
			}
			if strings.Contains(s, plainToken) || strings.Contains(s, plainRefresh) {
				t.Fatalf("plaintext credential reached SQL driver: %q", s)
			}
			if credentialcipher.IsSealed(s) {
				if opened, openErr := credentialcipher.Open(s, "integration.token"); openErr == nil && opened == plainToken {
					foundSealedToken = true
				}
				if opened, openErr := credentialcipher.Open(s, "integration.refresh_token"); openErr == nil && opened == plainRefresh {
					foundSealedRefresh = true
				}
			}
		}
		if !foundSealedToken || !foundSealedRefresh {
			t.Fatalf("expected both token and refresh_token to be sealed by credential.go ValueScannerFunc (token=%v refresh=%v)", foundSealedToken, foundSealedRefresh)
		}
	})
}

func TestSoftDeleteHookRewritesDeleteUnlessSkipSoftDelete(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)

	t.Run("rewrites DeleteOneID and Delete to UPDATE deletedAt = NOW() UTC", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.SoftDeleteHook(hooks.WithSoftDeleteClock(func() time.Time { return fixedNow })))

		if err := client.Post.DeleteOneID("post_1").Exec(sysCtx()); err != nil {
			t.Fatalf("soft delete failed: %v", err)
		}
		if len(drv.execs) != 1 {
			t.Fatalf("expected 1 SQL exec, got %d", len(drv.execs))
		}
		q := drv.execs[0].query
		if !strings.HasPrefix(q, `UPDATE "Post" SET `) || !strings.Contains(q, `"deletedAt" =`) {
			t.Fatalf("expected DELETE to be rewritten to UPDATE deletedAt, got: %s", q)
		}
		if !strings.Contains(q, `"deletedAt" IS NULL`) {
			t.Fatalf("expected soft-delete UPDATE to guard deletedAt IS NULL, got: %s", q)
		}
	})

	t.Run("SkipSoftDelete executes hard DELETE", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.SoftDeleteHook(hooks.WithSoftDeleteClock(func() time.Time { return fixedNow })))

		ctx := tenantctx.WithSkipSoftDelete(sysCtx())
		if err := client.Post.DeleteOneID("post_1").Exec(ctx); err != nil {
			t.Fatalf("hard delete failed: %v", err)
		}
		if len(drv.execs) != 1 || !strings.HasPrefix(drv.execs[0].query, `DELETE FROM "Post"`) {
			t.Fatalf("expected hard DELETE with SkipSoftDelete, got: %+v", drv.execs)
		}
	})

	t.Run("tenant-scoped option preserves hard delete for SystemViewer and soft-deletes with TenantViewer", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, hooks.SoftDeleteHook(
			hooks.WithSoftDeleteClock(func() time.Time { return fixedNow }),
			hooks.WithSoftDeleteTenantScopedEntities(ent.TypeIntegration),
		))

		// With SystemViewer (not TenantViewer) -> hard DELETE when tenant-scoped option is enabled.
		if err := client.Integration.DeleteOneID("int_1").Exec(sysCtx()); err != nil {
			t.Fatalf("system delete failed: %v", err)
		}
		if !strings.HasPrefix(drv.execs[0].query, `DELETE FROM "Integration"`) {
			t.Fatalf("expected hard DELETE with SystemViewer, got: %s", drv.execs[0].query)
		}

		// With TenantViewer -> soft DELETE.
		ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
			OrganizationID:       "plat_1",
			SocialOrganizationID: "soc_1",
		})
		if err := client.Integration.DeleteOneID("int_2").Exec(ctx); err != nil {
			t.Fatalf("tenant soft delete failed: %v", err)
		}
		if !strings.HasPrefix(drv.execs[1].query, `UPDATE "Integration" SET `) || !strings.Contains(drv.execs[1].query, `"deletedAt" =`) {
			t.Fatalf("expected soft-delete UPDATE with TenantViewer, got: %s", drv.execs[1].query)
		}
	})
}

func TestSecurityAuditHookEmitsStructuredEventsAfterCommitWithZeroCredentialLeakage(t *testing.T) {
	setTestEncryptionKey(t)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	var events []hooks.SecurityAuditEvent

	drv := &mockDriver{
		queryHandler: func(query string, _ []any) (*mockRows, error) {
			return &mockRows{
				cols: []string{"id"},
				data: [][]any{{"int_1"}},
			}, nil
		},
	}
	client := newTestClient(drv, hooks.SecurityAuditHook(
		hooks.WithAuditLogger(logger),
		hooks.WithSecurityAuditSink(func(_ context.Context, ev hooks.SecurityAuditEvent) {
			events = append(events, ev)
		}),
	))

	ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID:       "plat_1",
		SocialOrganizationID: "soc_1",
		UserID:               "usr_1",
		ActorKind:            tenantctx.ActorKindSession,
		RequestID:            "req_sec_1",
	})

	secretTok := "secret-token-never-log"
	secretClient := "oauth-client-secret-never-log"

	// 1. Standalone Integration connect.
	_, err := client.Integration.Create().
		SetOrganizationID("soc_1").
		SetInternalID("ext_1").
		SetName("X").
		SetProviderIdentifier("x").
		SetType("social").
		SetToken(secretTok).
		Save(ctx)
	if err != nil {
		t.Fatalf("integration create: %v", err)
	}

	// 2. Integration token refresh.
	_, err = client.Integration.UpdateOneID("int_1").
		SetToken("refreshed-secret-token-never-log").
		Save(ctx)
	if err != nil {
		t.Fatalf("integration refresh: %v", err)
	}

	// 3. Integration disable.
	_, err = client.Integration.UpdateOneID("int_1").
		SetDisabled(true).
		Save(ctx)
	if err != nil {
		t.Fatalf("integration disable: %v", err)
	}

	// 4. OAuthApp inside rolled-back tx -> MUST NOT emit event!
	tx, err := client.Tx(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	_, err = tx.OAuthApp.Create().
		SetOrganizationID("soc_1").
		SetName("App").
		SetRedirectURL("https://app.example.com/cb").
		SetClientID("cid_1").
		SetClientSecret(secretClient).
		Save(ctx)
	if err != nil {
		t.Fatalf("oauth app create in tx: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("expected audit event in tx to defer until commit, got %d events", len(events))
	}
	_ = tx.Rollback()
	if len(events) != 3 {
		t.Fatalf("rolled-back tx must NOT emit security audit event, got %d", len(events))
	}

	// 5. OAuthAuthorization inside committed tx -> MUST emit after commit!
	tx2, err := client.Tx(ctx)
	if err != nil {
		t.Fatalf("begin tx2: %v", err)
	}
	_, err = tx2.OAuthAuthorization.Create().
		SetOauthAppID("app_1").
		SetUserID("usr_1").
		SetOrganizationID("soc_1").
		SetAccessToken("oauth-access-token-never-log").
		Save(ctx)
	if err != nil {
		t.Fatalf("oauth auth create: %v", err)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatalf("commit tx2: %v", err)
	}

	if len(events) != 4 {
		t.Fatalf("expected 4 audit events, got %d: %+v", len(events), events)
	}
	wantActions := []string{"integration.connect", "integration.token_refresh", "integration.disable", "oauth_authorization.create"}
	for i, want := range wantActions {
		if events[i].Action != want {
			t.Errorf("event[%d].Action = %q, want %q", i, events[i].Action, want)
		}
		if events[i].RequestID != "req_sec_1" || events[i].SocialOrgID != "soc_1" {
			t.Errorf("event[%d] missing correlation metadata: %+v", i, events[i])
		}
	}

	logged := logBuf.String()
	for _, forbidden := range []string{secretTok, "refreshed-secret-token-never-log", secretClient, "oauth-access-token-never-log"} {
		if strings.Contains(logged, forbidden) {
			t.Fatalf("credential %q leaked into security audit log: %s", forbidden, logged)
		}
	}
}

func TestAfterCommitHookRunsOnlyAfterCommitAndNeverOnRollback(t *testing.T) {
	t.Parallel()

	var calls []string
	drv := &mockDriver{}
	client := newTestClient(drv, hooks.AfterCommitHook(func(_ context.Context, m ent.Mutation, _ ent.Value) error {
		calls = append(calls, m.Type()+":"+m.Op().String())
		return nil
	}))

	// 1. Standalone mutation -> runs immediately after success.
	if _, err := client.Organization.Create().SetName("Acme").Save(sysCtx()); err != nil {
		t.Fatalf("standalone create: %v", err)
	}
	if len(calls) != 1 || calls[0] != "Organization:OpCreate" {
		t.Fatalf("expected 1 standalone post-commit call, got %v", calls)
	}

	// 2. Rolled-back transaction -> NEVER runs.
	tx1, err := client.Tx(sysCtx())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx1.Organization.Create().SetName("RolledBack").Save(sysCtx()); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("callback must not fire before commit, got %v", calls)
	}
	if err := tx1.Rollback(); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("callback must not fire on rollback, got %v", calls)
	}

	// 3. Committed transaction -> fires strictly after commit.
	tx2, err := client.Tx(sysCtx())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx2.Organization.Create().SetName("Committed").Save(sysCtx()); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("callback must not fire before tx2.Commit, got %v", calls)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("expected callback to fire after tx2.Commit, got %v", calls)
	}

	// 4. Failed commit -> NEVER runs.
	drv.commitErr = errors.New("commit failed")
	tx3, err := client.Tx(sysCtx())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx3.Organization.Create().SetName("FailedCommit").Save(sysCtx()); err != nil {
		t.Fatal(err)
	}
	if err := tx3.Commit(); err == nil {
		t.Fatal("expected commit error")
	}
	if len(calls) != 2 {
		t.Fatalf("callback must not fire when Commit fails, got %v", calls)
	}
}

func TestSSRFValidationHookBlocksPrivateTargetsAndPreservesEncryptedCustomDetails(t *testing.T) {
	setTestEncryptionKey(t)

	drv := &mockDriver{}
	client := newTestClient(drv, hooks.SSRFValidationHook())

	blockedWebhookURLs := []string{
		"http://hooks.example.com/insecure",
		"https://127.0.0.1/hook",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.5/internal",
		"https://localhost/admin",
		"https://redis.internal/flush",
		"https://user:pass@hooks.example.com/cb",
		"file:///etc/passwd",
	}
	for _, u := range blockedWebhookURLs {
		_, err := client.Webhooks.Create().
			SetOrganizationID("soc_1").
			SetName("bad").
			SetURL(u).
			Save(context.Background())
		if !errors.Is(err, hooks.ErrBlockedURL) {
			t.Errorf("expected ErrBlockedURL for webhook %q, got %v", u, err)
		}
	}

	// Public HTTPS webhook succeeds.
	if _, err := client.Webhooks.Create().
		SetOrganizationID("soc_1").
		SetName("good").
		SetURL("https://hooks.example.com/webhooks/shots").
		Save(sysCtx()); err != nil {
		t.Fatalf("expected public HTTPS webhook to succeed, got %v", err)
	}

	// Plaintext JSON custom_instance_details with private SSRF URL -> blocked WITHOUT leaking secret!
	badDetails := `{"url":"http://169.254.169.254/latest","password":"never-leak-this-secret"}`
	_, err := client.Integration.Create().
		SetOrganizationID("soc_1").
		SetInternalID("ext_1").
		SetName("Mastodon").
		SetProviderIdentifier("mastodon-custom").
		SetType("social").
		SetToken("tok").
		SetCustomInstanceDetails(badDetails).
		Save(context.Background())
	if !errors.Is(err, hooks.ErrBlockedURL) {
		t.Fatalf("expected ErrBlockedURL for private custom_instance_details, got %v", err)
	}
	if strings.Contains(err.Error(), "never-leak-this-secret") {
		t.Fatalf("secret leaked in SSRF error: %v", err)
	}

	// Encrypted/sealed or opaque fixture custom_instance_details -> allowed!
	sealed, err := credentialcipher.Seal(`{"url":"https://mastodon.social"}`, "custom-instance")
	if err != nil {
		t.Fatal(err)
	}
	for _, okDetails := range []string{sealed, "private-details-fixture", `{"url":"https://mastodon.social"}`} {
		_, err := client.Integration.Create().
			SetOrganizationID("soc_1").
			SetInternalID("ext_2").
			SetName("Mastodon").
			SetProviderIdentifier("mastodon-custom").
			SetType("social").
			SetToken("tok").
			SetCustomInstanceDetails(okDetails).
			Save(sysCtx())
		if err != nil {
			t.Errorf("expected custom_instance_details %q to be allowed, got %v", okDetails, err)
		}
	}

	// WithSSRFAllowLoopback permits httptest loopback URLs while still blocking RFC1918/metadata.
	loopbackClient := newTestClient(&mockDriver{}, hooks.SSRFValidationHook(hooks.WithSSRFAllowLoopback(true)))
	if _, err := loopbackClient.Webhooks.Create().
		SetOrganizationID("soc_1").
		SetName("httptest").
		SetURL("http://127.0.0.1:8080/hook").
		Save(sysCtx()); err != nil {
		t.Fatalf("expected loopback URL to pass with AllowLoopback, got %v", err)
	}
	if _, err := loopbackClient.Webhooks.Create().
		SetOrganizationID("soc_1").
		SetName("metadata").
		SetURL("https://169.254.169.254/latest").
		Save(context.Background()); !errors.Is(err, hooks.ErrBlockedURL) {
		t.Fatalf("expected metadata IP to remain blocked even with AllowLoopback, got %v", err)
	}
}

func TestReadOnlyMutationHookBlocksWritesInReadOnlyOrMaintenanceMode(t *testing.T) {
	t.Parallel()

	paused := false
	drv := &mockDriver{}
	client := newTestClient(drv, hooks.ReadOnlyMutationHook(
		hooks.WithReadOnlyMutationChecker(func(context.Context) (bool, string) {
			if paused {
				return true, "MAINTENANCE_PAUSED"
			}
			return false, ""
		}),
	))

	// Normal mode succeeds.
	if _, err := client.Organization.Create().SetName("Acme").Save(sysCtx()); err != nil {
		t.Fatalf("expected write to succeed in normal mode, got %v", err)
	}

	// Context WithReadOnly blocks write.
	roCtx := hooks.WithReadOnly(sysCtx(), "diagnostic snapshot")
	if _, err := client.Organization.Create().SetName("Blocked").Save(roCtx); !errors.Is(err, hooks.ErrReadOnlyMutation) {
		t.Fatalf("expected ErrReadOnlyMutation for WithReadOnly ctx, got %v", err)
	}

	// Client-level maintenance checker blocks write.
	paused = true
	if _, err := client.Organization.Create().SetName("Blocked2").Save(sysCtx()); !errors.Is(err, hooks.ErrReadOnlyMutation) {
		t.Fatalf("expected ErrReadOnlyMutation when maintenance paused, got %v", err)
	}
}

func TestPrismaJSONMarshalHidesAllSensitiveFieldsAcrossSocialEntities(t *testing.T) {
	t.Parallel()

	refresh := "secret-refresh-token"
	details := "secret-custom-details"
	clientSecret := "secret-oauth-client"
	accessToken := "secret-oauth-access"
	authCode := "secret-oauth-code"
	password := "secret-user-password"

	entities := []struct {
		name      string
		entity    any
		forbidden []string
	}{
		{
			name: "Integration",
			entity: &ent.Integration{
				ID:                    "int_1",
				OrganizationID:        "soc_1",
				InternalID:            "ext_1",
				Name:                  "X",
				ProviderIdentifier:    "x",
				Type:                  "social",
				Token:                 "secret-access-token",
				RefreshToken:          &refresh,
				CustomInstanceDetails: &details,
			},
			forbidden: []string{"secret-access-token", refresh, details, `"token"`, `"refreshToken"`, `"customInstanceDetails"`},
		},
		{
			name: "OAuthApp",
			entity: &ent.OAuthApp{
				ID:           "app_1",
				Name:         "App",
				RedirectURL:  "https://app.example.com/cb",
				ClientID:     "cid_1",
				ClientSecret: &clientSecret,
			},
			forbidden: []string{clientSecret, `"clientSecret"`},
		},
		{
			name: "OAuthAuthorization",
			entity: &ent.OAuthAuthorization{
				ID:                "auth_1",
				OauthAppID:        "app_1",
				UserID:            "usr_1",
				OrganizationID:    "soc_1",
				AccessToken:       &accessToken,
				AuthorizationCode: &authCode,
			},
			forbidden: []string{accessToken, authCode, `"accessToken"`, `"authorizationCode"`},
		},
		{
			name: "ThirdParty",
			entity: &ent.ThirdParty{
				ID:             "tp_1",
				OrganizationID: "soc_1",
				Identifier:     "openai",
				Name:           "OpenAI",
				InternalID:     "ext",
				APIKey:         "sk-secret-third-party-key",
			},
			forbidden: []string{"sk-secret-third-party-key", `"apiKey"`},
		},
		{
			name: "User",
			entity: &ent.User{
				ID:       "usr_1",
				Email:    "a@example.com",
				Password: &password,
			},
			forbidden: []string{password, `"password"`},
		},
		{
			name: "GitHub",
			entity: &ent.GitHub{
				ID:             "gh_1",
				OrganizationID: "soc_1",
				Token:          "ghp_secret_github_token",
			},
			forbidden: []string{"ghp_secret_github_token", `"token"`},
		},
	}

	for _, tc := range entities {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.entity)
			if err != nil {
				t.Fatalf("MarshalJSON failed: %v", err)
			}
			text := string(raw)
			for _, secret := range tc.forbidden {
				if strings.Contains(text, secret) {
					t.Errorf("%s MarshalJSON leaked %q in %s", tc.name, secret, text)
				}
			}
		})
	}
}

func TestSensitiveFieldRedactionRegistry(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		entity string
		field  string
		want   bool
	}{
		{ent.TypeIntegration, integration.FieldToken, true},
		{ent.TypeIntegration, integration.FieldRefreshToken, true},
		{ent.TypeIntegration, integration.FieldCustomInstanceDetails, true},
		{ent.TypeIntegration, integration.FieldName, false},
		{ent.TypeOAuthApp, "clientSecret", true},
		{ent.TypeOAuthAuthorization, "accessToken", true},
		{ent.TypeOAuthAuthorization, "authorizationCode", true},
		{ent.TypeUser, "password", true},
		{ent.TypeThirdParty, "apiKey", true},
		{ent.TypePost, "content", false},
	} {
		if got := hooks.IsSensitiveField(tc.entity, tc.field); got != tc.want {
			t.Errorf("IsSensitiveField(%q, %q) = %v, want %v", tc.entity, tc.field, got, tc.want)
		}
		redacted := hooks.RedactFieldValue(tc.entity, tc.field, "raw-value")
		if tc.want && redacted != hooks.RedactedPlaceholder {
			t.Errorf("RedactFieldValue(%q, %q) = %v, want %q", tc.entity, tc.field, redacted, hooks.RedactedPlaceholder)
		}
		if !tc.want && redacted != "raw-value" {
			t.Errorf("RedactFieldValue(%q, %q) = %v, want raw-value", tc.entity, tc.field, redacted)
		}
	}
}
