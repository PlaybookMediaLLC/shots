package product

import (
	"context"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/accountdeletionrequest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/member"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/lucsky/cuid"
)

// Account deletion (RFC 024) is a request, not a switch. A person who still
// owns a workspace must delete it or hand it over first, because a workspace
// without an owner has nobody to pay for it or to administer it. After a grace
// period the maintenance job signs the person out everywhere, removes their
// sign-in methods and memberships, and anonymizes the user row; the row stays
// so audit history keeps a stable actor.

// AccountDeletionGrace is how long a request waits before it is carried out.
const AccountDeletionGrace = 14 * 24 * time.Hour

// freshSessionAge is how recent a sign-in a destructive personal action needs.
const freshSessionAge = 15 * time.Minute

// AccountDeletionBlocker is something that must be resolved first.
type AccountDeletionBlocker struct {
	Code          string `json:"code"`
	Message       string `json:"message"`
	WorkspaceID   string `json:"workspaceId"`
	WorkspaceName string `json:"workspaceName"`
}

// AccountDeletionRecord is a request as the API returns it.
type AccountDeletionRecord struct {
	ExecuteAfter time.Time `json:"executeAfter"`
	ID           string    `json:"id"`
	RequestedAt  time.Time `json:"requestedAt"`
	Status       string    `json:"status"`
}

// AccountDeletionStatus is the open request, if any, and what blocks one.
type AccountDeletionStatus struct {
	Blockers []AccountDeletionBlocker `json:"blockers"`
	Request  *AccountDeletionRecord   `json:"request"`
}

// AccountDeletionBlockedError refuses a request while blockers remain.
type AccountDeletionBlockedError struct{ Blockers []AccountDeletionBlocker }

func (e *AccountDeletionBlockedError) Error() string {
	return "Delete or hand over the workspaces you own before deleting your account."
}

func (e *AccountDeletionBlockedError) Unwrap() error { return publishing.ErrConflict }

func accountDeletionRecord(row *ent.AccountDeletionRequest) *AccountDeletionRecord {
	if row == nil {
		return nil
	}
	return &AccountDeletionRecord{ExecuteAfter: row.ExecuteAfter, ID: row.ID, RequestedAt: row.RequestedAt, Status: string(row.Status)}
}

// accountDeletionBlockers lists the live workspaces the person owns and any
// retained Founder Hub shared attachments reported over the internal HTTP API.
func (c *Configuration) accountDeletionBlockers(ctx context.Context, client *ent.Client, userID string) ([]AccountDeletionBlocker, error) {
	blockers := []AccountDeletionBlocker{}
	if err := client.PlatformQuery(ctx, `SELECT m."organizationId", o.name
		FROM member m
		JOIN organization o ON o.id = m."organizationId"
		WHERE m."userId" = $1
		  AND position('owner' in m.role) > 0
		  AND NOT EXISTS (
			SELECT 1 FROM workspace_deletion d
			WHERE d."organizationId" = m."organizationId"
			  AND d.status IN ('PURGED', 'PROCESSING')
		  )`, []any{userID}, func(row entsql.ColumnScanner) error {
		var orgID, orgName string
		if err := row.Scan(&orgID, &orgName); err != nil {
			return err
		}
		blockers = append(blockers, AccountDeletionBlocker{
			Code:          "owns_workspace",
			WorkspaceID:   orgID,
			WorkspaceName: orgName,
			Message:       "You own " + orgName + ". Delete it or make someone else its owner.",
		})
		return nil
	}); err != nil {
		return nil, err
	}
	var accountUserID string
	if err := client.PlatformQuery(ctx, `SELECT "accountUserId"::text FROM platform_founder_hub_user WHERE "userId" = $1`, []any{userID}, func(row entsql.ColumnScanner) error {
		return row.Scan(&accountUserID)
	}); err != nil {
		return nil, err
	}
	if accountUserID != "" {
		if c.founderHubClient == nil {
			return nil, ErrStorageUnavailable
		}
		hubBlockers, err := c.founderHubClient.DeletionBlockers(ctx, accountUserID)
		if err != nil {
			return nil, mapHubClientError(err)
		}
		if len(hubBlockers) > 0 {
			orgIDs := make([]string, 0, len(hubBlockers))
			seen := make(map[string]struct{}, len(hubBlockers))
			for _, hb := range hubBlockers {
				if _, ok := seen[hb.OrganizationID]; !ok {
					seen[hb.OrganizationID] = struct{}{}
					orgIDs = append(orgIDs, hb.OrganizationID)
				}
			}
			orgs, err := client.Organization.Query().
				Where(organization.IDIn(orgIDs...)).
				Select(organization.FieldID, organization.FieldName).
				All(ctx)
			if err != nil {
				return nil, err
			}
			orgNames := make(map[string]string, len(orgs))
			for _, o := range orgs {
				orgNames[o.ID] = o.Name
			}
			for _, hb := range hubBlockers {
				name := orgNames[hb.OrganizationID]
				if name == "" {
					name = hb.OrganizationID
				}
				blockers = append(blockers, AccountDeletionBlocker{
					Code:          "shared_attachments",
					WorkspaceID:   hb.OrganizationID,
					WorkspaceName: name,
					Message:       "This workspace has shared attachments stored under your account. They must be transferred or removed before your account can be deleted.",
				})
			}
		}
	}
	return blockers, nil
}

