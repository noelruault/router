package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noelruault/router"
)

const consultPlan = "- [ ] `A` [d1] flaky item\n- [ ] `B` [d1] next item\n"

// isAdvisorCycle tells the two kinds of claude call apart by the flag that takes the writing tools away.
func isAdvisorCycle(args []string) bool { return flagValue(args, "--tools") != "" }

func readLedger(t *testing.T, plan string) []router.UsageRecord {
	t.Helper()
	data, err := os.ReadFile(strings.TrimSuffix(plan, ".md") + ".usage.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var records []router.UsageRecord
	for line := range strings.Lines(string(data)) {
		var record router.UsageRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	return records
}

// TestConsultRescuesAnItem is the whole feature: a gate failure, one read-only diagnosis that sees the gate's output, one retry on the same route that carries the advice, and a ledger that says who rescued what.
func TestConsultRescuesAnItem(t *testing.T) {
	plan := writePlan(t, consultPlan)
	dir := filepath.Dir(plan)
	var advisorArgs []string
	var workerPrompts, workerRoutes []string
	fakeExec(t, func(_ string, args []string) (string, error) {
		if isAdvisorCycle(args) {
			advisorArgs = args
			return `{"result":"the fence post at a.go:3 is off by one","session_id":"advisor-session","total_cost_usd":0.30,"num_turns":4}`, nil
		}
		workerPrompts = append(workerPrompts, args[len(args)-1])
		workerRoutes = append(workerRoutes, flagValue(args, "--model")+"/"+flagValue(args, "--effort"))
		if len(workerPrompts) == 2 {
			os.WriteFile(filepath.Join(dir, "fixed"), nil, 0o644)
		}
		return `{"result":"all tests pass, honest","total_cost_usd":0.05,"num_turns":2}`, nil
	})
	// The cause comes after more output than a FAIL line keeps, so a brief built from that line would miss it.
	gate := `test -f fixed || { printf '%0400d' 0; echo CAUSE-AT-THE-END; exit 1; }`
	var out, errb bytes.Buffer
	if code := run([]string{"run", plan, "-routes", "1:haiku:low,2:sonnet", "-consult", "opus:high", "-gate", gate}, &out, &errb); code != 0 {
		t.Fatalf("exit %d, want 0; stderr: %s", code, errb.String())
	}

	if flagValue(advisorArgs, "--model") != "opus" || flagValue(advisorArgs, "--effort") != "high" {
		t.Errorf("advisor route wrong: %v", advisorArgs)
	}
	brief := advisorArgs[len(advisorArgs)-1]
	for _, want := range []string{"haiku/low", "`A` [d1] flaky item", "test -f fixed", "CAUSE-AT-THE-END", "all tests pass, honest"} {
		if !strings.Contains(brief, want) {
			t.Errorf("advisor brief misses %q:\n%s", want, brief)
		}
	}
	if want := []string{"haiku/low", "haiku/low", "haiku/low"}; !slices.Equal(workerRoutes, want) {
		t.Errorf("worker routes = %v, want %v (without -escalate the retry keeps its route)", workerRoutes, want)
	}
	if !strings.Contains(workerPrompts[1], "A previous attempt failed (gate)") || !strings.Contains(workerPrompts[1], "the fence post at a.go:3 is off by one") {
		t.Errorf("retry prompt misses the failure or the advice:\n%s", workerPrompts[1])
	}
	if strings.Contains(workerPrompts[0]+workerPrompts[2], "dvisor") {
		t.Error("a first attempt must not mention an advisor")
	}
	if !strings.Contains(out.String(), "rescued A: haiku/low finished it with advice from opus/high") {
		t.Errorf("no verdict printed:\n%s", out.String())
	}

	var got []string
	for _, record := range readLedger(t, plan) {
		got = append(got, fmt.Sprintf("%s %s outcome=%s role=%s advisor=%s", record.Summary, record.Model, record.Outcome, record.Role, record.Advisor))
	}
	want := []string{
		"A haiku outcome=fail role= advisor=",
		"A opus outcome= role=advisor advisor=",
		"A haiku outcome= role= advisor=opus",
		"B haiku outcome= role= advisor=",
	}
	if !slices.Equal(got, want) {
		t.Errorf("ledger:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestConsultStops covers every way the extra cycles can end without a finished item, counting the cycles because each one bills.
func TestConsultStops(t *testing.T) {
	const worker, advisor = "worker", "advisor"
	failing := errEnvelope("boom")
	advice := envelope(0.30, 3, 10, 10, 0)
	for _, tc := range []struct {
		name      string
		flags     []string
		advisor   string
		advisorIs error
		ledger    string // overrides the default path
		want      []string
		stderr    string
	}{
		{name: "retry fails too", advisor: advice, want: []string{worker, advisor, worker}, stderr: "FAIL A (claude cycle): boom"},
		{name: "advisor reports an error", advisor: errEnvelope("overloaded"), want: []string{worker, advisor}},
		{name: "advisor cannot start", advisorIs: os.ErrNotExist, want: []string{worker, advisor}},
		{name: "advisor says nothing", advisor: `{"result":"  ","total_cost_usd":0.1,"num_turns":1}`, want: []string{worker, advisor}},
		{name: "no advice, but escalate still retries", flags: []string{"-escalate"}, advisor: errEnvelope("overloaded"), want: []string{worker, advisor, worker}},
		{name: "budget gone before the advisor", flags: []string{"-budget-usd", "0.01"}, advisor: advice, want: []string{worker}},
		{name: "budget gone before the retry", flags: []string{"-budget-usd", "0.20"}, advisor: advice, want: []string{worker, advisor}},
		{name: "budget gone before the escalated retry", flags: []string{"-escalate", "-budget-usd", "0.20"}, advisor: advice, want: []string{worker, advisor}},
		{name: "advisor cost cannot be counted", flags: []string{"-budget-usd", "5"}, advisor: "plain text", want: []string{worker, advisor}},
		{name: "ledger cannot be written", flags: []string{"-budget-usd", "5"}, ledger: "gone/u.jsonl", advisor: advice, want: []string{worker}},
		{name: "max counts items and not cycles", flags: []string{"-max", "1"}, advisor: advice, want: []string{worker, advisor, worker}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cycles []string
			fakeExec(t, func(_ string, args []string) (string, error) {
				if isAdvisorCycle(args) {
					cycles = append(cycles, advisor)
					return tc.advisor, tc.advisorIs
				}
				cycles = append(cycles, worker)
				return failing, nil
			})
			plan := writePlan(t, consultPlan)
			args := append([]string{"run", plan, "-routes", "1:haiku,2:sonnet", "-consult", "opus"}, tc.flags...)
			if tc.ledger != "" {
				args = append(args, "-ledger", filepath.Join(filepath.Dir(plan), tc.ledger))
			}
			var out, errb bytes.Buffer
			if code := run(args, &out, &errb); code != 1 {
				t.Fatalf("exit %d, want 1; stdout: %s", code, out.String())
			}
			if !slices.Equal(cycles, tc.want) {
				t.Errorf("cycles = %v, want %v", cycles, tc.want)
			}
			if !strings.Contains(errb.String(), "FAIL A") || !strings.Contains(errb.String(), tc.stderr) {
				t.Errorf("stderr = %q", errb.String())
			}
			if strings.Contains(out.String(), "rescued") {
				t.Errorf("claims a rescue that did not happen:\n%s", out.String())
			}
			if data, _ := os.ReadFile(plan); string(data) != consultPlan {
				t.Errorf("a failed item must stay unchecked:\n%s", data)
			}
		})
	}
}

// TestConsultWithEscalate: both flags share the one retry, which is heavier and carries the advice.
func TestConsultWithEscalate(t *testing.T) {
	plan := writePlan(t, "- [ ] `A` [d1] flaky item\n")
	var models []string
	fakeExec(t, func(_ string, args []string) (string, error) {
		models = append(models, flagValue(args, "--model"))
		if len(models) == 3 && !strings.Contains(args[len(args)-1], "look at line 3") {
			t.Errorf("the escalated retry lost the advice: %s", args[len(args)-1])
		}
		if len(models) == 1 {
			return errEnvelope("boom"), nil
		}
		return `{"result":"look at line 3","total_cost_usd":0.1,"num_turns":1}`, nil
	})
	var out, errb bytes.Buffer
	if code := run([]string{"run", plan, "-routes", "1:haiku,2:sonnet", "-escalate", "-consult", "opus"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, errb.String())
	}
	if want := []string{"haiku", "opus", "sonnet"}; !slices.Equal(models, want) {
		t.Errorf("models = %v, want %v", models, want)
	}
	if records := readLedger(t, plan); records[0].Outcome != "escalated" || records[2].Advisor != "opus" {
		t.Errorf("ledger = %+v", records)
	}
}

// TestAdvisorCannotWrite pins the flags that take the writing tools away, in both modes. That claude honours them was checked by hand against the real CLI.
func TestAdvisorCannotWrite(t *testing.T) {
	for _, isolated := range []bool{false, true} {
		args := advisorCycleArgs(config{isolatedWorker: isolated})
		if flagValue(args, "--tools") != "Read,Grep,Glob" || flagValue(args, "--permission-mode") != "dontAsk" || !slices.Contains(args, "--strict-mcp-config") {
			t.Errorf("isolated %v: advisor could write: %v", isolated, args)
		}
		if slices.Contains(args, "--dangerously-skip-permissions") || slices.Contains(args, "acceptEdits") {
			t.Errorf("isolated %v: advisor skips permissions: %v", isolated, args)
		}
		for _, name := range []string{"--restricted", "--safe-mode", "--no-session-persistence", "--no-chrome", "--disable-slash-commands"} {
			if slices.Contains(args, name) != isolated {
				t.Errorf("isolated %v: %s present = %v", isolated, name, !isolated)
			}
		}
	}
}

func TestParseAdvisors(t *testing.T) {
	for _, tc := range []struct {
		spec string
		want []advisor
	}{
		{"", nil},
		{"opus", []advisor{{"opus", ""}}},
		{"claude-opus-4-8:high", []advisor{{"claude-opus-4-8", "high"}}},
		{" opus : max ", []advisor{{"opus", "max"}}},
		{"opus, opus,sonnet:high", []advisor{{"opus", ""}, {"opus", ""}, {"sonnet", "high"}}},
	} {
		if got, err := parseAdvisors("-consult", tc.spec); err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("parseAdvisors(%q) = %v, %v", tc.spec, got, err)
		}
	}
	for _, spec := range []string{" ", ":high", "opus:", "opus:high:low", "-escalate", "opus,", ",opus", "opus,,sonnet", "codex", "codex:", "codex::high", "codex:-x", "Codex:gpt-x", "codex:gpt-x:high:low"} {
		if _, err := parseAdvisors("-consult", spec); err == nil {
			t.Errorf("parseAdvisors(%q) must fail", spec)
		}
	}
	fakeExec(t, func(string, []string) (string, error) {
		t.Error("nothing may be spent")
		return "", nil
	})
	for _, spec := range []string{"-escalate", "opus,codex:gpt-x"} {
		var out, errb bytes.Buffer
		if code := run([]string{"run", writePlan(t, consultPlan), "-consult", spec}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "bad -consult") {
			t.Errorf("-consult %s must exit 2 before any cycle, got %d: %s", spec, code, errb.String())
		}
	}
}

func TestHeadAndTail(t *testing.T) {
	if got := headAndTail(" short ", 5); got != "short" {
		t.Errorf("got %q", got)
	}
	if got := headAndTail("ééxxxxxñ", 2); got != "éé\n[...]\nxñ" {
		t.Errorf("got %q", got)
	}
}
