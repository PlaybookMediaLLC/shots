package product

import (
	"context"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/member"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/lucsky/cuid"
)

func (c *Configuration) RequestDeletion(ctx context.Context, actor Actor, confirmation string) (*ent.WorkspaceDeletion, error) {
	ctx = ensureActorViewer(ctx, actor)
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	requester, err := tx.Member.Query().Where(member.OrganizationID(actor.OrganizationID), member.UserID(actor.UserID)).Only(ctx)
	if ent.IsNotFound(err) || (err == nil && requester.Role != "owner") {
		return nil, forbidden("Only the workspace owner can delete this workspace.")
	}
	if err != nil {
		return nil, err
	}
	org, err := tx.Organization.Query().Where(organization.ID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if org.Name != confirmation {
		return nil, invalid("Enter the exact workspace name to continue.")
	}
	scheduledFor := time.Now().UTC().Add(14 * 24 * time.Hour)
	if _, err := tx.PlatformExec(ctx, `SELECT id FROM organization WHERE id=$1 FOR NO KEY UPDATE`, actor.OrganizationID); err != nil {
		return nil, err
	}
	if _, err := tx.PlatformExec(ctx, `SELECT id FROM workspace_deletion WHERE "organizationId"=$1 FOR UPDATE`, actor.OrganizationID); err != nil {
		return nil, err
	}
	current, err := tx.WorkspaceDeletion.Query().Where(workspacedeletion.OrganizationID(actor.OrganizationID)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	var deletion *ent.WorkspaceDeletion
	if current == nil {
		deletion, err = tx.WorkspaceDeletion.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).
			SetRequestedByUserID(actor.UserID).SetStatus(workspacedeletion.StatusPENDING).SetScheduledFor(scheduledFor).Save(ctx)
	} else {
		if current.Status != workspacedeletion.StatusCANCELLED {
			return nil, conflict("Workspace deletion is already scheduled or in progress.")
		}
		deletion, err = tx.WorkspaceDeletion.UpdateOneID(current.ID).SetRequestedByUserID(actor.UserID).
			SetStatus(workspacedeletion.StatusPENDING).SetScheduledFor(scheduledFor).
			ClearCancelledAt().ClearProcessingAt().ClearLastError().Save(ctx)
	}
	if ent.IsConstraintError(err) {
		return nil, publishing.ErrConflict
	}
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.workspace_deletion_scheduled", "workspace_deletion", deletion.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return deletion.Unwrap(), nil
}

func (c *Configuration) CancelDeletion(ctx context.Context, actor Actor) (*ent.WorkspaceDeletion, error) {
	ctx = ensureActorViewer(ctx, actor)
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	currentSession, err := tx.Session.Get(ctx, actor.SessionID)
	if ent.IsNotFound(err) || (err == nil && currentSession.UserID != actor.UserID) {
		return nil, publishing.ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if currentSession.ActiveOrganizationID == nil {
		return nil, notFound("No active workspace is available to restore.")
	}
	actor.OrganizationID = *currentSession.ActiveOrganizationID
	ctx = tenantctx.WithTenantViewer(ctx, actor.TenantViewer())
	if _, err := tx.PlatformExec(ctx, `SELECT id FROM workspace_deletion WHERE "organizationId"=$1 FOR UPDATE`, actor.OrganizationID); err != nil {
		return nil, err
	}
	deletion, err := tx.WorkspaceDeletion.Query().Where(
		workspacedeletion.OrganizationID(*currentSession.ActiveOrganizationID),
		workspacedeletion.RequestedByUserID(actor.UserID),
		workspacedeletion.StatusEQ(workspacedeletion.StatusPENDING),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, notFound("No scheduled workspace deletion was found.")
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	// Once the grace period has elapsed or a purge attempt has started (even if
	// retried after an error), R2 assets may already have been permanently deleted.
	if !deletion.ScheduledFor.After(now) || deletion.LastError != nil {
		return nil, conflict("Workspace purge has already begun and can no longer be cancelled.")
	}
	count, err := tx.WorkspaceDeletion.Update().Where(
		workspacedeletion.ID(deletion.ID),
		workspacedeletion.StatusEQ(workspacedeletion.StatusPENDING),
		workspacedeletion.ScheduledForGT(now),
		workspacedeletion.LastErrorIsNil(),
	).SetStatus(workspacedeletion.StatusCANCELLED).SetCancelledAt(now).Save(ctx)
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, conflict("The workspace changed. Please retry.")
	}
	updated, err := tx.WorkspaceDeletion.Get(ctx, deletion.ID)
	if err != nil {
		return nil, err
	}
	actor.OrganizationID = updated.OrganizationID
	if err := appendConfigurationAudit(ctx, tx, actor, "product.workspace_deletion_cancelled", "workspace_deletion", updated.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated.Unwrap(), nil
}
