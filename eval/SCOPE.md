# eval/SCOPE.md — what to measure next, and the rules for measuring it

Human-edited. An agent working this repo **reads this file and appends to `EXPERIMENTS.md`**; it does not rewrite this one except to add entries under [Candidates](#candidates), where proposals are welcome. Direction is the maintainer's call, execution is not.

## Why this file exists

Router decides how other people's spend is allocated, so every claim about it needs a number or an explicit "unmeasured". Four mechanisms were first taken from kimchi and described as improvements on the strength of reading kimchi's source; measuring them changed three of the four conclusions. The loop that produced that correction is the asset worth keeping: hypothesize, run, keep or discard, log, read the log back next time.

## Three documents, three jobs

| file | who writes it | what belongs in it |
|---|---|---|
| `eval/SCOPE.md` | the maintainer (agents append Candidates only) | direction, priorities, rules of engagement, dead ends not to retry |
| `eval/EXPERIMENTS.md` | the agent, append-only, never edit a prior entry | one entry per run: hypothesis, arms, numbers, verdict, spend, lesson |
| `REFERENCES.md` | whoever changes a shipped default | the distilled verdict a reader of the repo should quote, with caveats |

An experiment that changes nothing still gets an `EXPERIMENTS.md` entry. Null results are the point: the most useful run of 2026-07-30 was the one where every arm tied, because it proved the workload could not discriminate.

## Fixed metrics

Pick the metric before the run, not after seeing the numbers.

- **`-mode triage`**: primary is **route agreement** under the table in `-routes`. Exact match, MAE and the annotated count are context, never the verdict. Report the range across repeats before the mean.
- **`-mode walk`**: primary is **accepted/N** against the hidden acceptance tests. Then cost per accepted item, then failed cycles, then wall clock. An arm that ships less for less money has not won.

## Decision rule

Small k plus a stochastic model means most differences are noise. Adopt only on one of these:

- **KEEP**: the primary metric improves and the ranges across repeats do not overlap at k >= 5.
- **KEEP (replicated cause)**: ranges overlap, but the same per-item cause moves in the same direction across two independent batches. This is the bar the triage rubric passed, and it is the weakest bar that still justifies changing a default.
- **NULL**: ranges overlap and no replicated cause. Record it, change nothing, and say "inside the noise" in any writeup.
- **DISCARD**: primary metric flat or worse. Add it to [Dead ends](#dead-ends-do-not-retry) with the reason so nobody spends the money twice.

## Budget rules

Observed unit costs, 2026-07-30: a triage cycle on `claude-haiku-4-5` is about $0.11; a 5-item walk arm ran $0.61 (haiku-heavy) to $1.53 (sonnet and opus bands). An earlier estimate of "cents" was out by 10x, so quote measured unit costs, not intuition.

- Always `-dry` first and state the matrix size and estimated spend before running.
- Always pass `-budget-usd` on walk runs so one bad arm cannot drain the account.
- Report actual spend in the `EXPERIMENTS.md` entry, from the ledger, not from an estimate.
- **Above $25 in a single session, stop and ask the maintainer first.**

## Autonomy boundaries

An agent may, without asking: add an arm, add a workload (subject to the verification rule below), run evals inside the budget rules, append to `EXPERIMENTS.md`, propose Candidates here, and fix the harness.

An agent may **not**, without the maintainer: change a shipped default (route table, rubric text, flag defaults), commit, tag, push, or promote a NULL result into a claim anywhere in the repo's prose.

**Workload verification rule**: before a walk workload is added, prove the cheap model **actually fails** at least one of its items, and record that proof as its own `EXPERIMENTS.md` entry. "The rubric labels it d5" is not evidence; `tinygo` was built that way and every arm tied. Prove the other end too: a stronger model must pass what the cheap one failed, or the item is impossible rather than discriminating.

### Two kinds of failure, and only one of them reaches `-escalate`

`hardgo` (E005) taught this distinction, and it decides which questions a workload can answer:

- **Acceptance failure**: the gate goes green and the hidden acceptance test catches the work as wrong. That is what `hardgo` produces, because the gate runs the model's own tests and a confidently wrong implementation writes tests that agree with it. Enough to measure routing's effect on **what ships**: the frontier, table calibration, effort.
- **Gate failure (a red cycle)**: the walk itself sees the failure, stops, and `-escalate` can fire. Nothing produced one until E008 (2026-12-22), which gave `hardgo` a gate with its own tests and replayed the failures.

Measuring `-escalate` therefore needs a gate with **independent** teeth, not harder items: a gate that runs something the cycle did not author. Candidates: ship a visible spec-test per item that the item must make pass (needs the gate to skip packages not yet written), or have the gate run a fuzz target or a benchmark threshold committed with the fixture. Until one exists, w06 is blocked on gate design, not on workload difficulty.

## What "does router save tokens" can and cannot mean

Two claims get conflated here, and only one of them is about tokens.

- **Cost.** Routing sends an item to a cheaper model at similar token counts. The saving is a price differential, so the arithmetic is not in doubt; the empirical question is only whether the cheaper model still ships the item.
- **Tokens.** Only effort moves token counts (fewer thinking tokens at lower effort). Since 2026-07-31 the walk mode records `in_tok`, `out_tok` and `cache_read_tok` per arm, so this is answerable; before that the harness measured dollars only and "saves tokens" was not falsifiable here.

State which one is being claimed. "Router saves tokens" is false as literally worded for the model-routing half, and true only where effort drops.

### Exhaustive proof is out of reach, and here is the arithmetic

The catalog in REFERENCES.md carries 4 models, `--effort` takes 5 levels plus unset, so a band has 24 possible configs. Five independent bands is 24^5 = 7,962,624 tables, doubled to about 15.9M by `-escalate`, and times five again if the `-triage-model` choice counts. At the measured $0.61 to $1.53 per 5-item arm and k=3, that is roughly $48M and, at ~160s per run, about 240 years sequential. Nobody is proving all combinations, and any claim of having done so is wrong.

### What is provable: measure the per-item frontier, derive the tables

A plan's cost is the sum of its items' cycles, and routing decides each item independently, so the table space does not need enumerating. Measure the **cheapest config that ships each item**, then any table's predicted cost and acceptance follows by summation, including the optimal table and how far the shipped one sits from it.

- Cells: for each item, walk the config ladder cheapest-first and stop at the first config that ships it k/k times. About 5 items x 5 ladder steps x k=3, so ~75 cycles and roughly $40 to $80, versus $48M for enumeration.
- **Assumption, stated because it is doing the work**: capability is monotone, meaning a config dearer than one that ships an item would also ship it. That is not strictly true for a stochastic model, so spot-check a few cells above the frontier and record any violation.
- **Prediction, not reproduction.** The frontier ignores three real walk dynamics: the gate runs the whole module so a later item can break an earlier one, a failure stops the walk, and prompt-cache warmth varies with ordering. Frontier numbers are therefore a bound to compare tables with, not a substitute for running the table.
- **By-product worth more than the tables**: the frontier tests whether `[dN]` predicts the minimum viable config at all. If items of different difficulty share a frontier config, difficulty is the wrong routing key and the whole premise needs revisiting. E003 already hints that way, with haiku clearing a d4 item.
- **Ceiling on any conclusion**: this proves a claim for one workload. Generalisation is accumulated across workloads, never proven; the strongest honest form is "on workloads like X, table T came within Y% of the frontier optimum".

## Backlog

Ids are stable identifiers, not a sequence: they are what `built.md` and any ledger key on, so items keep their id when the order changes (which is why `w07` sits last, after `w10`). **File order is the dependency order.** `router`'s walk runs items in file order and **ignores `(needs:)`** (that gating is selector-only, for loopctl), so the order below is the real dependency, and the annotations are for the loopctl selector and for human readers. Preview routing with `router run eval/SCOPE.md -dry`; a real run is a deliberate act, because these items spend money.

- [ ] `w02` [d3] Add a per-cycle deadline to the walk in cmd/router/main.go: a `-timeout` flag (0 = off, default something generous like 30m) that kills a hung `claude` cycle and its gate, records the cycle in the ledger with `outcome` set, and stops the walk. Today a hung cycle stalls the walk indefinitely, which is a fair criticism of a tool that also advertises itself to agents. Update helpText, agentDoc and the tests together, per the docs-as-contract rule in CONTRIBUTING.md.
- [ ] `w03` [d2] Build an independently labelled triage workload: ask someone who did not write the plan to assign the `[dN]` ground truth for a fresh 12-item plan so the labels are not authored by whoever wrote the plan, then re-run `-mode triage -arms shipped,baseline -k 10` against it. The current `router-12` labels and plan were written together, which is the standing bias in every triage result so far.
- [x] `w04` [d4] Build a walk workload that discriminates between models, honouring the workload verification rule above: find tasks `claude-haiku-4-5` reliably fails and a stronger model passes. Candidates to try, cheapest first: a gate with real teeth (a benchmark threshold, `-race` under genuine contention, a fuzz target that must survive N seconds), a spec whose first plausible implementation is subtly wrong (floating-point accumulation order, timezone-crossing date arithmetic, an off-by-one in a sliding window), or a multi-file change whose design cannot be spelled out in the item text. Record which candidates failed to discriminate as well as the one that worked.
- [ ] `w05` [d2] With a discriminating workload in place, re-run the effort pair (`routed` vs `routed-effort`) at k >= 3 and settle the per-band effort port, currently directional only: one run showed 7% cheaper and 24% faster for identical output, which k=1 cannot establish.
- [ ] `w06` [d4] With a discriminating workload in place, measure `-escalate` honestly: the comparison is `under-escalate` against a **decompose-on-red** arm, not against `under` alone, because retry-heavier has never been measured (see REFERENCES.md). If decompose wins again, `-escalate` should be removed rather than left as an unmeasured flag.
- [x] `w08` [d2] Run the missing baseline: add `flat-haiku`, `flat-sonnet` and `flat-opus` arms (one model for every item, no table) to `tinygo.arms.tsv` and compare against `routed`. **No measured "router versus no router" comparison exists today**, which is the gap behind the whole token/cost claim: every walk arm so far used some table. Expect flat-haiku to win on this workload, since every arm already ships 5/5 and haiku is cheapest; that conclusion is valid but scoped to easy plans, and it must be written that way. Cheap, about $8, and it stops the headline claim resting on nothing.
- [x] `w09` [d2] Teach the harness to run one item in isolation (`-only <id>`, which makes the walk run just that checklist item), so frontier cells can be measured without paying for the whole plan. Needed by w10; keep it to a flag on the eval side plus `-max`-style handling, not a new mode in the router CLI.
- [ ] `w10` [d4] Measure the per-item capability frontier on the discriminating workload from w04, per the design above: cheapest config that ships each item, k=3 per cell, ladder walked cheapest-first, monotonicity spot-checked. Then derive the optimal table by summation, report how far REFERENCES.md's table sits from it, and answer whether `[dN]` predicts the frontier config at all. Budget about $80, so clear it with the maintainer first under the budget rules.
- [ ] `w07` [d3] Re-calibrate the band table in REFERENCES.md from real data once a discriminating workload exists. The only real end-to-end evidence so far says the shipped table overpays: `under` (haiku to d4) shipped the identical 5/5 for 40% of `routed`'s cost. Either the bands move down or the table gains a caveat saying its upper bands are unvalidated.

## Candidates

Not scoped yet. An agent may append here with a one-line hypothesis and the bar that would promote it into the backlog; it may not promote its own candidate.

- **Does a better classifier pay for itself?** Compare `-triage-model claude-haiku-4-5` against `claude-sonnet-5` on route agreement. Bar for promotion: a triage workload whose labels are independent (w03), since a classifier comparison inherits every labelling bias.
- **An item the cheap model fails twice.** `hardgo-checked` (E008) gives w06 the gate it was blocked on, but one more try rescued item04 in every arm, so retry-heavier, advice and a plain retry tie. Bar: a workload where a plain retry fails at least half the time, checked before the other arms are paid for.
- **Decompose on red.** Split a failed item into smaller ones with a cheap diagnostic cycle instead of retrying it heavier, as loopctl does. Bar: w06 shows retry-heavier losing to it.
- **Non-Go workload.** Everything measured so far is Go. Routing on prose, config or frontend tickets is entirely unvalidated. Bar: a gate that can judge non-Go output objectively, which is the hard part.
- **Cache leverage as a cost lever.** The ledger already records `cache_read_tok`. Hypothesis: item ordering that keeps a warm prompt cache beats model choice on cost for long plans. Bar: a workload of 15+ items, since cache effects will not show at 5.
- **Pooled analysis instead of eyeballed ranges.** With k >= 10 per arm across several batches, a bootstrap CI on the metric delta would replace the "ranges overlap" judgement with a number. Bar: enough recorded runs in EXPERIMENTS.md to pool, which needs w03 and w04 first.

- **Cache creation is recorded for new rows.** After E007, ledger rows carry `cache_creation_tok` and `model_usage`; older rows decode both as zero, so they cannot answer cache questions.

## Dead ends, do not retry

- **`rubric-lower-tiebreak`** ("when two bands both fit, take the lower one"), tried 2026-07-30 at k=3: indistinguishable from the shipped rubric on route agreement (11.0/12, identical range), and it traded two fixed over-marks for a new under-mark, which is the wrong direction. The arm file stays in `arms/triage/` as a record; do not adopt it without new evidence.
- **`tinygo` as a routing workload.** Every arm ships 5/5 and the cheapest arm wins on cost, so it can judge neither the band table nor failure handling. Keep it as a smoke test that the walk mode works end to end; do not quote routing conclusions from it.
- **Defending the band table with loopctl's simulator.** Its capability ladder is an assumption real runs contradict, so it cannot settle calibration questions. It remains valid for what it was built for: loop-shape experiments at zero token cost.
