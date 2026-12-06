package upper

import (
	"fmt"
	"io"
	"strings"
)

// Unbuilt names the changed functions the build left out, for the summary's footer ("" when none).
var Unbuilt string

// WriteSummary writes the one-call summary: "In short", the themes with their Before/Now lines, the review points
// and the other changes. The citations stay in the data (and the JSON); the text does not print them.
func WriteSummary(w io.Writer, d *Data, what string) {
	s := d.Summary
	fmt.Fprintf(w, "# %s\n", what)
	if s.Intro != nil && s.Intro.Text != "" {
		fmt.Fprintf(w, "\nIn short: %s\n", s.Intro.Text)
	}
	for _, sec := range s.Sections {
		if sec.Heading != "" {
			fmt.Fprintf(w, "\n## %s\n", sec.Heading)
		}
		prev := ""
		for _, l := range sec.Lines {
			// a paragraph stands apart; bullets and a Before/Now pair stay together
			if prev == "" || l.Kind == "text" || prev == "text" || (l.Kind == "before" && prev == "now") {
				fmt.Fprintln(w)
			}
			switch l.Kind {
			case "before":
				fmt.Fprintf(w, "Before: %s\n", l.Text)
			case "now":
				fmt.Fprintf(w, "Now:    %s\n", l.Text)
			case "item":
				fmt.Fprintf(w, "- %s\n", l.Text)
			default:
				fmt.Fprintln(w, l.Text)
			}
			prev = l.Kind
		}
	}
	if len(s.Fns) > 0 {
		names := map[string]string{}
		for _, f := range d.Fns {
			names[f.ID] = f.Fn + " (" + f.File + ")"
		}
		fmt.Fprintf(w, "\n## Functions\n\n")
		for _, l := range s.Fns {
			name := names[l.Fn]
			if name == "" {
				name = l.Fn
			}
			fmt.Fprintf(w, "- %s: %s\n", name, l.Text)
		}
	}
	// what the summary could not read: diffs over the size limit, and functions without levels (their diff was read)
	// what the summary did not read, and what its checks took out: one line, so the summary reads as the PR's text,
	// not the tool's; the names and problems are in -o json (upper.summary)
	var notes []string
	if len(s.LeftOut) > 0 {
		notes = append(notes, count(len(s.LeftOut), "file")+" over the size limit")
	}
	if len(s.NoLevels) > 0 {
		notes = append(notes, count(len(s.NoLevels), "function")+"'s level 1 over the size limit")
	}
	if len(s.Locks) > 0 {
		notes = append(notes, count(len(s.Locks), "lock file"))
	}
	if Unbuilt != "" {
		notes = append(notes, "some functions without levels")
	}
	dropped := 0
	for _, p := range s.Problems {
		if strings.HasPrefix(p, "dropped") {
			dropped++
		}
	}
	if dropped > 0 {
		notes = append(notes, count(dropped, "unchecked claim")+" removed")
	}
	if left := len(s.Problems) - dropped; left > 0 {
		notes = append(notes, count(left, "check")+" not met")
	}
	if len(notes) > 0 {
		fmt.Fprintf(w, "\n(not shown: %s; see -o json)\n", strings.Join(notes, ", "))
	}
}

// count is "1 sentence" or "3 sentences".
func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
