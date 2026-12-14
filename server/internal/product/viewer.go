package product

import (
	"context"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// TenantViewer converts a product.Actor into an immutable tenantctx.TenantViewer
// so trusted boundaries (httpapi, mcp, workers, and domain services) propagate
// consistent multi-tenant identity into Ent privacy policies.
func (a Actor) TenantViewer() tenantctx.TenantViewer {
	kind := strings.TrimSpace(a.Kind)
	if kind == "" {
		switch {
		case strings.TrimSpace(a.KeyID) != "":
			kind = tenantctx.ActorKindAPIKey
		case strings.TrimSpace(a.GrantID) != "":
			kind = tenantctx.ActorKindSupport
		case strings.TrimSpace(a.UserID) != "":
			kind = tenantctx.ActorKindSession
		default:
			kind = tenantctx.ActorKindService
		}
	}
	return tenantctx.TenantViewer{
		OrganizationID: a.OrganizationID,
		UserID:         a.UserID,
		SessionID:      a.SessionID,
		ActorKind:      kind,
		KeyID:          a.KeyID,
		GrantID:        a.GrantID,
		Display:        a.Display,
		Source:         a.Source,
		RequestID:      a.RequestID,
	}
}

// ensureActorViewer attaches actor's TenantViewer to ctx when ctx does not
// already carry a Viewer. An existing Viewer from an outer trusted boundary
// (such as httpapi or mcp) is never overwritten.
func ensureActorViewer(ctx context.Context, actor Actor) context.Context {
	if _, ok := tenantctx.FromContext(ctx); ok {
		return ctx
	}
	tv := actor.TenantViewer()
	if tv.OrganizationID == "" && tv.UserID == "" {
		return ctx
	}
	return tenantctx.WithTenantViewer(ctx, tv)
}

// ensureOrgViewer attaches a service TenantViewer scoped to organizationID
// when ctx does not already carry a Viewer.
func ensureOrgViewer(ctx context.Context, organizationID string) context.Context {
	if _, ok := tenantctx.FromContext(ctx); ok {
		return ctx
	}
	if strings.TrimSpace(organizationID) == "" {
		return ctx
	}
	return tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{
		OrganizationID: organizationID,
		ActorKind:      tenantctx.ActorKindService,
		Source:         "product",
	})
}

// ensureSystemViewer attaches an audited SystemViewer when ctx does not already
// carry a Viewer.
func ensureSystemViewer(ctx context.Context, reason string) context.Context {
	if _, ok := tenantctx.FromContext(ctx); ok {
		return ctx
	}
	return withSystemViewer(ctx, reason)
}

// withSystemViewer explicitly elevates ctx to an audited SystemViewer for
// internal auth verification, workspace bootstrap/listing, cross-workspace
// membership queries, public share/analytics lookups, and background jobs.
func withSystemViewer(ctx context.Context, reason string) context.Context {
	reqID := ""
	if v, ok := tenantctx.FromContext(ctx); ok {
		reqID = v.RequestID()
	}
	return tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
		Reason:    reason,
		Source:    "product",
		RequestID: reqID,
	})
}
