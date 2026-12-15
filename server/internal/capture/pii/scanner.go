// Package pii scans extracted visible page text for accidentally exposed
// credentials, API keys, payment cards, and unmasked private emails before a
// captured screenshot is attached to customer-facing marketing drafts.
//
// Findings return ONLY category identifiers — raw secret values are never
// retained, returned, or logged.
package pii

import (
	"regexp"
	"slices"
	"strings"
)

type patternRule struct {
	Category string
	Pattern  *regexp.Regexp
}

const maxScanBytes = 2 << 20

var secretRules = []patternRule{
	{Category: "aws_access_key", Pattern: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{Category: "stripe_live_key", Pattern: regexp.MustCompile(`\b(?:sk|rk)_live_[0-9a-zA-Z]{20,}\b`)},
	{Category: "github_token", Pattern: regexp.MustCompile(`\b(?:ghp_[0-9a-zA-Z]{36}|gho_[0-9a-zA-Z]{36}|github_pat_[0-9a-zA-Z_]{40,})\b`)},
	{Category: "ai_provider_key", Pattern: regexp.MustCompile(`\b(?:sk-or-v1-[0-9a-zA-Z_-]{20,}|sk-ant-[0-9a-zA-Z_-]{20,}|sk-proj-[0-9a-zA-Z_-]{20,})\b`)},
	{Category: "shots_credential", Pattern: regexp.MustCompile(`\b(?:ss_|shc_|pcs_)[0-9a-zA-Z_-]{16,}\b`)},
	{Category: "google_api_key", Pattern: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}\b`)},
	{Category: "webhook_secret", Pattern: regexp.MustCompile(`\bwhsec_[0-9a-zA-Z_-]{16,}\b`)},
	{Category: "huggingface_token", Pattern: regexp.MustCompile(`\bhf_[0-9a-zA-Z]{20,}\b`)},
	{Category: "resend_api_key", Pattern: regexp.MustCompile(`\bre_[0-9a-zA-Z_]{20,}\b`)},
	{Category: "sendgrid_api_key", Pattern: regexp.MustCompile(`\bSG\.[0-9a-zA-Z_-]{16,}\.[0-9a-zA-Z_-]{16,}\b`)},
	{Category: "database_url", Pattern: regexp.MustCompile(`(?i)\bpostgres(?:ql)?://[^:\s/]+:[^@\s]+@`)},
	{Category: "slack_token", Pattern: regexp.MustCompile(`\bxox[baprs]-[0-9a-zA-Z-]{16,}\b`)},
	{Category: "jwt_bearer_token", Pattern: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)},
	{Category: "private_key_pem", Pattern: regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
	{Category: "ssn", Pattern: regexp.MustCompile(`\b(?:00[1-9]|0[1-9]\d|[1-5]\d\d|6[0-5]\d|66[0-5]|66[7-9]|6[7-9]\d|[78]\d\d)-(?:0[1-9]|[1-9]\d)-(?:000[1-9]|00[1-9]\d|0[1-9]\d\d|[1-9]\d\d\d)\b`)},
}

var (
	cardCandidate = regexp.MustCompile(`\b(?:\d[ -]*?){13,19}\b`)
	emailPattern  = regexp.MustCompile(`(?i)\b[a-z0-9._%+\-]+@([a-z0-9.\-]+\.[a-z]{2,})\b`)
)

// SafeSyntheticDomains are placeholder demo domains permitted in marketing screenshots.
var SafeSyntheticDomains = []string{
	"example.com", "example.org", "example.net", "acme.io", "acme.com", "demo.local", "shots.demo",
}

// ScanOptions configures optional allowlists (for example the connection's
// explicitly approved synthetic demo domains or exact demo account email).
type ScanOptions struct {
	AllowedEmailDomains []string
	AllowedEmails       []string
}

// ScanText inspects visible DOM text and returns sorted unique finding category
// names (never raw values).
func ScanText(text string, opts ScanOptions) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if len(text) > maxScanBytes {
		text = strings.ToValidUTF8(text[:maxScanBytes], "")
	}
	found := map[string]bool{}
	for _, rule := range secretRules {
		if rule.Pattern.MatchString(text) {
			found[rule.Category] = true
		}
	}
	for _, candidate := range cardCandidate.FindAllString(text, -1) {
		digits := stripNonDigits(candidate)
		if validCardIIN(digits) && luhnValid(digits) {
			found["payment_card"] = true
			break
		}
	}
	allowedDomains := append(slices.Clone(SafeSyntheticDomains), opts.AllowedEmailDomains...)
	allowedEmails := make(map[string]struct{}, len(opts.AllowedEmails))
	for _, email := range opts.AllowedEmails {
		if normalized := strings.ToLower(strings.TrimSpace(email)); normalized != "" {
			allowedEmails[normalized] = struct{}{}
		}
	}
	for _, match := range emailPattern.FindAllStringSubmatch(text, -1) {
		if len(match) < 2 {
			continue
		}
		full := strings.ToLower(strings.TrimSpace(match[0]))
		if _, ok := allowedEmails[full]; ok {
			continue
		}
		domain := strings.ToLower(strings.TrimSpace(match[1]))
		if !domainAllowed(domain, allowedDomains) {
			found["unmasked_email"] = true
			break
		}
	}
	if len(found) == 0 {
		return nil
	}
	out := make([]string, 0, len(found))
	for k := range found {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func domainAllowed(domain string, allowed []string) bool {
	for _, d := range allowed {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" && (domain == d || strings.HasSuffix(domain, "."+d)) {
			return true
		}
	}
	return false
}

func stripNonDigits(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func validCardIIN(digits string) bool {
	n := len(digits)
	switch {
	case n == 16 && digits[0] == '4':
		return true // Visa 16-digit
	case n == 15 && (strings.HasPrefix(digits, "34") || strings.HasPrefix(digits, "37")):
		return true // American Express
	case n == 16 && digits[0] == '5' && digits[1] >= '1' && digits[1] <= '5':
		return true // Mastercard 51-55
	case n == 16 && len(digits) >= 4 && digits[:4] >= "2221" && digits[:4] <= "2720":
		return true // Mastercard 2221-2720
	case n == 16 && (strings.HasPrefix(digits, "6011") || strings.HasPrefix(digits, "65")):
		return true // Discover
	default:
		return false
	}
}

func luhnValid(digits string) bool {
	sum := 0
	alt := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum > 0 && sum%10 == 0
}
