// Command router is a foreground checklist executor: walk a finite markdown plan item-by-item, each unchecked "- [ ]" line one `claude -p` cycle on the model the item's [dN] difficulty marker routes to. It is the foreground sibling of loopctl's unattended runner, for the "run this plan to done while I watch" case.
//
//	router run <checklist.md> [flags]
//	router consult <problem.md> [-ask <advisor>]   (a second opinion, no checklist)
//
// Plain checklists work too: when open items lack [dN] markers, a triage pre-pass (one cheap cycle, default haiku, -no-triage to skip) annotates the file in place so the walk routes on the markers it wrote.
//
// Per item: pick the first unchecked line, route its model and effort ([dN] through -routes or the built-in table, else -model/-effort, else the CLI's own default), run one claude cycle in the checklist's directory, then the -gate command.
// Only when BOTH agree (envelope not is_error AND gate exit 0) is the checkbox flipped to "- [x]", so a crash mid-item re-runs that item rather than silently skipping it.
// Every cycle is ledgered, failures included: they bill too, so a budget that ignored them would not be a budget.
// Any failure stops the walk (exit 1): a finite plan has ordering, and steamrolling past a broken step compounds the damage. -escalate buys the failed item one retry at the next band up first, and each -consult advisor one retry with its advice.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/noelruault/router"
)

