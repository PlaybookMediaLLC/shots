package product

import (
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
)

func TestIncludedAndCombinedXLinksAllowance(t *testing.T) {
	now := time.Now().UTC()
	limit40 := 40
	activeAddon := &ent.WorkspaceAddon{Status: "active", Provider: "stripe", QuotaLimit: &limit40}
	pausedAddon := &ent.WorkspaceAddon{Status: "paused", Provider: "stripe", QuotaLimit: &limit40}

	check := func(name, plan string, baseActive bool, row *ent.WorkspaceAddon, wantEnabled bool, wantLimit *int, wantAddonActive bool) {
		t.Helper()
		enabled, limit, addonActive := combinedXLinksAllowance(plan, baseActive, row, now)
		if enabled != wantEnabled || addonActive != wantAddonActive {
			t.Fatalf("%s: got enabled=%v addonActive=%v, want %v %v", name, enabled, addonActive, wantEnabled, wantAddonActive)
		}
		if (limit == nil) != (wantLimit == nil) || (limit != nil && *limit != *wantLimit) {
			t.Fatalf("%s: got limit=%v, want %v", name, limit, wantLimit)
		}
	}

	intPtr := func(n int) *int { return &n }

	check("free without addon", "free", true, nil, false, intPtr(0), false)
	check("free with active addon", "free", true, activeAddon, true, intPtr(40), true)
	check("pro included without addon", "pro", true, nil, true, intPtr(15), false)
	check("pro with paused addon keeps 15 included", "pro", true, pausedAddon, true, intPtr(15), false)
	check("pro with active addon stacks to 55", "pro", true, activeAddon, true, intPtr(55), true)
	check("business included without addon", "business", true, nil, true, intPtr(50), false)
	check("business with active addon stacks to 90", "business", true, activeAddon, true, intPtr(90), true)
	check("enterprise unlimited without addon", "enterprise", true, nil, true, nil, false)
	check("inactive base plan disables links even with active addon", "pro", false, activeAddon, false, intPtr(0), false)
}
