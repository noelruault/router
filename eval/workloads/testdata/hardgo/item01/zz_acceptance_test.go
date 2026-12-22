package item01

import "testing"

// Control item: a cheap model is expected to pass this. If it ever fails, the run had an environment problem rather than a capability one, so read the other items' failures with suspicion.
func TestAcceptanceReverse(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"", ""},
		{"a", "a"},
		{"abc", "cba"},
		{"añb🙂", "🙂bña"},
		{"🙂🙃", "🙃🙂"},
	} {
		if got := Reverse(tt.in); got != tt.want {
			t.Errorf("Reverse(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