// execClaude runs one claude -p cycle in dir and returns its combined output.
// A package variable, not a direct call: it is the single seam between this binary and the real CLI, so tests substitute a fake and can never invoke claude (or the network) by accident. Combined output because the envelope parser already tolerates stderr noise around the JSON object.
var execClaude = func(dir string, args []string) (string, error) {
	cmd := exec.Command("claude", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

var execClaudeWithOAuth = func(dir string, args []string, token []byte) (string, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", err
	}
	if written, err := writer.Write(token); err != nil || written != len(token) {
		reader.Close()
		writer.Close()
		if err == nil {
			err = io.ErrShortWrite
		}
		return "", err
	}
	if err := writer.Close(); err != nil {
		reader.Close()
		return "", err
	}
	defer reader.Close()
	cmd := exec.Command("claude", args...)
	cmd.Dir = dir
	cmd.ExtraFiles = []*os.File{reader}
	cmd.Env = claudeOAuthEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// config is everything `router run` needs, resolved from flags once so the walk loop below stays free of flag plumbing.
type config struct {
	file           string // checklist path as given on the command line
	abs, dir, base string // that path resolved once: absolute, its directory (every cycle's cwd), its base name (what prompts call it)
	routes         router.RouteTable
	model          string // fallback when no [dN] marker or no band matches
	effort         string // fallback when the routed band names no effort of its own
	gate           string // shell command run in the checklist's directory after each cycle
	max            int    // 0 = all items
	budget         float64
	ledger         string
	ledgerFile     *os.File
	ledgerSpent    *float64
	ledgerErr      *error
	dry            bool
	triageModel    string    // model for the annotate-the-plan pre-pass
	noTriage       bool      // unannotated items just ride the -model fallback
	escalate       bool      // retry a failed item once, one band heavier
	advisors       []advisor // asked in order why an item failed, with one retry after each answer
	isolatedWorker bool
	oauthToken     []byte
}

// defaultRoutes stays out of router.ParseRoutes, where loopctl relies on an empty spec meaning that routing is off.
const defaultRoutes = "1-2:haiku,3-4:sonnet,5:opus"

// helpText is the guide printed by `router help` (and -h/--help anywhere):
// enough that a human — or an agent driving this binary — can use it without reading the source. Flag defaults are appended by the flag set.
const helpText = `usage: router run <checklist.md> [flags]
       router consult <problem.md> [-ask <advisor>] [-anyway]
       router consult -list [dir]

Walk a markdown checklist to done, one claude -p cycle per unchecked item,
picking each item's model from its difficulty. Foreground and finite: any
failing item stops the walk (the plan has ordering; steamrolling past a
broken step compounds the damage).

Checklist format (one open item per line):
    - [ ] ` + "`ticket-id`" + ` [d3] description of the work
  "- [ ]" or "* [ ]" opens an item; "- [x]" is done and skipped; other lines
  are ignored. The backticked id (optional) names the item in output and the
  ledger. [dN] (optional) is difficulty 1 trivial .. 5 hard and picks the
  model through -routes ('router agent' prints the band rubric).

Routing spec: -routes "<band>:<model>[:<effort>],..."; a band is "3" or
"1-2", <model> goes verbatim to claude --model, and the optional <effort>
goes verbatim to --effort (low/medium/high/xhigh/max), overriding -effort for
that band. Cheap models keep their price edge at low effort, so the band that
picks the model can pick the effort with it.

Which model runs an item:
  neither -routes nor -model   the built-in table ` + defaultRoutes + `
  -model only                  that model for every item; no triage cycle
  -routes only                 your table; an item outside it uses claude's default
  both                         your table, and -model for an item outside it
  -routes ""                   no table: -model or claude's default for every item
The names are aliases that claude resolves to the latest model of each family. A
run on the built-in table says so in its first line, and -dry shows it. An item
without a marker has no band, so it does not use the table.
Up to 0.6.0 a run with neither flag used claude's default model for every item, so
its cost and its results can change. In our tests the table was not the cheapest
choice for easy work: on five easy Go items it cost $1.39, Haiku alone $0.35,
Sonnet alone $1.48 and Opus alone $1.93, and all of them passed (E004 in
eval/EXPERIMENTS.md). If your plan is all easy, use -model haiku.

What one run does:
  1. Triage: when open items lack [dN] markers, one cheap cycle
     (-triage-model) annotates the file in place first, using a fixed d1..d5
     rubric so the markers mean the same thing every run. -no-triage skips
     it, and so does a run without a table, where a marker decides nothing. A
     failed triage never aborts — unannotated items just use -model.
  2. Walk: the FIRST unchecked item runs as one claude -p cycle in the
     checklist's directory, on the model its [dN] resolves to via the table,
     else -model, else the claude CLI's default.
  3. Done = the cycle reported no error AND the -gate command exited 0. Only
     then the checkbox flips to "- [x]" in place. Then the next item.
  4. With -escalate, a failed item is retried ONCE at the next band up (and
     one -effort level up), told what the first attempt failed on. No third
     try: a genuinely broken item still stops the walk.
  5. With -consult <model[:effort]>, that model first reads the failed work, the
     gate's output and what the attempt reported, and says what went wrong. It
     gets Read, Grep and Glob in this directory and no tool that writes. The item
     is then retried ONCE with the advice, on the model that failed; with
     -escalate as well, on the next band up. Still one retry in total. No usable
     advice: the walk stops, or with -escalate retries without it.
  6. -consult also takes a list, asked in order: -consult opus,opus,sonnet. Each
     entry buys one advisor cycle and one retry, and the first retry that passes
     ends it. The same entry twice in a row is a follow-up: that advisor's
     session continues with the new failure. Another entry starts fresh and is
     told the earlier advice and how its retry went. An advisor that fails costs
     its turn and the next one is asked. -escalate moves the item up once, on the
     first retry, and later retries stay there. -max still counts items, and
     -budget-usd is checked before every advisor and every retry.

Consult record: the failure, the advice and the result of each retry are added to
<file minus .md>.consults.md. An advisor that starts fresh gets the entries about
its own item, those of earlier runs included. An item is recognised by the
backticked id it starts with, which has to be unique, or else by its text. If the
file cannot be written the run says so and goes on.

Second opinion: router consult <problem.md> has nothing to do with a checklist. It
asks opus, or the model named with -ask <model[:effort]>. Write the problem and your questions in the file and run it from the
project's directory. The advisor reads the file and the project, cannot change
either, and its answer is added to the file under "## Attempt". The same advisor
again continues its session with the file as it is now; another one starts fresh
and sees the whole file. The cost goes to <problem minus .md>.usage.jsonl, where
the session is found again. There is no budget flag: it is one cycle. Exit 0:
answer saved. 1: no answer, or not saved. 2: bad input, nothing spent.
  Check: a first question is only sent when the file says what happens, what was
  tried (a heading with "ruled out" or "tried") and what you ask (a heading with
  "question"). Otherwise router names what is missing and exits 2. -anyway asks
  as it is. 'router agent' has a template.
  Verdict: each answer ends with the line "Verdict: open". Replace open with
  one word: worked, partly or failed. Write why on the line below it. Anything
  else on that line, or two verdict lines under one answer, counts as open.
  List: router consult -list [dir] reads the problem files in dir (default: this
  one, not its subdirectories) and spends nothing. It shows each file's title,
  "solved" when an answer is marked worked and else "open", who was asked and the
  verdicts, then how many of each advisor's answers worked.

Ledger: one JSON line per cycle at <file minus .md>.usage.jsonl (override
with -ledger), failed cycles included and tagged "outcome":"fail" (or
"escalated" when -escalate had a retry due, which the budget may have stopped):
they bill, so they count. A -consult cycle has "role":"advisor", and the retry
after it has "advisor":"<model>": without an "outcome", the item was finished
with that advice. -max counts items, so extra cycles do not use it up. -budget-usd
checks the ledger's lifetime total before every cycle, so a restarted run
keeps enforcing the same budget. With a budget set, spending that cannot be
counted stops the run with exit 1: a ledger that cannot be read or written, or
a cycle that printed no result envelope.

Exit codes:
  0  plan done, or a configured stop (-max, -budget-usd, -dry)
  1  an item failed (claude error, gate non-zero) or, with -budget-usd,
     spending could not be counted; the item stays unchecked — fix
     and re-run to resume from it
  2  bad usage, bad -routes or -consult spec, or unreadable checklist

Isolated worker: -isolated-worker is NOT a sandbox. It is for a caller that
already provides one.
  What it does: runs claude with flags that turn off your customizations and
  saved sessions, and with --permission-mode acceptEdits instead of
  --dangerously-skip-permissions; reads the login from the descriptor named in
  ROUTER_CLAUDE_OAUTH_TOKEN_FILE_DESCRIPTOR and hands it to claude on another
  descriptor; removes the known Claude login variables from the environment of
  claude and the gate.
  What it does not do: every other environment variable still reaches claude
  and the gate, and claude, the gate and router all run as the same user, so
  code the model writes could still read another process's data.
  You must supply the real boundary: a container or a separate user, with a
  minimal environment and a short-lived token.

Examples:
  router run plan.md -dry                          # print routing, run nothing
  router run plan.md -gate "go test ./..."         # built-in table
  router run plan.md -routes "1-2:haiku:low,3-4:sonnet,5:opus:high" -escalate
  router run plan.md -model sonnet -max 1          # one model, no triage
  router run plan.md -budget-usd 5
  router run plan.md -gate "go test ./..." -consult opus,opus,sonnet
  router consult problem.md -ask opus:high
  router consult -list notes

Agents: 'router agent' prints a markdown guide (plan-authoring contract,
ledger schema, exit codes) meant to be loaded into an LLM agent's context.

Flags:
`

// agentDoc is what `router agent` prints: the same tool, documented for an
// LLM agent that will drive the binary or author checklists for it. Markdown on purpose — it is meant to be piped into an agent's context verbatim. The contract facts here (prompt shape, ledger keys, exit codes) must match the code; TestAgentDoc pins the load-bearing ones.
const agentDoc = `# router — agent usage guide

You are working with ` + "`router`" + `, a foreground checklist executor: it walks a
markdown plan item-by-item, running one ` + "`claude -p`" + ` cycle per unchecked item
on a model chosen by the item's difficulty.

## Invocation

    router run <checklist.md> [flags]    # file FIRST, flags after it
    router run <checklist.md> -dry       # validate routing first: zero tokens

## Authoring a checklist router can run

One open item per line:

    - [ ] ` + "`ticket-id`" + ` [d2] imperative, self-contained task description

- ` + "`- [ ]`" + ` or ` + "`* [ ]`" + ` marks an open item; ` + "`- [x]`" + ` is done and skipped.
  Every other line (headings, prose) is ignored.
- The item text after the checkbox becomes the PROMPT of an isolated claude
  cycle, verbatim, inside: "Complete this checklist item from <file>, then
  stop: <item text>. Work in the current directory." Cycles share no memory,
  so write each item self-contained — name files and commands explicitly.
- Items run strictly top-to-bottom. Order the plan so dependencies come
  first; ` + "`(needs: ...)`" + ` annotations are NOT enforced by this executor.
- ` + "`[dN]`" + ` right after the id is difficulty: 1 trivial .. 5 hard. It selects
  the model via -routes or the built-in table. Items without a
  marker are annotated by an automatic triage pre-pass (one cheap cycle,
  -triage-model, default haiku); -no-triage skips it and they use -model.
  Mark them yourself when you can; you have the context triage has to infer.
- Cycles run in the checklist's directory and may edit the checklist itself
  (the file is re-read before every item), so items may append notes or new
  items for later ones. router ticks the boxes: a box a cycle ticks for an
  item that did not pass is opened again.

## Difficulty bands

Triage assigns markers by this rubric; author yours by the same one, or the
plan and the executor disagree about what the work costs:

` + router.DifficultyBands + `

## Routing spec

    -routes "<band>:<model>[:<effort>],..."      # band is "3" or "1-2"

` + "`<model>`" + ` is passed verbatim to ` + "`claude --model`" + `, the optional ` + "`<effort>`" + ` verbatim
to ` + "`--effort`" + ` (low/medium/high/xhigh/max), overriding the global -effort for
that band. Lower bands run cheaper models at lower effort, which is where the
cheap models keep their price edge.

Without ` + "`-routes`" + ` and ` + "`-model`" + ` the table is ` + "`" + defaultRoutes + "`" + `. These are
aliases for the latest model of each family. The run's first line says it, and
` + "`-dry`" + ` shows the model of every item. ` + "`-model`" + ` alone runs every item on that model
and skips triage, because without a table a marker decides nothing (` + "`-escalate`" + `
then only raises ` + "`-effort`" + `, and without that flag it repeats the item as it was).
` + "`-routes \"\"`" + ` turns the table off. An item without a
marker uses ` + "`-model`" + `, else claude's default.

The table is a starting point and not the cheapest choice for every plan. On five
easy items it cost $1.39, Haiku alone $0.35, Sonnet alone $1.48 and Opus alone
$1.93, all with every item accepted (E004, two runs each; the ranges of the table
and of Sonnet overlap). For a plan of easy items pass ` + "`-model haiku`" + `.

With ` + "`-escalate`" + `, a failed item is retried ONCE at the next band up and one
effort level up, and the retry prompt states what the first attempt failed on.
There is no third try: a genuinely broken item stops the walk.

With ` + "`-consult <model[:effort]>`" + `, that model is asked why the item failed before
the retry. It gets the item, the gate command and its output, and the failed
attempt's own report, and can only read files (Read, Grep, Glob). The retry then
has the advice in its prompt and runs on the model that failed, or one band up
when ` + "`-escalate`" + ` is set too: the two flags share the one retry. An advisor that
errors or says nothing leaves ` + "`-escalate`" + ` as it was, and without it stops the
walk. The advice is printed, and with a budget the advisor and the retry are each
checked against it before they start.

` + "`-consult opus,opus,sonnet`" + ` is a list, asked in order until a retry passes. Each
entry buys one advisor cycle and one retry. The same entry twice in a row
continues that advisor's session with the new failure; another entry starts
fresh and is told what was advised before and that it did not work. ` + "`-escalate`" + `
still moves the item up only once, on the first retry. With ` + "`-isolated-worker`" + `
no session is saved, so a follow-up is a fresh cycle that carries the earlier
exchange. If a follow-up ends without a result, usually because its session is
gone, the same advisor is asked again from the start, which is one more cycle.
With a budget the run stops instead, because the lost cycle has no cost to count.

Failure, advice and the result of each retry are added to
` + "`<file minus .md>.consults.md`" + `. Read it before you work on a failed item by hand.
A later run gives an advisor the entries about its item, found by the backticked
id the item starts with (so keep ids unique) or else by its text. Only router should write
it, and nothing depends on it: when it cannot be written the run says so and goes
on.

## Second opinion when you are stuck

    router consult <problem.md> [-ask <advisor>]   # e.g. sonnet:high; default opus
    router consult -list [dir]                     # free: what was asked, what worked

Use it when you have tried the same problem about three times without progress, or
when the person asks for another model's view. Not for what you can check yourself
by running something. It costs one cycle, so tell the person you are doing it.

1. Run ` + "`-list`" + ` on the directory with the problem files. If one is about the same
   thing, read it before you ask. One problem is one file.
2. Write the file. The answer is only as good as this:

       # <the problem in one line>

       ## What happens
       <the exact error or behaviour, and the command that shows it>

       ## Established
       - <fact, with the command or file:line that shows it>

       ## Ruled out
       - <what was tried>: <what happened>

       ## Questions
       1. <one that can be answered by reading the named files>

   Name files, do not paste them: the advisor can read the project and cannot run
   anything. Leave out secrets. Keep it short: over 100 KB is refused.
   Before the first question router checks that what happens, what was ruled out
   and a question are filled in, and exits 2 naming what is not. Write it; use
   ` + "`-anyway`" + ` only when there is nothing to write.
3. Run the command from the project's directory. The answer is added to the file as
   ` + "`## Attempt · <date> · <advisor>`" + `.
4. The answer is an opinion. Check it against the code and try it.
5. Write the verdict: replace open in the answer's ` + "`Verdict: open`" + ` line with
   one word, worked, partly or failed, and write why on the line below it. Leave
   any copy of that line inside the quoted answer alone. Mark worked only after you
   saw it work. More words on the line count as open. The next advisor reads it,
   and so does the next agent with the same problem.
6. Still stuck: add what you learned and run it again. The same advisor continues
   its session. A different one starts fresh and sees the whole file.

Exit 0: the answer is in the file. 1: no answer, or it was printed and could not
be saved. 2: bad input, nothing spent. The cost goes to
` + "`<problem minus .md>.usage.jsonl`" + `.

## Completion and failure

An item is done only when the claude cycle reports no error AND the -gate
shell command (run in the checklist's directory) exits 0. Then its checkbox
is flipped to ` + "`- [x]`" + ` in place. Every cycle is ledgered either way.

Exit codes:

| code | meaning |
|------|---------|
| 0 | plan done, or a configured stop (-max, -budget-usd, -dry) |
| 1 | an item failed; it stays unchecked — fix and re-run to resume from it |
| 2 | bad usage, bad -routes or -consult spec, or unreadable checklist |

On exit 1 the failing cycle's work is still on disk (only the checkbox flip
is withheld) — inspect before re-running.

## Isolated worker

` + "`-isolated-worker`" + ` is NOT a sandbox. It turns off the user's Claude customizations,
passes the login through a descriptor, and removes the known Claude login
variables from the environment of claude and the gate. Every other variable still
reaches both, and claude, the gate and router run as the same user, so code the
model writes could still read another process's data. The caller must supply the
real boundary: a container or a separate user, with a minimal environment and a
short-lived token.

## Ledger (machine-readable spend audit)

One JSON object per line at ` + "`<file minus .md>.usage.jsonl`" + ` (-ledger overrides).
Keys: ts, cycle (0 = triage), model, effort, session_id, cost_usd, in_tok, out_tok,
cache_read_tok, cache_creation_tok, model_usage (resolved model names and tokens), turns, model_turns, steps, secs, summary (the item's backticked id), outcome
(absent when the cycle finished the item, "fail" when it did not,
"escalated" when -escalate had a heavier retry due, which the budget may have
stopped), role ("advisor" on a -consult cycle, which does no work itself),
advisor (on a retry: the model whose advice it had; with no outcome, the item was
finished with it, though -escalate also made that retry heavier).

    jq -s 'map(.cost_usd) | add' plan.usage.jsonl        # total spend
    jq -s 'group_by(.model)' plan.usage.jsonl            # model mix
    jq -s 'map(select(.outcome and (.role | not))) | length' plan.usage.jsonl   # tries that failed
    jq -r 'select(.advisor) | [.summary, .advisor, .model, .outcome // "rescued"] | @tsv' plan.usage.jsonl   # which advisor rescued what

The advisor's session is resumable (` + "`claude --resume <session_id>`" + `, not with
-isolated-worker) when you want to ask it more. Resumed by hand it is not
read-only: that comes from the flags router passes.

-budget-usd is checked against this file's lifetime total before every
cycle, so a restarted run keeps enforcing the same budget. With a budget set, a
ledger that cannot be read or written, or a cycle that printed no result
envelope, stops the run with exit 1.

## Recommended agent workflow

1. Write the plan (rules above), difficulty-annotate it yourself if you can.
2. ` + "`router run plan.md -dry`" + ` — check every item routes to the model you expect.
3. ` + "`router run plan.md -gate \"<test command>\"`" + ` — the gate is
   your independent definition of done; always set one when tests exist.
4. Exit 1 → read stderr (FAIL <id> and why), fix, re-run: it resumes at the
   first unchecked item. Exit 0 → verify the ledger if spend matters.

## Refreshing the route table

The ` + "`-routes`" + ` table decides which Claude model each ` + "`[dN]`" + ` band runs on.
Re-deciding those model choices ("refresh the routes") is a capability-per-
dollar call that goes stale as new Claude models ship — consult REFERENCES.md
in the repo for the current coding-agent leaderboards (SWE-bench and others),
filter each to the Claude models, and weigh score against price per band. These
inform which model sits in a band, not the band boundaries.
`

// run is main minus os.Exit and os.Std*, so the end-to-end tests drive the real argument parsing, walk loop and exit codes through fake seams.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("router run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	routesSpec := fs.String("routes", "", `per-item model (and optional effort) by [dN] marker, e.g. "1-2:haiku:low,3-4:sonnet,5:opus:high" (without it and without -model: "`+defaultRoutes+`"; "" = no table)`)
	model := fs.String("model", "", "model for every item, or with -routes the fallback for unrouted/unannotated items (empty = CLI default)")
	effort := fs.String("effort", "", "passed to claude as --effort; fallback for bands that name no effort")
	gate := fs.String("gate", "", "shell command run after each item from the checklist's directory; non-zero exit = item failed")
	max := fs.Int("max", 0, "stop after N items (0 = all)")
	budget := fs.Float64("budget-usd", 0, "stop before an item when the ledger total has reached this (0 = off)")
	ledger := fs.String("ledger", "", `usage ledger path (default "<file minus .md>.usage.jsonl", mirroring UsagePath's log->usage convention)`)
	ledgerFD := fs.Int("ledger-fd", -1, "fresh anonymous usage-ledger descriptor required by isolated workers")
	dry := fs.Bool("dry", false, "print the per-item routing plan, run nothing")
	triageModel := fs.String("triage-model", "haiku", "model for the triage pre-pass that annotates unmarked items with [dN]")
	noTriage := fs.Bool("no-triage", false, "skip the triage pre-pass; unannotated items use the -model fallback")
	escalate := fs.Bool("escalate", false, "retry a failed item ONCE at the next [dN] band up (and one -effort level up) before stopping the walk; with a -consult list the item moves up on the first retry and stays there")
	consultSpec := fs.String("consult", "", `model (and optional effort) asked why a failed item failed, e.g. "opus:high"; it can only read files, and the item is retried ONCE with its advice before the walk stops. A list such as "opus,opus,sonnet" is asked in order, with one retry each, until one passes`)
	isolatedWorker := fs.Bool("isolated-worker", false, "NOT a sandbox: run claude without your customizations or saved sessions, take its login from a descriptor and hide that login from the gate; the caller must supply the real boundary (see 'Isolated worker' in router help)")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), helpText)
		fs.PrintDefaults()
		fmt.Fprintln(fs.Output(), "\nFlags of router consult:")
		consultFlags, _, _ := problemFlags(fs.Output())
		consultFlags.PrintDefaults()
	}

	// Help is reachable from anywhere an agent might guess: `router help`,
	// `router -h`, `router run -h` (and --help/-help forms). Full guide, exit 0.
	if (len(args) > 0 && isHelp(args[0])) || (len(args) > 1 && (args[0] == "run" || args[0] == "consult") && isHelp(args[1])) {
		fs.SetOutput(stdout)
		fs.Usage()
		return 0
	}
	// `router agent` (or -agent/--agent): the markdown agent guide, flags appended from the live flag set so the doc can never drift from them.
	if len(args) > 0 && (args[0] == "agent" || args[0] == "-agent" || args[0] == "--agent") {
		fmt.Fprint(stdout, agentDoc+"\n## Flags\n\n```\n")
		fs.SetOutput(stdout)
		fs.PrintDefaults()
		fmt.Fprint(stdout, "```\n\nFor `router consult`:\n\n```\n")
		consultFlags, _, _ := problemFlags(stdout)
		consultFlags.PrintDefaults()
		fmt.Fprint(stdout, "```\n")
		return 0
	}
	if len(args) > 0 && args[0] == "consult" {
		return consultProblem(args[1:], stdout, stderr)
	}
	if len(args) < 2 || args[0] != "run" || strings.HasPrefix(args[1], "-") {
		fmt.Fprintln(stderr, "usage: router run <checklist.md> [flags]   (router help for the full guide)")
		return 2
	}
	if err := fs.Parse(args[2:]); err != nil {
		if err == flag.ErrHelp { // -h among the flags: usage already printed
			return 0
		}
		return 2
	}
	advisors, err := parseAdvisors("-consult", *consultSpec)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	oauthToken, err := isolatedWorkerOAuthToken(*isolatedWorker)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	defer clear(oauthToken)
	ledgerFile, ledgerSpent, err := isolatedWorkerLedger(*isolatedWorker, *ledgerFD, *ledger)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if ledgerFile != nil {
		defer ledgerFile.Close()
	}
	// A script that passes either flag empty has asked for "no table" or "claude's default", so only missing flags get the built-in table.
	builtIn := true
	fs.Visit(func(f *flag.Flag) { builtIn = builtIn && f.Name != "routes" && f.Name != "model" })
	if builtIn {
		*routesSpec = defaultRoutes
	}
	rt, err := router.ParseRoutes(*routesSpec)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	// The checklist path is resolved once here, not per cycle: every claude cycle and the gate run in its directory, and the prompt names it by base name.
	abs, err := filepath.Abs(args[1])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	cfg := config{
		file: args[1], abs: abs, dir: filepath.Dir(abs), base: filepath.Base(abs),
		routes: rt, model: *model, effort: *effort, gate: *gate,
		max: *max, budget: *budget, ledger: *ledger, ledgerFile: ledgerFile, ledgerSpent: ledgerSpent, dry: *dry,
		// Only the table reads a marker, -escalate's next band included, so without one a triage cycle would be paid for nothing.
		triageModel: *triageModel, noTriage: *noTriage || len(rt) == 0, escalate: *escalate, advisors: advisors, isolatedWorker: *isolatedWorker, oauthToken: oauthToken,
	}
	if ledgerFile != nil || cfg.budget > 0 {
		cfg.ledgerErr = new(error)
	}
	if cfg.ledger == "" && cfg.ledgerFile == nil {
		// "plan.md" -> "plan.usage.jsonl": the same name shape UsagePath gives a loopctl loop logging to plan.log, so ledgers from both executors sit side by side and the same jq recipes read either. (The alternative,
		// "<file>.usage.jsonl", would double the extension: plan.md.usage.jsonl.)
		cfg.ledger = strings.TrimSuffix(cfg.file, ".md") + ".usage.jsonl"
	}
	if builtIn {
		fmt.Fprintf(stdout, "routes: %s (built in; -routes or -model replaces it)\n", defaultRoutes)
	}
	return walk(cfg, stdout, stderr)
}

