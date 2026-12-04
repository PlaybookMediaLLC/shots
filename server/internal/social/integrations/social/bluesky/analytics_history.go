package bluesky

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ssrf"
)

// publicAnalyticsAPI is Bluesky's public AppView endpoint for profile & author-feed metrics.
// Overridden in unit tests.
var publicAnalyticsAPI = "https://public.api.bsky.app"

var (
	_ integrations.CurrentAnalytics   = (*Provider)(nil)
	_ integrations.PublishedAnalytics = (*Provider)(nil)
)

func (p *Provider) analyticsGet(ctx context.Context, path string, query url.Values, out any) error {
	target := strings.TrimRight(publicAnalyticsAPI, "/") + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	client := p.connectionClient
	if client == nil {
		client = ssrf.PublicClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("bluesky analytics status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

// CurrentMetrics reads the Bluesky actor's current follower and post counts via ATProto AppView.
func (p *Provider) CurrentMetrics(ctx context.Context, actorID, _ string) (map[string]float64, error) {
	actorID = strings.TrimSpace(actorID)
	if actorID == "" {
		return nil, fmt.Errorf("bluesky actor id is required")
	}
	var profile struct {
		FollowersCount *int64 `json:"followersCount"`
		FollowsCount   *int64 `json:"followsCount"`
		PostsCount     *int64 `json:"postsCount"`
	}
	if err := p.analyticsGet(ctx, "/xrpc/app.bsky.actor.getProfile", url.Values{"actor": {actorID}}, &profile); err != nil {
		return nil, err
	}
	metrics := map[string]float64{}
	if profile.FollowersCount != nil {
		metrics["followers"] = float64(*profile.FollowersCount)
	}
	if profile.PostsCount != nil {
		metrics["posts"] = float64(*profile.PostsCount)
	}
	return metrics, nil
}

// PublishedMetrics imports up to 200 recent Bluesky posts since `since` with live engagement counters.
func (p *Provider) PublishedMetrics(ctx context.Context, actorID, _ string, since time.Time) ([]integrations.PublishedMetricPost, error) {
	actorID = strings.TrimSpace(actorID)
	if actorID == "" {
		return nil, fmt.Errorf("bluesky actor id is required")
	}
	out := []integrations.PublishedMetricPost{}
	cursor := ""
	for page := 0; page < 4; page++ {
		q := url.Values{
			"actor":  {actorID},
			"limit":  {"50"},
			"filter": {"posts_no_replies"},
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var payload struct {
			Cursor string `json:"cursor"`
			Feed   []struct {
				Reason *struct {
					Type string `json:"$type"`
				} `json:"reason"`
				Post struct {
					URI    string `json:"uri"`
					Author struct {
						DID    string `json:"did"`
						Handle string `json:"handle"`
					} `json:"author"`
					Record struct {
						Text      string `json:"text"`
						CreatedAt string `json:"createdAt"`
						Reply     *struct {
							Root struct {
								URI string `json:"uri"`
							} `json:"root"`
						} `json:"reply"`
					} `json:"record"`
					LikeCount   *int64 `json:"likeCount"`
					ReplyCount  *int64 `json:"replyCount"`
					RepostCount *int64 `json:"repostCount"`
					QuoteCount  *int64 `json:"quoteCount"`
				} `json:"post"`
			} `json:"feed"`
		}
		if err := p.analyticsGet(ctx, "/xrpc/app.bsky.feed.getAuthorFeed", q, &payload); err != nil {
			return nil, err
		}
		stop := false
		for _, item := range payload.Feed {
			if item.Reason != nil && strings.Contains(item.Reason.Type, "reasonRepost") {
				continue
			}
			at, err := time.Parse(time.RFC3339, item.Post.Record.CreatedAt)
			if err != nil {
				at, err = time.Parse(time.RFC3339Nano, item.Post.Record.CreatedAt)
				if err != nil {
					continue
				}
			}
			if at.Before(since) {
				stop = true
				continue
			}
			parts := strings.Split(item.Post.URI, "/")
			rkey := parts[len(parts)-1]
			handle := item.Post.Author.Handle
			if handle == "" {
				handle = item.Post.Author.DID
			}
			row := integrations.PublishedMetricPost{
				ID:       item.Post.URI,
				Text:     item.Post.Record.Text,
				URL:      "https://bsky.app/profile/" + url.PathEscape(handle) + "/post/" + url.PathEscape(rkey),
				At:       at.UTC(),
				Counters: map[string]float64{},
			}
			if item.Post.Record.Reply != nil && item.Post.Record.Reply.Root.URI != "" {
				row.IsReply = true
				row.ThreadRootID = item.Post.Record.Reply.Root.URI
			}
			if item.Post.LikeCount != nil {
				row.Counters["likes"] = float64(*item.Post.LikeCount)
			}
			if item.Post.ReplyCount != nil {
				row.Counters["replies"] = float64(*item.Post.ReplyCount)
			}
			if item.Post.RepostCount != nil {
				row.Counters["reposts"] = float64(*item.Post.RepostCount)
			}
			if item.Post.QuoteCount != nil {
				row.Counters["quotes"] = float64(*item.Post.QuoteCount)
			}
			out = append(out, row)
		}
		if stop || payload.Cursor == "" || payload.Cursor == cursor {
			break
		}
		cursor = payload.Cursor
	}
	return out, nil
}
