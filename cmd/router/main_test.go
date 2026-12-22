package main

// Tests drive run() — real argument parsing, walk loop, exit codes — through the execClaude seam. Nothing here may invoke the real claude CLI or the network; the gate flag does run a real `sh -c`, but only with hermetic commands (test/touch on files inside t.TempDir).

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/noelruault/router"
)

// fakeExec swaps the claude seam for fn for one test. Tests mutate package state, so none of them may use t.Parallel.
func fakeExec(t *testing.T, fn func(dir string, args []string) (string, error)) {
	t.Helper()
	orig := execClaude
	execClaude = fn
	t.Cleanup(func() { execClaude = orig })
}

// envelope fabricates a claude -p JSON result the walk loop will parse.
func envelope(cost float64, turns, in, out, cache int) string {
	return fmt.Sprintf(`{"result":"done","session_id":"s","total_cost_usd":%f,"num_turns":%d,"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d}}`,
		cost, turns, in, out, cache)
}

// flagValue returns the value following name in a claude argv ("" when absent), so tests can assert on --model/--effort without re-scanning args each time.
func flagValue(args []string, name string) string {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// errEnvelope fabricates a failed claude -p result: is_error with a billed cost, since a failed cycle still spends.
func errEnvelope(detail string) string {
	return fmt.Sprintf(`{"result":%q,"session_id":"s","is_error":true,"total_cost_usd":0.01,"num_turns":1,"usage":{}}`, detail)
}

func writePlan(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestItemSelection(t *testing.T) {
	items := uncheckedItems("# plan\n\nprose line\n- [x] `T0` done already\n  - [ ] `T1` [d2] first open\n* [ ] `T2` star form\n- [] not an item\n")
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2: %+v", len(items), items)
	}
	if items[0].text != "`T1` [d2] first open" || items[0].id() != "T1" {
		t.Errorf("first item = %+v (id %q)", items[0], items[0].id())
	}
	if items[1].text != "`T2` star form" {
		t.Errorf("star-form item = %+v", items[1])
	}
	// No backticked id: id falls back to the item text.
	long := uncheckedItems("- [ ] plain text item\n")
	if long[0].id() != "plain text item" {
		t.Errorf("fallback id = %q", long[0].id())
	}
}

func TestDryRun(t *testing.T) {
	fakeExec(t, func(string, []string) (string, error) {
		t.Fatal("dry run must not exec claude")
		return "", nil
	})
	p := writePlan(t, "- [ ] `A` [d1] easy\n- [ ] `B` unannotated\n- [ ] `C` [d5] beyond table\n")
	var out, errb bytes.Buffer
	code := run([]string{"run", p, "-routes", "1-2:haiku:low", "-model", "sonnet", "-escalate", "-consult", "opus:high", "-dry"}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	s := out.String()
	for _, want := range []string{
		"haiku/low", "[d1]", "`A` [d1] easy", // routed, band effort shown
		"sonnet *", // unannotated B: fallback shown, flagged as pre-triage
		"triage: 1 unannotated item(s)",
		"escalate: a failed item retries once",
		"consult: when an item fails, opus/high diagnoses it",
		"dry run: 3 item(s), nothing executed",
		strings.TrimSuffix(p, ".md") + ".usage.jsonl", // documented ledger default
	} {
		if !strings.Contains(s, want) {
			t.Errorf("dry output missing %q:\n%s", want, s)
		}
	}
	// -no-triage: same plan, no triage note, plain fallback for B.
	out.Reset()
	if code := run([]string{"run", p, "-model", "sonnet", "-dry", "-no-triage"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(out.String(), "triage:") || strings.Contains(out.String(), "*") {
		t.Errorf("-no-triage dry output must not mention triage:\n%s", out.String())
	}
}

// TestWalkThreeItems is the end-to-end walk: one routed item, one -model fallback, one failing gate. Verifies models per cycle, prompt shape, checkbox flips, ledger records, and the exit code.
func TestWalkThreeItems(t *testing.T) {
	p := writePlan(t, "# plan\n- [ ] `A` [d1] routed item\n- [ ] `B` fallback item\n- [ ] `C` [d5] gated item\n")
	dir := filepath.Dir(p)

	var models, prompts []string
	fakeExec(t, func(execDir string, args []string) (string, error) {
		if execDir != dir {
			t.Errorf("cycle ran in %q, want checklist dir %q", execDir, dir)
		}
		model := ""
		for i, a := range args {
			if a == "--model" && i+1 < len(args) {
				model = args[i+1]
			}
		}
		models = append(models, model)
		prompts = append(prompts, args[len(args)-1])
		if len(models) == 3 {
			// Third cycle plants the marker the gate trips over.
			os.WriteFile(filepath.Join(execDir, "stop"), nil, 0o644)
		}
		return envelope(0.10, 3, 1000, 2000, 50000), nil
	})

	var out, errb bytes.Buffer
	code := run([]string{"run", p, "-routes", "1-2:haiku", "-model", "sonnet", "-gate", "test ! -f stop", "-no-triage"}, &out, &errb)
	if code != 1 {
		t.Fatalf("exit %d, want 1 (gate failed); stdout: %s stderr: %s", code, out.String(), errb.String())
	}
	if want := []string{"haiku", "sonnet", "sonnet"}; fmt.Sprint(models) != fmt.Sprint(want) {
		t.Errorf("models per cycle = %v, want %v (d1 routed, unannotated + off-table -> fallback)", models, want)
	}
	if !strings.Contains(prompts[0], "Complete this checklist item from plan.md, then stop: `A` [d1] routed item.") {
		t.Errorf("prompt shape: %q", prompts[0])
	}

	// A and B flipped, C (gate-failed) left unchecked for the re-run.
	data, _ := os.ReadFile(p)
	got := string(data)
	if !strings.Contains(got, "- [x] `A`") || !strings.Contains(got, "- [x] `B`") || !strings.Contains(got, "- [ ] `C`") {
		t.Errorf("checkbox state wrong:\n%s", got)
	}

	// Three cycles ledgered at the documented default path: the two that finished plus the gate-failed one, which billed like any other.
	ledger := filepath.Join(dir, "plan.usage.jsonl")
	if total := router.SumLedger(ledger); total < 0.29 || total > 0.31 {
		t.Errorf("ledger total = %v, want ~0.30 (2 done + 1 failed cycle, all billed)", total)
	}
	ldata, _ := os.ReadFile(ledger)
	if n := strings.Count(string(ldata), "\n"); n != 3 {
		t.Errorf("ledger has %d records, want 3:\n%s", n, ldata)
	}
	if !strings.Contains(string(ldata), `"summary":"A"`) || !strings.Contains(string(ldata), `"model":"haiku"`) {
		t.Errorf("ledger missing summary/model fields:\n%s", ldata)
	}
	// Only the failure is tagged: an absent outcome key is what marks productive spend.
	if got := strings.Count(string(ldata), `"outcome"`); got != 1 {
		t.Errorf("want exactly 1 outcome key (the gate failure), got %d:\n%s", got, ldata)
	}
	if !strings.Contains(string(ldata), `"outcome":"fail"`) {
		t.Errorf(`gate failure must be tagged "fail":\n%s`, ldata)
	}

	// Metric line per successful item; the gate failure names the item.
	if !strings.Contains(out.String(), "$0.10 · 3 turns · 3.0k tok (cache read 50.0k, create 0) ·") {
		t.Errorf("metric line missing:\n%s", out.String())
	}
	if !strings.Contains(errb.String(), "FAIL C (gate)") {
		t.Errorf("gate failure not reported: %s", errb.String())
	}
}

// TestTriage: a PLAIN checklist (no [dN] anywhere) gets one triage cycle that annotates the file through the fake seam, and the walk then routes on the markers triage wrote — the "router studies the plan itself" path.
func TestTriage(t *testing.T) {
	p := writePlan(t, "# plan\n- [ ] `A` small thing\n- [ ] `B` big thing\n")
	var models []string
	fakeExec(t, func(dir string, args []string) (string, error) {
		model, prompt := "", args[len(args)-1]
		for i, a := range args {
			if a == "--model" && i+1 < len(args) {
				model = args[i+1]
			}
		}
		models = append(models, model)
		if len(models) == 1 {
			// The triage cycle: must ask for [dN] annotation, and must run on the triage model. It edits the file exactly as prompted.
			if !strings.Contains(prompt, "[dN] difficulty marker") {
				t.Errorf("triage prompt shape: %q", prompt)
			}
			os.WriteFile(p, []byte("# plan\n- [ ] `A` [d1] small thing\n- [ ] `B` [d5] big thing\n"), 0o644)
			return envelope(0.02, 1, 500, 100, 0), nil
		}
		return envelope(0.10, 3, 1000, 2000, 0), nil
	})
	var out, errb bytes.Buffer
	code := run([]string{"run", p, "-routes", "1-2:haiku,4-5:opus"}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	// Cycle 1 = triage on its default model; then A routes d1->haiku, B d5->opus.
	if want := []string{"haiku", "haiku", "opus"}; fmt.Sprint(models) != fmt.Sprint(want) {
		t.Errorf("models = %v, want %v", models, want)
	}
	if errb.Len() != 0 {
		t.Errorf("clean triage must not warn: %s", errb.String())
	}
	ldata, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "plan.usage.jsonl"))
	if !strings.Contains(string(ldata), `"summary":"triage"`) {
		t.Errorf("triage cycle not ledgered:\n%s", ldata)
	}
	if n := strings.Count(string(ldata), "\n"); n != 3 {
		t.Errorf("ledger has %d records, want 3 (triage + 2 items):\n%s", n, ldata)
	}
	if !strings.Contains(out.String(), "· triage") {
		t.Errorf("triage metric line missing:\n%s", out.String())
	}
}

// TestTriageSoftFailure: a lazy triage (edits nothing) only warns; the walk continues on the fallback model — never aborts.
func TestTriageSoftFailure(t *testing.T) {
	p := writePlan(t, "- [ ] `A` unannotated\n")
	calls := 0
	fakeExec(t, func(string, []string) (string, error) {
		calls++
		return envelope(0.01, 1, 10, 10, 0), nil // triage returns OK but wrote no markers
	})
	var out, errb bytes.Buffer
	if code := run([]string{"run", p, "-model", "sonnet", "-routes", "1:haiku"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2 (triage + item on fallback)", calls)
	}
	if !strings.Contains(errb.String(), "triage left 1 item(s) unannotated") {
		t.Errorf("missing soft warning: %s", errb.String())
	}
}

// TestEffortRouting: a band's third field sets --effort for that band, the -effort flag is the fallback for bands (and items) without one.
func TestEffortRouting(t *testing.T) {
	p := writePlan(t, "- [ ] `A` [d1] routed low\n- [ ] `B` unmarked\n")
	var pairs []string
	fakeExec(t, func(_ string, args []string) (string, error) {
		pairs = append(pairs, flagValue(args, "--model")+"/"+flagValue(args, "--effort"))
		return envelope(0.01, 1, 10, 10, 0), nil
	})
	var out, errb bytes.Buffer
	code := run([]string{"run", p, "-routes", "1:haiku:low", "-model", "sonnet", "-effort", "high", "-no-triage"}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	if want := []string{"haiku/low", "sonnet/high"}; fmt.Sprint(pairs) != fmt.Sprint(want) {
		t.Errorf("model/effort per cycle = %v, want %v", pairs, want)
	}
}

// TestEscalate: a failed item is retried ONCE one band heavier and one effort level up, and the retry is told what the first attempt failed on.
func TestEscalate(t *testing.T) {
	p := writePlan(t, "- [ ] `A` [d1] flaky item\n")
	var pairs, prompts []string
	fakeExec(t, func(_ string, args []string) (string, error) {
		pairs = append(pairs, flagValue(args, "--model")+"/"+flagValue(args, "--effort"))
		prompts = append(prompts, args[len(args)-1])
		if len(pairs) == 1 {
			return errEnvelope("nope"), nil
		}
		return envelope(0.20, 2, 100, 200, 0), nil
	})
	var out, errb bytes.Buffer
	// d1 names its own effort (low); the d2 band names none, so the effort climbs the ladder instead.
	code := run([]string{"run", p, "-routes", "1:haiku:low,2:sonnet", "-escalate", "-no-triage"}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d, want 0 (the escalated retry succeeded); stderr: %s", code, errb.String())
	}
	if want := []string{"haiku/low", "sonnet/medium"}; fmt.Sprint(pairs) != fmt.Sprint(want) {
		t.Errorf("cycles = %v, want %v", pairs, want)
	}
	if !strings.Contains(prompts[1], "A previous attempt failed (claude cycle): nope") {
		t.Errorf("retry prompt must carry the first failure: %q", prompts[1])
	}
	if !strings.Contains(out.String(), "escalate A: haiku/low -> sonnet/medium") {
		t.Errorf("missing escalate line:\n%s", out.String())
	}
	if data, _ := os.ReadFile(p); !strings.Contains(string(data), "- [x] `A`") {
		t.Errorf("item must be checked after the successful retry:\n%s", data)
	}
	// Both cycles billed and both ledgered; the first tagged as a failure a retry followed.
	ldata, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "plan.usage.jsonl"))
	if n := strings.Count(string(ldata), "\n"); n != 2 {
		t.Errorf("ledger has %d records, want 2 (failed attempt + retry):\n%s", n, ldata)
	}
	if !strings.Contains(string(ldata), `"outcome":"escalated"`) {
		t.Errorf(`first attempt must be tagged "escalated":\n%s`, ldata)
	}
}

// TestEscalateOnlyOnce: no third try. A doomed item costs two cycles and stops the walk, and without -escalate it costs one.
func TestEscalateOnlyOnce(t *testing.T) {
	p := writePlan(t, "- [ ] `A` [d1] doomed\n")
	calls := 0
	fakeExec(t, func(string, []string) (string, error) {
		calls++
		return errEnvelope("still broken"), nil
	})
	var out, errb bytes.Buffer
	if code := run([]string{"run", p, "-routes", "1:haiku,2:sonnet", "-escalate", "-no-triage"}, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1; stdout: %s", code, out.String())
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2 (first attempt + exactly one retry)", calls)
	}
	if !strings.Contains(errb.String(), "FAIL A (claude cycle): still broken") {
		t.Errorf("failure detail missing: %s", errb.String())
	}
	if data, _ := os.ReadFile(p); !strings.Contains(string(data), "- [ ] `A`") {
		t.Errorf("doomed item must stay unchecked:\n%s", data)
	}
	// Same plan without -escalate: one cycle, no retry.
	calls = 0
	errb.Reset()
	if code := run([]string{"run", p, "-routes", "1:haiku,2:sonnet", "-no-triage"}, &out, &errb); code != 1 || calls != 1 {
		t.Fatalf("without -escalate: exit %d calls %d, want 1/1", code, calls)
	}
}

// TestEscalateNothingHeavier: an unmarked item has no band to climb, so the retry says so instead of pretending it escalated.
func TestEscalateNothingHeavier(t *testing.T) {
	p := writePlan(t, "- [ ] `A` unmarked\n")
	calls := 0
	fakeExec(t, func(string, []string) (string, error) {
		calls++
		return errEnvelope("boom"), nil
	})
	var out, errb bytes.Buffer
	if code := run([]string{"run", p, "-model", "sonnet", "-escalate", "-no-triage"}, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
	if !strings.Contains(out.String(), "retry A on sonnet: nothing heavier configured") {
		t.Errorf("missing honest retry line:\n%s", out.String())
	}
}

// TestWalkStopsOnClaudeError: is_error from the envelope halts the walk with the checkbox untouched — a broken step must not be marked done.
func TestWalkStopsOnClaudeError(t *testing.T) {
	p := writePlan(t, "- [ ] `A` only item\n")
	fakeExec(t, func(string, []string) (string, error) {
		return `{"result":"exploded","session_id":"s","is_error":true,"total_cost_usd":0.05,"num_turns":1,"usage":{}}`, nil
	})
	var out, errb bytes.Buffer
	if code := run([]string{"run", p, "-no-triage"}, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), "- [ ] `A`") {
		t.Errorf("failed item must stay unchecked:\n%s", data)
	}
	if !strings.Contains(errb.String(), "FAIL A (claude cycle)") || !strings.Contains(errb.String(), "exploded") {
		t.Errorf("failure detail missing: %s", errb.String())
	}
}

// TestOnlyThePassingItemStaysTicked: a cycle can write to the plan, so a box it ticks counts only for the item that cycle passed. Any other tick would make the next run skip work nobody checked.
func TestOnlyThePassingItemStaysTicked(t *testing.T) {
	const plan = "- [x] `Z` before\n- [ ] `A` first\n- [ ] `B` second\n- [ ] no id\n"
	tests := []struct {
		name   string
		edited string // what the cycle leaves in the plan
		claude string // "" for a good envelope
		gate   string
		want   string
		code   int
	}{
		{
			name:   "gate fails, every box ticked",
			edited: strings.ReplaceAll(plan, "[ ]", "[x]"),
			gate:   "false",
			want:   plan,
			code:   1,
		},
		{
			name:   "claude fails after ticking its box",
			edited: strings.Replace(plan, "- [ ] `A`", "- [x] `A`", 1),
			claude: errEnvelope("exploded"),
			gate:   "true",
			want:   plan,
			code:   1,
		},
		{
			name:   "gate fails, ticked line reworded and a note added",
			edited: strings.Replace(plan, "- [ ] `A` first", "- [X] `A` first (done)\nnote", 1),
			gate:   "false",
			want:   strings.Replace(plan, "- [ ] `A` first", "- [ ] `A` first (done)\nnote", 1),
			code:   1,
		},
		{
			name:   "gate passes, only the finished item keeps its tick",
			edited: strings.ReplaceAll(plan, "[ ]", "[x]"),
			gate:   "true",
			want:   strings.Replace(plan, "- [ ] `A`", "- [x] `A`", 1),
		},
		{
			name:   "gate passes, a finished item reworded by its cycle keeps its tick",
			edited: strings.Replace(plan, "- [ ] `A` first", "- [x] `A` first (done)", 1),
			gate:   "true",
			want:   strings.Replace(plan, "- [ ] `A` first", "- [x] `A` first (done)", 1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := writePlan(t, plan)
			fakeExec(t, func(string, []string) (string, error) {
				if err := os.WriteFile(p, []byte(tt.edited), 0o644); err != nil {
					t.Fatal(err)
				}
				if tt.claude != "" {
					return tt.claude, nil
				}
				return envelope(0.01, 1, 1, 1, 0), nil
			})
			var out, errb bytes.Buffer
			if code := run([]string{"run", p, "-no-triage", "-max", "1", "-gate", tt.gate}, &out, &errb); code != tt.code {
				t.Errorf("exit %d, want %d; stderr: %s", code, tt.code, errb.String())
			}
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("plan after the run:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestWalkAllDone: a fully checked plan is exit 0 without a single exec.
func TestWalkAllDone(t *testing.T) {
	fakeExec(t, func(string, []string) (string, error) {
		t.Fatal("no open items: must not exec")
		return "", nil
	})
	p := writePlan(t, "- [x] `A` done\n- [x] `B` done\n")
	var out, errb bytes.Buffer
	if code := run([]string{"run", p}, &out, &errb); code != 0 {
		t.Fatalf("exit %d, want 0; stderr: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "all items done") {
		t.Errorf("missing done line: %s", out.String())
	}
}

// TestMaxAndBudget: -max stops after N successes; -budget-usd refuses the next cycle once the ledger (including records from previous runs) reaches it.
func TestMaxAndBudget(t *testing.T) {
	p := writePlan(t, "- [ ] `A` a\n- [ ] `B` b\n- [ ] `C` c\n")
	calls := 0
	fakeExec(t, func(string, []string) (string, error) {
		calls++
		return envelope(1.00, 1, 10, 10, 0), nil
	})
	var out, errb bytes.Buffer
	if code := run([]string{"run", p, "-max", "1", "-no-triage"}, &out, &errb); code != 0 || calls != 1 {
		t.Fatalf("max: exit %d calls %d, want 0/1", code, calls)
	}
	// The $1.00 already ledgered by the -max run satisfies a $1 budget: the budget is over the ledger's whole life, not this process — and it gates the triage cycle too (no -no-triage here on purpose).
	if code := run([]string{"run", p, "-budget-usd", "1.0"}, &out, &errb); code != 0 || calls != 1 {
		t.Fatalf("budget: exit %d calls %d, want 0/1 (no new cycle, not even triage)", code, calls)
	}
	if !strings.Contains(out.String(), "budget reached") {
		t.Errorf("missing budget line: %s", out.String())
	}
}

// TestHelp: every help spelling prints the full guide to stdout and exits 0
// (the old hint pointed at `router run -h`, which the arg guard rejected).
func TestHelp(t *testing.T) {
	fakeExec(t, func(string, []string) (string, error) {
		t.Fatal("help must not exec claude")
		return "", nil
	})
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}, {"run", "-h"}, {"run", "--help"}, {"consult", "-h"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 {
			t.Errorf("run(%v) = %d, want 0", args, code)
		}
		for _, want := range []string{
			"Exit codes", "Checklist format", "-routes", "router agent", "-triage-model",
			"<band>:<model>[:<effort>]", // the routing spec's shape
			"-escalate", "outcome",      // retry + the ledger key failures carry
			"-consult <model[:effort]>", `"role":"advisor"`, "-max counts items",
			".consults.md", "router consult <problem.md> [-ask <advisor>]", "that answers", "the built-in table " + defaultRoutes, "router consult -list [dir]", "one word: worked, partly or failed",
			"-isolated-worker is NOT a sandbox", "You must supply the real boundary",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("run(%v) help missing %q", args, want)
			}
		}
	}
}

// TestAgentDoc: `router agent` prints the machine-oriented guide with the contract facts an agent routes on — prompt shape, ledger keys, exit codes — and the flag defaults appended from the live flag set.
func TestAgentDoc(t *testing.T) {
	fakeExec(t, func(string, []string) (string, error) {
		t.Fatal("agent doc must not exec claude")
		return "", nil
	})
	for _, args := range [][]string{{"agent"}, {"-agent"}, {"--agent"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 {
			t.Errorf("run(%v) = %d, want 0", args, code)
		}
		s := out.String()
		for _, want := range []string{
			"Complete this checklist item from",                                                                    // prompt shape, pinned to walk()'s
			"session_id", "cache_read_tok", "cache_creation_tok", "model_usage", "model_turns", "steps", "outcome", // ledger schema keys
			"| 1 | an item failed",          // exit-code table
			"NOT enforced",                  // (needs:) is selector-only, not this executor
			"Refreshing the route table",    // benchmark references for re-picking models
			"model for the triage pre-pass", // flags appended from the real flag set
			"## Difficulty bands",           // the rubric triage and the plan author share
			"d5 hard: concurrency",          // ... its load-bearing band
			"retried ONCE",                  // -escalate semantics: no third try
			"share the one retry",           // one -consult advisor does not add a third try either
			"-ask <advisor>", "## Ruled out", "Write the verdict", "Verdict: open", "-anyway", "consult -list [dir]",
			`role ("advisor"`, "advisor (on a retry",
			"is NOT a sandbox", // -isolated-worker leaves the boundary to the caller
		} {
			if !strings.Contains(s, want) {
				t.Errorf("run(%v) agent doc missing %q", args, want)
			}
		}
	}
}

func TestIsolatedWorkerDisablesCustomizationsAndPersistence(t *testing.T) {
	args := strings.Join(claudeCycleArgs(config{isolatedWorker: true}), " ")
	for _, required := range []string{"--restricted", "--permission-mode acceptEdits", "--safe-mode", "--strict-mcp-config", "--no-session-persistence", "--no-chrome", "--disable-slash-commands"} {
		if !strings.Contains(args, required) {
			t.Fatalf("isolated worker args omitted %s: %s", required, args)
		}
	}
	foreground := strings.Join(claudeCycleArgs(config{}), " ")
	if strings.Contains(args, "--dangerously-skip-permissions") || !strings.Contains(foreground, "--dangerously-skip-permissions") || strings.Contains(foreground, "--safe-mode") || strings.Contains(foreground, "--no-session-persistence") {
		t.Fatalf("foreground router unexpectedly disabled user customizations: %s", foreground)
	}
}

// handOver returns a descriptor for f that router can own, as if inherited. Passing f.Fd() would leave two owners, and the garbage collector would close the number again after another file had taken it.
func handOver(t *testing.T, f *os.File) int {
	t.Helper()
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return fd
}

func TestIsolatedWorkerReadsOAuthTokenFromDescriptor(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString("pipe-only-token\n"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROUTER_CLAUDE_OAUTH_TOKEN_FILE_DESCRIPTOR", fmt.Sprint(handOver(t, reader)))
	token, err := isolatedWorkerOAuthToken(true)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(token)
	if string(token) != "pipe-only-token" {
		t.Fatalf("token = %q", token)
	}
}

func TestClaudeOAuthTokenStaysOnDescriptor(t *testing.T) {
	bin := t.TempDir()
	script := filepath.Join(bin, "claude")
	body := "#!/bin/sh\n" +
		"test \"$CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR\" = 3 || exit 21\n" +
		"test -z \"$CLAUDE_CODE_OAUTH_TOKEN\" || exit 22\n" +
		"test -z \"$CLAUDE_CODE_OAUTH_REFRESH_TOKEN\" || exit 23\n" +
		"test -z \"$ROUTER_CLAUDE_OAUTH_TOKEN_FILE_DESCRIPTOR\" || exit 24\n" +
		"token=$(cat <&3) || exit 25\n" +
		"test \"$token\" = pipe-only-token || exit 26\n" +
		"printf '%s' '{\"result\":\"done\"}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "must-not-survive")
	t.Setenv("CLAUDE_CODE_OAUTH_REFRESH_TOKEN", "must-not-survive")
	t.Setenv("ROUTER_CLAUDE_OAUTH_TOKEN_FILE_DESCRIPTOR", "3")
	out, err := execClaudeWithOAuth(t.TempDir(), []string{"-p"}, []byte("pipe-only-token"))
	if err != nil {
		t.Fatalf("exec: %v: %s", err, out)
	}
	if out != `{"result":"done"}` {
		t.Fatalf("output = %q", out)
	}
}

func TestIsolatedWorkerKeepsTheLedgerOutOfClaude(t *testing.T) {
	dummy, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer dummy.Close()
	ledger, err := os.CreateTemp(t.TempDir(), "ledger-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	ledgerPath := ledger.Name()
	ledgerFD := handOver(t, ledger)
	if ledgerFD < 4 {
		t.Fatalf("ledger descriptor = %d, test requires a descriptor distinct from Claude OAuth fd 3", ledgerFD)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString("pipe-only-token\n"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROUTER_CLAUDE_OAUTH_TOKEN_FILE_DESCRIPTOR", fmt.Sprint(handOver(t, reader)))
	bin := t.TempDir()
	script := filepath.Join(bin, "claude")
	body := fmt.Sprintf("#!/bin/sh\n"+
		"test \"$CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR\" = 3 || exit 21\n"+
		"test ! -e /dev/fd/%d || exit 22\n"+
		"token=$(cat <&3) || exit 23\n"+
		"test \"$token\" = pipe-only-token || exit 24\n"+
		"printf '%%s' '{\"result\":\"done\",\"session_id\":\"s\",\"total_cost_usd\":0.01,\"num_turns\":1,\"modelUsage\":{\"claude-haiku-4-5\":{\"inputTokens\":7,\"outputTokens\":3,\"cacheReadInputTokens\":2,\"cacheCreationInputTokens\":1}}}'\n", ledgerFD)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	plan := writePlan(t, "- [ ] `A` [d1] private ledger\n")
	var out, errb bytes.Buffer
	code := run([]string{"run", plan, "-routes", "1-2:haiku:low", "-no-triage", "-isolated-worker", "-ledger-fd", fmt.Sprint(ledgerFD)}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	ledgerBody, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"summary":"A"`, `"model":"haiku"`, `"effort":"low"`, `"claude-haiku-4-5"`} {
		if !bytes.Contains(ledgerBody, []byte(want)) {
			t.Fatalf("private ledger omitted %s: %s", want, ledgerBody)
		}
	}
}

func TestLedgerDescriptorClosesAcrossTheRouterToClaudeExec(t *testing.T) {
	switch os.Getenv("ROUTER_LEDGER_EXEC_HELPER") {
	case "router":
		ledger, _, err := isolatedWorkerLedger(true, 4, "")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(31)
		}
		defer ledger.Close()
		command := exec.Command(os.Args[0], "-test.run=^TestLedgerDescriptorClosesAcrossTheRouterToClaudeExec$")
		command.Env = append(os.Environ(), "ROUTER_LEDGER_EXEC_HELPER=claude")
		output, err := command.CombinedOutput()
		if err != nil {
			fmt.Fprintln(os.Stderr, err, string(output))
			os.Exit(32)
		}
		os.Exit(0)
	case "claude":
		ledgerPath := os.Getenv("ROUTER_LEDGER_EXEC_PATH")
		fd := os.NewFile(4, "inherited-router-ledger")
		if fd != nil {
			fdInfo, fdErr := fd.Stat()
			pathInfo, pathErr := os.Stat(ledgerPath)
			if fdErr == nil && pathErr == nil && os.SameFile(fdInfo, pathInfo) {
				fmt.Fprintln(os.Stderr, "router ledger descriptor survived the Claude exec")
				os.Exit(33)
			}
		}
		os.Exit(0)
	}

	dummy, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer dummy.Close()
	ledger, err := os.CreateTemp(t.TempDir(), "ledger-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	command := exec.Command(os.Args[0], "-test.run=^TestLedgerDescriptorClosesAcrossTheRouterToClaudeExec$")
	command.Env = append(os.Environ(), "ROUTER_LEDGER_EXEC_HELPER=router", "ROUTER_LEDGER_EXEC_PATH="+ledger.Name())
	command.ExtraFiles = []*os.File{dummy, ledger}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("router helper: %v: %s", err, output)
	}
}

func TestBadInvocation(t *testing.T) {
	var out, errb bytes.Buffer
	for _, args := range [][]string{{}, {"walk", "x.md"}, {"run"}, {"run", "-dry"}} {
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("run(%v) = %d, want 2", args, code)
		}
	}
	if code := run([]string{"run", "plan.md", "-routes", "9-1:opus"}, &out, &errb); code != 2 {
		t.Errorf("bad route spec must be exit 2")
	}
}
