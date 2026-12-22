package main

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/noelruault/router"
)

const builtInLine = "routes: 1-2:haiku,3-4:sonnet,5:opus (built in"

// TestWhichModelRuns covers every combination of the flags that choose a model. The plan has one unmarked item, so a paid triage cycle shows up as the first call.
func TestWhichModelRuns(t *testing.T) {
	const triaged = "haiku (triage)"
	for _, tc := range []struct {
		name    string
		flags   []string
		want    []string // one entry per claude call: "" is claude's own default
		builtIn bool
	}{
		{"no flags", nil, []string{triaged, "haiku", "sonnet", "opus"}, true},
		{"no flags, no triage", []string{"-no-triage"}, []string{"", "sonnet", "opus"}, true},
		{"effort alone keeps the table", []string{"-effort", "low"}, []string{triaged, "haiku", "sonnet", "opus"}, true},
		{"model only", []string{"-model", "sonnet"}, []string{"sonnet", "sonnet", "sonnet"}, false},
		{"routes only", []string{"-routes", "1-4:fable"}, []string{triaged, "fable", "fable", ""}, false},
		{"model with routes", []string{"-model", "sonnet", "-routes", "1-2:haiku"}, []string{triaged, "haiku", "sonnet", "sonnet"}, false},
		{"an empty model", []string{"-model", ""}, []string{"", "", ""}, false},
		{"routing switched off", []string{"-routes", ""}, []string{"", "", ""}, false},
		{"routing switched off, with a model", []string{"-routes=", "-model", "opus"}, []string{"opus", "opus", "opus"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := writePlan(t, "- [ ] `A` unmarked\n- [ ] `B` [d3] middle\n- [ ] `C` [d5] hard\n")
			var got []string
			fakeExec(t, func(_ string, args []string) (string, error) {
				model := flagValue(args, "--model")
				if args[len(args)-1] == router.TriagePrompt("plan.md") {
					model += " (triage)"
					data, _ := os.ReadFile(plan)
					os.WriteFile(plan, bytes.Replace(data, []byte("`A` "), []byte("`A` [d1] "), 1), 0o644)
				}
				got = append(got, model)
				return envelope(0.01, 1, 10, 10, 0), nil
			})
			var out, errb bytes.Buffer
			if code := run(append([]string{"run", plan}, tc.flags...), &out, &errb); code != 0 {
				t.Fatalf("exit %d: %s", code, errb.String())
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("models = %q, want %q", got, tc.want)
			}
			if strings.HasPrefix(out.String(), builtInLine) != tc.builtIn {
				t.Errorf("stdout must name the built-in table exactly when it is used:\n%s", out.String())
			}
		})
	}
}

// TestEscalateWithAndWithoutATable: only a table gives a marker a next band, so -model alone climbs in effort and pays for no triage.
func TestEscalateWithAndWithoutATable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
		want  []string
	}{
		{"no flags", nil, []string{"haiku (triage)", "sonnet/", "opus/"}},
		{"model only", []string{"-model", "sonnet", "-effort", "low"}, []string{"sonnet/low", "sonnet/medium"}},
		{"model only, no effort to raise", []string{"-model", "sonnet"}, []string{"sonnet/", "sonnet/"}},
		{"routes only", []string{"-routes", "4:haiku,5:sonnet"}, []string{"haiku (triage)", "haiku/", "sonnet/"}},
		{"model with routes", []string{"-model", "fable", "-routes", "5:opus"}, []string{"haiku (triage)", "fable/", "opus/"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := writePlan(t, "- [ ] `A` unmarked\n")
			var got []string
			fakeExec(t, func(_ string, args []string) (string, error) {
				if args[len(args)-1] == router.TriagePrompt("plan.md") {
					got = append(got, flagValue(args, "--model")+" (triage)")
					os.WriteFile(plan, []byte("- [ ] `A` [d4] unmarked\n"), 0o644)
					return envelope(0.01, 1, 10, 10, 0), nil
				}
				got = append(got, flagValue(args, "--model")+"/"+flagValue(args, "--effort"))
				return errEnvelope("boom"), nil
			})
			var out, errb bytes.Buffer
			if code := run(append([]string{"run", plan, "-escalate"}, tc.flags...), &out, &errb); code != 1 {
				t.Fatalf("exit %d: %s", code, errb.String())
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("cycles = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDryRunShowsTheTable(t *testing.T) {
	fakeExec(t, func(string, []string) (string, error) {
		t.Error("a dry run executes nothing")
		return "", nil
	})
	plan := writePlan(t, "- [ ] `A` [d1] easy\n- [ ] `B` [d5] hard\n- [ ] `C` unmarked\n")
	var out, errb bytes.Buffer
	if code := run([]string{"run", plan, "-dry"}, &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	for _, want := range []string{builtInLine, " 1. haiku ", " 2. opus ", " 3. (cli default) *", "one haiku cycle would add"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no flags: missing %q in\n%s", want, out.String())
		}
	}
	out.Reset()
	if code := run([]string{"run", plan, "-dry", "-model", "sonnet"}, &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	if strings.Contains(out.String(), "built in") || strings.Contains(out.String(), "triage") || strings.Count(out.String(), "sonnet") != 3 {
		t.Errorf("-model only:\n%s", out.String())
	}
}

// TestEmptyRoutesStayOffInTheLibrary: loopctl reads an empty table as "no routing".
func TestEmptyRoutesStayOffInTheLibrary(t *testing.T) {
	if table, err := router.ParseRoutes(""); err != nil || len(table) != 0 {
		t.Errorf("ParseRoutes(\"\") = %v, %v", table, err)
	}
}

func TestConsultProblemDefaultAdvisor(t *testing.T) {
	path := writeProblem(t, problemText)
	var model string
	fakeExec(t, func(_ string, args []string) (string, error) {
		model = flagValue(args, "--model")
		return adviceWithSession(1)
	})
	if code, stdout, stderr := ask(t, path); code != 0 || model != "opus" || !strings.Contains(stdout, "asking opus") {
		t.Errorf("exit %d, model %q\n%s%s", code, model, stdout, stderr)
	}
}
