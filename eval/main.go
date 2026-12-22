// Command eval is router's measurement harness: run a change against a fixed workload, k times per arm, and score it.
// It exists because "this should route better" is a claim, not a result: a fixed workload, one comparable metric set, every run logged.
//
// Two modes, both spending REAL money through the real claude CLI:
//
//	eval -mode triage -workload router-12 -arms shipped,baseline -k 5 -run
//
//	eval -mode walk -workload tinygo -arms routed,under-escalate -k 1 -run
//
// triage scores how a triage prompt classifies a labelled plan, on ROUTE agreement rather than marker equality: under "1-2:haiku,3-4:sonnet,5:opus" a d3 labelled d4 costs nothing, while a d5 labelled d2 sends work that needs opus to haiku.
// walk runs the real `router run` end to end and scores what it shipped with hidden acceptance tests the cycles never see, so correctness is judged by the same yardstick for every arm.
//
// Deliberately NOT a Go test: `make check` stays hermetic and free (CONTRIBUTING.md's hard rule), and nothing here spends anything unless you pass -run.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/noelruault/router"
)

// execClaude runs one triage cycle. A package var for the same reason cmd/router has one: the harness's own tests must never reach the network.
var execClaude = func(dir string, args []string) (string, error) {
	cmd := exec.Command("claude", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// execCmd runs an arbitrary command for the walk mode (the router binary, go build, go test) and reports its combined output.
var execCmd = func(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usage = `usage: eval -mode triage|walk -workload <name> -arms <a,b,...> [-k N] [-run]

Measures a router change against a fixed workload. Prints the matrix and an
estimated spend by default; -run is what actually spends money.

  -mode triage   score a triage prompt's [dN] classification against labelled
                 ground truth, on route agreement under -routes.
                 Arms: "shipped" (the live router.TriagePrompt) or the name of
                 an eval/arms/triage/<name>.txt file, {{plan}} substituted.
  -mode walk     run the real router binary over a fixture repo and score what
                 it shipped with hidden acceptance tests, plus cost, failed
                 cycles and escalations from the ledger it wrote.
                 Arms come from eval/workloads/<name>.arms.tsv (name<TAB>flags).

Results append to eval/results/<utc>-<mode>-<workload>.json. Add an arm by
adding a file or a tsv line; no code change.
`

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mode := fs.String("mode", "triage", "triage (classification) or walk (end-to-end)")
	workload := fs.String("workload", "", "workload name under eval/workloads")
	armList := fs.String("arms", "", "comma-separated arm names")
	k := fs.Int("k", 3, "repeats per arm; run-to-run variance is the point, so k=1 proves little")
	model := fs.String("model", "claude-haiku-4-5", "triage mode: the classifying model")
	routes := fs.String("routes", "1-2:haiku,3-4:sonnet,5:opus", "route table the triage score is judged against")
	budget := fs.Float64("budget-usd", 8, "walk mode: -budget-usd handed to each router run, so one bad arm cannot drain the account")
	only := fs.String("only", "", "walk mode: run just this item id, by marking every other item done in the copied plan (frontier cells cost one item, not a plan)")
	gateName := fs.String("gate", "", `walk mode: use workloads/<name>.gate instead of the workload's own; {{checks}} in it becomes a private copy of workloads/testdata/<name>, so a gate can run checks no cycle wrote`)
	doRun := fs.Bool("run", false, "actually execute (and spend); without it, print the matrix only")
	root := fs.String("root", ".", "repo root (eval/ lives under it)")
	out := fs.String("out", "", `results directory (default "<root>/eval/results")`)
	fs.Usage = func() { fmt.Fprint(fs.Output(), usage); fs.PrintDefaults() }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *workload == "" || *armList == "" {
		fs.Usage()
		return 2
	}
	arms := strings.Split(*armList, ",")
	rt, err := router.ParseRoutes(*routes)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	// Absolute: the walk mode runs cp/go/router with Dir set to a temp tree, where a relative workload path would resolve to nothing.
	absRoot, err := filepath.Abs(*root)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	evalDir := filepath.Join(absRoot, "eval")
	if *out == "" {
		*out = filepath.Join(evalDir, "results")
	}

	fmt.Fprintf(stdout, "mode %s · workload %s · arms %v · k %d\n", *mode, *workload, arms, *k)
	if !*doRun {
		fmt.Fprintf(stdout, "%d run(s) would execute. Re-run with -run to spend.\n", len(arms)*(*k))
		return 0
	}

	started := time.Now()
	var payload any
	switch *mode {
	case "triage":
		payload, err = runTriage(evalDir, *workload, arms, *k, *model, rt, stdout, stderr)
	case "walk":
		if *gateName == "" {
			*gateName = *workload
		}
		payload, err = runWalk(evalDir, *workload, *gateName, arms, *k, *budget, *only, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown -mode %q\n", *mode)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	rec := map[string]any{
		"ts": started.UTC().Format(time.RFC3339), "mode": *mode, "workload": *workload,
		"arms": arms, "k": *k, "model": *model, "routes": *routes, "gate": *gateName, "results": payload,
	}
	path, err := writeResult(*out, started, *mode, *workload, rec)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "\nrecorded %s\n", path)
	return 0
}

// ---------- triage mode ----------

// triageRun is one classification cycle's outcome.
type triageRun struct {
	Arm        string         `json:"arm"`
	Run        int            `json:"run"`
	Markers    map[string]int `json:"markers"`
	Annotated  int            `json:"annotated"`
	RouteAgree int            `json:"route_agree"`
	Exact      int            `json:"exact"`
	MAE        float64        `json:"mae"`
	CostUSD    float64        `json:"cost_usd"`
}

func runTriage(evalDir, workload string, arms []string, k int, model string, rt router.RouteTable, stdout, stderr io.Writer) (any, error) {
	planPath := filepath.Join(evalDir, "workloads", workload+".md")
	plan, err := os.ReadFile(planPath)
	if err != nil {
		return nil, err
	}
	truth, notes, err := loadTruth(filepath.Join(evalDir, "workloads", workload+".truth.tsv"))
	if err != nil {
		return nil, err
	}
	var runs []triageRun
	for _, arm := range arms {
		prompt, err := triagePromptFor(evalDir, arm, filepath.Base(planPath))
		if err != nil {
			return nil, err
		}
		for i := 1; i <= k; i++ {
			dir, err := os.MkdirTemp("", "eval-triage-")
			if err != nil {
				return nil, err
			}
			target := filepath.Join(dir, filepath.Base(planPath))
			if err := os.WriteFile(target, plan, 0o644); err != nil {
				return nil, err
			}
			// The same argv cmd/router's triage pass uses, so the measurement covers the real cycle and not an approximation of it.
			args := []string{"-p", "--dangerously-skip-permissions", "--output-format", "json", "--model", model, prompt}
			envOut, execErr := execClaude(dir, args)
			env := router.ParseEnvelope(envOut)
			if execErr != nil {
				fmt.Fprintf(stderr, "%s/%d: %v\n", arm, i, execErr)
			}
			annotated, _ := os.ReadFile(target)
			got := ParseMarkers(string(annotated))
			r := triageRun{Arm: arm, Run: i, Markers: got, CostUSD: env.CostUSD}
			r.RouteAgree, r.Exact, r.MAE, r.Annotated = Score(truth, got, rt)
			runs = append(runs, r)
			fmt.Fprintf(stdout, "  %s/%d: routed %d/%d  exact %d/%d  mae %.2f  annotated %d/%d  $%.4f\n",
				arm, i, r.RouteAgree, len(truth), r.Exact, len(truth), r.MAE, r.Annotated, len(truth), r.CostUSD)
			os.RemoveAll(dir)
		}
	}
	reportTriage(stdout, runs, truth, notes)
	return runs, nil
}

// triagePromptFor renders an arm's prompt: "shipped" is the live library prompt (so the harness can never drift from what the executor sends), any other name is an eval/arms/triage/<name>.txt file with {{plan}} substituted.
func triagePromptFor(evalDir, arm, planName string) (string, error) {
	if arm == "shipped" {
		return router.TriagePrompt(planName), nil
	}
	b, err := os.ReadFile(filepath.Join(evalDir, "arms", "triage", arm+".txt"))
	if err != nil {
		return "", fmt.Errorf("arm %q: %w", arm, err)
	}
	return strings.ReplaceAll(strings.TrimRight(string(b), "\n"), "{{plan}}", planName), nil
}

func reportTriage(w io.Writer, runs []triageRun, truth map[string]int, notes map[string]string) {
	n := len(truth)
	byArm := map[string][]triageRun{}
	var order []string
	for _, r := range runs {
		if _, seen := byArm[r.Arm]; !seen {
			order = append(order, r.Arm)
		}
		byArm[r.Arm] = append(byArm[r.Arm], r)
	}
	fmt.Fprintf(w, "\narm                route agreement      exact        spend\n")
	for _, arm := range order {
		rs := byArm[arm]
		var ra, ex int
		var cost float64
		lo, hi := n, 0
		for _, r := range rs {
			ra += r.RouteAgree
			ex += r.Exact
			cost += r.CostUSD
			lo = min(lo, r.RouteAgree)
			hi = max(hi, r.RouteAgree)
		}
		fmt.Fprintf(w, "%-18s %.1f/%d (%.0f%%) %d-%d   %.1f/%d   $%.4f\n",
			arm, float64(ra)/float64(len(rs)), n, 100*float64(ra)/float64(len(rs))/float64(n), lo, hi,
			float64(ex)/float64(len(rs)), n, cost)
	}
	fmt.Fprintf(w, "\nper item (truth | markers per arm)\n")
	ids := make([]string, 0, len(truth))
	for id := range truth {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		fmt.Fprintf(w, "  %s d%d:", id, truth[id])
		for _, arm := range order {
			var vals []string
			for _, r := range byArm[arm] {
				vals = append(vals, strconv.Itoa(r.Markers[id]))
			}
			fmt.Fprintf(w, "  %s [%s]", arm, strings.Join(vals, " "))
		}
		fmt.Fprintf(w, "   (%s)\n", notes[id])
	}
}

// ---------- walk mode ----------

// walkRun is one end-to-end `router run` over the fixture.
type walkRun struct {
	Arm      string   `json:"arm"`
	Run      int      `json:"run"`
	Flags    []string `json:"flags"`
	Accepted []string `json:"accepted"`
	Rejected []string `json:"rejected"`
	// Why each rejected item failed, capped. The work tree is deleted after the run, so without this a rejection can only be diagnosed by paying for the cycle again.
	RejectWhy      map[string]string `json:"reject_why,omitempty"`
	Checked        int               `json:"checked_off"`
	CostUSD        float64           `json:"cost_usd"`
	InTok          int               `json:"in_tok"`
	OutTok         int               `json:"out_tok"`
	CacheTok       int               `json:"cache_read_tok"`
	CacheCreateTok int               `json:"cache_creation_tok"`
	Cycles         int               `json:"cycles"`
	Failed         int               `json:"failed_cycles"`
	Escalated      int               `json:"escalated_cycles"`
	Secs           int               `json:"secs"`
	Exit           int               `json:"exit"`
	// Ledger is every cycle of the run, without session ids: totals alone cannot say which model an advisor rescued.
	Ledger []router.UsageRecord `json:"ledger,omitempty"`
}

func runWalk(evalDir, workload, gateName string, arms []string, k int, budget float64, only string, stdout, stderr io.Writer) (any, error) {
	fixture := filepath.Join(evalDir, "workloads", workload)
	armFlags, err := loadArms(filepath.Join(evalDir, "workloads", workload+".arms.tsv"))
	if err != nil {
		return nil, err
	}
	gate, cleanGate, err := loadGate(evalDir, gateName)
	if err != nil {
		return nil, err
	}
	defer cleanGate()
	// Under testdata/ on purpose: these tests reference symbols the cycles have not written yet, so the go tool must skip them in the repo gate.
	acceptance := filepath.Join(evalDir, "workloads", "testdata", workload)
	items, err := itemDirs(acceptance)
	if err != nil {
		return nil, err
	}
	if only != "" {
		if !slices.Contains(items, only) {
			return nil, fmt.Errorf("-only %q: no such item in %s", only, acceptance)
		}
		items = []string{only}
	}

	// One binary for every arm: the thing under measurement is the flags, not the build.
	binDir, err := os.MkdirTemp("", "eval-bin-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(binDir)
	bin := filepath.Join(binDir, "router")
	if out, err := execCmd(filepath.Dir(evalDir), "go", "build", "-o", bin, "./cmd/router"); err != nil {
		return nil, fmt.Errorf("building router: %v: %s", err, out)
	}

	itemsAll, err := itemDirs(acceptance)
	if err != nil {
		return nil, err
	}

	var runs []walkRun
	for _, arm := range arms {
		flags, ok := armFlags[arm]
		if !ok {
			return nil, fmt.Errorf("arm %q not in %s.arms.tsv", arm, workload)
		}
		for i := 1; i <= k; i++ {
			dir, err := os.MkdirTemp("", "eval-walk-")
			if err != nil {
				return nil, err
			}
			work := filepath.Join(dir, workload)
			if out, err := execCmd(dir, "cp", "-R", fixture, work); err != nil {
				return nil, fmt.Errorf("copying fixture: %v: %s", err, out)
			}
			// -only: the walk always starts at the first UNCHECKED item, so isolating one means marking the others done. No router change needed.
			planPath := filepath.Join(work, "plan.md")
			if only != "" {
				plan, err := os.ReadFile(planPath)
				if err != nil {
					return nil, err
				}
				isolated, err := IsolatePlan(string(plan), only)
				if err != nil {
					return nil, err
				}
				if err := os.WriteFile(planPath, []byte(isolated), 0o644); err != nil {
					return nil, err
				}
			}
			args := append([]string{"run", "plan.md",
				"-budget-usd", strconv.FormatFloat(budget, 'f', -1, 64),
				"-gate", gate}, flags...)
			start := time.Now()
			out, execErr := execCmd(work, bin, args...)
			r := walkRun{Arm: arm, Run: i, Flags: flags, Secs: int(time.Since(start).Seconds())}
			if ee, isExit := execErr.(*exec.ExitError); isExit {
				r.Exit = ee.ExitCode()
			} else if execErr != nil {
				fmt.Fprintf(stderr, "%s/%d: %v\n%s\n", arm, i, execErr, out)
				r.Exit = -1
			}
			// The work tree goes away below, and what router said about a failure goes with it.
			fmt.Fprintln(stdout, strings.TrimSpace(out))
			st := LedgerStats(filepath.Join(work, "plan.usage.jsonl"))
			r.Ledger = st.Records
			r.CostUSD, r.Cycles, r.Failed, r.Escalated = st.CostUSD, st.Cycles, st.Failed, st.Escalated
			r.InTok, r.OutTok, r.CacheTok, r.CacheCreateTok = st.InTok, st.OutTok, st.CacheTok, st.CacheCreateTok
			plan, _ := os.ReadFile(planPath)
			r.Checked = strings.Count(string(plan), "- [x]")
			if only != "" {
				// The isolating pre-marks are not work this arm did.
				r.Checked -= len(itemsAll) - 1
			}
			// Hidden acceptance: the arms never see these tests, so "shipped" means the same thing for all of them.
			for _, id := range items {
				ok, why := acceptItem(work, acceptance, id)
				if ok {
					r.Accepted = append(r.Accepted, id)
					continue
				}
				r.Rejected = append(r.Rejected, id)
				if r.RejectWhy == nil {
					r.RejectWhy = map[string]string{}
				}
				r.RejectWhy[id] = why
				fmt.Fprintf(stdout, "    %s rejected: %s\n", id, firstFailure(why))
			}
			runs = append(runs, r)
			fmt.Fprintf(stdout, "  %s/%d: accepted %d/%d  checked %d  $%.2f  %s tok (cache read %s, create %s)  %d cycles (%d failed, %d escalated)  %ds  exit %d\n",
				arm, i, len(r.Accepted), len(items), r.Checked, r.CostUSD,
				router.KTok(r.InTok+r.OutTok), router.KTok(r.CacheTok), router.KTok(r.CacheCreateTok), r.Cycles, r.Failed, r.Escalated, r.Secs, r.Exit)
			os.RemoveAll(dir)
		}
	}
	reportWalk(stdout, runs, len(items))
	return runs, nil
}

// acceptItem copies the hidden test for one item into the finished work tree and reports whether it passes, plus the test output when it does not. -race because a d5 concurrency item that only passes without it has not shipped.
func acceptItem(work, acceptance, id string) (bool, string) {
	src := filepath.Join(acceptance, id, "zz_acceptance_test.go")
	b, err := os.ReadFile(src)
	if err != nil {
		return false, "no acceptance test: " + err.Error()
	}
	dst := filepath.Join(work, id)
	if _, err := os.Stat(dst); err != nil {
		return false, "the cycle never created package " + id
	}
	if err := os.WriteFile(filepath.Join(dst, "zz_acceptance_test.go"), b, 0o644); err != nil {
		return false, err.Error()
	}
	out, err := execCmd(work, "go", "test", "-race", "-count=1", "-timeout", "120s", "./"+id+"/")
	if err == nil {
		return true, ""
	}
	return false, router.CapRunes(strings.TrimSpace(out), 2000)
}

// firstFailure pulls the first meaningful line out of a go test failure for the progress line, leaving the full output in the result record.
func firstFailure(out string) string {
	for line := range strings.SplitSeq(out, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "=== RUN") || strings.HasPrefix(t, "--- FAIL") || strings.HasPrefix(t, "FAIL") || strings.HasPrefix(t, "ok ") {
			continue
		}
		return router.CapRunes(t, 160)
	}
	return "(no output)"
}

func reportWalk(w io.Writer, runs []walkRun, items int) {
	fmt.Fprintf(w, "\narm                accepted   cost $  fresh  cache-r  cache-c  cycles  failed  escalated  secs\n")
	byArm := map[string][]walkRun{}
	var order []string
	for _, r := range runs {
		if _, seen := byArm[r.Arm]; !seen {
			order = append(order, r.Arm)
		}
		byArm[r.Arm] = append(byArm[r.Arm], r)
	}
	for _, arm := range order {
		rs := byArm[arm]
		var acc, cyc, fail, esc, secs, fresh, cacheRead, cacheCreate int
		var cost float64
		for _, r := range rs {
			acc += len(r.Accepted)
			cyc += r.Cycles
			fail += r.Failed
			esc += r.Escalated
			secs += r.Secs
			fresh += r.InTok + r.OutTok
			cacheRead += r.CacheTok
			cacheCreate += r.CacheCreateTok
			cost += r.CostUSD
		}
		n := float64(len(rs))
		fmt.Fprintf(w, "%-18s %.1f/%d    %6.2f  %6s  %7s  %7s  %5.1f   %5.1f   %6.1f   %4.0f\n",
			arm, float64(acc)/n, items, cost/n, router.KTok(int(float64(fresh)/n)), router.KTok(int(float64(cacheRead)/n)), router.KTok(int(float64(cacheCreate)/n)),
			float64(cyc)/n, float64(fail)/n, float64(esc)/n, float64(secs)/n)
	}
	fmt.Fprintf(w, "\nper item (accepted by arm)\n")
	seen := map[string]bool{}
	var ids []string
	for _, r := range runs {
		for _, id := range append(append([]string{}, r.Accepted...), r.Rejected...) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		fmt.Fprintf(w, "  %s:", id)
		for _, arm := range order {
			ok := 0
			for _, r := range byArm[arm] {
				for _, a := range r.Accepted {
					if a == id {
						ok++
					}
				}
			}
			fmt.Fprintf(w, "  %s %d/%d", arm, ok, len(byArm[arm]))
		}
		fmt.Fprintln(w)
	}
}

// ---------- scoring (pure, unit-tested) ----------

// ParseMarkers maps each backticked item id in a plan to the [dN] it carries (0 = unannotated).
func ParseMarkers(plan string) map[string]int {
	got := map[string]int{}
	for line := range strings.SplitSeq(plan, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "- [") && !strings.HasPrefix(t, "* [") {
			continue
		}
		id := router.TicketID(t)
		if id == "" {
			continue
		}
		d, _ := router.DifficultyMarker(t)
		got[id] = d
	}
	return got
}

// Score compares assigned markers with ground truth. Route agreement is the metric that matters: it counts items whose marker lands in the same band of rt as the truth's, because that is the only difference a checklist item can feel.
func Score(truth, got map[string]int, rt router.RouteTable) (routeAgree, exact int, mae float64, annotated int) {
	var errs, n float64
	for id, want := range truth {
		g := got[id]
		if g > 0 {
			annotated++
			errs += absInt(g - want)
			n++
		}
		if g == want {
			exact++
		}
		if rt.ModelFor(g) == rt.ModelFor(want) {
			routeAgree++
		}
	}
	if n > 0 {
		mae = errs / n
	}
	return routeAgree, exact, mae, annotated
}

func absInt(n int) float64 {
	if n < 0 {
		return float64(-n)
	}
	return float64(n)
}

// Stats is what one walk's ledger adds up to.
// Tokens are separate from cost on purpose: routing to a cheaper model moves DOLLARS without moving token counts much, while lowering effort moves TOKENS. Conflating the two is how "router saves tokens" becomes an unfalsifiable claim.
type Stats struct {
	CostUSD                 float64
	InTok, OutTok, CacheTok int
	CacheCreateTok          int
	Cycles, Failed          int
	Escalated               int
	Records                 []router.UsageRecord
}

// IsolatePlan marks every open checklist item except id as done, so a walk over the result runs exactly one item.
// It is how a frontier cell gets priced: measuring "cheapest config that ships item N" must not pay for items 1..N-1 on every cell.
func IsolatePlan(plan, id string) (string, error) {
	lines := strings.Split(plan, "\n")
	found := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if !router.Unchecked(t) {
			continue
		}
		if router.TicketID(t) == id {
			found = true
			continue
		}
		lines[i] = strings.Replace(l, "[ ]", "[x]", 1)
	}
	if !found {
		return "", fmt.Errorf("item %q is not an open item in the plan", id)
	}
	return strings.Join(lines, "\n"), nil
}

