package product

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/analyticspost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentpillar"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialsetwritingsample"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/sourcechange"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/swipeitem"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/voicenote"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/voicetranscriptrevision"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/weeklydigestconfig"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/weeklydigestrun"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialplatform"
	"github.com/lucsky/cuid"
)

// NullableTime distinguishes an omitted JSON timestamp from an explicit null
// (allowing callers to clear pausedUntil via {"pausedUntil": null}).
type NullableTime struct {
	Set   bool
	Value *time.Time
}

// UnmarshalJSON tracks field presence and nullable timestamps.
func (n *NullableTime) UnmarshalJSON(data []byte) error {
	n.Set = true
	if strings.TrimSpace(string(data)) == "null" {
		n.Value = nil
		return nil
	}
	var parsed time.Time
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	n.Value = &parsed
	return nil
}

// ContentPillarRecord represents one audience-growth content pillar (RFC 037).
type ContentPillarRecord struct {
	ID             string    `json:"id"`
	SocialSetID    *string   `json:"socialSetId"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	TargetSharePct int       `json:"targetSharePct"`
	RequiresProof  bool      `json:"requiresProof"`
	ExampleAngles  []string  `json:"exampleAngles"`
	Active         bool      `json:"active"`
	SortOrder      int       `json:"sortOrder"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// ContentPillarInput creates or updates a ContentPillar.
type ContentPillarInput struct {
	Name           string   `json:"name"`
	Description    *string  `json:"description"`
	TargetSharePct *int     `json:"targetSharePct"`
	RequiresProof  *bool    `json:"requiresProof"`
	ExampleAngles  []string `json:"exampleAngles"`
	Active         *bool    `json:"active"`
	SortOrder      *int     `json:"sortOrder"`
}

// WeeklyDigestConfigRecord represents the weekly proof-of-work digest settings (RFC 041).
type WeeklyDigestConfigRecord struct {
	ID                string     `json:"id"`
	SocialSetID       string     `json:"socialSetId"`
	Enabled           bool       `json:"enabled"`
	DayOfWeek         int        `json:"dayOfWeek"`
	LocalTime         string     `json:"localTime"`
	TimeZone          string     `json:"timeZone"`
	PostsPerWeek      int        `json:"postsPerWeek"`
	Channels          []string   `json:"channels"`
	IncludeGithubPRs  bool       `json:"includeGithubPrs"`
	IncludeVoiceNotes bool       `json:"includeVoiceNotes"`
	IncludeReleases   bool       `json:"includeReleases"`
	PausedUntil       *time.Time `json:"pausedUntil,omitempty"`
	LastRunAt         *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt         *time.Time `json:"nextRunAt,omitempty"`
}

// WeeklyDigestConfigInput updates weekly digest settings for a social set.
type WeeklyDigestConfigInput struct {
	Enabled           *bool        `json:"enabled"`
	DayOfWeek         *int         `json:"dayOfWeek"`
	LocalTime         *string      `json:"localTime"`
	TimeZone          *string      `json:"timeZone"`
	PostsPerWeek      *int         `json:"postsPerWeek"`
	Channels          *[]string    `json:"channels"`
	IncludeGithubPRs  *bool        `json:"includeGithubPrs"`
	IncludeVoiceNotes *bool        `json:"includeVoiceNotes"`
	IncludeReleases   *bool        `json:"includeReleases"`
	PausedUntil       NullableTime `json:"pausedUntil"`
}

// WeeklyDigestRunRecord records one weekly proof digest batch.
type WeeklyDigestRunRecord struct {
	ID              string         `json:"id"`
	SocialSetID     string         `json:"socialSetId"`
	ISOYear         int            `json:"isoYear"`
	ISOWeek         int            `json:"isoWeek"`
	Status          string         `json:"status"`
	SignalCount     int            `json:"signalCount"`
	DraftIDs        []string       `json:"draftIds"`
	PillarBreakdown map[string]int `json:"pillarBreakdown"`
	Summary         string         `json:"summary"`
	ErrorMessage    *string        `json:"errorMessage,omitempty"`
	CreatedAt       time.Time      `json:"createdAt"`
}

// VoiceDNAExtractionResult is the analyzed structural voice profile from past posts.
type VoiceDNAExtractionResult struct {
	VoiceDNA     schema.VoiceDNA `json:"voiceDna"`
	SampleCount  int             `json:"sampleCount"`
	TopSamples   []string        `json:"topSamples"`
	SavedToSet   bool            `json:"savedToSet"`
	SamplesAdded int             `json:"samplesAdded"`
}

// SwipeItemRecord is a saved inspiration snippet, hook, or bookmarked post.
type SwipeItemRecord struct {
	ID           string    `json:"id"`
	SocialSetID  *string   `json:"socialSetId,omitempty"`
	Title        string    `json:"title"`
	Content      string    `json:"content"`
	SourceURL    *string   `json:"sourceUrl,omitempty"`
	AuthorHandle *string   `json:"authorHandle,omitempty"`
	Platform     *string   `json:"platform,omitempty"`
	Tags         []string  `json:"tags"`
	CreatedAt    time.Time `json:"createdAt"`
}

// SwipeItemInput creates a swipe file item.
type SwipeItemInput struct {
	SocialSetID  *string  `json:"socialSetId"`
	Title        string   `json:"title"`
	Content      string   `json:"content"`
	SourceURL    *string  `json:"sourceUrl"`
	AuthorHandle *string  `json:"authorHandle"`
	Platform     *string  `json:"platform"`
	Tags         []string `json:"tags"`
}

var defaultContentPillars = []struct {
	Name          string
	Description   string
	SharePct      int
	RequiresProof bool
	Angles        []string
}{
	{
		Name:          "Build in Public",
		Description:   "Architecture decisions, shipped changelog diffs, benchmarks, and real product screenshots.",
		SharePct:      35,
		RequiresProof: true,
		Angles:        []string{"Before/after benchmark", "Why we built it this way", "What broke in prod and how we fixed it"},
	},
	{
		Name:          "Pain & Contrarian POV",
		Description:   "Honest takes on workflow friction your ICP deals with every week.",
		SharePct:      25,
		RequiresProof: false,
		Angles:        []string{"Common myth vs reality", "Why existing tools feel bloated", "Unpopular engineering lesson"},
	},
	{
		Name:          "Tactical Playbook",
		Description:   "Concrete how-to guides, code snippets, and reusable checklists.",
		SharePct:      25,
		RequiresProof: false,
		Angles:        []string{"Step-by-step teardown", "3-minute workflow trick", "Template you can copy today"},
	},
	{
		Name:          "Customer Proof & Launches",
		Description:   "Release announcements, user wins, and real shipping milestones.",
		SharePct:      15,
		RequiresProof: true,
		Angles:        []string{"Release highlight with visual", "Customer workflow win", "Milestone retrospective"},
	},
}

func contentPillarRecord(row *ent.ContentPillar) ContentPillarRecord {
	angles := row.ExampleAngles
	if angles == nil {
		angles = []string{}
	}
	return ContentPillarRecord{
		ID:             row.ID,
		SocialSetID:    row.SocialSetID,
		Name:           row.Name,
		Description:    row.Description,
		TargetSharePct: row.TargetSharePct,
		RequiresProof:  row.RequiresProof,
		ExampleAngles:  angles,
		Active:         row.Active,
		SortOrder:      row.SortOrder,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}
}

// ListContentPillars lists the content pillars for a visible social set.
func (c *Configuration) ListContentPillars(ctx context.Context, actor Actor, setID string) ([]ContentPillarRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	rows, err := c.client.ContentPillar.Query().Where(
		contentpillar.OrganizationID(actor.OrganizationID),
		contentpillar.SocialSetID(set.ID),
	).Order(ent.Asc(contentpillar.FieldSortOrder), ent.Asc(contentpillar.FieldCreatedAt)).All(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]ContentPillarRecord, 0, len(rows))
	for _, row := range rows {
		items = append(items, contentPillarRecord(row))
	}
	return items, nil
}

