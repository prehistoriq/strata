// Package view shows builds as text, for the terminal.
package view

import (
	"fmt"
	"io"
	"strings"

	"github.com/prehistoriq/strata/internal/diff"
	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/levels"
)

// DeltaNote is the note on a "•" line: what changed under it, "+x" new and "−y" gone, or "moved: code" when the code is
// the same and only its place or its block is another.
func DeltaNote(b, h *levels.Line) string {
	var out []string
	var hd []string
	if h != nil {
		hd = h.Delta
	}
	for _, t := range hd {
		out = append(out, "+"+t)
	}
	if b != nil {
		for _, t := range b.Delta {
			if !js.Contains(hd, t) {
				out = append(out, "−"+t)
			}
		}
	}
	if len(out) == 0 && b != nil && h != nil && h.DeltaCode != "" && h.DeltaCode == b.DeltaCode {
		if strings.HasSuffix(h.DeltaCode, "…") {
			return h.DeltaCode // moved, or changed after the part that is shown
		}
		return "moved: " + h.DeltaCode // the same code, at another place or in another block
	}
	if len(out) == 0 && h != nil && h.DeltaCode != "" {
		out = append(out, "+ "+h.DeltaCode)
	}
	if len(out) == 0 && b != nil && b.DeltaCode != "" {
		out = append(out, "− "+b.DeltaCode)
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return strings.Join(out, ", ")
}

// Colors for a terminal; zero values write plain text.
type Colors struct{ Del, Add, Mod, Faint, Bold, Reset string }

// ANSI is the terminal palette.
var ANSI = Colors{Del: "\x1b[31m", Add: "\x1b[32m", Mod: "\x1b[33m", Faint: "\x1b[2m", Bold: "\x1b[1m", Reset: "\x1b[0m"}

// Legend explains the marks.
const Legend = `Marks: "~−"/"~+" a changed line, old then new; "+" new; "−" removed; "•" same text, code under it changed ([...] says what); "≡" same code, regrouped.`

// Title is a function's heading.
func Title(d *levels.Data) string {
	t := d.Fn + " (" + d.File
	if d.PR != "" {
		t += ", PR #" + string(d.PR)
	}
	t += ")"
	if d.Status != "" {
		t += " — " + d.Status
	}
	return t
}

func pad(indent int) string { return strings.Repeat("  ", indent+1) }

// Level writes one level of one function as a diff: each line with its mark.
func Level(w io.Writer, d *levels.Data, k int, c Colors) {
	fmt.Fprintf(w, "%s### %s%s\n", c.Bold, Title(d), c.Reset)
	switch {
	case d.Status == "new":
		fmt.Fprintf(w, "%s+  %s:%s\n", c.Add, d.Head.Sig, c.Reset)
	case d.Status == "deleted":
		fmt.Fprintf(w, "%s−  %s:%s\n", c.Del, d.Base.Sig, c.Reset)
	case d.Base.Sig == d.Head.Sig:
		fmt.Fprintf(w, "   %s:\n", d.Head.Sig)
	default:
		fmt.Fprintf(w, "%s~− %s:%s\n%s~+ %s:%s\n", c.Del, d.Base.Sig, c.Reset, c.Mod, d.Head.Sig, c.Reset)
	}
	if d.MovedFrom != "" {
		fmt.Fprintf(w, "   %s# moved from %s%s\n", c.Faint, d.MovedFrom, c.Reset)
	}
	if k < 3 {
		for _, f := range d.Fallbacks {
			if (k == 1 && strings.Contains(f, "P2")) || (k == 2 && strings.Contains(f, "P3")) {
				fmt.Fprintf(w, "   %s# this level could not be compressed; it shows the level below%s\n", c.Faint, c.Reset)
				break
			}
		}
	}
	line := func(mark, col string, l *levels.Line, note string) {
		n := ""
		if note != "" {
			n = c.Faint + "  [" + note + "]" + c.Reset
		}
		fmt.Fprintf(w, "%s%s %s%s%s%s\n", col, mark, pad(l.Indent), l.Text, c.Reset, n)
	}
	for _, e := range diff.Diff(d.Base.Levels[k], d.Head.Levels[k], false, d.Below(), diff.CorrFrom(d)) {
		switch {
		case e.Op == diff.Changed && e.IsGroup():
			// in a group, a line whose own code did not change is context ("≡"), not part of the change
			for _, r := range diff.GroupRows(e) {
				l := r.H
				if l == nil {
					l = r.B
				}
				switch r.Mark {
				case "−":
					line("~−", c.Del, l, "")
				case "+":
					line("~+", c.Mod, l, "")
				case "≡":
					line("≡ ", c.Faint, l, "")
				case "•":
					line("• ", c.Mod, l, DeltaNote(r.B, r.H))
				}
			}
		case e.Op == diff.Changed:
			line("~−", c.Del, e.B, "")
			line("~+", c.Mod, e.H, "")
		case e.Op == diff.Regroup && e.IsGroup():
			for _, h := range e.Hs {
				line("≡ ", c.Faint, h, "")
			}
		default:
			l := e.H
			if l == nil {
				l = e.B
			}
			switch e.Op {
			case diff.New:
				line("+ ", c.Add, l, "")
			case diff.Removed:
				line("− ", c.Del, l, "")
			case diff.Below:
				line("• ", c.Mod, l, DeltaNote(e.B, e.H))
			case diff.Regroup:
				line("≡ ", c.Faint, l, "")
			default:
				line("  ", "", l, "")
			}
		}
	}
}

// Code writes the real diff of a function's code: unified, from the two code ranges.
func Code(w io.Writer, d *levels.Data, c Colors) {
	code := func(s *levels.Side) []string {
		if s == nil || s.E == 0 {
			return nil
		}
		return s.Code[max(s.S-1, 0):min(s.E, len(s.Code))]
	}
	B, H := code(d.Base), code(d.Head)
	added, deleted := map[int]bool{}, map[int]bool{}
	for _, n := range d.Added {
		added[n] = true
	}
	for _, n := range d.Deleted {
		deleted[n] = true
	}
	// the same but for white space, unless the indentation is the change (Python)
	same := func(i, j int) bool {
		return js.Trim(B[i]) == js.Trim(H[j]) && (B[i] == H[j] || !added[d.Head.S+j] || !deleted[d.Base.S+i])
	}
	dp := make([][]int32, len(B)+1)
	for i := range dp {
		dp[i] = make([]int32, len(H)+1)
	}
	for i := len(B) - 1; i >= 0; i-- {
		for j := len(H) - 1; j >= 0; j-- {
			if same(i, j) {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	fmt.Fprintf(w, "%s### %s%s\n", c.Bold, Title(d), c.Reset)
	i, j := 0, 0
	for i < len(B) || j < len(H) {
		switch {
		case i < len(B) && j < len(H) && same(i, j):
			fmt.Fprintf(w, " %s\n", H[j])
			i++
			j++
		case j < len(H) && (i == len(B) || dp[i][j+1] >= dp[i+1][j]):
			fmt.Fprintf(w, "%s+%s%s\n", c.Add, H[j], c.Reset)
			j++
		default:
			fmt.Fprintf(w, "%s-%s%s\n", c.Del, B[i], c.Reset)
			i++
		}
	}
}
