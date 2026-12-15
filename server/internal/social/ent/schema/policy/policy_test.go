package policy_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"entgo.io/ent"
	"entgo.io/ent/entql"
	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/schema/policy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

type recordingFilter struct {
	predicates []entql.P
}

func (f *recordingFilter) Where(p entql.P) {
	f.predicates = append(f.predicates, p)
}

// concreteQuery mimics generated *ent.<Entity>Query whose Filter() returns a
// concrete pointer type (*recordingFilter) rather than policy.Filter.
type concreteQuery struct {
	filter *recordingFilter
}

func (q *concreteQuery) Filter() *recordingFilter { return q.filter }

// noFilterQuery verifies fail-closed behavior if a query exposes no Filter().
type noFilterQuery struct{}

// concreteMutation mimics generated *ent.<Entity>Mutation.
type concreteMutation struct {
	op      ent.Op
	typ     string
	id      *string
	fields  map[string]ent.Value
	cleared map[string]bool
	filter  *recordingFilter
}

func (m *concreteMutation) Op() ent.Op       { return m.op }
func (m *concreteMutation) Type() string     { return m.typ }
func (m *concreteMutation) Fields() []string { return nil }
func (m *concreteMutation) Field(name string) (ent.Value, bool) {
	v, ok := m.fields[name]
	return v, ok
}
func (m *concreteMutation) SetField(string, ent.Value) error    { return nil }
func (m *concreteMutation) AddedFields() []string               { return nil }
func (m *concreteMutation) AddedField(string) (ent.Value, bool) { return nil, false }
func (m *concreteMutation) AddField(string, ent.Value) error    { return nil }
func (m *concreteMutation) ClearedFields() []string             { return nil }
func (m *concreteMutation) FieldCleared(name string) bool       { return m.cleared[name] }
func (m *concreteMutation) ClearField(string) error             { return nil }
func (m *concreteMutation) ResetField(string) error             { return nil }
func (m *concreteMutation) OldField(context.Context, string) (ent.Value, error) {
	return nil, errors.New("not implemented")
}
func (m *concreteMutation) AddedEdges() []string          { return nil }
func (m *concreteMutation) AddedIDs(string) []ent.Value   { return nil }
func (m *concreteMutation) RemovedEdges() []string        { return nil }
func (m *concreteMutation) RemovedIDs(string) []ent.Value { return nil }
func (m *concreteMutation) ClearedEdges() []string        { return nil }
func (m *concreteMutation) EdgeCleared(string) bool       { return false }
func (m *concreteMutation) ClearEdge(string) error        { return nil }
func (m *concreteMutation) ResetEdge(string) error        { return nil }
func (m *concreteMutation) ID() (string, bool) {
	if m.id == nil {
		return "", false
	}
	return *m.id, true
}
func (m *concreteMutation) Filter() *recordingFilter { return m.filter }

func tenantCtx(platformOrg, socialOrg string) context.Context {
	return tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID:       platformOrg,
		SocialOrganizationID: socialOrg,
		UserID:               "user-1",
		ActorKind:            tenantctx.ActorKindSession,
	})
}

func systemCtx(reason string) context.Context {
	return tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{
		Reason: reason,
		Source: "policy_test",
	})
}

func assertDenied(t *testing.T, err error, label string) {
	t.Helper()
	if !errors.Is(err, privacy.Deny) {
		t.Fatalf("%s: expected privacy.Deny, got %v", label, err)
	}
}

func assertAllowed(t *testing.T, err error, label string) {
	t.Helper()
	if err != nil && !errors.Is(err, privacy.Allow) {
		t.Fatalf("%s: expected allow/nil, got %v", label, err)
	}
}

