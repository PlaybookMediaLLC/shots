package product

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/assistantthread"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/paging"
)

const (
	assistantThreadsKept       = 30
	assistantThreadEntries     = 200
	assistantThreadEntriesSize = 200_000
	assistantThreadTitleMax    = 120
)

// AssistantThreadRecord is one saved thread; a list leaves Entries out.
type AssistantThreadRecord struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Entries   json.RawMessage `json:"entries,omitempty"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

// SaveAssistantThreadInput replaces a thread's title and entries.
type SaveAssistantThreadInput struct {
	Title   string          `json:"title"`
	Entries json.RawMessage `json:"entries"`
}

func assistantThreadRecord(row *ent.AssistantThread, entries bool) AssistantThreadRecord {
	record := AssistantThreadRecord{ID: row.ID, Title: row.Title, UpdatedAt: row.UpdatedAt}
	if entries {
		record.Entries = row.Entries
	}
	return record
}

// ownThreads scopes every query to the signed-in person in this workspace.
func (c *Configuration) ownThreads(actor Actor) *ent.AssistantThreadQuery {
	return c.client.AssistantThread.Query().Where(
		assistantthread.OrganizationID(actor.OrganizationID),
		assistantthread.UserID(actor.UserID),
	)
}

// ListAssistantThreads returns the person's threads, newest first.
func (c *Configuration) ListAssistantThreads(ctx context.Context, actor Actor) ([]AssistantThreadRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizePerson(ctx, actor); err != nil {
		return nil, err
	}
	// The entries stay in the database: a list shows titles only.
	rows, err := c.ownThreads(actor).
		Order(paging.OrderBy(assistantthread.FieldUpdatedAt, assistantthread.FieldID, paging.Desc, false)).
		Limit(assistantThreadsKept).
		Select(assistantthread.FieldID, assistantthread.FieldTitle, assistantthread.FieldUpdatedAt).
		All(ctx)
	if err != nil {
		return nil, err
	}
	records := make([]AssistantThreadRecord, 0, len(rows))
	for _, row := range rows {
		records = append(records, assistantThreadRecord(row, false))
	}
	return records, nil
}

// GetAssistantThread returns one of the person's threads with its entries.
func (c *Configuration) GetAssistantThread(ctx context.Context, actor Actor, id string) (*AssistantThreadRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizePerson(ctx, actor); err != nil {
		return nil, err
	}
	row, err := c.ownThreads(actor).Where(assistantthread.ID(id)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, launchNotFound("Thread")
	}
	if err != nil {
		return nil, err
	}
	record := assistantThreadRecord(row, true)
	return &record, nil
}

// SaveAssistantThread creates or replaces one of the person's threads, and
// drops the oldest beyond the number kept. Another person's id is not found.
func (c *Configuration) SaveAssistantThread(ctx context.Context, actor Actor, id string, input SaveAssistantThreadInput) (*AssistantThreadRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizePerson(ctx, actor); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(input.Title)
	var entries []map[string]any
	if title == "" || utf8.RuneCountInString(title) > assistantThreadTitleMax ||
		len(input.Entries) > assistantThreadEntriesSize ||
		json.Unmarshal(input.Entries, &entries) != nil ||
		len(entries) == 0 || len(entries) > assistantThreadEntries {
		return nil, ErrInvalidInput
	}
	title = strings.TrimSpace(redactSecretText(title))
	if title == "" {
		return nil, ErrInvalidInput
	}
	if utf8.RuneCountInString(title) > assistantThreadTitleMax {
		title = string([]rune(title)[:assistantThreadTitleMax])
	}
	redactedEntries := make([]any, len(entries))
	for i, entry := range entries {
		redactedEntries[i] = redactLaunchValue(entry)
	}
	sanitizedEntries, err := json.Marshal(redactedEntries)
	if err != nil {
		return nil, ErrInvalidInput
	}
	row, err := c.client.AssistantThread.UpdateOneID(id).Where(
		assistantthread.OrganizationID(actor.OrganizationID),
		assistantthread.UserID(actor.UserID),
	).SetTitle(title).SetEntries(sanitizedEntries).Save(ctx)
	if ent.IsNotFound(err) {
		row, err = c.client.AssistantThread.Create().SetID(id).SetOrganizationID(actor.OrganizationID).
			SetUserID(actor.UserID).SetTitle(title).SetEntries(sanitizedEntries).Save(ctx)
		// The id is taken by a thread this person cannot see.
		if ent.IsConstraintError(err) {
			return nil, launchNotFound("Thread")
		}
		if err != nil {
			return nil, err
		}
		if _, err := c.client.AssistantThread.Delete().Where(
			assistantthread.OrganizationID(actor.OrganizationID),
			assistantthread.UserID(actor.UserID),
			func(s *entsql.Selector) {
				sub := entsql.Select(assistantthread.FieldID).
					From(entsql.Table(assistantthread.Table)).
					Where(entsql.And(
						entsql.EQ(assistantthread.FieldOrganizationID, actor.OrganizationID),
						entsql.EQ(assistantthread.FieldUserID, actor.UserID),
					)).
					OrderBy(entsql.Desc(assistantthread.FieldUpdatedAt), entsql.Desc(assistantthread.FieldID)).
					Limit(assistantThreadsKept)
				s.Where(entsql.NotIn(s.C(assistantthread.FieldID), sub))
			},
		).Exec(ctx); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	record := assistantThreadRecord(row, true)
	return &record, nil
}

// DeleteAssistantThread removes one of the person's threads.
func (c *Configuration) DeleteAssistantThread(ctx context.Context, actor Actor, id string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizePerson(ctx, actor); err != nil {
		return err
	}
	deleted, err := c.client.AssistantThread.Delete().Where(
		assistantthread.ID(id),
		assistantthread.OrganizationID(actor.OrganizationID),
		assistantthread.UserID(actor.UserID),
	).Exec(ctx)
	if err == nil && deleted == 0 {
		return launchNotFound("Thread")
	}
	return err
}
