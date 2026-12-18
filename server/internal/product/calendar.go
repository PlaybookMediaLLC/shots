package product

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/calendarmutation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

// CalendarPlacement names the exact content and calendar revisions being moved.
type CalendarPlacement struct {
	DraftID         string     `json:"draftId"`
	Version         int        `json:"version"`
	CalendarVersion int        `json:"calendarVersion"`
	PostID          string     `json:"postId,omitempty"`
	At              *time.Time `json:"at"`
	TimeZone        string     `json:"timeZone"`
}

// CalendarCommand changes one placement or swaps two compatible placements atomically.
type CalendarCommand struct {
	Key    string              `json:"key"`
	Action string              `json:"action"`
	Items  []CalendarPlacement `json:"items"`
}

// CalendarResult is durable even when a workflow wakeup fails. The existing dispatcher
// recovers scheduled rows; cancelled rows cannot be claimed. Undo is another CAS command.
type CalendarResult struct {
	Drafts    []ContentDraftRecord `json:"drafts"`
	Posts     []ContentDraftPost   `json:"posts"`
	Undo      []CalendarPlacement  `json:"undo"`
	Cancelled []string             `json:"-"`
	Scheduled []*ent.ScheduledPost `json:"-"`
}

// Receipt keys are scoped to the authenticated principal, never globally reserved by client input.
func calendarReceiptID(actor Actor, key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(actor.OrganizationID+"\x00"+actor.UserID+"\x00"+key)))
}

// beginDraftCreation shares the calendar receipt ledger so a lost creation response
// can be retried without making another draft. Visibility is rechecked on replay.
func beginDraftCreation(ctx context.Context, tx *ent.Tx, actor Actor, input ContentDraftInput) (*ContentDraftRecord, string, error) {
	if input.RequestKey == "" {
		return nil, "", nil
	}
	if !contentDraftRefPattern.MatchString(input.RequestKey) {
		return nil, "", invalid("Invalid creation request key.")
	}
	raw, _ := json.Marshal(input)
	hash := fmt.Sprintf("create:%x", sha256.Sum256(raw))
	if _, err := tx.PlatformExec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "calendar:"+actor.OrganizationID+":"+input.RequestKey); err != nil {
		return nil, "", err
	}
	receipt, err := tx.CalendarMutation.Query().Where(calendarmutation.ID(calendarReceiptID(actor, input.RequestKey)), calendarmutation.OrganizationID(actor.OrganizationID), calendarmutation.ActorID(actor.UserID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, hash, nil
	}
	if err != nil {
		return nil, "", err
	}
	if receipt.InputHash != hash {
		return nil, "", conflict("This request key was already used for different content.")
	}
	id, _ := receipt.Result["draftId"].(string)
	row, err := visibleContentDraft(ctx, tx.Client(), actor, id)
	if err != nil {
		return nil, "", err
	}
	result := contentDraftRecord(row)
	return &result, hash, nil
}

// beginDraftReuse protects published-content reuse against lost responses.
func beginDraftReuse(ctx context.Context, tx *ent.Tx, actor Actor, source, key string) (*ContentDraftCopyResult, string, error) {
	if key == "" {
		return nil, "", nil
	}
	if !contentDraftRefPattern.MatchString(key) {
		return nil, "", invalid("Invalid reuse request key.")
	}
	hash := fmt.Sprintf("duplicate:%x", sha256.Sum256([]byte(source)))
	if _, err := tx.PlatformExec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "calendar:"+actor.OrganizationID+":"+key); err != nil {
		return nil, "", err
	}
	receipt, err := tx.CalendarMutation.Query().Where(calendarmutation.ID(calendarReceiptID(actor, key)), calendarmutation.OrganizationID(actor.OrganizationID), calendarmutation.ActorID(actor.UserID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, hash, nil
	}
	if err != nil {
		return nil, "", err
	}
	if receipt.InputHash != hash {
		return nil, "", conflict("This reuse request key was already used for different content.")
	}
	var result ContentDraftCopyResult
	data, _ := json.Marshal(receipt.Result)
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, "", err
	}
	row, err := visibleContentDraft(ctx, tx.Client(), actor, result.Draft.ID)
	if err != nil {
		return nil, "", err
	}
	result.Draft = contentDraftRecord(row)
	return &result, hash, nil
}

