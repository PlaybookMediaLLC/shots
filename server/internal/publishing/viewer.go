package publishing

import (
	"context"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// TenantViewer converts a publishing.Actor into an immutable tenantctx.TenantViewer.
func (a Actor) TenantViewer(sessionID string) tenantctx.TenantViewer {
	kind := tenantctx.ActorKindService
	switch strings.ToUpper(strings.TrimSpace(a.Type)) {
	case "", "USER":
		if strings.TrimSpace(a.UserID) != "" {
			kind = tenantctx.ActorKindSession
		}
	case "SUPPORT":
		kind = tenantctx.ActorKindSupport
	case "WEBHOOK":
		kind = tenantctx.ActorKindWebhook
	case "SERVICE":
		if a.Source == "api" || a.Source == "mcp" {
			kind = tenantctx.ActorKindAPIKey
		} else {
			kind = tenantctx.ActorKindService
		}
	}
	return tenantctx.TenantViewer{
		OrganizationID: a.Organization,
		UserID:         a.UserID,
		SessionID:      sessionID,
		ActorKind:      kind,
		Display:        a.Display,
		Source:         a.Source,
		RequestID:      a.RequestID,
	}
}

// ensureTenantViewer attaches a TenantViewer to ctx when ctx does not already
// carry a Viewer. An existing Viewer from an outer trusted boundary (such as
// httpapi or mcp) is never overwritten so defense-in-depth mismatch detection
// remains intact.
func ensureTenantViewer(ctx context.Context, organizationID string, actor *Actor, sessionID string) context.Context {
	if _, ok := tenantctx.FromContext(ctx); ok {
		return ctx
	}
	if actor != nil {
		tv := actor.TenantViewer(sessionID)
		if tv.OrganizationID == "" {
			tv.OrganizationID = organizationID
		}
		if tv.OrganizationID != "" || tv.UserID != "" {
			return tenantctx.WithTenantViewer(ctx, tv)
		}
	}
	if strings.TrimSpace(organizationID) != "" {
		return tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{
			OrganizationID: organizationID,
			ActorKind:      tenantctx.ActorKindService,
			Source:         "publishing",
		})
	}
	return ctx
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
// internal auth verification, cross-tenant worker polling, or reconciliation
// lookups.
func withSystemViewer(ctx context.Context, reason string) context.Context {
	reqID := ""
	if v, ok := tenantctx.FromContext(ctx); ok {
		reqID = v.RequestID()
	}
	return tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
		Reason:    reason,
		Source:    "publishing",
		RequestID: reqID,
	})
}