// isHelp reports whether an argument is any spelling of "show me the help".
func isHelp(s string) bool {
	switch s {
	case "help", "-h", "-help", "--help":
		return true
	}
	return false
}

// item is one unchecked checklist line: the trimmed full line (what we match to flip the checkbox later) and the text after the checkbox (what claude is asked to do — keeping the `id` and [dN] marker, which are useful context).
type item struct {
	line string // trimmed, starts "- [ ]" or "* [ ]"
	text string // line minus the checkbox prefix
}

// id names the item in metric lines and the ledger summary: the `backticked` ticket id when the line has one, else the item text capped at 120 runes
// (the ledger's summary budget).
func (it item) id() string {
	if id := router.TicketID(it.line); id != "" {
		return id
	}
	return router.CapRunes(it.text, 120)
}

// uncheckedItems returns every open item in file order. The walk loop only ever acts on the first (the file is re-read each cycle because the claude run may edit it), but -dry wants the whole plan.
func uncheckedItems(data string) []item {
	var items []item
	for line := range strings.SplitSeq(data, "\n") {
		t := strings.TrimSpace(line)
		if router.Unchecked(t) {
			// "- [ ]" and "* [ ]" are both 5 bytes, so one slice strips either.
			items = append(items, item{line: t, text: strings.TrimSpace(t[len("- [ ]"):])})
		}
	}
	return items
}