// LedgerStats totals what a walk actually spent: every cycle is ledgered, so failed and escalated attempts are visible here and not just the productive ones.
func LedgerStats(path string) Stats {
	var st Stats
	f, err := os.Open(path)
	if err != nil {
		return st
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for {
		var rec router.UsageRecord
		if err := dec.Decode(&rec); err != nil {
			break
		}
		rec.SessionID = ""
		st.Records = append(st.Records, rec)
		st.Cycles++
		st.CostUSD += rec.CostUSD
		st.InTok += rec.InTok
		st.OutTok += rec.OutTok
		st.CacheTok += rec.CacheTk
		st.CacheCreateTok += rec.CacheCreateTk
		switch rec.Outcome {
		case "fail":
			st.Failed++
		case "escalated":
			st.Failed++
			st.Escalated++
		}
	}
	return st
}

// ---------- workload files ----------

// loadTruth reads "<id>\t<difficulty>\t<note>" ground truth.
func loadTruth(path string) (map[string]int, map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	truth, notes := map[string]int{}, map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 2 {
			return nil, nil, fmt.Errorf("%s: bad truth line %q", path, line)
		}
		d, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil {
			return nil, nil, fmt.Errorf("%s: bad difficulty in %q", path, line)
		}
		truth[parts[0]] = d
		if len(parts) == 3 {
			notes[parts[0]] = parts[2]
		}
	}
	return truth, notes, nil
}

