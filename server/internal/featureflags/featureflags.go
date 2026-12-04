// Package featureflags verifies and normalizes feature-flag rollout webhooks
// from LaunchDarkly and PostHog so GA rollouts trigger authenticated captures
// and marketing release drafts alongside code deployments.
package featureflags

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

var zeroPercentPattern = regexp.MustCompile(`(?:^|[^0-9])0%`)

const (
	ProviderLaunchDarkly = "launchdarkly"
	ProviderPostHog      = "posthog"
)

var (
	ErrUnsupportedProvider = errors.New("unsupported feature flag provider")
	ErrInvalidSignature    = errors.New("invalid feature flag webhook signature")
	ErrNotGARollout        = errors.New("event is not a general-availability rollout")
)

// RolloutEvent is the normalized feature-flag rollout payload turned into a
// Shots release source event.
type RolloutEvent struct {
	Provider    string
	DeliveryID  string
	FlagKey     string
	FlagName    string
	Environment string
	Description string
	Tags        []string
	OccurredAt  time.Time
}

// ValidProvider reports whether provider is supported.
func ValidProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case ProviderLaunchDarkly, ProviderPostHog:
		return true
	default:
		return false
	}
}

// VerifySignature validates the HMAC-SHA256 hex digest in X-LD-Signature
// (LaunchDarkly) or X-PostHog-Signature (PostHog).
func VerifySignature(provider string, secret string, signatureHeader string, body []byte) error {
	if !ValidProvider(provider) {
		return ErrUnsupportedProvider
	}
	if strings.TrimSpace(secret) == "" {
		return ErrInvalidSignature
	}
	sig := strings.TrimSpace(signatureHeader)
	sig = strings.TrimPrefix(sig, "sha256=")
	sig = strings.TrimPrefix(sig, "SHA256=")
	if sig == "" {
		return ErrInvalidSignature
	}
	wantMAC := hmac.New(sha256.New, []byte(secret))
	wantMAC.Write(body)
	expected := hex.EncodeToString(wantMAC.Sum(nil))
	if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(expected)) {
		return ErrInvalidSignature
	}
	return nil
}

// ParseRollout normalizes a LaunchDarkly or PostHog webhook body into a
// RolloutEvent when the change represents turning on / rolling out a flag.
func ParseRollout(provider string, body []byte, targetEnv string) (*RolloutEvent, error) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case ProviderLaunchDarkly:
		return parseLaunchDarkly(body, targetEnv)
	case ProviderPostHog:
		return parsePostHog(body, targetEnv)
	default:
		return nil, ErrUnsupportedProvider
	}
}