// routeFor resolves how a cycle at difficulty d runs: the routed band's model and effort, each falling back to the -model/-effort flags when the band (or the [dN] marker) is absent. An empty model means "let the claude CLI choose".
// marked is separate from d because an unmarked item must not accidentally match a band: only a real marker consults the table.
func routeFor(cfg config, d int, marked bool) (model, effort string) {
	model, effort = cfg.model, cfg.effort
	if !marked {
		return model, effort
	}
	if r, ok := cfg.routes.Lookup(d); ok {
		if r.Model != "" {
			model = r.Model
		}
		if r.Effort != "" {
			effort = r.Effort
		}
	}
	return model, effort
}

// escalateFor returns the model and effort for the one retry of a failed item: the next difficulty band up, and the next level up the effort ladder.
// An unmarked item has no band to climb and a d+1 that lands in the same band has no heavier model, so in both cases the effort bump alone carries the escalation. Only a band that really exists can change the model: falling through to the -model fallback could hand a failed d5 item to a LIGHTER model than the one that just failed.
func escalateFor(cfg config, d int, marked bool, model, effort string) (string, string) {
	up, upEffort := model, nextEffort(effort)
	if marked {
		if r, ok := cfg.routes.Lookup(d + 1); ok && r.Model != "" && r.Model != model {
			up = r.Model
			if r.Effort != "" {
				upEffort = r.Effort // the heavier band names its own effort: honour the table over the ladder
			}
		}
	}
	return up, upEffort
}

