# eval — router's measurement harness

`router` decides how other people's money is spent, so a change to its prompts or its routing flags is a claim that needs a number, not an argument. This is where the number comes from: a fixed workload, k repeats per arm, one comparable metric set, results logged.

**This harness spends real money through the real `claude` CLI.** It is not a Go test and never runs in `make check`: the repo's gate stays hermetic and free. Nothing executes unless you pass `-run`; without it you get the matrix and nothing else.

```sh
make eval ARGS='-mode triage -workload router-12 -arms shipped,baseline -k 5'          # matrix only, free
make eval ARGS='-mode triage -workload router-12 -arms shipped,baseline -k 5 -run'     # ~$0.11/cycle on haiku
make eval ARGS='-mode walk -workload tinygo -arms routed,under-escalate -k 1 -run'     # dollars, not cents
```

## The two modes, and what each can answer

**`-mode triage`** measures classification: it hands a plan with no `[dN]` markers to one cheap cycle, then scores the markers it wrote against hand-labelled ground truth. Use it for anything that changes how difficulty is decided (the rubric, the triage prompt, the triage model).

The primary metric is **route agreement**, not marker equality. Under `1-2:haiku,3-4:sonnet,5:opus` an item labelled d3 and marked d4 routes to the same model, so it costs nothing and does not count as a miss; a d5 marked d2 sends work that needs opus to haiku, and that is the miss that shows up as a failed gate. Exact match and MAE are reported as context, never as the verdict.

**`-mode walk`** measures the executor end to end: it runs the real `router` binary over a fixture repo, then scores what got shipped with **hidden acceptance tests the cycles never see**, so "done" means the same thing for every arm no matter what tests the model wrote for itself. Cost, cycle count, failed cycles and escalations come from the ledger the run wrote. Use it for anything that changes what the walk does (routing tables, per-band effort, `-escalate`, gate handling).

## Adding to it

- **New triage arm**: drop a prompt in `arms/triage/<name>.txt`, using `{{plan}}` where the plan's filename goes. The arm named `shipped` is special: it calls `router.TriagePrompt` directly, so the live prompt is measured rather than a copy that could drift.
- **New walk arm**: add a `name<TAB>flags` line to `workloads/<workload>.arms.tsv`. Flags are whitespace-split, so the gate command lives in `workloads/<workload>.gate` instead of in an arm.
- **New triage workload**: `workloads/<name>.md` (a plan with NO markers) plus `workloads/<name>.truth.tsv` (`id<TAB>difficulty<TAB>why`). A unit test asserts the two agree and that the plan really ships bare.
- **New walk workload**: a directory `workloads/<name>/` holding its own `go.mod` and `plan.md` (its own module, so the repo gate skips it), a `workloads/<name>.gate`, an arms tsv, and hidden tests at `workloads/testdata/<name>/<item>/zz_acceptance_test.go`. They live under `testdata/` because they reference symbols no cycle has written yet, and the go tool ignores `testdata/` everywhere.

- **A gate that can fail**: a walk workload's gate runs tests the cycle wrote, which agree with a wrong implementation. `-gate <name>` uses `workloads/<name>.gate` instead, and `{{checks}}` in it becomes a temporary copy of `workloads/testdata/<name>/`, where tests no cycle wrote can live. `hardgo-checked` has them for item04.

To compare what happens **after** a failure (`-escalate`, `-consult`), start every arm from the same one. `first-attempt/claude` stands in for `claude`: it records one real first attempt, or replays a recorded one for free, and passes everything else to the real command. Three failures of item04 are in `first-attempt/testdata`:

```sh
go build -o /tmp/eval ./eval
PATH="$PWD/eval/first-attempt:$PATH" REAL_CLAUDE="$(command -v claude)" FIRST_ATTEMPT="$PWD/eval/first-attempt/testdata/s6" \
  /tmp/eval -mode walk -workload hardgo -gate hardgo-checked -only item04 -arms cheap-escalate,cheap-consult -k 1 -run
```

The replayed attempt keeps its original cost in the ledger, so take it off when you report what a run spent.

Design an arm pair so it isolates ONE variable. `routed` vs `routed-effort` differ only in the effort suffixes; `under` vs `under-escalate` share a deliberately-too-cheap table so the only difference is whether a failure gets retried a band higher. An arm that changes two things at once measures nothing.

## Reading a result honestly

`k` is small and models are stochastic, so start with the ranges, not the means. If the arms' ranges overlap, say so: that is a null result, not a win. The per-item table below the summary is usually where the real signal is, because a small change in the aggregate can hide a systematic fix at one end and a new regression at the other. That is exactly what happened the first time the rubric was measured (REFERENCES.md).

Results land in `results/<utc>-<mode>-<workload>.json` with every run's markers or accepted items, so a later change can be compared against the same workload rather than against a memory of it.

## Known limits

- Acceptance runs the whole package, the cycle's own tests included, so a flaky test the cycle wrote rejects a correct implementation (`s8` in E008).
- Ground-truth labels for `router-12` were authored alongside the plan, which is a bias worth naming when quoting a result from it. A workload labelled by someone else would be stronger evidence.
- `-mode walk` charges per item, so the fixture is deliberately small; it can tell you an arm shipped less or cost more, but 5 items and k=1 will not resolve a 10% cost difference.
- The walk fixture judges Go work. Routing behaviour on prose, config or frontend tickets is not covered by it.
- **`tinygo` does not discriminate between models, so it cannot currently judge a route table.** Measured 2026-07-30: every arm shipped 5/5, and the deliberately-under-routed arm did it for 40% of the cost (REFERENCES.md). Zero cycles failed, so `-escalate` never fired either.

  Fixing that is the next job for this harness, and it needs items a cheap model *reliably fails*, which is not the same as items the rubric labels d5. "Uses concurrency primitives" was enough for the rubric to classify but not enough to defeat haiku. Candidates worth trying: a gate with real teeth (a benchmark threshold, `-race` under actual contention, a fuzz target), a task with a subtle spec the first plausible implementation gets wrong, or a multi-file change where the item text cannot spell out the design. Verify a candidate defeats the cheap model BEFORE adding it as a workload, or the arms will tie again.
