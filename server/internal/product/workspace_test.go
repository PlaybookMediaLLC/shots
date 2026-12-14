package product

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceAIProviderKeyCryptoAndHelpers(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	otherKey := []byte("fedcba9876543210fedcba9876543210")
	const secret = "sk-or-v1-secretkey1234567890abcd"

	sealedA, err := sealWorkspaceAIKey(key, "org_a", secret)
	if err != nil {
		t.Fatalf("seal failed: %v", err)
	}
	sealedB, err := sealWorkspaceAIKey(key, "org_a", secret)
	if err != nil {
		t.Fatalf("second seal failed: %v", err)
	}
	if sealedA == sealedB {
		t.Fatal("fresh nonces must produce distinct ciphertexts")
	}
	if strings.Contains(sealedA, secret) {
		t.Fatal("sealed output must not contain plaintext")
	}
	opened, err := openWorkspaceAIKey(key, "org_a", sealedA)
	if err != nil || opened != secret {
		t.Fatalf("open=%q err=%v", opened, err)
	}
	if _, err := openWorkspaceAIKey(key, "org_b", sealedA); !errors.Is(err, ErrAIKeyDecryptionFailed) {
		t.Fatalf("wrong org AAD expected ErrAIKeyDecryptionFailed got %v", err)
	}
	if _, err := openWorkspaceAIKey(otherKey, "org_a", sealedA); !errors.Is(err, ErrAIKeyDecryptionFailed) {
		t.Fatalf("wrong key expected ErrAIKeyDecryptionFailed got %v", err)
	}
	for _, malformed := range []string{"", "nodot", "a.b.c", "!!!.abc", "abc.!!!", "AAAA.BBBB"} {
		if _, err := openWorkspaceAIKey(key, "org_a", malformed); !errors.Is(err, ErrAIKeyDecryptionFailed) {
			t.Fatalf("malformed %q expected ErrAIKeyDecryptionFailed got %v", malformed, err)
		}
	}
	if _, err := sealWorkspaceAIKey(nil, "org_a", secret); !errors.Is(err, ErrAIKeyEncryptionUnavailable) {
		t.Fatalf("missing key seal expected ErrAIKeyEncryptionUnavailable got %v", err)
	}
	if _, err := openWorkspaceAIKey([]byte("short"), "org_a", sealedA); !errors.Is(err, ErrAIKeyEncryptionUnavailable) {
		t.Fatalf("short key open expected ErrAIKeyEncryptionUnavailable got %v", err)
	}

	if got := formatAPIKeyHint("sk-or-v1-1234567890abcd"); got != "sk-or-…abcd" {
		t.Fatalf("sk-or hint=%q", got)
	}
	if got := formatAPIKeyHint("sk-proj-1234567890wxyz"); got != "sk-…wxyz" {
		t.Fatalf("sk hint=%q", got)
	}
	if got := formatAPIKeyHint("opaque-key-1234567890efgh"); got != "…efgh" {
		t.Fatalf("opaque hint=%q", got)
	}

	for _, valid := range []string{"sk-or-" + strings.Repeat("a", 10), "sk-or-" + strings.Repeat("z", 506), secret} {
		if !validAIProviderAPIKey(valid) {
			t.Fatalf("expected valid key len=%d", len(valid))
		}
	}
	for _, invalid := range []string{strings.Repeat("a", 16), "sk-proj-1234567890abcdef", "sk-or-" + strings.Repeat("a", 9), "sk-or-" + strings.Repeat("a", 507), "sk-or-v1-has space 123456", "sk-or-v1-newline\n12345678", "sk-or-v1-utf8-é-12345678"} {
		if validAIProviderAPIKey(invalid) {
			t.Fatalf("expected invalid key %q", invalid)
		}
	}

	// Key rotation and webhookKey fallback: rows sealed with webhookKey or
	// previous AI key still decrypt seamlessly once PLATFORM_AI_KEY_ENCRYPTION_KEY is set.
	legacyKey := []byte("legacywebhookkey1234567890abcdef")
	sealedLegacy, err := sealWorkspaceAIKey(legacyKey, "org_a", secret)
	if err != nil {
		t.Fatalf("seal legacy: %v", err)
	}
	sealedPrev, err := sealWorkspaceAIKey(otherKey, "org_a", secret)
	if err != nil {
		t.Fatalf("seal prev: %v", err)
	}
	cfg := (&Configuration{webhookKey: legacyKey}).WithAIKeyEncryptionKeys(key, otherKey)
	for _, sealed := range []string{sealedA, sealedPrev, sealedLegacy} {
		if got, err := cfg.openWorkspaceAIKeyWithFallback("org_a", sealed); err != nil || got != secret {
			t.Fatalf("fallback open got=%q err=%v", got, err)
		}
	}

	defaults := map[string]any{
		"default": map[string]any{"tier": "balanced", "effort": "medium"},
		"editors": map[string]any{"tier": "fast", "effort": "low"},
		"writing": map[string]any{"tier": "deep", "effort": "high"},
	}
	if !aiDefaultsContainBYOKTier(defaults) {
		t.Fatal("expected BYOK tier detection")
	}
	stripped := stripBYOKTiersFromDefaults(defaults)
	if aiDefaultsContainBYOKTier(stripped) || len(stripped) != 1 || stripped["editors"] == nil {
		t.Fatalf("unexpected stripped defaults: %+v", stripped)
	}
}