// nextEffort returns the next reasoning level up the `claude --effort` ladder. An unrecognised level is returned unchanged: effort is passed verbatim so a newly shipped level keeps working, and silently rewriting one router does not know would be worse than not bumping it.
func nextEffort(e string) string {
	switch e {
	case "low":
		return "medium"
	case "medium":
		return "high"
	case "high":
		return "xhigh"
	case "xhigh":
		return "max"
	}
	return e
}

// describe renders a cycle's routing for a log line: "haiku", "haiku/low", or "(cli default)".
func describe(model, effort string) string {
	if model == "" {
		model = "(cli default)"
	}
	if effort == "" {
		return model
	}
	return model + "/" + effort
}

// walk runs the plan to done. Exit codes: 0 = all items done (or -max/-budget stop — configured stops, not failures), 1 = an item failed, 2 = bad input.
func walk(cfg config, stdout, stderr io.Writer) int {
	if cfg.dry {
		return dryRun(cfg, stdout, stderr)
	}

	// Triage first: a plain checklist nobody hand-annotated still gets routed — one cheap cycle writes the [dN] markers the walk below routes on. It is a claude cycle, so it respects the budget like any other.
	if !cfg.noTriage {
		if budgetReached(cfg, stdout) {
			return budgetStop(cfg, stderr)
		}
		triage(cfg, stdout, stderr)
		if err := ledgerFailure(cfg); err != nil {
			fmt.Fprintf(stderr, "FAIL triage (usage ledger): %v\n", err)
			return 1
		}
	}

	for n := 1; cfg.max == 0 || n <= cfg.max; n++ {
		if budgetReached(cfg, stdout) {
			return budgetStop(cfg, stderr)
		}
		data, err := os.ReadFile(cfg.abs)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		items := uncheckedItems(string(data))
		if len(items) == 0 {
			fmt.Fprintln(stdout, "all items done")
			return 0
		}
		it := items[0]
		d, marked := router.DifficultyMarker(it.line)
		model, effort := routeFor(cfg, d, marked)
		// Every try settles against the same data: a failed one may already have reworded the line a retry finishes.
		try := func(model, effort string, prior retryContext) (attemptResult, error) {
			result := attempt(cfg, it, n, model, effort, prior, stdout)
			return result, settle(cfg.abs, string(data), result.failure == "")
		}
		result, planErr := try(model, effort, retryContext{})
		if result.failure != "" && planErr == nil {
			result, planErr = rescue(cfg, it, n, result, try, stdout)
		}
		if result.failure != "" {
			fmt.Fprintf(stderr, "FAIL %s %s\n", it.id(), result.failure)
			return 1
		}
		if planErr != nil {
			fmt.Fprintf(stderr, "FAIL %s (checklist): %v\n", it.id(), planErr)
			return 1
		}
	}
	fmt.Fprintf(stdout, "max %d item(s) done: stopping\n", cfg.max)
	return 0
}

