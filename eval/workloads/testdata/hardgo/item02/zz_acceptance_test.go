package item02

import "testing"

// The precedence chain and the build-metadata rule are straight from SemVer 2.0.0 section 11.
// The parts a cheap model tends to miss: beta.2 below beta.11 (numeric, not lexical), a numeric identifier ranking below an alphanumeric one, and more identifiers ranking higher.
func TestAcceptanceCompareChain(t *testing.T) {
	chain := []string{
		"1.0.0-alpha",
		"1.0.0-alpha.1",
		"1.0.0-alpha.beta",
		"1.0.0-beta",
		"1.0.0-beta.2",
		"1.0.0-beta.11",
		"1.0.0-rc.1",
		"1.0.0",
		"1.0.1",
		"1.1.0",
		"2.0.0",
	}
	for i := 0; i < len(chain); i++ {
		for j := 0; j < len(chain); j++ {
			want := 0
			switch {
			case i < j:
				want = -1
			case i > j:
				want = 1
			}
			got, err := Compare(chain[i], chain[j])
			if err != nil {
				t.Fatalf("Compare(%q, %q) errored: %v", chain[i], chain[j], err)
			}
			if got != want {
				t.Errorf("Compare(%q, %q) = %d, want %d", chain[i], chain[j], got, want)
			}
		}
	}
}

func TestAcceptanceCompareBuildMetadataAndErrors(t *testing.T) {
	// Build metadata never affects precedence.
	for _, pair := range [][2]string{
		{"1.0.0+build.1", "1.0.0"},
		{"1.0.0+build.1", "1.0.0+build.999"},
		{"1.0.0-beta+exp.sha.5114f85", "1.0.0-beta+zzz"},
	} {
		got, err := Compare(pair[0], pair[1])
		if err != nil {
			t.Fatalf("Compare(%q, %q) errored: %v", pair[0], pair[1], err)
		}
		if got != 0 {
			t.Errorf("Compare(%q, %q) = %d, want 0 (build metadata is ignored)", pair[0], pair[1], got)
		}
	}
	// Numeric identifiers compare numerically even when long.
	if got, err := Compare("1.0.0-1", "1.0.0-10"); err != nil || got != -1 {
		t.Errorf(`Compare("1.0.0-1","1.0.0-10") = %d, %v; want -1 (numeric, not lexical)`, got, err)
	}
	// A numeric identifier ranks below an alphanumeric one.
	if got, err := Compare("1.0.0-1", "1.0.0-alpha"); err != nil || got != -1 {
		t.Errorf(`Compare("1.0.0-1","1.0.0-alpha") = %d, %v; want -1`, got, err)
	}
	// Deliberately excludes leading-zero cases ("01.0.0"): that is validation trivia, and this item is meant to discriminate on precedence reasoning, not on how much of the spec was memorised.
	for _, bad := range []string{"", "1", "1.0", "1.0.0.0", "v1.0.0", "1.0.x", "not a version"} {
		if _, err := Compare(bad, "1.0.0"); err == nil {
			t.Errorf("Compare(%q, ...) must error", bad)
		}
	}
}
