package product

import (
	"context"
	"fmt"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspaceentitlement"
)

type EntitlementSummary struct {
	// Addons is the workspace's paid add-ons (starting with Links in X posts).
	Addons WorkspaceAddonsSummary `json:"addons"`
	// Allowances is each monthly quota the plan includes, 0 while it does not
	// stand: the one figure the web shows, so it never computes its own.
	Allowances map[string]int `json:"allowances"`
	// CreditBalance is what is left of the workspace's purchased credit packs.
	CreditBalance int             `json:"creditBalance"`
	Features      map[string]bool `json:"features"`
	Plan          string          `json:"plan"`
	Status        string          `json:"status"`
}

type FeatureDecision struct {
	Allowed      bool   `json:"allowed"`
	CurrentPlan  string `json:"currentPlan"`
	RequiredPlan string `json:"requiredPlan"`
}

var minimumFeaturePlan = map[string]string{
	"asset:create": "free", "asset:read": "free", "asset:update": "free", "asset:delete": "free",
	"release:create": "free", "source-app:create": "free", "workspace:use": "free", "workspace:paid": "founder_hub", "founder_hub:pro": "founder_hub", "content:scheduling-advanced": "founder_hub", "enterprise:audit-drain": "enterprise",
	"enterprise:sso": "enterprise", "enterprise:scim": "enterprise", "campaign:workflow": "pro", "content:drafts": "free",
	OnboardingFeature: "free", CreativeSetsFeature: "pro", WhitelabelFeature: "enterprise", PermissionGroupsFeature: "enterprise",
}

// FeatureNotEntitledError reports a plan gate with the decision the web shows.
type FeatureNotEntitledError struct {
	Feature, CurrentPlan, RequiredPlan string
}

func (e *FeatureNotEntitledError) Error() string {
	return fmt.Sprintf("The %s capability is not available on the current workspace plan.", e.Feature)
}

// requireWorkspaceFeature refuses the call unless the workspace's current
// entitlement grants feature. A workspace without a subscription has none.
func (c *Configuration) requireWorkspaceFeature(ctx context.Context, organizationID, feature string) error {
	entitlement, err := c.client.WorkspaceEntitlement.Query().Where(workspaceentitlement.ID(organizationID)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	plan, _, features := evaluateBootstrapEntitlement(entitlement, time.Now().UTC())
	return requireFeature(features, plan, feature)
}

func requireFeature(features map[string]bool, plan, feature string) error {
	if features[feature] {
		return nil
	}
	return &FeatureNotEntitledError{Feature: feature, CurrentPlan: plan, RequiredPlan: minimumFeaturePlan[feature]}
}

func (c *Configuration) entitlementSummary(ctx context.Context, actor Actor) (*EntitlementSummary, error) {
	if err := c.AuthorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	row, err := c.client.WorkspaceEntitlement.Get(ctx, actor.OrganizationID)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	plan, status, features := evaluateBootstrapEntitlement(row, time.Now().UTC())
	allowances := make(map[string]int, len(monthlyQuotas))
	for name := range monthlyQuotas {
		if features["workspace:use"] {
			allowances[name] = planQuotas[plan][name]
		} else {
			allowances[name] = 0
		}
	}
	return &EntitlementSummary{Allowances: allowances, Features: features, Plan: plan, Status: status}, nil
}

// GetEntitlementSummary is the workspace's plan, standing, features, add-ons, and
// purchased credit balance, for the Billing settings page.
func (c *Configuration) GetEntitlementSummary(ctx context.Context, actor Actor) (*EntitlementSummary, error) {
	ctx = ensureActorViewer(ctx, actor)
	summary, err := c.entitlementSummary(ctx, actor)
	if err != nil {
		return nil, err
	}
	if summary.CreditBalance, err = c.creditBalance(ctx, actor.OrganizationID); err != nil {
		return nil, err
	}
	xLinks, err := c.GetXLinksSummary(ctx, actor.OrganizationID, summary.Features["workspace:use"], time.Now().UTC())
	if err != nil {
		return nil, err
	}
	summary.Addons = WorkspaceAddonsSummary{XLinks: xLinks}
	return summary, nil
}

func (c *Configuration) GetFeatureDecision(ctx context.Context, actor Actor, feature string) (*FeatureDecision, error) {
	ctx = ensureActorViewer(ctx, actor)
	requiredPlan, ok := minimumFeaturePlan[feature]
	if !ok {
		return nil, ErrInvalidInput
	}
	summary, err := c.entitlementSummary(ctx, actor)
	if err != nil {
		return nil, err
	}
	return &FeatureDecision{Allowed: summary.Features[feature], CurrentPlan: summary.Plan, RequiredPlan: requiredPlan}, nil
}

// GetFeatureDecisions evaluates multiple plan features against a single
// WorkspaceEntitlement read (AIP-231 BatchGet).
func (c *Configuration) GetFeatureDecisions(ctx context.Context, actor Actor, features []string) (map[string]*FeatureDecision, error) {
	ctx = ensureActorViewer(ctx, actor)
	if len(features) == 0 || len(features) > 50 {
		return nil, ErrInvalidInput
	}
	for _, feature := range features {
		if _, ok := minimumFeaturePlan[feature]; !ok {
			return nil, ErrInvalidInput
		}
	}
	summary, err := c.entitlementSummary(ctx, actor)
	if err != nil {
		return nil, err
	}
	decisions := make(map[string]*FeatureDecision, len(features))
	for _, feature := range features {
		decisions[feature] = &FeatureDecision{
			Allowed:      summary.Features[feature],
			CurrentPlan:  summary.Plan,
			RequiredPlan: minimumFeaturePlan[feature],
		}
	}
	return decisions, nil
}

// CheckFeatures authorizes and evaluates every requested feature against a
// single WorkspaceEntitlement lookup, returning FeatureNotEntitledError for the
// first disallowed feature in order.
func (c *Configuration) CheckFeatures(ctx context.Context, actor Actor, features ...string) error {
	ctx = ensureActorViewer(ctx, actor)
	for _, feature := range features {
		if _, ok := minimumFeaturePlan[feature]; !ok {
			return ErrInvalidInput
		}
	}
	summary, err := c.entitlementSummary(ctx, actor)
	if err != nil {
		return err
	}
	for _, feature := range features {
		if err := requireFeature(summary.Features, summary.Plan, feature); err != nil {
			return err
		}
	}
	return nil
}
