package graphql

import (
	"context"
	"fmt"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/approval"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/creativevariant"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/publicationattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

// verifyNodeTenant provides defense-in-depth alongside TenantReadInterceptor:
// whenever OrganizationID was projected on the node, confirm it matches orgID.
func verifyNodeTenant(node ent.Noder, orgID string) error {
	if node == nil {
		return nil
	}
	var got string
	switch n := node.(type) {
	case *ent.ScheduledPost:
		got = n.OrganizationID
	case *ent.ChannelConnection:
		got = n.OrganizationID
	case *ent.PublicationAttempt:
		got = n.OrganizationID
	case *ent.CreativeVariant:
		got = n.OrganizationID
	case *ent.Approval:
		got = n.OrganizationID
	case *ent.Asset:
		got = n.OrganizationID
	case *ent.Campaign:
		got = n.OrganizationID
	case *ent.Release:
		got = n.OrganizationID
	default:
		return publishing.ErrForbidden
	}
	if got != "" && got != orgID {
		return publishing.ErrForbidden
	}
	return nil
}

func (r *Resolver) batchLoadNodes(ctx context.Context, orgID string, nt NodeType, rawIDs []string) (map[string]ent.Noder, error) {
	out := make(map[string]ent.Noder, len(rawIDs))
	switch nt {
	case NodeScheduledPost:
		q, err := r.readClient.ScheduledPost.Query().ForOrganization(orgID).Where(scheduledpost.IDIn(rawIDs...)).CollectFields(ctx, string(nt), "Node")
		if err != nil {
			return nil, err
		}
		rows, err := q.All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.ID] = row
		}
	case NodeChannelConnection:
		q, err := r.readClient.ChannelConnection.Query().ForOrganization(orgID).Where(channelconnection.IDIn(rawIDs...)).CollectFields(ctx, string(nt), "Node")
		if err != nil {
			return nil, err
		}
		rows, err := q.All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.ID] = row
		}
	case NodePublicationAttempt:
		q, err := r.readClient.PublicationAttempt.Query().ForOrganization(orgID).Where(publicationattempt.IDIn(rawIDs...)).CollectFields(ctx, string(nt), "Node")
		if err != nil {
			return nil, err
		}
		rows, err := q.All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.ID] = row
		}
	case NodeCreativeVariant:
		q, err := r.readClient.CreativeVariant.Query().ForOrganization(orgID).Where(creativevariant.IDIn(rawIDs...)).CollectFields(ctx, string(nt), "Node")
		if err != nil {
			return nil, err
		}
		rows, err := q.All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.ID] = row
		}
	case NodeApproval:
		q, err := r.readClient.Approval.Query().ForOrganization(orgID).Where(approval.IDIn(rawIDs...)).CollectFields(ctx, string(nt), "Node")
		if err != nil {
			return nil, err
		}
		rows, err := q.All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.ID] = row
		}
	case NodeAsset:
		q, err := r.readClient.Asset.Query().ForOrganization(orgID).Where(asset.IDIn(rawIDs...)).CollectFields(ctx, string(nt), "Node")
		if err != nil {
			return nil, err
		}
		rows, err := q.All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.ID] = row
		}
	case NodeCampaign:
		q, err := r.readClient.Campaign.Query().ForOrganization(orgID).Where(campaign.IDIn(rawIDs...)).CollectFields(campaignProjection(ctx), string(nt), "Node")
		if err != nil {
			return nil, err
		}
		rows, err := q.All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.ID] = row
		}
	case NodeRelease:
		q, err := r.readClient.Release.Query().ForOrganization(orgID).Where(release.IDIn(rawIDs...)).CollectFields(ctx, string(nt), "Node")
		if err != nil {
			return nil, err
		}
		rows, err := q.All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.ID] = row
		}
	default:
		return nil, fmt.Errorf("%w: unsupported node type %q", product.ErrInvalidInput, nt)
	}
	return out, nil
}