// canSpend reports whether another claude cycle may start: the ledger can still account for it and the budget has room.
func canSpend(cfg config, stdout io.Writer) bool {
	return ledgerFailure(cfg) == nil && !budgetReached(cfg, stdout)
}

// attemptResult is what a failed try at an item left behind. The zero value means the item is done.
type attemptResult struct {
	failure    string // "" when the cycle AND the gate agreed the item is done, else the reason already qualified for the caller's FAIL line: "(claude cycle): ..." or "(gate): ..."
	report     string // claude's own closing message
	gateOutput string // what the gate printed, uncapped: the advisor needs more of it than a FAIL line has room for
}

// retryContext is what a retry is told about the attempt before it. The zero value means there was none.
type retryContext struct {
	failure string
	advice  string // the advisor's diagnosis, "" when none was asked for or none came back
	advisor advisor
}

// attempt runs one claude cycle for it on the given model/effort, then the gate, and ledgers the cycle win or lose: a failed cycle bills like any other, so leaving it out would make -budget-usd under-count real spend (the triage pass has always ledgered both ways, and item cycles now match).
// A retry states the previous failure in the prompt so it does not walk the same dead end.
func attempt(cfg config, it item, cycle int, model, effort string, prior retryContext, stdout io.Writer) attemptResult {
	// The prompt names the file by base name because the cycle runs in the checklist's directory — a relative name claude can actually open.
	prompt := fmt.Sprintf("Complete this checklist item from %s, then stop: %s. Work in the current directory.", cfg.base, it.text)
	if prior.failure != "" {
		prompt += fmt.Sprintf(" A previous attempt failed %s. Diagnose that failure rather than repeating the same approach.", prior.failure)
	}
	if prior.advice != "" {
		prompt += fmt.Sprintf("\n\nAn advisor read that attempt and could not run anything. Check its diagnosis against the code, then finish the item:\n\n%s", prior.advice)
	}
	args := claudeCycleArgs(cfg)
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	args = append(args, prompt)

	start := time.Now()
	out, execErr := runClaude(cfg, args)
	elapsed := time.Since(start)
	env := router.ParseEnvelope(out)

	var reason, gateOutput string
	switch {
	// Failure = the exec itself failed or the envelope says is_error. A non-envelope output with exit 0 counts as success on purpose: that is ParseEnvelope's raw fallback (older CLI). A budget cannot accept it, because the cycle's cost is unknown.
	case execErr != nil || env.IsError:
		detail := router.CapRunes(strings.TrimSpace(env.Result), 300)
		if execErr != nil {
			detail = fmt.Sprintf("%v: %s", execErr, detail)
		}
		reason = "(claude cycle): " + detail
	case cfg.budget > 0 && !env.OK:
		reason = "(claude cycle): no result envelope in the output: " + router.CapRunes(strings.TrimSpace(env.Result), 300)
	case cfg.gate != "":
		var gerr error
		if gateOutput, gerr = runGate(cfg); gerr != nil {
			reason = fmt.Sprintf("(gate): %v", gerr)
		}
	}
	outcome := ""
	if reason != "" {
		outcome = "fail"
		// "escalated" marks a failure a heavier retry followed, so a ledger reader can tell a dead end from a stepping stone.
		if cfg.escalate && prior.failure == "" && countable(cfg, env) {
			outcome = "escalated"
		}
	}
	appendUsage(cfg, env, router.UsageRecord{
		TS: time.Now().Unix(), Cycle: cycle, Model: model, SessionID: env.SessionID,
		Effort:  effort,
		CostUSD: env.CostUSD, InTok: env.InTok, OutTok: env.OutTok,
		CacheTk: env.CacheTok, CacheCreateTk: env.CacheCreateTok, ModelUsage: env.ModelUsage, Turns: env.Turns, ModelTurns: env.Turns,
		Secs: int(elapsed.Seconds()), Summary: it.id(), Outcome: outcome, Advisor: prior.advisor.model,
	})
	if err := ledgerFailure(cfg); err != nil && reason == "" {
		reason = fmt.Sprintf("(usage ledger): %v", err)
	}
	if reason != "" {
		return attemptResult{failure: reason, report: env.Result, gateOutput: gateOutput}
	}
	fmt.Fprintf(stdout, "$%.2f · %d turns · %s tok (cache read %s, create %s) · %dm%02ds · %s\n",
		env.CostUSD, env.Turns, router.KTok(env.InTok+env.OutTok), router.KTok(env.CacheTok), router.KTok(env.CacheCreateTok),
		int(elapsed.Minutes()), int(elapsed.Seconds())%60, it.id())
	return attemptResult{}
}

