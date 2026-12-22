package main

// The harness spends real money, so its scoring is unit-tested here where it cannot: both exec seams are faked, and nothing in this file may reach the claude CLI or the network (CONTRIBUTING.md).

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noelruault/router"
)

func TestParseMarkers(t *testing.T) {
	got := ParseMarkers("# plan\nprose\n- [ ] `t01` [d2] annotated\n* [x] `t02` [d5] done and starred\n- [ ] `t03` no marker\n- [ ] no id at all\n")
	for id, want := range map[string]int{"t01": 2, "t02": 5, "t03": 0} {
		if got[id] != want {
			t.Errorf("marker[%s] = %d, want %d", id, got[id], want)
		}
	}
	if len(got) != 3 {
		t.Errorf("got %v, want only the three backticked ids", got)
	}
}

// TestScore pins the metric that decides router changes: route agreement, not marker equality. A d3 called d4 shares sonnet and must not count as a miss; a d5 called d2 is the expensive miss.
func TestScore(t *testing.T) {
	rt, err := router.ParseRoutes("1-2:haiku,3-4:sonnet,5:opus")
	if err != nil {
		t.Fatal(err)
	}
	truth := map[string]int{"a": 1, "b": 3, "c": 5, "d": 2}
	got := map[string]int{
		"a": 1, // exact
		"b": 4, // wrong marker, same band: routes identically
		"c": 2, // the expensive miss: opus work sent to haiku
		"d": 0, // unannotated
	}
	agree, exact, mae, annotated := Score(truth, got, rt)
	if agree != 2 {
		t.Errorf("route agreement = %d, want 2 (a and b; c mis-routes, d unannotated)", agree)
	}
	if exact != 1 {
		t.Errorf("exact = %d, want 1", exact)
	}
	if annotated != 3 {
		t.Errorf("annotated = %d, want 3", annotated)
	}
	if mae < 1.33 || mae > 1.34 { // |1-1| + |4-3| + |2-5| over the 3 annotated
		t.Errorf("mae = %v, want ~1.33", mae)
	}
}

// TestLedgerStats: a walk's real spend includes the cycles that failed, which is the whole reason cmd/router ledgers them.
func TestLedgerStats(t *testing.T) {
	p := filepath.Join(t.TempDir(), "plan.usage.jsonl")
	for _, rec := range []router.UsageRecord{
		{Cycle: 1, SessionID: "private", CostUSD: 0.10, InTok: 100, OutTok: 10, CacheTk: 1000, CacheCreateTk: 100},
		{Cycle: 2, CostUSD: 0.05, InTok: 100, OutTok: 10, CacheTk: 1000, CacheCreateTk: 100, Outcome: "escalated"},
		{Cycle: 2, CostUSD: 0.20, InTok: 100, OutTok: 10, CacheTk: 1000, CacheCreateTk: 100},
		{Cycle: 3, CostUSD: 0.02, InTok: 100, OutTok: 10, CacheTk: 1000, CacheCreateTk: 100, Outcome: "fail"},
	} {
		router.AppendLedger(p, rec)
	}
	st := LedgerStats(p)
	if st.Cycles != 4 || st.Failed != 2 || st.Escalated != 1 {
		t.Errorf("cycles/failed/escalated = %d/%d/%d, want 4/2/1", st.Cycles, st.Failed, st.Escalated)
	}
	if len(st.Records) != 4 || st.Records[0].SessionID != "" {
		t.Errorf("records = %+v, want all four without session ids: results are published", st.Records)
	}
	if st.CostUSD < 0.36 || st.CostUSD > 0.38 {
		t.Errorf("cost = %v, want ~0.37 (failed cycles included)", st.CostUSD)
	}
	// Tokens are totalled separately from cost: routing changes what a token costs, effort changes how many there are.
	if st.InTok != 400 || st.OutTok != 40 || st.CacheTok != 4000 || st.CacheCreateTok != 400 {
		t.Errorf("tokens = %d in / %d out / %d cache read / %d cache create, want 400/40/4000/400", st.InTok, st.OutTok, st.CacheTok, st.CacheCreateTok)
	}
	if absent := LedgerStats(filepath.Join(t.TempDir(), "absent.jsonl")); absent.CostUSD != 0 || absent.Cycles != 0 {
		t.Error("a missing ledger must score as zero, not crash")
	}
}

