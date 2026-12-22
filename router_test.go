package router

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRoutes(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		want    RouteTable
		wantErr bool
	}{
		{"empty is off", "", nil, false},
		{"whitespace is off", "   ", nil, false},
		{"full table", "1-2:haiku,3-4:sonnet,5:opus",
			RouteTable{{1, 2, "haiku", ""}, {3, 4, "sonnet", ""}, {5, 5, "opus", ""}}, false},
		{"whitespace tolerated", " 1-2 : haiku , 5 : opus ",
			RouteTable{{1, 2, "haiku", ""}, {5, 5, "opus", ""}}, false},
		{"single point", "3:sonnet", RouteTable{{3, 3, "sonnet", ""}}, false},
		// Optional third field = the band's effort, verbatim for `claude --effort`.
		{"effort per band", "1-2:haiku:low,5:claude-opus-4-8:max",
			RouteTable{{1, 2, "haiku", "low"}, {5, 5, "claude-opus-4-8", "max"}}, false},
		{"effort whitespace tolerated", " 3-4 : sonnet : high ",
			RouteTable{{3, 4, "sonnet", "high"}}, false},
		// Unvalidated on purpose: a level router has never heard of still reaches the CLI.
		{"unknown effort passes through", "1:haiku:whatever",
			RouteTable{{1, 1, "haiku", "whatever"}}, false},
		{"missing model", "1-2:", nil, true},
		{"empty effort", "1-2:haiku:", nil, true},
		{"too many fields", "1-2:haiku:low:extra", nil, true},
		{"no colon", "1-2", nil, true},
		{"bad low", "x-2:haiku", nil, true},
		{"bad high", "1-y:haiku", nil, true},
		{"hi below lo", "5-1:haiku", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseRoutes(tt.spec)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseRoutes(%q) err=%v, wantErr=%v", tt.spec, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("ParseRoutes(%q) = %+v, want %+v", tt.spec, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("route %d = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestRouteTableModelFor(t *testing.T) {
	rt := RouteTable{{1, 2, "haiku", ""}, {3, 4, "sonnet", ""}, {5, 5, "opus", ""}}
	for _, tt := range []struct {
		difficulty int
		want       string
	}{{1, "haiku"}, {2, "haiku"}, {3, "sonnet"}, {4, "sonnet"}, {5, "opus"}, {0, ""}, {6, ""}} {
		if got := rt.ModelFor(tt.difficulty); got != tt.want {
			t.Errorf("ModelFor(%d) = %q, want %q", tt.difficulty, got, tt.want)
		}
	}
	overlap := RouteTable{{1, 5, "opus", ""}, {1, 2, "haiku", ""}}
	if got := overlap.ModelFor(2); got != "opus" {
		t.Errorf("overlap ModelFor(2) = %q, want opus (first match wins)", got)
	}
	if got := RouteTable(nil).ModelFor(3); got != "" {
		t.Errorf("nil table ModelFor(3) = %q, want empty", got)
	}
}

// TestRouteTableLookup: one lookup carries the band's model AND effort, and reports absence — the caller (cmd/router) needs "no band matched" to know whether to fall back to its own flags.
func TestRouteTableLookup(t *testing.T) {
	rt := RouteTable{{1, 2, "haiku", "low"}, {3, 4, "sonnet", ""}, {5, 5, "opus", "max"}}
	if r, ok := rt.Lookup(2); !ok || r.Model != "haiku" || r.Effort != "low" {
		t.Errorf("Lookup(2) = %+v,%v, want haiku/low", r, ok)
	}
	if r, ok := rt.Lookup(3); !ok || r.Model != "sonnet" || r.Effort != "" {
		t.Errorf("Lookup(3) = %+v,%v, want sonnet with no effort", r, ok)
	}
	if r, ok := rt.Lookup(9); ok || r.Model != "" {
		t.Errorf("Lookup(9) = %+v,%v, want zero route + false", r, ok)
	}
	// ModelFor stays the thin wrapper loopctl already calls.
	if rt.ModelFor(5) != "opus" {
		t.Errorf("ModelFor(5) = %q, want opus", rt.ModelFor(5))
	}
}

func TestParseEnvelope(t *testing.T) {
	out := `{"type":"result","is_error":false,"result":"shipped T7\nbacklog empty","session_id":"abc","total_cost_usd":0.4321,"num_turns":18,"usage":{"input_tokens":1200,"output_tokens":3400,"cache_read_input_tokens":250000,"cache_creation_input_tokens":45000}}`
	ev := ParseEnvelope(out)
	if !ev.OK || ev.Result != "shipped T7\nbacklog empty" || ev.CostUSD != 0.4321 || ev.Turns != 18 ||
		ev.InTok != 1200 || ev.OutTok != 3400 || ev.CacheTok != 250000 || ev.CacheCreateTok != 45000 {
		t.Fatalf("bad envelope: %+v", ev)
	}
	// Fallbacks: plain text, empty, non-envelope JSON, wrapper noise.
	for _, raw := range []string{"backlog empty", "", `{"some":"other json"}`} {
		if ev := ParseEnvelope(raw); ev.OK || ev.Result != raw {
			t.Errorf("ParseEnvelope(%q) = %+v, want raw fallback", raw, ev)
		}
	}
	noisy := "stderr line\n" + `{"result":"ok","session_id":"s","total_cost_usd":0.01,"num_turns":2,"usage":{"input_tokens":1,"output_tokens":2}}`
	if ev := ParseEnvelope(noisy); !ev.OK || ev.Result != "ok" {
		t.Errorf("wrapper noise not tolerated: %+v", ev)
	}
}

func TestParseEnvelopeCountsEveryModelInAnAgentRun(t *testing.T) {
	out := `{"type":"result","is_error":false,"result":"PASS","session_id":"agent-run","total_cost_usd":0.35430905,"num_turns":4,"usage":{"input_tokens":8,"cache_creation_input_tokens":25804,"cache_read_input_tokens":74415,"output_tokens":1127},"modelUsage":{"claude-opus-5":{"inputTokens":8,"outputTokens":1127,"cacheReadInputTokens":74415,"cacheCreationInputTokens":25804},"claude-haiku-4-5-20251001":{"inputTokens":26,"outputTokens":877,"cacheReadInputTokens":33443,"cacheCreationInputTokens":18473}}}`
	ev := ParseEnvelope(out)
	if !ev.OK || ev.InTok != 34 || ev.OutTok != 2004 || ev.CacheTok != 107858 || ev.CacheCreateTok != 44277 {
		t.Fatalf("agent envelope = %+v, want totals across judge and worker", ev)
	}
	if got := ev.ModelUsage["claude-haiku-4-5-20251001"]; got.InTok != 26 || got.OutTok != 877 || got.CacheTok != 33443 || got.CacheCreateTok != 18473 {
		t.Fatalf("haiku usage = %+v, want the resolved worker lineage", got)
	}
}

func TestLedger(t *testing.T) {
	if got := UsagePath("/a/b/lib.log"); got != "/a/b/lib.usage.jsonl" {
		t.Errorf("UsagePath = %q", got)
	}
	if UsagePath("") != "" {
		t.Error("empty log must mean no ledger")
	}
	p := filepath.Join(t.TempDir(), "demo.usage.jsonl")
	AppendLedger(p, UsageRecord{Cycle: 1, SessionID: "session-1", CostUSD: 0.25, CacheCreateTk: 1200, ModelUsage: map[string]ModelUsage{"claude-haiku-4-5": {InTok: 7}}, ModelTurns: 8, Steps: 11, Summary: "shipped a"})
	AppendLedger(p, UsageRecord{Cycle: 2, CostUSD: 0.50})
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("not json\n")
	f.Close()
	if got := SumLedger(p); got != 0.75 {
		t.Errorf("SumLedger = %v, want 0.75", got)
	}
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), `"summary":"shipped a"`) {
		t.Errorf("ledger missing summary: %s", data)
	}
	if !strings.Contains(string(data), `"cache_creation_tok":1200`) {
		t.Errorf("ledger missing cache creation tokens: %s", data)
	}
	if !strings.Contains(string(data), `"model_usage":{"claude-haiku-4-5":{"in_tok":7`) {
		t.Errorf("ledger missing resolved model usage: %s", data)
	}
	for _, want := range []string{`"session_id":"session-1"`, `"model_turns":8`, `"steps":11`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("ledger missing %s: %s", want, data)
		}
	}
	if SumLedger(filepath.Join(t.TempDir(), "absent.jsonl")) != 0 {
		t.Error("missing ledger should sum to 0")
	}
}

