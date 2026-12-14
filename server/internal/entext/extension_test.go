package entext_test

import (
	"context"
	stdsql "database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/dialect/sql"
	"entgo.io/ent/entc"
	"entgo.io/ent/entc/gen"
	"entgo.io/ent/entc/load"
	"entgo.io/ent/schema/field"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema/entmeta"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/entext"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

func noopGenerator() gen.Generator {
	return gen.GenerateFunc(func(*gen.Graph) error { return nil })
}

func makeSyntheticType(name, table string, immutableID bool, fields []*gen.Field, indexes []*gen.Index, anns gen.Annotations) *gen.Type {
	if anns == nil {
		anns = gen.Annotations{}
	}
	if table != "" {
		anns[entsql.Annotation{}.Name()] = map[string]any{"table": table}
	}
	idField := &gen.Field{
		Name:      "id",
		Type:      &field.TypeInfo{Type: field.TypeString},
		Immutable: immutableID,
	}
	return &gen.Type{
		Name:        name,
		ID:          idField,
		Fields:      fields,
		Indexes:     indexes,
		Annotations: anns,
		Config:      &gen.Config{Package: "example.com/ent"},
	}
}

func newGraphFromSchemas(t *testing.T, nodes ...*gen.Type) *gen.Graph {
	t.Helper()
	return &gen.Graph{
		Config: &gen.Config{
			Package: "example.com/ent",
			Target:  t.TempDir(),
		},
		Nodes: nodes,
	}
}

func TestEntmetaAnnotationsAndDecode(t *testing.T) {
	t.Parallel()

	ts := entmeta.TenantScope{Field: "organization_id"}.Merge(entmeta.TenantIndexExempt("child table")).(entmeta.TenantScope)
	if ts.Name() != entmeta.TenantScopeName || ts.Field != "organization_id" || ts.IndexExemptReason != "child table" {
		t.Fatalf("unexpected merged TenantScope: %+v", ts)
	}
	raw, err := json.Marshal(ts)
	if err != nil {
		t.Fatalf("marshal TenantScope: %v", err)
	}
	var asMap map[string]any
	if err := json.Unmarshal(raw, &asMap); err != nil {
		t.Fatalf("unmarshal TenantScope map: %v", err)
	}
	decodedTS, ok := entmeta.DecodeTenantScope(asMap)
	if !ok || decodedTS != ts {
		t.Fatalf("DecodeTenantScope(map) = (%+v, %v), want (%+v, true)", decodedTS, ok, ts)
	}

	se := entmeta.SensitiveExempt{}.Merge(entmeta.ExemptSensitive("non-secret cursor")).(entmeta.SensitiveExempt)
	if se.Name() != entmeta.SensitiveExemptName || se.Reason != "non-secret cursor" {
		t.Fatalf("unexpected merged SensitiveExempt: %+v", se)
	}
	rawSE, err := json.Marshal(se)
	if err != nil {
		t.Fatalf("marshal SensitiveExempt: %v", err)
	}
	var seMap map[string]any
	if err := json.Unmarshal(rawSE, &seMap); err != nil {
		t.Fatalf("unmarshal SensitiveExempt map: %v", err)
	}
	decodedSE, ok := entmeta.DecodeSensitiveExempt(seMap)
	if !ok || decodedSE != se {
		t.Fatalf("DecodeSensitiveExempt(map) = (%+v, %v), want (%+v, true)", decodedSE, ok, se)
	}

	cc := entmeta.CodegenConfig{Service: "product"}.Merge(entmeta.CodegenConfig{
		TenantField:         "organization_id",
		RedactedPlaceholder: "[REDACTED]",
	}).(entmeta.CodegenConfig)
	if cc.Name() != entmeta.CodegenConfigName || cc.Service != "product" || cc.TenantField != "organization_id" || cc.RedactedPlaceholder != "[REDACTED]" {
		t.Fatalf("unexpected merged CodegenConfig: %+v", cc)
	}
}

func TestRequireExplicitTableHook(t *testing.T) {
	t.Parallel()
	hook := entext.RequireExplicitTableHook()(noopGenerator())

	good := newGraphFromSchemas(t, makeSyntheticType("Widget", "widget", true, nil, nil, nil))
	if err := hook.Generate(good); err != nil {
		t.Fatalf("positive control failed: %v", err)
	}

	missing := newGraphFromSchemas(t, makeSyntheticType("MissingTable", "", true, nil, nil, nil))
	err := hook.Generate(missing)
	if err == nil || !strings.Contains(err.Error(), "MissingTable") {
		t.Fatalf("expected explicit-table error for MissingTable, got: %v", err)
	}
}

func TestRequireImmutableIDHook(t *testing.T) {
	t.Parallel()
	hook := entext.RequireImmutableIDHook()(noopGenerator())

	good := newGraphFromSchemas(t, makeSyntheticType("ImmutableThing", "immutable_thing", true, nil, nil, nil))
	if err := hook.Generate(good); err != nil {
		t.Fatalf("positive control failed: %v", err)
	}

	bad := newGraphFromSchemas(t, makeSyntheticType("MutableThing", "mutable_thing", false, nil, nil, nil))
	err := hook.Generate(bad)
	if err == nil || !strings.Contains(err.Error(), "MutableThing") {
		t.Fatalf("expected immutable-id error for MutableThing, got: %v", err)
	}
}

func TestRequireSensitiveSecretsHook(t *testing.T) {
	t.Parallel()
	hook := entext.RequireSensitiveSecretsHook()(noopGenerator())

	// Use real loaded graph node as a template to construct fields with Sensitive=true via entc/load,
	// and also test direct gen.Graph with negative controls and exemptions.
	for _, secretName := range []string{"password", "signing_secret", "api_token", "private_key", "secret_reference", "client_secret"} {
		t.Run("rejects_unmarked_"+secretName, func(t *testing.T) {
			t.Parallel()
			node := makeSyntheticType("BadSecret", "bad_secret", true, []*gen.Field{
				{Name: secretName, Type: &field.TypeInfo{Type: field.TypeString}},
			}, nil, nil)
			err := hook.Generate(newGraphFromSchemas(t, node))
			if err == nil || !strings.Contains(err.Error(), "BadSecret."+secretName) {
				t.Fatalf("expected sensitive violation for BadSecret.%s, got: %v", secretName, err)
			}
		})
	}

	t.Run("rejects_exempt_without_reason", func(t *testing.T) {
		t.Parallel()
		node := makeSyntheticType("EmptyExempt", "empty_exempt", true, []*gen.Field{
			{
				Name:        "claim_token",
				Type:        &field.TypeInfo{Type: field.TypeString},
				Annotations: gen.Annotations{entmeta.SensitiveExemptName: entmeta.SensitiveExempt{Reason: "   "}},
			},
		}, nil, nil)
		err := hook.Generate(newGraphFromSchemas(t, node))
		if err == nil || !strings.Contains(err.Error(), "non-empty Reason") {
			t.Fatalf("expected empty-reason violation, got: %v", err)
		}
	})

	t.Run("accepts_sensitive_marked_secrets", func(t *testing.T) {
		t.Parallel()
		g, err := gen.NewGraph(&gen.Config{Package: "example.com/ent"}, &load.Schema{
			Name: "GoodSecret",
			Annotations: map[string]any{
				entsql.Annotation{}.Name(): map[string]any{"table": "good_secret"},
			},
			Fields: []*load.Field{
				{Name: "id", Info: &field.TypeInfo{Type: field.TypeString}, Immutable: true},
				{Name: "password", Info: &field.TypeInfo{Type: field.TypeString}, Sensitive: true},
				{Name: "signing_secret", Info: &field.TypeInfo{Type: field.TypeString}, Sensitive: true},
				{Name: "private_key", Info: &field.TypeInfo{Type: field.TypeBytes}, Sensitive: true},
			},
		})
		if err != nil {
			t.Fatalf("gen.NewGraph: %v", err)
		}
		if err := hook.Generate(g); err != nil {
			t.Fatalf("positive control with Sensitive() fields failed: %v", err)
		}
	})

	t.Run("accepts_documented_exempt_and_non_secret_types", func(t *testing.T) {
		t.Parallel()
		node := makeSyntheticType("CleanSecret", "clean_secret", true, []*gen.Field{
			{
				Name:        "claim_token",
				Type:        &field.TypeInfo{Type: field.TypeString},
				Annotations: gen.Annotations{entmeta.SensitiveExemptName: entmeta.ExemptSensitive("worker lease identifier")},
			},
			{Name: "token_expires_at", Type: &field.TypeInfo{Type: field.TypeTime}},
			{Name: "fencing_token", Type: &field.TypeInfo{Type: field.TypeInt64}},
			{Name: "tokens_in", Type: &field.TypeInfo{Type: field.TypeInt}},
			{Name: "display_name", Type: &field.TypeInfo{Type: field.TypeString}},
		}, nil, nil)
		if err := hook.Generate(newGraphFromSchemas(t, node)); err != nil {
			t.Fatalf("positive control failed: %v", err)
		}
	})
}

func TestRequireTenantLeadingIndexHook(t *testing.T) {
	t.Parallel()
	hook := entext.RequireTenantLeadingIndexHook("organization_id")(noopGenerator())

	t.Run("accepts_leading_index", func(t *testing.T) {
		t.Parallel()
		orgField := &gen.Field{Name: "organization_id", Type: &field.TypeInfo{Type: field.TypeString}}
		node := makeSyntheticType("TenantIndexed", "tenant_indexed", true, []*gen.Field{orgField}, []*gen.Index{
			{Columns: []string{orgField.StorageKey(), "created_at"}},
		}, nil)
		if err := hook.Generate(newGraphFromSchemas(t, node)); err != nil {
			t.Fatalf("expected leading index to pass, got: %v", err)
		}
	})

	t.Run("accepts_unique_org_field", func(t *testing.T) {
		t.Parallel()
		orgField := &gen.Field{Name: "organization_id", Type: &field.TypeInfo{Type: field.TypeString}, Unique: true}
		node := makeSyntheticType("TenantUnique", "tenant_unique", true, []*gen.Field{orgField}, nil, nil)
		if err := hook.Generate(newGraphFromSchemas(t, node)); err != nil {
			t.Fatalf("expected unique organization_id to pass, got: %v", err)
		}
	})

	t.Run("accepts_explicit_opt_out", func(t *testing.T) {
		t.Parallel()
		orgField := &gen.Field{Name: "organization_id", Type: &field.TypeInfo{Type: field.TypeString}}
		node := makeSyntheticType("TenantExempt", "tenant_exempt", true, []*gen.Field{orgField}, nil, gen.Annotations{
			entmeta.TenantScopeName: entmeta.TenantIndexExempt("indexed by parent batch_id"),
		})
		if err := hook.Generate(newGraphFromSchemas(t, node)); err != nil {
			t.Fatalf("expected explicit TenantIndexExempt to pass, got: %v", err)
		}
	})

	t.Run("rejects_missing_or_non_leading_index", func(t *testing.T) {
		t.Parallel()
		orgField := &gen.Field{Name: "organization_id", Type: &field.TypeInfo{Type: field.TypeString}}
		node := makeSyntheticType("TenantUnindexed", "tenant_unindexed", true, []*gen.Field{orgField}, []*gen.Index{
			{Columns: []string{"user_id", orgField.StorageKey()}},
		}, nil)
		err := hook.Generate(newGraphFromSchemas(t, node))
		if err == nil || !strings.Contains(err.Error(), "TenantUnindexed") {
			t.Fatalf("expected tenant-index violation for TenantUnindexed, got: %v", err)
		}
	})
}

func TestEmitSchemaManifestHookDeterministic(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	g := &gen.Graph{
		Config: &gen.Config{
			Package: "example.com/ent",
			Target:  dir,
		},
		Nodes: []*gen.Type{
			makeSyntheticType("Beta", "beta_items", true, []*gen.Field{
				{Name: "organization_id", Type: &field.TypeInfo{Type: field.TypeString}},
				{Name: "deleted_at", Type: &field.TypeInfo{Type: field.TypeTime}},
			}, nil, nil),
			makeSyntheticType("Alpha", "alpha_items", true, []*gen.Field{
				{Name: "title", Type: &field.TypeInfo{Type: field.TypeString}},
			}, nil, nil),
		},
	}

	hook := entext.EmitSchemaManifestHook("schema_manifest_gen.go", "organization_id")(noopGenerator())
	if err := hook.Generate(g); err != nil {
		t.Fatalf("first manifest emit failed: %v", err)
	}
	first, err := os.ReadFile(filepath.Join(dir, "schema_manifest_gen.go"))
	if err != nil {
		t.Fatalf("read first manifest: %v", err)
	}

	// Reverse node input order and re-emit: output must be byte-for-byte identical.
	g.Nodes[0], g.Nodes[1] = g.Nodes[1], g.Nodes[0]
	if err := hook.Generate(g); err != nil {
		t.Fatalf("second manifest emit failed: %v", err)
	}
	second, err := os.ReadFile(filepath.Join(dir, "schema_manifest_gen.go"))
	if err != nil {
		t.Fatalf("read second manifest: %v", err)
	}
	if string(first) != string(second) {
		t.Fatalf("manifest output is not deterministic across input node orders")
	}
	src := string(first)
	if !strings.Contains(src, `"alpha_items"`) || !strings.Contains(src, `"beta_items"`) {
		t.Fatalf("manifest missing expected tables:\n%s", src)
	}
	if strings.Index(src, `"alpha_items"`) > strings.Index(src, `"beta_items"`) {
		t.Fatalf("manifest tables not sorted lexicographically:\n%s", src)
	}
	if !strings.Contains(src, `SoftDeleteColumn: "deleted_at"`) || !strings.Contains(src, `TenantScoped:`) {
		t.Fatalf("manifest missing expected soft-delete or tenant metadata:\n%s", src)
	}
}

func TestRealGraphsGuardrailsAndZeroTableCollisions(t *testing.T) {
	prodGraph, err := entc.LoadGraph("../../ent/schema", &gen.Config{})
	if err != nil {
		t.Fatalf("load product ent graph: %v", err)
	}
	socialGraph, err := entc.LoadGraph("../../internal/social/ent/schema", &gen.Config{})
	if err != nil {
		t.Fatalf("load social ent graph: %v", err)
	}

	ext, err := entext.NewShotsGuardrailsExtension(
		entext.WithService("product"),
		entext.WithTemplateDir("../../ent/template"),
		entext.WithManifestFile(""),
	)
	if err != nil {
		t.Fatalf("NewShotsGuardrailsExtension: %v", err)
	}
	if len(ext.Annotations()) == 0 {
		t.Fatal("expected non-empty Annotations()")
	}
	if len(ext.Templates()) == 0 {
		t.Fatal("expected non-empty Templates() from ../../ent/template")
	}
	if len(ext.Options()) == 0 {
		t.Fatal("expected non-empty Options()")
	}

	// Execute all extension hooks against the real 208-schema product graph.
	runner := noopGenerator()
	hooks := ext.Hooks()
	for i := len(hooks) - 1; i >= 0; i-- {
		runner = hooks[i](runner)
	}
	if err := runner.Generate(prodGraph); err != nil {
		t.Fatalf("ShotsGuardrailsExtension failed on real product graph: %v", err)
	}

	// Verify zero table-name collisions between product and social graphs.
	if err := entext.CheckTableCollisions("product", prodGraph, "social", socialGraph); err != nil {
		t.Fatalf("unexpected product/social table collision: %v", err)
	}

	// Negative control for cross-graph collision detection.
	collideA := newGraphFromSchemas(t, makeSyntheticType("ProdPost", "shared_collision", true, nil, nil, nil))
	collideB := newGraphFromSchemas(t, makeSyntheticType("SocialPost", "shared_collision", true, nil, nil, nil))
	if err := entext.CheckTableCollisions("product", collideA, "social", collideB); err == nil || !strings.Contains(err.Error(), "shared_collision") {
		t.Fatalf("expected collision error for shared_collision, got: %v", err)
	}
}

func TestGeneratedSchemaManifest(t *testing.T) {
	t.Parallel()
	if len(ent.SchemaManifest) < 200 {
		t.Fatalf("expected at least 200 product schemas in ent.SchemaManifest, got %d", len(ent.SchemaManifest))
	}
	owned := ent.OwnedTables()
	for _, wantTable := range []string{"user", "organization", "channel_connection", "scheduled_post", "session"} {
		if !owned[wantTable] {
			t.Errorf("ent.OwnedTables() missing %q", wantTable)
		}
	}
	tenantTables := ent.TenantScopedTables()
	if !slices.Contains(tenantTables, "channel_connection") || slices.Contains(tenantTables, "user") {
		t.Fatalf("unexpected TenantScopedTables membership: channel_connection=%v user=%v",
			slices.Contains(tenantTables, "channel_connection"), slices.Contains(tenantTables, "user"))
	}
	softDeletes := ent.SoftDeleteColumns()
	if softDeletes["scheduled_post"] == "" || softDeletes["social_set"] == "" {
		t.Fatalf("expected soft-delete columns for scheduled_post and social_set, got %v", softDeletes)
	}
	sensitive := ent.SensitiveFields()
	if !slices.Contains(sensitive["channel_connection"], "secret_reference") {
		t.Fatalf("expected channel_connection.secret_reference in SensitiveFields, got %v", sensitive["channel_connection"])
	}
	if !slices.Contains(sensitive["session"], "token") {
		t.Fatalf("expected session.token in SensitiveFields, got %v", sensitive["session"])
	}
}

func TestGeneratedGoStringRedactsSensitiveFields(t *testing.T) {
	t.Parallel()

	var nilSession *ent.Session
	if got := nilSession.GoString(); got != "(*Session)(nil)" {
		t.Fatalf("nil GoString() = %q, want (*Session)(nil)", got)
	}

	sess := &ent.Session{
		ID:     "sess_123",
		UserID: "user_456",
		Token:  "super-secret-session-token-xyz",
	}
	rendered := fmt.Sprintf("%#v", sess)
	if strings.Contains(rendered, "super-secret-session-token-xyz") {
		t.Fatalf("Session.GoString() leaked sensitive token: %s", rendered)
	}
	if !strings.Contains(rendered, "Token:[REDACTED]") {
		t.Fatalf("Session.GoString() missing [REDACTED] marker: %s", rendered)
	}
	if !strings.Contains(rendered, `UserID:"user_456"`) {
		t.Fatalf("Session.GoString() missing non-sensitive UserID: %s", rendered)
	}

	cc := &ent.ChannelConnection{
		ID:              "cc_1",
		OrganizationID:  "org_1",
		SecretReference: "SOCIAL_API_KEY_SECRET_VAL",
	}
	ccRendered := cc.GoString()
	if strings.Contains(ccRendered, "SOCIAL_API_KEY_SECRET_VAL") || !strings.Contains(ccRendered, "SecretReference:[REDACTED]") {
		t.Fatalf("ChannelConnection.GoString() failed redaction: %s", ccRendered)
	}

	secretVal := "sk-or-secret-byok-key"
	ws := &ent.WorkspaceSettings{
		ID:                     "org_1",
		AiProviderKeyEncrypted: &secretVal,
	}
	wsRendered := ws.GoString()
	if strings.Contains(wsRendered, secretVal) || !strings.Contains(wsRendered, "AiProviderKeyEncrypted:[REDACTED]") {
		t.Fatalf("WorkspaceSettings.GoString() failed redaction for nillable sensitive field: %s", wsRendered)
	}
}

// recordingDriver is a minimal in-memory dialect.Driver that records SQL queries
// and returns empty result sets so generated ForOrganization and per-client Debug()
// can be verified without a live database.
type recordingDriver struct {
	queries []recordedQuery
}

type recordedQuery struct {
	query string
	args  []any
}

func (d *recordingDriver) Exec(_ context.Context, query string, args, _ any) error {
	var argSlice []any
	if s, ok := args.([]any); ok {
		argSlice = append([]any(nil), s...)
	}
	d.queries = append(d.queries, recordedQuery{query: query, args: argSlice})
	return nil
}

func (d *recordingDriver) Query(_ context.Context, query string, args, v any) error {
	var argSlice []any
	if s, ok := args.([]any); ok {
		argSlice = append([]any(nil), s...)
	}
	d.queries = append(d.queries, recordedQuery{query: query, args: argSlice})
	if rows, ok := v.(*sql.Rows); ok {
		rows.ColumnScanner = emptyRows{}
	}
	return nil
}

func (d *recordingDriver) Tx(context.Context) (dialect.Tx, error) { return nil, driver.ErrSkip }
func (d *recordingDriver) Close() error                           { return nil }
func (d *recordingDriver) Dialect() string                        { return dialect.Postgres }

type emptyRows struct{}

func (emptyRows) Close() error                               { return nil }
func (emptyRows) ColumnTypes() ([]*stdsql.ColumnType, error) { return nil, nil }
func (emptyRows) Columns() ([]string, error)                 { return nil, nil }
func (emptyRows) Err() error                                 { return nil }
func (emptyRows) Next() bool                                 { return false }
func (emptyRows) NextResultSet() bool                        { return false }
func (emptyRows) Scan(...any) error                          { return nil }

func TestGeneratedForOrganizationAndClientDebug(t *testing.T) {
	t.Parallel()

	drv := &recordingDriver{}
	var logs []string
	client := ent.NewClient(
		ent.Driver(drv),
		ent.Log(func(args ...any) {
			logs = append(logs, fmt.Sprint(args...))
		}),
	)

	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{
		Reason: "entext:test",
		Source: "entext_test",
	})

	// 1. Non-debug query with ForOrganization emits tenant predicate without debug logs.
	if _, err := client.ChannelConnection.Query().ForOrganization("org_alpha").All(ctx); err != nil {
		t.Fatalf("ChannelConnection ForOrganization query failed: %v", err)
	}
	if len(drv.queries) != 1 {
		t.Fatalf("expected 1 recorded query, got %d", len(drv.queries))
	}
	q := drv.queries[0]
	if !strings.Contains(q.query, `"organizationId" = $1`) {
		t.Fatalf("ForOrganization query missing tenant predicate: %s", q.query)
	}
	if len(q.args) != 1 || q.args[0] != "org_alpha" {
		t.Fatalf("ForOrganization query args = %v, want [org_alpha]", q.args)
	}
	if len(logs) != 0 {
		t.Fatalf("expected 0 debug logs on non-debug client, got %d: %v", len(logs), logs)
	}

	// 2. Per-entity Debug() logs queries only for that entity client and is idempotent on Debug().Debug().
	dbgClient := client.ChannelConnection.Debug()
	if dbgClient == client.ChannelConnection {
		t.Fatal("ChannelConnection.Debug() should return a new client instance")
	}
	if dbgClient.Debug() != dbgClient {
		t.Fatal("ChannelConnection.Debug().Debug() should return the same already-debugged client")
	}
	if _, err := dbgClient.Query().ForOrganization("org_beta").All(ctx); err != nil {
		t.Fatalf("debugged ChannelConnection query failed: %v", err)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "org_beta") {
		t.Fatalf("expected 1 debug log containing org_beta, got %v", logs)
	}

	// 3. Other entity clients on the parent client remain non-debug.
	if _, err := client.Campaign.Query().ForOrganization("org_gamma").All(ctx); err != nil {
		t.Fatalf("Campaign ForOrganization query failed: %v", err)
	}
	if len(logs) != 1 {
		t.Fatalf("expected non-debug Campaign client not to log, got %d logs", len(logs))
	}
}
