package item01

import "testing"

// Hidden acceptance test: copied in AFTER the walk finishes, so no cycle can see or edit it.
func TestAcceptanceDouble(t *testing.T) {
	for _, tt := range []struct{ in, want int }{{3, 6}, {0, 0}, {-2, -4}, {1 << 20, 1 << 21}} {
		if got := Double(tt.in); got != tt.want {
			t.Errorf("Double(%d) = %d, want %d", tt.in, got, tt.want)
		}
	}
}
