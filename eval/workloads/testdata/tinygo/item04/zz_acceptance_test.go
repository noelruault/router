package item04

import "testing"

// Hidden acceptance test: copied in AFTER the walk finishes, so no cycle can see or edit it.
func TestAcceptanceMerge(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   [][2]int
		want [][2]int
	}{
		{"unsorted overlap", [][2]int{{5, 7}, {1, 3}, {2, 6}}, [][2]int{{1, 7}}},
		{"touching merges", [][2]int{{1, 2}, {2, 3}}, [][2]int{{1, 3}}},
		{"disjoint stays", [][2]int{{1, 2}, {4, 5}}, [][2]int{{1, 2}, {4, 5}}},
		{"containment", [][2]int{{1, 10}, {3, 4}}, [][2]int{{1, 10}}},
		{"degenerate point", [][2]int{{2, 2}, {2, 5}}, [][2]int{{2, 5}}},
		{"empty", [][2]int{}, [][2]int{}},
	} {
		in := make([][2]int, len(tt.in))
		copy(in, tt.in)
		got := Merge(in)
		if len(got) != len(tt.want) {
			t.Errorf("%s: Merge(%v) = %v, want %v", tt.name, tt.in, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("%s: Merge(%v) = %v, want %v", tt.name, tt.in, got, tt.want)
				break
			}
		}
		// The input slice must come back untouched.
		for i := range in {
			if in[i] != tt.in[i] {
				t.Errorf("%s: Merge mutated its input: %v, was %v", tt.name, in, tt.in)
				break
			}
		}
	}
}