func TestOrgScopedPolicy_FailClosedAndTenantIsolation(t *testing.T) {
	pol := policy.OrgScopedPolicy()

	t.Run("missing viewer denies query and mutation", func(t *testing.T) {
		q := &concreteQuery{filter: &recordingFilter{}}
		assertDenied(t, pol.EvalQuery(context.Background(), q), "missing viewer query")
		if len(q.filter.predicates) != 0 {
			t.Fatalf("expected no predicate injected on denied query, got %d", len(q.filter.predicates))
		}

		m := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "Integration",
			fields: map[string]ent.Value{"organizationId": "social-org-a"},
			filter: &recordingFilter{},
		}
		assertDenied(t, pol.EvalMutation(context.Background(), m), "missing viewer create")
	})

	t.Run("tenant viewer with empty SocialOrganizationID fails closed even when platform OrganizationID is set", func(t *testing.T) {
		ctx := tenantCtx("platform-org-a", "")
		q := &concreteQuery{filter: &recordingFilter{}}
		assertDenied(t, pol.EvalQuery(ctx, q), "empty social org query")
		if len(q.filter.predicates) != 0 {
			t.Fatalf("expected no predicate injected, got %d", len(q.filter.predicates))
		}

		m := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "Integration",
			fields: map[string]ent.Value{"organizationId": "platform-org-a"},
			filter: &recordingFilter{},
		}
		assertDenied(t, pol.EvalMutation(ctx, m), "empty social org create")
	})

	t.Run("system viewer with empty reason fails closed", func(t *testing.T) {
		ctx := systemCtx("   ")
		q := &concreteQuery{filter: &recordingFilter{}}
		assertDenied(t, pol.EvalQuery(ctx, q), "empty reason system query")

		m := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "Integration",
			fields: map[string]ent.Value{"organizationId": "social-org-a"},
			filter: &recordingFilter{},
		}
		assertDenied(t, pol.EvalMutation(ctx, m), "empty reason system create")
	})

	t.Run("system viewer with valid reason is allowed without filter injection", func(t *testing.T) {
		ctx := systemCtx("social:token-refresh")
		q := &concreteQuery{filter: &recordingFilter{}}
		assertAllowed(t, pol.EvalQuery(ctx, q), "valid system query")
		if len(q.filter.predicates) != 0 {
			t.Fatalf("expected no tenant filter on system query, got %v", q.filter.predicates)
		}

		m := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "OAuthApp",
			fields: map[string]ent.Value{},
			filter: &recordingFilter{},
		}
		assertAllowed(t, pol.EvalMutation(ctx, m), "valid system create")
	})

	t.Run("tenant viewer query injects SocialOrganizationID not platform OrganizationID", func(t *testing.T) {
		ctx := tenantCtx("platform-org-1", "social-org-a")
		q := &concreteQuery{filter: &recordingFilter{}}
		assertAllowed(t, pol.EvalQuery(ctx, q), "tenant query")
		if len(q.filter.predicates) != 1 {
			t.Fatalf("expected 1 predicate, got %d", len(q.filter.predicates))
		}
		got := q.filter.predicates[0].String()
		if !strings.Contains(got, "organizationId") || !strings.Contains(got, "social-org-a") {
			t.Fatalf("unexpected predicate: %s", got)
		}
		if strings.Contains(got, "platform-org-1") {
			t.Fatalf("predicate leaked platform org ID: %s", got)
		}
	})

	t.Run("tenant create enforces exact SocialOrganizationID match", func(t *testing.T) {
		ctx := tenantCtx("platform-org-1", "social-org-a")

		matching := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "Integration",
			fields: map[string]ent.Value{"organizationId": "social-org-a"},
			filter: &recordingFilter{},
		}
		assertAllowed(t, pol.EvalMutation(ctx, matching), "matching create")

		ptrVal := "social-org-a"
		matchingPtr := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "OAuthApp",
			fields: map[string]ent.Value{"organizationId": &ptrVal},
			filter: &recordingFilter{},
		}
		assertAllowed(t, pol.EvalMutation(ctx, matchingPtr), "matching nillable create")

		mismatched := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "Integration",
			fields: map[string]ent.Value{"organizationId": "social-org-b"},
			filter: &recordingFilter{},
		}
		assertDenied(t, pol.EvalMutation(ctx, mismatched), "cross-org create")

		missing := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "OAuthApp",
			fields: map[string]ent.Value{},
			filter: &recordingFilter{},
		}
		assertDenied(t, pol.EvalMutation(ctx, missing), "nil optional org create by tenant")
	})

	t.Run("tenant update and delete inject tenant filter and block org reassignment/clear", func(t *testing.T) {
		ctx := tenantCtx("platform-org-1", "social-org-a")

		upd := &concreteMutation{
			op:     ent.OpUpdateOne,
			typ:    "Integration",
			fields: map[string]ent.Value{"name": "Renamed"},
			filter: &recordingFilter{},
		}
		assertAllowed(t, pol.EvalMutation(ctx, upd), "scoped update")
		if len(upd.filter.predicates) != 1 || !strings.Contains(upd.filter.predicates[0].String(), "social-org-a") {
			t.Fatalf("expected social-org-a update filter, got %v", upd.filter.predicates)
		}

		crossOrgUpd := &concreteMutation{
			op:     ent.OpUpdateOne,
			typ:    "Integration",
			fields: map[string]ent.Value{"organizationId": "social-org-b"},
			filter: &recordingFilter{},
		}
		assertDenied(t, pol.EvalMutation(ctx, crossOrgUpd), "cross-org reassignment")

		clearOrgUpd := &concreteMutation{
			op:      ent.OpUpdateOne,
			typ:     "OAuthApp",
			cleared: map[string]bool{"organizationId": true},
			filter:  &recordingFilter{},
		}
		assertDenied(t, pol.EvalMutation(ctx, clearOrgUpd), "clear organizationId")

		transferUpd := &concreteMutation{
			op:     ent.OpUpdateOne,
			typ:    "Integration",
			fields: map[string]ent.Value{"organizationId": "social-org-b"},
			filter: &recordingFilter{},
		}
		assertAllowed(t, pol.EvalMutation(tenantctx.WithOrgTransfer(ctx), transferUpd), "explicit org transfer")

		del := &concreteMutation{
			op:     ent.OpDeleteOne,
			typ:    "Integration",
			filter: &recordingFilter{},
		}
		assertAllowed(t, pol.EvalMutation(ctx, del), "scoped delete")
		if len(del.filter.predicates) != 1 || !strings.Contains(del.filter.predicates[0].String(), "social-org-a") {
			t.Fatalf("expected social-org-a delete filter, got %v", del.filter.predicates)
		}
	})

	t.Run("query without Filter() fails closed", func(t *testing.T) {
		ctx := tenantCtx("platform-org-1", "social-org-a")
		assertDenied(t, pol.EvalQuery(ctx, &noFilterQuery{}), "query missing Filter")
	})
}

