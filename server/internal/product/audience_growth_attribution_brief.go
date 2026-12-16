package product

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/analyticspost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/attributionevent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/growthbrief"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/shortlink"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/lucsky/cuid"
)

// ShortLinkRecord is a workspace-scoped tracked redirect link.
type ShortLinkRecord struct {
	ID              string     `json:"id"`
	Code            string     `json:"code"`
	DestinationURL  string     `json:"destinationUrl"`
	DraftID         *string    `json:"draftId,omitempty"`
	ScheduledPostID *string    `json:"scheduledPostId,omitempty"`
	Platform        *string    `json:"platform,omitempty"`
	UTMSource       *string    `json:"utmSource,omitempty"`
	UTMMedium       *string    `json:"utmMedium,omitempty"`
	UTMCampaign     *string    `json:"utmCampaign,omitempty"`
	ClickCount      int        `json:"clickCount"`
	LastClickedAt   *time.Time `json:"lastClickedAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
}

// CreateShortLinkInput creates one tracked short link with optional UTM tagging.
type CreateShortLinkInput struct {
	DestinationURL  string  `json:"destinationUrl"`
	DraftID         *string `json:"draftId"`
	ScheduledPostID *string `json:"scheduledPostId"`
	Platform        *string `json:"platform"`
	UTMSource       *string `json:"utmSource"`
	UTMMedium       *string `json:"utmMedium"`
	UTMCampaign     *string `json:"utmCampaign"`
}

// AttributionEventInput records a signup/conversion event from the embeddable widget or webhook.
type AttributionEventInput struct {
	Source          string  `json:"source"`
	UTMSource       *string `json:"utmSource"`
	UTMMedium       *string `json:"utmMedium"`
	UTMCampaign     *string `json:"utmCampaign"`
	ShortLinkCode   *string `json:"shortLinkCode"`
	Detail          *string `json:"detail"`
	ExternalUserRef *string `json:"externalUserRef"`
}

// AttributionSummary aggregates short-link clicks and attributed signups for a workspace.
type AttributionSummary struct {
	OrganizationID    string            `json:"organizationId"`
	TotalShortLinks   int               `json:"totalShortLinks"`
	TotalClicks       int               `json:"totalClicks"`
	AttributedSignups int               `json:"attributedSignups"`
	ClicksByPlatform  map[string]int    `json:"clicksByPlatform"`
	SignupsBySource   map[string]int    `json:"signupsBySource"`
	TopLinks          []ShortLinkRecord `json:"topLinks"`
}

// GrowthBriefRecord is an inspectable weekly performance synthesis (RFC 040).
type GrowthBriefRecord struct {
	ID                string                 `json:"id"`
	SocialSetID       string                 `json:"socialSetId"`
	PeriodStart       time.Time              `json:"periodStart"`
	PeriodEnd         time.Time              `json:"periodEnd"`
	PostsAnalyzed     int                    `json:"postsAnalyzed"`
	TotalEngagements  float64                `json:"totalEngagements"`
	TotalClicks       int                    `json:"totalClicks"`
	AttributedSignups int                    `json:"attributedSignups"`
	TopFormat         string                 `json:"topFormat"`
	TopPillar         string                 `json:"topPillar"`
	Insights          []schema.GrowthInsight `json:"insights"`
	CreatedAt         time.Time              `json:"createdAt"`
}

type connSubject struct {
	connectionID string
	subjectID    string
}

func cleanOptionalText(v *string, max int) *string {
	if v == nil {
		return nil
	}
	t := strings.TrimSpace(*v)
	if t == "" {
		return nil
	}
	t = truncateRunes(t, max)
	return &t
}

// latestPostSnapshotCounters fetches the single newest post analytics snapshot
// per (connectionId, subjectId) pair using an index-backed LATERAL join,
// avoiding full-history table scans and cross-connection subjectId collisions.
func (c *Configuration) latestPostSnapshotCounters(ctx context.Context, orgID string, pairs []connSubject) (map[string]map[string]float64, error) {
	result := map[string]map[string]float64{}
	if len(pairs) == 0 {
		return result, nil
	}
	seen := make(map[string]bool, len(pairs))
	connIDs := make([]string, 0, len(pairs))
	subjectIDs := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		if pair.connectionID == "" || pair.subjectID == "" {
			continue
		}
		key := pair.connectionID + ":" + pair.subjectID
		if seen[key] {
			continue
		}
		seen[key] = true
		connIDs = append(connIDs, pair.connectionID)
		subjectIDs = append(subjectIDs, pair.subjectID)
	}
	if len(connIDs) == 0 {
		return result, nil
	}
	err := c.client.PlatformQuery(ctx, `SELECT pair.conn_id, pair.subject_id, latest.counters
		FROM unnest($2::text[], $3::text[]) AS pair(conn_id, subject_id)
		CROSS JOIN LATERAL (
			SELECT s.counters
			FROM analytics_snapshot s
			WHERE s."organizationId" = $1
			  AND s."connectionId" = pair.conn_id
			  AND s.kind = 'post'
			  AND s."subjectId" = pair.subject_id
			ORDER BY s."observedAt" DESC, s."collectedAt" DESC, s.id DESC
			LIMIT 1
		) latest`,
		[]any{orgID, connIDs, subjectIDs},
		func(row sql.ColumnScanner) error {
			var connID, subjectID string
			var raw []byte
			if err := row.Scan(&connID, &subjectID, &raw); err != nil {
				return err
			}
			counters := map[string]float64{}
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &counters); err != nil {
					return err
				}
			}
			result[connID+":"+subjectID] = counters
			return nil
		})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func randomShortCode() string {
	buf := make([]byte, 6)
	_, _ = rand.Read(buf)
	return strings.NewReplacer("-", "a", "_", "b").Replace(base64.RawURLEncoding.EncodeToString(buf))
}

func shortLinkRecord(row *ent.ShortLink) ShortLinkRecord {
	return ShortLinkRecord{
		ID:              row.ID,
		Code:            row.Code,
		DestinationURL:  row.DestinationURL,
		DraftID:         row.DraftID,
		ScheduledPostID: row.ScheduledPostID,
		Platform:        row.Platform,
		UTMSource:       row.UtmSource,
		UTMMedium:       row.UtmMedium,
		UTMCampaign:     row.UtmCampaign,
		ClickCount:      row.ClickCount,
		LastClickedAt:   row.LastClickedAt,
		CreatedAt:       row.CreatedAt,
	}
}

func validateHTTPURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 2000 {
		return nil, invalid("Destination URL must be an http(s) URL under 2000 characters.")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return nil, invalid("Destination URL must be a valid http(s) URL.")
	}
	return parsed, nil
}

// ListShortLinks lists tracked short links for the workspace.
func (c *Configuration) ListShortLinks(ctx context.Context, actor Actor, limit int) ([]ShortLinkRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := c.client.ShortLink.Query().Where(
		shortlink.OrganizationID(actor.OrganizationID),
	).Order(ent.Desc(shortlink.FieldCreatedAt)).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ShortLinkRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, shortLinkRecord(r))
	}
	return out, nil
}

// CreateShortLink creates a workspace-scoped tracked redirect link, automatically
// appending any provided UTM query parameters onto the validated destination URL.
func (c *Configuration) CreateShortLink(ctx context.Context, actor Actor, input CreateShortLinkInput) (*ShortLinkRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	parsed, err := validateHTTPURL(input.DestinationURL)
	if err != nil {
		return nil, err
	}
	draftID := cleanOptionalText(input.DraftID, 64)
	if draftID != nil {
		if _, err := visibleContentDraft(ctx, c.client, actor, *draftID); err != nil {
			return nil, notFound("Content draft not found.")
		}
	}
	scheduledPostID := cleanOptionalText(input.ScheduledPostID, 64)
	if scheduledPostID != nil {
		postRow, err := c.client.ScheduledPost.Query().Where(
			scheduledpost.ID(*scheduledPostID),
			scheduledpost.OrganizationID(actor.OrganizationID),
		).Select(scheduledpost.FieldID, scheduledpost.FieldSocialSetID).Only(ctx)
		if ent.IsNotFound(err) {
			return nil, notFound("Scheduled post not found.")
		}
		if err != nil {
			return nil, err
		}
		if postRow.SocialSetID != nil {
			if _, err := visibleSocialSet(ctx, c.client, actor, *postRow.SocialSetID); err != nil {
				return nil, notFound("Scheduled post not found.")
			}
		}
	}

	q := parsed.Query()
	utmSource := cleanOptionalText(input.UTMSource, 80)
	utmMedium := cleanOptionalText(input.UTMMedium, 80)
	utmCampaign := cleanOptionalText(input.UTMCampaign, 120)
	platform := cleanOptionalText(input.Platform, 40)
	if utmSource == nil && platform != nil {
		utmSource = platform
	}
	if utmMedium == nil && utmSource != nil {
		m := "social"
		utmMedium = &m
	}
	if utmSource != nil && q.Get("utm_source") == "" {
		q.Set("utm_source", *utmSource)
	}
	if utmMedium != nil && q.Get("utm_medium") == "" {
		q.Set("utm_medium", *utmMedium)
	}
	if utmCampaign != nil && q.Get("utm_campaign") == "" {
		q.Set("utm_campaign", *utmCampaign)
	}
	parsed.RawQuery = q.Encode()
	finalURL := parsed.String()
	if _, err := validateHTTPURL(finalURL); err != nil {
		return nil, invalid("Destination URL with UTM parameters must stay under 2000 characters.")
	}

	for attempt := 0; attempt < 3; attempt++ {
		code := randomShortCode()
		row, err := c.client.ShortLink.Create().
			SetID(cuid.New()).
			SetOrganizationID(actor.OrganizationID).
			SetCode(code).
			SetDestinationURL(finalURL).
			SetNillableDraftID(draftID).
			SetNillableScheduledPostID(scheduledPostID).
			SetNillablePlatform(platform).
			SetNillableUtmSource(utmSource).
			SetNillableUtmMedium(utmMedium).
			SetNillableUtmCampaign(utmCampaign).
			Save(ctx)
		if ent.IsConstraintError(err) && strings.Contains(strings.ToLower(err.Error()), "code") {
			continue
		}
		if err != nil {
			return nil, err
		}
		rec := shortLinkRecord(row)
		return &rec, nil
	}
	return nil, conflict("Could not allocate a unique short link code. Try again.")
}

// ResolveShortLinkClick looks up a public short link code, increments its click count
// atomically, and returns the validated destination URL.
func (c *Configuration) ResolveShortLinkClick(ctx context.Context, code string) (string, error) {
	ctx = withSystemViewer(ctx, "product:short-link-click")
	code = strings.TrimSpace(code)
	if len(code) < 4 || len(code) > 32 {
		return "", notFound("Short link not found.")
	}
	row, err := c.client.ShortLink.Query().Where(shortlink.Code(code)).Only(ctx)
	if ent.IsNotFound(err) {
		return "", notFound("Short link not found.")
	}
	if err != nil {
		return "", err
	}
	if _, err := validateHTTPURL(row.DestinationURL); err != nil {
		return "", notFound("Short link destination is invalid.")
	}
	_, _ = c.client.ShortLink.UpdateOneID(row.ID).
		AddClickCount(1).
		SetLastClickedAt(time.Now().UTC()).
		Save(ctx)
	return row.DestinationURL, nil
}

// RecordAttributionEvent stores a public signup/conversion attribution signal
// (from the embeddable "Where did you hear about us?" widget or signup webhook).
func (c *Configuration) RecordAttributionEvent(ctx context.Context, orgID string, input AttributionEventInput) error {
	ctx = ensureOrgViewer(ctx, orgID)
	orgID = strings.TrimSpace(orgID)
	if orgID == "" || len(orgID) > 64 {
		return notFound("Workspace not found.")
	}
	exists, err := c.client.Organization.Query().Where(organization.ID(orgID)).Exist(ctx)
	if err != nil || !exists {
		return notFound("Workspace not found.")
	}
	deleting, err := c.client.WorkspaceDeletion.Query().Where(
		workspacedeletion.OrganizationID(orgID),
		workspacedeletion.StatusNEQ(workspacedeletion.StatusCANCELLED),
	).Exist(ctx)
	if err != nil {
		return err
	}
	if deleting {
		return notFound("Workspace not found.")
	}
	source, err := trimText(input.Source, 80, "attribution source")
	if err != nil || source == "" {
		return invalid("Provide an attribution source (e.g. x, linkedin, hn, bluesky, newsletter).")
	}
	_, err = c.client.AttributionEvent.Create().
		SetID(cuid.New()).
		SetOrganizationID(orgID).
		SetSource(strings.ToLower(source)).
		SetNillableUtmSource(cleanOptionalText(input.UTMSource, 80)).
		SetNillableUtmMedium(cleanOptionalText(input.UTMMedium, 80)).
		SetNillableUtmCampaign(cleanOptionalText(input.UTMCampaign, 120)).
		SetNillableShortLinkCode(cleanOptionalText(input.ShortLinkCode, 32)).
		SetNillableDetail(cleanOptionalText(input.Detail, 300)).
		SetNillableExternalUserRef(cleanOptionalText(input.ExternalUserRef, 120)).
		Save(ctx)
	return err
}

// GetAttributionSummary returns SQL-aggregated clicks by platform, attributed signups by source,
// and the top 10 tracked links for the workspace.
func (c *Configuration) GetAttributionSummary(ctx context.Context, actor Actor, days int) (*AttributionSummary, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	if days <= 0 || days > 366 {
		days = 30
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	summary := &AttributionSummary{
		OrganizationID:   actor.OrganizationID,
		ClicksByPlatform: map[string]int{},
		SignupsBySource:  map[string]int{},
		TopLinks:         []ShortLinkRecord{},
	}
	if err := c.client.PlatformQuery(ctx, `SELECT COALESCE(NULLIF(platform, ''), NULLIF("utmSource", ''), 'direct') AS plat,
			COUNT(*)::int,
			COALESCE(SUM("clickCount"), 0)::int
		FROM short_link
		WHERE "organizationId" = $1
		GROUP BY 1`,
		[]any{actor.OrganizationID},
		func(row sql.ColumnScanner) error {
			var plat string
			var linkCount, clicks int
			if err := row.Scan(&plat, &linkCount, &clicks); err != nil {
				return err
			}
			summary.TotalShortLinks += linkCount
			summary.TotalClicks += clicks
			summary.ClicksByPlatform[plat] += clicks
			return nil
		}); err != nil {
		return nil, err
	}
	var signupRows []struct {
		Source string `sql:"source"`
		Count  int    `sql:"count"`
	}
	if err := c.client.AttributionEvent.Query().
		Where(
			attributionevent.OrganizationID(actor.OrganizationID),
			attributionevent.CreatedAtGTE(since),
		).
		GroupBy(attributionevent.FieldSource).
		Aggregate(ent.Count()).
		Scan(ctx, &signupRows); err != nil {
		return nil, err
	}
	for _, row := range signupRows {
		summary.AttributedSignups += row.Count
		summary.SignupsBySource[row.Source] = row.Count
	}
	topRows, err := c.client.ShortLink.Query().Where(
		shortlink.OrganizationID(actor.OrganizationID),
	).Order(ent.Desc(shortlink.FieldClickCount), ent.Desc(shortlink.FieldCreatedAt)).Limit(10).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, link := range topRows {
		summary.TopLinks = append(summary.TopLinks, shortLinkRecord(link))
	}
	return summary, nil
}

func growthBriefRecord(row *ent.GrowthBrief) GrowthBriefRecord {
	insights := row.Insights
	if insights == nil {
		insights = []schema.GrowthInsight{}
	}
	return GrowthBriefRecord{
		ID:                row.ID,
		SocialSetID:       row.SocialSetID,
		PeriodStart:       row.PeriodStart,
		PeriodEnd:         row.PeriodEnd,
		PostsAnalyzed:     row.PostsAnalyzed,
		TotalEngagements:  row.TotalEngagements,
		TotalClicks:       row.TotalClicks,
		AttributedSignups: row.AttributedSignups,
		TopFormat:         row.TopFormat,
		TopPillar:         row.TopPillar,
		Insights:          insights,
		CreatedAt:         row.CreatedAt,
	}
}

// ListGrowthBriefs lists recent inspectable weekly growth briefs for a social set.
func (c *Configuration) ListGrowthBriefs(ctx context.Context, actor Actor, setID string, limit int) ([]GrowthBriefRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 20 {
		limit = 6
	}
	rows, err := c.client.GrowthBrief.Query().Where(
		growthbrief.OrganizationID(actor.OrganizationID),
		growthbrief.SocialSetID(set.ID),
	).Order(ent.Desc(growthbrief.FieldCreatedAt)).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]GrowthBriefRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, growthBriefRecord(r))
	}
	return out, nil
}

// GenerateGrowthBrief synthesizes an inspectable, evidence-backed weekly growth brief
// from published ScheduledPosts, imported AnalyticsPosts, and tracked attribution data.
func (c *Configuration) GenerateGrowthBrief(ctx context.Context, actor Actor, setID string, days int) (*GrowthBriefRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	if days < 7 || days > 90 {
		days = 30
	}
	now := time.Now().UTC()
	periodStart := now.AddDate(0, 0, -days)

	type analyzedPost struct {
		format      string
		platform    string
		hasLink     bool
		wordCount   int
		score       float64
		engagements float64
		caption     string
	}
	analyzed := []analyzedPost{}
	seenRemote := map[string]bool{}

	sposts, err := c.client.ScheduledPost.Query().Where(
		scheduledpost.OrganizationID(actor.OrganizationID),
		scheduledpost.SocialSetID(set.ID),
		scheduledpost.StatusEQ(scheduledpost.StatusPUBLISHED),
		scheduledpost.ScheduledForGTE(periodStart),
	).WithChannelConnection().Limit(200).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, sp := range sposts {
		platform := ""
		if sp.Edges.ChannelConnection != nil {
			platform = sp.Edges.ChannelConnection.Platform
		}
		if sp.RemotePostID != nil && platform != "" {
			seenRemote[platform+":"+*sp.RemotePostID] = true
		}
		format := "text"
		if len(sp.AssetIds) > 0 || sp.AssetID != nil {
			format = "media"
		}
		if len(sp.Replies) > 0 {
			format = "thread"
		}
		eng := sp.Metrics["likes"] + sp.Metrics["replies"] + sp.Metrics["comments"] + sp.Metrics["reposts"] + sp.Metrics["shares"] + sp.Metrics["bookmarks"]
		analyzed = append(analyzed, analyzedPost{
			format:      format,
			platform:    platform,
			hasLink:     strings.Contains(sp.Caption, "http://") || strings.Contains(sp.Caption, "https://"),
			wordCount:   len(strings.Fields(sp.Caption)),
			score:       postScore(sp.Metrics),
			engagements: eng,
			caption:     sp.Caption,
		})
	}

	conns, err := c.client.ChannelConnection.Query().Where(
		channelconnection.OrganizationID(actor.OrganizationID),
		channelconnection.SocialSetID(set.ID),
	).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(conns) > 0 {
		connPlatform := map[string]string{}
		connIDs := make([]string, 0, len(conns))
		for _, conn := range conns {
			connIDs = append(connIDs, conn.ID)
			connPlatform[conn.ID] = conn.Platform
		}
		aposts, err := c.client.AnalyticsPost.Query().Where(
			analyticspost.OrganizationID(actor.OrganizationID),
			analyticspost.ConnectionIDIn(connIDs...),
			analyticspost.IsReply(false),
			analyticspost.PublishedAtGTE(periodStart),
		).Limit(200).All(ctx)
		if err != nil {
			return nil, err
		}
		if len(aposts) > 0 {
			pairs := make([]connSubject, 0, len(aposts))
			for _, ap := range aposts {
				pairs = append(pairs, connSubject{connectionID: ap.ConnectionID, subjectID: ap.RemoteID})
			}
			latest, err := c.latestPostSnapshotCounters(ctx, actor.OrganizationID, pairs)
			if err != nil {
				return nil, err
			}
			for _, ap := range aposts {
				plat := connPlatform[ap.ConnectionID]
				if seenRemote[plat+":"+ap.RemoteID] {
					continue
				}
				m := latest[ap.ConnectionID+":"+ap.RemoteID]
				format := "text"
				if ap.ThreadRootID != nil && *ap.ThreadRootID != "" {
					format = "thread"
				}
				eng := m["likes"] + m["replies"] + m["comments"] + m["reposts"] + m["shares"] + m["bookmarks"]
				analyzed = append(analyzed, analyzedPost{
					format:      format,
					platform:    plat,
					hasLink:     strings.Contains(ap.Excerpt, "http://") || strings.Contains(ap.Excerpt, "https://"),
					wordCount:   len(strings.Fields(ap.Excerpt)),
					score:       postScore(m),
					engagements: eng,
					caption:     ap.Excerpt,
				})
			}
		}
	}

	attr, err := c.GetAttributionSummary(ctx, actor, days)
	if err != nil {
		return nil, err
	}
	totalClicks, attrSignups := attr.TotalClicks, attr.AttributedSignups

	totalEng := 0.0
	formatTotals := map[string]float64{}
	formatCounts := map[string]int{}
	linkTotal, linkCount, noLinkTotal, noLinkCount := 0.0, 0, 0.0, 0
	shortTotal, shortCount, longTotal, longCount := 0.0, 0, 0.0, 0

	for _, p := range analyzed {
		totalEng += p.engagements
		formatTotals[p.format] += p.score
		formatCounts[p.format]++
		if p.hasLink {
			linkTotal += p.score
			linkCount++
		} else {
			noLinkTotal += p.score
			noLinkCount++
		}
		if p.wordCount <= 55 {
			shortTotal += p.score
			shortCount++
		} else {
			longTotal += p.score
			longCount++
		}
	}

	topFormat := "media"
	bestFormatAvg := -1.0
	for fmtName, cnt := range formatCounts {
		if cnt == 0 {
			continue
		}
		avg := formatTotals[fmtName] / float64(cnt)
		if avg > bestFormatAvg {
			bestFormatAvg = avg
			topFormat = fmtName
		}
	}

	insights := []schema.GrowthInsight{}
	if len(analyzed) == 0 {
		insights = append(insights, schema.GrowthInsight{
			ID:            cuid.New(),
			Title:         "Publish your first 3 proof-backed posts to unlock comparative insights",
			Evidence:      fmt.Sprintf("No measured posts found in the last %d days for %s.", days, set.Name),
			SuggestedRule: "Pair every product update with a crisp screenshot or short clip instead of text-only announcements.",
		})
	} else {
		if len(formatCounts) > 1 && bestFormatAvg > 0 {
			insights = append(insights, schema.GrowthInsight{
				ID:            cuid.New(),
				Title:         fmt.Sprintf("%s posts led engagement this period", strings.ToUpper(topFormat[:1])+topFormat[1:]),
				Evidence:      fmt.Sprintf("%s posts averaged %.1f weighted score across %d posts.", topFormat, bestFormatAvg, formatCounts[topFormat]),
				SuggestedRule: fmt.Sprintf("Prioritize %s posts with concrete product proof on %s.", topFormat, set.Name),
			})
		}
		if linkCount > 0 && noLinkCount > 0 {
			linkAvg := linkTotal / float64(linkCount)
			noLinkAvg := noLinkTotal / float64(noLinkCount)
			if noLinkAvg > linkAvg*1.2 {
				insights = append(insights, schema.GrowthInsight{
					ID:            cuid.New(),
					Title:         "Link-free first posts outperformed inline-link posts",
					Evidence:      fmt.Sprintf("Posts without links in the first post averaged %.1f vs %.1f with inline links.", noLinkAvg, linkAvg),
					SuggestedRule: "Keep external URLs out of post #1 and place them in the Auto-Plug reply instead.",
				})
			}
		}
		if shortCount > 0 && longCount > 0 {
			shortAvg := shortTotal / float64(shortCount)
			longAvg := longTotal / float64(longCount)
			if shortAvg > longAvg*1.15 {
				insights = append(insights, schema.GrowthInsight{
					ID:            cuid.New(),
					Title:         "Concise posts (≤55 words) beat longer posts",
					Evidence:      fmt.Sprintf("Short posts averaged %.1f weighted score across %d posts vs %.1f for longer posts.", shortAvg, shortCount, longAvg),
					SuggestedRule: "Keep standalone posts tight (~45-55 words) and move deep technical context into a thread reply.",
				})
			} else if longAvg > shortAvg*1.15 {
				insights = append(insights, schema.GrowthInsight{
					ID:            cuid.New(),
					Title:         "Detailed narrative posts (>55 words) beat short takes",
					Evidence:      fmt.Sprintf("Longer posts averaged %.1f weighted score across %d posts vs %.1f for shorter takes.", longAvg, longCount, shortAvg),
					SuggestedRule: "Include concrete before/after details and technical context rather than one-liner summaries.",
				})
			}
		}
		if totalClicks > 0 || attrSignups > 0 {
			insights = append(insights, schema.GrowthInsight{
				ID:       cuid.New(),
				Title:    fmt.Sprintf("Attribution tracked %d lifetime link clicks and %d signups (%dd)", totalClicks, attrSignups, days),
				Evidence: fmt.Sprintf("Workspace short links have recorded %d total clicks, with %d attributed signups over the past %d days.", totalClicks, attrSignups, days),
			})
		}
	}

	if len(insights) == 0 {
		insights = append(insights, schema.GrowthInsight{
			ID:            cuid.New(),
			Title:         fmt.Sprintf("Analyzed %d published posts across %d days", len(analyzed), days),
			Evidence:      fmt.Sprintf("Total engagement: %.0f interactions (top format: %s).", totalEng, topFormat),
			SuggestedRule: "Lead with a concrete metric or engineering lesson in the first line.",
		})
	}

	pillars, err := c.ListContentPillars(ctx, actor, set.ID)
	if err != nil {
		return nil, err
	}
	topPillar := ""
	if len(pillars) > 0 {
		topPillar = pillars[0].Name
	}

	row, err := c.client.GrowthBrief.Create().
		SetID(cuid.New()).
		SetOrganizationID(actor.OrganizationID).
		SetSocialSetID(set.ID).
		SetPeriodStart(periodStart).
		SetPeriodEnd(now).
		SetPostsAnalyzed(len(analyzed)).
		SetTotalEngagements(totalEng).
		SetTotalClicks(totalClicks).
		SetAttributedSignups(attrSignups).
		SetTopFormat(topFormat).
		SetTopPillar(topPillar).
		SetInsights(insights).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	rec := growthBriefRecord(row)
	return &rec, nil
}

// ApplyGrowthInsight appends an insight's suggested rule directly to the social set's
// Writing Assistant MemoryRules and marks the insight as applied inside a locked transaction.
func (c *Configuration) ApplyGrowthInsight(ctx context.Context, actor Actor, setID, briefID, insightID string) (*GrowthBriefRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeWriting(ctx, actor); err != nil {
		return nil, err
	}
	if _, err := visibleSocialSet(ctx, c.client, actor, setID); err != nil {
		return nil, err
	}
	var result *GrowthBriefRecord
	err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		if err := lockSocialSet(ctx, tx, actor.OrganizationID, setID); err != nil {
			return err
		}
		set, err := visibleSocialSet(ctx, tx.Client(), actor, setID)
		if err != nil {
			return err
		}
		brief, err := tx.GrowthBrief.Query().Where(
			growthbrief.ID(briefID),
			growthbrief.OrganizationID(actor.OrganizationID),
			growthbrief.SocialSetID(set.ID),
		).Only(ctx)
		if ent.IsNotFound(err) {
			return notFound("Growth brief not found.")
		}
		if err != nil {
			return err
		}
		insights := slices.Clone(brief.Insights)
		var ruleToApply string
		found := false
		for i := range insights {
			if insights[i].ID == insightID {
				found = true
				ruleToApply = strings.TrimSpace(insights[i].SuggestedRule)
				insights[i].Applied = true
				break
			}
		}
		if !found {
			return notFound("Growth insight not found.")
		}
		if ruleToApply == "" {
			return invalid("This insight has no style rule to apply.")
		}
		assistant := set.WritingAssistant
		if !slices.Contains(assistant.StyleGuide.MemoryRules, ruleToApply) {
			if len(assistant.StyleGuide.MemoryRules) >= 30 {
				return conflict("This social set already has 30 memory rules. Remove one before applying another.")
			}
			assistant.StyleGuide.MemoryRules = append(assistant.StyleGuide.MemoryRules, truncateRunes(ruleToApply, 240))
			if _, err := tx.SocialSet.UpdateOneID(set.ID).SetWritingAssistant(assistant).AddVersion(1).Save(ctx); err != nil {
				return err
			}
		}
		savedBrief, err := tx.GrowthBrief.UpdateOneID(brief.ID).SetInsights(insights).Save(ctx)
		if err != nil {
			return err
		}
		if err := appendConfigurationAudit(ctx, tx, actor, "product.growth_insight_applied", "growth_brief", brief.ID, map[string]any{"insightId": insightID, "socialSetId": set.ID}); err != nil {
			return err
		}
		rec := growthBriefRecord(savedBrief.Unwrap())
		result = &rec
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// mergeImportedBestTimeBuckets merges AnalyticsPost snapshot scores into BestPostingTimes
// so imported posts and Shots-scheduled posts both inform best posting times (deduplicated by remotePostId).
func (c *Configuration) mergeImportedBestTimeBuckets(ctx context.Context, orgID, setID string, zone *time.Location, seenRemote map[string]bool, add func(at time.Time, score float64)) {
	conns, err := c.client.ChannelConnection.Query().Where(
		channelconnection.OrganizationID(orgID),
		channelconnection.SocialSetID(setID),
	).All(ctx)
	if err != nil || len(conns) == 0 {
		return
	}
	connIDs := make([]string, 0, len(conns))
	connPlat := map[string]string{}
	for _, conn := range conns {
		connIDs = append(connIDs, conn.ID)
		connPlat[conn.ID] = conn.Platform
	}
	since := time.Now().UTC().AddDate(0, 0, -120)
	aposts, err := c.client.AnalyticsPost.Query().Where(
		analyticspost.OrganizationID(orgID),
		analyticspost.ConnectionIDIn(connIDs...),
		analyticspost.IsReply(false),
		analyticspost.PublishedAtGTE(since),
	).Limit(300).All(ctx)
	if err != nil || len(aposts) == 0 {
		return
	}
	pairs := make([]connSubject, 0, len(aposts))
	for _, ap := range aposts {
		pairs = append(pairs, connSubject{connectionID: ap.ConnectionID, subjectID: ap.RemoteID})
	}
	latest, err := c.latestPostSnapshotCounters(ctx, orgID, pairs)
	if err != nil {
		return
	}
	for _, ap := range aposts {
		key := connPlat[ap.ConnectionID] + ":" + ap.RemoteID
		if seenRemote[key] {
			continue
		}
		counters := latest[ap.ConnectionID+":"+ap.RemoteID]
		if len(counters) == 0 || !validMetrics(counters) {
			continue
		}
		seenRemote[key] = true
		add(ap.PublishedAt.In(zone), postScore(counters))
	}
}
