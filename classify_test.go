package router

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestIsNetworkError covers the mid-cycle connectivity regex with realistic claude output snippets: positives that MUST roll the cycle back, negatives that must NOT (an ordinary error mentioning "network" without the trigger phrasing).
func TestIsNetworkError(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want bool
	}{
		{"unable to connect", "API Error: Unable to connect to API", true},
		{"connection refused", "dial tcp 1.2.3.4:443: connection refused", true},
		{"connect error lower", "connect error while reaching host", true},
		{"connection error", "TypeError: connection error", true},
		{"econnrefused", "Error: read ECONNREFUSED", true},
		{"getaddrinfo", "getaddrinfo ENOTFOUND api.anthropic.com", true},
		{"network is down", "network is down", true},
		{"network is unreachable", "connect: network is unreachable", true},
		{"fetch failed", "TypeError: fetch failed", true},
		{"case insensitive", "UNABLE TO CONNECT TO API", true},

		{"plain success", "Done. Built the parser green.", false},
		{"unrelated network word", "Refactored the network module and tests pass.", false},
		{"backlog empty", "backlog empty", false},
		{"limit not network", "You've hit your usage limit", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsNetworkError(tt.out); got != tt.want {
				t.Errorf("IsNetworkError(%q) = %v, want %v", tt.out, got, tt.want)
			}
		})
	}
}

// TestIsAccountLimit covers the account-exhaustion regex with realistic snippets.
func TestIsAccountLimit(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want bool
	}{
		{"hit your session limit", "You've hit your session limit. resets 5am", true},
		{"hit your usage limit", "you have hit your usage limit", true},
		{"hit your weekly limit", "You hit your weekly limit", true},
		{"hit your 5-hour limit", "hit your 5-hour limit", true},
		{"hit your 5 hour limit", "hit your 5 hour limit", true},
		{"hit your 5hour limit", "hit your 5hour limit", true},
		{"session limit bare", "session limit reached", true},
		{"usage limit bare", "usage limit exceeded", true},
		{"monthly spend limit", "monthly spend limit reached", true},
		{"spend limit", "spend limit hit", true},
		{"monthly limit", "you reached the monthly limit", true},
		{"monthly usage limit", "monthly usage limit reached", true},
		{"organization limit near", "Your organization has reached its limit", true},
		{"case insensitive", "HIT YOUR USAGE LIMIT", true},
		{"modern epoch form", "Claude AI usage limit reached|1785673140", true},
		{"bare 5-hour limit", "5-hour limit reached", true},
		{"bare 1 hour limit", "1 hour limit reached", true},

		{"plain success", "All done, backlog empty", false},
		{"generic limit word", "I set the rate limit to 5.", false},
		{"organization far from limit", "The organization is fine and everything works but eventually we hit a limit", false},
		{"network error", "unable to connect to api", false},
		{"rate limit prose stays out", "I set the rate limit to 5.", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsAccountLimit(tt.out); got != tt.want {
				t.Errorf("IsAccountLimit(%q) = %v, want %v", tt.out, got, tt.want)
			}
		})
	}
}

// TestResetWaitEpoch pins the modern "limit reached|<unix>" form: an executor must sleep until the instant the message names, not the blind 1800s fallback.
func TestResetWaitEpoch(t *testing.T) {
	now := time.Date(2026, 8, 2, 12, 52, 56, 0, time.Local)
	got := ResetWait("Claude AI usage limit reached|"+strconv.FormatInt(now.Add(42*time.Minute).Unix(), 10), now)
	want := 42*time.Minute + 60*time.Second
	if got != want {
		t.Errorf("epoch reset: got %v, want %v", got, want)
	}
	if got := ResetWait("usage limit reached|"+strconv.FormatInt(now.Add(-time.Hour).Unix(), 10), now); got != 60*time.Second {
		t.Errorf("past epoch: got %v, want 60s", got)
	}
	nowA := time.Date(2026, 8, 2, 14, 0, 0, 0, time.Local)
	if got, want := ResetWait("5-hour limit reached, resets 2:30pm", nowA), 30*time.Minute+60*time.Second; got != want {
		t.Errorf("resets 2:30pm: got %v, want %v", got, want)
	}
}

// TestResetWait exercises the pure reset-wait parser with a fixed now, asserting the parse, the today/tomorrow roll, the +60s cushion, the [60s, 6h] clamp, and the 1800s fallback for unparseable input.
func TestResetWait(t *testing.T) {
	now := time.Date(2026, 7, 2, 3, 0, 0, 0, time.Local)
	tests := []struct {
		name string
		out  string
		want time.Duration
	}{
		{"5am ahead today", "hit your session limit. resets 5am", 2*time.Hour + 60*time.Second},
		{"2am rolls to tomorrow then clamps", "usage limit. resets 2am", 21600 * time.Second},
		{"12am is midnight clamps", "resets 12am", 21600 * time.Second},
		{"12pm is noon clamps", "resets 12pm", 21600 * time.Second},
		{"1pm afternoon clamps", "resets 1pm", 21600 * time.Second},
		{"clamp to 6h max", "resets 11pm", 21600 * time.Second},
		{"4am one hour ahead", "resets 4am", 1*time.Hour + 60*time.Second},
		{"no reset phrase", "you hit your usage limit, try later", 1800 * time.Second},
		{"garbage hour", "resets 99am", 1800 * time.Second},
		{"empty", "", 1800 * time.Second},
		{"uppercase RESETS", "RESETS 5AM", 2*time.Hour + 60*time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResetWait(tt.out, now); got != tt.want {
				t.Errorf("ResetWait(%q) = %v, want %v", tt.out, got, tt.want)
			}
		})
	}
}

