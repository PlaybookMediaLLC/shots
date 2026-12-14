package tenantctx

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ActorKind constants identify how a TenantViewer authenticated into the platform.
const (
	ActorKindSession = "session"
	ActorKindAPIKey  = "api_key"
	ActorKindSupport = "support"
	ActorKindWebhook = "webhook"
	ActorKindService = "service"
)

// Sentinel errors returned when context viewer invariants are not met.
var (
	ErrMissingViewer               = errors.New("tenantctx: missing viewer in context")
	ErrNotTenantViewer             = errors.New("tenantctx: viewer is not a tenant viewer")
	ErrMissingOrganizationID       = errors.New("tenantctx: viewer missing organization_id")
	ErrMissingSocialOrganizationID = errors.New("tenantctx: viewer missing social_organization_id")
	ErrEmptySystemReason           = errors.New("tenantctx: system viewer requires non-empty reason")
)

// ViewerKind discriminates between an absent viewer, a tenant-scoped viewer,
// and an explicit audited system viewer.
type ViewerKind uint8

const (
	ViewerKindNone ViewerKind = iota
	ViewerKindTenant
	ViewerKindSystem
)

// String returns a human-readable label for k.
func (k ViewerKind) String() string {
	switch k {
	case ViewerKindTenant:
		return "tenant"
	case ViewerKindSystem:
		return "system"
	default:
		return "none"
	}
}

// TenantViewer carries the authenticated tenant identity propagated across
// platform and social Ent boundaries without importing either Ent package
// (preserving ADR-0002 separation).
type TenantViewer struct {
	OrganizationID       string
	SocialOrganizationID string
	UserID               string
	SessionID            string
	Role                 string
	ActorKind            string
	KeyID                string
	GrantID              string
	Display              string
	Source               string
	RequestID            string
}

// IsSession reports whether the tenant viewer represents a signed-in human
// session rather than an API key, webhook, support grant, or service actor.
// It fails closed unless UserID is non-empty and both KeyID and GrantID are
// empty so an omitted ActorKind on an API key or support grant never escalates
// to a human session.
func (t TenantViewer) IsSession() bool {
	kind := strings.TrimSpace(t.ActorKind)
	if kind != "" && kind != ActorKindSession {
		return false
	}
	return strings.TrimSpace(t.UserID) != "" &&
		strings.TrimSpace(t.KeyID) == "" &&
		strings.TrimSpace(t.GrantID) == ""
}

func normalizeTenantViewer(tv TenantViewer) TenantViewer {
	tv.OrganizationID = strings.TrimSpace(tv.OrganizationID)
	tv.SocialOrganizationID = strings.TrimSpace(tv.SocialOrganizationID)
	tv.UserID = strings.TrimSpace(tv.UserID)
	tv.SessionID = strings.TrimSpace(tv.SessionID)
	tv.Role = strings.TrimSpace(tv.Role)
	tv.ActorKind = strings.TrimSpace(tv.ActorKind)
	tv.KeyID = strings.TrimSpace(tv.KeyID)
	tv.GrantID = strings.TrimSpace(tv.GrantID)
	tv.Display = strings.TrimSpace(tv.Display)
	tv.Source = strings.TrimSpace(tv.Source)
	tv.RequestID = strings.TrimSpace(tv.RequestID)
	return tv
}

// SystemViewer identifies an explicit internal-system operation (background
// worker, maintenance job, auth lookup, migration bootstrap, webhook dispatch).
// Reason is required and must be non-empty for auditability.
type SystemViewer struct {
	Reason    string
	RequestID string
	Source    string
}

// Validate checks that s carries a non-empty Reason.
func (s SystemViewer) Validate() error {
	if strings.TrimSpace(s.Reason) == "" {
		return ErrEmptySystemReason
	}
	return nil
}

func normalizeSystemViewer(sv SystemViewer) SystemViewer {
	sv.Reason = strings.TrimSpace(sv.Reason)
	sv.RequestID = strings.TrimSpace(sv.RequestID)
	sv.Source = strings.TrimSpace(sv.Source)
	return sv
}

// Viewer is an immutable identity snapshot attached to a context.Context.
// Its unexported fields ensure that once constructed, callers cannot mutate
// tenant or system scope in place.
type Viewer struct {
	kind   ViewerKind
	tenant TenantViewer
	system SystemViewer
}

// NewTenantViewer constructs an immutable tenant-scoped Viewer.
func NewTenantViewer(tv TenantViewer) Viewer {
	return Viewer{
		kind:   ViewerKindTenant,
		tenant: normalizeTenantViewer(tv),
	}
}

