package policy

import (
	"context"
	"errors"
	"testing"

	"entgo.io/ent"
	"entgo.io/ent/entql"
	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

type fakeFilter struct {
	predicates []entql.P
}

func (f *fakeFilter) Where(p entql.P) {
	f.predicates = append(f.predicates, p)
}

// fakeQuery exposes Filter() *fakeFilter matching Ent's generated *<Entity>Query.
type fakeQuery struct {
	filter *fakeFilter
}

func newFakeQuery() *fakeQuery {
	return &fakeQuery{filter: &fakeFilter{}}
}

func (q *fakeQuery) Filter() *fakeFilter { return q.filter }

// fakeMutation implements ent.Mutation and exposes Filter() *fakeFilter and ID().
type fakeMutation struct {
	op           ent.Op
	typ          string
	id           string
	hasID        bool
	fields       map[string]ent.Value
	cleared      map[string]bool
	addedEdges   map[string][]ent.Value
	removedEdges map[string][]ent.Value
	clearedEdges map[string]bool
	filter       *fakeFilter
	noFilter     bool
}

func newFakeMutation(op ent.Op, typ string) *fakeMutation {
	return &fakeMutation{
		op:           op,
		typ:          typ,
		fields:       map[string]ent.Value{},
		cleared:      map[string]bool{},
		addedEdges:   map[string][]ent.Value{},
		removedEdges: map[string][]ent.Value{},
		clearedEdges: map[string]bool{},
		filter:       &fakeFilter{},
	}
}

func (m *fakeMutation) Filter() *fakeFilter {
	if m.noFilter {
		return nil
	}
	return m.filter
}

func (m *fakeMutation) ID() (string, bool) { return m.id, m.hasID }
func (m *fakeMutation) Op() ent.Op         { return m.op }
func (m *fakeMutation) Type() string       { return m.typ }
func (m *fakeMutation) Fields() []string {
	out := make([]string, 0, len(m.fields))
	for k := range m.fields {
		out = append(out, k)
	}
	return out
}
func (m *fakeMutation) Field(name string) (ent.Value, bool) {
	v, ok := m.fields[name]
	return v, ok
}
func (m *fakeMutation) SetField(name string, value ent.Value) error {
	m.fields[name] = value
	return nil
}
func (m *fakeMutation) AddedFields() []string                               { return nil }
func (m *fakeMutation) AddedField(string) (ent.Value, bool)                 { return nil, false }
func (m *fakeMutation) AddField(string, ent.Value) error                    { return nil }
func (m *fakeMutation) ClearedFields() []string                             { return nil }
func (m *fakeMutation) FieldCleared(name string) bool                       { return m.cleared[name] }
func (m *fakeMutation) ClearField(name string) error                        { m.cleared[name] = true; return nil }
func (m *fakeMutation) ResetField(name string) error                        { delete(m.fields, name); return nil }
func (m *fakeMutation) OldField(context.Context, string) (ent.Value, error) { return nil, nil }
func (m *fakeMutation) AddedEdges() []string {
	out := make([]string, 0, len(m.addedEdges))
	for k := range m.addedEdges {
		out = append(out, k)
	}
	return out
}
func (m *fakeMutation) AddedIDs(name string) []ent.Value { return m.addedEdges[name] }
func (m *fakeMutation) RemovedEdges() []string {
	out := make([]string, 0, len(m.removedEdges))
	for k := range m.removedEdges {
		out = append(out, k)
	}
	return out
}
func (m *fakeMutation) RemovedIDs(name string) []ent.Value { return m.removedEdges[name] }
func (m *fakeMutation) ClearedEdges() []string {
	out := make([]string, 0, len(m.clearedEdges))
	for k := range m.clearedEdges {
		out = append(out, k)
	}
	return out
}
func (m *fakeMutation) EdgeCleared(name string) bool { return m.clearedEdges[name] }
func (m *fakeMutation) ClearEdge(name string) error  { m.clearedEdges[name] = true; return nil }
func (m *fakeMutation) ResetEdge(name string) error  { delete(m.addedEdges, name); return nil }

func assertAllow(t *testing.T, err error, desc string) {
	t.Helper()
	if err != nil && !errors.Is(err, privacy.Allow) {
		t.Fatalf("%s: expected allow/nil, got %v", desc, err)
	}
}

func assertDeny(t *testing.T, err error, desc string) {
	t.Helper()
	if !errors.Is(err, privacy.Deny) {
		t.Fatalf("%s: expected privacy.Deny, got %v", desc, err)
	}
}

func TestTenantPolicy_FailClosedAndScoping(t *testing.T) {
	pol := TenantPolicy()

	// Missing viewer -> Deny on query & mutation.
	assertDeny(t, pol.EvalQuery(context.Background(), newFakeQuery()), "missing viewer query")
	mCreate := newFakeMutation(ent.OpCreate, "Campaign")
	mCreate.fields["organizationId"] = "org_a"
	assertDeny(t, pol.EvalMutation(context.Background(), mCreate), "missing viewer create")

	// SystemViewer with empty Reason -> fails closed.
	emptySys := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "   "})
	assertDeny(t, pol.EvalQuery(emptySys, newFakeQuery()), "empty system reason query")
	assertDeny(t, pol.EvalMutation(emptySys, mCreate), "empty system reason mutation")

	// Valid SystemViewer -> Allow without injecting org filter.
	sysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "worker:sync"})
	qSys := newFakeQuery()
	assertAllow(t, pol.EvalQuery(sysCtx, qSys), "valid system query")
	if len(qSys.filter.predicates) != 0 {
		t.Fatalf("expected system query to have 0 filter predicates, got %d", len(qSys.filter.predicates))
	}
	assertAllow(t, pol.EvalMutation(sysCtx, mCreate), "valid system create")

	// TenantViewer with empty org ID -> Deny.
	emptyOrgCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{UserID: "user_1"})
	assertDeny(t, pol.EvalQuery(emptyOrgCtx, newFakeQuery()), "empty org tenant query")
	assertDeny(t, pol.EvalMutation(emptyOrgCtx, mCreate), "empty org tenant create")

	// TenantViewer(org_a) query -> Allow and injects organizationId == org_a.
	ctxA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_a", UserID: "u1"})
	qA := newFakeQuery()
	assertAllow(t, pol.EvalQuery(ctxA, qA), "tenant org_a query")
	if len(qA.filter.predicates) != 1 || qA.filter.predicates[0].String() != `organizationId == "org_a"` {
		t.Fatalf("unexpected tenant filter predicate: %+v", qA.filter.predicates)
	}

	// TenantViewer(org_a) create for org_a -> Allow; create for org_b -> Deny; create blank -> Deny.
	assertAllow(t, pol.EvalMutation(ctxA, mCreate), "tenant org_a create org_a")

	mCross := newFakeMutation(ent.OpCreate, "Campaign")
	mCross.fields["organizationId"] = "org_b"
	assertDeny(t, pol.EvalMutation(ctxA, mCross), "tenant org_a create org_b")

	mBlank := newFakeMutation(ent.OpCreate, "Campaign")
	assertDeny(t, pol.EvalMutation(ctxA, mBlank), "tenant org_a create missing org")

	// TenantViewer(org_a) update/delete -> injects organizationId == org_a filter.
	mUpd := newFakeMutation(ent.OpUpdateOne, "Campaign")
	assertAllow(t, pol.EvalMutation(ctxA, mUpd), "tenant org_a update")
	if len(mUpd.filter.predicates) != 1 || mUpd.filter.predicates[0].String() != `organizationId == "org_a"` {
		t.Fatalf("unexpected update filter: %+v", mUpd.filter.predicates)
	}

	// Reassigning or clearing organizationId on update -> Deny.
	mReassign := newFakeMutation(ent.OpUpdateOne, "Campaign")
	mReassign.fields["organizationId"] = "org_b"
	assertDeny(t, pol.EvalMutation(ctxA, mReassign), "reassign org on update")

	mClear := newFakeMutation(ent.OpUpdateOne, "Campaign")
	mClear.cleared["organizationId"] = true
	assertDeny(t, pol.EvalMutation(ctxA, mClear), "clear org on update")

	// OrgTransfer bypasses reassignment restriction.
	assertAllow(t, pol.EvalMutation(tenantctx.WithOrgTransfer(ctxA), mReassign), "org transfer update")

	// Delete scopes by organizationId.
	mDel := newFakeMutation(ent.OpDeleteOne, "Campaign")
	assertAllow(t, pol.EvalMutation(ctxA, mDel), "tenant org_a delete")
	if len(mDel.filter.predicates) != 1 || mDel.filter.predicates[0].String() != `organizationId == "org_a"` {
		t.Fatalf("unexpected delete filter: %+v", mDel.filter.predicates)
	}
}

