// Package engine builds the levels of one function and holds the rules every line must pass.
package engine

import (
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/levels"
)

// ---------- names: what a line may say (rule 2) and must say (rule 3) ----------

func set(words string) map[string]bool { return lang.Words(strings.Fields(words)...) }

var reIdent = regexp.MustCompile(`[A-Za-z_$][\w$]*`)

// Names is an ordered set of words.
type Names struct {
	List []string
	m    map[string]bool
}

// NewNames builds a set from words, first occurrence order.
func NewNames(xs []string) *Names {
	n := &Names{m: map[string]bool{}}
	for _, x := range xs {
		n.Add(x)
	}
	return n
}

// Add adds a word.
func (n *Names) Add(x string) {
	if n.m == nil {
		n.m = map[string]bool{}
	}
	if !n.m[x] {
		n.m[x] = true
		n.List = append(n.List, x)
	}
}

// Has reports whether the set holds x.
func (n *Names) Has(x string) bool { return n != nil && n.m[x] }

// CodeNames is the identifiers in code (comments and strings removed), 3+ characters, no keywords.
func CodeNames(x *lang.Lexicon, t string) *Names {
	var out []string
	code := x.Strip(t)
	if x.Interp != nil && strings.Contains(t, "${") {
		for _, m := range x.Interp.FindAllStringSubmatch(x.LineComments(t), -1) {
			code += "\n" + x.Strip(m[1]) // the code inside a template string is code
		}
	}
	for _, w := range reIdent.FindAllString(code, -1) {
		if js.Len(w) > 2 && !x.Keywords[w] {
			out = append(out, w)
		}
	}
	return NewNames(out)
}

// RawNames is every identifier-shaped word in the source, strings included.
func RawNames(t string) *Names { return NewNames(reIdent.FindAllString(t, -1)) }

var reHasW = regexp.MustCompile(`\w`)

// LiteralsOf is the short string literals in code (2..20 characters): values a reviewer would want to see.
func LiteralsOf(x *lang.Lexicon, t string) *Names {
	// (["'])([^"'\n]{2,20})\1 for the quotes " and ', scanned by hand (Go has no back-references)
	var out []string
	for i := 0; i < len(t); {
		q := t[i]
		if strings.IndexByte(x.Quotes, q) < 0 {
			i++
			continue
		}
		j := i + 1
		for j < len(t) && strings.IndexByte(x.Quotes, t[j]) < 0 && t[j] != '\n' {
			j++
		}
		n := js.Len(t[i+1 : j])
		if j < len(t) && t[j] == q && n >= 2 && n <= 20 {
			out = append(out, t[i+1:j])
			i = j + 1
			continue
		}
		i++
	}
	var keep []string
	for _, l := range out {
		if reHasW.MatchString(l) {
			keep = append(keep, l)
		}
	}
	return NewNames(keep)
}

var (
	reQuoted   = regexp.MustCompile(`"[^"]*"`)
	reTagName  = regexp.MustCompile(`</?([A-Za-z][\w.]*)`)
	reDotted   = regexp.MustCompile(`\b([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)+)`)
	reCallName = regexp.MustCompile(`\b([A-Za-z_$][\w$]*)\s*\(`)
	reWordTok  = regexp.MustCompile(`\b[\w$]+\b`)
	reCamel    = regexp.MustCompile(`[a-z][A-Z]`)
	reConst    = regexp.MustCompile(`^[A-Z][A-Z0-9_]{2,}$`)
)

// CodeLikeNames is the words in pseudocode that look like code: calls, a.b, camelCase, CONSTANTS, <Tags>.
func CodeLikeNames(x *lang.Lexicon, text string) []string {
	t := reQuoted.ReplaceAllString(text, " ")
	out := &Names{}
	for _, m := range reTagName.FindAllStringSubmatch(t, -1) {
		for _, x := range strings.Split(m[1], ".") {
			out.Add(x)
		}
	}
	for _, m := range reDotted.FindAllStringSubmatch(t, -1) {
		for _, x := range strings.Split(m[1], ".") {
			if js.Len(x) > 2 {
				out.Add(x)
			}
		}
	}
	for _, m := range reCallName.FindAllStringSubmatch(t, -1) {
		out.Add(m[1])
	}
	for _, w := range reWordTok.FindAllString(t, -1) {
		if reCamel.MatchString(w) || reConst.MatchString(w) || strings.Contains(js.Slice(w, 1, -1), "_") {
			out.Add(w)
		}
	}
	var res []string
	for _, w := range out.List {
		if js.Len(w) > 2 && !x.Keywords[w] && !x.Builtins[w] {
			res = append(res, w)
		}
	}
	return res
}

// Other is the other side of a line's hunk: its names, literals and text (rule 3's scope).
type Other struct {
	Names, Lits *Names
	Text        string
}

