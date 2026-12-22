# router

router works through a markdown checklist with [Claude Code](https://claude.com/claude-code), one item at a time, and picks the Claude model for each item from how hard it is. It has a table for easy, medium and hard work that you can replace, and you set a command that must pass before an item counts as done. Every run records what it cost.

It is a command-line tool and a Go library. [loopctl](https://github.com/noelruault/loopctl) uses the library for loops that run unattended; the command is for a plan you want finished while you watch.

This is an independent project. It is not affiliated with or endorsed by Anthropic.

## Install

With Homebrew:

```sh
brew install noelruault/tap/router
```

Or with Go 1.26 or newer:

```sh
go install github.com/noelruault/router/cmd/router@latest
```

Real runs also need Claude Code, installed and logged in.

## First run, without spending anything

The repository has a stand-in for the `claude` command that makes no network call. Copy the example out of the checkout and run it:

```sh
git clone https://github.com/noelruault/router
cp -R router/examples /tmp/router-demo && cd /tmp/router-demo
export PATH="$PWD/fake-claude:$PATH"

router run plan.md -dry
router run plan.md -gate "ls *.txt"
```

The first command prints the model each item would use and runs nothing. The second prints the table it uses and one line per item, with the costs invented by the stand-in:

```
routes: 1-2:haiku,3-4:sonnet,5:opus (built in; -routes or -model replaces it)
$0.01 · 3 turns · 1.5k tok (cache read 45.0k, create 0) · 0m00s · greet
$0.01 · 3 turns · 1.5k tok (cache read 45.0k, create 0) · 0m00s · parse
$0.01 · 3 turns · 1.5k tok (cache read 45.0k, create 0) · 0m00s · queue
all items done
```

`plan.md` now has every box ticked, and `plan.usage.jsonl` has one record per item.

A [second opinion](#a-second-opinion) works with the stand-in too. This adds an answer to `problem.md`, with a line for your verdict:

```sh
router consult problem.md -ask opus
router consult -list
```

Open a new terminal before a real run, so that the stand-in is no longer on your `PATH`.

## A real run

Read [Safety](#safety) first. Write a checklist in the directory where the work should happen:

```markdown
- [ ] `fix-typo` [d1] Fix the spelling of "recieve" in README.md.
- [ ] `add-flag` [d3] Add a -version flag that prints the module version, with a test.
```

```sh
router run plan.md -gate "go test ./..." -budget-usd 5
```

- `[d1]` to `[d5]` is the difficulty, and it picks the model: Haiku for 1 and 2, Sonnet for 3 and 4, Opus for 5, in the latest version `claude` has of each. The run says so in its first line. Items without a marker are marked first by one cheap cycle; `-no-triage` skips that, and those items then run on Claude Code's default model.
- `-routes "1-3:haiku,4-5:sonnet"` replaces that table. `-model sonnet` alone runs every item on one model and marks nothing, because the markers would not matter. `-routes ""` uses no table at all.
- Up to version 0.6.0 a run without these flags used Claude Code's default model for every item. The same command can now cost a different amount and give different results. [Does routing save money?](#does-routing-save-money) says when one model is the better choice.
- Each open item is one `claude -p` cycle, run in the checklist's directory. Items run from top to bottom.
- An item is done when Claude reports no error and the `-gate` command exits 0. Only then is its box ticked, and a box Claude ticks for another item of your plan is opened again. If you interrupt a run, check the boxes yourself.
- A failure stops the run with exit code 1, and running it again continues from that item. `-escalate` first retries the item once, one difficulty band higher.
- `-consult opus` first asks that model why the item failed, then retries once with its advice on the model that failed. The advisor can read files in the directory and has no tool to change them. With `-escalate` as well, the one retry is both heavier and advised. The cost record shows which advisor's items were then finished.
- `-consult opus,opus,sonnet` asks several times, in order, with one retry after each answer, and stops at the first retry that passes. The same name twice in a row continues that advisor's session. Another name starts fresh and is told what was advised before and how it went.
- The advice, and whether the retry passed, is added to `plan.consults.md`. When the same item fails in a later run, the advisor gets those entries.
- `-max 1` runs a single item, which is a good way to start.

`router help` has every flag. `router agent` prints a guide you can give to a coding agent so that it writes plans router can run, and asks for a second opinion when it is stuck.

## A second opinion

When you are stuck on something that is not in a checklist, write the problem and your questions in a file and ask a model to look at it. Run this in the project's directory:

```sh
router consult problem.md -ask opus:high
```

Without `-ask` the advisor is `opus`. The advisor reads the file and the project, and has no tool to change either. router adds the answer to the file, under a dated heading. Try it, and replace `open` in the line `Verdict: open` with one word: `worked`, `partly` or `failed`. Write why on the line below it. Then ask again if you need to: the same advisor continues its session, and another one starts fresh and sees the whole file, your verdicts included.

Before the first question router checks, for free, that the file says what happens, what you ruled out and what you ask. If a part is missing it names it and asks nothing; `-anyway` asks as it is. [examples/problem.md](examples/problem.md) shows a complete file.

`router consult -list` reads the problem files in a directory, also for free:

```
solved  problem.md  The queue in queue.txt stops accepting work
        1. sonnet: failed
        2. opus: worked

opus: 1 of 1 answers worked, 0 without a verdict
sonnet: 0 of 1 answers worked, 0 without a verdict
```

A verdict line with anything more than that one word counts as open. The totals are what you marked and not a comparison of models: each one was asked about different problems.

## Safety

- **By default router runs Claude with `--dangerously-skip-permissions`.** Claude can then run any command and change any file your user can, without asking. Use it on work you can throw away or restore, under version control, and preferably in a container or as a separate user.
- **The checklist is a set of instructions.** Do not run a plan you have not read.
- **The gate is a shell command that runs code Claude has just written**, with your environment.
- **Advice is a model's text about files another model wrote.** It goes into the retry's prompt, and the retry has full permissions.
- **It spends real money or plan usage.** `-budget-usd` is checked before each cycle and not during one, so the last cycle can go over it. If a cycle's cost cannot be read or recorded, a run with a budget stops. A cycle has no time limit.

### `-isolated-worker` is not a sandbox

This flag is for programs that already run router inside a boundary of their own.

- It turns off your Claude customizations with flags to `claude`, passes the login through a file descriptor, and removes the known Claude login variables from the gate's environment. Every other environment variable still reaches both Claude and the gate.
- Claude, the gate and router run as the same user, so code the model writes could still read another process's data.
- Whoever runs it must supply the real boundary: a container or a separate user, with a minimal environment and a short-lived token.

## Does routing save money?

Sometimes. It depends on how mixed the plan is. These are small measurements with real Claude cycles on two Go plans in this repository; an item counts as accepted when it passes tests that Claude never saw.

| plan | routed | one model for everything |
|---|---|---|
| [`hardgo`](eval/workloads/hardgo), 4 items, one that Haiku failed in both tries | **$1.69, 4 of 4** (added up from per-item runs, with the best model picked for each item) | Sonnet $2.35, 4 of 4; Haiku $0.49, 2 of 4 |
| [`tinygo`](eval/workloads/tinygo), 5 easy items | $1.39, 5 of 5 | Haiku **$0.35**, 5 of 5; Sonnet $1.48, 5 of 5; Opus $1.93, 5 of 5 |

On the mixed plan the best possible routing cost 28% less than Sonnet alone. On the easy plan it cost four times more than Haiku alone. Each number comes from one or two runs, so treat them as directions.

The built-in table is not that best routing:

- On `tinygo` it is the "routed" column: less than Opus for everything ($1.39 and $1.93), about the same as Sonnet for everything (the ranges overlap), and four times as much as Haiku for everything. Every item was accepted in all four (entry E004).
- On `hardgo` it was not run. Added up from per-item runs it comes to $2.11, against $2.35 for Sonnet alone, but the table sends the hardest item to Opus and that was never tried: the sum uses Sonnet's price for it (entry E005). The real cost is probably higher.

So it is a reasonable start for a plan with mixed items. If all your items are easy, `-model haiku` is cheaper.

These items do not separate the models as cleanly as the table suggests: in later runs Haiku passed that failed item in 2 of 3 tries, so read the 28% as one observation.

A retry was tested on one Go item, starting from three recorded failures of Haiku. All three kinds of retry finished it every time: Haiku again (3 of 3, $0.33 on average on top of the failed try), `-escalate` to Sonnet (4 of 4, $0.35) and `-consult` with Sonnet (4 of 4, $0.18). The cost ranges overlap, so this does not show that `-consult` is better than `-escalate`. A list of advisors and `router consult` have not been measured at all.

The runs are logged in [eval/EXPERIMENTS.md](eval/EXPERIMENTS.md), with raw records in [eval/results](eval/results). [eval/README.md](eval/README.md) explains how to repeat them, which costs money.

## Library

```sh
go get github.com/noelruault/router
```

- `ParseRoutes("1-2:haiku:low,3-4:sonnet,5:opus:high")` returns a table; `Lookup(d)` gives the model and effort for a difficulty.
- `ParseEnvelope` reads the output of `claude -p --output-format json`: cost, tokens, turns, models used and the result text.
- `Classify` tells a usage limit from a provider fault and from ordinary output.
- `AppendLedger`, `SumLedger` and `SummarizeOutcomes` write and read the cost records.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE). The difficulty rubric is adapted from [Kimchi](https://github.com/getkimchi/kimchi) by CAST AI Group, Inc., under the Apache License 2.0; see [NOTICE](NOTICE) and [LICENSE-Apache-2.0.txt](LICENSE-Apache-2.0.txt).
