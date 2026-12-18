package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
)

// AudienceGrowthStore exposes the Phase 1-3 audience growth capabilities over HTTP.
type AudienceGrowthStore interface {
	ListContentPillars(context.Context, product.Actor, string) ([]product.ContentPillarRecord, error)
	SeedDefaultContentPillars(context.Context, product.Actor, string) ([]product.ContentPillarRecord, error)
	CreateContentPillar(context.Context, product.Actor, string, product.ContentPillarInput) (*product.ContentPillarRecord, error)
	UpdateContentPillar(context.Context, product.Actor, string, string, product.ContentPillarInput) (*product.ContentPillarRecord, error)
	DeleteContentPillar(context.Context, product.Actor, string, string) error

	GetWeeklyDigestConfig(context.Context, product.Actor, string) (*product.WeeklyDigestConfigRecord, error)
	UpsertWeeklyDigestConfig(context.Context, product.Actor, string, product.WeeklyDigestConfigInput) (*product.WeeklyDigestConfigRecord, error)
	ListWeeklyDigestRuns(context.Context, product.Actor, string, int) ([]product.WeeklyDigestRunRecord, error)
	RunWeeklyProofDigest(context.Context, product.Actor, string, bool) (*product.WeeklyDigestRunRecord, error)

	ExtractVoiceDNA(context.Context, product.Actor, string, bool) (*product.VoiceDNAExtractionResult, error)

	ListSwipeItems(context.Context, product.Actor, string, int) ([]product.SwipeItemRecord, error)
	CreateSwipeItem(context.Context, product.Actor, product.SwipeItemInput) (*product.SwipeItemRecord, error)
	DeleteSwipeItem(context.Context, product.Actor, string) error

	ListEngagementTopics(context.Context, product.Actor) ([]product.EngagementTopicRecord, error)
	CreateEngagementTopic(context.Context, product.Actor, product.EngagementTopicInput) (*product.EngagementTopicRecord, error)
	DeleteEngagementTopic(context.Context, product.Actor, string) error
	ListEngagementOpportunities(context.Context, product.Actor, string, int) ([]product.EngagementOpportunityRecord, error)
	UpdateEngagementOpportunityStatus(context.Context, product.Actor, string, string, *string) (*product.EngagementOpportunityRecord, error)
	ScanEngagementTopics(context.Context, product.Actor, string) ([]product.EngagementOpportunityRecord, error)

	ListSocialInboxReplies(context.Context, product.Actor, string, int) ([]product.SocialInboxReplyRecord, error)
	UpdateSocialInboxReplyStatus(context.Context, product.Actor, string, string) (*product.SocialInboxReplyRecord, error)

	ListDraftQuotes(context.Context, product.Actor, string) ([]product.CrossAccountQuoteRecord, error)
	CreateDraftQuote(context.Context, product.Actor, string, product.CrossAccountQuoteInput) (*product.CrossAccountQuoteRecord, error)
	DeleteDraftQuote(context.Context, product.Actor, string, string) error
	ListCrossAccountQuotes(context.Context, product.Actor, string) ([]product.CrossAccountQuoteRecord, error)
	CreateCrossAccountQuote(context.Context, product.Actor, string, product.CrossAccountQuoteInput) (*product.CrossAccountQuoteRecord, error)
	DeleteCrossAccountQuote(context.Context, product.Actor, string, string) error

	ListEvergreenWinners(context.Context, product.Actor, string, int, int) ([]product.EvergreenWinnerRecord, error)

	ListShortLinks(context.Context, product.Actor, int) ([]product.ShortLinkRecord, error)
	CreateShortLink(context.Context, product.Actor, product.CreateShortLinkInput) (*product.ShortLinkRecord, error)
	ResolveShortLinkClick(context.Context, string) (string, error)
	RecordAttributionEvent(context.Context, string, product.AttributionEventInput) error
	GetAttributionSummary(context.Context, product.Actor, int) (*product.AttributionSummary, error)

	ListGrowthBriefs(context.Context, product.Actor, string, int) ([]product.GrowthBriefRecord, error)
	GenerateGrowthBrief(context.Context, product.Actor, string, int) (*product.GrowthBriefRecord, error)
	ApplyGrowthInsight(context.Context, product.Actor, string, string, string) (*product.GrowthBriefRecord, error)

	SubscribePublicProfile(context.Context, string, string, *string) (*product.AudienceAddition, error)
}