// Ctx is what the rules know about one side of a function.
type Ctx struct {
	Lex        *lang.Lexicon // the side's language
	Tag        string        // "base" or "head"
	Changed    map[int]bool
	OtherNames *Names
	OtherLits  *Names
	OtherText  string
	FnNames    *Names
	FileNames  *Names
	HunkOther  func(n int) *Other // nil: compare with the whole other function
	Spans      []Span
	OtherSpans []Span
	Slots      []*lang.Slot // the side's level 3, for a language whose returns it knows (Lexicon.TreeReturns)
}

func lineAt(lines []string, n int) string {
	if n >= 1 && n <= len(lines) {
		return lines[n-1]
	}
	return ""
}

var modRes sync.Map // modifier → its regular expression

func hasModifier(code, m string) bool {
	re, ok := modRes.Load(m)
	if !ok {
		re, _ = modRes.LoadOrStore(m, regexp.MustCompile(`\b`+m+`\b`))
	}
	return re.(*regexp.Regexp).MatchString(code)
}

// ChangedTokens is the names, modifiers and short literals added (or removed) on changed lines in [s, e]: tokens
// the other side of the same hunk does not have, most frequent first.
func ChangedTokens(ctx *Ctx, lines []string, s, e int) []string {
	type kc struct {
		k string
		c int
	}
	var order []string
	count := map[string]int{}
	bump := func(k string) {
		if _, ok := count[k]; !ok {
			order = append(order, k)
		}
		count[k]++
	}
	for n := s; n <= e; n++ {
		if !ctx.Changed[n] {
			continue
		}
		t := lineAt(lines, n)
		var other *Other
		if ctx.HunkOther != nil {
			other = ctx.HunkOther(n)
		}
		otherNames, otherLits, otherText := ctx.OtherNames, ctx.OtherLits, ctx.OtherText
		if other != nil {
			otherNames, otherLits, otherText = other.Names, other.Lits, other.Text
		}
		for _, x := range CodeNames(ctx.Lex, t).List {
			if !otherNames.Has(x) && !ctx.Lex.Builtins[x] {
				bump(x)
			}
		}
		for _, x := range LiteralsOf(ctx.Lex, t).List {
			if !otherLits.Has(x) {
				bump(`"` + x + `"`)
			}
		}
		st, so := ctx.Lex.Strip(t), ctx.Lex.Strip(otherText)
		for _, m := range ctx.Lex.Modifiers {
			if hasModifier(st, m) && !hasModifier(so, m) {
				bump(m)
			}
		}
	}
	var list []kc
	for _, k := range order {
		if strings.HasPrefix(k, `"`) {
			if _, ok := count[k[1:len(k)-1]]; ok {
				continue
			}
		}
		list = append(list, kc{k, count[k]})
	}
	sort.SliceStable(list, func(a, b int) bool { return list[a].c > list[b].c })
	out := make([]string, len(list))
	for i, x := range list {
		out[i] = x.k
	}
	return out
}

// Rule3Other is rule 3's scope: which code a changed line is compared with to find what it added or removed.
// fn: the whole other function (nil is returned). hunk: the other side of the line's own hunk. moved: that, plus
// every changed line of the other side, so code that only moved between hunks does not count.
func Rule3Other(x *lang.Lexicon, mode string, hunks []levels.Hunk, text func(side string, a, n int) string, side string, rng map[string][2]int) func(n int) *Other {
	if mode == "fn" || hunks == nil {
		return nil
	}
	other := "head"
	if side == "head" {
		other = "base"
	}
	at := func(h levels.Hunk, sd string) (int, int) {
		if sd == "head" {
			return h.Ns, h.Nc
		}
		return h.Os, h.Oc
	}
	inFn := func(h levels.Hunk, sd string) bool {
		a, n := at(h, sd)
		return n > 0 && a <= rng[sd][1] && a+n-1 >= rng[sd][0]
	}
	moved := ""
	if mode == "moved" {
		var parts []string
		for _, h := range hunks {
			if inFn(h, other) {
				a, n := at(h, other)
				parts = append(parts, text(other, a, n))
			}
		}
		moved = strings.Join(parts, "\n")
	}
	return func(n int) *Other {
		var h *levels.Hunk
		for i := range hunks {
			a, c := at(hunks[i], side)
			if c > 0 && n >= a && n < a+c {
				h = &hunks[i]
				break
			}
		}
		if h == nil {
			return nil
		}
		a, c := at(*h, other)
		t := ""
		if c > 0 {
			t = text(other, a, c)
		}
		all := t
		if moved != "" {
			all = t + "\n" + moved
		}
		return &Other{Names: CodeNames(x, all), Lits: LiteralsOf(x, all), Text: t}
	}
}
