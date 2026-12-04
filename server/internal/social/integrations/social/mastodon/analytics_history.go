package mastodon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
)

var (
	_ integrations.CurrentAnalytics   = (*Provider)(nil)
	_ integrations.PublishedAnalytics = (*Provider)(nil)
)

var htmlTagPattern = regexp.MustCompile(`<[^>]+>`)

// CurrentMetrics reads the default Mastodon server account's current follower
// and status counts. Custom instances fail closed so tokens never leak to the
// default server.
func (p *Provider) CurrentMetrics(ctx context.Context, _, accessToken string) (map[string]float64, error) {
	if p.identifier != "mastodon" {
		return nil, fmt.Errorf("instance-specific mastodon analytics requires an explicit instance origin")
	}
	return p.currentMetricsOn(ctx, DefaultURL(), accessToken)
}

func (p *Provider) currentMetricsOn(ctx context.Context, baseURL, accessToken string) (map[string]float64, error) {
	res, err := p.Fetch(ctx, strings.TrimRight(baseURL, "/")+"/api/v1/accounts/verify_credentials", integrations.Request{
		Method:  http.MethodGet,
		Headers: map[string]string{"Authorization": "Bearer " + accessToken},
	})
	if err != nil {
		return nil, err
	}
	var account struct {
		FollowersCount *int64 `json:"followers_count"`
		StatusesCount  *int64 `json:"statuses_count"`
	}
	if err := json.Unmarshal(res.Body, &account); err != nil {
		return nil, err
	}
	metrics := map[string]float64{}
	if account.FollowersCount != nil {
		metrics["followers"] = float64(*account.FollowersCount)
	}
	if account.StatusesCount != nil {
		metrics["posts"] = float64(*account.StatusesCount)
	}
	return metrics, nil
}

// PublishedMetrics imports up to 160 recent Mastodon statuses since `since`
// on the default Mastodon server. Custom instances fail closed so tokens never
// leak to the default server.
func (p *Provider) PublishedMetrics(ctx context.Context, id, accessToken string, since time.Time) ([]integrations.PublishedMetricPost, error) {
	if p.identifier != "mastodon" {
		return nil, fmt.Errorf("instance-specific mastodon analytics requires an explicit instance origin")
	}
	return p.publishedMetricsOn(ctx, DefaultURL(), id, accessToken, since)
}

func (p *Provider) publishedMetricsOn(ctx context.Context, baseURL, id, accessToken string, since time.Time) ([]integrations.PublishedMetricPost, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("mastodon account id is required")
	}
	out := []integrations.PublishedMetricPost{}
	maxID := ""
	for page := 0; page < 4; page++ {
		q := url.Values{"limit": {"40"}, "exclude_reblogs": {"true"}}
		if maxID != "" {
			q.Set("max_id", maxID)
		}
		endpoint := strings.TrimRight(baseURL, "/") + "/api/v1/accounts/" + url.PathEscape(id) + "/statuses?" + q.Encode()
		res, err := p.Fetch(ctx, endpoint, integrations.Request{
			Method:  http.MethodGet,
			Headers: map[string]string{"Authorization": "Bearer " + accessToken},
		})
		if err != nil {
			return nil, err
		}
		var statuses []struct {
			ID              string    `json:"id"`
			URL             string    `json:"url"`
			Content         string    `json:"content"`
			CreatedAt       time.Time `json:"created_at"`
			InReplyToID     *string   `json:"in_reply_to_id"`
			FavouritesCount *int64    `json:"favourites_count"`
			ReblogsCount    *int64    `json:"reblogs_count"`
			RepliesCount    *int64    `json:"replies_count"`
		}
		if err := json.Unmarshal(res.Body, &statuses); err != nil {
			return nil, err
		}
		if len(statuses) == 0 {
			break
		}
		stop := false
		for _, st := range statuses {
			maxID = st.ID
			if st.CreatedAt.Before(since) {
				stop = true
				continue
			}
			plain := strings.TrimSpace(htmlTagPattern.ReplaceAllString(st.Content, " "))
			plain = strings.Join(strings.Fields(plain), " ")
			row := integrations.PublishedMetricPost{
				ID:       st.ID,
				Text:     plain,
				URL:      st.URL,
				At:       st.CreatedAt.UTC(),
				Counters: map[string]float64{},
			}
			if st.InReplyToID != nil && *st.InReplyToID != "" {
				row.IsReply = true
				row.ThreadRootID = *st.InReplyToID
			}
			if st.FavouritesCount != nil {
				row.Counters["likes"] = float64(*st.FavouritesCount)
			}
			if st.ReblogsCount != nil {
				row.Counters["reposts"] = float64(*st.ReblogsCount)
			}
			if st.RepliesCount != nil {
				row.Counters["replies"] = float64(*st.RepliesCount)
			}
			out = append(out, row)
		}
		if stop || len(statuses) < 40 {
			break
		}
	}
	return out, nil
}