// loadGate reads workloads/<name>.gate. A gate that names {{checks}} gets a copy of testdata/<name> outside the repository: a failing gate's command line reaches the retry's prompt, and a path into the repository would lead it to the acceptance tests.
// clean removes the copy.
func loadGate(evalDir, name string) (gate string, clean func(), err error) {
	clean = func() {}
	body, err := os.ReadFile(filepath.Join(evalDir, "workloads", name+".gate"))
	if err != nil {
		return "", clean, err
	}
	gate = strings.TrimSpace(string(body))
	if !strings.Contains(gate, "{{checks}}") {
		return gate, clean, nil
	}
	dir, err := os.MkdirTemp("", "eval-checks-")
	if err != nil {
		return "", clean, err
	}
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(evalDir, "workloads", "testdata", name))); err != nil {
		os.RemoveAll(dir)
		return "", clean, err
	}
	return strings.ReplaceAll(gate, "{{checks}}", dir), func() { os.RemoveAll(dir) }, nil
}

// loadArms reads "<name>\t<flags...>" walk arms. Adding an arm is a line, not a code change.
func loadArms(path string) (map[string][]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	arms := map[string][]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, flags, found := strings.Cut(line, "\t")
		if !found {
			return nil, fmt.Errorf("%s: bad arm line %q", path, line)
		}
		arms[strings.TrimSpace(name)] = strings.Fields(flags)
	}
	return arms, nil
}

// itemDirs lists the item ids a walk workload has hidden acceptance tests for.
func itemDirs(acceptance string) ([]string, error) {
	entries, err := os.ReadDir(acceptance)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids, nil
}

func writeResult(dir string, started time.Time, mode, workload string, rec map[string]any) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%s-%s.json", started.UTC().Format("20060102-150405"), mode, workload)
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	return path, os.WriteFile(path, append(b, '\n'), 0o644)
}
