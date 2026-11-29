package events

import (
	"regexp"
	"strings"
)

// maxSubject caps a stored commit subject, in bytes.
const maxSubject = 200

// mergeSubject is the subject GitHub gives a pull request's merge commit. Its
// body starts with the pull request's title.
var mergeSubject = regexp.MustCompile(`^Merge pull request #(\d+) from \S+$`)

// CommitSubject returns the first line of a commit message, trimmed and capped
// at 200 bytes without splitting a UTF-8 character. For a GitHub merge commit
// it returns the pull request's title instead, as "<title> (#<number>)", the
// way GitHub writes a squash merge. The rest of the message is never stored.
func CommitSubject(message string) string {
	lines := strings.Split(strings.ReplaceAll(message, "\r\n", "\n"), "\n")
	subject := strings.TrimSpace(lines[0])
	if m := mergeSubject.FindStringSubmatch(subject); m != nil {
		for _, line := range lines[1:] {
			if title := strings.TrimSpace(line); title != "" {
				subject = title + " (#" + m[1] + ")"
				break
			}
		}
	}
	if len(subject) <= maxSubject {
		return subject
	}
	cut := maxSubject
	for cut > 0 && !utf8Start(subject[cut]) {
		cut--
	}
	return subject[:cut]
}

// utf8Start reports whether b begins a UTF-8 character.
func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