// NewSystemViewer constructs an immutable system Viewer, returning
// ErrEmptySystemReason if sv.Reason is empty or whitespace-only.
func NewSystemViewer(sv SystemViewer) (Viewer, error) {
	norm := normalizeSystemViewer(sv)
	if norm.Reason == "" {
		return Viewer{}, ErrEmptySystemReason
	}
	return Viewer{
		kind:   ViewerKindSystem,
		system: norm,
	}, nil
}

// Kind returns the viewer classification.
func (v Viewer) Kind() ViewerKind { return v.kind }

// IsZero reports whether v represents an uninitialized or invalid viewer.
func (v Viewer) IsZero() bool {
	switch v.kind {
	case ViewerKindTenant:
		return false
	case ViewerKindSystem:
		return strings.TrimSpace(v.system.Reason) == ""
	default:
		return true
	}
}

// IsTenant reports whether v is a tenant-scoped viewer.
func (v Viewer) IsTenant() bool { return v.kind == ViewerKindTenant }

// IsSystem reports whether v is an audited system viewer with a non-empty reason.
func (v Viewer) IsSystem() bool {
	return v.kind == ViewerKindSystem && strings.TrimSpace(v.system.Reason) != ""
}

// IsSession reports whether v is a tenant viewer acting via a human session.
func (v Viewer) IsSession() bool {
	return v.IsTenant() && v.tenant.IsSession()
}

// Tenant returns a copy of the underlying TenantViewer and true if v is a tenant viewer.
func (v Viewer) Tenant() (TenantViewer, bool) {
	if !v.IsTenant() {
		return TenantViewer{}, false
	}
	return v.tenant, true
}

// System returns a copy of the underlying SystemViewer and true if v is a valid system viewer.
func (v Viewer) System() (SystemViewer, bool) {
	if !v.IsSystem() {
		return SystemViewer{}, false
	}
	return v.system, true
}

// OrganizationID returns the platform organization ID, or "" for system/zero viewers.
func (v Viewer) OrganizationID() string {
	if !v.IsTenant() {
		return ""
	}
	return v.tenant.OrganizationID
}

// SocialOrganizationID returns the resolved social organization ID (goOrganizationId),
// or "" if unset or for system/zero viewers.
func (v Viewer) SocialOrganizationID() string {
	if !v.IsTenant() {
		return ""
	}
	return v.tenant.SocialOrganizationID
}

// UserID returns the acting user ID, or "" for system/zero viewers.
func (v Viewer) UserID() string {
	if !v.IsTenant() {
		return ""
	}
	return v.tenant.UserID
}

// SessionID returns the session ID, or "" if unset or for system/zero viewers.
func (v Viewer) SessionID() string {
	if !v.IsTenant() {
		return ""
	}
	return v.tenant.SessionID
}

// Role returns the workspace role, or "" if unset or for system/zero viewers.
func (v Viewer) Role() string {
	if !v.IsTenant() {
		return ""
	}
	return v.tenant.Role
}

// ActorKind returns the tenant actor kind ("session", "api_key", "support",
// "webhook", "service"). When ActorKind is omitted on a tenant viewer, it
// infers ActorKindAPIKey if KeyID is set, ActorKindSupport if GrantID is set,
// ActorKindSession only if UserID is non-empty, or "" otherwise.
func (v Viewer) ActorKind() string {
	if !v.IsTenant() {
		return ""
	}
	if v.tenant.ActorKind != "" {
		return v.tenant.ActorKind
	}
	if v.tenant.KeyID != "" {
		return ActorKindAPIKey
	}
	if v.tenant.GrantID != "" {
		return ActorKindSupport
	}
	if v.tenant.UserID != "" {
		return ActorKindSession
	}
	return ""
}

// KeyID returns the API key ID when acting via an API key.
func (v Viewer) KeyID() string {
	if !v.IsTenant() {
		return ""
	}
	return v.tenant.KeyID
}

// GrantID returns the support access grant ID when acting via support access.
func (v Viewer) GrantID() string {
	if !v.IsTenant() {
		return ""
	}
	return v.tenant.GrantID
}

// Display returns the safe audit display label.
func (v Viewer) Display() string {
	if !v.IsTenant() {
		return ""
	}
	return v.tenant.Display
}

