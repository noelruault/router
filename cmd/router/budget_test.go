package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const twoItems = "- [ ] `A` [d1] a\n- [ ] `B` [d1] b\n"

func TestBudgetStopsWhenSpendingCannotBeCounted(t *testing.T) {
	missingDir := func(t *testing.T) string { return filepath.Join(t.TempDir(), "gone", "u.jsonl") }
	directory := func(t *testing.T) string { return t.TempDir() }
	fresh := func(t *testing.T) string { return filepath.Join(t.TempDir(), "u.jsonl") }
	billed := envelope(0.25, 1, 10, 10, 0)

	for _, tc := range []struct {
		name, plan, out string
		ledger          func(*testing.T) string
		flags           []string
		wantCode, calls int
	}{
		{"unwritable ledger", twoItems, billed, missingDir, []string{"-budget-usd", "5"}, 1, 1},
		{"unwritable ledger, triage", "- [ ] `A` a\n", billed, missingDir, []string{"-budget-usd", "5"}, 1, 1},
		{"unreadable ledger", twoItems, billed, directory, []string{"-budget-usd", "5"}, 1, 0},
		{"no envelope", twoItems, "done", fresh, []string{"-budget-usd", "5"}, 1, 1},
		{"no envelope, escalate", twoItems, "done", fresh, []string{"-budget-usd", "5", "-escalate", "-effort", "low"}, 1, 1},
		{"no envelope, triage", "- [ ] `A` a\n", "done", fresh, []string{"-budget-usd", "5"}, 1, 1},
		{"ledger does not exist yet", twoItems, billed, fresh, []string{"-budget-usd", "5"}, 0, 2},
		{"no budget, unwritable ledger", twoItems, billed, missingDir, nil, 0, 2},
		{"no budget, unreadable ledger", twoItems, billed, directory, nil, 0, 2},
		{"no budget, no envelope", twoItems, "done", fresh, nil, 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			fakeExec(t, func(string, []string) (string, error) {
				calls++
				return tc.out, nil
			})
			ledger := tc.ledger(t)
			var out, errb bytes.Buffer
			code := run(append([]string{"run", writePlan(t, tc.plan), "-ledger", ledger}, tc.flags...), &out, &errb)
			if code != tc.wantCode || calls != tc.calls {
				t.Fatalf("exit %d after %d cycles, want %d after %d; stdout: %s stderr: %s", code, calls, tc.wantCode, tc.calls, out.String(), errb.String())
			}
			if data, err := os.ReadFile(ledger); err == nil && strings.Contains(string(data), "escalated") {
				t.Fatalf("ledger claims a retry that never ran: %s", data)
			}
		})
	}
}