func (s *Server) registerAudienceGrowth(mux *http.ServeMux) {
	// Phase 1: Content Pillars, Weekly Proof Digest, Voice DNA, Swipe File
	mux.Handle("GET /v1/social-sets/{id}/pillars", s.authenticateProduct(http.HandlerFunc(s.listContentPillars)))
	mux.Handle("POST /v1/social-sets/{id}/pillars/seed", s.authenticateProduct(http.HandlerFunc(s.seedContentPillars)))
	mux.Handle("POST /v1/social-sets/{id}/pillars", s.authenticateProduct(http.HandlerFunc(s.createContentPillar)))
	mux.Handle("PATCH /v1/social-sets/{id}/pillars/{pillarId}", s.authenticateProduct(http.HandlerFunc(s.updateContentPillar)))
	mux.Handle("DELETE /v1/social-sets/{id}/pillars/{pillarId}", s.authenticateProduct(http.HandlerFunc(s.deleteContentPillar)))

	mux.Handle("GET /v1/social-sets/{id}/weekly-digest", s.authenticateProduct(http.HandlerFunc(s.getWeeklyDigestConfig)))
	mux.Handle("PUT /v1/social-sets/{id}/weekly-digest", s.authenticateProduct(http.HandlerFunc(s.upsertWeeklyDigestConfig)))
	mux.Handle("GET /v1/social-sets/{id}/weekly-digest/runs", s.authenticateProduct(http.HandlerFunc(s.listWeeklyDigestRuns)))
	mux.Handle("POST /v1/social-sets/{id}/weekly-digest/run-now", s.authenticateProduct(http.HandlerFunc(s.runWeeklyProofDigest)))

	mux.Handle("POST /v1/social-sets/{id}/writing-assistant/extract-voice", s.authenticateProduct(http.HandlerFunc(s.extractVoiceDNA)))

	mux.Handle("GET /v1/swipe-items", s.authenticateProduct(http.HandlerFunc(s.listSwipeItems)))
	mux.Handle("POST /v1/swipe-items", s.authenticateProduct(http.HandlerFunc(s.createSwipeItem)))
	mux.Handle("DELETE /v1/swipe-items/{itemId}", s.authenticateProduct(http.HandlerFunc(s.deleteSwipeItem)))

	// Phase 2: Compliant Engagement Radar, Reply Inbox, Cross-Account Quotes, Evergreen Recycling, Public Profile Subscribe
	mux.Handle("GET /v1/engage/topics", s.authenticateProduct(http.HandlerFunc(s.listEngagementTopics)))
	mux.Handle("POST /v1/engage/topics", s.authenticateProduct(http.HandlerFunc(s.createEngagementTopic)))
	mux.Handle("DELETE /v1/engage/topics/{topicId}", s.authenticateProduct(http.HandlerFunc(s.deleteEngagementTopic)))
	mux.Handle("GET /v1/engage/opportunities", s.authenticateProduct(http.HandlerFunc(s.listEngagementOpportunities)))
	mux.Handle("PATCH /v1/engage/opportunities/{itemId}", s.authenticateProduct(http.HandlerFunc(s.updateEngagementOpportunity)))
	mux.Handle("POST /v1/engage/scan", s.authenticateProduct(http.HandlerFunc(s.scanEngagementTopics)))
	mux.Handle("GET /v1/engage/inbox", s.authenticateProduct(http.HandlerFunc(s.listSocialInboxReplies)))
	mux.Handle("PATCH /v1/engage/inbox/{itemId}", s.authenticateProduct(http.HandlerFunc(s.updateSocialInboxReply)))

	mux.Handle("GET /v1/content-drafts/{id}/cross-quotes", s.authenticateProduct(http.HandlerFunc(s.listDraftQuotes)))
	mux.Handle("POST /v1/content-drafts/{id}/cross-quotes", s.authenticateProduct(http.HandlerFunc(s.createDraftQuote)))
	mux.Handle("DELETE /v1/content-drafts/{id}/cross-quotes/{quoteId}", s.authenticateProduct(http.HandlerFunc(s.deleteDraftQuote)))
	mux.Handle("GET /v1/scheduled-posts/{id}/cross-quotes", s.authenticateProduct(http.HandlerFunc(s.listCrossAccountQuotes)))
	mux.Handle("POST /v1/scheduled-posts/{id}/cross-quotes", s.authenticateProduct(http.HandlerFunc(s.createCrossAccountQuote)))
	mux.Handle("DELETE /v1/scheduled-posts/{id}/cross-quotes/{quoteId}", s.authenticateProduct(http.HandlerFunc(s.deleteCrossAccountQuote)))

	mux.Handle("GET /v1/social-sets/{id}/evergreen-winners", s.authenticateProduct(http.HandlerFunc(s.listEvergreenWinners)))
	mux.Handle("POST /v1/internal/public-profiles/{slug}/subscribe", s.authenticateService(http.HandlerFunc(s.subscribePublicProfile)))

	// Phase 3: Attribution Short Links, Public Redirect/Widget, Inspectable Weekly Growth Brief
	mux.Handle("GET /v1/short-links", s.authenticateProduct(http.HandlerFunc(s.listShortLinks)))
	mux.Handle("POST /v1/short-links", s.authenticateProduct(http.HandlerFunc(s.createShortLink)))
	mux.Handle("GET /v1/attribution/summary", s.authenticateProduct(http.HandlerFunc(s.getAttributionSummary)))
	mux.Handle("POST /v1/internal/short-links/{code}/click", s.authenticateService(http.HandlerFunc(s.resolveShortLinkClick)))
	mux.Handle("POST /v1/internal/attribution/{orgId}", s.authenticateService(http.HandlerFunc(s.recordAttributionEvent)))

	mux.Handle("GET /v1/social-sets/{id}/growth-briefs", s.authenticateProduct(http.HandlerFunc(s.listGrowthBriefs)))
	mux.Handle("POST /v1/social-sets/{id}/growth-briefs/generate", s.authenticateProduct(http.HandlerFunc(s.generateGrowthBrief)))
	mux.Handle("POST /v1/social-sets/{id}/growth-briefs/{briefId}/insights/{insightId}/apply", s.authenticateProduct(http.HandlerFunc(s.applyGrowthInsight)))
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}