func (c *Configuration) openAccountDeletion(ctx context.Context, userID string) (*ent.AccountDeletionRequest, error) {
	row, err := c.client.AccountDeletionRequest.Query().Where(accountdeletionrequest.UserID(userID),
		accountdeletionrequest.StatusIn(accountdeletionrequest.StatusREQUESTED, accountdeletionrequest.StatusPROCESSING)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	return row, err
}

// GetAccountDeletion reports the person's open deletion request and blockers.
func (c *Configuration) GetAccountDeletion(ctx context.Context, actor Actor) (*AccountDeletionStatus, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return nil, err
	}
	blockers, err := c.accountDeletionBlockers(ctx, c.client, actor.UserID)
	if err != nil {
		return nil, err
	}
	open, err := c.openAccountDeletion(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	return &AccountDeletionStatus{Blockers: blockers, Request: accountDeletionRecord(open)}, nil
}

// RequestAccountDeletion schedules the person's account for deletion. The
// confirmation must be their sign-in email, the session must be fresh, and no
// owned workspace may remain. A repeat returns the open request.
func (c *Configuration) RequestAccountDeletion(ctx context.Context, actor Actor, confirmation string) (*AccountDeletionStatus, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return nil, err
	}
	user, err := c.client.User.Get(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(confirmation), user.Email) {
		return nil, invalid("Type your sign-in email to confirm.")
	}
	session, err := c.client.Session.Get(ctx, actor.SessionID)
	if ent.IsNotFound(err) || (err == nil && session.UserID != actor.UserID) {
		return nil, publishing.ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if time.Since(session.CreatedAt) > freshSessionAge {
		return nil, userError{publishing.ErrUnauthorized, "Sign in again to confirm it is you, then request deletion."}
	}
	blockers, err := c.accountDeletionBlockers(ctx, c.client, actor.UserID)
	if err != nil {
		return nil, err
	}
	if len(blockers) > 0 {
		return nil, &AccountDeletionBlockedError{Blockers: blockers}
	}
	open, err := c.openAccountDeletion(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	if open == nil {
		tx, err := c.client.Tx(ctx)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		open, err = tx.AccountDeletionRequest.Create().SetID(cuid.New()).SetUserID(actor.UserID).
			SetExecuteAfter(time.Now().UTC().Add(AccountDeletionGrace)).Save(ctx)
		if ent.IsConstraintError(err) {
			return c.GetAccountDeletion(ctx, actor)
		}
		if err != nil {
			return nil, err
		}
		if err := appendAccountDeletionAudit(ctx, tx, actor, "product.account_deletion_requested", open.ID,
			map[string]any{"executeAfter": open.ExecuteAfter}); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	}
	return &AccountDeletionStatus{Blockers: []AccountDeletionBlocker{}, Request: accountDeletionRecord(open)}, nil
}

// CancelAccountDeletion withdraws the person's open request.
func (c *Configuration) CancelAccountDeletion(ctx context.Context, actor Actor) (*AccountDeletionStatus, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return nil, err
	}
	open, err := c.openAccountDeletion(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	if open == nil {
		return nil, notFound("There is no account deletion to cancel.")
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	count, err := tx.AccountDeletionRequest.Update().Where(accountdeletionrequest.ID(open.ID),
		accountdeletionrequest.StatusEQ(accountdeletionrequest.StatusREQUESTED)).
		SetStatus(accountdeletionrequest.StatusCANCELLED).SetCancelledAt(time.Now().UTC()).Save(ctx)
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, conflict("Your account deletion changed. Reload and try again.")
	}
	if err := appendAccountDeletionAudit(ctx, tx, actor, "product.account_deletion_cancelled", open.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c.GetAccountDeletion(ctx, actor)
}

func appendAccountDeletionAudit(ctx context.Context, tx *ent.Tx, actor Actor, action, requestID string, metadata ...map[string]any) error {
	auditCtx := withSystemViewer(ctx, "product:account-deletion-audit")
	memberships, err := tx.Member.Query().Where(member.UserID(actor.UserID)).All(auditCtx)
	if err != nil {
		return err
	}
	// With no memberships, the retained request and its timestamps are the person's audit record.
	for _, membership := range memberships {
		scoped := actor
		scoped.OrganizationID = membership.OrganizationID
		if err := appendConfigurationAudit(auditCtx, tx, scoped, action, "account_deletion_request", requestID, metadata...); err != nil {
			return err
		}
	}
	return nil
}