func TestTopTicketDifficulty(t *testing.T) {
	dir := t.TempDir()
	backlog := filepath.Join(dir, "backlog.md")
	built := filepath.Join(dir, "built.md")

	// Plain checklist: [x] skipped, first [ ] decides, unannotated top = absent.
	os.WriteFile(backlog, []byte("- [x] `T01` [d1] done\n- [ ] `T02` [d4] next\n"), 0o644)
	if d, ok := TopTicketDifficulty(backlog, ""); !ok || d != 4 {
		t.Fatalf("got (%d,%v), want (4,true)", d, ok)
	}
	os.WriteFile(backlog, []byte("- [ ] `T02` no marker\n- [ ] `T03` [d5] deeper\n"), 0o644)
	if d, ok := TopTicketDifficulty(backlog, ""); ok {
		t.Fatalf("got (%d,true), want absent (routing keys off THE top ticket)", d)
	}

	// Pair-loop semantics: built.md ledger + (needs:) gating.
	os.WriteFile(backlog, []byte(
		"- [ ] `s1-a` [d2] — shipped, ledgered below\n"+
			"- [ ] `s1-b` (needs: `s2-x`) [d1] — dep unbuilt, selector skips\n"+
			"- [ ] `s1-c` [d4] — the one the next cycle builds\n"), 0o644)
	os.WriteFile(built, []byte("# ledger\n- s1-a 4f431e1 — shipped\n"), 0o644)
	if d, ok := TopTicketDifficulty(backlog, built); !ok || d != 4 {
		t.Fatalf("got (%d,%v), want (4,true): ledgered + needs-gated skipped", d, ok)
	}
	os.WriteFile(built, []byte("- s1-a x\n- s2-x y\n"), 0o644)
	if d, ok := TopTicketDifficulty(backlog, built); !ok || d != 1 {
		t.Fatalf("got (%d,%v), want (1,true): needs satisfied", d, ok)
	}

	// Group ledger line: one built.md line names EVERY member id. All of them must count as shipped, or the next cycle routes on a shipped ticket's difficulty (live incident: a d4 conformance ticket ran on the d2 tier).
	os.WriteFile(backlog, []byte(
		"- [ ] `g-01` [d2] scaffold\n"+
			"- [ ] `g-02` [d2] templates\n"+
			"- [ ] `g-07` [d4] the real next ticket\n"), 0o644)
	os.WriteFile(built, []byte("- `g-01` `g-02` d2debd5 — one group, one line\n"), 0o644)
	if d, ok := TopTicketDifficulty(backlog, built); !ok || d != 4 {
		t.Fatalf("got (%d,%v), want (4,true): every id on a group ledger line is shipped", d, ok)
	}

	if _, ok := TopTicketDifficulty(filepath.Join(dir, "absent.md"), ""); ok {
		t.Fatal("missing backlog must report absent")
	}
}

func TestHelpers(t *testing.T) {
	if KTok(950) != "950" || KTok(12345) != "12.3k" {
		t.Errorf("KTok: %s %s", KTok(950), KTok(12345))
	}
	if CapRunes("héllo wörld", 5) != "héllo…" || CapRunes("hi", 5) != "hi" {
		t.Errorf("CapRunes: %q %q", CapRunes("héllo wörld", 5), CapRunes("hi", 5))
	}
	if d, ok := DifficultyMarker("- [ ] `x` [d12] note"); !ok || d != 12 {
		t.Errorf("DifficultyMarker multi-digit: (%d,%v)", d, ok)
	}
	if _, ok := DifficultyMarker("- [ ] `x` [d] note"); ok {
		t.Error("empty [d] must not parse")
	}
}
