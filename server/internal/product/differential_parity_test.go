package product

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
)

type ssrfCorpus struct {
	Vectors []struct {
		Host    string `json:"host"`
		Blocked bool   `json:"blocked"`
		Reason  string `json:"reason"`
	} `json:"vectors"`
}

// TestDifferentialSSRFParity executes the exact shared corpus in
// verification/differential/ssrf-vectors.json against Go publicnet so TS and Go
// SSRF guards can never silently diverge.
func TestDifferentialSSRFParity(t *testing.T) {
	corpusPath := filepath.FromSlash("../../../verification/differential/ssrf-vectors.json")
	raw, err := os.ReadFile(corpusPath)
	if err != nil {
		t.Fatalf("read shared SSRF corpus: %v", err)
	}
	var corpus ssrfCorpus
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatalf("parse shared SSRF corpus: %v", err)
	}
	if len(corpus.Vectors) < 40 {
		t.Fatalf("expected >=40 SSRF vectors, got %d", len(corpus.Vectors))
	}
	for _, v := range corpus.Vectors {
		trimmed := strings.TrimSuffix(strings.Trim(strings.ToLower(strings.TrimSpace(v.Host)), "[]"), ".")
		var blocked bool
		if addr, err := netip.ParseAddr(trimmed); err == nil {
			blocked = !publicnet.IsPublic(addr)
		} else {
			blocked = !publicnet.IsPublicHost(trimmed)
		}
		if blocked != v.Blocked {
			t.Errorf("Go publicnet verdict mismatch for %q (%s): got blocked=%v, want %v", v.Host, v.Reason, blocked, v.Blocked)
		}
	}
}
