package item02

import "testing"

// Hidden acceptance test: copied in AFTER the walk finishes, so no cycle can see or edit it.
func TestAcceptanceParseKV(t *testing.T) {
	got, err := ParseKV("a=1, b = 2 ,c=3")
	if err != nil {
		t.Fatalf("ParseKV: %v", err)
	}
	for k, want := range map[string]string{"a": "1", "b": "2", "c": "3"} {
		if got[k] != want {
			t.Errorf("key %q = %q, want %q (whitespace must be trimmed)", k, got[k], want)
		}
	}
	// Empty input is an empty non-nil map, not an error.
	empty, err := ParseKV("")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf(`ParseKV("") = %v, %v; want empty non-nil map, no error`, empty, err)
	}
	// Last value wins on a duplicate key.
	dup, err := ParseKV("k=1,k=2")
	if err != nil || dup["k"] != "2" {
		t.Errorf(`ParseKV("k=1,k=2")["k"] = %q (err %v), want "2"`, dup["k"], err)
	}
	// A segment with no '=' is an error.
	if _, err := ParseKV("a=1,oops"); err == nil {
		t.Error(`ParseKV("a=1,oops") must return an error`)
	}
}