func TestRedactLaunchSummaryAndSecretText(t *testing.T) {
	raw := json.RawMessage(`{
		"note": "use sk-or-v1-secretkey1234567890abcd and Bearer eyJhbGciOiJIUzI1NiJ9 and postgres://user:pass123@db.internal/app",
		"providerSecretValue": "top-secret",
		"token": "bare-token-abc",
		"access_token": "access-abc",
		"accessToken": "camel-access-def",
		"refresh_token": "refresh-ghi",
		"api_token": "api-jkl",
		"mcp-token": "mcp-mno",
		"inputTokens": 42,
		"outputTokens": 12,
		"tokensUsed": 54,
		"totalTokens": 54,
		"designTokens": ["primary"],
		"colorTokens": {"bg": "#ffffff"},
		"tokenBudget": 1000,
		"nested": {"dbConnectionString": "hidden", "safe": "ok"}
	}`)
	redacted, ok := redactLaunchSummary(raw)
	if !ok {
		t.Fatal("expected valid json")
	}
	text := string(redacted)
	for _, leaked := range []string{"sk-or-v1-", "eyJhbGci", "pass123", "top-secret", "hidden", "bare-token-abc", "access-abc", "camel-access-def", "refresh-ghi", "api-jkl", "mcp-mno"} {
		if strings.Contains(text, leaked) {
			t.Fatalf("leaked %q in %s", leaked, text)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(redacted, &parsed); err != nil {
		t.Fatal(err)
	}
	for _, secretKey := range []string{"token", "access_token", "accessToken", "refresh_token", "api_token", "mcp-token"} {
		if parsed[secretKey] != "[redacted]" {
			t.Errorf("expected %s to be redacted, got %#v", secretKey, parsed[secretKey])
		}
	}
	if parsed["inputTokens"] != float64(42) || parsed["outputTokens"] != float64(12) ||
		parsed["tokensUsed"] != float64(54) || parsed["totalTokens"] != float64(54) ||
		parsed["tokenBudget"] != float64(1000) {
		t.Fatalf("benign numeric token metrics were clobbered: %s", text)
	}
	if dt, ok := parsed["designTokens"].([]any); !ok || len(dt) != 1 || dt[0] != "primary" {
		t.Fatalf("designTokens corrupted: %#v", parsed["designTokens"])
	}
	if ct, ok := parsed["colorTokens"].(map[string]any); !ok || ct["bg"] != "#ffffff" {
		t.Fatalf("colorTokens corrupted: %#v", parsed["colorTokens"])
	}
	if !strings.Contains(text, `"safe":"ok"`) {
		t.Fatalf("safe field corrupted: %s", text)
	}
}

type fakeQuotaCounter struct {
	counts map[string]int
	err    error
}

func (f *fakeQuotaCounter) Increment(_ context.Context, key string, amount int, _ time.Duration) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	if f.counts == nil {
		f.counts = map[string]int{}
	}
	f.counts[key] += amount
	return f.counts[key], nil
}

func TestVoiceDraftRateLimit(t *testing.T) {
	cfg := &Configuration{}
	if err := cfg.checkVoiceDraftRateLimit(context.Background(), "org-1"); err != nil {
		t.Fatalf("nil quota counter should pass, got %v", err)
	}
	counter := &fakeQuotaCounter{}
	cfg.WithQuotaCounter(counter)
	for i := 0; i < voiceDraftPerOrgHour; i++ {
		if err := cfg.checkVoiceDraftRateLimit(context.Background(), "org-1"); err != nil {
			t.Fatalf("call %d failed: %v", i+1, err)
		}
	}
	var exceeded *QuotaExceededError
	if err := cfg.checkVoiceDraftRateLimit(context.Background(), "org-1"); !errors.As(err, &exceeded) || exceeded.Limit != voiceDraftPerOrgHour {
		t.Fatalf("expected QuotaExceededError after %d calls, got %v", voiceDraftPerOrgHour, err)
	}
	if counter.counts["voice-draft:org-1"] != voiceDraftPerOrgHour+1 {
		t.Fatalf("unexpected counter key/count: %+v", counter.counts)
	}
	counter.err = errors.New("redis down")
	if err := cfg.checkVoiceDraftRateLimit(context.Background(), "org-1"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited on counter error, got %v", err)
	}
}