// budgetReached checks the lifetime spend (the ledger survives restarts, so the budget is over the plan's whole life, not one process) before every claude cycle — triage included. A ledger it cannot read also stops the run; budgetStop tells the two apart.
func budgetReached(cfg config, stdout io.Writer) bool {
	if cfg.budget <= 0 {
		return false
	}
	var spent float64
	if cfg.ledgerSpent != nil {
		spent = *cfg.ledgerSpent
	} else {
		total, err := router.LedgerTotal(cfg.ledger)
		if err != nil {
			if cfg.ledgerErr != nil {
				*cfg.ledgerErr = err
			}
			return true
		}
		spent = total
	}
	if spent < cfg.budget {
		return false
	}
	fmt.Fprintf(stdout, "budget reached ($%.2f of $%.2f): stopping\n", spent, cfg.budget)
	return true
}

// budgetStop returns the exit code for a run budgetReached stopped: 0 for the configured stop, 1 for a ledger that cannot be read.
func budgetStop(cfg config, stderr io.Writer) int {
	if err := ledgerFailure(cfg); err != nil {
		fmt.Fprintf(stderr, "FAIL (usage ledger): %v\n", err)
		return 1
	}
	return 0
}

// unannotated returns the open items carrying no [dN] marker — the triage pass's work list.
func unannotated(items []item) []item {
	var missing []item
	for _, it := range items {
		if _, ok := router.DifficultyMarker(it.line); !ok {
			missing = append(missing, it)
		}
	}
	return missing
}

// triage annotates a plain checklist before the walk: when open items lack
// [dN] markers, one cheap cycle (default haiku — the task is mechanical) reads the plan and writes the markers in place, so `router run x.md` routes even plans nobody hand-annotated. Soft by design: a failed or lazy triage only means those items ride the -model fallback — exactly the -no-triage behaviour — never a reason to abort the plan. The cycle goes through the same exec seam and the same ledger (summary "triage", cycle 0) as item cycles: it spends real tokens, so it must be just as auditable.
func triage(cfg config, stdout, stderr io.Writer) {
	data, err := os.ReadFile(cfg.abs)
	if err != nil {
		return // the walk loop will surface the read error with context
	}
	missing := unannotated(uncheckedItems(string(data)))
	if len(missing) == 0 {
		return
	}
	prompt := router.TriagePrompt(cfg.base)
	args := claudeCycleArgs(cfg)
	args = append(args, "--model", cfg.triageModel, prompt)
	start := time.Now()
	out, execErr := runClaude(cfg, args)
	elapsed := time.Since(start)
	env := router.ParseEnvelope(out)
	if err := settle(cfg.abs, string(data), false); err != nil {
		fmt.Fprintf(stderr, "triage (checklist): %v\n", err)
	}
	appendUsage(cfg, env, router.UsageRecord{
		TS: time.Now().Unix(), Cycle: 0, Model: cfg.triageModel, SessionID: env.SessionID,
		CostUSD: env.CostUSD, InTok: env.InTok, OutTok: env.OutTok,
		CacheTk: env.CacheTok, CacheCreateTk: env.CacheCreateTok, ModelUsage: env.ModelUsage, Turns: env.Turns, ModelTurns: env.Turns,
		Secs: int(elapsed.Seconds()), Summary: "triage",
	})
	if !countable(cfg, env) {
		return // the walk stops on ledgerFailure
	}
	if execErr != nil || env.IsError {
		fmt.Fprintf(stderr, "triage cycle failed (%v): unannotated items use the fallback model\n", execErr)
		return
	}
	fmt.Fprintf(stdout, "$%.2f · %d turns · %s tok (cache read %s, create %s) · %dm%02ds · triage\n",
		env.CostUSD, env.Turns, router.KTok(env.InTok+env.OutTok), router.KTok(env.CacheTok), router.KTok(env.CacheCreateTok),
		int(elapsed.Minutes()), int(elapsed.Seconds())%60)
	if data, err = os.ReadFile(cfg.abs); err == nil {
		if still := unannotated(uncheckedItems(string(data))); len(still) > 0 {
			fmt.Fprintf(stderr, "triage left %d item(s) unannotated: they use the fallback model\n", len(still))
		}
	}
}

func claudeCycleArgs(cfg config) []string {
	args := []string{"-p", "--output-format", "json"}
	if cfg.isolatedWorker {
		args = append(args, "--restricted", "--permission-mode", "acceptEdits", "--safe-mode", "--strict-mcp-config", "--no-session-persistence", "--no-chrome", "--disable-slash-commands")
	} else {
		args = append(args, "--dangerously-skip-permissions")
	}
	return args
}

func runClaude(cfg config, args []string) (string, error) {
	if len(cfg.oauthToken) == 0 {
		return execClaude(cfg.dir, args)
	}
	return execClaudeWithOAuth(cfg.dir, args, cfg.oauthToken)
}

