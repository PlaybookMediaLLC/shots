package product

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/analyticspost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/crossaccountquote"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/engagementopportunity"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/engagementtopic"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialinboxreply"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"github.com/lucsky/cuid"
)

// engagementHTTPClient performs read-only public searches over publicnet (SSRF-safe).
var engagementHTTPClient = &http.Client{
	Timeout:   4 * time.Second,
	Transport: publicnet.Transport(),
}

// EngagementTopicRecord is one ICP keyword watch for the compliant Engagement Radar.
type EngagementTopicRecord struct {
	ID           string     `json:"id"`
	SocialSetID  *string    `json:"socialSetId,omitempty"`
	Query        string     `json:"query"`
	Sources      []string   `json:"sources"`
	Active       bool       `json:"active"`
	LastPolledAt *time.Time `json:"lastPolledAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
}

// EngagementTopicInput creates an engagement topic watch.
type EngagementTopicInput struct {
	SocialSetID *string  `json:"socialSetId"`
	Query       string   `json:"query"`
	Sources     []string `json:"sources"`
}

// EngagementOpportunityRecord is a public conversation surfaced for human-only helpful replies.
type EngagementOpportunityRecord struct {
	ID             string    `json:"id"`
	SocialSetID    *string   `json:"socialSetId,omitempty"`
	TopicID        *string   `json:"topicId,omitempty"`
	Source         string    `json:"source"`
	ExternalID     string    `json:"externalId"`
	URL            string    `json:"url"`
	AuthorHandle   string    `json:"authorHandle"`
	Title          string    `json:"title"`
	Excerpt        string    `json:"excerpt"`
	RelevanceScore int       `json:"relevanceScore"`
	Status         string    `json:"status"`
	DraftedReply   *string   `json:"draftedReply,omitempty"`
	DiscoveredAt   time.Time `json:"discoveredAt"`
}

// SocialInboxReplyRecord tracks an incoming comment/reply on a workspace's own published post.
type SocialInboxReplyRecord struct {
	ID                  string     `json:"id"`
	SocialSetID         *string    `json:"socialSetId,omitempty"`
	ScheduledPostID     *string    `json:"scheduledPostId,omitempty"`
	ChannelConnectionID string     `json:"channelConnectionId"`
	Platform            string     `json:"platform"`
	RemoteCommentID     string     `json:"remoteCommentId"`
	ParentRemotePostID  string     `json:"parentRemotePostId"`
	AuthorHandle        string     `json:"authorHandle"`
	AuthorName          string     `json:"authorName"`
	Body                string     `json:"body"`
	RemoteURL           *string    `json:"remoteUrl,omitempty"`
	Status              string     `json:"status"`
	RepliedAt           *time.Time `json:"repliedAt,omitempty"`
	CreatedAt           time.Time  `json:"createdAt"`
}

// CrossAccountQuoteRecord links a scheduled root post to a delayed quote post from
// another account/SocialSet in the same workspace.
type CrossAccountQuoteRecord struct {
	ID                       string    `json:"id"`
	RootScheduledPostID      string    `json:"rootScheduledPostId"`
	QuoteSocialSetID         string    `json:"quoteSocialSetId"`
	QuoteChannelConnectionID string    `json:"quoteChannelConnectionId"`
	Platform                 string    `json:"platform"`
	Caption                  string    `json:"caption"`
	DelayMinutes             int       `json:"delayMinutes"`
	Status                   string    `json:"status"`
	ChildScheduledPostID     *string   `json:"childScheduledPostId,omitempty"`
	FailureMessage           *string   `json:"failureMessage,omitempty"`
	CreatedAt                time.Time `json:"createdAt"`
}

// CrossAccountQuoteInput creates a linked pre-launch quote chain item.
type CrossAccountQuoteInput struct {
	QuoteSocialSetID         string `json:"quoteSocialSetId"`
	QuoteChannelConnectionID string `json:"quoteChannelConnectionId"`
	Caption                  string `json:"caption"`
	DelayMinutes             int    `json:"delayMinutes"`
}

// EvergreenWinnerRecord is a high-performing past post eligible for 1-click remixing.
type EvergreenWinnerRecord struct {
	ID          string             `json:"id"`
	Source      string             `json:"source"` // "scheduled_post" or "analytics_post"
	Platform    string             `json:"platform"`
	Caption     string             `json:"caption"`
	URL         *string            `json:"url,omitempty"`
	PublishedAt time.Time          `json:"publishedAt"`
	Score       float64            `json:"score"`
	Metrics     map[string]float64 `json:"metrics"`
}

var allowedEngagementSources = map[string]bool{
	"hn":      true,
	"bluesky": true,
	"reddit":  true,
}

func engagementTopicRecord(row *ent.EngagementTopic) EngagementTopicRecord {
	sources := row.Sources
	if sources == nil {
		sources = []string{}
	}
	return EngagementTopicRecord{
		ID:           row.ID,
		SocialSetID:  row.SocialSetID,
		Query:        row.Query,
		Sources:      sources,
		Active:       row.Active,
		LastPolledAt: row.LastPolledAt,
		CreatedAt:    row.CreatedAt,
	}
}

func engagementOpportunityRecord(row *ent.EngagementOpportunity) EngagementOpportunityRecord {
	return EngagementOpportunityRecord{
		ID:             row.ID,
		SocialSetID:    row.SocialSetID,
		TopicID:        row.TopicID,
		Source:         row.Source,
		ExternalID:     row.ExternalID,
		URL:            row.URL,
		AuthorHandle:   row.AuthorHandle,
		Title:          row.Title,
		Excerpt:        row.Excerpt,
		RelevanceScore: row.RelevanceScore,
		Status:         string(row.Status),
		DraftedReply:   row.DraftedReply,
		DiscoveredAt:   row.DiscoveredAt,
	}
}

// ListEngagementTopics lists the workspace's active ICP Engagement Radar watches,
// respecting RFC 024 private social-set visibility.
func (c *Configuration) ListEngagementTopics(ctx context.Context, actor Actor) ([]EngagementTopicRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return nil, err
	}
	q := c.client.EngagementTopic.Query().Where(
		engagementtopic.OrganizationID(actor.OrganizationID),
	)
	if len(hidden) > 0 {
		q = q.Where(engagementtopic.Or(engagementtopic.SocialSetIDIsNil(), engagementtopic.SocialSetIDNotIn(hidden...)))
	}
	rows, err := q.Order(ent.Desc(engagementtopic.FieldCreatedAt)).Limit(30).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]EngagementTopicRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, engagementTopicRecord(r))
	}
	return out, nil
}

// CreateEngagementTopic adds one compliant public search watch (max 15 per workspace).
func (c *Configuration) CreateEngagementTopic(ctx context.Context, actor Actor, input EngagementTopicInput) (*EngagementTopicRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	query, err := trimText(input.Query, 120, "search topic")
	if err != nil || utf8.RuneCountInString(query) < 2 {
		return nil, invalid("Enter a topic query of 2 to 120 characters.")
	}
	count, err := c.client.EngagementTopic.Query().Where(
		engagementtopic.OrganizationID(actor.OrganizationID),
	).Count(ctx)
	if err != nil {
		return nil, err
	}
	if count >= 15 {
		return nil, conflict("Keep at most 15 engagement topics per workspace.")
	}
	sources := []string{}
	for _, s := range input.Sources {
		s = strings.ToLower(strings.TrimSpace(s))
		if allowedEngagementSources[s] && !slices.Contains(sources, s) {
			sources = append(sources, s)
		}
	}
	if len(sources) == 0 {
		sources = []string{"hn", "bluesky", "reddit"}
	}
	var setID *string
	if input.SocialSetID != nil && strings.TrimSpace(*input.SocialSetID) != "" {
		set, err := visibleSocialSet(ctx, c.client, actor, strings.TrimSpace(*input.SocialSetID))
		if err != nil {
			return nil, err
		}
		setID = &set.ID
	}
	row, err := c.client.EngagementTopic.Create().
		SetID(cuid.New()).
		SetOrganizationID(actor.OrganizationID).
		SetNillableSocialSetID(setID).
		SetQuery(query).
		SetSources(sources).
		SetActive(true).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	rec := engagementTopicRecord(row)
	return &rec, nil
}

// DeleteEngagementTopic removes a visible watched topic.
func (c *Configuration) DeleteEngagementTopic(ctx context.Context, actor Actor, topicID string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return err
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return err
	}
	del := c.client.EngagementTopic.Delete().Where(
		engagementtopic.ID(topicID),
		engagementtopic.OrganizationID(actor.OrganizationID),
	)
	if len(hidden) > 0 {
		del = del.Where(engagementtopic.Or(engagementtopic.SocialSetIDIsNil(), engagementtopic.SocialSetIDNotIn(hidden...)))
	}
	n, err := del.Exec(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("Engagement topic not found.")
	}
	return nil
}

// ListEngagementOpportunities lists surfaced public conversations for human engagement,
// respecting RFC 024 private social-set visibility.
func (c *Configuration) ListEngagementOpportunities(ctx context.Context, actor Actor, status string, limit int) ([]EngagementOpportunityRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return nil, err
	}
	q := c.client.EngagementOpportunity.Query().Where(
		engagementopportunity.OrganizationID(actor.OrganizationID),
	)
	if len(hidden) > 0 {
		q = q.Where(engagementopportunity.Or(engagementopportunity.SocialSetIDIsNil(), engagementopportunity.SocialSetIDNotIn(hidden...)))
	}
	if status != "" && status != "ALL" {
		switch strings.ToUpper(status) {
		case "NEW":
			q = q.Where(engagementopportunity.StatusEQ(engagementopportunity.StatusNEW))
		case "SAVED":
			q = q.Where(engagementopportunity.StatusEQ(engagementopportunity.StatusSAVED))
		case "REPLIED":
			q = q.Where(engagementopportunity.StatusEQ(engagementopportunity.StatusREPLIED))
		case "DISMISSED":
			q = q.Where(engagementopportunity.StatusEQ(engagementopportunity.StatusDISMISSED))
		default:
			return nil, invalid("Status must be NEW, SAVED, REPLIED, or DISMISSED.")
		}
	} else {
		q = q.Where(engagementopportunity.StatusNEQ(engagementopportunity.StatusDISMISSED))
	}
	rows, err := q.Order(ent.Desc(engagementopportunity.FieldRelevanceScore), ent.Desc(engagementopportunity.FieldDiscoveredAt)).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]EngagementOpportunityRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, engagementOpportunityRecord(r))
	}
	return out, nil
}

// UpdateEngagementOpportunityStatus updates status and/or saves a human-reviewed drafted reply.
func (c *Configuration) UpdateEngagementOpportunityStatus(ctx context.Context, actor Actor, id, status string, draftedReply *string) (*EngagementOpportunityRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return nil, err
	}
	q := c.client.EngagementOpportunity.Query().Where(
		engagementopportunity.ID(id),
		engagementopportunity.OrganizationID(actor.OrganizationID),
	)
	if len(hidden) > 0 {
		q = q.Where(engagementopportunity.Or(engagementopportunity.SocialSetIDIsNil(), engagementopportunity.SocialSetIDNotIn(hidden...)))
	}
	existing, err := q.Only(ctx)
	if ent.IsNotFound(err) {
		return nil, notFound("Engagement opportunity not found.")
	}
	if err != nil {
		return nil, err
	}
	upd := c.client.EngagementOpportunity.UpdateOneID(existing.ID)
	if status != "" {
		switch strings.ToUpper(status) {
		case "NEW":
			upd.SetStatus(engagementopportunity.StatusNEW)
		case "SAVED":
			upd.SetStatus(engagementopportunity.StatusSAVED)
		case "REPLIED":
			upd.SetStatus(engagementopportunity.StatusREPLIED)
		case "DISMISSED":
			upd.SetStatus(engagementopportunity.StatusDISMISSED)
		default:
			return nil, invalid("Status must be NEW, SAVED, REPLIED, or DISMISSED.")
		}
	}
	if draftedReply != nil {
		clean, err := trimText(*draftedReply, 2000, "drafted reply")
		if err != nil {
			return nil, err
		}
		if clean == "" {
			upd.ClearDraftedReply()
		} else {
			upd.SetDraftedReply(clean)
		}
	}
	saved, err := upd.Save(ctx)
	if err != nil {
		return nil, err
	}
	rec := engagementOpportunityRecord(saved)
	return &rec, nil
}

type discoveredItem struct {
	Source       string
	ExternalID   string
	URL          string
	AuthorHandle string
	Title        string
	Excerpt      string
	Score        int
}

type topicDiscovery struct {
	topic *ent.EngagementTopic
	item  discoveredItem
}

// ScanEngagementTopics polls strictly public, read-only search APIs (HN Algolia,
// Bluesky public search, Reddit public search) for active visible workspace topics
// using bounded concurrency and batched database writes.
// Never uses scraped cookies, never posts automated replies.
func (c *Configuration) ScanEngagementTopics(ctx context.Context, actor Actor, topicID string) ([]EngagementOpportunityRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return nil, err
	}
	q := c.client.EngagementTopic.Query().Where(
		engagementtopic.OrganizationID(actor.OrganizationID),
		engagementtopic.Active(true),
	)
	if len(hidden) > 0 {
		q = q.Where(engagementtopic.Or(engagementtopic.SocialSetIDIsNil(), engagementtopic.SocialSetIDNotIn(hidden...)))
	}
	if topicID != "" {
		q = q.Where(engagementtopic.ID(topicID))
	}
	topics, err := q.Order(func(s *entsql.Selector) {
		s.OrderBy(entsql.Asc(engagementtopic.FieldLastPolledAt)+" NULLS FIRST", entsql.Asc(engagementtopic.FieldCreatedAt))
	}).Limit(5).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(topics) == 0 {
		return []EngagementOpportunityRecord{}, nil
	}

	scanCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var (
		mu          sync.Mutex
		wg          sync.WaitGroup
		sem         = make(chan struct{}, 6)
		discovered  []topicDiscovery
		polledTopic = map[string]bool{}
	)

	for _, topic := range topics {
		t := topic
		for _, src := range t.Sources {
			source := src
			if !allowedEngagementSources[source] {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() {
					if rec := recover(); rec != nil {
						slog.ErrorContext(scanCtx, "engagement radar source panicked", "source", source, "topicId", t.ID, "panic", rec, "stack", string(debug.Stack()))
					}
				}()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-scanCtx.Done():
					return
				}
				var (
					items   []discoveredItem
					callErr error
				)
				switch source {
				case "hn":
					items, callErr = searchHackerNews(scanCtx, t.Query)
				case "bluesky":
					items, callErr = searchBlueskyPublic(scanCtx, t.Query)
				case "reddit":
					items, callErr = searchRedditPublic(scanCtx, t.Query)
				}
				if callErr != nil {
					slog.WarnContext(scanCtx, "engagement radar source failed", "source", source, "topicId", t.ID, "error", callErr)
					return
				}
				mu.Lock()
				polledTopic[t.ID] = true
				for _, item := range items {
					discovered = append(discovered, topicDiscovery{topic: t, item: item})
				}
				mu.Unlock()
			}()
		}
	}
	wg.Wait()

	now := time.Now().UTC()
	if len(polledTopic) > 0 {
		polledIDs := make([]string, 0, len(polledTopic))
		for id := range polledTopic {
			polledIDs = append(polledIDs, id)
		}
		if _, err := c.client.EngagementTopic.Update().Where(
			engagementtopic.OrganizationID(actor.OrganizationID),
			engagementtopic.IDIn(polledIDs...),
		).SetLastPolledAt(now).Save(ctx); err != nil {
			slog.WarnContext(ctx, "engagement topic lastPolledAt update failed", "error", err)
		}
	}

	// Best-effort sync of public replies on recent Bluesky/Mastodon posts into SocialInboxReply.
	c.syncPublishedPostReplies(ctx, scanCtx, actor, hidden)

	if len(discovered) == 0 {
		return []EngagementOpportunityRecord{}, nil
	}

	// Normalize & truncate external IDs before deduplicating so lookups match stored keys.
	unique := make([]topicDiscovery, 0, len(discovered))
	seenKeys := make(map[string]bool, len(discovered))
	extIDs := make([]string, 0, len(discovered))
	sourceSet := make(map[string]struct{}, 3)
	sources := make([]string, 0, 3)
	for _, entry := range discovered {
		extID := truncateRunes(strings.TrimSpace(entry.item.ExternalID), 180)
		urlVal := truncateRunes(strings.TrimSpace(entry.item.URL), 500)
		if extID == "" || urlVal == "" {
			continue
		}
		entry.item.ExternalID = extID
		entry.item.URL = urlVal
		key := entry.item.Source + ":" + extID
		if seenKeys[key] {
			continue
		}
		seenKeys[key] = true
		unique = append(unique, entry)
		extIDs = append(extIDs, extID)
		if _, ok := sourceSet[entry.item.Source]; !ok {
			sourceSet[entry.item.Source] = struct{}{}
			sources = append(sources, entry.item.Source)
		}
	}
	if len(unique) == 0 {
		return []EngagementOpportunityRecord{}, nil
	}

	existingRows, err := c.client.EngagementOpportunity.Query().Where(
		engagementopportunity.OrganizationID(actor.OrganizationID),
		engagementopportunity.SourceIn(sources...),
		engagementopportunity.ExternalIDIn(extIDs...),
	).Select(engagementopportunity.FieldSource, engagementopportunity.FieldExternalID).All(ctx)
	if err != nil {
		return nil, err
	}
	existingKeys := make(map[string]bool, len(existingRows))
	for _, r := range existingRows {
		existingKeys[r.Source+":"+r.ExternalID] = true
	}

	builders := make([]*ent.EngagementOpportunityCreate, 0, len(unique))
	toInsert := make([]topicDiscovery, 0, len(unique))
	for _, entry := range unique {
		if existingKeys[entry.item.Source+":"+entry.item.ExternalID] {
			continue
		}
		toInsert = append(toInsert, entry)
		builders = append(builders, c.client.EngagementOpportunity.Create().
			SetID(cuid.New()).
			SetOrganizationID(actor.OrganizationID).
			SetNillableSocialSetID(entry.topic.SocialSetID).
			SetTopicID(entry.topic.ID).
			SetSource(entry.item.Source).
			SetExternalID(entry.item.ExternalID).
			SetURL(entry.item.URL).
			SetAuthorHandle(truncateRunes(entry.item.AuthorHandle, 120)).
			SetTitle(truncateRunes(entry.item.Title, 240)).
			SetExcerpt(truncateRunes(entry.item.Excerpt, 600)).
			SetRelevanceScore(entry.item.Score).
			SetStatus(engagementopportunity.StatusNEW))
	}
	if len(builders) == 0 {
		return []EngagementOpportunityRecord{}, nil
	}

	rows, err := c.client.EngagementOpportunity.CreateBulk(builders...).Save(ctx)
	if err == nil {
		created := make([]EngagementOpportunityRecord, 0, len(rows))
		for _, r := range rows {
			created = append(created, engagementOpportunityRecord(r))
		}
		return created, nil
	}
	if !ent.IsConstraintError(err) {
		return nil, err
	}

	// Concurrent scan raced on one row: insert individually, ignoring only duplicate constraint errors.
	created := make([]EngagementOpportunityRecord, 0, len(toInsert))
	for _, entry := range toInsert {
		row, saveErr := c.client.EngagementOpportunity.Create().
			SetID(cuid.New()).
			SetOrganizationID(actor.OrganizationID).
			SetNillableSocialSetID(entry.topic.SocialSetID).
			SetTopicID(entry.topic.ID).
			SetSource(entry.item.Source).
			SetExternalID(entry.item.ExternalID).
			SetURL(entry.item.URL).
			SetAuthorHandle(truncateRunes(entry.item.AuthorHandle, 120)).
			SetTitle(truncateRunes(entry.item.Title, 240)).
			SetExcerpt(truncateRunes(entry.item.Excerpt, 600)).
			SetRelevanceScore(entry.item.Score).
			SetStatus(engagementopportunity.StatusNEW).
			Save(ctx)
		if ent.IsConstraintError(saveErr) {
			continue
		}
		if saveErr != nil {
			return nil, saveErr
		}
		created = append(created, engagementOpportunityRecord(row))
	}
	return created, nil
}

type fetchedInboxReply struct {
	post            *ent.ScheduledPost
	platform        string
	remoteCommentID string
	parentRemoteID  string
	authorHandle    string
	authorName      string
	body            string
	remoteURL       *string
}

// syncPublishedPostReplies ingests public replies on the workspace's recent
// Bluesky and default-instance Mastodon published posts into SocialInboxReply.
func (c *Configuration) syncPublishedPostReplies(ctx, scanCtx context.Context, actor Actor, hidden []string) {
	since := time.Now().UTC().AddDate(0, 0, -7)
	q := c.client.ScheduledPost.Query().Where(
		scheduledpost.OrganizationID(actor.OrganizationID),
		scheduledpost.StatusEQ(scheduledpost.StatusPUBLISHED),
		scheduledpost.RemotePostIDNotNil(),
		scheduledpost.PublishedAtGTE(since),
		scheduledpost.HasChannelConnectionWith(
			channelconnection.PlatformIn("bluesky", "mastodon"),
			channelconnection.StatusEQ(channelconnection.StatusACTIVE),
		),
	).WithChannelConnection().Order(ent.Desc(scheduledpost.FieldPublishedAt)).Limit(5)
	if len(hidden) > 0 {
		q = q.Where(scheduledpost.Or(scheduledpost.SocialSetIDIsNil(), scheduledpost.SocialSetIDNotIn(hidden...)))
	}
	posts, err := q.All(ctx)
	if err != nil || len(posts) == 0 {
		return
	}

	var fetched []fetchedInboxReply
	seen := make(map[string]bool)
	var platforms []string
	platformSet := make(map[string]struct{}, 2)
	var commentIDs []string
	for _, post := range posts {
		if scanCtx.Err() != nil {
			break
		}
		conn := post.Edges.ChannelConnection
		if conn == nil || post.RemotePostID == nil || strings.TrimSpace(*post.RemotePostID) == "" {
			continue
		}
		parentID := strings.TrimSpace(*post.RemotePostID)
		var batch []fetchedInboxReply
		switch conn.Platform {
		case "bluesky":
			batch = fetchBlueskyPostReplies(scanCtx, post, parentID)
		case "mastodon":
			batch = fetchMastodonPostReplies(scanCtx, post, parentID)
		}
		for _, item := range batch {
			key := item.platform + ":" + item.remoteCommentID
			if item.remoteCommentID == "" || item.body == "" || seen[key] {
				continue
			}
			seen[key] = true
			fetched = append(fetched, item)
			commentIDs = append(commentIDs, item.remoteCommentID)
			if _, ok := platformSet[item.platform]; !ok {
				platformSet[item.platform] = struct{}{}
				platforms = append(platforms, item.platform)
			}
		}
	}
	if len(fetched) == 0 {
		return
	}
	existingRows, err := c.client.SocialInboxReply.Query().Where(
		socialinboxreply.OrganizationID(actor.OrganizationID),
		socialinboxreply.PlatformIn(platforms...),
		socialinboxreply.RemoteCommentIDIn(commentIDs...),
	).Select(socialinboxreply.FieldPlatform, socialinboxreply.FieldRemoteCommentID).All(ctx)
	if err != nil {
		return
	}
	existing := make(map[string]bool, len(existingRows))
	for _, row := range existingRows {
		existing[row.Platform+":"+row.RemoteCommentID] = true
	}
	builders := make([]*ent.SocialInboxReplyCreate, 0, len(fetched))
	for _, item := range fetched {
		if existing[item.platform+":"+item.remoteCommentID] {
			continue
		}
		b := c.client.SocialInboxReply.Create().
			SetID(cuid.New()).
			SetOrganizationID(actor.OrganizationID).
			SetNillableSocialSetID(item.post.SocialSetID).
			SetScheduledPostID(item.post.ID).
			SetChannelConnectionID(item.post.ChannelConnectionID).
			SetPlatform(item.platform).
			SetRemoteCommentID(item.remoteCommentID).
			SetParentRemotePostID(item.parentRemoteID).
			SetAuthorHandle(truncateRunes(item.authorHandle, 120)).
			SetAuthorName(truncateRunes(item.authorName, 120)).
			SetBody(truncateRunes(item.body, 2000)).
			SetStatus(socialinboxreply.StatusUNREAD)
		if item.remoteURL != nil && *item.remoteURL != "" {
			b = b.SetRemoteURL(*item.remoteURL)
		}
		builders = append(builders, b)
	}
	if len(builders) == 0 {
		return
	}
	if _, err := c.client.SocialInboxReply.CreateBulk(builders...).Save(ctx); err != nil && !ent.IsConstraintError(err) {
		slog.WarnContext(ctx, "failed to store synced social inbox replies", "error", err)
	}
}

func fetchBlueskyPostReplies(ctx context.Context, post *ent.ScheduledPost, atURI string) []fetchedInboxReply {
	if !strings.HasPrefix(atURI, "at://") {
		return nil
	}
	endpoint := "https://public.api.bsky.app/xrpc/app.bsky.feed.getPostThread?depth=1&uri=" + url.QueryEscape(atURI)
	var resp struct {
		Thread struct {
			Post struct {
				Author struct {
					DID string `json:"did"`
				} `json:"author"`
			} `json:"post"`
			Replies []struct {
				Post struct {
					URI    string `json:"uri"`
					Author struct {
						DID         string `json:"did"`
						Handle      string `json:"handle"`
						DisplayName string `json:"displayName"`
					} `json:"author"`
					Record struct {
						Text string `json:"text"`
					} `json:"record"`
				} `json:"post"`
			} `json:"replies"`
		} `json:"thread"`
	}
	if err := fetchPublicJSON(ctx, endpoint, &resp); err != nil {
		return nil
	}
	out := make([]fetchedInboxReply, 0, len(resp.Thread.Replies))
	for _, r := range resp.Thread.Replies {
		if r.Post.URI == "" || r.Post.Author.DID == resp.Thread.Post.Author.DID {
			continue
		}
		body := strings.TrimSpace(r.Post.Record.Text)
		if body == "" {
			continue
		}
		var remoteURL *string
		parts := strings.Split(r.Post.URI, "/")
		if len(parts) > 0 && r.Post.Author.Handle != "" {
			u := "https://bsky.app/profile/" + r.Post.Author.Handle + "/post/" + parts[len(parts)-1]
			remoteURL = &u
		}
		out = append(out, fetchedInboxReply{
			post:            post,
			platform:        "bluesky",
			remoteCommentID: truncateRunes(r.Post.URI, 180),
			parentRemoteID:  atURI,
			authorHandle:    r.Post.Author.Handle,
			authorName:      r.Post.Author.DisplayName,
			body:            body,
			remoteURL:       remoteURL,
		})
	}
	return out
}

func fetchMastodonPostReplies(ctx context.Context, post *ent.ScheduledPost, statusID string) []fetchedInboxReply {
	endpoint := "https://mastodon.social/api/v1/statuses/" + url.PathEscape(statusID) + "/context"
	var resp struct {
		Descendants []struct {
			ID      string `json:"id"`
			URL     string `json:"url"`
			Content string `json:"content"`
			Account struct {
				Acct        string `json:"acct"`
				DisplayName string `json:"display_name"`
			} `json:"account"`
		} `json:"descendants"`
	}
	if err := fetchPublicJSON(ctx, endpoint, &resp); err != nil {
		return nil
	}
	out := make([]fetchedInboxReply, 0, len(resp.Descendants))
	for _, d := range resp.Descendants {
		if d.ID == "" {
			continue
		}
		body := strings.TrimSpace(stripHTMLTags(d.Content))
		if body == "" {
			continue
		}
		var remoteURL *string
		if strings.HasPrefix(d.URL, "https://") {
			u := d.URL
			remoteURL = &u
		}
		out = append(out, fetchedInboxReply{
			post:            post,
			platform:        "mastodon",
			remoteCommentID: truncateRunes(d.ID, 180),
			parentRemoteID:  statusID,
			authorHandle:    d.Account.Acct,
			authorName:      d.Account.DisplayName,
			body:            body,
			remoteURL:       remoteURL,
		})
	}
	return out
}

func stripHTMLTags(raw string) string {
	var b strings.Builder
	inTag := false
	for _, r := range raw {
		if r == '<' {
			inTag = true
			b.WriteByte(' ')
			continue
		}
		if r == '>' {
			inTag = false
			continue
		}
		if !inTag {
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func fetchPublicJSON(ctx context.Context, targetURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ShotsAudienceRadar/1.0 (+https://shots.so)")
	req.Header.Set("Accept", "application/json")
	resp, err := engagementHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func relevanceForText(query, text string, engagementBoost int) int {
	tokens := strings.Fields(strings.ToLower(query))
	lower := strings.ToLower(text)
	matched := 0
	for _, tok := range tokens {
		if len(tok) >= 2 && strings.Contains(lower, tok) {
			matched++
		}
	}
	score := 40
	if len(tokens) > 0 {
		score += (40 * matched) / len(tokens)
	}
	if engagementBoost > 20 {
		engagementBoost = 20
	}
	score += engagementBoost
	if score > 100 {
		score = 100
	}
	return score
}

func searchHackerNews(ctx context.Context, query string) ([]discoveredItem, error) {
	endpoint := "https://hn.algolia.com/api/v1/search_by_date?tags=(story,ask_hn,show_hn)&hitsPerPage=6&query=" + url.QueryEscape(query)
	var payload struct {
		Hits []struct {
			ObjectID    string `json:"objectID"`
			Title       string `json:"title"`
			StoryText   string `json:"story_text"`
			Author      string `json:"author"`
			Points      int    `json:"points"`
			NumComments int    `json:"num_comments"`
		} `json:"hits"`
	}
	if err := fetchPublicJSON(ctx, endpoint, &payload); err != nil {
		return nil, err
	}
	out := make([]discoveredItem, 0, len(payload.Hits))
	for _, hit := range payload.Hits {
		if hit.ObjectID == "" || strings.TrimSpace(hit.Title) == "" {
			continue
		}
		excerpt := strings.TrimSpace(hit.StoryText)
		if excerpt == "" {
			excerpt = fmt.Sprintf("%d points · %d comments on Hacker News", hit.Points, hit.NumComments)
		}
		out = append(out, discoveredItem{
			Source:       "hn",
			ExternalID:   hit.ObjectID,
			URL:          "https://news.ycombinator.com/item?id=" + url.QueryEscape(hit.ObjectID),
			AuthorHandle: hit.Author,
			Title:        hit.Title,
			Excerpt:      excerpt,
			Score:        relevanceForText(query, hit.Title+" "+excerpt, hit.Points/5+hit.NumComments/3),
		})
	}
	return out, nil
}

func searchBlueskyPublic(ctx context.Context, query string) ([]discoveredItem, error) {
	endpoint := "https://public.api.bsky.app/xrpc/app.bsky.feed.searchPosts?limit=6&sort=latest&q=" + url.QueryEscape(query)
	var payload struct {
		Posts []struct {
			URI    string `json:"uri"`
			Author struct {
				Handle      string `json:"handle"`
				DisplayName string `json:"displayName"`
			} `json:"author"`
			Record struct {
				Text string `json:"text"`
			} `json:"record"`
			LikeCount  int `json:"likeCount"`
			ReplyCount int `json:"replyCount"`
		} `json:"posts"`
	}
	if err := fetchPublicJSON(ctx, endpoint, &payload); err != nil {
		return nil, err
	}
	out := make([]discoveredItem, 0, len(payload.Posts))
	for _, post := range payload.Posts {
		if post.URI == "" || strings.TrimSpace(post.Record.Text) == "" {
			continue
		}
		parts := strings.Split(post.URI, "/")
		rkey := parts[len(parts)-1]
		postURL := "https://bsky.app/profile/" + url.PathEscape(post.Author.Handle) + "/post/" + url.PathEscape(rkey)
		firstLine, _, _ := strings.Cut(strings.TrimSpace(post.Record.Text), "\n")
		out = append(out, discoveredItem{
			Source:       "bluesky",
			ExternalID:   post.URI,
			URL:          postURL,
			AuthorHandle: post.Author.Handle,
			Title:        truncateRunes(firstLine, 120),
			Excerpt:      post.Record.Text,
			Score:        relevanceForText(query, post.Record.Text, post.LikeCount+post.ReplyCount*2),
		})
	}
	return out, nil
}

func searchRedditPublic(ctx context.Context, query string) ([]discoveredItem, error) {
	endpoint := "https://www.reddit.com/search.json?sort=new&t=week&limit=6&q=" + url.QueryEscape(query)
	var payload struct {
		Data struct {
			Children []struct {
				Data struct {
					ID          string `json:"id"`
					Subreddit   string `json:"subreddit_name_prefixed"`
					Author      string `json:"author"`
					Title       string `json:"title"`
					Selftext    string `json:"selftext"`
					Permalink   string `json:"permalink"`
					Score       int    `json:"score"`
					NumComments int    `json:"num_comments"`
				} `json:"data"`
			} `json:"children"`
		} `json:"data"`
	}
	if err := fetchPublicJSON(ctx, endpoint, &payload); err != nil {
		return nil, err
	}
	out := make([]discoveredItem, 0, len(payload.Data.Children))
	for _, child := range payload.Data.Children {
		d := child.Data
		if d.ID == "" || strings.TrimSpace(d.Title) == "" {
			continue
		}
		if !strings.HasPrefix(d.Permalink, "/") || strings.HasPrefix(d.Permalink, "//") {
			continue
		}
		excerpt := strings.TrimSpace(d.Selftext)
		if excerpt == "" {
			excerpt = fmt.Sprintf("%s · %d upvotes · %d comments", d.Subreddit, d.Score, d.NumComments)
		}
		out = append(out, discoveredItem{
			Source:       "reddit",
			ExternalID:   d.ID,
			URL:          "https://www.reddit.com" + d.Permalink,
			AuthorHandle: "u/" + d.Author,
			Title:        fmt.Sprintf("[%s] %s", d.Subreddit, d.Title),
			Excerpt:      excerpt,
			Score:        relevanceForText(query, d.Title+" "+excerpt, d.Score/3+d.NumComments),
		})
	}
	return out, nil
}

func inboxReplyRecord(row *ent.SocialInboxReply) SocialInboxReplyRecord {
	return SocialInboxReplyRecord{
		ID:                  row.ID,
		SocialSetID:         row.SocialSetID,
		ScheduledPostID:     row.ScheduledPostID,
		ChannelConnectionID: row.ChannelConnectionID,
		Platform:            row.Platform,
		RemoteCommentID:     row.RemoteCommentID,
		ParentRemotePostID:  row.ParentRemotePostID,
		AuthorHandle:        row.AuthorHandle,
		AuthorName:          row.AuthorName,
		Body:                row.Body,
		RemoteURL:           row.RemoteURL,
		Status:              string(row.Status),
		RepliedAt:           row.RepliedAt,
		CreatedAt:           row.CreatedAt,
	}
}

// ListSocialInboxReplies returns incoming replies/comments on the workspace's own published posts,
// respecting RFC 024 private social-set visibility.
func (c *Configuration) ListSocialInboxReplies(ctx context.Context, actor Actor, status string, limit int) ([]SocialInboxReplyRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return nil, err
	}
	q := c.client.SocialInboxReply.Query().Where(socialinboxreply.OrganizationID(actor.OrganizationID))
	if len(hidden) > 0 {
		q = q.Where(socialinboxreply.Or(socialinboxreply.SocialSetIDIsNil(), socialinboxreply.SocialSetIDNotIn(hidden...)))
	}
	switch strings.ToUpper(status) {
	case "", "ALL":
	case "UNREAD":
		q = q.Where(socialinboxreply.StatusEQ(socialinboxreply.StatusUNREAD))
	case "REPLIED":
		q = q.Where(socialinboxreply.StatusEQ(socialinboxreply.StatusREPLIED))
	case "ARCHIVED":
		q = q.Where(socialinboxreply.StatusEQ(socialinboxreply.StatusARCHIVED))
	default:
		return nil, invalid("Status must be UNREAD, REPLIED, or ARCHIVED.")
	}
	rows, err := q.Order(ent.Desc(socialinboxreply.FieldCreatedAt)).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SocialInboxReplyRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, inboxReplyRecord(r))
	}
	return out, nil
}

// UpdateSocialInboxReplyStatus marks a visible inbox reply as UNREAD, REPLIED, or ARCHIVED.
func (c *Configuration) UpdateSocialInboxReplyStatus(ctx context.Context, actor Actor, id, status string) (*SocialInboxReplyRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return nil, err
	}
	q := c.client.SocialInboxReply.Query().Where(
		socialinboxreply.ID(id),
		socialinboxreply.OrganizationID(actor.OrganizationID),
	)
	if len(hidden) > 0 {
		q = q.Where(socialinboxreply.Or(socialinboxreply.SocialSetIDIsNil(), socialinboxreply.SocialSetIDNotIn(hidden...)))
	}
	existing, err := q.Only(ctx)
	if ent.IsNotFound(err) {
		return nil, notFound("Inbox reply not found.")
	}
	if err != nil {
		return nil, err
	}
	upd := c.client.SocialInboxReply.UpdateOneID(existing.ID)
	switch strings.ToUpper(status) {
	case "UNREAD":
		upd.SetStatus(socialinboxreply.StatusUNREAD).ClearRepliedAt()
	case "REPLIED":
		upd.SetStatus(socialinboxreply.StatusREPLIED).SetRepliedAt(time.Now().UTC())
	case "ARCHIVED":
		upd.SetStatus(socialinboxreply.StatusARCHIVED)
	default:
		return nil, invalid("Status must be UNREAD, REPLIED, or ARCHIVED.")
	}
	saved, err := upd.Save(ctx)
	if err != nil {
		return nil, err
	}
	rec := inboxReplyRecord(saved)
	return &rec, nil
}

func crossAccountQuoteRecord(row *ent.CrossAccountQuote) CrossAccountQuoteRecord {
	return CrossAccountQuoteRecord{
		ID:                       row.ID,
		RootScheduledPostID:      row.RootScheduledPostID,
		QuoteSocialSetID:         row.QuoteSocialSetID,
		QuoteChannelConnectionID: row.QuoteChannelConnectionID,
		Platform:                 row.Platform,
		Caption:                  row.Caption,
		DelayMinutes:             row.DelayMinutes,
		Status:                   string(row.Status),
		ChildScheduledPostID:     row.ChildScheduledPostID,
		FailureMessage:           row.FailureMessage,
		CreatedAt:                row.CreatedAt,
	}
}

func (c *Configuration) visibleRootScheduledPost(ctx context.Context, actor Actor, rootPostID string) (*ent.ScheduledPost, error) {
	rootPost, err := c.client.ScheduledPost.Query().Where(
		scheduledpost.ID(rootPostID),
		scheduledpost.OrganizationID(actor.OrganizationID),
	).WithChannelConnection().Only(ctx)
	if ent.IsNotFound(err) {
		return nil, notFound("Root scheduled post not found.")
	}
	if err != nil {
		return nil, err
	}
	if rootPost.SocialSetID != nil {
		if _, err := visibleSocialSet(ctx, c.client, actor, *rootPost.SocialSetID); err != nil {
			return nil, notFound("Root scheduled post not found.")
		}
	}
	return rootPost, nil
}

// ListCrossAccountQuotes lists delayed quote-chain posts attached to a visible scheduled root post.
func (c *Configuration) ListCrossAccountQuotes(ctx context.Context, actor Actor, rootPostID string) ([]CrossAccountQuoteRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	if _, err := c.visibleRootScheduledPost(ctx, actor, rootPostID); err != nil {
		return nil, err
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return nil, err
	}
	q := c.client.CrossAccountQuote.Query().Where(
		crossaccountquote.OrganizationID(actor.OrganizationID),
		crossaccountquote.RootScheduledPostID(rootPostID),
	)
	if len(hidden) > 0 {
		q = q.Where(crossaccountquote.QuoteSocialSetIDNotIn(hidden...))
	}
	rows, err := q.Order(ent.Asc(crossaccountquote.FieldDelayMinutes), ent.Asc(crossaccountquote.FieldCreatedAt)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CrossAccountQuoteRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, crossAccountQuoteRecord(r))
	}
	return out, nil
}

// CreateCrossAccountQuote attaches a pre-launch delayed quote post from another account
// in the same workspace (e.g. Founder quotes Brand announcement +20 min after launch).
func (c *Configuration) CreateCrossAccountQuote(ctx context.Context, actor Actor, rootPostID string, input CrossAccountQuoteInput) (*CrossAccountQuoteRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeScheduling(ctx, actor); err != nil {
		return nil, err
	}
	rootPost, err := c.visibleRootScheduledPost(ctx, actor, rootPostID)
	if err != nil {
		return nil, err
	}
	if rootPost.Status != scheduledpost.StatusDRAFT && rootPost.Status != scheduledpost.StatusSCHEDULED {
		return nil, conflict("Cross-account quote chains can only be attached to draft or scheduled posts.")
	}
	quoteSet, err := visibleSocialSet(ctx, c.client, actor, input.QuoteSocialSetID)
	if err != nil {
		return nil, err
	}
	conn, err := c.client.ChannelConnection.Query().Where(
		channelconnection.ID(input.QuoteChannelConnectionID),
		channelconnection.OrganizationID(actor.OrganizationID),
		channelconnection.SocialSetID(quoteSet.ID),
		channelconnection.StatusEQ(channelconnection.StatusACTIVE),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, notFound("Target quote account not found in the selected social set.")
	}
	if err != nil {
		return nil, err
	}
	rootPlatform := ""
	if rootPost.Edges.ChannelConnection != nil {
		rootPlatform = rootPost.Edges.ChannelConnection.Platform
	}
	rootChan := draftPlatformChannels[rootPlatform]
	quoteChan := draftPlatformChannels[conn.Platform]
	if rootChan == "" || quoteChan != rootChan || (quoteChan != "x" && quoteChan != "linkedin" && quoteChan != "bluesky" && quoteChan != "mastodon") {
		return nil, invalid("Cross-account quote chains require matching accounts on X, LinkedIn, Bluesky, or Mastodon.")
	}
	quoteCaptionLimit := 2500
	switch quoteChan {
	case "x":
		quoteCaptionLimit = 250 // reserves room for appended t.co URL (23 chars + spacing)
	case "bluesky":
		quoteCaptionLimit = 270
	case "mastodon":
		quoteCaptionLimit = 440
	}
	caption, err := trimText(input.Caption, quoteCaptionLimit, "quote caption")
	if err != nil || caption == "" {
		return nil, invalid(fmt.Sprintf("Write a quote caption under %d characters.", quoteCaptionLimit))
	}
	delay := input.DelayMinutes
	if delay < 1 || delay > 10_080 {
		return nil, invalid("Delay must be between 1 minute and 7 days.")
	}
	refund, err := c.ChargeMonthlyQuota(ctx, actor.OrganizationID, QuotaPosts, 1)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			refund()
		}
	}()
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Lock root ScheduledPost row to prevent TOCTOU race with concurrent Complete/CancelScheduledPost.
	var lockedStatus string
	err = tx.PlatformQuery(ctx,
		`SELECT status FROM scheduled_post WHERE id = $1 AND "organizationId" = $2 FOR UPDATE`,
		[]any{rootPost.ID, actor.OrganizationID},
		func(r entsql.ColumnScanner) error { return r.Scan(&lockedStatus) },
	)
	if err != nil {
		return nil, err
	}
	if lockedStatus != string(scheduledpost.StatusDRAFT) && lockedStatus != string(scheduledpost.StatusSCHEDULED) {
		return nil, conflict("Cross-account quote chains can only be attached to draft or scheduled posts.")
	}
	row, err := tx.CrossAccountQuote.Create().
		SetID(cuid.New()).
		SetOrganizationID(actor.OrganizationID).
		SetRootScheduledPostID(rootPost.ID).
		SetQuoteSocialSetID(quoteSet.ID).
		SetQuoteChannelConnectionID(conn.ID).
		SetPlatform(conn.Platform).
		SetCaption(caption).
		SetDelayMinutes(delay).
		SetStatus(crossaccountquote.StatusPENDING).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	rec := crossAccountQuoteRecord(row)
	return &rec, nil
}

// DeleteCrossAccountQuote cancels any materialized scheduled child post and
// deletes a visible cross-account quote atomically.
func (c *Configuration) DeleteCrossAccountQuote(ctx context.Context, actor Actor, rootPostID, quoteID string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeScheduling(ctx, actor); err != nil {
		return err
	}
	if _, err := c.visibleRootScheduledPost(ctx, actor, rootPostID); err != nil {
		return err
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := tx.CrossAccountQuote.Query().Where(
		crossaccountquote.ID(quoteID),
		crossaccountquote.RootScheduledPostID(rootPostID),
		crossaccountquote.OrganizationID(actor.OrganizationID),
	)
	if len(hidden) > 0 {
		q = q.Where(crossaccountquote.QuoteSocialSetIDNotIn(hidden...))
	}
	row, err := q.Only(ctx)
	if ent.IsNotFound(err) {
		return notFound("Cross-account quote not found.")
	}
	if err != nil {
		return err
	}
	if row.ChildScheduledPostID != nil && *row.ChildScheduledPostID != "" {
		if _, err := tx.ScheduledPost.Update().Where(
			scheduledpost.ID(*row.ChildScheduledPostID),
			scheduledpost.OrganizationID(actor.OrganizationID),
			scheduledpost.StatusIn(scheduledpost.StatusDRAFT, scheduledpost.StatusSCHEDULED),
		).SetStatus(scheduledpost.StatusCANCELLED).Save(ctx); err != nil {
			return err
		}
	}
	if err := tx.CrossAccountQuote.DeleteOneID(row.ID).Exec(ctx); err != nil {
		return err
	}
	return tx.Commit()
}

// ListEvergreenWinners returns top-performing published posts (>30 days old by default)
// ready for 1-click remixing and re-queuing.
func (c *Configuration) ListEvergreenWinners(ctx context.Context, actor Actor, setID string, minAgeDays, limit int) ([]EvergreenWinnerRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	if minAgeDays < 0 {
		minAgeDays = 30
	} else if minAgeDays > 3650 {
		minAgeDays = 3650
	}
	if limit <= 0 || limit > 30 {
		limit = 10
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -minAgeDays)
	winners := []EvergreenWinnerRecord{}
	seenRemote := map[string]bool{}

	// 1. Measured ScheduledPosts
	sposts, err := c.client.ScheduledPost.Query().Where(
		scheduledpost.OrganizationID(actor.OrganizationID),
		scheduledpost.SocialSetID(set.ID),
		scheduledpost.StatusEQ(scheduledpost.StatusPUBLISHED),
		scheduledpost.ScheduledForLTE(cutoff),
	).WithChannelConnection().Order(ent.Desc(scheduledpost.FieldScheduledFor)).Limit(150).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, sp := range sposts {
		score := postScore(sp.Metrics)
		if score <= 0 || strings.TrimSpace(sp.Caption) == "" {
			continue
		}
		platform := ""
		if sp.Edges.ChannelConnection != nil {
			platform = sp.Edges.ChannelConnection.Platform
		}
		at := sp.ScheduledFor
		if sp.PublishedAt != nil {
			at = *sp.PublishedAt
		}
		var liveURL *string
		if sp.RemotePostID != nil && platform != "" {
			seenRemote[platform+":"+*sp.RemotePostID] = true
			liveURL = postoptions.LivePostURL(platform, sp.RemotePostID)
		}
		winners = append(winners, EvergreenWinnerRecord{
			ID:          sp.ID,
			Source:      "scheduled_post",
			Platform:    platform,
			Caption:     sp.Caption,
			URL:         liveURL,
			PublishedAt: at,
			Score:       score,
			Metrics:     sp.Metrics,
		})
	}

	// 2. Imported AnalyticsPosts deduplicated against ScheduledPosts via LATERAL snapshot lookup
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
		aposts, apErr := c.client.AnalyticsPost.Query().Where(
			analyticspost.OrganizationID(actor.OrganizationID),
			analyticspost.ConnectionIDIn(connIDs...),
			analyticspost.IsReply(false),
			analyticspost.PublishedAtLTE(cutoff),
		).Order(ent.Desc(analyticspost.FieldPublishedAt)).Limit(150).All(ctx)
		if apErr != nil {
			return nil, apErr
		}
		if len(aposts) > 0 {
			pairs := make([]connSubject, 0, len(aposts))
			for _, ap := range aposts {
				pairs = append(pairs, connSubject{connectionID: ap.ConnectionID, subjectID: ap.RemoteID})
			}
			latest, snapErr := c.latestPostSnapshotCounters(ctx, actor.OrganizationID, pairs)
			if snapErr != nil {
				return nil, snapErr
			}
			for _, ap := range aposts {
				plat := connPlatform[ap.ConnectionID]
				if seenRemote[plat+":"+ap.RemoteID] || strings.TrimSpace(ap.Excerpt) == "" {
					continue
				}
				metrics := latest[ap.ConnectionID+":"+ap.RemoteID]
				score := postScore(metrics)
				if score <= 0 {
					continue
				}
				var u *string
				if ap.URL != "" {
					urlVal := ap.URL
					u = &urlVal
				}
				winners = append(winners, EvergreenWinnerRecord{
					ID:          ap.ID,
					Source:      "analytics_post",
					Platform:    plat,
					Caption:     ap.Excerpt,
					URL:         u,
					PublishedAt: ap.PublishedAt,
					Score:       score,
					Metrics:     metrics,
				})
			}
		}
	}

	sort.SliceStable(winners, func(i, j int) bool { return winners[i].Score > winners[j].Score })
	if len(winners) > limit {
		winners = winners[:limit]
	}
	return winners, nil
}