func parseLaunchDarkly(body []byte, targetEnv string) (*RolloutEvent, error) {
	var payload struct {
		ID          string   `json:"_id"`
		Date        int64    `json:"date"`
		TitleVerb   string   `json:"titleVerb"`
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Tags        []string `json:"tags"`
		Accesses    []struct {
			Action    string   `json:"action"`
			Resources []string `json:"resources"`
		} `json:"accesses"`
		Target struct {
			Name      string   `json:"name"`
			Resources []string `json:"resources"`
			Tags      []string `json:"tags"`
		} `json:"target"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	verb := strings.ToLower(strings.TrimSpace(payload.TitleVerb + " " + payload.Title))
	for _, neg := range []string{"turned off", "turned the flag off", "disabled", "archived", "deleted", "removed"} {
		if strings.Contains(verb, neg) {
			return nil, ErrNotGARollout
		}
	}
	if zeroPercentPattern.MatchString(verb) {
		return nil, ErrNotGARollout
	}
	positiveVerb := strings.Contains(verb, "turned on") || strings.Contains(verb, "turned the flag on") ||
		strings.Contains(verb, "enabled") || strings.Contains(verb, "100%")
	hasRolloutAction := false
	allResources := append([]string(nil), payload.Target.Resources...)
	for _, acc := range payload.Accesses {
		allResources = append(allResources, acc.Resources...)
		act := strings.ToLower(acc.Action)
		if act == "updateon" || act == "updatefallthroughwithweightorrollout" {
			hasRolloutAction = true
		}
	}
	if !positiveVerb && !(hasRolloutAction && strings.TrimSpace(payload.TitleVerb+payload.Title) == "") {
		return nil, ErrNotGARollout
	}
	flagKey := extractLDResource(allResources, ":flag/")
	if flagKey == "" {
		flagKey = strings.TrimSpace(payload.Target.Name)
	}
	if flagKey == "" {
		return nil, ErrNotGARollout
	}
	wantEnv := strings.ToLower(strings.TrimSpace(targetEnv))
	if wantEnv == "" {
		wantEnv = "production"
	}
	eventEnv := strings.ToLower(extractLDResource(allResources, ":env/"))
	if eventEnv != "" && eventEnv != wantEnv {
		return nil, ErrNotGARollout
	}
	env := wantEnv
	if eventEnv != "" {
		env = eventEnv
	}
	ts := time.Now().UTC()
	if payload.Date > 0 {
		ts = time.UnixMilli(payload.Date).UTC()
	}
	name := strings.TrimSpace(payload.Target.Name)
	if name == "" {
		name = flagKey
	}
	tags := normalizeTags(append(payload.Tags, payload.Target.Tags...))
	return &RolloutEvent{
		Provider:    ProviderLaunchDarkly,
		DeliveryID:  payload.ID,
		FlagKey:     flagKey,
		FlagName:    name,
		Environment: env,
		Description: strings.TrimSpace(payload.Title + "\n" + payload.Description),
		Tags:        tags,
		OccurredAt:  ts,
	}, nil
}

func extractLDResource(resources []string, marker string) string {
	for _, r := range resources {
		if idx := strings.Index(r, marker); idx >= 0 {
			rest := r[idx+len(marker):]
			if end := strings.IndexAny(rest, ";:"); end >= 0 {
				rest = rest[:end]
			}
			if trimmed := strings.TrimSpace(rest); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func parsePostHog(body []byte, targetEnv string) (*RolloutEvent, error) {
	var payload struct {
		ID          string `json:"id"`
		Event       string `json:"event"`
		Timestamp   string `json:"timestamp"`
		Environment string `json:"environment"`
		Properties  struct {
			Key               string   `json:"key"`
			Name              string   `json:"name"`
			Active            *bool    `json:"active"`
			RolloutPercentage *int     `json:"rollout_percentage"`
			Environment       string   `json:"environment"`
			Tags              []string `json:"tags"`
		} `json:"properties"`
		Flag struct {
			Key               string   `json:"key"`
			Name              string   `json:"name"`
			Active            *bool    `json:"active"`
			RolloutPercentage *int     `json:"rollout_percentage"`
			Environment       string   `json:"environment"`
			Tags              []string `json:"tags"`
		} `json:"flag"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	key := firstNonEmpty(payload.Flag.Key, payload.Properties.Key)
	name := firstNonEmpty(payload.Flag.Name, payload.Properties.Name, key)
	active := payload.Flag.Active
	if active == nil {
		active = payload.Properties.Active
	}
	pct := payload.Flag.RolloutPercentage
	if pct == nil {
		pct = payload.Properties.RolloutPercentage
	}
	if key == "" || active == nil || !*active {
		return nil, ErrNotGARollout
	}
	if pct == nil || *pct < 100 {
		return nil, ErrNotGARollout
	}
	wantEnv := strings.ToLower(strings.TrimSpace(targetEnv))
	if wantEnv == "" {
		wantEnv = "production"
	}
	eventEnv := strings.ToLower(firstNonEmpty(payload.Flag.Environment, payload.Properties.Environment, payload.Environment))
	if eventEnv != "" && eventEnv != wantEnv {
		return nil, ErrNotGARollout
	}
	env := firstNonEmpty(eventEnv, wantEnv)
	ts := time.Now().UTC()
	if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(payload.Timestamp)); err == nil {
		ts = parsed.UTC()
	}
	tags := normalizeTags(append(payload.Flag.Tags, payload.Properties.Tags...))
	return &RolloutEvent{
		Provider:    ProviderPostHog,
		DeliveryID:  payload.ID,
		FlagKey:     key,
		FlagName:    name,
		Environment: env,
		Description: "PostHog feature flag " + name + " (" + key + ") rolled out to 100%.",
		Tags:        tags,
		OccurredAt:  ts,
	}, nil
}

func normalizeTags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		v := strings.ToLower(strings.TrimSpace(t))
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
