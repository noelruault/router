package router

// Performance of the functions an executor calls every cycle. They live HERE because a regression in SumLedger or Classify is router's to notice, not a downstream gate's.
// 588 records stands for a long-running loop; envelope sizes are swept, since nothing records the raw envelope's size.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// benchLedger writes n realistic records (~300 B/line, the shape of a real one) and returns the path.
func benchLedger(tb testing.TB, n int) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "bench.usage.jsonl")
	var b strings.Builder
	for i := range n {
		rec := UsageRecord{
			TS: 1785941888 + int64(i)*1800, Cycle: i + 1, Acct: "main", Model: "claude-sonnet-5",
			CostUSD: 0.42 + float64(i%7)/10, InTok: 41000, OutTok: 9000, CacheTk: 1500000,
			Turns: 78, Secs: 1878,
			Summary: CapRunes(fmt.Sprintf("shipped `t%03d`: a cycle summary of the length an executor actually ledgers, capped before it reaches this file", i), 120),
		}
		line, err := json.Marshal(rec)
		if err != nil {
			tb.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		tb.Fatal(err)
	}
	return path
}

// benchEnvelope builds a CLI JSON envelope whose result field is roughly size bytes.
func benchEnvelope(size int) string {
	je := map[string]any{
		"result":         strings.Repeat("shipped the ticket and recorded it. ", size/36+1),
		"total_cost_usd": 9.59, "num_turns": 78, "is_error": false,
		"session_id": "session-1",
		"usage": map[string]int{
			"input_tokens": 41000, "output_tokens": 9000,
			"cache_read_input_tokens": 15865000, "cache_creation_input_tokens": 45000,
		},
	}
	b, err := json.Marshal(je)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// corpusMsg returns the first corpus string labelled want — a real CLI byte string, never a written one.
func corpusMsg(tb testing.TB, want MsgClass) string {
	tb.Helper()
	for _, e := range MessageCorpus() {
		if e.Want == want {
			return e.Msg
		}
	}
	tb.Fatalf("no corpus entry for class %v", want)
	return ""
}

// BenchmarkSumLedger is the budget check an executor runs every cycle over a file that only ever grows.
// This is the library's one term that is quadratic over a loop's life: n cycles each re-reading n records.
func BenchmarkSumLedger(b *testing.B) {
	for _, n := range []int{100, 588, 1000, 10000} {
		path := benchLedger(b, n)
		info, err := os.Stat(path)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprintf("records-%d", n), func(b *testing.B) {
			b.SetBytes(info.Size())
			b.ReportAllocs()
			for b.Loop() {
				SumLedger(path)
			}
		})
	}
}

// BenchmarkSummarizeOutcomes is the same read with the per-model fold on top, so the cost of asking "what did each model ship" is known before anyone puts it on a status path.
func BenchmarkSummarizeOutcomes(b *testing.B) {
	path := benchLedger(b, 588)
	b.ReportAllocs()
	for b.Loop() {
		SummarizeOutcomes(path)
	}
}

// BenchmarkAppendLedger is the one write per cycle: open, marshal, append, close.
func BenchmarkAppendLedger(b *testing.B) {
	path := filepath.Join(b.TempDir(), "append.usage.jsonl")
	rec := UsageRecord{TS: 1785941888, Cycle: 1, Acct: "main", Model: "claude-sonnet-5",
		CostUSD: 9.59, InTok: 41000, OutTok: 9000, CacheTk: 15865000, Turns: 78, Secs: 1878,
		Summary: "shipped `p1-shred-investigations`"}
	b.ReportAllocs()
	for b.Loop() {
		AppendLedger(path, rec)
	}
}

// BenchmarkParseEnvelope decodes the cycle result, once per cycle.
func BenchmarkParseEnvelope(b *testing.B) {
	for _, size := range []int{1 << 10, 32 << 10, 256 << 10} {
		in := benchEnvelope(size)
		b.Run(fmt.Sprintf("result-%dk", size>>10), func(b *testing.B) {
			b.SetBytes(int64(len(in)))
			b.ReportAllocs()
			for b.Loop() {
				ParseEnvelope(in)
			}
		})
	}
}

// BenchmarkClassify sorts one cycle's output. A NORMAL cycle is the expensive case, because nothing matches and every regex scans to the end — and normal is ~99% of cycles.
func BenchmarkClassify(b *testing.B) {
	cases := []struct{ name, in string }{
		{"limit", corpusMsg(b, ClassLimit)},
		{"transient", corpusMsg(b, ClassTransient)},
		{"normal-1k", benchEnvelope(1 << 10)},
		{"normal-32k", benchEnvelope(32 << 10)},
		{"normal-256k", benchEnvelope(256 << 10)},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(c.in)))
			b.ReportAllocs()
			for b.Loop() {
				Classify(c.in)
			}
		})
	}
}

// BenchmarkClassifyParts splits the normal-cycle cost across the three regexes Classify runs.
// transientRe's share is Classify minus the two measured here; when measured it was the most expensive of the three at ~51%.
func BenchmarkClassifyParts(b *testing.B) {
	in := benchEnvelope(32 << 10)
	for _, c := range []struct {
		name string
		fn   func(string) bool
	}{
		{"limitRe", IsAccountLimit},
		{"networkErrRe", IsNetworkError},
		{"all-three", func(s string) bool { return Classify(s) == ClassNormal }},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(in)))
			b.ReportAllocs()
			for b.Loop() {
				c.fn(in)
			}
		})
	}
}

// TestAllocationCeilings is the gateable half of the benchmarks above: wall-clock is machine-dependent and cannot be a tripwire, allocation counts are deterministic and can.
// Ceilings sit ~25% above the measured counts, so a per-record or per-line regression trips them while a Go release moving an internal allocation does not.
func TestAllocationCeilings(t *testing.T) {
	ledger := benchLedger(t, 588)
	envelope := benchEnvelope(32 << 10)
	appendTo := filepath.Join(t.TempDir(), "append.usage.jsonl")

	for _, c := range []struct {
		name    string
		ceiling float64
		fn      func()
	}{
		// 8 allocs per record, from the per-line json.Unmarshal. A jump here costs every cycle of every consumer, forever, since the ledger only grows.
		{"SumLedger/588", 5900, func() { SumLedger(ledger) }},
		{"ParseEnvelope/32k", 25, func() { ParseEnvelope(envelope) }},
		{"Classify/32k", 20, func() { Classify(envelope) }},
		{"AppendLedger", 10, func() { AppendLedger(appendTo, UsageRecord{Cycle: 1, CostUSD: 1}) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := testing.AllocsPerRun(20, c.fn); got > c.ceiling {
				t.Errorf("%s allocates %.0f per call, ceiling %.0f", c.name, got, c.ceiling)
			}
		})
	}
}
