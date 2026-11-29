package events

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCommitSubject(t *testing.T) {
	for _, c := range []struct{ message, want string }{
		{"Raise memory limit", "Raise memory limit"},
		{"  Fix login  \n\nLonger body\nRelease-Id: x", "Fix login"},
		{"Windows line endings\r\n\r\nBody", "Windows line endings"},
		{"", ""},
		// A pull request's merge commit shows the pull request's title.
		{"Merge pull request #18 from spicyhek/feat/version-number\n\nVersion numbering and changelog",
			"Version numbering and changelog (#18)"},
		{"Merge pull request #7 from a/b\r\n\r\n  Title  \r\n\r\nDescription", "Title (#7)"},
		{"Merge pull request #7 from a/b", "Merge pull request #7 from a/b"},
		{"Merge branch 'main' into feat/x\n\nConflicts", "Merge branch 'main' into feat/x"},
	} {
		if got := CommitSubject(c.message); got != c.want {
			t.Errorf("CommitSubject(%q) = %q, want %q", c.message, got, c.want)
		}
	}

	long := CommitSubject(strings.Repeat("a", 199) + "é and more")
	if len(long) > maxSubject || !utf8.ValidString(long) || long != strings.Repeat("a", 199) {
		t.Errorf("long subject = %q (%d bytes)", long, len(long))
	}
}
