package product

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/predicate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/paging"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

func isVersionedCursorToken(raw string) bool {
	if len(raw) < 3 || raw[0] != 'v' {
		return false
	}
	dot := strings.IndexByte(raw, '.')
	if dot <= 1 {
		return false
	}
	for i := 1; i < dot; i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return false
		}
	}
	return true
}

type AuditLogQuery struct {
	Action           string
	ActorUserID      string
	Cursor           string
	EndDate          *time.Time
	EntityType       string
	IPHash           string
	Limit            int
	Outcome          string
	Search           string
	StartDate        *time.Time
	UserAgentSummary string
}

type AuditLogItem struct {
	ID               string         `json:"id"`
	OrganizationID   string         `json:"organizationId"`
	CreatedAt        time.Time      `json:"createdAt"`
	RequestID        string         `json:"requestId"`
	ActorType        string         `json:"actorType"`
	ActorUserID      *string        `json:"actorUserId"`
	ActorDisplay     *string        `json:"actorDisplay"`
	Action           string         `json:"action"`
	Outcome          string         `json:"outcome"`
	EntityType       string         `json:"entityType"`
	EntityID         *string        `json:"entityId"`
	IPHash           *string        `json:"ipHash"`
	UserAgentSummary *string        `json:"userAgentSummary"`
	Metadata         map[string]any `json:"metadata"`
	SearchText       string         `json:"searchText"`
}

type AuditLogPage struct {
	Items      []AuditLogItem `json:"items"`
	NextCursor *string        `json:"nextCursor,omitempty"`
}

func (c *Configuration) ListAuditLogs(ctx context.Context, actor Actor, input AuditLogQuery) (*AuditLogPage, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.Authorize(ctx, actor); err != nil {
		return nil, err
	}
	if input.Limit < 1 || input.Limit > 100 {
		return nil, ErrInvalidInput
	}
	req, err := (paging.PageRequest{
		Limit:        input.Limit,
		DefaultLimit: input.Limit,
		MaxLimit:     100,
		After:        input.Cursor,
		SortField:    auditlog.FieldCreatedAt,
		SortDir:      paging.Desc,
	}).Normalize()
	if err != nil {
		return nil, ErrInvalidInput
	}
	codec := paging.DefaultCodecFromEnv()
	conditions := []predicate.AuditLog{auditlog.OrganizationID(actor.OrganizationID)}
	if input.Action != "" {
		conditions = append(conditions, auditlog.Action(input.Action))
	}
	if input.ActorUserID != "" {
		conditions = append(conditions, auditlog.ActorUserID(input.ActorUserID))
	}
	if input.EndDate != nil {
		conditions = append(conditions, auditlog.CreatedAtLTE(*input.EndDate))
	}
	if input.EntityType != "" {
		conditions = append(conditions, auditlog.EntityType(input.EntityType))
	}
	if input.Outcome != "" {
		conditions = append(conditions, auditlog.OutcomeEQ(auditlog.Outcome(input.Outcome)))
	}
	if input.Search != "" {
		conditions = append(conditions, auditlog.SearchTextContainsFold(input.Search))
	}
	if input.StartDate != nil {
		conditions = append(conditions, auditlog.CreatedAtGTE(*input.StartDate))
	}
	if input.Cursor != "" {
		cursor, err := codec.DecodeOrResolve(input.Cursor, auditlog.FieldCreatedAt, paging.Desc, func(id string) (paging.CursorKey, error) {
			row, err := c.client.AuditLog.Query().
				Where(auditlog.ID(id), auditlog.OrganizationID(actor.OrganizationID)).
				Select(auditlog.FieldID, auditlog.FieldCreatedAt).
				Only(ctx)
			if ent.IsNotFound(err) {
				return paging.CursorKey{}, publishing.ErrNotFound
			}
			if err != nil {
				return paging.CursorKey{}, err
			}
			return paging.NewTimeKey(row.CreatedAt, row.ID), nil
		})
		if err != nil {
			if errors.Is(err, paging.ErrInvalidCursor) {
				return nil, ErrInvalidInput
			}
			return nil, err
		}
		conditions = append(conditions, paging.KeysetPredicate(auditlog.FieldCreatedAt, auditlog.FieldID, paging.Desc, cursor.Key, false))
	}
	rows, err := c.client.AuditLog.Query().Where(conditions...).
		Order(paging.OrderBy(auditlog.FieldCreatedAt, auditlog.FieldID, paging.Desc, false)).
		Limit(req.FetchLimit()).All(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := paging.BuildPage(codec, req, rows, func(row *ent.AuditLog) paging.CursorKey {
		return paging.NewTimeKey(row.CreatedAt, row.ID)
	}, nil)
	if err != nil {
		return nil, err
	}
	page := &AuditLogPage{
		Items:      make([]AuditLogItem, 0, len(paged.Items)),
		NextCursor: paged.NextCursor,
	}
	for _, row := range paged.Items {
		page.Items = append(page.Items, AuditLogItem{
			ID: row.ID, OrganizationID: row.OrganizationID, CreatedAt: row.CreatedAt,
			RequestID: row.RequestID, ActorType: string(row.ActorType), ActorUserID: row.ActorUserID,
			ActorDisplay: row.ActorDisplay, Action: row.Action, Outcome: string(row.Outcome),
			EntityType: row.EntityType, EntityID: row.EntityID, IPHash: row.IPHash,
			UserAgentSummary: row.UserAgentSummary, Metadata: row.Metadata, SearchText: row.SearchText,
		})
	}
	person, err := c.client.User.Get(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	if err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		return publishing.AppendAudit(ctx, tx, publishing.AuditInput{
			Action: "audit.log_read", Actor: publishing.Actor{Display: person.Email, RequestID: actor.RequestID, Type: "USER", UserID: actor.UserID},
			EntityType: "audit_log", IPHash: input.IPHash, Metadata: map[string]any{"resultCount": len(page.Items)},
			Organization: actor.OrganizationID, Outcome: auditlog.OutcomeSUCCEEDED, UserAgentSummary: input.UserAgentSummary,
		})
	}); err != nil {
		return nil, err
	}
	return page, nil
}
