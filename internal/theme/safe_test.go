package theme

import "testing"

func TestSafe(t *testing.T) {
	for in, want := range map[string]string{
		"notes.txt":              "notes.txt",
		"заметки · 日記":           "заметки · 日記",
		"a\nb\tc\rd":             "a?b?c?d",
		"\x1b]52;c;ZXZpbA==\x07": "?]52;c;ZXZpbA==?",
		"\u009b31mred":           "?31mred",
		"bad\xff\xfebytes":       "bad??bytes",
		"":                       "",
	} {
		if got := Safe(in); got != want {
			t.Errorf("Safe(%q) = %q, want %q", in, got, want)
		}
	}
}
