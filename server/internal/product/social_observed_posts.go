package product

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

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
		for _, post := range filtered {
			subject := "external:" + connection.ID + ":" + post.ID
			if canonicalID, ok := canonicalByRemote[post.ID]; ok {
				subject = canonicalID
			}
			detail := &post
			if !strings.HasPrefix(subject, "external:") {
				detail = nil
			}
			if err := saveSocialObservation(ctx, c.client, connection, "post", subject, now, post.Metrics, nil, nil, detail); err != nil {
				return err
			}
		}
	}
	return saveSocialObservation(ctx, c.client, connection, "feed", connection.ID, now, nil, nil, readErr)
}
