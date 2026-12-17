package product

import (
	"context"
	"encoding/json"
	"entgo.io/ent/dialect/sql"
	"errors"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialapi"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/analyticsaccount"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/analyticspost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/analyticssnapshot"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/publicationattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
	"github.com/lucsky/cuid"
)

// RefreshAnalytics is a rate-bounded read from the provider. Publishing permission is
// required because these calls consume provider quota. It never creates publishing jobs.
func (c *Configuration) RefreshAnalytics(ctx context.Context, actor Actor, id string) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeDecision(ctx, actor, "owner", "admin", "publisher"); err != nil {
		return err
	}
	connection, err := c.analyticsConnection(ctx, actor, id)
	if err != nil {
		return err
	}
	return c.collectAnalytics(ctx, connection, false)
}

// CollectDueAnalytics is run by the existing Temporal maintenance worker. A database
// lease bounds concurrency across replicas, retries, and manual refreshes.
func (c *Configuration) CollectDueAnalytics(ctx context.Context) (int, error) {
	ctx = withSystemViewer(ctx, "worker:collect-due-analytics")
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	if c.analytics == nil || c.postMetrics == nil {
		return 0, nil
	}
	connections, err := c.client.ChannelConnection.Query().Where(channelconnection.StatusEQ(channelconnection.StatusACTIVE), channelconnection.Provider("social"), func(s *sql.Selector) {
		a := sql.Table(analyticsaccount.Table)
		s.Where(sql.Or(sql.NotIn(s.C(channelconnection.FieldID), sql.Select(a.C(analyticsaccount.FieldID)).From(a)), sql.In(s.C(channelconnection.FieldID), sql.Select(a.C(analyticsaccount.FieldID)).From(a).Where(sql.LTE(a.C(analyticsaccount.FieldNextCheckAt), time.Now())))))
	}).Order(ent.Asc(channelconnection.FieldID)).Limit(100).All(ctx)
	if err != nil {
		return 0, err
	}
	connIDs := make([]string, len(connections))
	for i, conn := range connections {
		connIDs[i] = conn.ID
	}
	existingStates := make(map[string]*ent.AnalyticsAccount, len(connIDs))
	if len(connIDs) > 0 {
		states, err := c.client.AnalyticsAccount.Query().Where(analyticsaccount.IDIn(connIDs...)).All(ctx)
		if err != nil {
			return 0, err
		}
		for _, st := range states {
			existingStates[st.ID] = st
		}
	}
	featureEligible := map[string]bool{}
	due := make([]*ent.ChannelConnection, 0, min(len(connections), 20))
	now := time.Now()
	var missingIneligible []*ent.ChannelConnection
	var ineligibleIDs []string
	for _, connection := range connections {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if len(due) >= 20 {
			break
		}
		ok, cached := featureEligible[connection.OrganizationID]
		if !cached {
			featErr := c.requireWorkspaceFeature(ctx, connection.OrganizationID, contentDraftFeature)
			var notEntitled *FeatureNotEntitledError
			switch {
			case featErr == nil:
				ok = true
				featureEligible[connection.OrganizationID] = true
			case errors.As(featErr, &notEntitled):
				ok = false
				featureEligible[connection.OrganizationID] = false
			default:
				return 0, featErr
			}
		}
		state := existingStates[connection.ID]
		if !ok {
			// Defer ineligible connections so a stable ordered batch cannot starve paid workspaces.
			if state == nil {
				missingIneligible = append(missingIneligible, connection)
			}
			ineligibleIDs = append(ineligibleIDs, connection.ID)
			continue
		}
		if state == nil {
			var e error
			state, e = c.analyticsState(ctx, connection)
			if e != nil {
				return 0, e
			}
		}
		if state.NextCheckAt.After(now) {
			continue
		}
		due = append(due, connection)
	}
	if len(ineligibleIDs) > 0 {
		deferUntil := now.Add(24 * time.Hour)
		if len(missingIneligible) > 0 {
			builders := make([]*ent.AnalyticsAccountCreate, 0, len(missingIneligible))
			for _, conn := range missingIneligible {
				builders = append(builders, c.client.AnalyticsAccount.Create().
					SetID(conn.ID).SetOrganizationID(conn.OrganizationID).SetNextCheckAt(deferUntil))
			}
			_ = c.client.AnalyticsAccount.CreateBulk(builders...).
				OnConflictColumns(analyticsaccount.FieldID).DoNothing().Exec(ctx)
		}
		_, _ = c.client.AnalyticsAccount.Update().
			Where(analyticsaccount.IDIn(ineligibleIDs...)).
			SetNextCheckAt(deferUntil).Save(ctx)
	}
	if len(due) == 0 {
		return 0, nil
	}
	var completed atomic.Int64
	tasks := make([]func(context.Context) error, len(due))
	for i, connection := range due {
		conn := connection
		tasks[i] = func(taskCtx context.Context) error {
			if e := c.collectAnalytics(taskCtx, conn, true); e != nil {
				slog.Warn("analytics collection deferred", "connectionId", conn.ID)
			}
			completed.Add(1)
			return nil
		}
	}
	err = runParallel(ctx, 4, tasks...)
	return int(completed.Load()), err
}
func (c *Configuration) collectAnalytics(ctx context.Context, connection *ent.ChannelConnection, automatic bool) (resultErr error) {
	if c.analytics == nil || c.postMetrics == nil {
		return conflict("Analytics collection is unavailable on this server.")
	}
	if connection.Status != channelconnection.StatusACTIVE {
		return conflict("Reconnect this account before refreshing analytics.")
	}
	state, err := c.analyticsState(ctx, connection)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if !automatic && state.CheckedAt != nil && now.Sub(*state.CheckedAt) < time.Minute {
		return conflict("This account was refreshed recently. Try again in a minute.")
	}
	changed, err := c.client.AnalyticsAccount.Update().Where(analyticsaccount.ID(connection.ID), analyticsaccount.Or(analyticsaccount.LeaseUntilIsNil(), analyticsaccount.LeaseUntilLT(now))).SetLeaseUntil(now.Add(8 * time.Minute)).Save(ctx)
	if err != nil {
		return err
	}
	if changed != 1 {
		return conflict("Analytics is already refreshing.")
	}
	defer func() {
		release, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
		update := c.client.AnalyticsAccount.Update().Where(analyticsaccount.ID(connection.ID), analyticsaccount.LeaseUntilEQ(now.Add(8*time.Minute))).ClearLeaseUntil()
		if resultErr != nil {
			update.SetAvailability(analyticsaccount.AvailabilityFailed).SetCheckedAt(now).SetNextCheckAt(now.Add(time.Hour))
		}
		_, _ = update.Save(release)
	}()
	budget := 7 * time.Minute
	if !automatic {
		budget = 25 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	cap := c.analytics.AnalyticsCapabilities(connection.Platform)
	status := analyticsaccount.AvailabilityAvailable
	next := now.Add(45 * time.Minute)
	stopped := false
	recordError := func(e error) string {
		availability, retry, halt := analyticsFailure(e, now)
		if retry.After(next) {
			next = retry
		}
		if halt {
			stopped = true
		}
		if availability == "forbidden" {
			status = analyticsaccount.AvailabilityForbidden
		} else {
			status = analyticsaccount.AvailabilityFailed
		}
		return availability
	}
	if !cap.Account && !cap.Posts {
		status = analyticsaccount.AvailabilityUnsupported
		next = now.Add(24 * time.Hour)
	}
	if err = c.importCanonicalAnalyticsPosts(ctx, connection); err != nil {
		return err
	}
	if cap.Account {
		observations, e := c.analytics.AccountObservations(ctx, connection.OrganizationID, connection.ExternalAccountID, connection.Platform, connection.SecretReference)
		if e != nil {
			recordError(e)
		} else {
			for _, o := range observations {
				if err = c.RecordAnalyticsSnapshot(ctx, connection.OrganizationID, connection.ID, "account", connection.ID, o.At, time.Now().UTC(), o.Counters, 0); err != nil {
					return err
				}
			}
		}
	}
	if cap.Import && !stopped {
		imported, e := c.analytics.ImportAnalyticsPosts(ctx, connection.OrganizationID, connection.ExternalAccountID, connection.Platform, connection.SecretReference, now.AddDate(0, 0, -30))
		if e != nil {
			recordError(e)
		} else {
			validImported := make([]ImportedAnalyticsPost, 0, len(imported))
			remoteIDs := make([]string, 0, len(imported))
			seenRemote := make(map[string]struct{}, len(imported))
			for _, post := range imported {
				if post.ID == "" || post.At.IsZero() || post.At.After(now) {
					continue
				}
				validImported = append(validImported, post)
				if _, ok := seenRemote[post.ID]; !ok {
					seenRemote[post.ID] = struct{}{}
					remoteIDs = append(remoteIDs, post.ID)
				}
			}
			existingByRemote := make(map[string]*ent.AnalyticsPost, len(remoteIDs))
			if len(remoteIDs) > 0 {
				existing, e := c.client.AnalyticsPost.Query().Where(
					analyticspost.OrganizationID(connection.OrganizationID),
					analyticspost.ConnectionID(connection.ID),
					analyticspost.RemoteIDIn(remoteIDs...),
				).All(ctx)
				if e != nil {
					return e
				}
				for _, row := range existing {
					existingByRemote[row.RemoteID] = row
				}
			}
			for _, post := range validImported {
				row, e := c.importAnalyticsPostCached(ctx, connection, post, nil, existingByRemote, nil)
				if e != nil {
					return e
				}
				if len(post.Counters) > 0 {
					if e = c.recordImportedObservation(ctx, connection, row, post.Counters, time.Now().UTC()); e != nil {
						return e
					}
				}
			}
		}
	}
	if cap.Posts && !stopped {
		posts, e := c.client.AnalyticsPost.Query().Where(analyticspost.OrganizationID(connection.OrganizationID), analyticspost.ConnectionID(connection.ID), analyticspost.NextCheckAtLTE(time.Now()), analyticspost.AvailabilityNEQ(analyticspost.AvailabilityDeleted), analyticspost.PublishedAtGTE(now.AddDate(0, 0, -30))).Order(ent.Asc(analyticspost.FieldNextCheckAt)).Limit(100).All(ctx)
		if e != nil {
			return e
		}
		latestCounters := make(map[string]map[string]float64, len(posts))
		if len(posts) > 0 {
			subjects := make([]string, 0, len(posts))
			for _, post := range posts {
				subjects = append(subjects, post.RemoteID)
			}
			if e := c.client.PlatformQuery(ctx, `SELECT latest."subjectId", latest.counters
				FROM unnest($3::text[]) AS sub(subject_id)
				CROSS JOIN LATERAL (
					SELECT s."subjectId", s.counters
					FROM analytics_snapshot s
					WHERE s."organizationId"=$1 AND s."connectionId"=$2 AND s.kind='post'
					  AND s."subjectId"=sub.subject_id
					ORDER BY s."observedAt" DESC
					LIMIT 1
				) latest`,
				[]any{connection.OrganizationID, connection.ID, subjects},
				func(row sql.ColumnScanner) error {
					var subjectID string
					var raw []byte
					if err := row.Scan(&subjectID, &raw); err != nil {
						return err
					}
					counters := map[string]float64{}
					if len(raw) > 0 {
						if err := json.Unmarshal(raw, &counters); err != nil {
							return err
						}
					}
					latestCounters[subjectID] = counters
					return nil
				}); e != nil {
				return e
			}
		}
		for _, post := range posts {
			metrics, e := c.postMetrics.PostMetrics(ctx, connection.OrganizationID, connection.ExternalAccountID, connection.Platform, connection.SecretReference, post.RemoteID)
			if e != nil {
				availability, retry, _ := analyticsFailure(e, now)
				// A missing post is terminal for that post, not a failure of the
				// account's follower, discovery, or other post collection.
				if availability != "deleted" {
					recordError(e)
				}
				_, _ = c.client.AnalyticsPost.UpdateOneID(post.ID).SetAvailability(analyticspost.Availability(availability)).SetNextCheckAt(retry).Save(ctx)
				if stopped {
					break
				}
				continue
			}
			prev, hasPrev := latestCounters[post.RemoteID]
			if e = c.recordPostObservationWithLatest(ctx, connection, post, metrics, time.Now().UTC(), hasPrev, prev); e != nil {
				return e
			}
		}
	}
	active, err := c.client.ChannelConnection.Query().Where(channelconnection.ID(connection.ID), channelconnection.OrganizationID(connection.OrganizationID), channelconnection.StatusEQ(channelconnection.StatusACTIVE)).Exist(ctx)
	if err != nil {
		return err
	}
	if !active {
		status = analyticsaccount.AvailabilityForbidden
	}
	_, err = c.client.AnalyticsAccount.UpdateOneID(connection.ID).SetAvailability(status).SetCheckedAt(now).SetNextCheckAt(next).Save(ctx)
	slog.Info("analytics collection completed", "connectionId", connection.ID, "status", status)
	return err
}
func (c *Configuration) recordPostObservationWithLatest(ctx context.Context, connection *ent.ChannelConnection, post *ent.AnalyticsPost, metrics postoptions.Metrics, now time.Time, hasLatest bool, latestCounters map[string]float64) error {
	// An unchanged counter bundle does not invent another historical measurement.
	if !hasLatest || !sameJSON(latestCounters, metrics) {
		if err := c.RecordAnalyticsSnapshot(ctx, connection.OrganizationID, connection.ID, "post", post.RemoteID, now, time.Now().UTC(), metrics, int(now.Sub(post.PublishedAt).Minutes())); err != nil {
			return err
		}
	}
	availability := analyticspost.AvailabilityAvailable
	if len(metrics) == 0 {
		availability = analyticspost.AvailabilityInsufficient
	}
	_, err := c.client.AnalyticsPost.UpdateOneID(post.ID).SetCheckedAt(now).SetNextCheckAt(now.Add(analyticsPollInterval(now.Sub(post.PublishedAt)))).SetAvailability(availability).Save(ctx)
	return err
}

// Timeline counters can lack private clicks. They must not postpone a richer per-post poll.
func (c *Configuration) recordImportedObservation(ctx context.Context, connection *ent.ChannelConnection, post *ent.AnalyticsPost, metrics postoptions.Metrics, now time.Time) error {
	// A partial timeline response must not replace a richer existing post observation.
	if post.CheckedAt != nil {
		return nil
	}
	return c.RecordAnalyticsSnapshot(ctx, connection.OrganizationID, connection.ID, "post", post.RemoteID, now, time.Now().UTC(), metrics, int(now.Sub(post.PublishedAt).Minutes()))
}

func analyticsPollInterval(age time.Duration) time.Duration {
	switch {
	case age < 2*time.Hour:
		return 15 * time.Minute
	case age < 24*time.Hour:
		return time.Hour
	case age < 7*24*time.Hour:
		return 6 * time.Hour
	default:
		return 24 * time.Hour
	}
}

func (c *Configuration) importAnalyticsPost(ctx context.Context, connection *ent.ChannelConnection, post ImportedAnalyticsPost, source *string) (*ent.AnalyticsPost, error) {
	return c.importAnalyticsPostCached(ctx, connection, post, source, nil, nil)
}

func (c *Configuration) importAnalyticsPostCached(ctx context.Context, connection *ent.ChannelConnection, post ImportedAnalyticsPost, source *string, preloaded map[string]*ent.AnalyticsPost, canonicalUpdatedAt *time.Time) (*ent.AnalyticsPost, error) {
	var (
		row *ent.AnalyticsPost
		err error
	)
	if preloaded != nil {
		row = preloaded[post.ID]
	} else {
		row, err = c.client.AnalyticsPost.Query().Where(analyticspost.ConnectionID(connection.ID), analyticspost.RemoteID(post.ID), analyticspost.OrganizationID(connection.OrganizationID)).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
	}
	if row != nil {
		update := c.client.AnalyticsPost.UpdateOneID(row.ID)
		changed := false
		if post.Text != "" && post.Text != row.Excerpt {
			update.SetExcerpt(post.Text)
			changed = true
		}
		if post.URL != "" && post.URL != row.URL {
			update.SetURL(post.URL)
			changed = true
		}
		if post.ThreadRootID != "" && (row.ThreadRootID == nil || *row.ThreadRootID != post.ThreadRootID) {
			update.SetThreadRootID(post.ThreadRootID)
			changed = true
		}
		if post.IsReply && !row.IsReply {
			update.SetIsReply(true)
			changed = true
		}
		if post.Position != 0 && (source != nil || row.ThreadPosition == 0) && row.ThreadPosition != post.Position {
			update.SetThreadPosition(post.Position)
			changed = true
		}
		if source != nil && row.ScheduledPostID == nil {
			update.SetScheduledPostID(*source)
			changed = true
		}
		if canonicalUpdatedAt != nil && (row.CanonicalUpdatedAt == nil || !row.CanonicalUpdatedAt.Equal(*canonicalUpdatedAt)) {
			update.SetCanonicalUpdatedAt(*canonicalUpdatedAt)
			changed = true
		}
		if !changed {
			return row, nil
		}
		saved, err := update.Save(ctx)
		if err == nil && preloaded != nil {
			preloaded[post.ID] = saved
		}
		return saved, err
	}
	create := c.client.AnalyticsPost.Create().SetID(cuid.New()).SetOrganizationID(connection.OrganizationID).SetConnectionID(connection.ID).SetRemoteID(post.ID).SetExcerpt(post.Text).SetURL(post.URL).SetPublishedAt(post.At.UTC()).SetIsReply(post.IsReply).SetThreadPosition(post.Position).SetNillableScheduledPostID(source).SetNillableCanonicalUpdatedAt(canonicalUpdatedAt)
	if post.ThreadRootID != "" {
		create.SetThreadRootID(post.ThreadRootID)
	}
	row, err = create.Save(ctx)
	if ent.IsConstraintError(err) {
		row, err = c.client.AnalyticsPost.Query().Where(analyticspost.ConnectionID(connection.ID), analyticspost.RemoteID(post.ID)).Only(ctx)
		if err == nil && canonicalUpdatedAt != nil {
			row, err = c.client.AnalyticsPost.UpdateOneID(row.ID).SetCanonicalUpdatedAt(*canonicalUpdatedAt).Save(ctx)
		}
	}
	if err == nil && preloaded != nil && row != nil {
		preloaded[post.ID] = row
	}
	return row, err
}
func (c *Configuration) importCanonicalAnalyticsPosts(ctx context.Context, connection *ent.ChannelConnection) error {
	posts, err := c.client.ScheduledPost.Query().Where(scheduledpost.OrganizationID(connection.OrganizationID), scheduledpost.ChannelConnectionID(connection.ID), scheduledpost.RemotePostIDNEQ(""), scheduledpost.StatusIn(scheduledpost.StatusPUBLISHED, scheduledpost.StatusFAILED), func(s *sql.Selector) {
		// A post needs a date: its publisher's receipt, or the moment a person
		// confirmed it live. Rows with neither are excluded before the limit so
		// they cannot starve importable posts.
		r := sql.Table(publicationattempt.Table)
		s.Where(sql.Or(sql.NotNull(s.C(scheduledpost.FieldPublishedAt)), sql.Exists(sql.Select(r.C(publicationattempt.FieldID)).From(r).Where(sql.And(
			sql.ColumnsEQ(r.C(publicationattempt.FieldScheduledPostID), s.C(scheduledpost.FieldID)),
			sql.ColumnsEQ(r.C(publicationattempt.FieldOrganizationID), s.C(scheduledpost.FieldOrganizationID)),
			sql.ColumnsEQ(r.C(publicationattempt.FieldProviderPostID), s.C(scheduledpost.FieldRemotePostID)),
			sql.NotNull(r.C(publicationattempt.FieldCompletedAt)),
		)))))
		// A story has no per-post insights Shots reads, and they vanish after a
		// day: importing one would fail its reads and mark the account failed.
		options := s.C(scheduledpost.FieldPublishOptions)
		s.Where(sql.ExprP("coalesce(" + options + "->'instagram'->>'placement', '') <> 'story' AND coalesce(" + options + "->'facebook'->>'placement', '') <> 'story'"))
		a := sql.Table(analyticspost.Table)
		s.Where(sql.NotExists(sql.Select(a.C(analyticspost.FieldID)).From(a).Where(sql.And(
			sql.ColumnsEQ(a.C(analyticspost.FieldConnectionID), s.C(scheduledpost.FieldChannelConnectionID)),
			sql.ColumnsEQ(a.C(analyticspost.FieldRemoteID), s.C(scheduledpost.FieldRemotePostID)),
			sql.ColumnsGTE(a.C(analyticspost.FieldCanonicalUpdatedAt), s.C(scheduledpost.FieldUpdatedAt)),
		))))
	}).Order(ent.Asc(scheduledpost.FieldUpdatedAt), ent.Asc(scheduledpost.FieldID)).Limit(200).WithAttempts().All(ctx)
	if err != nil {
		return err
	}
	if len(posts) == 0 {
		return nil
	}
	remoteIDs := make([]string, 0, len(posts))
	seenRemote := make(map[string]struct{}, len(posts))
	for _, post := range posts {
		if post.RemotePostID != nil && *post.RemotePostID != "" {
			if _, ok := seenRemote[*post.RemotePostID]; !ok {
				seenRemote[*post.RemotePostID] = struct{}{}
				remoteIDs = append(remoteIDs, *post.RemotePostID)
			}
		}
		for _, receipt := range post.ThreadProgress.Receipts {
			if receipt.RemoteID != "" {
				if _, ok := seenRemote[receipt.RemoteID]; !ok {
					seenRemote[receipt.RemoteID] = struct{}{}
					remoteIDs = append(remoteIDs, receipt.RemoteID)
				}
			}
		}
	}
	existingByRemote := make(map[string]*ent.AnalyticsPost, len(remoteIDs))
	if len(remoteIDs) > 0 {
		existing, err := c.client.AnalyticsPost.Query().Where(
			analyticspost.OrganizationID(connection.OrganizationID),
			analyticspost.ConnectionID(connection.ID),
			analyticspost.RemoteIDIn(remoteIDs...),
		).All(ctx)
		if err != nil {
			return err
		}
		for _, row := range existing {
			existingByRemote[row.RemoteID] = row
		}
	}
	for _, post := range posts {
		if post.RemotePostID == nil || *post.RemotePostID == "" {
			continue
		}
		// Receipt completion is the confirmed timestamp available from the publisher,
		// then the moment a person confirmed it live; never use the planned/scheduled
		// date as proof of publication.
		var at *time.Time
		for _, a := range post.Edges.Attempts {
			if a.ProviderPostID != nil && *a.ProviderPostID == *post.RemotePostID && a.CompletedAt != nil && (at == nil || a.CompletedAt.Before(*at)) {
				at = a.CompletedAt
			}
		}
		if at == nil {
			at = post.PublishedAt
		}
		if at == nil {
			continue
		}
		url := ""
		if u := livePostURL(connection.Platform, post.RemotePostID); u != nil {
			url = *u
		}
		remote := ImportedAnalyticsPost{ID: *post.RemotePostID, Text: post.Caption, URL: url, At: *at, IsReply: post.ReplyTo != nil}
		if post.ReplyTo != nil {
			remote.ThreadRootID = *post.ReplyTo
		}
		if len(post.Replies) > 0 {
			remote.ThreadRootID = *post.RemotePostID
		}
		updatedAt := post.UpdatedAt
		var validReplies []ImportedAnalyticsPost
		for _, receipt := range post.ThreadProgress.Receipts {
			if receipt.RemoteID == "" || receipt.PublishedAt.IsZero() || receipt.Position < 1 || receipt.Position > len(post.Replies) {
				continue
			}
			reply := ImportedAnalyticsPost{ID: receipt.RemoteID, Text: post.Replies[receipt.Position-1].Caption, At: receipt.PublishedAt, IsReply: true, Position: receipt.Position, ThreadRootID: *post.RemotePostID}
			if link := livePostURL(connection.Platform, &receipt.RemoteID); link != nil {
				reply.URL = *link
			}
			validReplies = append(validReplies, reply)
		}
		for _, reply := range validReplies {
			if _, e := c.importAnalyticsPostCached(ctx, connection, reply, &post.ID, existingByRemote, nil); e != nil {
				return e
			}
		}
		if post.MetricsAt != nil && len(post.Metrics) > 0 {
			if e = c.RecordAnalyticsSnapshot(ctx, connection.OrganizationID, connection.ID, "post", remote.ID, *post.MetricsAt, time.Now().UTC(), post.Metrics, int(post.MetricsAt.Sub(*at).Minutes())); e != nil {
				return e
			}
		}
		if _, e := c.importAnalyticsPostCached(ctx, connection, remote, &post.ID, existingByRemote, &updatedAt); e != nil {
			return e
		}
	}
	return nil
}

// analyticsFailure classifies only typed provider statuses; error prose never becomes a decision.
func analyticsFailure(err error, now time.Time) (string, time.Time, bool) {
	status := 0
	var typed interface{ HTTPStatus() int }
	if errors.As(err, &typed) {
		status = typed.HTTPStatus()
	}
	var remote *socialapi.Error
	if errors.As(err, &remote) {
		status = remote.Status
	}
	switch status {
	case 401, 403:
		return "forbidden", now.Add(24 * time.Hour), true
	case 404, 410:
		return "deleted", now.Add(30 * 24 * time.Hour), false
	case 420, 429:
		retry := now.Add(15 * time.Minute)
		var reset interface{ RetryAt() time.Time }
		if errors.As(err, &reset) && reset.RetryAt().After(retry) {
			retry = reset.RetryAt()
		}
		if retry.After(now.Add(24 * time.Hour)) {
			retry = now.Add(24 * time.Hour)
		}
		return "failed", retry, true
	default:
		return "failed", now.Add(time.Hour), false
	}
}
