package mcp

import (
	"context"
	"net/http"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
)

func getAccountAnalytics(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	q := product.AnalyticsQuery{
		From:      stringArg(args, "from"),
		To:        stringArg(args, "to"),
		TimeZone:  stringArg(args, "timeZone"),
		Grouping:  stringArg(args, "grouping"),
		Scope:     stringArg(args, "scope"),
		Sort:      stringArg(args, "sort"),
		Direction: stringArg(args, "direction"),
		Cursor:    stringArg(args, "cursor"),
		Limit:     intArg(args, "limit"),
	}
	if raw := stringArg(args, "asOf"); raw != "" {
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return nil, failWith(http.StatusBadRequest, "asOf must be an RFC3339 timestamp.")
		}
		q.AsOf = &at
	}
	return s.config.Product.GetAnalytics(ctx, actor, stringArg(args, "id"), q)
}

func listContentPillars(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	items, err := s.config.Product.ListContentPillars(ctx, actor, stringArg(args, "id"))
	return map[string]any{"items": items}, err
}

func runWeeklyProofDigest(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	force, _ := args["force"].(bool)
	return s.config.Product.RunWeeklyProofDigest(ctx, actor, stringArg(args, "id"), force)
}

func listEngagementOpportunities(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	items, err := s.config.Product.ListEngagementOpportunities(ctx, actor, stringArg(args, "status"), intArg(args, "limit"))
	return map[string]any{"items": items}, err
}

func listShortLinks(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	items, err := s.config.Product.ListShortLinks(ctx, actor, intArg(args, "limit"))
	return map[string]any{"items": items}, err
}

func createShortLink(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	var input product.CreateShortLinkInput
	if err := decode(args, &input); err != nil {
		return nil, failWith(http.StatusBadRequest, "The short link input is invalid.")
	}
	return s.config.Product.CreateShortLink(ctx, actor, input)
}

func getAttributionSummary(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	return s.config.Product.GetAttributionSummary(ctx, actor, intArg(args, "days"))
}

func listGrowthBriefs(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	items, err := s.config.Product.ListGrowthBriefs(ctx, actor, stringArg(args, "id"), intArg(args, "limit"))
	return map[string]any{"items": items}, err
}

func listSwipeItems(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	items, err := s.config.Product.ListSwipeItems(ctx, actor, stringArg(args, "socialSetId"), intArg(args, "limit"))
	return map[string]any{"items": items}, err
}

func createSwipeItem(ctx context.Context, s *Server, actor product.Actor, args map[string]any) (any, error) {
	var input product.SwipeItemInput
	if err := decode(args, &input); err != nil {
		return nil, failWith(http.StatusBadRequest, "The swipe item input is invalid.")
	}
	return s.config.Product.CreateSwipeItem(ctx, actor, input)
}
