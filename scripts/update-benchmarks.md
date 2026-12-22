Refresh the benchmark priority table in REFERENCES.md. Run this in an interactive Claude session opened in the router repo (it needs WebFetch and Edit).

1. Fetch these coding-agent leaderboards and filter each to Claude/Anthropic models:
   - https://huggingface.co/spaces/taagarwa/coding-agent-leaderboard
   - https://www.swebench.com/
   - https://deepswe.datacurve.ai/
   Some are JavaScript-rendered — if a page won't yield its data, say so in the table's sources line; do NOT invent numbers.
2. Get current Claude model pricing (input / output $ per 1M tokens). Do NOT price from memory — use the `claude-api` skill if available, otherwise fetch the pricing/models pages under platform.claude.com.
3. In REFERENCES.md, replace ONLY the text between the two `benchmarks:auto` marker comments (`<!-- BEGIN benchmarks:auto ... -->` … `<!-- END benchmarks:auto -->`). Leave everything outside the markers byte-for-byte unchanged. Regenerate:
   - the `_Verified <today's date>. Sources: ..._` line, naming which leaderboards you actually read and anything you could not machine-read;
   - the table (keep the exact columns: `Model (pinned) | Price in/out ($/1M) | Benchmark | Route to | Use for`). List the current Claude coding models cheapest-first and map each to a router `[dN]` band (1 trivial .. 5 hard): a cheap-but-capable-enough model to the low bands, the top scorer to the hard band. Pin full model IDs (`claude-...`), not family aliases;
   - the one-line per-task-cost note if a leaderboard reports cost (e.g. a cheaper-per-token model that costs more per task because it takes more steps).
4. If a number can't be verified, write "unverified" or note the gap in the sources line rather than inventing it. Better no number than a wrong one.

Then show me `git diff -- REFERENCES.md` so I can review before committing. Do not commit.
