package app

import (
	"fmt"
	"io"
	"strings"

	"github.com/prehistoriq/strata/internal/inspect"
	"github.com/prehistoriq/strata/internal/lang"
)

// WriteParse writes a parsed file as text: each function, then its slots as level-3 lines with "…" for the phrase.
func WriteParse(w io.Writer, p *inspect.Parsed) {
	fmt.Fprintf(w, "%s (%s, %d lines): %d functions\n", p.Path, p.Language, p.Lines, len(p.Functions))
	for _, f := range p.Functions {
		fmt.Fprintf(w, "\n%s  lines %d-%d\n  %s\n", f.Fn.Name, f.Fn.S, f.Fn.E, f.Sig)
		for _, s := range f.Slots {
			who := "model"
			if s.Text != "" {
				who = "builder"
			}
			fmt.Fprintf(w, "  %-4s %-9s %-7s %-7s %s%s\n", s.ID, s.Kind, lines(s.S, s.E), who, strings.Repeat("  ", s.Depth), lang.Render(s))
		}
	}
	if p.Names != nil {
		b, r := 0, 0
		for _, x := range p.Names.Bindings {
			if p.In(x.Line) {
				b++
			}
		}
		for _, x := range p.Names.Refs {
			if p.In(x.Line) {
				r++
			}
		}
		fmt.Fprintf(w, "\nnames: %d bindings, %d uses (--output json lists them)\n", b, r)
	}
}

// WriteDiff writes the changed functions of a pair as text: where each is, its changed lines, and its spans.
func WriteDiff(w io.Writer, d *inspect.Diff) {
	fmt.Fprintf(w, "%s..%s: %d changed functions\n", d.Base[:12], d.Head[:12], len(d.Functions))
	for _, f := range d.Functions {
		where := ""
		if f.Base != nil {
			where += "base " + lines(f.Base.S, f.Base.E)
		}
		if f.Head != nil {
			if where != "" {
				where += " → "
			}
			where += "head " + lines(f.Head.S, f.Head.E)
		}
		fmt.Fprintf(w, "\n%s %s (%s, %d lines changed; %s)\n", f.File, f.Name, f.Status, f.Changed, where)
		if f.MovedFrom != "" {
			fmt.Fprintf(w, "  moved from %s\n", f.MovedFrom)
		}
		for _, n := range f.Deleted {
			fmt.Fprintf(w, "  - base %-4d %s\n", n, strings.TrimSpace(line(f.BaseLines, n)))
		}
		for _, n := range f.Added {
			was := ""
			if b, ok := f.P2B[n]; ok {
				was = fmt.Sprintf("  (pairs with base %d)", b)
			}
			fmt.Fprintf(w, "  + head %-4d %s%s\n", n, strings.TrimSpace(line(f.HeadLines, n)), was)
		}
		for _, s := range f.Spans.Base {
			fmt.Fprintf(w, "  span base %d: %s\n", s.N, strings.Join(s.Toks, " "))
		}
		for _, s := range f.Spans.Head {
			fmt.Fprintf(w, "  span head %d: %s\n", s.N, strings.Join(s.Toks, " "))
		}
	}
	for _, o := range d.Outside {
		fmt.Fprintf(w, "\nnot in a function: %s, %d lines", o.File, o.Lines)
	}
	for _, u := range d.Unsupported {
		fmt.Fprintf(w, "\nnot a supported language: %s, %d lines", u.File, u.Lines)
	}
	if len(d.Outside)+len(d.Unsupported) > 0 {
		fmt.Fprintln(w)
	}
}

func lines(s, e int) string {
	if e > s {
		return fmt.Sprintf("%d-%d", s, e)
	}
	return fmt.Sprint(s)
}

func line(ls []string, n int) string {
	if n >= 1 && n <= len(ls) {
		return ls[n-1]
	}
	return ""
}
