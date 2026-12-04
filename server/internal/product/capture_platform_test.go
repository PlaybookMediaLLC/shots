package product

import (
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
)

func TestRunnerTokenHashingAndVerification(t *testing.T) {
	token := "shr_0123456789abcdef0123456789abcdef"
	h1, err := hashRunnerToken(token)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := hashRunnerToken(token)
	if err != nil {
		t.Fatal(err)
	}
	if h1 == h2 {
		t.Fatal("expected distinct random salts per hash")
	}
	if !verifyRunnerToken(h1, token) || !verifyRunnerToken(h2, token) {
		t.Fatal("expected valid token to verify")
	}
	if verifyRunnerToken(h1, token+"x") {
		t.Fatal("wrong token must fail verification")
	}
	if verifyRunnerToken("plaintext", token) {
		t.Fatal("unprefixed hash must fail verification")
	}
}

func TestAccessHeaderAndHostPatternValidation(t *testing.T) {
	normalized, scopes, err := validateAccessHeaders([]browser.AccessHeader{
		{Name: " x-vercel-protection-bypass ", Value: "tok_123", TargetHosts: []string{" *.VERCEL.APP ", "staging.example.com"}},
	})
	if err != nil {
		t.Fatalf("expected valid access headers, got %v", err)
	}
	if len(scopes) != 2 || normalized[0].Name != "x-vercel-protection-bypass" || normalized[0].TargetHosts[0] != "*.vercel.app" {
		t.Fatalf("unexpected normalized headers=%+v scopes=%+v", normalized, scopes)
	}

	if _, _, err := validateAccessHeaders([]browser.AccessHeader{
		{Name: "Cookie", Value: "sid=1", TargetHosts: []string{"staging.example.com"}},
	}); err == nil {
		t.Fatal("forbidden Cookie header must be rejected")
	}

	pats, err := normalizeHostPatterns([]string{"*.vercel.app", "STAGING.EXAMPLE.COM", "*.vercel.app"})
	if err != nil || len(pats) != 2 {
		t.Fatalf("unexpected normalized patterns: %+v err=%v", pats, err)
	}
	if _, err := normalizeHostPatterns([]string{"http://bad.example.com"}); err == nil {
		t.Fatal("scheme in host pattern must be rejected")
	}

	for _, good := range []string{"staging.internal", "*.corp.example.internal", "app-01.vpc.local"} {
		if !validPrivateHostPattern(good) {
			t.Fatalf("expected valid private host pattern %q", good)
		}
	}
	for _, bad := range []string{"", "*", "*.com", "*evil.com", "bad host", "http://a.internal", "a.*.internal"} {
		if validPrivateHostPattern(bad) {
			t.Fatalf("expected invalid private host pattern %q to be rejected", bad)
		}
	}

	if !matchesFlagTagFilter(nil, nil) {
		t.Fatal("empty tag filter should match all events")
	}
	if !matchesFlagTagFilter([]string{"marketing", "ga"}, []string{"GA", "release"}) {
		t.Fatal("case-insensitive tag overlap should match")
	}
	if matchesFlagTagFilter([]string{"marketing"}, []string{"internal"}) {
		t.Fatal("disjoint tags must not match")
	}

	// Valid AWS KMS ARN, alias, and UUID formats.
	for _, good := range []string{
		"arn:aws:kms:us-east-1:123456789012:key/1234abcd-12ab-34cd-56ef-1234567890ab",
		"alias/shots-tenant-acme",
		"1234abcd-12ab-34cd-56ef-1234567890ab",
	} {
		if !kmsKeyPattern.MatchString(good) {
			t.Fatalf("expected valid KMS key id %q", good)
		}
	}
	if kmsKeyPattern.MatchString("not a key; rm -rf /") {
		t.Fatal("invalid KMS key must be rejected")
	}
}
