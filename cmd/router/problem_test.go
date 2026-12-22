package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const problemText = "# Flaky queue\n\nSubmit blocks after the first error.\n\n## Ruled out\n\n- a larger buffer\n\n## Questions\n\n1. Why does it hang?\n"

func writeProblem(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "problem.md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func ask(t *testing.T, path string, extra ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = run(append([]string{"consult", path}, extra...), &out, &errb)
	return code, out.String(), errb.String()
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestConsultProblem: an answer lands in the file, the same advisor continues its session with the changed file, and another one starts fresh and sees everything.
func TestConsultProblem(t *testing.T) {
	path := writeProblem(t, problemText)
	directory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var calls []round
	fakeExec(t, func(dir string, args []string) (string, error) {
		if dir != directory {
			t.Errorf("the advisor must run where the command does, not in %s", dir)
		}
		if flagValue(args, "--tools") != "Read,Grep,Glob" || flagValue(args, "--permission-mode") != "dontAsk" || slices.Contains(args, "--dangerously-skip-permissions") {
			t.Errorf("the advisor could write: %v", args)
		}
		calls = append(calls, round{flagValue(args, "--model"), flagValue(args, "--resume"), args[len(args)-1]})
		return adviceWithSession(len(calls))
	})

	if code, _, stderr := ask(t, path, "-ask", "opus:high"); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	saved := readText(t, path)
	if !strings.HasPrefix(saved, problemText) || !strings.Contains(saved, " · opus/high\n\n> advice-1\n\nVerdict: open\n") {
		t.Errorf("file:\n%s", saved)
	}
	if err := appendText(path, 0, "It did not work, now it panics.\n"); err != nil {
		t.Fatal(err)
	}
	for _, advisor := range []string{"opus:high", "sonnet", "opus:high"} {
		if code, _, stderr := ask(t, path, "-ask", advisor); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	}
	if got, want := routesOf(calls), []string{"opus", "opus<session-1", "sonnet", "opus<session-2"}; !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if !strings.Contains(calls[1].prompt, "now it panics") || !strings.Contains(calls[1].prompt, "You answered this before") {
		t.Errorf("follow-up:\n%s", calls[1].prompt)
	}
	if fresh := calls[2].prompt; !strings.Contains(fresh, "Why does it hang?") || !strings.Contains(fresh, "advice-2") || strings.Contains(fresh, "You answered this before") {
		t.Errorf("fresh advisor:\n%s", fresh)
	}
	if records := readLedger(t, path); len(records) != 4 || records[0].Role != "advisor" || records[0].CostUSD != 0.30 || records[0].Summary != "problem.md" {
		t.Errorf("ledger = %+v", records)
	}
}

// TestConsultProblemStartsFresh covers every reason not to trust the session the ledger names.
func TestConsultProblemStartsFresh(t *testing.T) {
	answered := problemText + "\n## Attempt · 2026-01-01 10:00 · opus\n\n> try this\n"
	record := func(session string) string {
		return `{"model":"opus","role":"advisor","summary":"problem.md","session_id":"` + session + `"}` + "\n"
	}
	for _, tc := range []struct {
		name, problem, ledger string
		want                  []string
	}{
		{"a new problem in an old file name", problemText, record("old"), []string{"opus"}},
		{"no ledger", answered, "", []string{"opus"}},
		{"a session that is really a flag", answered, record("--dangerously-skip-permissions"), []string{"opus"}},
		{"an answer from somebody else only", strings.Replace(answered, "opus", "sonnet", 1), record("old"), []string{"opus"}},
		{"another file's session", answered, strings.Replace(record("old"), "problem.md", "other.md", 1), []string{"opus"}},
		{"a session that is gone", answered, "not json\n" + record("old"), []string{"opus<old", "opus"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeProblem(t, tc.problem)
			if tc.ledger != "" {
				if err := os.WriteFile(strings.TrimSuffix(path, ".md")+".usage.jsonl", []byte(tc.ledger), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var calls []round
			fakeExec(t, func(_ string, args []string) (string, error) {
				calls = append(calls, round{flagValue(args, "--model"), flagValue(args, "--resume"), args[len(args)-1]})
				if slices.Contains(args, "--resume") {
					return "No conversation found", errors.New("exit status 1")
				}
				return adviceWithSession(1)
			})
			if code, _, stderr := ask(t, path, "-ask", "opus"); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			if got := routesOf(calls); !slices.Equal(got, tc.want) {
				t.Errorf("calls = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestConsultProblemRefusesBeforeSpending(t *testing.T) {
	fakeExec(t, func(string, []string) (string, error) {
		t.Error("nothing may be spent")
		return "", nil
	})
	readOnly := writeProblem(t, problemText)
	if err := os.Chmod(readOnly, 0o444); err != nil {
		t.Fatal(err)
	}
	good := writeProblem(t, problemText)
	cases := [][]string{
		{},
		{"-ask", "opus"},
		{good},
		{good, "-ask", ""},
		{good, "-ask", "opus,sonnet"},
		{good, "-ask", "opus:"},
		{good, "-ask", "opus", "extra"},
		{good, "-ask", "codex:gpt-x"},
		{good + ".missing", "-ask", "opus"},
		{writeProblem(t, " \n"), "-ask", "opus"},
		{writeProblem(t, strings.Repeat("x", maximumProblem+1)), "-ask", "opus"},
	}
	if os.Getuid() != 0 { // root can write to a read-only file
		cases = append(cases, []string{readOnly, "-ask", "opus"})
	}
	for _, args := range cases {
		var out, errb bytes.Buffer
		if code := run(append([]string{"consult"}, args...), &out, &errb); code != 2 || errb.Len() == 0 {
			t.Errorf("consult %.80v: exit %d, stderr %q", args, code, errb.String())
		}
	}
	if readText(t, good) != problemText {
		t.Error("a refused call must leave the file alone")
	}
}

func TestConsultProblemFailures(t *testing.T) {
	t.Run("no answer", func(t *testing.T) {
		path := writeProblem(t, problemText)
		fakeExec(t, func(string, []string) (string, error) { return errEnvelope("overloaded"), nil })
		if code, stdout, stderr := ask(t, path, "-ask", "opus"); code != 1 || !strings.Contains(stdout, "overloaded") || !strings.Contains(stderr, "FAIL problem.md") {
			t.Errorf("exit %d\n%s\n%s", code, stdout, stderr)
		}
		if readText(t, path) != problemText {
			t.Error("no answer, no attempt in the file")
		}
	})
	t.Run("the file is gone when the answer arrives", func(t *testing.T) {
		path := writeProblem(t, problemText)
		fakeExec(t, func(string, []string) (string, error) {
			os.Remove(path)
			return adviceWithSession(1)
		})
		if code, stdout, stderr := ask(t, path, "-ask", "opus"); code != 1 || !strings.Contains(stdout, "advice-1") || !strings.Contains(stderr, "not saved") {
			t.Errorf("exit %d\n%s\n%s", code, stdout, stderr)
		}
	})
	t.Run("the ledger cannot be written and the session is gone", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root can write to a read-only file")
		}
		path := writeProblem(t, problemText+"\n## Attempt · 2026-01-01 10:00 · opus\n\n> try this\n")
		record := `{"model":"opus","role":"advisor","summary":"problem.md","session_id":"old"}` + "\n"
		if err := os.WriteFile(strings.TrimSuffix(path, ".md")+".usage.jsonl", []byte(record), 0o444); err != nil {
			t.Fatal(err)
		}
		fakeExec(t, func(_ string, args []string) (string, error) {
			if slices.Contains(args, "--resume") {
				return "No conversation found", errors.New("exit status 1")
			}
			return adviceWithSession(1)
		})
		if code, stdout, _ := ask(t, path, "-ask", "opus"); code != 0 || !strings.Contains(stdout, "(usage ledger)") || !strings.Contains(readText(t, path), "advice-1") {
			t.Errorf("exit %d\n%s", code, stdout)
		}
	})
}