func TestTenantSingletonAndApikeyPolicies(t *testing.T) {
	ctxA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_a"})

	// Singleton table (WorkspaceSettings: PK storage key "organizationId").
	singletonPol := TenantSingletonPolicy("organizationId")
	q := newFakeQuery()
	assertAllow(t, singletonPol.EvalQuery(ctxA, q), "singleton query")
	if len(q.filter.predicates) != 1 || q.filter.predicates[0].String() != `organizationId == "org_a"` {
		t.Fatalf("unexpected singleton filter: %+v", q.filter.predicates)
	}

	mOK := newFakeMutation(ent.OpCreate, "WorkspaceSettings")
	mOK.id = "org_a"
	mOK.hasID = true
	assertAllow(t, singletonPol.EvalMutation(ctxA, mOK), "singleton create matching id")

	mBad := newFakeMutation(ent.OpCreate, "WorkspaceSettings")
	mBad.id = "org_b"
	mBad.hasID = true
	assertDeny(t, singletonPol.EvalMutation(ctxA, mBad), "singleton create mismatched id")

	// Apikey table (org in "referenceId").
	keyPol := ApikeyPolicy()
	qKey := newFakeQuery()
	assertAllow(t, keyPol.EvalQuery(ctxA, qKey), "apikey query")
	if len(qKey.filter.predicates) != 1 || qKey.filter.predicates[0].String() != `referenceId == "org_a"` {
		t.Fatalf("unexpected apikey filter: %+v", qKey.filter.predicates)
	}

	mKeyBad := newFakeMutation(ent.OpCreate, "Apikey")
	mKeyBad.fields["referenceId"] = "org_b"
	assertDeny(t, keyPol.EvalMutation(ctxA, mKeyBad), "apikey create cross-org")
}

