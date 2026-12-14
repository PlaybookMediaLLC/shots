package tenantctx

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTenantViewerContextAndImmutability(t *testing.T) {
	input := TenantViewer{
		OrganizationID:       " org_123 ",
		SocialOrganizationID: " social_org_456 ",
		UserID:               " user_789 ",
		SessionID:            " sess_1 ",
		Role:                 " admin ",
		ActorKind:            ActorKindSession,
		KeyID:                "",
		GrantID:              "",
		Display:              " Alice ",
		Source:               " web ",
		RequestID:            " req_abc ",
	}
	ctx := WithTenantViewer(context.Background(), input)

	// Mutating the caller's struct after WithTenantViewer must not affect ctx.
	input.OrganizationID = "org_tampered"
	input.SocialOrganizationID = "social_tampered"
	input.Role = "owner"

	v, ok := FromContext(ctx)
	if !ok {
		t.Fatal("expected viewer in context")
	}
	if !v.IsTenant() || v.IsSystem() || v.IsZero() || v.Kind() != ViewerKindTenant {
		t.Fatalf("unexpected viewer classification: kind=%v tenant=%v system=%v zero=%v", v.Kind(), v.IsTenant(), v.IsSystem(), v.IsZero())
	}
	if !v.IsSession() || !IsSession(ctx) {
		t.Fatal("expected session viewer")
	}
	if got := v.OrganizationID(); got != "org_123" {
		t.Fatalf("OrganizationID = %q, want org_123", got)
	}
	if got := v.SocialOrganizationID(); got != "social_org_456" {
		t.Fatalf("SocialOrganizationID = %q, want social_org_456", got)
	}
	if got := v.UserID(); got != "user_789" {
		t.Fatalf("UserID = %q, want user_789", got)
	}
	if got := v.SessionID(); got != "sess_1" {
		t.Fatalf("SessionID = %q, want sess_1", got)
	}
	if got := v.Role(); got != "admin" {
		t.Fatalf("Role = %q, want admin", got)
	}
	if got := v.ActorKind(); got != ActorKindSession {
		t.Fatalf("ActorKind = %q, want %q", got, ActorKindSession)
	}
	if got := v.Display(); got != "Alice" {
		t.Fatalf("Display = %q, want Alice", got)
	}
	if got := v.Source(); got != "web" {
		t.Fatalf("Source = %q, want web", got)
	}
	if got := v.RequestID(); got != "req_abc" {
		t.Fatalf("RequestID = %q, want req_abc", got)
	}
	if got := v.Reason(); got != "" {
		t.Fatalf("Reason for tenant viewer = %q, want empty", got)
	}

	// Copy returned by Tenant() must not allow mutating Viewer.
	tvCopy, ok := v.Tenant()
	if !ok {
		t.Fatal("expected Tenant() ok")
	}
	tvCopy.OrganizationID = "mutated"
	if v.OrganizationID() != "org_123" {
		t.Fatal("Viewer mutated via Tenant() copy")
	}
	if _, ok := v.System(); ok {
		t.Fatal("expected System() false for tenant viewer")
	}

	orgID, err := RequireOrganizationID(ctx)
	if err != nil || orgID != "org_123" {
		t.Fatalf("RequireOrganizationID = (%q, %v), want (org_123, nil)", orgID, err)
	}
	socialID, err := RequireSocialOrganizationID(ctx)
	if err != nil || socialID != "social_org_456" {
		t.Fatalf("RequireSocialOrganizationID = (%q, %v), want (social_org_456, nil)", socialID, err)
	}

	if s := v.String(); !strings.Contains(s, "org_123") || !strings.Contains(s, "social_org_456") {
		t.Fatalf("unexpected String(): %q", s)
	}
}