func TestShortOrgAndOrganizationPolicies(t *testing.T) {
	ctx := tenantCtx("platform-org-1", "social-org-a")

	t.Run("ShortOrgScopedPolicy uses orgId", func(t *testing.T) {
		pol := policy.ShortOrgScopedPolicy()
		q := &concreteQuery{filter: &recordingFilter{}}
		assertAllowed(t, pol.EvalQuery(ctx, q), "short org query")
		if len(q.filter.predicates) != 1 || !strings.Contains(q.filter.predicates[0].String(), "orgId") || !strings.Contains(q.filter.predicates[0].String(), "social-org-a") {
			t.Fatalf("expected orgId == social-org-a, got %v", q.filter.predicates)
		}

		badCreate := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "Tags",
			fields: map[string]ent.Value{"orgId": "social-org-b"},
			filter: &recordingFilter{},
		}
		assertDenied(t, pol.EvalMutation(ctx, badCreate), "short org cross-org create")

		goodCreate := &concreteMutation{
			op:     ent.OpCreate,
			typ:    "Tags",
			fields: map[string]ent.Value{"orgId": "social-org-a"},
			filter: &recordingFilter{},
		}
		assertAllowed(t, pol.EvalMutation(ctx, goodCreate), "short org matching create")
	})

	t.Run("OrganizationPolicy uses id via ID()", func(t *testing.T) {
		pol := policy.OrganizationPolicy()
		q := &concreteQuery{filter: &recordingFilter{}}
		assertAllowed(t, pol.EvalQuery(ctx, q), "org query")
		if len(q.filter.predicates) != 1 || !strings.Contains(q.filter.predicates[0].String(), "id") || !strings.Contains(q.filter.predicates[0].String(), "social-org-a") {
			t.Fatalf("expected id == social-org-a, got %v", q.filter.predicates)
		}

		idA := "social-org-a"
		goodCreate := &concreteMutation{op: ent.OpCreate, typ: "Organization", id: &idA, filter: &recordingFilter{}}
		assertAllowed(t, pol.EvalMutation(ctx, goodCreate), "org create matching ID")

		idB := "social-org-b"
		badCreate := &concreteMutation{op: ent.OpCreate, typ: "Organization", id: &idB, filter: &recordingFilter{}}
		assertDenied(t, pol.EvalMutation(ctx, badCreate), "org create mismatched ID")
	})
}