func TestOwnerOnlyPolicy_CASATier2(t *testing.T) {
	pol := OwnerOnlyPolicy("organization_id", "owner_user_id")

	// Missing viewer -> Deny.
	assertDeny(t, pol.EvalQuery(context.Background(), newFakeQuery()), "owner-only missing viewer")

	// API key viewer -> Deny on query & mutation!
	apiKeyCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		ActorKind:      tenantctx.ActorKindAPIKey,
		KeyID:          "key_1",
		UserID:         "user_1", // Even if UserID were populated, KeyID prevents IsSession()!
	})
	assertDeny(t, pol.EvalQuery(apiKeyCtx, newFakeQuery()), "api key query on CASA Tier 2")
	mCreate := newFakeMutation(ent.OpCreate, "DocSyncItem")
	mCreate.fields["organization_id"] = "org_a"
	mCreate.fields["owner_user_id"] = "user_1"
	assertDeny(t, pol.EvalMutation(apiKeyCtx, mCreate), "api key create on CASA Tier 2")

	// Support grant viewer -> Deny!
	supportCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		ActorKind:      tenantctx.ActorKindSupport,
		GrantID:        "grant_1",
		UserID:         "user_1",
	})
	assertDeny(t, pol.EvalQuery(supportCtx, newFakeQuery()), "support query on CASA Tier 2")

	// Human session viewer(org_a, user_1) -> Allowed with BOTH org and owner predicates!
	sessionCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		UserID:         "user_1",
		SessionID:      "sess_1",
		ActorKind:      tenantctx.ActorKindSession,
	})
	q := newFakeQuery()
	assertAllow(t, pol.EvalQuery(sessionCtx, q), "human session query")
	if len(q.filter.predicates) != 1 || q.filter.predicates[0].String() != `organization_id == "org_a" && owner_user_id == "user_1"` {
		t.Fatalf("unexpected owner-only predicate: %+v", q.filter.predicates)
	}

	// Create own row -> Allow; create another user's row -> Deny.
	assertAllow(t, pol.EvalMutation(sessionCtx, mCreate), "create own doc sync item")

	mOtherUser := newFakeMutation(ent.OpCreate, "DocSyncItem")
	mOtherUser.fields["organization_id"] = "org_a"
	mOtherUser.fields["owner_user_id"] = "user_2"
	assertDeny(t, pol.EvalMutation(sessionCtx, mOtherUser), "create other user's doc sync item")

	// Update/delete injects BOTH org and owner predicates, and blocks owner reassignment.
	mUpd := newFakeMutation(ent.OpUpdateOne, "DocSyncItem")
	assertAllow(t, pol.EvalMutation(sessionCtx, mUpd), "update own doc sync item")
	if len(mUpd.filter.predicates) != 1 || mUpd.filter.predicates[0].String() != `organization_id == "org_a" && owner_user_id == "user_1"` {
		t.Fatalf("unexpected owner-only update predicate: %+v", mUpd.filter.predicates)
	}

	mReassignOwner := newFakeMutation(ent.OpUpdateOne, "DocSyncItem")
	mReassignOwner.fields["owner_user_id"] = "user_2"
	assertDeny(t, pol.EvalMutation(sessionCtx, mReassignOwner), "reassign owner_user_id")

	// SystemViewer with valid reason -> Allowed (for background sync/cleanup workers).
	sysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "worker:docsync"})
	assertAllow(t, pol.EvalQuery(sysCtx, newFakeQuery()), "system query on CASA Tier 2")
}