func TestActorKindsAndSessionDetection(t *testing.T) {
	cases := []struct {
		name        string
		userID      string
		actorKind   string
		keyID       string
		grantID     string
		wantSession bool
		wantKind    string
	}{
		{name: "default empty with user and no key/grant is session", userID: "user_1", actorKind: "", wantSession: true, wantKind: ActorKindSession},
		{name: "explicit session with user and no key/grant", userID: "user_1", actorKind: ActorKindSession, wantSession: true, wantKind: ActorKindSession},
		{name: "empty actor kind with key_id fails closed as non-session", userID: "user_1", actorKind: "", keyID: "key_1", wantSession: false, wantKind: ActorKindAPIKey},
		{name: "empty actor kind with grant_id fails closed as non-session", userID: "user_1", actorKind: "", grantID: "grant_1", wantSession: false, wantKind: ActorKindSupport},
		{name: "explicit session with key_id fails closed", userID: "user_1", actorKind: ActorKindSession, keyID: "key_1", wantSession: false, wantKind: ActorKindSession},
		{name: "explicit session with grant_id fails closed", userID: "user_1", actorKind: ActorKindSession, grantID: "grant_1", wantSession: false, wantKind: ActorKindSession},
		{name: "empty actor kind without user_id fails closed", userID: "", actorKind: "", wantSession: false, wantKind: ""},
		{name: "explicit session without user_id fails closed", userID: "", actorKind: ActorKindSession, wantSession: false, wantKind: ActorKindSession},
		{name: "api_key is not session", userID: "user_1", actorKind: ActorKindAPIKey, keyID: "key_1", wantSession: false, wantKind: ActorKindAPIKey},
		{name: "support is not session", userID: "user_1", actorKind: ActorKindSupport, grantID: "grant_1", wantSession: false, wantKind: ActorKindSupport},
		{name: "webhook is not session", userID: "user_1", actorKind: ActorKindWebhook, wantSession: false, wantKind: ActorKindWebhook},
		{name: "service is not session", userID: "user_1", actorKind: ActorKindService, wantSession: false, wantKind: ActorKindService},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithTenantViewer(context.Background(), TenantViewer{
				OrganizationID: "org_1",
				UserID:         tc.userID,
				ActorKind:      tc.actorKind,
				KeyID:          tc.keyID,
				GrantID:        tc.grantID,
			})
			v, ok := FromContext(ctx)
			if !ok {
				t.Fatal("expected viewer")
			}
			if got := IsSession(ctx); got != tc.wantSession {
				t.Fatalf("IsSession = %v, want %v", got, tc.wantSession)
			}
			if got := v.ActorKind(); got != tc.wantKind {
				t.Fatalf("ActorKind = %q, want %q", got, tc.wantKind)
			}
			if v.KeyID() != tc.keyID || v.GrantID() != tc.grantID {
				t.Fatalf("KeyID/GrantID mismatch: %q / %q", v.KeyID(), v.GrantID())
			}
		})
	}
}

func TestWithSocialOrganizationIDEnrichment(t *testing.T) {
	ctx := WithTenantViewer(context.Background(), TenantViewer{OrganizationID: "org_1"})
	if _, err := RequireSocialOrganizationID(ctx); !errors.Is(err, ErrMissingSocialOrganizationID) {
		t.Fatalf("expected ErrMissingSocialOrganizationID, got %v", err)
	}

	enriched := WithSocialOrganizationID(ctx, " social_99 ")
	got, err := RequireSocialOrganizationID(enriched)
	if err != nil || got != "social_99" {
		t.Fatalf("RequireSocialOrganizationID = (%q, %v), want (social_99, nil)", got, err)
	}
	// Original context must remain unchanged.
	if _, err := RequireSocialOrganizationID(ctx); !errors.Is(err, ErrMissingSocialOrganizationID) {
		t.Fatalf("original ctx mutated: err=%v", err)
	}

	// Non-tenant contexts are unaffected.
	sysCtx := WithSystemViewer(context.Background(), SystemViewer{Reason: "social:token-refresh"})
	sysCtx2 := WithSocialOrganizationID(sysCtx, "social_99")
	v, ok := FromContext(sysCtx2)
	if !ok || !v.IsSystem() || v.SocialOrganizationID() != "" {
		t.Fatalf("expected system viewer unchanged, got %v", v)
	}
}

func TestSystemViewerRequiresNonEmptyReasonAndFailsClosed(t *testing.T) {
	if _, err := NewSystemViewer(SystemViewer{}); !errors.Is(err, ErrEmptySystemReason) {
		t.Fatalf("expected ErrEmptySystemReason for empty reason, got %v", err)
	}
	if _, err := NewSystemViewer(SystemViewer{Reason: "   \t\n "}); !errors.Is(err, ErrEmptySystemReason) {
		t.Fatalf("expected ErrEmptySystemReason for whitespace reason, got %v", err)
	}
	if err := (SystemViewer{Reason: "   "}).Validate(); !errors.Is(err, ErrEmptySystemReason) {
		t.Fatalf("Validate expected ErrEmptySystemReason, got %v", err)
	}

	// Replacing a valid viewer with an invalid empty-reason SystemViewer must
	// clear the slot (fail closed) rather than leaking the previous viewer.
	tenantCtx := WithTenantViewer(context.Background(), TenantViewer{OrganizationID: "org_1"})
	clearedCtx := WithSystemViewer(tenantCtx, SystemViewer{Reason: "   "})
	if _, ok := FromContext(clearedCtx); ok {
		t.Fatal("expected invalid SystemViewer to clear viewer and fail closed")
	}

	validCtx := WithSystemViewer(tenantCtx, SystemViewer{
		Reason:    " worker:scheduled-posts ",
		RequestID: " req_sys ",
		Source:    " temporal ",
	})
	v, ok := FromContext(validCtx)
	if !ok {
		t.Fatal("expected valid system viewer")
	}
	if !v.IsSystem() || v.IsTenant() || v.IsZero() || v.Kind() != ViewerKindSystem {
		t.Fatalf("unexpected system viewer state: %+v", v)
	}
	if v.Reason() != "worker:scheduled-posts" || v.RequestID() != "req_sys" || v.Source() != "temporal" {
		t.Fatalf("unexpected system viewer fields: reason=%q req=%q source=%q", v.Reason(), v.RequestID(), v.Source())
	}
	if IsSession(validCtx) {
		t.Fatal("system viewer must never report IsSession=true")
	}
	if _, err := RequireOrganizationID(validCtx); !errors.Is(err, ErrNotTenantViewer) {
		t.Fatalf("RequireOrganizationID on system viewer: got %v, want ErrNotTenantViewer", err)
	}
	if _, err := RequireSocialOrganizationID(validCtx); !errors.Is(err, ErrNotTenantViewer) {
		t.Fatalf("RequireSocialOrganizationID on system viewer: got %v, want ErrNotTenantViewer", err)
	}
	sv, ok := v.System()
	if !ok || sv.Reason != "worker:scheduled-posts" {
		t.Fatalf("System() = (%+v, %v)", sv, ok)
	}
	if _, ok := v.Tenant(); ok {
		t.Fatal("Tenant() must return false on system viewer")
	}
	if s := v.String(); !strings.Contains(s, "worker:scheduled-posts") {
		t.Fatalf("unexpected system String(): %q", s)
	}
}