func (s *Server) listContentPillars(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListContentPillars(r.Context(), workspaceActor(r), r.PathValue("id"))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) seedContentPillars(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.SeedDefaultContentPillars(r.Context(), workspaceActor(r), r.PathValue("id"))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) createContentPillar(w http.ResponseWriter, r *http.Request) {
	var input product.ContentPillarInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid content pillar")
		return
	}
	item, err := s.configuration.CreateContentPillar(r.Context(), workspaceActor(r), r.PathValue("id"), input)
	respond(w, http.StatusCreated, item, err)
}

func (s *Server) updateContentPillar(w http.ResponseWriter, r *http.Request) {
	var input product.ContentPillarInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid content pillar update")
		return
	}
	item, err := s.configuration.UpdateContentPillar(r.Context(), workspaceActor(r), r.PathValue("id"), r.PathValue("pillarId"), input)
	respond(w, http.StatusOK, item, err)
}

func (s *Server) deleteContentPillar(w http.ResponseWriter, r *http.Request) {
	err := s.configuration.DeleteContentPillar(r.Context(), workspaceActor(r), r.PathValue("id"), r.PathValue("pillarId"))
	respond(w, http.StatusOK, map[string]bool{"deleted": true}, err)
}

func (s *Server) getWeeklyDigestConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.configuration.GetWeeklyDigestConfig(r.Context(), workspaceActor(r), r.PathValue("id"))
	respond(w, http.StatusOK, cfg, err)
}

func (s *Server) upsertWeeklyDigestConfig(w http.ResponseWriter, r *http.Request) {
	var input product.WeeklyDigestConfigInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid weekly digest settings")
		return
	}
	cfg, err := s.configuration.UpsertWeeklyDigestConfig(r.Context(), workspaceActor(r), r.PathValue("id"), input)
	respond(w, http.StatusOK, cfg, err)
}