// TestResetWaitClampMin checks the lower clamp: a "resets <thisHour>" equal to now is not "after now", so it rolls to tomorrow and clamps to the 6h ceiling — never yielding a sub-60s wait.
func TestResetWaitClampMin(t *testing.T) {
	now := time.Date(2026, 7, 2, 5, 0, 0, 0, time.Local)
	if got := ResetWait("resets 5am", now); got != 21600*time.Second {
		t.Errorf("ResetWait at boundary = %v, want 21600s (clamped)", got)
	}
}

// TestCorpusEntriesCarryProvenance: every corpus entry must carry a message and a source. A message with no source is an assumption, and it must not be able to score a point.
func TestCorpusEntriesCarryProvenance(t *testing.T) {
	for _, e := range MessageCorpus() {
		if strings.TrimSpace(e.Msg) == "" {
			t.Errorf("corpus entry with empty message (src %q)", e.Src)
		}
		if strings.TrimSpace(e.Src) == "" {
			t.Errorf("corpus entry %q has no provenance", e.Msg)
		}
	}
}

// TestCorpusCoversEveryClass: the corpus must exercise all four classes, or a classifier can score well by never emitting one of them.
func TestCorpusCoversEveryClass(t *testing.T) {
	seen := map[MsgClass]int{}
	for _, e := range MessageCorpus() {
		seen[e.Want]++
	}
	for _, c := range []MsgClass{ClassNormal, ClassTransient, ClassLimit, ClassFatal} {
		if seen[c] == 0 {
			t.Errorf("corpus has no %s entries — that class is unmeasured", c)
		}
	}
}

// TestCorpusHasNoDuplicateMessages: a duplicate would silently double-weight one case in the score.
func TestCorpusHasNoDuplicateMessages(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range MessageCorpus() {
		if seen[e.Msg] {
			t.Errorf("duplicate corpus message %q — it would count twice", e.Msg)
		}
		seen[e.Msg] = true
	}
}

// TestClassifyBenchAccounting: every entry is either correct or listed as a miss, and the false-negative tally equals the miss count.
func TestClassifyBenchAccounting(t *testing.T) {
	res := ClassifyBench()
	if res.Total != len(MessageCorpus()) {
		t.Errorf("Total = %d, want %d", res.Total, len(MessageCorpus()))
	}
	if res.Correct+len(res.Misses) != res.Total {
		t.Errorf("correct(%d) + misses(%d) = %d, want Total %d", res.Correct, len(res.Misses), res.Correct+len(res.Misses), res.Total)
	}
	nfn := 0
	for _, n := range res.FalseNeg {
		nfn += n
	}
	if nfn != len(res.Misses) {
		t.Errorf("false negatives total %d but there are %d misses", nfn, len(res.Misses))
	}
}

// TestClassifierCleanOnActionable pins the behaviour a move must preserve: the classifier is correct on every class it ACTS on (limit, transient), so Actionable misses are zero. The only misses are the ClassFatal entries, which Classify deliberately does not yet recognize (a recorded gap, not a regression).
func TestClassifierCleanOnActionable(t *testing.T) {
	res := ClassifyBench()
	if res.Actionable != 0 {
		t.Errorf("actionable misses = %d, want 0:\n%s", res.Actionable, strings.Join(res.Misses, "\n"))
	}
	if res.FalseNeg["fatal"] != len(res.Misses) {
		t.Errorf("expected every miss to be a fatal (the known gap); fatal FN=%d, total misses=%d", res.FalseNeg["fatal"], len(res.Misses))
	}
}

// TestInCycleLimitsAreNotAccountExhaustion: the CLI's OTHER "... limit reached" messages are in-cycle conditions the loop walks past, NOT account exhaustion. Reading any as ClassLimit would park a healthy loop for half an hour.
func TestInCycleLimitsAreNotAccountExhaustion(t *testing.T) {
	for _, msg := range []string{
		"Context limit reached",
		"Budget limit reached ($2.00); stopping background agents.",
		"Subagent spawn limit reached (5 agents spawned)",
		"Concurrent subagent limit reached.",
	} {
		if got := Classify(msg); got != ClassNormal {
			t.Errorf("Classify(%q) = %s, want normal — this is a condition inside the cycle, not an exhausted account", msg, got)
		}
	}
}
