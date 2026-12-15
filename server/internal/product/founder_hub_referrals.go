package product

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

const referralSlotLimit = 12

type FounderHubReferralClaim struct {
	Claimed bool `json:"claimed"`
}

type founderHubReferralInvite struct {
	ID                string  `json:"id"`
	Slot              int     `json:"slot"`
	Policy            string  `json:"policy"`
	AcceptedAt        *string `json:"accepted_at"`
	TrialStartedAt    *string `json:"trial_started_at"`
	RewardAppliedAt   *string `json:"reward_applied_at"`
	ExtendedUntil     *string `json:"extended_until"`
	LegacyAmountCents *int    `json:"legacy_amount_cents"`
	Status            string  `json:"status"`
}

type founderHubReferralSummary struct {
	Enabled      bool                       `json:"enabled"`
	Eligible     bool                       `json:"eligible"`
	Code         *string                    `json:"code"`
	Accepted     int                        `json:"accepted"`
	Remaining    int                        `json:"remaining"`
	MonthsEarned int                        `json:"months_earned"`
	Invites      []founderHubReferralInvite `json:"invites"`
}

// FounderHubReferralSummary reads referral program state from Shots-owned
// `platform_referral_link` and `platform_referral_claim` tables.
func (c *Configuration) FounderHubReferralSummary(ctx context.Context, actor Actor) (json.RawMessage, error) {
	ctx = ensureActorViewer(ctx, actor)
	if !actor.IsSession() {
		return nil, publishing.ErrForbidden
	}
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return nil, err
	}
	var code string
	err := c.client.PlatformQuery(ctx, `SELECT code FROM platform_referral_link WHERE user_id = $1`, []any{actor.UserID}, func(row entsql.ColumnScanner) error {
		return row.Scan(&code)
	})
	if err != nil {
		return nil, err
	}
	if code == "" {
		raw := make([]byte, 12)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		candidate := hex.EncodeToString(raw)
		if err := c.client.PlatformQuery(ctx, `
			INSERT INTO platform_referral_link (user_id, code)
			VALUES ($1, $2)
			ON CONFLICT (user_id) DO UPDATE SET user_id = EXCLUDED.user_id
			RETURNING code`, []any{actor.UserID, candidate}, func(row entsql.ColumnScanner) error {
			return row.Scan(&code)
		}); err != nil {
			return nil, err
		}
	}

	invites := []founderHubReferralInvite{}
	monthsEarned := 0
	slot := 0
	if err := c.client.PlatformQuery(ctx, `
		SELECT id::text, status, reward_months, created_at, rewarded_at
		FROM platform_referral_claim
		WHERE referrer_user_id = $1
		ORDER BY created_at ASC`, []any{actor.UserID}, func(row entsql.ColumnScanner) error {
		var id, status string
		var rewardMonths int
		var createdAt time.Time
		var rewardedAt sql.NullTime
		if err := row.Scan(&id, &status, &rewardMonths, &createdAt, &rewardedAt); err != nil {
			return err
		}
		slot++
		acceptedAt := createdAt.UTC().Format(time.RFC3339)
		inviteStatus := "accepted"
		var rewardApplied *string
		if status == "rewarded" {
			inviteStatus = "applied"
			monthsEarned += rewardMonths
			if rewardedAt.Valid {
				formatted := rewardedAt.Time.UTC().Format(time.RFC3339)
				rewardApplied = &formatted
			}
		}
		invites = append(invites, founderHubReferralInvite{
			ID:              id,
			Slot:            slot,
			Policy:          "trial_month",
			AcceptedAt:      &acceptedAt,
			RewardAppliedAt: rewardApplied,
			Status:          inviteStatus,
		})
		return nil
	}); err != nil {
		return nil, err
	}

	remaining := referralSlotLimit - len(invites)
	if remaining < 0 {
		remaining = 0
	}
	summary := founderHubReferralSummary{
		Enabled:      true,
		Eligible:     true,
		Code:         &code,
		Accepted:     len(invites),
		Remaining:    remaining,
		MonthsEarned: monthsEarned,
		Invites:      invites,
	}
	return json.Marshal(summary)
}

// ClaimFounderHubReferral records a one-time referral claim in Shots' database.
func (c *Configuration) ClaimFounderHubReferral(ctx context.Context, actor Actor, code string) (*FounderHubReferralClaim, error) {
	ctx = ensureActorViewer(ctx, actor)
	if !actor.IsSession() {
		return nil, publishing.ErrForbidden
	}
	decoded, err := hex.DecodeString(code)
	if err != nil || len(decoded) != 12 || strings.ToLower(code) != code {
		return nil, ErrInvalidInput
	}
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return nil, err
	}
	var referrerUserID string
	if err := c.client.PlatformQuery(ctx, `SELECT user_id FROM platform_referral_link WHERE code = $1`, []any{code}, func(row entsql.ColumnScanner) error {
		return row.Scan(&referrerUserID)
	}); err != nil {
		return nil, err
	}
	if referrerUserID == "" || referrerUserID == actor.UserID {
		return &FounderHubReferralClaim{Claimed: false}, nil
	}
	var claimedID string
	if err := c.client.PlatformQuery(ctx, `
		INSERT INTO platform_referral_claim (referrer_user_id, referred_user_id, code)
		SELECT $1, $2, $3
		WHERE (SELECT count(*) FROM platform_referral_claim WHERE referrer_user_id = $1) < $4
		ON CONFLICT (referred_user_id) DO NOTHING
		RETURNING id::text`, []any{referrerUserID, actor.UserID, code, referralSlotLimit}, func(row entsql.ColumnScanner) error {
		return row.Scan(&claimedID)
	}); err != nil {
		return nil, err
	}
	return &FounderHubReferralClaim{Claimed: claimedID != ""}, nil
}

func mapHubClientError(err error) error {
	switch {
	case errors.Is(err, hubclient.ErrForbidden):
		return publishing.ErrForbidden
	case errors.Is(err, hubclient.ErrInvalid):
		return ErrInvalidInput
	case errors.Is(err, hubclient.ErrConflict):
		return publishing.ErrConflict
	case errors.Is(err, hubclient.ErrUnavailable):
		return ErrStorageUnavailable
	default:
		return err
	}
}