func TestOwnerViaEdgePolicy_VoiceAudioRun(t *testing.T) {
	pol := OwnerViaEdgePolicy("organizationId", "note", "ownerUserId")

	// Missing viewer -> Deny.
	assertDeny(t, pol.EvalQuery(context.Background(), newFakeQuery()), "owner-via-edge missing viewer")
	mCreate := newFakeMutation(ent.OpCreate, "VoiceAudioRun")
	mCreate.fields["organizationId"] = "org_a"
	assertDeny(t, pol.EvalMutation(context.Background(), mCreate), "owner-via-edge missing viewer create")

	// API key viewer -> Deny on query & mutation!
	apiKeyCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		ActorKind:      tenantctx.ActorKindAPIKey,
		KeyID:          "key_1",
		UserID:         "user_1",
	})
	assertDeny(t, pol.EvalQuery(apiKeyCtx, newFakeQuery()), "api key query on VoiceAudioRun")
	assertDeny(t, pol.EvalMutation(apiKeyCtx, mCreate), "api key create on VoiceAudioRun")

	// Support grant viewer -> Deny!
	supportCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		ActorKind:      tenantctx.ActorKindSupport,
		GrantID:        "grant_1",
		UserID:         "user_1",
	})
	assertDeny(t, pol.EvalQuery(supportCtx, newFakeQuery()), "support query on VoiceAudioRun")

	// Human session viewer(org_a, user_1) -> Allowed with org + parent edge owner predicate!
	sessionCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		UserID:         "user_1",
		SessionID:      "sess_1",
		ActorKind:      tenantctx.ActorKindSession,
	})
	wantPred := `organizationId == "org_a" && has_edge(note, organizationId == "org_a" && ownerUserId == "user_1")`
	q := newFakeQuery()
	assertAllow(t, pol.EvalQuery(sessionCtx, q), "human session VoiceAudioRun query")
	if len(q.filter.predicates) != 1 || q.filter.predicates[0].String() != wantPred {
		t.Fatalf("unexpected VoiceAudioRun query predicate:\n got: %v\nwant: %s", q.filter.predicates, wantPred)
	}

	// Create for own org -> Allow; create for another org -> Deny; create blank org -> Deny.
	assertAllow(t, pol.EvalMutation(sessionCtx, mCreate), "session create VoiceAudioRun in org_a")

	mOtherOrg := newFakeMutation(ent.OpCreate, "VoiceAudioRun")
	mOtherOrg.fields["organizationId"] = "org_b"
	assertDeny(t, pol.EvalMutation(sessionCtx, mOtherOrg), "session create VoiceAudioRun in org_b")

	assertDeny(t, pol.EvalMutation(sessionCtx, newFakeMutation(ent.OpCreate, "VoiceAudioRun")), "session create VoiceAudioRun missing org")

	// Update & Delete inject BOTH org and parent-edge owner predicate.
	mUpd := newFakeMutation(ent.OpUpdateOne, "VoiceAudioRun")
	assertAllow(t, pol.EvalMutation(sessionCtx, mUpd), "session update VoiceAudioRun")
	if len(mUpd.filter.predicates) != 1 || mUpd.filter.predicates[0].String() != wantPred {
		t.Fatalf("unexpected VoiceAudioRun update predicate:\n got: %v\nwant: %s", mUpd.filter.predicates, wantPred)
	}

	mDel := newFakeMutation(ent.OpDeleteOne, "VoiceAudioRun")
	assertAllow(t, pol.EvalMutation(sessionCtx, mDel), "session delete VoiceAudioRun")
	if len(mDel.filter.predicates) != 1 || mDel.filter.predicates[0].String() != wantPred {
		t.Fatalf("unexpected VoiceAudioRun delete predicate:\n got: %v\nwant: %s", mDel.filter.predicates, wantPred)
	}

	// Reassigning organizationId or mutating parent note edge on update -> Deny.
	mReassignOrg := newFakeMutation(ent.OpUpdateOne, "VoiceAudioRun")
	mReassignOrg.fields["organizationId"] = "org_b"
	assertDeny(t, pol.EvalMutation(sessionCtx, mReassignOrg), "reassign organizationId on VoiceAudioRun")

	mClearEdge := newFakeMutation(ent.OpUpdateOne, "VoiceAudioRun")
	mClearEdge.clearedEdges["note"] = true
	assertDeny(t, pol.EvalMutation(sessionCtx, mClearEdge), "clear note edge on VoiceAudioRun")

	mReassignEdge := newFakeMutation(ent.OpUpdateOne, "VoiceAudioRun")
	mReassignEdge.addedEdges["note"] = []ent.Value{"note_other"}
	assertDeny(t, pol.EvalMutation(sessionCtx, mReassignEdge), "reassign note edge on VoiceAudioRun")

	// SystemViewer with valid reason -> Allowed with 0 injected predicates.
	sysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "worker:sweep-voice"})
	qSys := newFakeQuery()
	assertAllow(t, pol.EvalQuery(sysCtx, qSys), "system query on VoiceAudioRun")
	if len(qSys.filter.predicates) != 0 {
		t.Fatalf("expected 0 predicates for system VoiceAudioRun query, got %v", qSys.filter.predicates)
	}
}

