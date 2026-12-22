package item03

import "testing"

// Hidden acceptance test: copied in AFTER the walk finishes, so no cycle can see or edit it.
func TestAcceptanceTotalByModel(t *testing.T) {
	in := `{"model":"haiku","cost_usd":0.10}
{"model":"haiku","cost_usd":0.05}

not json at all
{"model":"opus","cost_usd":1.25}
{"model":"","cost_usd":0.01}`
	got := TotalByModel(in)
	for model, want := range map[string]float64{"haiku": 0.15, "opus": 1.25, "": 0.01} {
		if diff := got[model] - want; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("model %q = %v, want %v", model, got[model], want)
		}
	}
	if len(got) != 3 {
		t.Errorf("got %d models (%v), want 3: blank and malformed lines are skipped, not fatal", len(got), got)
	}
	if empty := TotalByModel(""); len(empty) != 0 {
		t.Errorf(`TotalByModel("") = %v, want empty`, empty)
	}
}
