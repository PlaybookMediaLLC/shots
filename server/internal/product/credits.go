package product

import (
	"context"
	"fmt"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacecreditgrant"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/lucsky/cuid"
)

// CreditGrantInput is a paid credit pack. The web facade verified the payment
// with the billing provider before forwarding it.
type CreditGrantInput struct {
	Credits        int    `json:"credits"`
	OrganizationID string `json:"organizationId"`
	Provider       string `json:"provider"`
	// Reference is the provider's id for the purchase, e.g. a Checkout session.
	Reference string `json:"reference"`
}

// CreditGrantResult is the workspace's purchased balance after the grant.
type CreditGrantResult struct {
	Balance  int  `json:"balance"`
	Replayed bool `json:"replayed"`
}

// GrantWorkspaceCredits adds a purchased credit pack once per provider
// reference; a replay changes nothing and answers with the current balance.
func (c *Configuration) GrantWorkspaceCredits(ctx context.Context, input CreditGrantInput) (*CreditGrantResult, error) {
	ctx = withSystemViewer(ctx, "billing:grant-credits")
	if input.Credits <= 0 || input.Credits > maxQuotaAmount(QuotaAICredits) ||
		input.OrganizationID == "" || len(input.OrganizationID) > 128 ||
		input.Provider == "" || len(input.Provider) > 80 || input.Reference == "" || len(input.Reference) > 255 {
		return nil, ErrInvalidInput
	}
	exists, err := c.client.Organization.Query().Where(organization.ID(input.OrganizationID)).Exist(ctx)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("workspace not found: %w", publishing.ErrNotFound)
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	grantID := cuid.New()
	err = tx.WorkspaceCreditGrant.Create().SetID(grantID).SetOrganizationID(input.OrganizationID).
		SetProvider(input.Provider).SetReference(input.Reference).
		SetCredits(input.Credits).SetRemaining(input.Credits).Exec(ctx)
	replayed := false
	if err != nil {
		if !ent.IsConstraintError(err) {
			return nil, err
		}
		_ = tx.Rollback()
		dup, checkErr := c.client.WorkspaceCreditGrant.Query().Where(
			workspacecreditgrant.OrganizationID(input.OrganizationID),
			workspacecreditgrant.Provider(input.Provider),
			workspacecreditgrant.Reference(input.Reference),
		).Exist(ctx)
		if checkErr != nil {
			return nil, checkErr
		}
		if !dup {
			return nil, err
		}
		replayed = true
	} else {
		if err := publishing.AppendAudit(ctx, tx, publishing.AuditInput{
			Action: "billing.credits_granted", Actor: publishing.Actor{Display: input.Provider, RequestID: input.Reference, Type: "SERVICE"},
			EntityID: grantID, EntityType: "workspace_credit_grant", Organization: input.OrganizationID,
			Outcome:  auditlog.OutcomeSUCCEEDED,
			Metadata: map[string]any{"credits": input.Credits, "provider": input.Provider, "reference": input.Reference},
		}); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	}
	balance, err := c.creditBalance(ctx, input.OrganizationID)
	if err != nil {
		return nil, err
	}
	return &CreditGrantResult{Balance: balance, Replayed: replayed}, nil
}

func (c *Configuration) creditGrants(ctx context.Context, org string) ([]*ent.WorkspaceCreditGrant, error) {
	return c.client.WorkspaceCreditGrant.Query().
		Where(workspacecreditgrant.OrganizationID(org), workspacecreditgrant.RemainingGT(0)).
		Order(ent.Asc(workspacecreditgrant.FieldCreatedAt), ent.Asc(workspacecreditgrant.FieldID)).All(ctx)
}

// creditBalance is what is left of a workspace's purchased packs.
func (c *Configuration) creditBalance(ctx context.Context, org string) (int, error) {
	grants, err := c.creditGrants(ctx, org)
	if err != nil {
		return 0, err
	}
	balance := 0
	for _, grant := range grants {
		balance += grant.Remaining
	}
	return balance, nil
}

// drawCredits draws up to amount from active credit grants inside a single SQL
// transaction with FOR UPDATE row locks so concurrent draws serialize cleanly
// without races or negative balances. If available credits are less than amount,
// the remaining balance is exhausted and taken < amount signals the overrun.
func (c *Configuration) drawCredits(ctx context.Context, org string, amount int) (taken, balance int, err error) {
	if amount <= 0 {
		bal, err := c.creditBalance(ctx, org)
		return 0, bal, err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	type lockedGrant struct {
		id        string
		remaining int
	}
	var grants []lockedGrant
	totalAvailable := 0
	if err := tx.PlatformQuery(ctx,
		`SELECT id, remaining FROM workspace_credit_grant WHERE "organizationId" = $1 AND remaining > 0 ORDER BY "createdAt" ASC, id ASC FOR UPDATE`,
		[]any{org},
		func(row entsql.ColumnScanner) error {
			var g lockedGrant
			if err := row.Scan(&g.id, &g.remaining); err != nil {
				return err
			}
			grants = append(grants, g)
			totalAvailable += g.remaining
			return nil
		}); err != nil {
		return 0, 0, err
	}
	for _, grant := range grants {
		take := min(amount-taken, grant.remaining)
		if take <= 0 {
			break
		}
		updated, err := tx.WorkspaceCreditGrant.Update().
			Where(workspacecreditgrant.ID(grant.id), workspacecreditgrant.RemainingGTE(take)).
			AddRemaining(-take).Save(ctx)
		if err != nil {
			return 0, 0, err
		}
		if updated != 1 {
			return 0, 0, fmt.Errorf("credit grant %s changed under lock", grant.id)
		}
		taken += take
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return taken, totalAvailable - taken, nil
}