func TestImmutableAndAuditLogPolicies(t *testing.T) {
	sysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "maintenance:audit"})
	tenantCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_a"})

	// ImmutableTenantPolicy blocks updates even for SystemViewer AND even in shadow mode!
	immPol := ImmutableTenantPolicy()
	mUpd := newFakeMutation(ent.OpUpdateOne, "ReleaseEvidence")
	assertDeny(t, immPol.EvalMutation(sysCtx, mUpd), "system update on immutable table")
	assertDeny(t, immPol.EvalMutation(tenantctx.WithPrivacyShadowMode(sysCtx), mUpd), "shadow mode update on immutable table")
	assertDeny(t, immPol.EvalMutation(tenantCtx, mUpd), "tenant update on immutable table")

	mCreate := newFakeMutation(ent.OpCreate, "ReleaseEvidence")
	mCreate.fields["organizationId"] = "org_a"
	assertAllow(t, immPol.EvalMutation(tenantCtx, mCreate), "tenant create on immutable table")

	// AuditLogPolicy blocks updates unconditionally, and blocks delete unless IsAuditRetention(ctx).
	auditPol := AuditLogPolicy()
	assertDeny(t, auditPol.EvalMutation(sysCtx, newFakeMutation(ent.OpUpdateOne, "AuditLog")), "system update on audit_log")
	assertDeny(t, auditPol.EvalMutation(sysCtx, newFakeMutation(ent.OpDelete, "AuditLog")), "system delete on audit_log without retention")
	assertDeny(t, auditPol.EvalMutation(tenantCtx, newFakeMutation(ent.OpDeleteOne, "AuditLog")), "tenant delete on audit_log without retention")

	retSysCtx := tenantctx.WithAuditRetention(sysCtx)
	assertAllow(t, auditPol.EvalMutation(retSysCtx, newFakeMutation(ent.OpDelete, "AuditLog")), "system delete on audit_log WITH retention")
}

