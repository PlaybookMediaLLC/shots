package pii

import (
	"slices"
	"strings"
	"testing"
)

func TestScanTextDetectsSecretsWithoutEchoingValues(t *testing.T) {
	awsKey := "AKIA" + "IOSFODNN7EXAMPLE"
	stripeKey := "sk_live_" + "1234567890abcdefghijklmn"
	secretSample := "Settings key " + awsKey + " and Stripe " + stripeKey + " and user jane@private-corp.com"
	findings := ScanText(secretSample, ScanOptions{})
	for _, want := range []string{"aws_access_key", "stripe_live_key", "unmasked_email"} {
		if !slices.Contains(findings, want) {
			t.Errorf("missing finding %q in %v", want, findings)
		}
	}
	for _, f := range findings {
		if strings.Contains(f, "AKIA") || strings.Contains(f, "sk_live_") || strings.Contains(f, "jane") {
			t.Fatalf("finding leaked raw value: %q", f)
		}
	}

	// Synthetic demo emails on safe domains must not false-positive.
	clean := "Welcome back, alex@acme.io! Total revenue $12,450 this month."
	if got := ScanText(clean, ScanOptions{}); len(got) != 0 {
		t.Fatalf("unexpected findings on clean synthetic copy: %v", got)
	}

	// Exact configured demo account email is allowed, while another email on the same domain is still caught.
	if got := ScanText("Signed in as demo@customer-corp.com", ScanOptions{AllowedEmails: []string{"demo@customer-corp.com"}}); len(got) != 0 {
		t.Fatalf("expected configured demo email to be allowed, got %v", got)
	}
	if got := ScanText("Signed in as demo@customer-corp.com viewing ceo@customer-corp.com", ScanOptions{AllowedEmails: []string{"demo@customer-corp.com"}}); !slices.Contains(got, "unmasked_email") {
		t.Fatalf("expected unmasked non-demo email on same domain to be flagged, got %v", got)
	}
	if got := ScanText("Signed in as alice@sandbox.customer.test", ScanOptions{AllowedEmailDomains: []string{"sandbox.customer.test"}}); len(got) != 0 {
		t.Fatalf("expected AllowedEmailDomains to allow sandbox email, got %v", got)
	}

	// 13-digit Unix ms timestamps / numeric IDs that happen to pass Luhn must NOT trigger payment_card.
	if got := ScanText("Order #1733200000125 created at 1733200000125", ScanOptions{}); slices.Contains(got, "payment_card") {
		t.Fatalf("13-digit numeric timestamp should not false-positive as payment card: %v", got)
	}
	// Real Visa/Amex IIN Luhn-valid numbers MUST trigger payment_card.
	if got := ScanText("Card 4242 4242 4242 4242 charged", ScanOptions{}); !slices.Contains(got, "payment_card") {
		t.Fatalf("expected Visa card number to trigger payment_card, got %v", got)
	}
	if got := ScanText("Amex 3782-822463-10005", ScanOptions{}); !slices.Contains(got, "payment_card") {
		t.Fatalf("expected Amex card number to trigger payment_card, got %v", got)
	}

	// GitHub PAT, AI provider key, Slack token, JWT bearer token, PEM key, and extended credentials/PII.
	tokenSamples := []struct {
		text string
		want string
	}{
		{"token " + "ghp_" + "1234567890abcdefghijklmnopqrstuvwxyz", "github_token"},
		{"key " + "sk-proj-" + "1234567890abcdefghijklmnop", "ai_provider_key"},
		{"openrouter " + "sk-or-v1-" + "1234567890abcdefghijklmnop", "ai_provider_key"},
		{"shots " + "ss_" + "1234567890abcdefghij", "shots_credential"},
		{"code " + "shc_" + "1234567890abcdefghij", "shots_credential"},
		{"client " + "pcs_" + "1234567890abcdefghij", "shots_credential"},
		{"gcp " + "AIza" + "SyDaGmWKa4JsXZ-HjGw7ISLn_3namBGewQe", "google_api_key"},
		{"webhook " + "whsec_" + "1234567890abcdefghij", "webhook_secret"},
		{"hf " + "hf_" + "1234567890abcdefghijklmnop", "huggingface_token"},
		{"resend " + "re_" + "1234567890abcdefghijklmnop", "resend_api_key"},
		{"sendgrid " + "SG." + "1234567890abcdef." + "1234567890abcdef", "sendgrid_api_key"},
		{"dsn postgres://" + "admin:supersecret@db.internal:5432/prod", "database_url"},
		{"ssn 123-45-6789", "ssn"},
		{"slack " + "xoxb-" + "1234567890-1234567890-abcdefghijklmnopqrstuvwx", "slack_token"},
		{"Authorization: Bearer " + "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9" + ".eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcDEF123456", "jwt_bearer_token"},
		{"-----BEGIN " + "PRIVATE KEY-----", "private_key_pem"},
	}
	for _, tc := range tokenSamples {
		if got := ScanText(tc.text, ScanOptions{}); !slices.Contains(got, tc.want) {
			t.Errorf("sample %q: expected %q, got %v", tc.want, tc.want, got)
		}
	}

	// Emails and cards past the old 50/20 match-count caps must still be detected.
	manySafeEmails := strings.Repeat("demo@acme.io ", 60) + "private@customer-corp.com"
	if got := ScanText(manySafeEmails, ScanOptions{}); !slices.Contains(got, "unmasked_email") {
		t.Fatalf("expected unmasked_email past 50 safe emails, got %v", got)
	}
	manyNumericIDs := strings.Repeat("1733200000125 ", 30) + "4242 4242 4242 4242"
	if got := ScanText(manyNumericIDs, ScanOptions{}); !slices.Contains(got, "payment_card") {
		t.Fatalf("expected payment_card past 20 numeric candidates, got %v", got)
	}
}