// TestTriageArms: the "shipped" arm must be the live library prompt (a copy would drift the moment the rubric changes), and a named arm comes from its file with {{plan}} substituted.
func TestTriageArms(t *testing.T) {
	root := t.TempDir()
	armDir := filepath.Join(root, "eval", "arms", "triage")
	if err := os.MkdirAll(armDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(armDir, "custom.txt"), []byte("Read {{plan}} and stop.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	evalDir := filepath.Join(root, "eval")
	shipped, err := triagePromptFor(evalDir, "shipped", "plan.md")
	if err != nil {
		t.Fatal(err)
	}
	if shipped != router.TriagePrompt("plan.md") {
		t.Error("the shipped arm must BE router.TriagePrompt, not a copy of it")
	}
	if !strings.Contains(shipped, "d5 hard: concurrency") {
		t.Error("shipped arm lost the rubric")
	}
	custom, err := triagePromptFor(evalDir, "custom", "plan.md")
	if err != nil {
		t.Fatal(err)
	}
	if custom != "Read plan.md and stop." {
		t.Errorf("custom arm = %q, want {{plan}} substituted", custom)
	}
	if _, err := triagePromptFor(evalDir, "absent", "plan.md"); err == nil {
		t.Error("an unknown arm must be an error, not a silent empty prompt")
	}
}

func TestLoadWorkloadFiles(t *testing.T) {
	dir := t.TempDir()
	truthPath := filepath.Join(dir, "w.truth.tsv")
	os.WriteFile(truthPath, []byte("t01\t1\tmechanical\nt02\t5\tconcurrency\n"), 0o644)
	truth, notes, err := loadTruth(truthPath)
	if err != nil || truth["t01"] != 1 || truth["t02"] != 5 || notes["t02"] != "concurrency" {
		t.Fatalf("loadTruth = %v, %v, %v", truth, notes, err)
	}
	os.WriteFile(truthPath, []byte("t01\tnotanumber\tx\n"), 0o644)
	if _, _, err := loadTruth(truthPath); err == nil {
		t.Error("a bad difficulty must be loud, not silently zero")
	}
	armsPath := filepath.Join(dir, "w.arms.tsv")
	os.WriteFile(armsPath, []byte("# comment\n\nrouted\t-no-triage -routes 1-2:haiku,5:opus\n"), 0o644)
	arms, err := loadArms(armsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-no-triage", "-routes", "1-2:haiku,5:opus"}
	if len(arms) != 1 || strings.Join(arms["routed"], " ") != strings.Join(want, " ") {
		t.Errorf("loadArms = %v, want routed -> %v", arms, want)
	}
}

// TestLoadGate: a gate with its own checks gets them from a copy, because its command line reaches the retry's prompt and must not lead back to the acceptance tests.
func TestLoadGate(t *testing.T) {
	plain, clean, err := loadGate(".", "hardgo")
	defer clean()
	if err != nil || plain != "go vet ./... && go test ./..." {
		t.Errorf("hardgo gate = %q, %v", plain, err)
	}
	gate, cleanChecks, err := loadGate(".", "hardgo-checked")
	if err != nil {
		t.Fatal(err)
	}
	_, script, found := strings.Cut(gate, "&& sh ")
	if !found || strings.Contains(gate, "{{") {
		t.Fatalf("gate = %q", gate)
	}
	repository, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(script, repository) {
		t.Errorf("gate runs from the repository: %s", script)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(script), "item04", "zz_gate_test.go")); err != nil {
		t.Error(err)
	}
	cleanChecks()
	if _, err := os.Stat(script); !os.IsNotExist(err) {
		t.Errorf("the copy outlived its run: %v", err)
	}
	if _, _, err := loadGate(".", "absent"); err == nil {
		t.Error("a missing gate must be an error")
	}
}

// TestIsolatePlan: a frontier cell must cost one item, not a plan, so every other open item is pre-marked done and the walk starts on the target.
func TestIsolatePlan(t *testing.T) {
	plan := "# fixture\n\n- [ ] `item01` [d1] first\n- [x] `item02` [d2] already done\n* [ ] `item03` [d5] star form\nprose line\n"
	got, err := IsolatePlan(plan, "item03")
	if err != nil {
		t.Fatal(err)
	}
	want := "# fixture\n\n- [x] `item01` [d1] first\n- [x] `item02` [d2] already done\n* [ ] `item03` [d5] star form\nprose line\n"
	if got != want {
		t.Errorf("isolated plan:\n%s\nwant:\n%s", got, want)
	}
	// The walk picks the FIRST unchecked item, so exactly one may remain open.
	if n := strings.Count(got, "[ ]"); n != 1 {
		t.Errorf("%d open items left, want 1", n)
	}
	// A typo in -only must be loud: silently running the whole plan would bill five items and score one.
	if _, err := IsolatePlan(plan, "nope"); err == nil {
		t.Error("an unknown item id must be an error")
	}
	if _, err := IsolatePlan(plan, "item02"); err == nil {
		t.Error("an already-done item is not open, so it must be an error too")
	}
}

// TestDryRunSpendsNothing: the default is a dry matrix. If this test ever execs, the harness has become dangerous to run by accident.
func TestDryRunSpendsNothing(t *testing.T) {
	origClaude, origCmd := execClaude, execCmd
	execClaude = func(string, []string) (string, error) {
		t.Fatal("dry run must not exec claude")
		return "", nil
	}
	execCmd = func(string, string, ...string) (string, error) {
		t.Fatal("dry run must not exec anything")
		return "", nil
	}
	t.Cleanup(func() { execClaude, execCmd = origClaude, origCmd })

	var out, errb bytes.Buffer
	if code := run([]string{"-mode", "triage", "-workload", "router-12", "-arms", "shipped,baseline", "-k", "4"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "8 run(s) would execute") {
		t.Errorf("dry output must state the matrix size:\n%s", out.String())
	}
	// Missing arguments are a usage error, not an accidental run.
	if code := run([]string{"-mode", "triage"}, &out, &errb); code != 2 {
		t.Error("no workload/arms must exit 2")
	}
}

// TestShippedWorkloadsParse keeps the checked-in workloads honest: ids in a truth file must match the plan's items, and every walk arm must name flags the router CLI still accepts.
func TestShippedWorkloadsParse(t *testing.T) {
	truth, _, err := loadTruth(filepath.Join("workloads", "router-12.truth.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := os.ReadFile(filepath.Join("workloads", "router-12.md"))
	if err != nil {
		t.Fatal(err)
	}
	markers := ParseMarkers(string(plan))
	if len(markers) != len(truth) {
		t.Errorf("plan has %d items, truth has %d", len(markers), len(truth))
	}
	for id := range truth {
		if _, ok := markers[id]; !ok {
			t.Errorf("truth names %q, which the plan does not contain", id)
		}
	}
	for id, d := range markers {
		if d != 0 {
			t.Errorf("item %q ships pre-annotated [d%d]; the triage workload must start bare", id, d)
		}
	}
	for _, workload := range []string{"tinygo", "hardgo"} {
		arms, err := loadArms(filepath.Join("workloads", workload+".arms.tsv"))
		if err != nil {
			t.Fatal(err)
		}
		if len(arms) < 2 {
			t.Fatalf("%s: expected several walk arms, got %v", workload, arms)
		}
		for name, flags := range arms {
			for i, f := range flags {
				if f == "-routes" && i+1 < len(flags) {
					if _, err := router.ParseRoutes(flags[i+1]); err != nil {
						t.Errorf("%s arm %q has an unparseable route spec: %v", workload, name, err)
					}
				}
			}
		}
	}
}