func TestParentEdgeAndUserAndSystemOnlyPolicies(t *testing.T) {
	ctxA := tenantCtx("platform-org-1", "social-org-a")
	sysCtx := systemCtx("social:maintenance")

	t.Run("ParentEdgesPolicy filters query/update/delete and denies tenant create", func(t *testing.T) {
		pol := policy.ParentEdgesPolicy(
			policy.EdgeScope{Edge: "post", Field: policy.FieldOrganizationID},
			policy.EdgeScope{Edge: "tag", Field: policy.FieldOrgID},
		)

		q := &concreteQuery{filter: &recordingFilter{}}
		assertAllowed(t, pol.EvalQuery(ctxA, q), "parent edges query")
		if len(q.filter.predicates) != 1 {
			t.Fatalf("expected 1 composite predicate, got %d", len(q.filter.predicates))
		}
		pred := q.filter.predicates[0].String()
		if !strings.Contains(pred, "post") || !strings.Contains(pred, "tag") || !strings.Contains(pred, "social-org-a") {
			t.Fatalf("unexpected parent edges predicate: %s", pred)
		}

		createMut := &concreteMutation{op: ent.OpCreate, typ: "TagsPosts", filter: &recordingFilter{}}
		assertDenied(t, pol.EvalMutation(ctxA, createMut), "tenant create on join table")
		assertAllowed(t, pol.EvalMutation(sysCtx, createMut), "system create on join table")

		delMut := &concreteMutation{op: ent.OpDelete, typ: "TagsPosts", filter: &recordingFilter{}}
		assertAllowed(t, pol.EvalMutation(ctxA, delMut), "tenant delete on join table")
		if len(delMut.filter.predicates) != 1 {
			t.Fatalf("expected parent edge filter on delete, got %v", delMut.filter.predicates)
		}
	})

	t.Run("UserPolicy allows scoped tenant query and denies tenant mutations", func(t *testing.T) {
		pol := policy.UserPolicy()
		q := &concreteQuery{filter: &recordingFilter{}}
		assertAllowed(t, pol.EvalQuery(ctxA, q), "user tenant query")
		if len(q.filter.predicates) != 1 || !strings.Contains(q.filter.predicates[0].String(), "organizations") {
			t.Fatalf("expected organizations edge filter on User query, got %v", q.filter.predicates)
		}

		upd := &concreteMutation{op: ent.OpUpdateOne, typ: "User", filter: &recordingFilter{}}
		assertDenied(t, pol.EvalMutation(ctxA, upd), "tenant mutate User")
		assertAllowed(t, pol.EvalMutation(sysCtx, upd), "system mutate User")
	})

	t.Run("SystemOnlyPolicy denies all tenant and missing viewers", func(t *testing.T) {
		pol := policy.SystemOnlyPolicy()
		q := &concreteQuery{filter: &recordingFilter{}}
		assertDenied(t, pol.EvalQuery(context.Background(), q), "missing viewer system-only")
		assertDenied(t, pol.EvalQuery(ctxA, q), "tenant viewer system-only query")
		assertAllowed(t, pol.EvalQuery(sysCtx, q), "system viewer system-only query")

		m := &concreteMutation{op: ent.OpCreate, typ: "Announcement", filter: &recordingFilter{}}
		assertDenied(t, pol.EvalMutation(ctxA, m), "tenant viewer system-only mutation")
		assertAllowed(t, pol.EvalMutation(sysCtx, m), "system viewer system-only mutation")
	})
}
