package product

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	observation "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformsocialobservation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
)

// RecentPostMetricsReader discovers recent posts through the existing provider adapter.
type RecentPostMetricsReader interface {
	RecentPostMetrics(context.Context, string, string, string, string) ([]postoptions.ObservedPost, error)
}

func (c *Configuration) collectObservedPosts(ctx context.Context, connection *ent.ChannelConnection, reader RecentPostMetricsReader) error {
	readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	posts, readErr := reader.RecentPostMetrics(readCtx, connection.OrganizationID, connection.ExternalAccountID, connection.Platform, connection.SecretReference)
	cancel()
	now := time.Now().UTC()
	if len(posts) > 100 {
		readErr = errors.New("provider timeline exceeded the observation limit")
	}
	if readErr == nil {
		for _, post := range posts {
			u, err := url.Parse(post.URL)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || post.ID == "" || len(post.ID) > 200 || len(post.Caption) > 100_000 || !validMetrics(post.Metrics) || post.PublishedAt.IsZero() || post.PublishedAt.After(now.Add(time.Minute)) {
				readErr = errors.New("provider returned invalid timeline data")
				break
			}
		}
	}
	if readErr == nil {
		cutoff := now.AddDate(0, 0, -30)
		seen := map[string]bool{}
		filtered := make([]postoptions.ObservedPost, 0, len(posts))
		remoteIDs := make([]string, 0, len(posts))
		for _, post := range posts {
			if seen[post.ID] || post.PublishedAt.Before(cutoff) {
				continue
			}
			seen[post.ID] = true
			filtered = append(filtered, post)
			remoteIDs = append(remoteIDs, post.ID)
		}
		canonicalByRemote := make(map[string]string, len(remoteIDs))
		if len(remoteIDs) > 0 {
			canonicalRows, err := c.client.ScheduledPost.Query().Where(
				scheduledpost.OrganizationID(connection.OrganizationID),
				scheduledpost.ChannelConnectionID(connection.ID),
				scheduledpost.RemotePostIDIn(remoteIDs...),
				scheduledpost.StatusEQ(scheduledpost.StatusPUBLISHED),
			).Select(scheduledpost.FieldID, scheduledpost.FieldRemotePostID).All(ctx)
			if err != nil {
				return err
			}
			for _, row := range canonicalRows {
				if row.RemotePostID != nil {
					if _, exists := canonicalByRemote[*row.RemotePostID]; !exists {
						canonicalByRemote[*row.RemotePostID] = row.ID
					}
				}
			}
		}
		staleExternalSubjects := make([]string, 0, len(canonicalByRemote))
		for remoteID := range canonicalByRemote {
			staleExternalSubjects = append(staleExternalSubjects, "external:"+connection.ID+":"+remoteID)
		}
		if len(staleExternalSubjects) > 0 {
			// A known publication has one identity in reports, even if discovered first.
			if _, err := c.client.PlatformSocialObservation.Delete().Where(
				observation.OrganizationID(connection.OrganizationID),
				observation.ConnectionID(connection.ID),
				observation.SubjectIDIn(staleExternalSubjects...),
			).Exec(ctx); err != nil {
				return err
			}
		}
		if len(filtered) > 0 && connection.SocialSetID != nil {
			if err := saveObservedPostBatch(ctx, c.client, connection, filtered, canonicalByRemote, now); err != nil {
				return err
			}
		}
	}
	return saveSocialObservation(ctx, c.client, connection, "feed", connection.ID, now, nil, nil, readErr)
}