func (s *Server) listWeeklyDigestRuns(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListWeeklyDigestRuns(r.Context(), workspaceActor(r), r.PathValue("id"), queryInt(r, "limit", 10))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) runWeeklyProofDigest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeDecodeError(w, err, "invalid weekly proof digest request")
		return
	}
	run, err := s.configuration.RunWeeklyProofDigest(r.Context(), workspaceActor(r), r.PathValue("id"), body.Force)
	respond(w, http.StatusOK, run, err)
}

func (s *Server) extractVoiceDNA(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Apply bool `json:"apply"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeDecodeError(w, err, "invalid voice DNA request")
		return
	}
	res, err := s.configuration.ExtractVoiceDNA(r.Context(), workspaceActor(r), r.PathValue("id"), body.Apply)
	respond(w, http.StatusOK, res, err)
}

func (s *Server) listSwipeItems(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListSwipeItems(r.Context(), workspaceActor(r), r.URL.Query().Get("socialSetId"), queryInt(r, "limit", 50))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) createSwipeItem(w http.ResponseWriter, r *http.Request) {
	var input product.SwipeItemInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid swipe item")
		return
	}
	item, err := s.configuration.CreateSwipeItem(r.Context(), workspaceActor(r), input)
	respond(w, http.StatusCreated, item, err)
}

func (s *Server) deleteSwipeItem(w http.ResponseWriter, r *http.Request) {
	err := s.configuration.DeleteSwipeItem(r.Context(), workspaceActor(r), r.PathValue("itemId"))
	respond(w, http.StatusOK, map[string]bool{"deleted": true}, err)
}

func (s *Server) listEngagementTopics(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListEngagementTopics(r.Context(), workspaceActor(r))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) createEngagementTopic(w http.ResponseWriter, r *http.Request) {
	var input product.EngagementTopicInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid engagement topic")
		return
	}
	item, err := s.configuration.CreateEngagementTopic(r.Context(), workspaceActor(r), input)
	respond(w, http.StatusCreated, item, err)
}

func (s *Server) deleteEngagementTopic(w http.ResponseWriter, r *http.Request) {
	err := s.configuration.DeleteEngagementTopic(r.Context(), workspaceActor(r), r.PathValue("topicId"))
	respond(w, http.StatusOK, map[string]bool{"deleted": true}, err)
}

func (s *Server) listEngagementOpportunities(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListEngagementOpportunities(r.Context(), workspaceActor(r), r.URL.Query().Get("status"), queryInt(r, "limit", 40))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) updateEngagementOpportunity(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status       string  `json:"status"`
		DraftedReply *string `json:"draftedReply"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid opportunity update")
		return
	}
	item, err := s.configuration.UpdateEngagementOpportunityStatus(r.Context(), workspaceActor(r), r.PathValue("itemId"), body.Status, body.DraftedReply)
	respond(w, http.StatusOK, item, err)
}