func TestMissingAndEmptyViewerErrorsAndNilContextSafety(t *testing.T) {
	var nilCtx context.Context
	if _, ok := FromContext(nilCtx); ok {
		t.Fatal("FromContext(nil) must return false")
	}
	if IsSession(nilCtx) {
		t.Fatal("IsSession(nil) must return false")
	}
	if _, err := RequireOrganizationID(context.Background()); !errors.Is(err, ErrMissingViewer) {
		t.Fatalf("expected ErrMissingViewer, got %v", err)
	}
	if _, err := RequireSocialOrganizationID(context.Background()); !errors.Is(err, ErrMissingViewer) {
		t.Fatalf("expected ErrMissingViewer, got %v", err)
	}

	emptyOrgCtx := WithTenantViewer(context.Background(), TenantViewer{UserID: "u1"})
	if _, err := RequireOrganizationID(emptyOrgCtx); !errors.Is(err, ErrMissingOrganizationID) {
		t.Fatalf("expected ErrMissingOrganizationID, got %v", err)
	}
	if _, err := RequireSocialOrganizationID(emptyOrgCtx); !errors.Is(err, ErrMissingSocialOrganizationID) {
		t.Fatalf("expected ErrMissingSocialOrganizationID, got %v", err)
	}

	// Zero Viewer passed to WithViewer clears prior viewer.
	cleared := WithViewer(emptyOrgCtx, Viewer{})
	if _, ok := FromContext(cleared); ok {
		t.Fatal("WithViewer(zero) must clear viewer")
	}
}

func TestExplicitContextFlagsAreIsolatedAndDefaultFalse(t *testing.T) {
	base := context.Background()

	type flagSpec struct {
		name string
		set  func(context.Context) context.Context
		get  func(context.Context) bool
	}

	flags := []flagSpec{
		{name: "SkipSoftDelete", set: WithSkipSoftDelete, get: IsSkipSoftDelete},
		{name: "IncludeSoftDeleted", set: WithIncludeSoftDeleted, get: IsIncludeSoftDeleted},
		{name: "AllowUnboundedQuery", set: WithAllowUnboundedQuery, get: IsAllowUnboundedQuery},
		{name: "AuditRetention", set: WithAuditRetention, get: IsAuditRetention},
		{name: "OrgTransfer", set: WithOrgTransfer, get: IsOrgTransfer},
		{name: "SkipAuditHook", set: WithSkipAuditHook, get: IsSkipAuditHook},
		{name: "PrivacyShadowMode", set: WithPrivacyShadowMode, get: IsPrivacyShadowMode},
	}

	var nilCtx context.Context
	for _, f := range flags {
		if f.get(nilCtx) {
			t.Fatalf("%s(nil) must be false", f.name)
		}
		if f.get(base) {
			t.Fatalf("%s(Background) must default to false", f.name)
		}
	}

	// Setting one flag must activate ONLY that flag and never bleed into others.
	for i, target := range flags {
		ctx := target.set(base)
		for j, check := range flags {
			got := check.get(ctx)
			want := i == j
			if got != want {
				t.Fatalf("after %s: %s = %v, want %v", target.name, check.name, got, want)
			}
		}
	}

	// Composing all flags with a viewer preserves every flag and the viewer.
	ctx := WithTenantViewer(base, TenantViewer{OrganizationID: "org_1", SocialOrganizationID: "soc_1"})
	for _, f := range flags {
		ctx = f.set(ctx)
	}
	for _, f := range flags {
		if !f.get(ctx) {
			t.Fatalf("expected %s true in composed context", f.name)
		}
	}
	if orgID, err := RequireOrganizationID(ctx); err != nil || orgID != "org_1" {
		t.Fatalf("viewer lost after setting flags: orgID=%q err=%v", orgID, err)
	}
}