func saveObservedPostBatch(
	ctx context.Context,
	client *ent.Client,
	connection *ent.ChannelConnection,
	posts []postoptions.ObservedPost,
	canonicalByRemote map[string]string,
	at time.Time,
) error {
	type obsRow struct {
		id         string
		subject    string
		status     string
		metricJSON string
		detailJSON string
		hasMetrics bool
	}
	byID := make(map[string]obsRow, len(posts))
	order := make([]string, 0, len(posts))
	for i := range posts {
		post := posts[i]
		if !validMetrics(post.Metrics) {
			return invalid("Provider returned invalid metrics.")
		}
		subject := "external:" + connection.ID + ":" + post.ID
		if canonicalID, ok := canonicalByRemote[post.ID]; ok {
			subject = canonicalID
		}
		var detail *postoptions.ObservedPost
		if strings.HasPrefix(subject, "external:") {
			p := post
			detail = &p
		}
		status := string(observation.StatusAvailable)
		if len(post.Metrics) == 0 {
			status = string(observation.StatusUnavailable)
		}
		metricBytes, err := json.Marshal(post.Metrics)
		if err != nil {
			return err
		}
		detailBytes, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		id := observationID(connection.OrganizationID, "post", subject, at)
		if _, exists := byID[id]; !exists {
			order = append(order, id)
		}
		byID[id] = obsRow{
			id:         id,
			subject:    subject,
			status:     status,
			metricJSON: string(metricBytes),
			detailJSON: string(detailBytes),
			hasMetrics: len(post.Metrics) > 0,
		}
	}
	if len(order) == 0 {
		return nil
	}
	ids := make([]string, len(order))
	subjects := make([]string, len(order))
	metricsArr := make([]string, len(order))
	statuses := make([]string, len(order))
	details := make([]string, len(order))
	metricsBySubject := make(map[string]string, len(order))
	for i, id := range order {
		r := byID[id]
		ids[i] = r.id
		subjects[i] = r.subject
		metricsArr[i] = r.metricJSON
		statuses[i] = r.status
		details[i] = r.detailJSON
		if r.status == string(observation.StatusAvailable) && r.hasMetrics && !strings.HasPrefix(r.subject, "external:") {
			metricsBySubject[r.subject] = r.metricJSON
		}
	}
	tx, err := client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	day := at.UTC().Truncate(24 * time.Hour)
	var updatedPostIDs, updatedPostMetrics []string
	if err := tx.PlatformQuery(ctx, `INSERT INTO platform_social_observation
		(id, "organizationId", "socialSetId", "connectionId", "subjectId", kind, platform, day, "observedAt", metrics, series, status, "externalPost")
		SELECT v.id, $1, $2, $3, v.subject_id, 'post', $4, $5, $6, v.metrics::jsonb, 'null'::jsonb, v.status, v.external_post::jsonb
		FROM unnest($7::text[], $8::text[], $9::text[], $10::text[], $11::text[])
		  AS v(id, subject_id, metrics, status, external_post)
		ON CONFLICT (id) DO UPDATE SET
			"observedAt" = EXCLUDED."observedAt",
			metrics = EXCLUDED.metrics,
			series = EXCLUDED.series,
			status = EXCLUDED.status,
			"externalPost" = EXCLUDED."externalPost"
		WHERE platform_social_observation."observedAt" <= EXCLUDED."observedAt"
		RETURNING "subjectId", status`,
		[]any{connection.OrganizationID, *connection.SocialSetID, connection.ID, connection.Platform, day, at, ids, subjects, metricsArr, statuses, details},
		func(row entsql.ColumnScanner) error {
			var subjectID, st string
			if err := row.Scan(&subjectID, &st); err != nil {
				return err
			}
			if st == string(observation.StatusAvailable) {
				if m, ok := metricsBySubject[subjectID]; ok {
					updatedPostIDs = append(updatedPostIDs, subjectID)
					updatedPostMetrics = append(updatedPostMetrics, m)
				}
			}
			return nil
		}); err != nil {
		return err
	}
	if len(updatedPostIDs) > 0 {
		if _, err := tx.PlatformExec(ctx, `UPDATE scheduled_post AS sp
			SET metrics = v.metrics::jsonb, "metricsAt" = $2, "updatedAt" = $2
			FROM unnest($3::text[], $4::text[]) AS v(id, metrics)
			WHERE sp."organizationId" = $1
			  AND sp.id = v.id
			  AND (sp."metricsAt" IS NULL OR sp."metricsAt" <= $2)`,
			connection.OrganizationID, at, updatedPostIDs, updatedPostMetrics); err != nil {
			return err
		}
	}
	return tx.Commit()
}
