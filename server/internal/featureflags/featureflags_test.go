package featureflags

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
)

func signHex(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestLaunchDarklyAndPostHogRolloutVerificationAndParsing(t *testing.T) {
	ldBody := []byte(`{
		"_id": "ld_evt_1",
		"date": 1733200000000,
		"titleVerb": "turned on the flag",
		"title": "Alice turned on the flag New Billing Dashboard in production",
		"accesses": [{"action": "updateOn"}],
		"target": {"name": "New Billing Dashboard", "resources": ["proj/default:env/production:flag/new-billing-dashboard"]}
	}`)
	secret := "ld_webhook_secret_123"
	sig := signHex(secret, ldBody)
	if err := VerifySignature(ProviderLaunchDarkly, secret, sig, ldBody); err != nil {
		t.Fatalf("expected valid LD signature: %v", err)
	}
	if err := VerifySignature(ProviderLaunchDarkly, secret, "deadbeef", ldBody); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature, got %v", err)
	}
	ev, err := ParseRollout(ProviderLaunchDarkly, ldBody, "production")
	if err != nil {
		t.Fatalf("ParseRollout LD failed: %v", err)
	}
	if ev.FlagKey != "new-billing-dashboard" || ev.Environment != "production" {
		t.Fatalf("unexpected LD event: %+v", ev)
	}

	phBody := []byte(`{
		"id": "ph_evt_9",
		"event": "feature_flag_updated",
		"timestamp": "2026-12-03T12:00:00Z",
		"flag": {"key": "ai-insights-v2", "name": "AI Insights V2", "active": true, "rollout_percentage": 100}
	}`)
	phSig := "sha256=" + signHex(secret, phBody)
	if err := VerifySignature(ProviderPostHog, secret, phSig, phBody); err != nil {
		t.Fatalf("expected valid PostHog signature: %v", err)
	}
	phEv, err := ParseRollout(ProviderPostHog, phBody, "staging")
	if err != nil {
		t.Fatalf("ParseRollout PostHog failed: %v", err)
	}
	if phEv.FlagKey != "ai-insights-v2" || phEv.FlagName != "AI Insights V2" {
		t.Fatalf("unexpected PostHog event: %+v", phEv)
	}

	// Partial rollout (<100%) must not trigger GA launch capture.
	partial := []byte(`{"id":"ph_10","flag":{"key":"beta-only","active":true,"rollout_percentage":25}}`)
	if _, err := ParseRollout(ProviderPostHog, partial, "production"); !errors.Is(err, ErrNotGARollout) {
		t.Fatalf("expected ErrNotGARollout for 25%% rollout, got %v", err)
	}

	// PostHog with omitted active or rollout_percentage must NOT be treated as 100% GA.
	omittedRollout := []byte(`{"id":"ph_11","flag":{"key":"no-pct","active":true}}`)
	if _, err := ParseRollout(ProviderPostHog, omittedRollout, "production"); !errors.Is(err, ErrNotGARollout) {
		t.Fatalf("expected ErrNotGARollout when rollout_percentage omitted, got %v", err)
	}
	inactiveFlag := []byte(`{"id":"ph_12","flag":{"key":"off-flag","active":false,"rollout_percentage":100}}`)
	if _, err := ParseRollout(ProviderPostHog, inactiveFlag, "production"); !errors.Is(err, ErrNotGARollout) {
		t.Fatalf("expected ErrNotGARollout for inactive flag, got %v", err)
	}
	wrongEnvPH := []byte(`{"id":"ph_13","environment":"staging","flag":{"key":"staging-only","active":true,"rollout_percentage":100}}`)
	if _, err := ParseRollout(ProviderPostHog, wrongEnvPH, "production"); !errors.Is(err, ErrNotGARollout) {
		t.Fatalf("expected ErrNotGARollout on PostHog environment mismatch, got %v", err)
	}
	taggedPH := []byte(`{"id":"ph_14","flag":{"key":"tagged-ga","name":"Tagged GA","active":true,"rollout_percentage":100,"tags":["marketing","launch"]}}`)
	phTaggedEv, err := ParseRollout(ProviderPostHog, taggedPH, "production")
	if err != nil || len(phTaggedEv.Tags) != 2 || phTaggedEv.Tags[0] != "marketing" {
		t.Fatalf("expected PostHog tags parsed, got ev=%+v err=%v", phTaggedEv, err)
	}

	// LaunchDarkly turn-off, environment mismatch, and tag extraction.
	ldOff := []byte(`{
		"_id": "ld_evt_off",
		"titleVerb": "turned off the flag",
		"accesses": [{"action": "updateOn"}],
		"target": {"name": "Kill Switch", "resources": ["proj/default:env/production:flag/kill-switch"]}
	}`)
	if _, err := ParseRollout(ProviderLaunchDarkly, ldOff, "production"); !errors.Is(err, ErrNotGARollout) {
		t.Fatalf("expected ErrNotGARollout for LD turn-off, got %v", err)
	}
	ldWrongEnv := []byte(`{
		"_id": "ld_evt_stg",
		"titleVerb": "turned on the flag",
		"accesses": [{"action": "updateOn"}],
		"target": {"name": "Staging Flag", "resources": ["proj/default:env/staging:flag/stg-flag"]}
	}`)
	if _, err := ParseRollout(ProviderLaunchDarkly, ldWrongEnv, "production"); !errors.Is(err, ErrNotGARollout) {
		t.Fatalf("expected ErrNotGARollout for LD env mismatch, got %v", err)
	}
	ldTagged := []byte(`{
		"_id": "ld_evt_tag",
		"titleVerb": "turned on the flag",
		"accesses": [{"action": "updateOn"}],
		"target": {"name": "Hero Feature", "resources": ["proj/default:env/production:flag/hero"], "tags": ["marketing", "public"]}
	}`)
	ldTagEv, err := ParseRollout(ProviderLaunchDarkly, ldTagged, "production")
	if err != nil || len(ldTagEv.Tags) != 2 || ldTagEv.Tags[0] != "marketing" {
		t.Fatalf("expected LD tags parsed, got ev=%+v err=%v", ldTagEv, err)
	}

	// LaunchDarkly 100% rollout MUST be accepted (even when free-form description mentions "disabled"),
	// while a 0% rollout MUST be rejected as non-GA.
	ld100 := []byte(`{
		"_id": "ld_evt_100",
		"titleVerb": "updated targeting rollout to 100%",
		"title": "Alice updated targeting rollout to 100% on Smart Checkout",
		"description": "Replaces legacy disabled checkout flow.",
		"accesses": [{"action": "updateFallthroughWithWeightOrRollout"}],
		"target": {"name": "Smart Checkout", "resources": ["proj/default:env/production:flag/smart-checkout"]}
	}`)
	if ev100, err := ParseRollout(ProviderLaunchDarkly, ld100, "production"); err != nil || ev100.FlagKey != "smart-checkout" {
		t.Fatalf("expected LD 100%% rollout to succeed, got ev=%+v err=%v", ev100, err)
	}
	ldZero := []byte(`{
		"_id": "ld_evt_0",
		"titleVerb": "updated targeting rollout to 0%",
		"title": "Alice updated targeting rollout to 0% on Smart Checkout",
		"accesses": [{"action": "updateFallthroughWithWeightOrRollout"}],
		"target": {"name": "Smart Checkout", "resources": ["proj/default:env/production:flag/smart-checkout"]}
	}`)
	if _, err := ParseRollout(ProviderLaunchDarkly, ldZero, "production"); !errors.Is(err, ErrNotGARollout) {
		t.Fatalf("expected ErrNotGARollout for LD 0%% rollout, got %v", err)
	}
}
