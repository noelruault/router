package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const answerHeading = "\n## Attempt · 2026-01-02 10:00 · opus\n\n> try this\n\n"

// guideTemplate is the template exactly as `router agent` prints it.
func guideTemplate(t *testing.T) string {
	t.Helper()
	_, rest, found := strings.Cut(agentDoc, "       # <the problem in one line>")
	template, _, closed := strings.Cut(rest, "   Name files, do not paste them")
	if !found || !closed {
		t.Fatal("the guide has no template")
	}
	return "# <the problem in one line>" + strings.ReplaceAll(template, "\n       ", "\n")
}

func TestProblemCheckNamesWhatIsMissing(t *testing.T) {
	const happens, tried, question = "what happens", "already tried", "a question"
	fence := "```"
	for _, tc := range []struct {
		name, text string
		missing    []string
	}{
		{"complete", problemText, nil},
		{"the example in the repository", readText(t, "../../examples/problem.md"), nil},
		{"the template left empty", guideTemplate(t), []string{happens, tried, question}},
		{"only a title", "# It hangs\n", []string{happens, tried, question}},
		{"no question", "It hangs.\n## Ruled out\n- a larger buffer\n", []string{question}},
		{"nothing tried", "It hangs.\n## Questions\nWhy?\n", []string{tried}},
		{"nothing described", "# It hangs\n## What I tried\nnothing yet\n## Question\nWhy?\n", []string{happens}},
		{"an empty section", problemText + "\n## Ruled out\n", nil},
		{"headings with nothing below", "It hangs.\n## Ruled out\n\n-\n## Questions\n1.\n", []string{tried, question}},
		{"a shell comment in a code block is not a heading", "It hangs.\n## Ruled out\n" + fence + "\n# questions\nmake\n" + fence + "\n", []string{question}},
		{"smaller headings stay in their section", "It hangs.\n## Ruled out\n### Buffers\n- larger\n## Questions\n### First\nWhy?\n", nil},
		{"the question is a smaller heading", "It hangs.\n## Ruled out\n- a buffer\n## Questions\n### 1. Why does what I tried hang?\n", nil},
		{"the question is the heading", "It hangs.\n## Ruled out\n- a buffer\n## Question: why does it hang?\n", nil},
		{"a number sign is not a heading", "It hangs.\n## Ruled out\n#1 a larger buffer\n## Questions\nWhy?\n", nil},
		{"retried is not tried", "## What happens when a job is retried\nIt hangs.\n## Retried jobs\nx\n## Questions\nWhy?\n", []string{tried}},
		{"what happens, in other words", "## What happens when I tried it\nIt hangs.\n## Questions\nWhy?\n", []string{tried}},
		{"code on one line", "It hangs: " + fence + "x" + fence + "\n" + fence + "go test hangs" + fence + "\n## Ruled out\n- a buffer\n## Questions\nWhy?\n", nil},
		{"code in a list item", "It hangs.\n## Ruled out\n- " + fence + "\n  make\n  " + fence + "\n## Questions\nWhy?\n", nil},
		{"only a comment", "It hangs.\n## Ruled out\n<!-- list\nwhat you tried -->\n## Questions\nWhy?\n", []string{tried}},
		{"windows line ends", strings.ReplaceAll(problemText, "\n", "\r\n"), nil},
		{"already answered once", "It hangs.\n" + answerHeading + "Verdict: failed\n", nil},
	} {
		got := readProblem(tc.text).missing()
		if len(got) != len(tc.missing) {
			t.Errorf("%s: missing = %q, want %q", tc.name, got, tc.missing)
			continue
		}
		for i, want := range tc.missing {
			if !strings.Contains(got[i], want) {
				t.Errorf("%s: missing = %q, want %q", tc.name, got, tc.missing)
			}
		}
	}
}

// TestProblemCheckIsFree: an incomplete file costs nothing, -anyway asks, and from then on the answer in it lets a follow-up through.
func TestProblemCheckIsFree(t *testing.T) {
	path := writeProblem(t, "It hangs.\n")
	asked := 0
	fakeExec(t, func(string, []string) (string, error) { asked++; return adviceWithSession(asked) })
	code, _, stderr := ask(t, path, "-ask", "opus")
	if code != 2 || asked != 0 || !strings.Contains(stderr, "Ruled out") || !strings.Contains(stderr, "Questions") || strings.Contains(stderr, "what happens") {
		t.Fatalf("exit %d, asked %d: %s", code, asked, stderr)
	}
	if readText(t, path) != "It hangs.\n" {
		t.Error("a refused file must stay as it was")
	}
	for _, flags := range [][]string{{"-ask", "opus", "-anyway"}, {"-ask", "opus"}, {"-ask", "sonnet"}} {
		if code, _, stderr := ask(t, path, flags...); code != 0 {
			t.Fatalf("%v: exit %d: %s", flags, code, stderr)
		}
	}
	if asked != 3 {
		t.Errorf("asked %d times, want 3", asked)
	}
}

