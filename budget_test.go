package router

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSumLedgerCountsSpendingAfterALongLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.usage.jsonl")
	AppendLedger(path, UsageRecord{Cycle: 1, CostUSD: 1})
	AppendLedger(path, UsageRecord{Cycle: 2, CostUSD: 2, Summary: strings.Repeat("x", 2<<20)})
	AppendLedger(path, UsageRecord{Cycle: 3, CostUSD: 4})
	if got := SumLedger(path); got != 7 {
		t.Fatalf("SumLedger = %v, want 7", got)
	}
}

func TestParseEnvelopeFindsTheEnvelopeAfterOtherBraces(t *testing.T) {
	const envelope = `{"type":"result","is_error":false,"result":"done","session_id":"s","total_cost_usd":0.5,"num_turns":2}`
	for name, out := range map[string]string{
		"prose":              "warning: bad template {name}\n" + envelope,
		"other object":       `{"level":"warn","msg":"slow"}` + "\n" + envelope,
		"lookalike object":   `{"result":"3 tests passed"}` + "\n" + envelope,
		"mistyped object":    `{"result":5}` + "\n" + envelope,
		"unfinished object":  `[{"a": ` + "\n" + envelope,
		"trailing lookalike": envelope + "\n" + `{"result":"bye"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if ev := ParseEnvelope(out); !ev.OK || ev.CostUSD != 0.5 || ev.Result != "done" {
				t.Fatalf("ParseEnvelope = %+v, want the $0.50 envelope", ev)
			}
		})
	}
}

func TestParseEnvelopeKeepsRawTextWithBraces(t *testing.T) {
	for _, out := range []string{
		"func main() { run() }",
		`{"type":"result","session_id":"s","result":"cut off {in the middle`,
	} {
		if ev := ParseEnvelope(out); ev.OK || ev.Result != out {
			t.Errorf("ParseEnvelope(%q) = %+v, want the raw text", out, ev)
		}
	}
}
