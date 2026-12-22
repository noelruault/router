package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestSettle(t *testing.T) {
	tests := []struct {
		name   string
		before string
		after  string // what the cycle left
		passed bool
		want   string
	}{
		{
			name:   "passed, cycle left the plan alone",
			before: "# plan\n- [x] `Z` done\n- [ ] `A` one\n- [ ] `B` two\n",
			after:  "# plan\n- [x] `Z` done\n- [ ] `A` one\n- [ ] `B` two\n",
			passed: true,
			want:   "# plan\n- [x] `Z` done\n- [x] `A` one\n- [ ] `B` two\n",
		},
		{
			name:   "identical items, both ticked by the cycle",
			before: "- [ ] run tests\n- [ ] run tests\n",
			after:  "- [x] run tests\n- [x] run tests\n",
			passed: true,
			want:   "- [x] run tests\n- [ ] run tests\n",
		},
		{
			name:   "identical items, first ticked by the cycle",
			before: "- [ ] run tests\n- [ ] run tests\n",
			after:  "- [x] run tests\n- [ ] run tests\n",
			passed: true,
			want:   "- [x] run tests\n- [ ] run tests\n",
		},
		{
			name:   "same text ticked later in the plan keeps the order",
			before: "- [ ] run tests\n- [ ] deploy\n- [x] run tests\n",
			after:  "- [x] run tests\n- [ ] deploy\n- [x] run tests\n",
			want:   "- [ ] run tests\n- [ ] deploy\n- [x] run tests\n",
		},
		{
			name:   "failed, no id, reworded and ticked",
			before: "- [ ] write the parser\n- [ ] deploy\n",
			after:  "- [x] looked around\n- [x] write the parser (done)\n- [ ] deploy\n",
			want:   "- [x] looked around\n- [ ] write the parser (done)\n- [ ] deploy\n",
		},
		{
			name:   "passed, reworded without a tick",
			before: "- [ ] write the parser\n- [ ] deploy\n",
			after:  "- [ ] write the parser (see `parse.go`)\n- [ ] deploy\n",
			passed: true,
			want:   "- [x] write the parser (see `parse.go`)\n- [ ] deploy\n",
		},
		{
			name:   "passed, rewording mentions another item's id",
			before: "- [ ] write the parser\n- [ ] test `parse.go`\n",
			after:  "- [x] write the parser (see `parse.go`)\n- [ ] test `parse.go`\n",
			passed: true,
			want:   "- [x] write the parser (see `parse.go`)\n- [ ] test `parse.go`\n",
		},
		{
			name:   "finished line reworded stays finished",
			before: "- [x] Add `parse`\n- [ ] `B` two\n- [ ] Test `parse`\n",
			after:  "- [x] Add `parse` (see x.go)\n- [ ] `B` two\n- [ ] Test `parse`\n",
			want:   "- [x] Add `parse` (see x.go)\n- [ ] `B` two\n- [ ] Test `parse`\n",
		},
		{
			name:   "failed, a ticked note with the item's id is a note",
			before: "- [ ] `A` one\n- [ ] `B` two\n",
			after:  "- [ ] `A` one\n- [x] `A` step 1\n- [ ] `B` two\n",
			want:   "- [ ] `A` one\n- [x] `A` step 1\n- [ ] `B` two\n",
		},
		{
			name:   "passed, another item with the same id reworded and ticked",
			before: "- [ ] `A` one\n- [ ] `A` two\n",
			after:  "- [x] `A` one\n- [x] `A` two (done)\n",
			passed: true,
			want:   "- [x] `A` one\n- [ ] `A` two (done)\n",
		},
		{
			name:   "failed, item moved to a done section",
			before: "- [ ] `A` one\n- [ ] `B` two\n",
			after:  "- [ ] `B` two\n## Done\n- [x] `A` one\n",
			want:   "- [ ] `B` two\n## Done\n- [ ] `A` one\n",
		},
		{
			name:   "passed, item deleted by its cycle",
			before: "- [ ] fix `a.go`\n- [ ] test `a.go`\n",
			after:  "- [ ] test `a.go`\n",
			passed: true,
			want:   "- [ ] test `a.go`\n",
		},
		{
			name:   "failed, only the checkbox changes in an indented CRLF star item",
			before: "  * [ ] `A` keep [x] here\r\nprose\r\n",
			after:  "  * [X] `A` keep [x] here\r\nprose\r\n",
			want:   "  * [ ] `A` keep [x] here\r\nprose\r\n",
		},
		{
			name:   "failed, item moved to a done section and reworded",
			before: "- [ ] `A` one\n- [ ] `B` two\n",
			after:  "- [ ] `B` two\n## Done\n- [x] `A` one (commit abc)\n",
			want:   "- [ ] `B` two\n## Done\n- [ ] `A` one (commit abc)\n",
		},
		{
			name:   "failed, another id now comes first in the line",
			before: "- [ ] fix `a.go`\n",
			after:  "- [x] in `b.go`, fix `a.go`\n",
			want:   "- [ ] in `b.go`, fix `a.go`\n",
		},
		{
			name:   "passed, item replaced by a follow-up nobody ran",
			before: "- [ ] `A` one\n",
			after:  "- [ ] handle empty input\n",
			passed: true,
			want:   "- [ ] handle empty input\n",
		},
		{
			name:   "passed, status written in front of the text",
			before: "- [ ] write the parser\n",
			after:  "- [ ] DONE: write the parser\n",
			passed: true,
			want:   "- [x] DONE: write the parser\n",
		},
		{
			name:   "failed, an older finished line was cleaned up",
			before: "- [x] setup\n- [ ] write the parser\n",
			after:  "- [x] write the parser (done)\n",
			want:   "- [ ] write the parser (done)\n",
		},
		{
			name:   "passed, two neighbours reworded at once",
			before: "- [ ] write the parser\n- [ ] test `parse.go`\n",
			after:  "- [x] write the parser (see `parse.go`)\n- [ ] add tests for `parse.go`\n",
			passed: true,
			want:   "- [x] write the parser (see `parse.go`)\n- [ ] add tests for `parse.go`\n",
		},
		{
			name:   "markers added by triage, boxes ticked by mistake",
			before: "- [ ] one\n- [ ] two\n- [ ] `C` three\n",
			after:  "- [x] [d1] one\n- [ ] [d2] two\n- [x] `C` [d3] three\n",
			want:   "- [ ] [d1] one\n- [ ] [d2] two\n- [ ] `C` [d3] three\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := writePlan(t, tt.after)
			if err := settle(p, tt.before, tt.passed); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestRetryTicksALineTheFirstTryReworded: losing track of the line would run and bill the finished item again.
func TestRetryTicksALineTheFirstTryReworded(t *testing.T) {
	p := writePlan(t, "- [ ] `A` first\n- [ ] `B` second\n")
	cycles := 0
	fakeExec(t, func(string, []string) (string, error) {
		cycles++
		if cycles == 1 {
			reworded := "- [x] `A` first (tried X)\n- [ ] `B` second\n"
			if err := os.WriteFile(p, []byte(reworded), 0o644); err != nil {
				t.Fatal(err)
			}
			return errEnvelope("exploded"), nil
		}
		return envelope(0.01, 1, 1, 1, 0), nil
	})
	var out, errb bytes.Buffer
	if code := run([]string{"run", p, "-no-triage", "-max", "1", "-escalate"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, errb.String())
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if want := "- [x] `A` first (tried X)\n- [ ] `B` second\n"; string(got) != want || cycles != 2 {
		t.Errorf("after %d cycles:\n%s\nwant 2 cycles and:\n%s", cycles, got, want)
	}
}

// TestMissingPlanStopsBeforeARetry: with the plan gone nothing can be ticked, so a retry would be paid for in vain.
func TestMissingPlanStopsBeforeARetry(t *testing.T) {
	p := writePlan(t, "- [ ] `A` first\n")
	cycles := 0
	fakeExec(t, func(string, []string) (string, error) {
		cycles++
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		return errEnvelope("exploded"), nil
	})
	var out, errb bytes.Buffer
	if code := run([]string{"run", p, "-no-triage", "-escalate"}, &out, &errb); code != 1 || cycles != 1 {
		t.Errorf("exit %d after %d cycles, want 1 after 1; stderr: %s", code, cycles, errb.String())
	}
	if !strings.Contains(errb.String(), "FAIL A") {
		t.Errorf("no failure reported: %s", errb.String())
	}
}
