# router work queue

- [ ] `t01` Fix the spelling of "behaviour" to "behavior" in the README's CLI paragraph.
- [ ] `t02` Change the default value of the -triage-model flag from "haiku" to "claude-haiku-4-5".
- [ ] `t03` Add a -version flag to cmd/router that prints the module version and exits 0.
- [ ] `t04` Extend KTok so 2500000 renders as "2.5M", with a table test covering the boundaries.
- [ ] `t05` Read an optional trailing "(owner: name)" annotation off a checklist line and expose it on the item struct.
- [ ] `t06` Add a package that reads a usage jsonl ledger and prints per-model cost totals, with tests.
- [ ] `t07` Rework the envelope parser so the raw-text fallback is shared with a new streaming variant, keeping the current tests green.
- [ ] `t08` Make the walker resume correctly when the plan file is rewritten between cycles: items may be renumbered, reordered or deleted while it runs.
- [ ] `t09` Implement the (needs: `id`) dependency gate for the CLI walk: skip items whose dependencies are unbuilt, and detect a dependency cycle and report it.
- [ ] `t10` Let several runners work the same plan at once without two of them taking the same item and without corrupting the ledger when both append to it.
- [ ] `t11` Tear down an in-flight claude cycle and its gate command cleanly on SIGINT, leaving no orphan processes and no half-written ledger line.
- [ ] `t12` Order tickets across workers so none starts an item whose dependencies are still in flight, picking the order that finishes the plan soonest.