func hasDraftPublicationCommitment(ctx context.Context, client *ent.Client, id string) (bool, error) {
	return client.ScheduledPost.Query().Where(scheduledpost.ContentDraftID(id), scheduledpost.Or(
		scheduledpost.StatusIn(scheduledpost.StatusSCHEDULED, scheduledpost.StatusPROCESSING, scheduledpost.StatusUNKNOWN_DELIVERY, scheduledpost.StatusPUBLISHED),
		scheduledpost.RemotePostIDNEQ(""),
	)).Exist(ctx)
}

// A draft flag alone is never evidence that a publication commitment disappeared.
func ensureDraftCanPlan(ctx context.Context, client *ent.Client, id string) error {
	committed, err := hasDraftPublicationCommitment(ctx, client, id)
	if err != nil {
		return err
	}
	if committed {
		return conflict("Unschedule active publications or duplicate published content before planning it.")
	}
	return nil
}

func ensurePlanningDestinations(ctx context.Context, client *ent.Client, draft *ent.ContentDraft) error {
	if draft.Kind == contentdraft.KindSubstack {
		// A date is only a reminder for a native handoff.
		return nil
	}
	if len(draft.ChannelConnectionIds) == 0 {
		return conflict("Select a connected destination in the editor before planning.")
	}
	count, err := client.ChannelConnection.Query().Where(channelconnection.IDIn(draft.ChannelConnectionIds...), channelconnection.OrganizationID(draft.OrganizationID), channelconnection.StatusEQ(channelconnection.StatusACTIVE)).Count(ctx)
	if err != nil {
		return err
	}
	if count != len(draft.ChannelConnectionIds) {
		return conflict("A selected account is disconnected. Reconnect it or update the draft's destinations in the editor.")
	}
	return nil
}