// Source returns the origin label (e.g. "api", "mcp", "callback", worker name).
func (v Viewer) Source() string {
	switch v.kind {
	case ViewerKindTenant:
		return v.tenant.Source
	case ViewerKindSystem:
		return v.system.Source
	default:
		return ""
	}
}

// RequestID returns the correlation request ID for either tenant or system viewers.
func (v Viewer) RequestID() string {
	switch v.kind {
	case ViewerKindTenant:
		return v.tenant.RequestID
	case ViewerKindSystem:
		return v.system.RequestID
	default:
		return ""
	}
}

// Reason returns the required system reason for system viewers, or "".
func (v Viewer) Reason() string {
	if !v.IsSystem() {
		return ""
	}
	return v.system.Reason
}

// WithSocialOrganizationID returns a new immutable copy of v with
// SocialOrganizationID set when v is a tenant viewer. Non-tenant viewers are
// returned unchanged.
func (v Viewer) WithSocialOrganizationID(socialOrgID string) Viewer {
	if !v.IsTenant() {
		return v
	}
	updated := v
	updated.tenant.SocialOrganizationID = strings.TrimSpace(socialOrgID)
	return updated
}

// String returns a safe, secret-free diagnostic representation of v.
func (v Viewer) String() string {
	switch v.kind {
	case ViewerKindTenant:
		return fmt.Sprintf("tenant(org=%q social_org=%q user=%q kind=%q role=%q req=%q)",
			v.tenant.OrganizationID,
			v.tenant.SocialOrganizationID,
			v.tenant.UserID,
			v.ActorKind(),
			v.tenant.Role,
			v.tenant.RequestID,
		)
	case ViewerKindSystem:
		if !v.IsSystem() {
			return "system(invalid)"
		}
		return fmt.Sprintf("system(reason=%q source=%q req=%q)",
			v.system.Reason,
			v.system.Source,
			v.system.RequestID,
		)
	default:
		return "none"
	}
}

type (
	viewerContextKey            struct{}
	skipSoftDeleteKey           struct{}
	includeSoftDeletedKey       struct{}
	allowUnboundedQueryKey      struct{}
	auditRetentionKey           struct{}
	orgTransferKey              struct{}
	skipAuditHookKey            struct{}
	privacyShadowModeContextKey struct{}
)

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// WithViewer attaches v to ctx. If v is zero/invalid, it explicitly clears any
// previously attached viewer so downstream privacy checks fail closed.
func WithViewer(ctx context.Context, v Viewer) context.Context {
	base := nonNilContext(ctx)
	if v.IsZero() {
		return context.WithValue(base, viewerContextKey{}, Viewer{})
	}
	return context.WithValue(base, viewerContextKey{}, v)
}

// WithTenantViewer attaches an immutable TenantViewer to ctx.
func WithTenantViewer(ctx context.Context, tv TenantViewer) context.Context {
	return WithViewer(ctx, NewTenantViewer(tv))
}

// WithSystemViewer attaches an immutable SystemViewer to ctx.
// If sv.Reason is empty or whitespace-only, any prior viewer on ctx is cleared
// so downstream privacy checks fail closed rather than escalating privileges.
func WithSystemViewer(ctx context.Context, sv SystemViewer) context.Context {
	v, err := NewSystemViewer(sv)
	if err != nil {
		return WithViewer(ctx, Viewer{})
	}
	return WithViewer(ctx, v)
}

// WithSocialOrganizationID enriches an existing TenantViewer on ctx with the
// resolved social organization ID (goOrganizationId from social_tenant_binding).
// If ctx has no TenantViewer, ctx is returned unchanged.
func WithSocialOrganizationID(ctx context.Context, socialOrgID string) context.Context {
	v, ok := FromContext(ctx)
	if !ok || !v.IsTenant() {
		return nonNilContext(ctx)
	}
	return WithViewer(ctx, v.WithSocialOrganizationID(socialOrgID))
}

// FromContext extracts the immutable Viewer attached to ctx.
// Returns (Viewer{}, false) if ctx is nil, unset, or holds an invalid viewer.
func FromContext(ctx context.Context) (Viewer, bool) {
	if ctx == nil {
		return Viewer{}, false
	}
	v, ok := ctx.Value(viewerContextKey{}).(Viewer)
	if !ok || v.IsZero() {
		return Viewer{}, false
	}
	return v, true
}

// IsSession reports whether ctx carries a TenantViewer authenticated via a
// human user session.
func IsSession(ctx context.Context) bool {
	v, ok := FromContext(ctx)
	return ok && v.IsSession()
}

