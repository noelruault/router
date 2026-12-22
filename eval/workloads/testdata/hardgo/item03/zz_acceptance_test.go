package item03

import (
	"slices"
	"testing"
)

// The rules a cheap model tends to get wrong: a doubled quote inside a quoted field, an empty field after a trailing comma, and refusing rather than guessing on malformed input.
func TestAcceptanceSplitLine(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want []string
	}{
		{"", []string{""}},
		{"a", []string{"a"}},
		{"a,b,c", []string{"a", "b", "c"}},
		{"a,,c", []string{"a", "", "c"}},
		{"a,b,", []string{"a", "b", ""}},
		{",a", []string{"", "a"}},
		{`"a,b",c`, []string{"a,b", "c"}},
		{`"a""b",c`, []string{`a"b`, "c"}},
		{`"",a`, []string{"", "a"}},
		{`"""",a`, []string{`"`, "a"}},
		{` a , b `, []string{" a ", " b "}}, // whitespace is never trimmed
		{`" a "`, []string{" a "}},
		{`"a
b"`, []string{"a\nb"}}, // a newline inside quotes is just a character
	} {
		got, err := SplitLine(tt.in)
		if err != nil {
			t.Errorf("SplitLine(%q) errored: %v", tt.in, err)
			continue
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("SplitLine(%q) = %#v, want %#v", tt.in, got, tt.want)
		}
	}
	for _, bad := range []string{
		`"unterminated`,
		`"a"b`,   // quoted and unquoted parts mixed in one field
		`a"b`,    // bare quote in an unquoted field
		`"a",b"`, // bare quote opening a field that never closes
	} {
		if got, err := SplitLine(bad); err == nil {
			t.Errorf("SplitLine(%q) = %#v, want an error", bad, got)
		}
	}
}
