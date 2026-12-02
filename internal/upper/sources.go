package upper

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/langs"
	"github.com/prehistoriq/strata/internal/levels"
)

var (
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reBlankRuns   = regexp.MustCompile(`\n{3,}`)
)

// Commit is one commit of the change.
type Commit struct {
	Sha     string
	Message string
}

// cleanBody drops HTML comments (PR templates) and long runs of blank lines.
func cleanBody(s string) string {
	s = reHTMLComment.ReplaceAllString(strings.ReplaceAll(s, "\r\n", "\n"), "")
	s = reBlankRuns.ReplaceAllString(s, "\n\n")
	s = strings.TrimSpace(s)
	if len(s) > 4000 {
		s = s[:4000]
	}
	return s
}

// DocComment is the comment block right above a function's first line (doc comment or line comments), as text.
func DocComment(x *lang.Lexicon, s *levels.Side) string {
	if x == nil || s == nil || s.E == 0 || s.S < 2 {
		return ""
	}
	var block []string
	for n := s.S - 1; n >= 1 && n <= len(s.Code); n-- {
		l := s.Code[n-1]
		if js.Trim(l) == "" || !x.IsComment(l) {
			// decorators and export lines sit between a comment and the function in some code; stop at anything else
			if t := js.Trim(l); strings.HasPrefix(t, "@") {
				continue
			}
			break
		}
		block = append([]string{l}, block...)
	}
	var out []string
	for _, l := range block {
		if t := x.CommentText(l); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

// Sources lists where the authors state their intent: the PR title and description, the commit messages (when they
// say more than the title), and the doc comments of built functions that the change added or edited.
func Sources(title, body string, commits []Commit, funcs []*levels.Data) []Source {
	var out []Source
	add := func(name, text, fn string) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		for _, s := range out {
			if js.Norm(s.Text) == js.Norm(text) {
				return
			}
		}
		out = append(out, Source{ID: fmt.Sprintf("S%d", len(out)+1), Name: name, Text: text, Fn: fn})
	}
	add("PR title", title, "")
	add("PR description", cleanBody(body), "")
	for i, c := range commits {
		if i >= 20 {
			break
		}
		msg := strings.TrimSpace(c.Message)
		if js.Norm(msg) == js.Norm(title) {
			continue
		}
		add("commit "+c.Sha[:min(7, len(c.Sha))], msg, "")
	}
	for _, d := range funcs {
		// a deleted function has its old path, which may have no language (old.es6, renamed to old.js)
		var x *lang.Lexicon
		if l := langs.For(d.File); l != nil {
			x = l.Lexicon()
		}
		// comments the change added inside the function, one source per run of comment lines
		if x != nil && d.Head != nil && d.Head.E > 0 {
			added := map[int]bool{}
			for _, n := range d.Added {
				added[n] = true
			}
			var run []string
			flush := func() {
				if len(run) > 0 {
					add("comment added in "+d.Fn, strings.Join(run, "\n"), d.File+"\x00"+d.Fn)
					run = nil
				}
			}
			for n := d.Head.S; n <= d.Head.E && n <= len(d.Head.Code); n++ {
				l := d.Head.Code[n-1]
				if added[n] && x.IsComment(l) {
					if t := x.CommentText(l); t != "" {
						run = append(run, t)
					}
					continue
				}
				flush()
			}
			flush()
		}
		h, b := DocComment(x, d.Head), DocComment(x, d.Base)
		if h == "" || js.Norm(h) == js.Norm(b) {
			continue
		}
		what := "changed in this PR"
		if b == "" {
			what = "added in this PR"
		}
		add(fmt.Sprintf("doc comment of %s, %s", d.Fn, what), h, d.File+"\x00"+d.Fn)
	}
	return out
}
