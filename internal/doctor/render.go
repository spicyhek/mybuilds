package doctor

import (
	"fmt"
	"io"
	"strings"
)

var labels = map[Status]string{OK: "ok", Warn: "warn", Fail: "FAIL", Skip: "skip"}

// Render writes the report as text: a section per service, a line per
// check, and each hint under its check.
func Render(w io.Writer, r Report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "mybuilds %s", r.Version)
	if r.ReleaseID != "" && r.ReleaseID != "unknown" {
		fmt.Fprintf(&b, " (%s)", r.ReleaseID)
	}
	fmt.Fprintf(&b, ", checked %s\n", r.CheckedAt.UTC().Format("2006-01-02 15:04 UTC"))

	for _, s := range r.Sections {
		width := 0
		for _, c := range s.Checks {
			width = max(width, len(c.Name))
		}
		fmt.Fprintf(&b, "\n%s\n", s.Title)
		for _, c := range s.Checks {
			fmt.Fprintf(&b, "  %-4s  %-*s  %s\n", labels[c.Status], width, c.Name, c.Detail)
			if c.Hint != "" && c.Status != OK {
				for _, line := range wrap(c.Hint, 72) {
					fmt.Fprintf(&b, "  %-4s  %-*s  %s\n", "", width, "", line)
				}
			}
		}
	}
	fmt.Fprintf(&b, "\n%s, %s, %s\n", plural(r.OK, "check")+" ok", plural(r.Warnings, "warning"), plural(r.Failures, "failure"))
	_, err := io.WriteString(w, b.String())
	return err
}

// wrap breaks text into lines of at most width runes, at spaces, prefixing
// the first with an arrow.
func wrap(text string, width int) []string {
	var lines []string
	line := "→"
	for _, word := range strings.Fields(text) {
		if len([]rune(line))+1+len([]rune(word)) > width && line != "→" {
			lines = append(lines, line)
			line = " "
		}
		line += " " + word
	}
	return append(lines, line)
}
