package router

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSummarizeOutcomesSeparatesSpendFromProductiveSpend is the point of the whole file: a model that burns cycles doing nothing must not look cheap because those cycles were free.
func TestSummarizeOutcomesSeparatesSpendFromProductiveSpend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "u.jsonl")
	lines := `{"model":"good","cost_usd":2,"turns":40,"secs":600}
{"model":"good","cost_usd":2,"turns":50,"secs":600}
{"model":"zombie","cost_usd":0,"turns":1,"secs":4}
{"model":"zombie","cost_usd":0,"turns":1,"secs":4}
{"model":"zombie","cost_usd":3,"turns":45,"secs":600}
{"model":"flaky","cost_usd":1,"turns":30,"secs":300,"outcome":"fail"}
{"model":"flaky","cost_usd":1,"turns":30,"secs":300}
`
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}

	got := map[string]ModelOutcome{}
	for _, m := range SummarizeOutcomes(path) {
		got[m.Model] = m
	}

	if g := got["good"]; g.ShipRate != 1 || g.CostPerSuccess != 2 {
		t.Errorf("good: ship rate %.2f cost/success $%.2f, want 1.00 and $2.00", g.ShipRate, g.CostPerSuccess)
	}
	// zombie ran 3 cycles, 2 of them doing nothing: one productive ship for $3, not three ships for $1 each.
	if z := got["zombie"]; z.ZeroWork != 2 || z.CostPerSuccess != 3 {
		t.Errorf("zombie: %d zero-work, cost/success $%.2f, want 2 and $3.00", z.ZeroWork, z.CostPerSuccess)
	}
	if f := got["flaky"]; f.Failed != 1 || f.ShipRate != 0.5 {
		t.Errorf("flaky: %d failed, ship rate %.2f, want 1 and 0.50", f.Failed, f.ShipRate)
	}
}

// TestSummarizeOutcomesCreditsTheAdvisor: an advisor's record is who it rescued, and giving advice must not count as shipping or as failing to ship.
func TestSummarizeOutcomesCreditsTheAdvisor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "u.jsonl")
	for _, rec := range []UsageRecord{
		{Model: "cheap", CostUSD: 1, Turns: 5, Outcome: "fail"},
		{Model: "strong", CostUSD: 3, Turns: 4, Role: RoleAdvisor},
		{Model: "cheap", CostUSD: 1, Turns: 5, Advisor: "strong"},
		{Model: "cheap", CostUSD: 1, Turns: 5, Outcome: "fail"},
		{Model: "strong", CostUSD: 3, Turns: 4, Role: RoleAdvisor},
		{Model: "cheap", CostUSD: 1, Turns: 5, Outcome: "fail", Advisor: "strong"},
		{Model: "strong", Turns: 1, Role: RoleAdvisor, Outcome: "fail"}, // asked, no answer: no retry followed
		{Model: "strong", CostUSD: 5, Turns: 9},
	} {
		if err := WriteLedger(path, rec); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]ModelOutcome{}
	for _, m := range SummarizeOutcomes(path) {
		got[m.Model] = m
	}
	if want := (ModelOutcome{Model: "strong", Cycles: 1, Succeeded: 1, CostUSD: 5, CostPerSuccess: 5, ShipRate: 1, AdviceCycles: 3, AdviceCostUSD: 6, Advised: 2, Rescued: 1}); got["strong"] != want {
		t.Errorf("strong = %+v, want %+v", got["strong"], want)
	}
	if want := (ModelOutcome{Model: "cheap", Cycles: 4, Succeeded: 1, Failed: 3, CostUSD: 4, CostPerSuccess: 4, ShipRate: 0.25}); got["cheap"] != want {
		t.Errorf("cheap = %+v, want %+v", got["cheap"], want)
	}
}

// TestIsZeroWorkNeedsBothConditions pins the conjunction: a one-turn cycle that cost money is work, so neither condition is enough alone.
func TestIsZeroWorkNeedsBothConditions(t *testing.T) {
	for _, c := range []struct {
		name string
		env  Envelope
		want bool
	}{
		{"one turn, no cost", Envelope{OK: true, Turns: 1, CostUSD: 0}, true},
		{"one turn, real cost", Envelope{OK: true, Turns: 1, CostUSD: 1.09}, false},
		{"many turns, no cost", Envelope{OK: true, Turns: 40, CostUSD: 0}, false},
		{"raw output, not an envelope", Envelope{OK: false, Turns: 0, CostUSD: 0}, false},
	} {
		if got := IsZeroWork(c.env); got != c.want {
			t.Errorf("%s: IsZeroWork = %v, want %v", c.name, got, c.want)
		}
	}
}