// SeedDefaultContentPillars creates the 4 default pillars atomically under a social-set lock if none exist.
func (c *Configuration) SeedDefaultContentPillars(ctx context.Context, actor Actor, setID string) ([]ContentPillarRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeWriting(ctx, actor); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	return c.seedDefaultContentPillarsForSet(ctx, actor.OrganizationID, set.ID, &actor)
}

func (c *Configuration) seedDefaultContentPillarsForSet(ctx context.Context, orgID, setID string, auditActor *Actor) ([]ContentPillarRecord, error) {
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := lockSocialSet(ctx, tx, orgID, setID); err != nil {
		return nil, err
	}
	existing, err := tx.ContentPillar.Query().Where(
		contentpillar.OrganizationID(orgID),
		contentpillar.SocialSetID(setID),
	).Order(ent.Asc(contentpillar.FieldSortOrder)).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		out := make([]ContentPillarRecord, 0, len(existing))
		for _, row := range existing {
			out = append(out, contentPillarRecord(row))
		}
		return out, nil
	}
	builders := make([]*ent.ContentPillarCreate, 0, len(defaultContentPillars))
	for i, tpl := range defaultContentPillars {
		builders = append(builders, tx.ContentPillar.Create().
			SetID(cuid.New()).
			SetOrganizationID(orgID).
			SetSocialSetID(setID).
			SetName(tpl.Name).
			SetDescription(tpl.Description).
			SetTargetSharePct(tpl.SharePct).
			SetRequiresProof(tpl.RequiresProof).
			SetExampleAngles(tpl.Angles).
			SetActive(true).
			SetSortOrder(i))
	}
	rows, err := tx.ContentPillar.CreateBulk(builders...).Save(ctx)
	if err != nil {
		return nil, err
	}
	created := make([]ContentPillarRecord, 0, len(rows))
	for _, row := range rows {
		created = append(created, contentPillarRecord(row.Unwrap()))
	}
	if auditActor != nil {
		if err := appendConfigurationAudit(ctx, tx, *auditActor, "product.content_pillars_seeded", "social_set", setID, map[string]any{"count": len(created)}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return created, nil
}

// CreateContentPillar adds a content pillar to a visible social set (max 10).
func (c *Configuration) CreateContentPillar(ctx context.Context, actor Actor, setID string, input ContentPillarInput) (*ContentPillarRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeWriting(ctx, actor); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	name, err := trimText(input.Name, 80, "pillar name")
	if err != nil || name == "" {
		return nil, invalid("Name the content pillar (1 to 80 characters).")
	}
	rawDesc := ""
	if input.Description != nil {
		rawDesc = *input.Description
	}
	desc, err := trimText(rawDesc, 300, "pillar description")
	if err != nil {
		return nil, err
	}
	angles, err := trimList(input.ExampleAngles, 8, 160, "example angle")
	if err != nil {
		return nil, err
	}
	share := 25
	if input.TargetSharePct != nil {
		if *input.TargetSharePct < 0 || *input.TargetSharePct > 100 {
			return nil, invalid("Target share must be between 0 and 100.")
		}
		share = *input.TargetSharePct
	}
	requiresProof := false
	if input.RequiresProof != nil {
		requiresProof = *input.RequiresProof
	}
	active := true
	if input.Active != nil {
		active = *input.Active
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := lockSocialSet(ctx, tx, actor.OrganizationID, set.ID); err != nil {
		return nil, err
	}
	count, err := tx.ContentPillar.Query().Where(
		contentpillar.OrganizationID(actor.OrganizationID),
		contentpillar.SocialSetID(set.ID),
	).Count(ctx)
	if err != nil {
		return nil, err
	}
	if count >= 10 {
		return nil, conflict("Keep at most 10 content pillars per social set.")
	}
	sortOrder := count
	if input.SortOrder != nil {
		sortOrder = *input.SortOrder
	}
	row, err := tx.ContentPillar.Create().
		SetID(cuid.New()).
		SetOrganizationID(actor.OrganizationID).
		SetSocialSetID(set.ID).
		SetName(name).
		SetDescription(desc).
		SetTargetSharePct(share).
		SetRequiresProof(requiresProof).
		SetExampleAngles(angles).
		SetActive(active).
		SetSortOrder(sortOrder).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.content_pillar_created", "content_pillar", row.ID, map[string]any{"socialSetId": set.ID}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rec := contentPillarRecord(row.Unwrap())
	return &rec, nil
}

// UpdateContentPillar edits an existing content pillar in a visible social set
// without overwriting omitted optional fields.
func (c *Configuration) UpdateContentPillar(ctx context.Context, actor Actor, setID, pillarID string, input ContentPillarInput) (*ContentPillarRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeWriting(ctx, actor); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	existing, err := c.client.ContentPillar.Query().Where(
		contentpillar.ID(pillarID),
		contentpillar.OrganizationID(actor.OrganizationID),
		contentpillar.SocialSetID(set.ID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, notFound("Content pillar not found.")
	}
	if err != nil {
		return nil, err
	}
	update := c.client.ContentPillar.UpdateOneID(existing.ID)
	if strings.TrimSpace(input.Name) != "" {
		name, err := trimText(input.Name, 80, "pillar name")
		if err != nil {
			return nil, err
		}
		update.SetName(name)
	}
	if input.Description != nil {
		desc, err := trimText(*input.Description, 300, "pillar description")
		if err != nil {
			return nil, err
		}
		update.SetDescription(desc)
	}
	if input.TargetSharePct != nil {
		if *input.TargetSharePct < 0 || *input.TargetSharePct > 100 {
			return nil, invalid("Target share must be between 0 and 100.")
		}
		update.SetTargetSharePct(*input.TargetSharePct)
	}
	if input.RequiresProof != nil {
		update.SetRequiresProof(*input.RequiresProof)
	}
	if input.ExampleAngles != nil {
		angles, err := trimList(input.ExampleAngles, 8, 160, "example angle")
		if err != nil {
			return nil, err
		}
		update.SetExampleAngles(angles)
	}
	if input.Active != nil {
		update.SetActive(*input.Active)
	}
	if input.SortOrder != nil {
		update.SetSortOrder(*input.SortOrder)
	}
	saved, err := update.Save(ctx)
	if err != nil {
		return nil, err
	}
	rec := contentPillarRecord(saved)
	return &rec, nil
}

// DeleteContentPillar removes a content pillar.
func (c *Configuration) DeleteContentPillar(ctx context.Context, actor Actor, setID, pillarID string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeWriting(ctx, actor); err != nil {
		return err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return err
	}
	deleted, err := c.client.ContentPillar.Delete().Where(
		contentpillar.ID(pillarID),
		contentpillar.OrganizationID(actor.OrganizationID),
		contentpillar.SocialSetID(set.ID),
	).Exec(ctx)
	if err != nil {
		return err
	}
	if deleted == 0 {
		return notFound("Content pillar not found.")
	}
	return nil
}

func digestConfigRecord(row *ent.WeeklyDigestConfig) WeeklyDigestConfigRecord {
	channels := row.Channels
	if channels == nil {
		channels = []string{}
	}
	return WeeklyDigestConfigRecord{
		ID:                row.ID,
		SocialSetID:       row.SocialSetID,
		Enabled:           row.Enabled,
		DayOfWeek:         row.DayOfWeek,
		LocalTime:         row.LocalTime,
		TimeZone:          row.TimeZone,
		PostsPerWeek:      row.PostsPerWeek,
		Channels:          channels,
		IncludeGithubPRs:  row.IncludeGithubPrs,
		IncludeVoiceNotes: row.IncludeVoiceNotes,
		IncludeReleases:   row.IncludeReleases,
		PausedUntil:       row.PausedUntil,
		LastRunAt:         row.LastRunAt,
		NextRunAt:         row.NextRunAt,
	}
}

func computeNextWeeklyRun(now time.Time, dayOfWeek int, localTime, tzName string) time.Time {
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.UTC
	}
	hour, minute := 18, 0
	if parts := strings.Split(localTime, ":"); len(parts) == 2 {
		_, _ = fmt.Sscanf(localTime, "%d:%d", &hour, &minute)
	}
	localNow := now.In(loc)
	daysAhead := (dayOfWeek - int(localNow.Weekday()) + 7) % 7
	candidate := time.Date(localNow.Year(), localNow.Month(), localNow.Day()+daysAhead, hour, minute, 0, 0, loc)
	if !candidate.After(localNow) {
		candidate = candidate.AddDate(0, 0, 7)
	}
	return candidate.UTC()
}

func localISOWeek(now time.Time, tzName string) (int, int) {
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.UTC
	}
	return now.In(loc).ISOWeek()
}

// GetWeeklyDigestConfig returns the weekly proof digest config for a social set,
// returning defaults if none has been saved yet.
func (c *Configuration) GetWeeklyDigestConfig(ctx context.Context, actor Actor, setID string) (*WeeklyDigestConfigRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	return c.loadWeeklyDigestConfig(ctx, actor.OrganizationID, set)
}

func (c *Configuration) loadWeeklyDigestConfig(ctx context.Context, orgID string, set *ent.SocialSet) (*WeeklyDigestConfigRecord, error) {
	row, err := c.client.WeeklyDigestConfig.Query().Where(
		weeklydigestconfig.OrganizationID(orgID),
		weeklydigestconfig.SocialSetID(set.ID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return &WeeklyDigestConfigRecord{
			SocialSetID:       set.ID,
			Enabled:           false,
			DayOfWeek:         0,
			LocalTime:         "18:00",
			TimeZone:          set.TimeZone,
			PostsPerWeek:      5,
			Channels:          normalizeDigestChannels(set.DefaultPlatforms),
			IncludeGithubPRs:  true,
			IncludeVoiceNotes: true,
			IncludeReleases:   true,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	rec := digestConfigRecord(row)
	return &rec, nil
}

func normalizeDigestChannels(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		ch := entry
		if mapped, ok := draftPlatformChannels[socialplatform.Canonical(entry)]; ok {
			ch = mapped
		}
		if _, ok := draftChannelLimits[ch]; ok && !slices.Contains(out, ch) {
			out = append(out, ch)
		}
	}
	return out
}

// UpsertWeeklyDigestConfig creates or updates the weekly proof digest schedule.
func (c *Configuration) UpsertWeeklyDigestConfig(ctx context.Context, actor Actor, setID string, input WeeklyDigestConfigInput) (*WeeklyDigestConfigRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeWriting(ctx, actor); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	if input.DayOfWeek != nil && (*input.DayOfWeek < 0 || *input.DayOfWeek > 6) {
		return nil, invalid("Day of week must be 0 (Sunday) through 6 (Saturday).")
	}
	var parsedLocalTime *string
	if input.LocalTime != nil {
		t := strings.TrimSpace(*input.LocalTime)
		var hh, mm int
		if n, err := fmt.Sscanf(t, "%d:%d", &hh, &mm); err != nil || n != 2 || hh < 0 || hh > 23 || mm < 0 || mm > 59 || len(t) != 5 {
			return nil, invalid("Local time must be HH:MM in 24-hour format.")
		}
		parsedLocalTime = &t
	}
	if input.TimeZone != nil && !validTimeZone(*input.TimeZone) {
		return nil, invalid("Choose a valid IANA time zone.")
	}
	if input.PostsPerWeek != nil && (*input.PostsPerWeek < 1 || *input.PostsPerWeek > 7) {
		return nil, invalid("Posts per week must be between 1 and 7.")
	}
	var parsedChannels *[]string
	if input.Channels != nil {
		clean := []string{}
		for _, ch := range *input.Channels {
			if _, ok := draftChannelLimits[ch]; !ok {
				return nil, invalid("Unknown channel in weekly digest: " + ch)
			}
			if !slices.Contains(clean, ch) {
				clean = append(clean, ch)
			}
		}
		parsedChannels = &clean
	}

	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := lockSocialSet(ctx, tx, actor.OrganizationID, set.ID); err != nil {
		return nil, err
	}
	existing, err := tx.WeeklyDigestConfig.Query().Where(
		weeklydigestconfig.OrganizationID(actor.OrganizationID),
		weeklydigestconfig.SocialSetID(set.ID),
	).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	enabled := false
	dayOfWeek := 0
	localTime := "18:00"
	tzName := set.TimeZone
	postsPerWeek := 5
	channels := normalizeDigestChannels(set.DefaultPlatforms)
	includePRs, includeVoice, includeReleases := true, true, true
	var pausedUntil *time.Time
	if existing != nil {
		enabled = existing.Enabled
		dayOfWeek = existing.DayOfWeek
		localTime = existing.LocalTime
		tzName = existing.TimeZone
		postsPerWeek = existing.PostsPerWeek
		channels = nonNilStrings(existing.Channels)
		includePRs = existing.IncludeGithubPrs
		includeVoice = existing.IncludeVoiceNotes
		includeReleases = existing.IncludeReleases
		pausedUntil = existing.PausedUntil
	}
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	if input.DayOfWeek != nil {
		dayOfWeek = *input.DayOfWeek
	}
	if parsedLocalTime != nil {
		localTime = *parsedLocalTime
	}
	if input.TimeZone != nil {
		tzName = *input.TimeZone
	}
	if input.PostsPerWeek != nil {
		postsPerWeek = *input.PostsPerWeek
	}
	if parsedChannels != nil {
		channels = *parsedChannels
	}
	if input.IncludeGithubPRs != nil {
		includePRs = *input.IncludeGithubPRs
	}
	if input.IncludeVoiceNotes != nil {
		includeVoice = *input.IncludeVoiceNotes
	}
	if input.IncludeReleases != nil {
		includeReleases = *input.IncludeReleases
	}
	if input.PausedUntil.Set {
		pausedUntil = input.PausedUntil.Value
	}
	var nextRun *time.Time
	if enabled {
		nr := computeNextWeeklyRun(time.Now().UTC(), dayOfWeek, localTime, tzName)
		nextRun = &nr
	}
	var saved *ent.WeeklyDigestConfig
	if existing == nil {
		saved, err = tx.WeeklyDigestConfig.Create().
			SetID(cuid.New()).
			SetOrganizationID(actor.OrganizationID).
			SetSocialSetID(set.ID).
			SetEnabled(enabled).
			SetDayOfWeek(dayOfWeek).
			SetLocalTime(localTime).
			SetTimeZone(tzName).
			SetPostsPerWeek(postsPerWeek).
			SetChannels(channels).
			SetIncludeGithubPrs(includePRs).
			SetIncludeVoiceNotes(includeVoice).
			SetIncludeReleases(includeReleases).
			SetNillablePausedUntil(pausedUntil).
			SetNillableNextRunAt(nextRun).
			Save(ctx)
	} else {
		upd := tx.WeeklyDigestConfig.UpdateOneID(existing.ID).
			SetEnabled(enabled).
			SetDayOfWeek(dayOfWeek).
			SetLocalTime(localTime).
			SetTimeZone(tzName).
			SetPostsPerWeek(postsPerWeek).
			SetChannels(channels).
			SetIncludeGithubPrs(includePRs).
			SetIncludeVoiceNotes(includeVoice).
			SetIncludeReleases(includeReleases)
		if pausedUntil != nil {
			upd.SetPausedUntil(*pausedUntil)
		} else {
			upd.ClearPausedUntil()
		}
		if nextRun != nil {
			upd.SetNextRunAt(*nextRun)
		} else {
			upd.ClearNextRunAt()
		}
		saved, err = upd.Save(ctx)
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rec := digestConfigRecord(saved.Unwrap())
	return &rec, nil
}

func digestRunRecord(row *ent.WeeklyDigestRun) WeeklyDigestRunRecord {
	draftIDs := row.DraftIds
	if draftIDs == nil {
		draftIDs = []string{}
	}
	breakdown := row.PillarBreakdown
	if breakdown == nil {
		breakdown = map[string]int{}
	}
	return WeeklyDigestRunRecord{
		ID:              row.ID,
		SocialSetID:     row.SocialSetID,
		ISOYear:         row.IsoYear,
		ISOWeek:         row.IsoWeek,
		Status:          string(row.Status),
		SignalCount:     row.SignalCount,
		DraftIDs:        draftIDs,
		PillarBreakdown: breakdown,
		Summary:         row.Summary,
		ErrorMessage:    row.ErrorMessage,
		CreatedAt:       row.CreatedAt,
	}
}

// ListWeeklyDigestRuns lists recent weekly proof digest batches for a social set.
func (c *Configuration) ListWeeklyDigestRuns(ctx context.Context, actor Actor, setID string, limit int) ([]WeeklyDigestRunRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 30 {
		limit = 10
	}
	rows, err := c.client.WeeklyDigestRun.Query().Where(
		weeklydigestrun.OrganizationID(actor.OrganizationID),
		weeklydigestrun.SocialSetID(set.ID),
	).Order(ent.Desc(weeklydigestrun.FieldCreatedAt)).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]WeeklyDigestRunRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, digestRunRecord(row))
	}
	return out, nil
}

type proofSignal struct {
	Kind       string
	Title      string
	Detail     string
	AssetIDs   []string
	SourceNote string
}

// RunWeeklyProofDigest gathers the past 7 days of real shipping signals (releases,
// merged GitHub PRs, assets, and the session actor's own unredacted voice notes)
// and generates 3-5 review-ready draft posts aligned with active content pillars.
// Works for both session users and API keys / MCP with draft:write scope.
// Drafts ALWAYS start in draft status; this NEVER auto-approves or auto-publishes.
func (c *Configuration) RunWeeklyProofDigest(ctx context.Context, actor Actor, setID string, force bool) (*WeeklyDigestRunRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	cfg, err := c.loadWeeklyDigestConfig(ctx, actor.OrganizationID, set)
	if err != nil {
		return nil, err
	}
	return c.generateWeeklyProofDigest(ctx, actor.OrganizationID, set, cfg, actor, actor.IsSession(), force)
}

func (c *Configuration) generateWeeklyProofDigest(
	ctx context.Context,
	orgID string,
	set *ent.SocialSet,
	cfg *WeeklyDigestConfigRecord,
	draftActor Actor,
	allowVoiceNotes bool,
	force bool,
) (*WeeklyDigestRunRecord, error) {
	now := time.Now().UTC()
	isoYear, isoWeek := localISOWeek(now, cfg.TimeZone)

	// Claim or inspect this ISO week's run atomically under the social-set lock.
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := lockSocialSet(ctx, tx, orgID, set.ID); err != nil {
		return nil, err
	}
	existingRun, err := tx.WeeklyDigestRun.Query().Where(
		weeklydigestrun.OrganizationID(orgID),
		weeklydigestrun.SocialSetID(set.ID),
		weeklydigestrun.IsoYear(isoYear),
		weeklydigestrun.IsoWeek(isoWeek),
	).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if existingRun != nil && !force {
		rec := digestRunRecord(existingRun)
		return &rec, nil
	}
	if existingRun != nil && existingRun.Status == weeklydigestrun.StatusRUNNING && existingRun.UpdatedAt.After(now.Add(-10*time.Minute)) {
		rec := digestRunRecord(existingRun)
		return &rec, nil
	}

	// Anti-pileup guard (RFC 041): if the previous batch still has all drafts unreviewed, skip automatic generation.
	if !force {
		prevRun, prevErr := tx.WeeklyDigestRun.Query().Where(
			weeklydigestrun.OrganizationID(orgID),
			weeklydigestrun.SocialSetID(set.ID),
			weeklydigestrun.StatusEQ(weeklydigestrun.StatusREADY_FOR_REVIEW),
		).Order(ent.Desc(weeklydigestrun.FieldCreatedAt)).First(ctx)
		if prevErr == nil && prevRun != nil && len(prevRun.DraftIds) > 0 {
			stillUnreviewed, countErr := tx.ContentDraft.Query().Where(
				contentdraft.OrganizationID(orgID),
				contentdraft.IDIn(prevRun.DraftIds...),
				contentdraft.StatusEQ(contentdraft.StatusDraft),
			).Count(ctx)
			if countErr == nil && stillUnreviewed == len(prevRun.DraftIds) {
				runRow, saveErr := tx.WeeklyDigestRun.Create().
					SetID(cuid.New()).
					SetOrganizationID(orgID).
					SetSocialSetID(set.ID).
					SetIsoYear(isoYear).
					SetIsoWeek(isoWeek).
					SetStatus(weeklydigestrun.StatusSKIPPED).
					SetSummary("Skipped because last week's digest batch is still unreviewed.").
					Save(ctx)
				if saveErr != nil {
					return nil, saveErr
				}
				if err := tx.Commit(); err != nil {
					return nil, err
				}
				rec := digestRunRecord(runRow.Unwrap())
				return &rec, nil
			}
		}
	}

	var runRow *ent.WeeklyDigestRun
	if existingRun != nil {
		runRow, err = tx.WeeklyDigestRun.UpdateOneID(existingRun.ID).
			SetStatus(weeklydigestrun.StatusRUNNING).
			ClearErrorMessage().
			Save(ctx)
	} else {
		runRow, err = tx.WeeklyDigestRun.Create().
			SetID(cuid.New()).
			SetOrganizationID(orgID).
			SetSocialSetID(set.ID).
			SetIsoYear(isoYear).
			SetIsoWeek(isoWeek).
			SetStatus(weeklydigestrun.StatusRUNNING).
			SetSummary("Gathering weekly proof signals…").
			Save(ctx)
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	runID := runRow.ID
	runFinalized := false
	defer func() {
		if runFinalized {
			return
		}
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, cleanErr := c.client.WeeklyDigestRun.UpdateOneID(runID).
			SetStatus(weeklydigestrun.StatusFAILED).
			SetSummary("Weekly proof digest did not complete.").
			SetErrorMessage("Weekly proof digest aborted before completion; retry when ready.").
			Save(cleanCtx); cleanErr != nil {
			slog.WarnContext(cleanCtx, "failed to mark aborted weekly digest run as FAILED", "runId", runID, "error", cleanErr)
		}
	}()

	pillars, err := c.client.ContentPillar.Query().Where(
		contentpillar.OrganizationID(orgID),
		contentpillar.SocialSetID(set.ID),
	).Order(ent.Asc(contentpillar.FieldSortOrder), ent.Asc(contentpillar.FieldCreatedAt)).All(ctx)
	if err != nil {
		return nil, err
	}
	pillarRecords := make([]ContentPillarRecord, 0, len(pillars))
	for _, p := range pillars {
		pillarRecords = append(pillarRecords, contentPillarRecord(p))
	}
	if len(pillarRecords) == 0 {
		var auditActor *Actor
		if draftActor.IsSession() {
			a := draftActor
			auditActor = &a
		}
		pillarRecords, err = c.seedDefaultContentPillarsForSet(ctx, orgID, set.ID, auditActor)
		if err != nil {
			return nil, err
		}
	}
	activePillars := make([]ContentPillarRecord, 0, len(pillarRecords))
	for _, p := range pillarRecords {
		if p.Active {
			activePillars = append(activePillars, p)
		}
	}
	if len(activePillars) == 0 {
		activePillars = pillarRecords
	}

	since := now.AddDate(0, 0, -7)
	signals := []proofSignal{}

	// 1. Gather recent workspace releases
	if cfg.IncludeReleases {
		releases, relErr := c.client.Release.Query().Where(
			release.OrganizationID(orgID),
			release.StatusNEQ(release.StatusARCHIVED),
			release.CreatedAtGTE(since),
		).Order(ent.Desc(release.FieldCreatedAt)).Limit(5).All(ctx)
		if relErr == nil {
			for _, rel := range releases {
				detail := strings.TrimSpace(rel.BenefitStatement)
				if rel.Description != nil && strings.TrimSpace(*rel.Description) != "" {
					detail = detail + "\n\n" + truncateRunes(strings.TrimSpace(*rel.Description), 320)
				}
				signals = append(signals, proofSignal{
					Kind:       "release",
					Title:      rel.Title,
					Detail:     detail,
					AssetIDs:   rel.ScreenshotAssetIds,
					SourceNote: "Shipped release: " + rel.Title,
				})
			}
		}
	}

	// 2. Gather recent merged GitHub PRs from SourceChange
	if cfg.IncludeGithubPRs {
		changes, prErr := c.client.SourceChange.Query().Where(
			sourcechange.OrganizationID(orgID),
			sourcechange.MergedAtGTE(since),
		).Order(ent.Desc(sourcechange.FieldMergedAt)).Limit(5).All(ctx)
		if prErr == nil {
			for _, ch := range changes {
				title := strings.TrimSpace(ch.Title)
				if title == "" {
					continue
				}
				detail := strings.TrimSpace(ch.Body)
				if detail == "" {
					detail = fmt.Sprintf("Merged PR #%d (%s)", ch.Number, ch.URL)
				} else {
					detail = truncateRunes(detail, 360)
				}
				signals = append(signals, proofSignal{
					Kind:       "github_pr",
					Title:      title,
					Detail:     detail,
					SourceNote: fmt.Sprintf("Merged PR #%d", ch.Number),
				})
			}
		}
	}

	// 3. Gather recent unredacted voice notes owned ONLY by the triggering session actor (preserves VoiceNote privacy)
	if cfg.IncludeVoiceNotes && allowVoiceNotes && draftActor.IsSession() {
		notes, noteErr := c.client.VoiceNote.Query().Where(
			voicenote.OrganizationID(orgID),
			voicenote.OwnerUserID(draftActor.UserID),
			voicenote.DeletedAtIsNil(),
			voicenote.ReceivedAtGTE(since),
		).Order(ent.Desc(voicenote.FieldReceivedAt)).Limit(4).All(ctx)
		if noteErr == nil && len(notes) > 0 {
			revIDs := make([]string, 0, len(notes))
			for _, note := range notes {
				if note.CurrentTranscriptRevisionID != nil {
					revIDs = append(revIDs, *note.CurrentTranscriptRevisionID)
				}
			}
			revTextByID := make(map[string]string, len(revIDs))
			if len(revIDs) > 0 {
				revs, revErr := c.client.VoiceTranscriptRevision.Query().Where(
					voicetranscriptrevision.IDIn(revIDs...),
					voicetranscriptrevision.OrganizationID(orgID),
					voicetranscriptrevision.RedactedAtIsNil(),
				).Select(voicetranscriptrevision.FieldID, voicetranscriptrevision.FieldText).All(ctx)
				if revErr == nil {
					for _, rev := range revs {
						revTextByID[rev.ID] = rev.Text
					}
				}
			}
			for _, note := range notes {
				if note.CurrentTranscriptRevisionID == nil {
					continue
				}
				text := strings.TrimSpace(revTextByID[*note.CurrentTranscriptRevisionID])
				if text == "" {
					continue
				}
				title := strings.TrimSpace(note.Title)
				if title == "" {
					title = "Founder voice takeaway"
				}
				signals = append(signals, proofSignal{
					Kind:       "voice_note",
					Title:      title,
					Detail:     truncateRunes(text, 420),
					SourceNote: "Voice note: " + title,
				})
			}
		}
	}

	// 4. Gather recent workspace screenshots / visual assets for proof-backed posts
	recentAssets, assetErr := c.client.Asset.Query().Where(
		asset.OrganizationID(orgID),
		asset.CreatedAtGTE(since),
	).Order(ent.Desc(asset.FieldCreatedAt)).Limit(4).All(ctx)
	if assetErr == nil {
		for _, a := range recentAssets {
			if len(signals) >= cfg.PostsPerWeek {
				break
			}
			label := ""
			if a.AltText != nil {
				label = strings.TrimSpace(*a.AltText)
			}
			if label == "" {
				parts := strings.Split(strings.TrimSpace(a.ObjectKey), "/")
				label = strings.TrimSpace(parts[len(parts)-1])
			}
			if label == "" {
				label = "Product visual"
			}
			signals = append(signals, proofSignal{
				Kind:       "visual",
				Title:      "Behind the visual: " + label,
				Detail:     "Walk through the design and engineering decision behind this week's visual export.",
				AssetIDs:   []string{a.ID},
				SourceNote: "Workspace visual: " + label,
			})
		}
	}

	// Honor cfg.Channels when selecting active target connections in this social set.
	var targetConnIDs []string
	if len(cfg.Channels) > 0 {
		conns, connErr := c.client.ChannelConnection.Query().Where(
			channelconnection.OrganizationID(orgID),
			channelconnection.SocialSetID(set.ID),
			channelconnection.StatusEQ(channelconnection.StatusACTIVE),
		).All(ctx)
		if connErr == nil {
			for _, conn := range conns {
				ch := draftPlatformChannels[socialplatform.Canonical(conn.Platform)]
				if ch != "" && slices.Contains(cfg.Channels, ch) {
					targetConnIDs = append(targetConnIDs, conn.ID)
				}
			}
		}
	}

	targetCount := cfg.PostsPerWeek
	if targetCount < 3 {
		targetCount = 3
	}
	if targetCount > 5 {
		targetCount = 5
	}

	// Build review-ready drafts (ALWAYS status=draft, NEVER auto-scheduled or auto-approved).
	draftIDs := make([]string, 0, targetCount)
	pillarBreakdown := map[string]int{}
	var lastCreateErr error
	for i := 0; i < targetCount; i++ {
		pillar := activePillars[i%len(activePillars)]
		var draftTitle, draftBody string
		var assetIDs []string
		if i < len(signals) {
			sig := signals[i]
			draftTitle = truncateRunes(fmt.Sprintf("[%s] %s", pillar.Name, sig.Title), 80)
			draftBody = fmt.Sprintf("%s\n\n%s\n\n— Grounded in: %s (Pillar: %s)", sig.Title, sig.Detail, sig.SourceNote, pillar.Name)
			assetIDs = sig.AssetIDs
		} else {
			angle := pillar.Description
			if len(pillar.ExampleAngles) > 0 {
				angle = pillar.ExampleAngles[i%len(pillar.ExampleAngles)]
			}
			draftTitle = truncateRunes(fmt.Sprintf("[%s] %s", pillar.Name, angle), 80)
			draftBody = fmt.Sprintf("Draft prompt (%s): %s\n\nAdd one concrete metric, code diff, or screenshot from your week before queuing.", pillar.Name, angle)
		}
		blocks := []any{
			map[string]any{"type": "p", "children": []any{map[string]any{"text": draftBody}}},
		}
		draftTx, txErr := c.client.Tx(ctx)
		if txErr != nil {
			lastCreateErr = txErr
			continue
		}
		input := ContentDraftInput{
			Title:       draftTitle,
			Body:        blocks,
			PlainText:   draftBody,
			SocialSetID: set.ID,
			AssetIDs:    assetIDs,
		}
		if len(targetConnIDs) > 0 {
			input.ChannelConnectionIDs = targetConnIDs
		}
		created, createErr := c.createContentDraft(ctx, draftTx, draftActor, input)
		if createErr != nil {
			_ = draftTx.Rollback()
			lastCreateErr = createErr
			continue
		}
		if commitErr := draftTx.Commit(); commitErr != nil {
			lastCreateErr = commitErr
			continue
		}
		pillarBreakdown[pillar.Name]++
		draftIDs = append(draftIDs, created.ID)
	}

	if len(draftIDs) == 0 {
		errMsg := "Could not create any drafts for this weekly digest."
		if lastCreateErr != nil {
			errMsg = truncateRunes(lastCreateErr.Error(), 300)
		}
		savedRun, saveErr := c.client.WeeklyDigestRun.UpdateOneID(runID).
			SetStatus(weeklydigestrun.StatusFAILED).
			SetSignalCount(len(signals)).
			SetDraftIds([]string{}).
			SetPillarBreakdown(map[string]int{}).
			SetSummary("Weekly proof digest failed to generate drafts.").
			SetErrorMessage(errMsg).
			Save(ctx)
		if saveErr != nil {
			return nil, saveErr
		}
		runFinalized = true
		if lastCreateErr != nil {
			return nil, lastCreateErr
		}
		rec := digestRunRecord(savedRun)
		return &rec, nil
	}

	// Preserve any previously created draft IDs when forced regeneration runs so nothing is orphaned.
	if existingRun != nil && len(existingRun.DraftIds) > 0 {
		merged := make([]string, 0, len(existingRun.DraftIds)+len(draftIDs))
		for _, id := range existingRun.DraftIds {
			if !slices.Contains(merged, id) {
				merged = append(merged, id)
			}
		}
		for _, id := range draftIDs {
			if !slices.Contains(merged, id) {
				merged = append(merged, id)
			}
		}
		draftIDs = merged
	}

	summary := fmt.Sprintf("Prepared %d review-ready drafts from %d signals across %d content pillars for week %d (%d).",
		len(draftIDs), len(signals), len(pillarBreakdown), isoWeek, isoYear)

	savedRun, err := c.client.WeeklyDigestRun.UpdateOneID(runID).
		SetStatus(weeklydigestrun.StatusREADY_FOR_REVIEW).
		SetSignalCount(len(signals)).
		SetDraftIds(draftIDs).
		SetPillarBreakdown(pillarBreakdown).
		SetSummary(summary).
		ClearErrorMessage().
		Save(ctx)
	if err != nil {
		return nil, err
	}
	runFinalized = true

	// Update config timestamps if a saved config exists.
	_, _ = c.client.WeeklyDigestConfig.Update().Where(
		weeklydigestconfig.OrganizationID(orgID),
		weeklydigestconfig.SocialSetID(set.ID),
	).SetLastRunAt(now).SetNextRunAt(computeNextWeeklyRun(now, cfg.DayOfWeek, cfg.LocalTime, cfg.TimeZone)).Save(ctx)

	rec := digestRunRecord(savedRun)
	return &rec, nil
}

// RunDueWeeklyDigests sweeps enabled, unpaused weekly digest configurations whose
// nextRunAt <= now in oldest-due-first order. It generates real review-ready drafts
// (omitting user-private voice notes) and never publishes or approves anything.
func (c *Configuration) RunDueWeeklyDigests(ctx context.Context) (int, error) {
	ctx = withSystemViewer(ctx, "worker:weekly-digests")
	now := time.Now().UTC()
	due, err := c.client.WeeklyDigestConfig.Query().Where(
		weeklydigestconfig.Enabled(true),
		weeklydigestconfig.NextRunAtLTE(now),
		weeklydigestconfig.Or(
			weeklydigestconfig.PausedUntilIsNil(),
			weeklydigestconfig.PausedUntilLTE(now),
		),
	).Order(ent.Asc(weeklydigestconfig.FieldNextRunAt)).Limit(25).All(ctx)
	if err != nil {
		return 0, err
	}
	if len(due) == 0 {
		return 0, nil
	}
	orgIDs := make([]string, 0, len(due))
	seenOrg := make(map[string]struct{}, len(due))
	setIDs := make([]string, 0, len(due))
	seenSet := make(map[string]struct{}, len(due))
	for _, cfgRow := range due {
		if _, ok := seenOrg[cfgRow.OrganizationID]; !ok {
			seenOrg[cfgRow.OrganizationID] = struct{}{}
			orgIDs = append(orgIDs, cfgRow.OrganizationID)
		}
		if _, ok := seenSet[cfgRow.SocialSetID]; !ok {
			seenSet[cfgRow.SocialSetID] = struct{}{}
			setIDs = append(setIDs, cfgRow.SocialSetID)
		}
	}
	deletingOrgIDs, delErr := c.client.WorkspaceDeletion.Query().Where(
		workspacedeletion.OrganizationIDIn(orgIDs...),
		workspacedeletion.StatusNEQ(workspacedeletion.StatusCANCELLED),
	).Select(workspacedeletion.FieldOrganizationID).Strings(ctx)
	if delErr != nil {
		return 0, delErr
	}
	deletingOrgs := make(map[string]bool, len(deletingOrgIDs))
	for _, orgID := range deletingOrgIDs {
		deletingOrgs[orgID] = true
	}
	socialSets, setErr := c.client.SocialSet.Query().Where(
		socialset.IDIn(setIDs...),
		socialset.DeletedAtIsNil(),
	).All(ctx)
	if setErr != nil {
		return 0, setErr
	}
	setByKey := make(map[string]*ent.SocialSet, len(socialSets))
	for _, s := range socialSets {
		setByKey[s.OrganizationID+":"+s.ID] = s
	}
	var disableIDs []string
	type runnableDigest struct {
		cfg *ent.WeeklyDigestConfig
		set *ent.SocialSet
	}
	runnable := make([]runnableDigest, 0, len(due))
	for _, cfgRow := range due {
		if deletingOrgs[cfgRow.OrganizationID] {
			disableIDs = append(disableIDs, cfgRow.ID)
			continue
		}
		set := setByKey[cfgRow.OrganizationID+":"+cfgRow.SocialSetID]
		if set == nil {
			// Self-heal stale configs for soft-deleted sets so they never starve the queue.
			disableIDs = append(disableIDs, cfgRow.ID)
			continue
		}
		runnable = append(runnable, runnableDigest{cfg: cfgRow, set: set})
	}
	if len(disableIDs) > 0 {
		_, _ = c.client.WeeklyDigestConfig.Update().
			Where(weeklydigestconfig.IDIn(disableIDs...)).
			SetEnabled(false).ClearNextRunAt().Save(ctx)
	}
	processed := 0
	for _, item := range runnable {
		cfgRow := item.cfg
		set := item.set
		next := computeNextWeeklyRun(now, cfgRow.DayOfWeek, cfgRow.LocalTime, cfgRow.TimeZone)
		// Advance nextRunAt first so one failing org does not spin tightly on every sweep.
		if _, updErr := c.client.WeeklyDigestConfig.UpdateOneID(cfgRow.ID).SetLastRunAt(now).SetNextRunAt(next).Save(ctx); updErr != nil {
			slog.WarnContext(ctx, "weekly digest nextRunAt advance failed", "configId", cfgRow.ID, "error", updErr)
			continue
		}
		bgActor := Actor{OrganizationID: cfgRow.OrganizationID, Kind: "service"}
		if set.Visibility == socialset.VisibilityPRIVATE {
			if set.OwnerUserID == nil || *set.OwnerUserID == "" {
				continue
			}
			bgActor = Actor{OrganizationID: cfgRow.OrganizationID, UserID: *set.OwnerUserID, Kind: "session"}
		}
		rec := digestConfigRecord(cfgRow)
		// Never include user-private VoiceNotes in automated background digest runs.
		if _, runErr := c.generateWeeklyProofDigest(ctx, cfgRow.OrganizationID, set, &rec, bgActor, false, false); runErr != nil {
			slog.WarnContext(ctx, "scheduled weekly digest generation failed", "configId", cfgRow.ID, "error", runErr)
			continue
		}
		processed++
	}
	return processed, nil
}

type voiceScoredPost struct {
	text  string
	score float64
}

// ExtractVoiceDNA analyzes up to 30 real published posts and writing samples for a
// social set (prioritizing highest engagement) to build a measurable VoiceDNA profile.
func (c *Configuration) ExtractVoiceDNA(ctx context.Context, actor Actor, setID string, apply bool) (*VoiceDNAExtractionResult, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeWriting(ctx, actor); err != nil {
		return nil, err
	}
	set, err := visibleSocialSet(ctx, c.client, actor, setID)
	if err != nil {
		return nil, err
	}
	candidates := []voiceScoredPost{}

	// 1. Imported AnalyticsPosts with latest engagement snapshot scores via LATERAL join
	connIDs, err := c.client.ChannelConnection.Query().Where(
		channelconnection.OrganizationID(actor.OrganizationID),
		channelconnection.SocialSetID(set.ID),
	).IDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(connIDs) > 0 {
		aposts, err := c.client.AnalyticsPost.Query().Where(
			analyticspost.OrganizationID(actor.OrganizationID),
			analyticspost.ConnectionIDIn(connIDs...),
			analyticspost.IsReply(false),
		).Order(ent.Desc(analyticspost.FieldPublishedAt)).Limit(40).All(ctx)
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
				txt := strings.TrimSpace(ap.Excerpt)
				if utf8.RuneCountInString(txt) < 20 {
					continue
				}
				candidates = append(candidates, voiceScoredPost{
					text:  txt,
					score: postScore(latest[ap.ConnectionID+":"+ap.RemoteID]),
				})
			}
		}
	}

	// 2. Published ScheduledPosts for this set
	sposts, err := c.client.ScheduledPost.Query().Where(
		scheduledpost.OrganizationID(actor.OrganizationID),
		scheduledpost.SocialSetID(set.ID),
		scheduledpost.StatusEQ(scheduledpost.StatusPUBLISHED),
	).Order(ent.Desc(scheduledpost.FieldPublishedAt)).Limit(30).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, sp := range sposts {
		txt := strings.TrimSpace(sp.Caption)
		if utf8.RuneCountInString(txt) < 20 {
			continue
		}
		candidates = append(candidates, voiceScoredPost{text: txt, score: postScore(sp.Metrics)})
	}

	// 3. Existing writing samples
	existingSamples, err := c.client.SocialSetWritingSample.Query().Where(
		socialsetwritingsample.OrganizationID(actor.OrganizationID),
		socialsetwritingsample.SocialSetID(set.ID),
	).Order(ent.Desc(socialsetwritingsample.FieldCreatedAt)).Limit(20).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range existingSamples {
		txt := strings.TrimSpace(s.Text)
		if utf8.RuneCountInString(txt) >= 15 {
			candidates = append(candidates, voiceScoredPost{text: txt, score: 1})
		}
	}

	// Deduplicate and rank by performance score descending.
	seen := map[string]bool{}
	ranked := make([]voiceScoredPost, 0, len(candidates))
	for _, cand := range candidates {
		key := strings.ToLower(cand.text)
		if seen[key] {
			continue
		}
		seen[key] = true
		ranked = append(ranked, cand)
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	if len(ranked) > 30 {
		ranked = ranked[:30]
	}

	dna := computeVoiceDNA(ranked)
	topSamples := []string{}
	for i := 0; i < len(ranked) && i < 5; i++ {
		topSamples = append(topSamples, truncateRunes(ranked[i].text, 1200))
	}
	result := &VoiceDNAExtractionResult{
		VoiceDNA:    dna,
		SampleCount: len(ranked),
		TopSamples:  topSamples,
	}

	if apply && len(ranked) > 0 {
		tx, err := c.client.Tx(ctx)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		if err := lockSocialSet(ctx, tx, actor.OrganizationID, set.ID); err != nil {
			return nil, err
		}
		freshSet, err := visibleSocialSet(ctx, tx.Client(), actor, set.ID)
		if err != nil {
			return nil, err
		}
		assistant := freshSet.WritingAssistant
		assistant.StyleGuide.VoiceDNA = &dna
		if _, err := tx.SocialSet.UpdateOneID(freshSet.ID).SetWritingAssistant(assistant).AddVersion(1).Save(ctx); err != nil {
			return nil, err
		}
		freshSamples, err := tx.SocialSetWritingSample.Query().Where(
			socialsetwritingsample.OrganizationID(actor.OrganizationID),
			socialsetwritingsample.SocialSetID(freshSet.ID),
		).All(ctx)
		if err != nil {
			return nil, err
		}
		currentCount := len(freshSamples)
		existingTexts := map[string]bool{}
		for _, s := range freshSamples {
			existingTexts[strings.ToLower(strings.TrimSpace(s.Text))] = true
		}
		added := 0
		for _, sample := range topSamples {
			if currentCount >= writingSampleLimit {
				break
			}
			if existingTexts[strings.ToLower(strings.TrimSpace(sample))] {
				continue
			}
			if _, err := tx.SocialSetWritingSample.Create().
				SetID(cuid.New()).
				SetOrganizationID(actor.OrganizationID).
				SetSocialSetID(freshSet.ID).
				SetText(truncateRunes(sample, writingSampleTextLimit)).
				SetSource(socialsetwritingsample.SourceManual).
				SetCreatedByUserID(actor.UserID).
				Save(ctx); err != nil {
				return nil, err
			}
			existingTexts[strings.ToLower(strings.TrimSpace(sample))] = true
			currentCount++
			added++
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		result.SavedToSet = true
		result.SamplesAdded = added
	}
	return result, nil
}

func computeVoiceDNA(posts []voiceScoredPost) schema.VoiceDNA {
	if len(posts) == 0 {
		return schema.VoiceDNA{
			MedianWords:      45,
			PunctuationStyle: "Direct sentences; minimal exclamation marks",
			PerspectiveRatio: "First-person builder voice",
			RhetoricalFrames: []string{"Problem -> concrete proof -> lesson"},
			NeverSays:        []string{"delve", "game-changer", "in today's fast-paced world"},
		}
	}
	wordCounts := make([]int, 0, len(posts))
	exclamations, questions, emDashes, bulletPosts, codeOrNumbers := 0, 0, 0, 0, 0
	iCount, weCount, youCount := 0, 0, 0
	for _, p := range posts {
		words := strings.Fields(p.text)
		wordCounts = append(wordCounts, len(words))
		exclamations += strings.Count(p.text, "!")
		questions += strings.Count(p.text, "?")
		emDashes += strings.Count(p.text, "—") + strings.Count(p.text, " -- ")
		if strings.Contains(p.text, "\n- ") || strings.Contains(p.text, "\n• ") || strings.Contains(p.text, "\n1.") {
			bulletPosts++
		}
		if strings.ContainsAny(p.text, "0123456789") || strings.Contains(p.text, "`") {
			codeOrNumbers++
		}
		for _, w := range words {
			lw := strings.ToLower(strings.Trim(w, ".,!?:;\"'()"))
			switch lw {
			case "i", "i'm", "i've", "my", "me":
				iCount++
			case "we", "we're", "we've", "our", "us":
				weCount++
			case "you", "you're", "your":
				youCount++
			}
		}
	}
	sort.Ints(wordCounts)
	median := wordCounts[len(wordCounts)/2]

	punctParts := []string{}
	if exclamations == 0 {
		punctParts = append(punctParts, "avoids exclamation marks")
	} else if float64(exclamations)/float64(len(posts)) < 0.4 {
		punctParts = append(punctParts, "sparing exclamation marks")
	} else {
		punctParts = append(punctParts, "expressive punctuation")
	}
	if emDashes > len(posts)/3 {
		punctParts = append(punctParts, "uses em-dashes for pacing")
	}
	if questions > len(posts)/2 {
		punctParts = append(punctParts, "uses conversational questions")
	}
	if bulletPosts >= len(posts)/3 {
		punctParts = append(punctParts, "uses scannable lists")
	}

	totalPronouns := iCount + weCount + youCount
	perspective := "Balanced technical voice"
	if totalPronouns > 0 {
		iPct := int(math.Round(100 * float64(iCount) / float64(totalPronouns)))
		wePct := int(math.Round(100 * float64(weCount) / float64(totalPronouns)))
		youPct := 100 - iPct - wePct
		if youPct < 0 {
			youPct = 0
		}
		perspective = fmt.Sprintf("I %d%% / We %d%% / You %d%%", iPct, wePct, youPct)
	}

	frames := []string{}
	if codeOrNumbers >= len(posts)/2 {
		frames = append(frames, "Metric- or code-backed specifics")
	}
	if bulletPosts >= len(posts)/3 {
		frames = append(frames, "Hook + concise bullet breakdown")
	}
	if median <= 55 {
		frames = append(frames, "Punchy short-form observations")
	} else {
		frames = append(frames, "Narrative mini-essays with line breaks")
	}

	return schema.VoiceDNA{
		MedianWords:      median,
		PunctuationStyle: strings.Join(punctParts, "; "),
		PerspectiveRatio: perspective,
		RhetoricalFrames: frames,
		NeverSays:        []string{"delve", "game-changer", "synergy", "unlock your potential"},
	}
}

func swipeItemRecord(row *ent.SwipeItem) SwipeItemRecord {
	tags := row.Tags
	if tags == nil {
		tags = []string{}
	}
	return SwipeItemRecord{
		ID:           row.ID,
		SocialSetID:  row.SocialSetID,
		Title:        row.Title,
		Content:      row.Body,
		SourceURL:    row.SourceURL,
		AuthorHandle: row.AuthorHandle,
		Platform:     row.SourcePlatform,
		Tags:         tags,
		CreatedAt:    row.CreatedAt,
	}
}

// ListSwipeItems returns the workspace's saved inspiration / swipe items,
// excluding items attached to private social sets the actor cannot view.
func (c *Configuration) ListSwipeItems(ctx context.Context, actor Actor, socialSetID string, limit int) ([]SwipeItemRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := c.client.SwipeItem.Query().Where(swipeitem.OrganizationID(actor.OrganizationID))
	if socialSetID != "" {
		if _, err := visibleSocialSet(ctx, c.client, actor, socialSetID); err != nil {
			return nil, err
		}
		q = q.Where(swipeitem.Or(swipeitem.SocialSetID(socialSetID), swipeitem.SocialSetIDIsNil()))
	} else {
		hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
		if err != nil {
			return nil, err
		}
		if len(hidden) > 0 {
			q = q.Where(swipeitem.Or(swipeitem.SocialSetIDIsNil(), swipeitem.SocialSetIDNotIn(hidden...)))
		}
	}
	rows, err := q.Order(ent.Desc(swipeitem.FieldCreatedAt)).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SwipeItemRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, swipeItemRecord(row))
	}
	return out, nil
}

