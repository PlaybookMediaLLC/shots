// Package publicnet defines the outbound network boundary shared by fetchers and webhooks.
package publicnet

import (
	"net/netip"
	"strings"
)

var globalIPv6 = netip.MustParsePrefix("2000::/3")
var excluded = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/32"),    // Teredo embeds IPv4 destinations.
	netip.MustParsePrefix("2001:2::/48"),  // Benchmarking.
	netip.MustParsePrefix("2001:10::/28"), // ORCHID.
	netip.MustParsePrefix("2001:20::/28"), // ORCHIDv2.
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), // 6to4 embeds IPv4 destinations.
	netip.MustParsePrefix("3fff::/20"), // Documentation.
}

// IsPublic rejects private, reserved, scoped, and transition addresses. NAT64,
// IPv4-compatible addresses, and site-local IPv6 are outside globalIPv6.
func IsPublic(address netip.Addr) bool {
	if !address.IsValid() || address.Zone() != "" {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() {
		return false
	}
	if address.Is6() && !globalIPv6.Contains(address) {
		return false
	}
	for _, prefix := range excluded {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

// IsPublicHost is the single canonical Go SSRF hostname/IP-literal guard shared
// by webhooks and audit drains. It rejects empty/non-ASCII/control hosts,
// reserved local/internal suffixes, single-label internal DNS names, private or
// reserved IP literals, and non-canonical numeric/hex/octal IPv4 forms such as
// 0x7f000001, 2130706433, 0177.0.0.1, and 127.1.
func IsPublicHost(host string) bool {
	normalized := strings.TrimSpace(host)
	if len(normalized) >= 2 && normalized[0] == '[' && normalized[len(normalized)-1] == ']' {
		normalized = normalized[1 : len(normalized)-1]
	}
	normalized = strings.TrimRight(strings.ToLower(normalized), ".")
	if normalized == "" || len(normalized) > 253 {
		return false
	}
	for i := 0; i < len(normalized); i++ {
		c := normalized[i]
		if c <= 0x20 || c >= 0x7f {
			return false
		}
	}
	if addr, err := netip.ParseAddr(normalized); err == nil {
		return IsPublic(addr)
	}
	if normalized == "localhost" ||
		strings.HasSuffix(normalized, ".localhost") ||
		strings.HasSuffix(normalized, ".local") ||
		strings.HasSuffix(normalized, ".internal") ||
		!strings.Contains(normalized, ".") {
		return false
	}
	// Reject non-canonical IPv4 forms (e.g. 0177.0.0.1, 127.1, 0x7f.0.0.0x1, 169.254.0xa9fe):
	// public DNS TLDs are either >=2 ASCII letters or xn-- punycode, never starting with a digit.
	labels := strings.Split(normalized, ".")
	tld := labels[len(labels)-1]
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	hasLetter := false
	if strings.HasPrefix(tld, "xn--") && len(tld) > 4 {
		hasLetter = true
	} else if len(tld) >= 2 {
		allAlpha := true
		for i := 0; i < len(tld); i++ {
			if tld[i] < 'a' || tld[i] > 'z' {
				allAlpha = false
				break
			}
		}
		hasLetter = allAlpha
	}
	return hasLetter
}
