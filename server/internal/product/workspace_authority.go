package product

import (
	"context"
	"slices"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/workspaceplan"
)

// Serialize workspace mutations before holding the session and user identity
// through commitment. All authorization reads must use the transaction client.
func lockWorkspaceSession(ctx context.Context, tx *ent.Tx, actor Actor, org string) error {
	if !actor.IsSession() {
		return publishing.ErrForbidden
	}
	found, err := workspaceplan.LockWorkspace(ctx, tx, org)
	if err != nil {
		return err
	}
	if !found {
		return publishing.ErrNotFound
	}
	for _, q := range []struct {
		sql string
		id  string
	}{
		{`SELECT id FROM session WHERE id=$1 FOR UPDATE`, actor.SessionID},
		{`SELECT id FROM "user" WHERE id=$1 FOR SHARE`, actor.UserID},
	} {
		if _, err := tx.PlatformExec(ctx, q.sql, q.id); err != nil {
			return err
		}
	}
	return nil
}

func lockWorkspaceMembership(ctx context.Context, tx *ent.Tx, actor Actor) error {
	_, _, err := lockWorkspaceMembershipRow(ctx, tx, actor)
	return err
}

func lockWorkspaceMembershipRow(ctx context.Context, tx *ent.Tx, actor Actor) (string, string, error) {
	if err := lockWorkspaceSession(ctx, tx, actor, actor.OrganizationID); err != nil {
		return "", "", err
	}
	var (
		memberID string
		role     string
		count    int
	)
	err := tx.Client().PlatformQuery(ctx,
		`SELECT id, role FROM member WHERE "organizationId"=$1 AND "userId"=$2 FOR UPDATE`,
		[]any{actor.OrganizationID, actor.UserID},
		func(row entsql.ColumnScanner) error {
			count++
			return row.Scan(&memberID, &role)
		},
	)
	if err != nil {
		return "", "", err
	}
	if count != 1 {
		return "", "", nil
	}
	return memberID, role, nil
}

func workspaceAdministrator(ctx context.Context, tx *ent.Tx, actor Actor, permission string) error {
	memberID, _, err := lockWorkspaceMembershipRow(ctx, tx, actor)
	if err != nil {
		return err
	}
	role, err := NewConfiguration(tx.Client()).auth.AuthorizedRole(ctx, actor.OrganizationID, actor.UserID, actor.SessionID, "owner", "admin")
	if err != nil {
		return err
	}
	if memberID == "" {
		return requireNotDenied(ctx, tx.Client(), actor, permission)
	}
	denied, err := deniedPermissionsForMember(ctx, tx.Client(), actor.OrganizationID, memberID, role)
	if err != nil {
		return err
	}
	if slices.Contains(denied, permission) {
		return publishing.ErrForbidden
	}
	return nil
}
