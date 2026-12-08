package product

import (
	"testing"
	"time"
)

func TestMonthlyQuotaPeriods(t *testing.T) {
	december := time.Date(2026, time.December, 31, 23, 59, 0, 0, time.UTC)
	if got := monthPeriod(december); got != "2026-12" {
		t.Fatalf("period=%s", got)
	}
	if got := nextMonthStart(december); !got.Equal(time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("reset=%s", got)
	}
	// A non-UTC clock still meters against the UTC month.
	tokyo := time.Date(2026, time.November, 1, 5, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	if got := monthlyMeterKey(QuotaAICredits, "org-1", tokyo); got != "ai:credits:monthly:org-1:2026-10" {
		t.Fatalf("key=%s", got)
	}
}

func TestPlanQuotasCoverEveryPlan(t *testing.T) {
	// Starter Free Sandbox grants bounded drafting, asset, and AI allowances.
	freeWant := map[string]int{
		QuotaAPIWriteMinute: 60,
		QuotaJobsConcurrent: 2,
		QuotaAICredits:      50,
		QuotaPosts:          10,
		QuotaEmails:         0,
	}
	for name, limit := range planQuotas["free"] {
		if limit != freeWant[name] {
			t.Fatalf("free %s=%d want %d", name, limit, freeWant[name])
		}
	}
	for _, plan := range []string{"founder_hub", "pro", "business", "enterprise"} {
		for name := range planQuotas["free"] {
			if planQuotas[plan][name] <= 0 {
				t.Fatalf("%s has no %s allowance", plan, name)
			}
		}
	}
	want := map[string]int{"free": 50, "founder_hub": 300, "pro": 600, "business": 3_000, "enterprise": 15_000}
	for plan, credits := range want {
		if planQuotas[plan][QuotaAICredits] != credits {
			t.Fatalf("%s AI credits=%d want %d", plan, planQuotas[plan][QuotaAICredits], credits)
		}
	}
	if maxQuotaAmount(QuotaEmails) < planQuotas["enterprise"][QuotaEmails] || maxQuotaAmount(QuotaAPIWriteMinute) != 100 {
		t.Fatal("quota amount bounds changed")
	}
}