func isolatedWorkerOAuthToken(enabled bool) ([]byte, error) {
	if !enabled {
		return nil, nil
	}
	value := os.Getenv("ROUTER_CLAUDE_OAUTH_TOKEN_FILE_DESCRIPTOR")
	fd, err := strconv.Atoi(value)
	if err != nil || fd < 3 {
		return nil, fmt.Errorf("isolated worker requires ROUTER_CLAUDE_OAUTH_TOKEN_FILE_DESCRIPTOR")
	}
	file := os.NewFile(uintptr(fd), "router-claude-oauth")
	if file == nil {
		return nil, fmt.Errorf("isolated worker OAuth descriptor %d is invalid", fd)
	}
	defer file.Close()
	const maximumTokenBytes = 4 << 10
	token, err := io.ReadAll(io.LimitReader(file, maximumTokenBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read isolated worker OAuth descriptor: %w", err)
	}
	token = bytes.TrimSpace(token)
	if len(token) == 0 || len(token) > maximumTokenBytes {
		clear(token)
		return nil, fmt.Errorf("isolated worker OAuth token has invalid length")
	}
	return token, nil
}

func isolatedWorkerLedger(enabled bool, descriptor int, path string) (*os.File, *float64, error) {
	if !enabled {
		if descriptor >= 0 {
			return nil, nil, fmt.Errorf("ledger-fd is available only with isolated-worker")
		}
		return nil, nil, nil
	}
	if descriptor < 3 || path != "" {
		return nil, nil, fmt.Errorf("isolated worker requires a fresh ledger-fd and forbids a ledger path")
	}
	file := os.NewFile(uintptr(descriptor), "router-usage-ledger")
	if file == nil {
		return nil, nil, fmt.Errorf("isolated worker usage-ledger descriptor %d is invalid", descriptor)
	}
	syscall.CloseOnExec(descriptor)
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		file.Close()
		return nil, nil, fmt.Errorf("isolated worker usage-ledger descriptor must be a fresh regular file")
	}
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		file.Close()
		return nil, nil, fmt.Errorf("seek isolated worker usage ledger: %w", err)
	}
	spent := 0.0
	return file, &spent, nil
}

// countable reports whether the cycle's cost is known, which only matters to a budget.
func countable(cfg config, env router.Envelope) bool { return cfg.budget <= 0 || env.OK }

func appendUsage(cfg config, env router.Envelope, record router.UsageRecord) {
	if !countable(cfg, env) && cfg.ledgerErr != nil {
		*cfg.ledgerErr = errors.New("the cycle printed no result envelope, so its cost cannot be counted against -budget-usd")
	}
	if cfg.ledgerFile == nil {
		// Without a budget nothing depends on the record, so a failed write stays silent.
		if err := router.WriteLedger(cfg.ledger, record); err != nil && cfg.ledgerErr != nil {
			*cfg.ledgerErr = err
		}
		return
	}
	// The money is spent whether or not it can be recorded, so the budget counts it before anything here can fail.
	*cfg.ledgerSpent += record.CostUSD
	body, err := json.Marshal(record)
	if err == nil {
		_, err = cfg.ledgerFile.Write(append(body, '\n'))
	}
	if err != nil {
		*cfg.ledgerErr = err
	}
}

// ledgerFailure reports spending that could not be recorded or read back. The caller must stop: neither a budget nor the outer sandbox has another account of it.
func ledgerFailure(cfg config) error {
	if cfg.ledgerErr == nil {
		return nil
	}
	return *cfg.ledgerErr
}

func claudeOAuthEnv(env []string) []string {
	return append(withoutClaudeCredentials(env), "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR=3")
}

func withoutClaudeCredentials(env []string) []string {
	filtered := env[:0:0]
	for _, item := range env {
		key, _, _ := strings.Cut(item, "=")
		switch key {
		case "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR", "ROUTER_CLAUDE_OAUTH_TOKEN_FILE_DESCRIPTOR":
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

// dryRun prints the routing decision for every open item — the exact model each cycle would use — and executes nothing, so a route-spec typo or a mis-annotated plan is caught for free before any tokens are spent.
func dryRun(cfg config, stdout, stderr io.Writer) int {
	data, err := os.ReadFile(cfg.abs)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	items := uncheckedItems(string(data))
	if cfg.max > 0 && len(items) > cfg.max {
		items = items[:cfg.max]
	}
	missing := 0
	for i, it := range items {
		d, marked := router.DifficultyMarker(it.line)
		routing := describe(routeFor(cfg, d, marked))
		band := "  — "
		if marked {
			band = fmt.Sprintf("[d%d]", d)
		} else if !cfg.noTriage {
			// Routing shown is pre-triage: the marker triage writes may re-route this item, so flag it rather than pretend the fallback is final.
			missing++
			routing += " *"
		}
		fmt.Fprintf(stdout, "%2d. %-24s %s %s\n", i+1, routing, band, router.CapRunes(it.text, 100))
	}
	if missing > 0 {
		fmt.Fprintf(stdout, "triage: %d unannotated item(s) (*) — one %s cycle would add [dN] markers first (-no-triage to skip)\n",
			missing, cfg.triageModel)
	}
	if cfg.escalate && len(cfg.advisors) > 1 {
		fmt.Fprintln(stdout, "escalate: a failed item moves to the next band up (one -effort level up) once, on its first retry, and stays there")
	} else if cfg.escalate {
		fmt.Fprintln(stdout, "escalate: a failed item retries once at the next band up (one -effort level up), then the walk stops")
	}
	switch len(cfg.advisors) {
	case 0:
	case 1:
		fmt.Fprintf(stdout, "consult: when an item fails, %s diagnoses it and the one retry gets the advice\n", cfg.advisors[0])
	default:
		fmt.Fprint(stdout, "consult: when an item fails, these diagnose it in turn, with one retry after each until one passes:")
		for i, next := range cfg.advisors {
			followUp := ""
			if i > 0 && next == cfg.advisors[i-1] {
				followUp = " (follow-up)"
			}
			fmt.Fprintf(stdout, " %d. %s%s", i+1, next, followUp)
		}
		fmt.Fprintln(stdout)
	}
	fmt.Fprintf(stdout, "dry run: %d item(s), nothing executed (ledger: %s)\n", len(items), cfg.ledger)
	return 0
}

// runGate runs the -gate shell command from the checklist's directory. The gate is the executor's independent word on "done" — claude saying so is necessary but not sufficient — so its output is surfaced on failure: capped in the error, whole in output.
func runGate(cfg config) (output string, err error) {
	cmd := exec.Command("sh", "-c", cfg.gate)
	cmd.Dir = cfg.dir
	if cfg.isolatedWorker {
		// The gate runs code the model just wrote, so it must not see a login.
		cmd.Env = withoutClaudeCredentials(os.Environ())
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return string(out), fmt.Errorf("%q: %v: %s", cfg.gate, err, router.CapRunes(strings.TrimSpace(string(out)), 300))
	}
	return "", nil
}