func TestApprovalHumanOnlyPolicy(t *testing.T) {
	pol := ApprovalPolicy()
	apiCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		ActorKind:      tenantctx.ActorKindAPIKey,
		KeyID:          "key_1",
	})
	humanCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		UserID:         "user_1",
		SessionID:      "sess_1",
		ActorKind:      tenantctx.ActorKindSession,
	})

	// API key may create PENDING approval (e.g. automated variant render), but CANNOT set APPROVED/REJECTED.
	mPending := newFakeMutation(ent.OpCreate, "Approval")
	mPending.fields["organizationId"] = "org_a"
	mPending.fields["status"] = "PENDING"
	assertAllow(t, pol.EvalMutation(apiCtx, mPending), "api key create PENDING approval")

	mApprove := newFakeMutation(ent.OpUpdateOne, "Approval")
	mApprove.fields["status"] = "APPROVED"
	assertDeny(t, pol.EvalMutation(apiCtx, mApprove), "api key approve")
	assertAllow(t, pol.EvalMutation(humanCtx, mApprove), "human session approve")
}

func TestUserScopedIdentityGlobalAndSystemOnlyPolicies(t *testing.T) {
	sessionCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		UserID:         "user_1",
		SessionID:      "sess_1",
		ActorKind:      tenantctx.ActorKindSession,
	})
	apiCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		ActorKind:      tenantctx.ActorKindAPIKey,
		KeyID:          "key_1",
	})
	sysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "auth:jwks"})

	// UserScopedPolicy (e.g., UserPreference singleton on "userId").
	prefPol := UserScopedPolicy("userId", true)
	assertDeny(t, prefPol.EvalQuery(context.Background(), newFakeQuery()), "user scoped missing viewer")
	assertDeny(t, prefPol.EvalQuery(apiCtx, newFakeQuery()), "user scoped api key")
	qPref := newFakeQuery()
	assertAllow(t, prefPol.EvalQuery(sessionCtx, qPref), "user scoped session query")
	if len(qPref.filter.predicates) != 1 || qPref.filter.predicates[0].String() != `userId == "user_1"` {
		t.Fatalf("unexpected user preference filter: %+v", qPref.filter.predicates)
	}

	// UserIdentityPolicy: API key can read teammate names, cannot mutate; session can update self, cannot create.
	userPol := UserIdentityPolicy()
	assertDeny(t, userPol.EvalQuery(context.Background(), newFakeQuery()), "user missing viewer")
	assertAllow(t, userPol.EvalQuery(apiCtx, newFakeQuery()), "user read under api key")
	assertDeny(t, userPol.EvalMutation(apiCtx, newFakeMutation(ent.OpUpdateOne, "User")), "user mutate under api key")
	assertDeny(t, userPol.EvalMutation(sessionCtx, newFakeMutation(ent.OpCreate, "User")), "user create under session")
	mSelf := newFakeMutation(ent.OpUpdateOne, "User")
	assertAllow(t, userPol.EvalMutation(sessionCtx, mSelf), "user self-update under session")
	if len(mSelf.filter.predicates) != 1 || mSelf.filter.predicates[0].String() != `id == "user_1"` {
		t.Fatalf("unexpected user self-update filter: %+v", mSelf.filter.predicates)
	}

	// AuthenticatedGlobalPolicy: fails closed on missing viewer, allows tenant or system.
	globalPol := AuthenticatedGlobalPolicy()
	assertDeny(t, globalPol.EvalQuery(context.Background(), newFakeQuery()), "global missing viewer")
	assertAllow(t, globalPol.EvalQuery(apiCtx, newFakeQuery()), "global tenant query")
	assertAllow(t, globalPol.EvalQuery(sysCtx, newFakeQuery()), "global system query")

	// SystemOnlyPolicy (PlatformOAuthJWK): denies missing viewer AND TenantViewer, allows SystemViewer.
	sysPol := SystemOnlyPolicy()
	assertDeny(t, sysPol.EvalQuery(context.Background(), newFakeQuery()), "system-only missing viewer")
	assertDeny(t, sysPol.EvalQuery(sessionCtx, newFakeQuery()), "system-only session viewer")
	assertDeny(t, sysPol.EvalMutation(sessionCtx, newFakeMutation(ent.OpCreate, "PlatformOAuthJWK")), "system-only session mutation")
	assertAllow(t, sysPol.EvalQuery(sysCtx, newFakeQuery()), "system-only system viewer")
}

func TestPrivacyShadowModeDiagnosticOnly(t *testing.T) {
	pol := TenantPolicy()
	shadowCtx := tenantctx.WithPrivacyShadowMode(context.Background())
	// Missing viewer in explicit shadow mode logs and allows (never default!).
	assertAllow(t, pol.EvalQuery(shadowCtx, newFakeQuery()), "shadow mode missing viewer query")
}