// CreateSwipeItem saves a quote, hook, or bookmarked post to the workspace Swipe File.
func (c *Configuration) CreateSwipeItem(ctx context.Context, actor Actor, input SwipeItemInput) (*SwipeItemRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	content, err := trimText(input.Content, 5000, "swipe content")
	if err != nil || content == "" {
		return nil, invalid("Add content to save to the swipe file.")
	}
	title, err := trimText(input.Title, 140, "swipe title")
	if err != nil {
		return nil, err
	}
	if title == "" {
		firstLine, _, _ := strings.Cut(content, "\n")
		title = truncateRunes(strings.TrimSpace(firstLine), 80)
	}
	tags, err := trimList(input.Tags, 10, 40, "tag")
	if err != nil {
		return nil, err
	}
	var setID *string
	if input.SocialSetID != nil && strings.TrimSpace(*input.SocialSetID) != "" {
		set, err := visibleSocialSet(ctx, c.client, actor, strings.TrimSpace(*input.SocialSetID))
		if err != nil {
			return nil, err
		}
		setID = &set.ID
	}
	var srcURL *string
	if input.SourceURL != nil && strings.TrimSpace(*input.SourceURL) != "" {
		u := strings.TrimSpace(*input.SourceURL)
		if utf8.RuneCountInString(u) > 500 {
			return nil, invalid("Source URL must be an http(s) URL under 500 characters.")
		}
		if _, err := validateHTTPURL(u); err != nil {
			return nil, invalid("Source URL must be an http(s) URL under 500 characters.")
		}
		srcURL = &u
	}
	authorHandle := cleanOptionalText(input.AuthorHandle, 80)
	platform := cleanOptionalText(input.Platform, 40)
	row, err := c.client.SwipeItem.Create().
		SetID(cuid.New()).
		SetOrganizationID(actor.OrganizationID).
		SetNillableSocialSetID(setID).
		SetTitle(title).
		SetBody(content).
		SetNillableSourceURL(srcURL).
		SetNillableAuthorHandle(authorHandle).
		SetNillableSourcePlatform(platform).
		SetTags(tags).
		SetNillableCreatedByUserID(launchUserID(actor)).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	rec := swipeItemRecord(row)
	return &rec, nil
}

// DeleteSwipeItem removes a visible swipe file item scoped to the workspace.
func (c *Configuration) DeleteSwipeItem(ctx context.Context, actor Actor, id string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return err
	}
	hidden, err := hiddenPrivateSocialSetIDs(ctx, c.client, actor)
	if err != nil {
		return err
	}
	del := c.client.SwipeItem.Delete().Where(
		swipeitem.ID(id),
		swipeitem.OrganizationID(actor.OrganizationID),
	)
	if len(hidden) > 0 {
		del = del.Where(swipeitem.Or(swipeitem.SocialSetIDIsNil(), swipeitem.SocialSetIDNotIn(hidden...)))
	}
	deleted, err := del.Exec(ctx)
	if err != nil {
		return err
	}
	if deleted == 0 {
		return notFound("Swipe item not found.")
	}
	return nil
}