// RequireOrganizationID returns the non-empty platform OrganizationID from the
// TenantViewer in ctx, or a typed sentinel error if absent, non-tenant, or empty.
func RequireOrganizationID(ctx context.Context) (string, error) {
	v, ok := FromContext(ctx)
	if !ok {
		return "", ErrMissingViewer
	}
	if !v.IsTenant() {
		return "", ErrNotTenantViewer
	}
	if v.tenant.OrganizationID == "" {
		return "", ErrMissingOrganizationID
	}
	return v.tenant.OrganizationID, nil
}

// RequireSocialOrganizationID returns the non-empty resolved SocialOrganizationID
// (goOrganizationId) from the TenantViewer in ctx, or a typed sentinel error if
// absent, non-tenant, or empty.
func RequireSocialOrganizationID(ctx context.Context) (string, error) {
	v, ok := FromContext(ctx)
	if !ok {
		return "", ErrMissingViewer
	}
	if !v.IsTenant() {
		return "", ErrNotTenantViewer
	}
	if v.tenant.SocialOrganizationID == "" {
		return "", ErrMissingSocialOrganizationID
	}
	return v.tenant.SocialOrganizationID, nil
}

// WithSkipSoftDelete marks ctx so soft-delete mutation hooks perform a hard
// DELETE (used by retention purges, workspace deletion, and voice cleanup).
func WithSkipSoftDelete(ctx context.Context) context.Context {
	return context.WithValue(nonNilContext(ctx), skipSoftDeleteKey{}, true)
}

// IsSkipSoftDelete reports whether hard-delete bypass is active on ctx.
func IsSkipSoftDelete(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(skipSoftDeleteKey{}).(bool)
	return v
}

// WithIncludeSoftDeleted marks ctx so soft-delete traversal interceptors do not
// filter out rows with non-nil deleted_at.
func WithIncludeSoftDeleted(ctx context.Context) context.Context {
	return context.WithValue(nonNilContext(ctx), includeSoftDeletedKey{}, true)
}

// IsIncludeSoftDeleted reports whether soft-deleted rows should be included.
func IsIncludeSoftDeleted(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(includeSoftDeletedKey{}).(bool)
	return v
}

// WithAllowUnboundedQuery marks ctx as explicitly permitted to bypass the
// default upper-bound limit interceptor (for streaming, exports, or maintenance).
func WithAllowUnboundedQuery(ctx context.Context) context.Context {
	return context.WithValue(nonNilContext(ctx), allowUnboundedQueryKey{}, true)
}

// IsAllowUnboundedQuery reports whether unbounded list queries are allowed on ctx.
func IsAllowUnboundedQuery(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(allowUnboundedQueryKey{}).(bool)
	return v
}

// WithAuditRetention marks ctx for audited audit_log retention deletion
// (mirroring PostgreSQL shots.audit_retention = 'on').
func WithAuditRetention(ctx context.Context) context.Context {
	return context.WithValue(nonNilContext(ctx), auditRetentionKey{}, true)
}

// IsAuditRetention reports whether audited retention deletion is active on ctx.
func IsAuditRetention(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(auditRetentionKey{}).(bool)
	return v
}

// WithOrgTransfer marks ctx for an authorized cross-organization ownership
// transfer (such as social_set_transfer).
func WithOrgTransfer(ctx context.Context) context.Context {
	return context.WithValue(nonNilContext(ctx), orgTransferKey{}, true)
}

// IsOrgTransfer reports whether an explicit organization transfer is active on ctx.
func IsOrgTransfer(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(orgTransferKey{}).(bool)
	return v
}

// WithSkipAuditHook marks ctx to skip automatic audit-hook emission (used by
// paths that explicitly record their own domain audit event to avoid duplicates).
func WithSkipAuditHook(ctx context.Context) context.Context {
	return context.WithValue(nonNilContext(ctx), skipAuditHookKey{}, true)
}

// IsSkipAuditHook reports whether automatic audit-hook emission should be skipped.
func IsSkipAuditHook(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(skipAuditHookKey{}).(bool)
	return v
}

// WithPrivacyShadowMode marks ctx to evaluate privacy rules in shadow-log mode
// during Phase A rollout verification.
func WithPrivacyShadowMode(ctx context.Context) context.Context {
	return context.WithValue(nonNilContext(ctx), privacyShadowModeContextKey{}, true)
}

// IsPrivacyShadowMode reports whether privacy shadow mode is active on ctx.
func IsPrivacyShadowMode(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(privacyShadowModeContextKey{}).(bool)
	return v
}