// MutateCalendar preserves publication state on movement and rejects stale inverse moves.
func (c *Configuration) MutateCalendar(ctx context.Context, actor Actor, input CalendarCommand) (*CalendarResult, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	if len(input.Items) < 1 || len(input.Items) > 2 || !contentDraftRefPattern.MatchString(input.Key) {
		return nil, invalid("A calendar change needs a unique key and one or two placements.")
	}
	if !oneOf(input.Action, "move", "swap", "unschedule", "remove_date") {
		return nil, invalid("Unknown calendar action.")
	}
	if input.Action == "swap" && len(input.Items) != 2 || input.Action != "swap" && len(input.Items) != 1 {
		return nil, invalid("Only a swap changes two placements.")
	}
	needsPublish := input.Action == "unschedule"
	for _, item := range input.Items {
		if item.PostID != "" {
			needsPublish = true
		}
	}
	needsEdit := false
	for _, item := range input.Items {
		if item.PostID == "" {
			needsEdit = true
		}
	}
	if needsEdit {
		if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
			return nil, err
		}
	}
	if needsPublish {
		if err := c.authorizeScheduling(ctx, actor); err != nil {
			return nil, err
		}
	}
	if input.Action == "swap" {
		if err := c.requireWorkspaceFeature(ctx, actor.OrganizationID, advancedSchedulingFeature); err != nil {
			return nil, err
		}
	}
	encoded, _ := json.Marshal(input)
	hash := fmt.Sprintf("%x", sha256.Sum256(encoded))
	var result *CalendarResult
	err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		// Lock the command key before checking replay, including first use.
		if _, err := tx.PlatformExec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "calendar:"+actor.OrganizationID+":"+input.Key); err != nil {
			return err
		}
		receipt, err := tx.CalendarMutation.Query().Where(calendarmutation.ID(calendarReceiptID(actor, input.Key)), calendarmutation.OrganizationID(actor.OrganizationID), calendarmutation.ActorID(actor.UserID)).Only(ctx)
		if err == nil {
			for _, item := range input.Items {
				if _, e := visibleContentDraft(ctx, tx.Client(), actor, item.DraftID); e != nil {
					return e
				}
			}
			if receipt.InputHash != hash {
				return conflict("This calendar request key was already used for another change.")
			}
			var replayed CalendarResult
			b, _ := json.Marshal(receipt.Result)
			if err = json.Unmarshal(b, &replayed); err != nil {
				return err
			}
			result = &replayed
			return nil
		}
		if !ent.IsNotFound(err) {
			return err
		}
		ordered := append([]CalendarPlacement(nil), input.Items...)
		sort.Slice(ordered, func(i, j int) bool { return ordered[i].DraftID < ordered[j].DraftID })
		if len(ordered) == 2 && ordered[0].DraftID == ordered[1].DraftID {
			return invalid("Swap different drafts from the same social set.")
		}
		draftIDs := make([]string, len(ordered))
		for i, item := range ordered {
			draftIDs[i] = item.DraftID
		}
		lockedDrafts, err := tx.ContentDraft.Query().
			Where(contentdraft.IDIn(draftIDs...), contentdraft.OrganizationID(actor.OrganizationID)).
			Select(contentDraftRecordFields...).
			Order(ent.Asc(contentdraft.FieldID)).
			ForUpdate().
			All(ctx)
		if err != nil {
			return err
		}
		lockedByID := make(map[string]*ent.ContentDraft, len(lockedDrafts))
		for _, d := range lockedDrafts {
			lockedByID[d.ID] = d
		}
		drafts := make(map[string]*ent.ContentDraft, len(ordered))
		for _, item := range ordered {
			d := lockedByID[item.DraftID]
			if d == nil {
				return publishing.ErrNotFound
			}
			visible, e := contentDraftVisible(ctx, tx.Client(), actor, d)
			if e != nil {
				return e
			}
			if !visible {
				return publishing.ErrNotFound
			}
			if d.Version != item.Version || d.CalendarVersion != item.CalendarVersion {
				return conflict("This content changed. Reload before moving or undoing it.")
			}
			if d.Status == contentdraft.StatusArchived {
				return conflict("Restore this draft first.")
			}
			drafts[d.ID] = d
		}
		if len(ordered) == 2 && !sameString(drafts[ordered[0].DraftID].SocialSetID, drafts[ordered[1].DraftID].SocialSetID) {
			return invalid("Only content from the same social set can swap positions.")
		}
		loadedPosts := map[string]*ent.ScheduledPost{}
		if input.Action != "unschedule" {
			postIDs := make([]string, 0, len(input.Items))
			for _, item := range input.Items {
				if item.PostID != "" {
					postIDs = append(postIDs, item.PostID)
				}
			}
			if len(postIDs) > 0 {
				fetched, e := tx.ScheduledPost.Query().
					Where(
						scheduledpost.IDIn(postIDs...),
						scheduledpost.OrganizationID(actor.OrganizationID),
						scheduledpost.ContentDraftIDNotNil(),
					).
					WithChannelConnection().
					All(ctx)
				if e != nil {
					return e
				}
				for _, p := range fetched {
					loadedPosts[p.ID] = p
				}
			}
		}
		if input.Action == "swap" {
			originals := make([]time.Time, 2)
			connections := make([]string, 2)
			for i, item := range input.Items {
				d := drafts[item.DraftID]
				if item.At == nil {
					return invalid("A swap requires two dated placements.")
				}
				if item.PostID != "" {
					p := loadedPosts[item.PostID]
					if p == nil || p.ContentDraftID == nil || *p.ContentDraftID != d.ID {
						return notFound("Post not found.")
					}
					originals[i], connections[i] = p.ScheduledFor, p.ChannelConnectionID
					if p.SlotAt != nil {
						originals[i] = *p.SlotAt
					}
				} else if d.PlannedFor != nil {
					originals[i] = *d.PlannedFor
				} else {
					return invalid("An undated draft has no position to swap.")
				}
			}
			if !input.Items[0].At.Equal(originals[1]) || !input.Items[1].At.Equal(originals[0]) {
				return conflict("The positions changed. Reload before swapping.")
			}
			if connections[0] != "" && connections[1] != "" && connections[0] != connections[1] {
				return invalid("Scheduled posts must belong to the same provider account to swap.")
			}
			for i, connection := range connections {
				if connection != "" && connections[1-i] == "" && !slices.Contains(drafts[input.Items[1-i].DraftID].ChannelConnectionIds, connection) {
					return invalid("The planned draft must include the scheduled provider account to swap.")
				}
			}
		}
		next := &CalendarResult{Drafts: []ContentDraftRecord{}, Posts: []ContentDraftPost{}, Undo: []CalendarPlacement{}}
		for _, item := range input.Items {
			d := drafts[item.DraftID]
			update := tx.ContentDraft.UpdateOneID(d.ID).Where(contentdraft.CalendarVersion(item.CalendarVersion), contentdraft.Version(item.Version)).AddCalendarVersion(1).SetUpdatedAt(d.UpdatedAt)
			inverse := CalendarPlacement{DraftID: d.ID, Version: d.Version, CalendarVersion: d.CalendarVersion + 1, At: d.PlannedFor, TimeZone: item.TimeZone}
			if d.PlanTimeZone != nil {
				inverse.TimeZone = *d.PlanTimeZone
			}
			if input.Action == "unschedule" {
				if item.PostID == "" {
					return invalid("Select the scheduled post to unschedule.")
				}
				posts, e := tx.ScheduledPost.Query().Where(scheduledpost.OrganizationID(actor.OrganizationID), scheduledpost.ContentDraftID(d.ID), scheduledpost.StatusIn(scheduledpost.StatusSCHEDULED, scheduledpost.StatusPROCESSING, scheduledpost.StatusUNKNOWN_DELIVERY)).All(ctx)
				if e != nil {
					return e
				}
				var selected *ent.ScheduledPost
				postIDs := make([]string, 0, len(posts))
				for _, p := range posts {
					if p.ID == item.PostID {
						selected = p
					}
					if p.Status != scheduledpost.StatusSCHEDULED {
						return conflict("Publication has started or needs reconciliation. Check its provider receipt first.")
					}
					postIDs = append(postIDs, p.ID)
				}
				if selected == nil {
					return conflict("This post is no longer scheduled.")
				}
				count, e := tx.ScheduledPost.Update().
					Where(scheduledpost.OrganizationID(actor.OrganizationID), scheduledpost.IDIn(postIDs...), scheduledpost.StatusEQ(scheduledpost.StatusSCHEDULED)).
					SetStatus(scheduledpost.StatusCANCELLED).Save(ctx)
				if e != nil {
					return e
				}
				if count != len(posts) {
					return publishing.ErrConflict
				}
				for _, p := range posts {
					if e := recordProductActivity(ctx, tx, actor, "post.cancelled", "post.cancelled", "scheduled_post", p.ID,
						map[string]any{"contentDraftId": d.ID, "reason": "unscheduled"}); e != nil {
						return e
					}
					next.Cancelled = append(next.Cancelled, p.ID)
				}
				if e := unbindDraftQuotes(ctx, tx, actor.OrganizationID, d.ID, next.Cancelled); e != nil {
					return e
				}
				published, e := tx.ScheduledPost.Query().Where(scheduledpost.OrganizationID(actor.OrganizationID), scheduledpost.ContentDraftID(d.ID), scheduledpost.RemotePostIDNotNil()).Exist(ctx)
				if e != nil {
					return e
				}
				if published {
					return conflict("This content has published results. Cancel its remaining targets in the editor and duplicate it to create a new plan.")
				}
				update.SetStatus(contentdraft.StatusDraft).SetPlannedFor(selected.ScheduledFor).SetPlanTimeZone("UTC")
				if selected.ScheduleTimeZone != nil {
					update.SetPlanTimeZone(*selected.ScheduleTimeZone)
				}
			} else if item.PostID != "" {
				if input.Action == "remove_date" || item.At == nil {
					return conflict("Unschedule this content before removing its date.")
				}
				if !item.At.After(time.Now().Add(time.Minute)) {
					return invalid("Pick a time at least one minute in the future.")
				}
				old := loadedPosts[item.PostID]
				if old == nil || old.ContentDraftID == nil || *old.ContentDraftID != d.ID {
					return notFound("Post not found.")
				}
				if _, e := time.LoadLocation(item.TimeZone); item.TimeZone == "" || e != nil {
					return invalid("Choose an IANA scheduling timezone.")
				}
				prevTimeZone := old.ScheduleTimeZone
				prevScheduledFor := old.ScheduledFor
				prevSlotAt := old.SlotAt
				moved, e := c.moveLoadedDraftPostTx(ctx, tx, actor, old, *item.At, item.TimeZone)
				if e != nil {
					return e
				}
				moved.Post.ScheduleTimeZone = &item.TimeZone
				if prevTimeZone != nil {
					inverse.TimeZone = *prevTimeZone
				}
				inverse.PostID = moved.Post.ID
				inverse.At = &prevScheduledFor
				if prevSlotAt != nil {
					inverse.At = prevSlotAt
				}
				next.Posts = append(next.Posts, moved.Post)
				next.Cancelled = append(next.Cancelled, moved.Cancelled)
				next.Scheduled = append(next.Scheduled, moved.Scheduled)
				if inverse.At == nil || inverse.At.After(time.Now().Add(time.Minute)) {
					next.Undo = append(next.Undo, inverse)
				}
			} else {
				if err := ensureDraftCanPlan(ctx, tx.Client(), d.ID); err != nil {
					return err
				}
				if d.Status != contentdraft.StatusDraft {
					return conflict("Unschedule or duplicate this content before planning it.")
				}
				if item.At == nil {
					update.ClearPlannedFor().ClearPlanTimeZone()
				} else {
					if err := ensurePlanningDestinations(ctx, tx.Client(), d); err != nil {
						return err
					}
					if !item.At.After(time.Now()) {
						return invalid("Plan for a future time.")
					}
					if _, e := time.LoadLocation(item.TimeZone); item.TimeZone == "" || e != nil {
						return invalid("Choose an IANA scheduling timezone.")
					}
					update.SetPlannedFor(item.At.UTC()).SetPlanTimeZone(item.TimeZone)
				}
				if inverse.At == nil || inverse.At.After(time.Now().Add(time.Minute)) {
					next.Undo = append(next.Undo, inverse)
				}
			}
			row, e := update.Save(ctx)
			if ent.IsNotFound(e) {
				return publishing.ErrConflict
			}
			if e != nil {
				return e
			}
			if e = recordContentDraftRevision(ctx, tx, actor, row, true, "calendar."+input.Action); e != nil {
				return e
			}
			if e = appendConfigurationAudit(ctx, tx, actor, "product.content_draft_planned", "content_draft", d.ID, map[string]any{"action": input.Action, "key": input.Key, "at": item.At}); e != nil {
				return e
			}
			if e = emitDraftChanges(ctx, tx, d, row); e != nil {
				return e
			}
			next.Drafts = append(next.Drafts, contentDraftRecord(row))
		}
		if input.Action == "swap" && len(next.Undo) != 2 {
			next.Undo = []CalendarPlacement{}
		}
		raw, _ := json.Marshal(next)
		saved := map[string]any{}
		_ = json.Unmarshal(raw, &saved)
		if _, err = tx.CalendarMutation.Create().SetID(calendarReceiptID(actor, input.Key)).SetOrganizationID(actor.OrganizationID).SetActorID(actor.UserID).SetInputHash(hash).SetResult(saved).Save(ctx); err != nil {
			return err
		}
		result = next
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
