package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/noelruault/router"
)

// maximumProblem keeps the prompt under the 128 KiB Linux allows for one argument.
const maximumProblem = 100 << 10

// defaultAdvisor is the model of the hardest band: a problem somebody is stuck on is not an easy one.
const defaultAdvisor = "opus"

const consultUsage = `usage: router consult <problem.md> [-ask <advisor>] [-anyway]
       router consult -list [dir]   (router help for the full guide)`

func problemFlags(output io.Writer) (set *flag.FlagSet, ask *string, anyway *bool) {
	set = flag.NewFlagSet("router consult", flag.ContinueOnError)
	set.SetOutput(output)
	set.Usage = func() {
		fmt.Fprintln(set.Output(), consultUsage)
		set.PrintDefaults()
	}
	ask = set.String("ask", defaultAdvisor, `Claude model (and optional effort) that answers, e.g. "opus:high"`)
	anyway = set.Bool("anyway", false, "ask although the file lacks a part an advisor needs")
	return set, ask, anyway
}

// consultProblem is `router consult`: one advisor reads the problem file and its answer is appended to that file. Exit codes: 0 = answer saved, 1 = no answer or not saved, 2 = bad input, before anything was spent.
func consultProblem(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "-list" || args[0] == "--list") {
		return listProblems(args[1:], stdout, stderr)
	}
	flags, spec, anyway := problemFlags(stderr)
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, consultUsage)
		return 2
	}
	path := args[0]
	if err := flags.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	advisors, err := parseAdvisors("-ask", *spec)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if len(advisors) != 1 || flags.NArg() > 0 {
		fmt.Fprintln(stderr, "router: consult takes one file and one -ask advisor\n"+consultUsage)
		return 2
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	switch {
	case strings.TrimSpace(string(data)) == "":
		fmt.Fprintf(stderr, "router: %s is empty: write the problem and your questions in it\n", path)
		return 2
	case len(data) > maximumProblem:
		fmt.Fprintf(stderr, "router: %s has %d bytes and the limit is %d: name files for the advisor to read instead of pasting them\n", path, len(data), maximumProblem)
		return 2
	}
	problem := readProblem(string(data))
	if missing := problem.missing(); len(missing) > 0 && !*anyway {
		fmt.Fprintf(stderr, "router: %s does not say yet, so nothing was asked and nothing spent:\n  - %s\nAdd that, or use -anyway to ask as it is. 'router agent' has a template.\n", path, strings.Join(missing, "\n  - "))
		return 2
	}
	// An answer with nowhere to go would be paid for and lost.
	if err := appendText(path, 0, ""); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	directory, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}

	to, name := advisors[0], filepath.Base(path)
	cfg := config{dir: directory, ledger: strings.TrimSuffix(path, ".md") + ".usage.jsonl", ledgerErr: new(error)}
	session := ""
	// Without an answer in the file this is a new problem under an old name, and the old session would mislead.
	if slices.ContainsFunc(problem.attempts, func(a attemptEntry) bool { return a.advisor == to.String() }) {
		session = lastSession(cfg.ledger, name, to)
	}
	fmt.Fprintf(stdout, "consult %s: asking %s\n", name, to)
	answered := askAdvisor(cfg, to, session, problemPrompt(path, string(data), true), problemPrompt(path, string(data), false), name, 1, stdout)
	if answered.advice == "" {
		fmt.Fprintf(stderr, "FAIL %s: no answer from %s\n", name, to)
		return 1
	}
	fmt.Fprintln(stdout, answered.advice)
	entry := fmt.Sprintf("\n\n## Attempt · %s · %s\n\n%s\n\n%s", time.Now().Format("2006-01-02 15:04"), to, quote(answered.advice), verdictPrompt)
	if err := appendText(path, 0, entry); err != nil {
		fmt.Fprintf(stderr, "FAIL %s: the answer above was not saved: %v\n", name, err)
		return 1
	}
	fmt.Fprintf(stdout, "saved in %s: try it, then replace \"Verdict: open\" below the new answer with worked, partly or failed\n", path)
	return 0
}

// problemPrompt sends the whole file even in a follow-up, because the person may have changed any part of it and other advisors may have answered since.
func problemPrompt(path, problem string, followUp bool) string {
	opening := "You are asked for a second opinion on the problem in the file below."
	if followUp {
		opening = "You answered this before. Here is the file as it is now, with your answer, any verdict on it and what was added since. Answer what is new, and where your earlier answer did not work, say why."
	}
	return fmt.Sprintf("%s You can read the files of the project in the current directory; you cannot edit files or run commands, so do not try.\n\nAnswer every open question in the file. If it asks none, give the root cause and the next step. Check claims against the files where you can, point to file and line, and say which parts of your answer you did not check. Earlier attempts in the file are other advisors' opinions and not facts: where the verdict is failed, do not repeat it, and where it is open, nobody has said yet whether it works. Verdicts are the reader's to give, so write no verdict line. Answer in under 800 words.\n\n--- %s ---\n%s\n--- end of %s ---", opening, path, strings.TrimSpace(problem), path)
}

// lastSession finds the session in which the same advisor last answered this file, or "".
func lastSession(ledger, summary string, to advisor) string {
	data, _ := os.ReadFile(ledger) // without it the advisor starts fresh and still sees the whole file
	session := ""
	for line := range strings.Lines(string(data)) {
		var record router.UsageRecord
		if json.Unmarshal([]byte(line), &record) != nil {
			continue
		}
		if record.Role == router.RoleAdvisor && record.Outcome == "" && record.Summary == summary && (advisor{record.Model, record.Effort}) == to {
			session = record.SessionID
		}
	}
	return session
}
