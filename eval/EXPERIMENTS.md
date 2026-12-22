# eval/EXPERIMENTS.md — append-only run log

One entry per eval run, newest at the bottom, ids increasing. **Never edit a prior entry once published**: a superseded result gets a new entry that references the old id. Read this file before proposing an experiment, so a question already answered is not paid for twice.

Entry format, kept deliberately short so writing one is never a reason to skip it:

```
## E0NN · <date> · <mode> · <workload> · k=<n>
Hypothesis: what the change was supposed to do.
Arms: the exact arm names, and what single variable separates them.
Result: the numbers, ranges before means.
Verdict: KEEP | KEEP (replicated cause) | NULL | DISCARD, per the decision rule in SCOPE.md.
Spend: from the ledger, not an estimate.
Lesson: what the next experiment should do differently. Skip if there is none.
```

---

## E001 · 2026-07-30 · triage · router-12 · k=5

Hypothesis: replacing the bare "N=1 trivial ... 5 hard" triage prompt with an explicit d1..d5 rubric (adapted from kimchi's orchestration instructions) improves `[dN]` classification, and therefore routing.

Arms: `baseline` (the prompt as committed in HEAD) vs the rubric prompt. Single variable: the rubric block. Run ad-hoc with shell scripts, before the harness existed, so there is no record of it in `results/`; prompts were extracted from git and from the binary to avoid transcription drift.

Result: route agreement 9.6/12 (80%, range 9-11) baseline vs 10.2/12 (85%, range 9-11) rubric. Exact match 8.4 vs 10.0. Both arms annotated 12/12 on every run. Per item: the implicit-concurrency item (`t10`, names no primitive) was d4 in 5/5 baseline runs and d5 in 5/5 rubric runs; the simple-parsing item (`t05`) inflated d2 to d3 in 3/5 rubric runs.

Verdict: NULL on the aggregate (ranges fully overlap), with a clear per-item direction: the rubric fixes under-marking at the hard end and introduces over-marking in the middle. Those two error classes do not cost the same, since under-marking buys a cycle that fails the gate while over-marking still ships.

Spend: $1.05 across 10 cycles ($0.105/cycle on `claude-haiku-4-5`), against an estimate of "cents". Unit costs go in SCOPE.md so the next estimate is measured.

Lesson: the aggregate metric hid the finding. Report per-item behaviour, and stop running one-off shell scripts: this run was unreproducible until it was rebuilt as `eval/`.

## E002 · 2026-07-30 · triage · router-12 · k=3

Hypothesis: E001's per-item direction replicates, and the `rubric-lower-tiebreak` candidate ("when two bands both fit, take the lower one") fixes E001's mid-band inflation without losing the hard-end fix.

Arms: `shipped` (the live `router.TriagePrompt`, read from the library so it cannot drift from what the executor sends) vs `baseline` vs `rubric-lower-tiebreak`. First run through the harness.

Result: `shipped` 11.0/12 (92%, range 11-11), `baseline` 10.3/12 (86%, range 9-12), `rubric-lower-tiebreak` 11.0/12 (92%, range 11-11). Exact match 10.3 / 10.0 / 10.7. The hard-end fix replicated (`t10` baseline 4,5,5 vs shipped 5,5,5; `t11` baseline 4,4,5 vs shipped 5,5,5). E001's mid-band inflation did **not** replicate (`t05` correct 3/3 under the rubric). Baseline's best single run scored 12/12, beating every rubric run.

Verdict: KEEP (replicated cause) for the rubric: same +0.6/12 gap as E001, same direction, same per-item cause, though ranges still overlap. DISCARD for `rubric-lower-tiebreak`: identical aggregate to `shipped`, and it traded two fixed over-marks for a new under-mark.

Spend: $0.99 across 9 cycles.

Lesson: the standing bias is that `router-12`'s plan and its labels were authored together. Until a workload is labelled independently (SCOPE.md w03), every triage verdict here carries that caveat.

## E003 · 2026-07-30 · walk · tinygo · k=1

Hypothesis: the documented band table (`1-2:haiku,3-4:sonnet,5:opus`) ships more than a deliberately-too-cheap table, per-band effort lowers cost at equal output, and `-escalate` recovers items a too-cheap table fails.

Arms: `routed` vs `routed-effort` (single variable: effort suffixes) and `under` (1-4:haiku, 5:sonnet) vs `under-escalate` (single variable: `-escalate`). Five Go items, d1 to d5 by the rubric, scored by hidden acceptance tests copied in after the run, gate `go vet ./... && go test ./...`, `-budget-usd 4` per run.

Result: every arm accepted 5/5. `routed` $1.53 / 188s, `routed-effort` $1.42 / 142s, `under` $0.61 / 158s, `under-escalate` $0.65 / 152s. **Zero failed cycles across all 20 cycles.**

Verdict: NULL for the band table, and worse than null, the workload is disqualified: the cheapest arm shipped identical output for 40% of the cost, so `tinygo` has no discriminating power over models. UNMEASURED for `-escalate`, which is only reachable through a red cycle and therefore never fired. Directional only for per-band effort (7% cheaper, 24% faster, one run).

Spend: $4.21.

Lesson: "the rubric labels it d5" does not predict model failure. Haiku cleared the interval-merge item and sonnet cleared the concurrency item under `-race`, while loopctl's simulator assumes haiku tops out at d2. A workload must be **proven** to defeat the cheap model before it can judge a route table, which is now a rule in SCOPE.md and blocks w05, w06 and w07.

## E004 · 2026-07-31 · walk · tinygo · k=2

Hypothesis: routing saves money against the flat single-model baselines a user would otherwise run. Pre-registered decision rule, stated before the run: PROVEN only if `routed` ships 5/5 and costs materially less than the strong-model flats; `flat-haiku` beating `routed` is expected on this workload and does not falsify routing in general, but it bars any claim that the table is optimal.

Arms: `routed` (1-2:haiku, 3-4:sonnet, 5:opus) vs `flat-haiku`, `flat-sonnet`, `flat-opus`. Single variable: whether a table is used at all. This is the "router versus no router" baseline that had never been run, and its absence was the gap behind every cost claim in this repo.

Result: all four arms accepted 5/5. Cost means with ranges: `routed` $1.39 (1.19-1.58), `flat-haiku` $0.35 (0.35-0.36), `flat-sonnet` $1.48 (1.44-1.53), `flat-opus` $1.93 (1.87-1.98). Tokens: 10.7k / 12.6k / 9.7k / 9.1k. Zero failed cycles in 20.

Verdict: NULL against `flat-sonnet` (6% apart, ranges overlap 1.44-1.58). KEEP-strength margin against `flat-opus` only (28%, cleanly separated). DISCARD as an optimality claim: `flat-haiku` ships the same 5/5 for 25% of routing's cost with no overlap, so on this workload routing is a strictly more expensive way to reach the same result. The pre-registered condition is **not met**.

Spend: $10.30 for the eight runs, plus $0.07 validating `-only` (w09) on `item04`.

Lesson: two lessons, and the second is the important one. First, token counts are nearly flat across arms and the cheapest arm used the MOST tokens, so "router saves tokens" is false as worded; routing moves price per token, and only effort moves token counts. Second, routing can only pay where the cheap model would fail, so a workload with no failures cannot show routing in profit no matter how the arms are framed. The `-only` run shipping the d4 interval-merge item on haiku alone for $0.07 is the first frontier cell and points the same way. w04 gates every remaining money question.

## E005 · 2026-07-31 · walk · hardgo · per-item, k=2 (sonnet k=1 on item01/item02)

Hypothesis: a workload can be built that a cheap model reliably fails and a stronger one passes (SCOPE.md w04), and with one in hand the per-item frontier answers whether routing saves money.

Arms: `flat-haiku` and `flat-sonnet`, run per item with `-only` so one failure cannot hide the rest. Four items, rules stated without any algorithm: rune-reverse control (d1), SemVer 2.0.0 precedence (d4), quoted-CSV field splitter (d4), bounded-worker `Fetch` with ordering, first-error cancellation and no goroutine leaks (d5). Before spending anything, the acceptance tests were validated both ways: they pass against reference implementations written by hand under `-race`, and they reject plausible-but-wrong versions (lexical pre-release comparison, `strings.Split` for CSV, results appended out of order without cancellation).

Result, the frontier grid:

| item | label | haiku | haiku $ | sonnet | sonnet $ | frontier |
|---|---|---|---|---|---|---|
| item01 | d1 | 2/2 | 0.07 | 1/1 | 0.31 | haiku |
| item02 | d4 | 2/2 | 0.11 | 1/1 | 0.53 | haiku |
| item03 | d4 | **0/2** | 0.10 | 2/2 | 0.73 | sonnet |
| item04 | d5 | 1/2 | 0.21 | 2/2 | 0.78 | sonnet |

Derived four-item totals by summation: frontier table (haiku, haiku, sonnet, sonnet) **$1.69 for 4/4**; `flat-sonnet` **$2.35 for 4/4**; `flat-haiku` $0.49 for 2/4, which does not qualify at equal acceptance. The shipped REFERENCES table costs at least $2.11 for the same 4/4 because it sends item02 to sonnet ($0.42 of overpay where haiku succeeds 2/2) and item04 to opus where sonnet already ships it 2/2. (Correction, 2026-12-22: "for the same 4/4" is an assumption. That table was not run here, opus was never tried on item04, and the $2.11 uses sonnet's price for it.)

Verdict: KEEP. `hardgo` is admitted as a discriminating workload (item03 separates cleanly, item04 partially, item02 not at all). **Routing saves money on this workload: 28% under `flat-sonnet` at identical acceptance.** The mechanism is visible per item rather than inferred: haiku on item03 costs $0.10 and delivers nothing, so under-routing it is not a saving but $0.10 of waste on top of the $0.73 sonnet still charges.

Spend: $4.31 across 15 single-item cycles.

Lesson: three of them. (1) The saving is a function of workload heterogeneity, not a property of router: E004's all-easy workload made routing 4x worse than flat-haiku, this mixed one makes it 28% better than flat-sonnet, and a uniformly-hard plan would make routing and flat-strong identical. (2) `[dN]` again failed to predict capability, with a d4 item (item02) that haiku clears 2/2, so the routing key remains suspect. (3) Every failure here was an ACCEPTANCE failure with a green gate, because the gate runs the model's own tests; `-escalate` needs a gate with independent teeth, which is now recorded in SCOPE.md as w06's real blocker.

---

E006 is missing on purpose: it summarised private usage ledgers that are not in this repository, so nobody could check it here.

---

## E007 · 2026-08-31 · Claude JSON envelope · accounting contract probes

Hypothesis: router's top-level `usage` fields are sufficient to score a strong judge that spawns typed model-specific workers.

Arms: none. Two authenticated Claude 2.1.251 contract probes used `--output-format json`: one Haiku-alias response and one Opus parent spawning a custom Haiku worker. This measures accounting correctness, not model capability.

Result: the single-model response resolved the requested alias to `claude-haiku-4-5-20251001` and reported 10 input, 17,514 cache creation, 12,232 cache read, and 64 output tokens. The agent run's top-level `usage` reported 8 input, 25,804 cache creation, 74,415 cache read, and 1,127 output, while `modelUsage` reported an additional Haiku worker with 26 input, 18,473 cache creation, 33,443 cache read, and 877 output. The correct agent-run totals were therefore 34 input, 44,277 cache creation, 107,858 cache read, and 2,004 output. Router previously dropped cache creation, undercounted the agent run by using only top-level usage, and stored the requested alias instead of preserving resolved model identities.

Verdict: KEEP the accounting fix. `ParseEnvelope` now totals every `modelUsage` entry when present, retains the per-model map, falls back to top-level `usage` for older envelopes, and carries cache creation plus resolved lineage into the append-only ledger schema and walk evaluator. No routing default changed.

Spend: $0.39 across the two scored probes. Authentication/model-availability smoke probes are excluded because they were not part of this accounting measurement.

The raw envelopes of these two probes are not in `results/`; the parsing rule they led to is covered by `router_test.go`.

Lesson: a parent envelope is not necessarily a process-tree total. Any delegation comparison must preserve provider-reported model lineage and score cache creation separately; otherwise the supposedly simpler arm wins by making child consumption invisible.

## E008 · 2026-12-22 · walk · hardgo item04, gate hardgo-checked · 12 first attempts, then k=3 or 4 per arm

Hypothesis: after a cheap model fails, a diagnosis from a stronger model plus one retry on the cheap model (`-consult`) ships the item as often as retrying on the stronger model (`-escalate`), for less money.

Arms: Haiku takes the item in every arm, and they differ only after it fails. `cheap` stops, `cheap-retry` is Haiku once more without advice, `cheap-escalate` is Sonnet, `cheap-consult` is advice from Sonnet and then Haiku. Same stronger model in the last two, so the variable is whether it does the work or explains it.

Setup, all of it new:

- `hardgo`'s own gate only runs tests the cycle wrote, so it had never gone red (SCOPE.md, "Two kinds of failure"). `hardgo-checked` adds three tests for item04 that no cycle wrote. A reference implementation passes them and the acceptance test.
- Haiku passes item04 most of the time, so paying for a fresh first attempt in every arm would mostly buy successes. `eval/first-attempt/claude` records one real first attempt and replays it, and every retry arm starts from the same recorded failures (`b1`, `s4`, `s6`).
- Claude Code 2.1.355 with `CLAUDE_CODE_SAFE_MODE=1` and `GOFLAGS=-timeout=60s`, because one attempt sat for minutes on a deadlock in its own test. item03 was dropped: Haiku passed it 2 of 3 times, and the failure was a case the item does not state (`SplitLine("")`).

Result. First attempts: 8 of 12 accepted, $0.13 to $0.52 each. Three failed the gate, all with the same fault (work goes on after the first error), and those are the recordings. The twelfth, `s8`, passed the gate and was rejected because its own timing test failed under `-race`; run by itself, the acceptance test passed 3 of 3. No failure flag can react to that one.

After a failed gate, cost and time without the recorded first attempt:

| arm | accepted | added cost, range | mean | time, range | mean |
|---|---|---|---|---|---|
| `cheap` (stop) | 0/3 | $0 | $0 | 0 | 0 |
| `cheap-retry` | 3/3 | $0.20-0.52 | $0.33 | 212-513s | 352s |
| `cheap-escalate` | 4/4 | $0.23-0.62 | $0.35 | 89-276s | 185s |
| `cheap-consult` | 4/4 | $0.11-0.26 | $0.18 | 80-245s | 156s |

By recording, consult against escalate: `b1` $0.26 and $0.26, `b1` again $0.24 and $0.27, `s4` $0.12 and $0.23, `s6` $0.11 and $0.62.

Verdict: NULL. Acceptance, the primary metric, is the same in every arm that tried again, a plain retry included, and the cost ranges overlap. Consult was never dearer than escalate on the same failure, which is a direction and not a result at k=4 with three failures of one kind. Stopping scores 0 by construction, since only failures were replayed, so the run says nothing about whether a retry is worth its price.

Spend: $6.92 under a cap of $8, from the ledgers and rounded: $3.17 for the twelve first attempts, $3.12 for the eleven retry runs with their advice, $0.59 for three Haiku runs of item03 and $0.03 for two probes of the advisor's flags.

Lesson: (1) This workload cannot separate the arms, because one more try is enough for each of them; the next comparison needs an item that Haiku fails twice. (2) The retry prompt names the gate command, so 10 of the 11 retries ran the gate themselves and 7 opened the check's source (6 of 7 without advice, 1 of 4 with it). They worked against a test they could run; a gate the worker cannot run is a different question. (3) A rescue does not prove the advice right: on the first `b1` run Sonnet blamed a `break` inside a `select`, and that fix applied alone still fails the gate, because the collector also waits for all work to be handed out before it looks at errors. Haiku found the rest.