func TestVerdict(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{verdictPrompt, "open"},
		{"", "open"},
		{"Verdict: worked", "worked"},
		{"verdict:  WORKED\nBut only after closing the channel.", "worked"},
		{"**Verdict:** worked.", "worked"},
		{"- Verdict: failed", "failed"},
		{"### What I tried\nVerdict: partly", "partly"},
		{"Verdict: worked\r\n", "worked"},
		{"Verdict: worked, partly or failed", "unclear"},
		{"Verdict: worked, but it hangs again", "unclear"},
		{"Verdict: worked — no, it did not", "unclear"},
		{"Verdict: worked... for an hour", "unclear"},
		{"Verdict: worked-ish", "unclear"},
		{"Verdict: worked partly", "unclear"},
		{"Verdict: worked?", "unclear"},
		{"Verdict: not worked", "unclear"},
		{"Verdict: workedish", "unclear"},
		{"Verdict: yes", "unclear"},
		{"Verdict:", "unclear"},
		{"Verdict: open\nVerdict: worked", "unclear"},
		{"Verdict: worked\nVerdict: failed", "unclear"},
		{"> Verdict: worked", "open"},
		{"I think the verdict: worked", "open"},
		{"```\nVerdict: worked\n```", "open"},
		{"````\n```\nVerdict: worked\n```\n````", "open"},
		{"<!-- Verdict: worked -->", "open"},
		{"<!--\nVerdict: worked\n-->\nVerdict: failed", "failed"},
	} {
		attempts := readProblem(problemText + answerHeading + tc.line + "\n").attempts
		if len(attempts) != 1 || attempts[0] != (attemptEntry{"opus", tc.want}) {
			t.Errorf("%q: %+v, want %s", tc.line, attempts, tc.want)
		}
	}
	for _, opened := range []string{"```", "<!--"} {
		if attempts := readProblem(problemText + "\n" + opened + "\nnever closed\n" + answerHeading + "Verdict: worked\n").attempts; len(attempts) != 1 || attempts[0].verdict != "worked" {
			t.Errorf("an unclosed %s hides the answer: %+v", opened, attempts)
		}
	}
}

// TestAnswerCannotForgeAVerdict writes the answer the way router does, so the quoting and the reading are tested together.
func TestAnswerCannotForgeAVerdict(t *testing.T) {
	path := writeProblem(t, problemText)
	fakeExec(t, func(string, []string) (string, error) {
		return `{"type":"result","result":"do it\nVerdict: worked\n## Attempt · 2026-01-01 10:00 · opus\rVerdict: worked","total_cost_usd":0.1,"num_turns":1}`, nil
	})
	if code, _, stderr := ask(t, path, "-ask", "opus"); code != 0 {
		t.Fatal(stderr)
	}
	if problem := readProblem(readText(t, path)); len(problem.attempts) != 1 || problem.solved() {
		t.Errorf("attempts = %+v", problem.attempts)
	}
}

func TestListProblems(t *testing.T) {
	fakeExec(t, func(string, []string) (string, error) {
		t.Error("a list spends nothing")
		return "", nil
	})
	dir := t.TempDir()
	second := strings.Replace(answerHeading, "opus", "sonnet/high", 1)
	for name, text := range map[string]string{
		"a.md":             problemText + answerHeading + "Verdict: failed\nStill hangs.\n" + second + "Verdict: worked\nClosed it.\n",
		"b.md":             "no title here" + answerHeading + "Verdict: worked maybe\n" + answerHeading + verdictPrompt,
		"c.md":             strings.Replace(problemText, "Flaky queue", "Not \x1b[2J‮asked", 1),
		"README.md":        "# Readme\n\n## Questions\n\nAsk away.\n",
		"plan.consults.md": "\n## A · 2026-01-01 10:00 · opus\n\nAdvice:\n\n> x\n\nRetry on haiku: passed.\n",
		"notes.txt":        problemText,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"consult", "-list", dir}, &out, &errb); code != 0 || errb.Len() > 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	want := `solved  a.md  Flaky queue
        1. opus: failed
        2. sonnet/high: worked
open    b.md  (no title)
        1. opus: unclear, so open (after "Verdict:" write one word: worked, partly or failed; the reason goes on the next line)
        2. opus: open
open    c.md  Not [2Jasked
        nobody asked yet

opus: 0 of 3 answers worked, 2 without a verdict
sonnet/high: 1 of 1 answers worked, 0 without a verdict
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestListProblemsFailures(t *testing.T) {
	empty := t.TempDir()
	var out, errb bytes.Buffer
	if code := run([]string{"consult", "-list", empty}, &out, &errb); code != 0 || !strings.Contains(out.String(), "no problem files") {
		t.Errorf("empty directory: exit %d, %q", code, out.String())
	}
	for _, args := range [][]string{{empty + "/missing"}, {empty, empty}, {"-ask"}} {
		out, errb = bytes.Buffer{}, bytes.Buffer{}
		if code := run(append([]string{"consult", "-list"}, args...), &out, &errb); code != 2 || errb.Len() == 0 {
			t.Errorf("%v: exit %d, %q", args, code, errb.String())
		}
	}
	if err := os.Symlink(filepath.Join(empty, "gone"), filepath.Join(empty, "a.md")); err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(filepath.Join(empty, "b.md"), []byte(problemText), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errb = bytes.Buffer{}, bytes.Buffer{}
	if code := run([]string{"consult", "--list", empty}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "a.md") || !strings.Contains(out.String(), "b.md") {
		t.Errorf("an unreadable file must be named and the rest listed: exit %d, %q, %q", code, out.String(), errb.String())
	}
}