func (s *Server) scanEngagementTopics(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TopicID string `json:"topicId"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeDecodeError(w, err, "invalid engagement scan request")
		return
	}
	items, err := s.configuration.ScanEngagementTopics(r.Context(), workspaceActor(r), body.TopicID)
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) listSocialInboxReplies(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListSocialInboxReplies(r.Context(), workspaceActor(r), r.URL.Query().Get("status"), queryInt(r, "limit", 50))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) updateSocialInboxReply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid inbox reply update")
		return
	}
	item, err := s.configuration.UpdateSocialInboxReplyStatus(r.Context(), workspaceActor(r), r.PathValue("itemId"), body.Status)
	respond(w, http.StatusOK, item, err)
}

func (s *Server) listDraftQuotes(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListDraftQuotes(r.Context(), workspaceActor(r), r.PathValue("id"))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) createDraftQuote(w http.ResponseWriter, r *http.Request) {
	var input product.CrossAccountQuoteInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid cross-account quote")
		return
	}
	item, err := s.configuration.CreateDraftQuote(r.Context(), workspaceActor(r), r.PathValue("id"), input)
	respond(w, http.StatusCreated, item, err)
}

func (s *Server) deleteDraftQuote(w http.ResponseWriter, r *http.Request) {
	err := s.configuration.DeleteDraftQuote(r.Context(), workspaceActor(r), r.PathValue("id"), r.PathValue("quoteId"))
	respond(w, http.StatusOK, map[string]bool{"deleted": true}, err)
}

func (s *Server) listCrossAccountQuotes(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListCrossAccountQuotes(r.Context(), workspaceActor(r), r.PathValue("id"))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) createCrossAccountQuote(w http.ResponseWriter, r *http.Request) {
	var input product.CrossAccountQuoteInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid cross-account quote")
		return
	}
	item, err := s.configuration.CreateCrossAccountQuote(r.Context(), workspaceActor(r), r.PathValue("id"), input)
	respond(w, http.StatusCreated, item, err)
}

func (s *Server) deleteCrossAccountQuote(w http.ResponseWriter, r *http.Request) {
	err := s.configuration.DeleteCrossAccountQuote(r.Context(), workspaceActor(r), r.PathValue("id"), r.PathValue("quoteId"))
	respond(w, http.StatusOK, map[string]bool{"deleted": true}, err)
}

func (s *Server) listEvergreenWinners(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListEvergreenWinners(r.Context(), workspaceActor(r), r.PathValue("id"), queryInt(r, "minAgeDays", 30), queryInt(r, "limit", 10))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) subscribePublicProfile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string  `json:"email"`
		Name  *string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid subscription request")
		return
	}
	res, err := s.configuration.SubscribePublicProfile(r.Context(), r.PathValue("slug"), body.Email, body.Name)
	respond(w, http.StatusOK, res, err)
}

func (s *Server) listShortLinks(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListShortLinks(r.Context(), workspaceActor(r), queryInt(r, "limit", 50))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) createShortLink(w http.ResponseWriter, r *http.Request) {
	var input product.CreateShortLinkInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid short link")
		return
	}
	item, err := s.configuration.CreateShortLink(r.Context(), workspaceActor(r), input)
	respond(w, http.StatusCreated, item, err)
}

func (s *Server) resolveShortLinkClick(w http.ResponseWriter, r *http.Request) {
	dest, err := s.configuration.ResolveShortLinkClick(r.Context(), r.PathValue("code"))
	respond(w, http.StatusOK, map[string]string{"destinationUrl": dest}, err)
}

func (s *Server) recordAttributionEvent(w http.ResponseWriter, r *http.Request) {
	var input product.AttributionEventInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid attribution event")
		return
	}
	err := s.configuration.RecordAttributionEvent(r.Context(), r.PathValue("orgId"), input)
	respond(w, http.StatusCreated, map[string]bool{"recorded": true}, err)
}

func (s *Server) getAttributionSummary(w http.ResponseWriter, r *http.Request) {
	summary, err := s.configuration.GetAttributionSummary(r.Context(), workspaceActor(r), queryInt(r, "days", 30))
	respond(w, http.StatusOK, summary, err)
}

func (s *Server) listGrowthBriefs(w http.ResponseWriter, r *http.Request) {
	items, err := s.configuration.ListGrowthBriefs(r.Context(), workspaceActor(r), r.PathValue("id"), queryInt(r, "limit", 8))
	respond(w, http.StatusOK, map[string]any{"items": items}, err)
}

func (s *Server) generateGrowthBrief(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Days int `json:"days"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeDecodeError(w, err, "invalid growth brief request")
		return
	}
	brief, err := s.configuration.GenerateGrowthBrief(r.Context(), workspaceActor(r), r.PathValue("id"), body.Days)
	respond(w, http.StatusCreated, brief, err)
}

func (s *Server) applyGrowthInsight(w http.ResponseWriter, r *http.Request) {
	brief, err := s.configuration.ApplyGrowthInsight(r.Context(), workspaceActor(r), r.PathValue("id"), r.PathValue("briefId"), r.PathValue("insightId"))
	respond(w, http.StatusOK, brief, err)
}
