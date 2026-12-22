package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsolatedWorkerGateSeesNoCredentials(t *testing.T) {
	for _, key := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR", "ROUTER_CLAUDE_OAUTH_TOKEN_FILE_DESCRIPTOR"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "must-not-survive")
			gate := fmt.Sprintf(`test -z "$%s" && test -n "$PATH"`, key)
			if _, err := runGate(config{dir: t.TempDir(), gate: gate, isolatedWorker: true}); err != nil {
				t.Fatalf("isolated gate: %v", err)
			}
			if _, err := runGate(config{dir: t.TempDir(), gate: gate}); err == nil {
				t.Fatal("foreground gate lost the user's environment")
			}
		})
	}
}

func TestUnwritableLedgerCountsSpendAndStopsTheWalk(t *testing.T) {
	for _, tc := range []struct {
		name               string
		noTriage, escalate bool
		advisors           []advisor
	}{
		{name: "item with an advisor", noTriage: true, advisors: []advisor{{"opus", ""}}},
		{name: "item", noTriage: true},
		{name: "item with escalation", noTriage: true, escalate: true},
		{name: "triage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			plan := filepath.Join(dir, "plan.md")
			if err := os.WriteFile(plan, []byte("- [ ] `A-1` first\n- [ ] `A-2` second\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			readOnly, err := os.Open(plan)
			if err != nil {
				t.Fatal(err)
			}
			defer readOnly.Close()

			cycles := 0
			previous := execClaude
			execClaude = func(string, []string) (string, error) {
				cycles++
				return `{"result":"done","total_cost_usd":0.25,"num_turns":1}`, nil
			}
			defer func() { execClaude = previous }()

			spent := 0.0
			cfg := config{file: plan, abs: plan, dir: dir, base: "plan.md", noTriage: tc.noTriage, escalate: tc.escalate, advisors: tc.advisors, isolatedWorker: true, ledgerFile: readOnly, ledgerSpent: &spent, ledgerErr: new(error)}
			var stdout, stderr strings.Builder
			if code := walk(cfg, &stdout, &stderr); code != 1 {
				t.Fatalf("exit = %d, want 1; stderr: %s", code, stderr.String())
			}
			if cycles != 1 {
				t.Fatalf("cycles = %d, want the walk to stop after the first", cycles)
			}
			if spent != 0.25 {
				t.Fatalf("spent = %v, want the unrecorded cycle counted", spent)
			}
			if !strings.Contains(stderr.String(), "usage ledger") {
				t.Fatalf("stderr does not name the ledger: %s", stderr.String())
			}
		})
	}
}
