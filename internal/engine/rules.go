package engine

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/diff"
	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/levels"
)

type Line = levels.Line

func quoteAll(xs []string) string {
	var q []string
	for _, x := range xs {
		q = append(q, `"`+x+`"`)
	}
	return strings.Join(q, ", ")
}

// Mentions reports the token in the text, ignoring case (a short literal without its quotes).
func Mentions(text, tok string) bool {
	tok = strings.TrimSuffix(strings.TrimPrefix(tok, `"`), `"`)
	return strings.Contains(strings.ToLower(text), strings.ToLower(tok))
}

var (
	reFromNow  = regexp.MustCompile(`(?i)\bfrom now\b`)
	reCompare  = regexp.MustCompile(`(?i)\b(without|instead|anymore|no longer|previously|formerly|used to|was|were|now|new)\b`)
	reNoTag    = regexp.MustCompile(`\bno\s+<?([a-z][\w-]*)>?`)
	reReturnSt = regexp.MustCompile(`^\s*return\b`)
	reIfWord   = regexp.MustCompile(`\bif\b`)
)

func lastPart(x string) string {
	p := strings.Split(x, ".")
	return p[len(p)-1]
}

// OwnSide is the problems with what one line says about its own side: words that compare with the other version,
// a "no <tag>" for a tag the code has, a "return" over code that does not return, an "x = …" whose x is not
// assigned, and a call or an object key the code under the line does not have.
func OwnSide(ctx *Ctx, text string, lines []string, s, e int) []string {
	x := ctx.Lex
	var problems []string
	under := slice(lines, s, e)
	code := strings.Join(under, "\n")
	has := func(w string) bool { return js.HasWord(code, w) }
	words := x.DropCode(reFromNow.ReplaceAllString(text, ""), code)
	if m := reCompare.FindStringSubmatch(words); m != nil {
		problems = append(problems, fmt.Sprintf(`says "%s", which compares with the other version; describe only this code as it is`, m[1]))
	}
	for _, m := range reNoTag.FindAllStringSubmatch(text, -1) {
		if strings.Contains(code, "<"+m[1]) {
			problems = append(problems, fmt.Sprintf(`says "no %s", but the code under it has <%s>`, m[1], m[1]))
		}
	}
	// "return ..." needs a return at the top nesting level of the code under it, not one inside a callback
	if reReturnSt.MatchString(text) && !reIfWord.MatchString(text) {
		var body []string
		for _, l := range under {
			if js.Trim(l) != "" && !x.IsComment(l) {
				body = append(body, l)
			}
		}
		top := math.MaxInt
		for _, l := range body {
			top = min(top, js.SearchNonSpace(l))
		}
		// a guard ("if (...) return") at the top counts: its return is conditional, not inside a callback
		ok := x.TreeReturns && returnsAt(ctx.Slots, s, e)
		// an arrow's expression body is a return slot of its own: it returns with no "return" in its code
		for _, sl := range ctx.Slots {
			ok = ok || (sl.Kind == "return" && sl.S == s && sl.E == e)
		}
		for _, l := range body {
			if !x.TreeReturns && js.SearchNonSpace(l) == top && x.TopReturn.MatchString(l) {
				ok = true
			}
		}
		if len(body) > 0 && !ok {
			problems = append(problems, `says "return", but the code under it does not return here (a return inside a callback does not count)`)
		}
	}
	// ^\s*(names)\s*=(?![=>])\s*(.*)$
	if m := x.Assign.FindStringSubmatch(text); m != nil && (m[2] == "" || (m[2][0] != '=' && m[2][0] != '>')) {
		var lhs []string
		for _, n := range strings.Split(m[1], ",") {
			if n = lastPart(js.Trim(n)); !has(n) {
				lhs = append(lhs, n)
			}
		}
		if len(lhs) > 0 {
			problems = append(problems, fmt.Sprintf(`assigns %s, which the code under it does not assign; use the real name or plain words`, quoteAll(lhs)))
		} else if to, f, other := callTarget(js.Trim(m[1]), m[2], code); other != "" {
			problems = append(problems, fmt.Sprintf(`assigns %s(…) to "%s", but the code under it assigns it to "%s"; use that name`, f, to, other))
		}
	}
	return append(problems, honestProblems(x, text, under)...)
}

var reLeadCall = regexp.MustCompile(`^\s*(?:await\s+)?((?:[A-Za-z_$][\w$]*\.)*([A-Za-z_$][\w$]*))\s*\(`)

// callTarget is for a line "to = f(…)" whose code assigns f(…) to one other name and never to "to": the name f
// and that other name. "latest = useRef(…)" over "const latest = {…}; const now = useRef(latest)" gives
// useRef and now. A line with several names, or code that assigns f(…) to no plain name, gives "".
func callTarget(to, rhs, code string) (string, string, string) {
	c := reLeadCall.FindStringSubmatch(rhs)
	if c == nil || strings.Contains(to, ",") {
		return "", "", ""
	}
	re := regexp.MustCompile(`(?:^|[^\w$.])([A-Za-z_$][\w$]*)\s*:?=\s*(?:await\s+)?(?:[A-Za-z_$][\w$]*\.)*` + regexp.QuoteMeta(c[2]) + `\s*[(<]`)
	var names []string
	for _, m := range re.FindAllStringSubmatch(code, -1) {
		if !js.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	if len(names) != 1 || names[0] == lastPart(to) {
		return "", "", ""
	}
	return to, c[1], names[0]
}

// returnsAt reports that the code at s..e returns at its top level: a return, or an if that may hold one, among the
// outermost level-3 lines there. A return inside a closure or a case is deeper.
func returnsAt(slots []*lang.Slot, s, e int) bool {
	top, ok := math.MaxInt, false
	for _, sl := range slots {
		if sl.S < s || sl.S > e {
			continue
		}
		if sl.S == s && sl.E == e && (sl.Kind == "return" || sl.Returns) {
			return true // the line itself, also when its head is on the same code line
		}
		returns := sl.Kind == "return" || sl.Kind == "guard" || sl.Kind == "if" || sl.Returns
		switch {
		case sl.Depth < top:
			top, ok = sl.Depth, returns
		case sl.Depth == top:
			ok = ok || returns
		}
	}
	return ok
}

var (
	reEllipsis = regexp.MustCompile(`\(\s*(\.\.\.|…)\s*\)|\.\.\.\s*$`)
	reForeign  = regexp.MustCompile(`[a-z][A-Z]|_|^\d{2,}`)
)

// TokenRules is the problems with one line's text: invented names (rule 2), changed names left out (rule 3),
// changed spans hidden, operators dropped, and what it says about the other side.
func TokenRules(text string, ctx *Ctx, lines []string, s, e, need int) []string {
	var problems []string
	var fake []string
	for _, x := range CodeLikeNames(ctx.Lex, text) {
		if !ctx.FnNames.Has(x) && !ctx.FileNames.Has(x) {
			fake = append(fake, x)
		}
	}
	if len(fake) > 0 {
		v := "are"
		if len(fake) == 1 {
			v = "is"
		}
		problems = append(problems, fmt.Sprintf("uses %s, which %s not in the code; write real names, or plain lower-case words", quoteAll(fake), v))
	}
	req := ChangedTokens(ctx, lines, s, e)
	under, missing := MissingSpans(ctx.Lex, ctx.Spans, text, s, e)
	if (len(req) > 0 || len(under) > 0) && reEllipsis.MatchString(text) {
		problems = append(problems, `uses "(...)" over changed code; name what changed instead`)
	}
	problems = append(problems, OwnSide(ctx, text, lines, s, e)...)
	for _, o := range DroppedOperators(ctx.Lex, text, lines, s, e, ctx.Changed) {
		problems = append(problems, fmt.Sprintf(`drops the operator of changed code "%s": %s`, o.Code, ctx.Lex.OpForms[o.Op]))
	}
	// the other version's changed values do not belong on this side, unless this code has them too
	own := strings.Join(slice(lines, s, e), "\n")
	var otherToks []string
	for _, sp := range ctx.OtherSpans {
		otherToks = append(otherToks, sp.Toks...)
	}
	var foreign []string
	for _, t := range js.Uniq(otherToks) {
		if (reForeign.MatchString(t) || reConst.MatchString(t) || js.Contains(ctx.Lex.Values, t) || js.Contains(ctx.Lex.Modifiers, t)) && HasTok(text, t) && !HasTok(own, t) {
			foreign = append(foreign, t)
		}
	}
	if len(foreign) > 0 {
		v := "new"
		if ctx.Tag == "head" {
			v = "old"
		}
		problems = append(problems, fmt.Sprintf("shows %s, which only the %s version has; describe this version's code", quoteAll(foreign), v))
	}
	// changed spans: 3 per line at level 3 (need 2), 1 at levels 2 and 1
	ks := 1
	if need >= 2 {
		ks = 3
	}
	ks = min(ks, len(under))
	if ks > 0 && len(under)-len(missing) < ks {
		var parts []string
		for k, sp := range missing {
			if k >= 4 {
				break
			}
			parts = append(parts, strings.Join(sp.need(), " and "))
		}
		v := "the new"
		if ctx.Tag == "base" {
			v = "the old"
		}
		problems = append(problems, fmt.Sprintf("hides what changed inside a line: show %s (%s value, in place, e.g. as the argument it is)", strings.Join(parts, "; "), v))
	}
	k := min(need, len(req))
	if k > 0 {
		have := 0
		for _, t := range req {
			if Mentions(text, t) {
				have++
			}
		}
		if have < k {
			v := "added"
			if ctx.Tag == "base" {
				v = "removed"
			}
			r := req
			if len(r) > 6 {
				r = r[:6]
			}
			problems = append(problems, fmt.Sprintf("the code under it %s %s; name at least %d of them", v, strings.Join(r, ", "), k))
		}
	}
	return problems
}

var reSplitCamel = regexp.MustCompile(`([a-z0-9])([A-Z])`)

// PlainWords is the last guarantee for rule 2: a name that still is not in the code becomes plain words.
// "requestLimits(a, b)" -> "request limits of a, b"
func PlainWords(text string, ctx *Ctx) string {
	t := text
	for _, fake := range CodeLikeNames(ctx.Lex, text) {
		if ctx.FnNames.Has(fake) || ctx.FileNames.Has(fake) {
			continue
		}
		words := strings.ToLower(strings.ReplaceAll(reSplitCamel.ReplaceAllString(fake, "$1 $2"), "_", " "))
		q := regexp.QuoteMeta(fake)
		call := regexp.MustCompile(`\b` + q + `\s*\(([^()]*)\)`)
		t = call.ReplaceAllStringFunc(t, func(m string) string {
			args := js.Trim(call.FindStringSubmatch(m)[1])
			if args != "" {
				return words + " of " + args
			}
			return words
		})
		t = regexp.MustCompile(`</?`+q+`\b`).ReplaceAllLiteralString(t, words)
		t = regexp.MustCompile(`\b`+q+`\b`).ReplaceAllLiteralString(t, words)
	}
	return t
}

// EnforceNames is the last guarantee for rule 3 and the spans: a line that still leaves out what changed under it
// gets the values and names as a code comment.
//
// Lines over the same code (the children of one JSX line) share what they show: a name one of them shows, or the
// comment one of them got, is not added again on its siblings.
func EnforceNames(ctx *Ctx, codeLines []string, lines []*Line, need int) {
	shown := map[[2]int]string{}
	count := map[[2]int]int{}
	for _, l := range lines {
		shown[[2]int{l.S, l.E}] += " " + l.Text
		count[[2]int{l.S, l.E}]++
	}
	for _, l := range lines {
		if l.Fixed {
			continue
		}
		at := [2]int{l.S, l.E}
		text := shown[at]
		// changed spans first: the value as it is on this side, no +/−
		under, missing := MissingSpans(ctx.Lex, ctx.Spans, text, l.S, l.E)
		ks := 1
		if need >= 2 {
			ks = 3
		}
		ks = min(ks, len(under))
		var tags []string
		if ks > 0 && len(under)-len(missing) < ks {
			n := ks - (len(under) - len(missing))
			for k, sp := range missing {
				if k >= n {
					break
				}
				for _, t := range sp.need() {
					if !HasTok(text, t) {
						tags = append(tags, t)
					}
				}
			}
		}
		req := ChangedTokens(ctx, codeLines, l.S, l.E)
		k := min(need, len(req))
		var have []string
		for _, t := range req {
			if Mentions(text, t) {
				have = append(have, t)
			}
		}
		// a line whose siblings show a changed name or span for it is as settled as one with its own comment: a
		// rebuild keeps it. One that leans on no sibling keeps every check a rebuild makes
		if count[at] > 1 && !l.Named {
			_, own := MissingSpans(ctx.Lex, ctx.Spans, l.Text, l.S, l.E)
			leans := len(own) > len(missing)
			for _, t := range req {
				leans = leans || Mentions(text, t) && !Mentions(l.Text, t)
			}
			l.Named = leans
		}
		if len(have) < k {
			sign := "+"
			if ctx.Tag == "base" {
				sign = "−"
			}
			added := 0
			for _, t := range req {
				if added >= k-len(have) {
					break
				}
				if !js.Contains(have, t) && !js.Contains(tags, t) {
					tags = append(tags, sign+t)
					added++
				}
			}
		}
		// one comment for both guarantees
		if len(tags) > 0 {
			l.Text = l.Text + "  # " + strings.Join(tags, ", ")
			l.Named = true
			shown[at] += " " + strings.Join(tags, " ")
		}
	}
}

var (
	reWordsAll  = regexp.MustCompile(`[A-Za-z_$][\w$]*`)
	reDottedAll = regexp.MustCompile(`[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)+`)
	reCommaName = regexp.MustCompile(`([A-Za-z_$][\w$]{2,})\s*,|,\s*([A-Za-z_$][\w$]{2,})`)
	reRetThrow  = regexp.MustCompile(`^\s*(return|throw)\b`)
	reTailParts = regexp.MustCompile(`^(.*?)(:?)(\s+#.*)?$`)
	reAttrAll   = regexp.MustCompile(`[A-Za-z][\w-]*=\{[A-Za-z_$][\w$.]*\}`)
)

// insertAfterLike puts an attribute w into to where from has it: after the word that comes before it in from,
// when to has that word once ("<button onAt" takes aria-pressed={on} after "<button"). A plain name is not
// placed: it goes at the end, as a list item.
func insertAfterLike(to, from, w string) (string, bool) {
	if !reAttrAll.MatchString(w) {
		return "", false
	}
	i := strings.Index(from, " "+w)
	if i < 0 {
		return "", false
	}
	f := strings.Fields(from[:i])
	if len(f) == 0 {
		return "", false
	}
	prev := f[len(f)-1]
	if strings.Count(to, prev+" ") != 1 {
		return "", false
	}
	j := strings.Index(to, prev+" ") + len(prev)
	return to[:j] + " " + w + to[j:], true
}

var reListName = regexp.MustCompile(`[A-Za-z_$][\w$.]*`)

// insertInList puts w into a list the line shows next to the name it sits by on the other side: "username" from
// "{username, content}" goes before "content" in "{content with repo}", and "headers" from "html, text, headers"
// after "text" in "html, text". It reports false when the neighbour is not in the line once, as a list item.
func insertInList(to, from, w string) (string, bool) {
	names := reListName.FindAllStringIndex(from, -1)
	at := -1
	for k, m := range names {
		if from[m[0]:m[1]] == w {
			at = k
		}
	}
	if at < 0 {
		return "", false
	}
	once := func(n string) []int {
		locs := regexp.MustCompile(`(^|[^\w$.])(`+regexp.QuoteMeta(n)+`)([^\w$(]|$)`).FindAllStringSubmatchIndex(to, -1)
		if len(locs) != 1 {
			return nil
		}
		return locs[0][4:6]
	}
	opens := func(s string) bool {
		s = strings.TrimRight(s, " ")
		return s != "" && strings.ContainsAny(s[len(s)-1:], "{([,")
	}
	closes := func(s string) bool {
		s = strings.TrimLeft(s, " ")
		return s == "" || strings.ContainsAny(s[:1], ",})]")
	}
	// the name right after w, when a comma parts them and it is a whole item in both lists: w goes before it
	if at+1 < len(names) {
		m := names[at+1]
		if gap := strings.TrimSpace(from[names[at][1]:m[0]]); gap == "," && closes(from[m[1]:]) {
			if loc := once(from[m[0]:m[1]]); loc != nil && opens(to[:loc[0]]) {
				return to[:loc[0]] + w + ", " + to[loc[0]:], true
			}
		}
	}
	// the name right before w: w goes after it, when a list goes on there
	if at > 0 {
		m := names[at-1]
		if gap := strings.TrimSpace(from[m[1]:names[at][0]]); gap == "," && opens(from[:m[0]]) {
			if loc := once(from[m[0]:m[1]]); loc != nil && closes(to[loc[1]:]) {
				return to[:loc[1]] + ", " + w + to[loc[1]:], true
			}
		}
	}
	return "", false
}

// AlignWording is part of "a difference in wording must be a difference in code". For each changed group of a
// level, a name that one side's text shows and the other's does not, while the code under both sides has it, is
// added to the other side's line (the one whose code holds it). It returns the additions, as "side level: name".
func AlignWording(x *lang.Lexicon, lvls [][2][]*Line, d *levels.Data, below diff.BelowFn, baseLines, headLines []string) []string {
	corr := diff.CorrFrom(d)
	var done []string
	spans := SpansOf(x, d.Hunks, baseLines, headLines)
	changedVals := map[string]bool{}
	for _, sp := range append(append([]Span{}, spans.Base...), spans.Head...) {
		for _, t := range sp.Toks {
			changedVals[t] = true
		}
	}
	// a name is code, not a word in a string or a comment: "seen signed out" in a message holds no name signed
	codeOf := func(c string) string {
		if x.Strip == nil {
			return c
		}
		return x.Strip(c)
	}
	// names on unchanged code under the group: head lines that map to base (h2b) and are inside a base member too
	keptIds := func(bs, hs []*Line) map[string]bool {
		out := map[string]bool{}
		for _, h := range hs {
			for n := h.S; n <= h.E; n++ {
				m, ok := d.H2B[n]
				if !ok || m == 0 {
					continue
				}
				in := false
				for _, b := range bs {
					if m >= b.S && m <= b.E {
						in = true
					}
				}
				if in {
					for _, w := range reWordsAll.FindAllString(codeOf(lineAt(headLines, n)), -1) {
						out[w] = true
					}
				}
			}
		}
		return out
	}
	// a dotted name (JOBS.create) is one name: its parts are not added on their own
	named := func(t string) []string {
		whole := reDottedAll.FindAllString(t, -1)
		parts := map[string]bool{}
		for _, w := range whole {
			for _, p := range strings.Split(w, ".") {
				parts[p] = true
			}
		}
		cand := append([]string{}, CodeLikeNames(x, t)...)
		for _, m := range reCommaName.FindAllStringSubmatch(t, -1) {
			if m[1] != "" {
				cand = append(cand, m[1])
			} else {
				cand = append(cand, m[2])
			}
		}
		all := append([]string{}, whole...)
		for _, w := range cand {
			if !parts[w] {
				all = append(all, w)
			}
		}
		var out []string
		for _, w := range js.Uniq(all) {
			if !x.Keywords[w] && !x.Builtins[w] {
				out = append(out, w)
			}
		}
		// an attribute as the code writes it (aria-pressed={on}) is one name too
		return append(out, reAttrAll.FindAllString(t, -1)...)
	}
	wordsIn := func(t string) map[string]bool {
		out := map[string]bool{}
		for _, w := range reWordsAll.FindAllString(t, -1) {
			out[w] = true
		}
		for _, w := range reDottedAll.FindAllString(t, -1) {
			out[w] = true
		}
		return out
	}
	texts := func(ls []*Line) string {
		var t []string
		for _, l := range ls {
			t = append(t, l.Text)
		}
		return strings.Join(t, " ")
	}
	for k, pair := range lvls {
		for _, e := range diff.Diff(pair[0], pair[1], false, below, corr) {
			if e.Op != diff.Changed {
				continue
			}
			bs, hs := e.BsOr(), e.HsOr()
			kept := keptIds(bs, hs)
			for _, dir := range []struct {
				from, to []*Line
				toLines  []string
				tag      string
			}{{bs, hs, headLines, "head"}, {hs, bs, baseLines, "base"}} {
				toText := texts(dir.to)
				have := wordsIn(toText)
				added := 0
				for _, w := range named(texts(dir.from)) {
					// only a name both versions hold on the same unchanged code, never a value that changed (a span)
					if added >= 2 || have[w] || reAttrAll.MatchString(w) && strings.Contains(toText, w) {
						continue
					}
					ok := true
					for _, x := range reWordsAll.FindAllString(w, -1) {
						if !kept[x] || changedVals[x] {
							ok = false
						}
					}
					if !ok {
						continue
					}
					// a return or throw line names values, not steps: adding a name there would claim it is returned,
					// unless the other side's return names it too, over the same unchanged code
					fromRet := false
					for _, f := range dir.from {
						fromRet = fromRet || reRetThrow.MatchString(f.Text) && wordsIn(f.Text)[w]
					}
					var l *Line
					for _, x := range dir.to {
						if x.AlignedBefore || reRetThrow.MatchString(x.Text) && !fromRet {
							continue
						}
						under := codeOf(strings.Join(slice(dir.toLines, x.S, x.E), "\n"))
						if reAttrAll.MatchString(w) && strings.Contains(under, w) || js.HasWord(under, w) {
							l = x
							break
						}
					}
					if l == nil || l.Fixed {
						continue
					}
					if t, ok := insertAfterLike(l.Text, texts(dir.from), w); ok {
						l.Text = t
					} else if t, ok := insertInList(l.Text, texts(dir.from), w); ok {
						l.Text = t
					} else {
						m := reTailParts.FindStringSubmatch(l.Text)
						l.Text = m[1] + ", " + w + m[2] + m[3]
					}
					l.Aligned = true
					have[w] = true
					added++
					done = append(done, fmt.Sprintf("%s L%d: %s", dir.tag, k+1, w))
				}
			}
		}
	}
	return done
}

var reHeaderEnd = regexp.MustCompile(`:\s*$`)

// Check is the structure of a rewritten level: every lower line covered once, in order, and a block header with
// all of its block or none of it.
func Check(lines []*Line, lower []*Line) []string {
	var problems []string
	if len(lines) == 0 {
		return []string{"answer is not a non-empty array"}
	}
	next := 0
	for k, l := range lines {
		if l.From != next {
			problems = append(problems, fmt.Sprintf("line %d starts at %d, expected %d (lines must cover the lower level in order, no gaps or overlaps)", k, l.From, next))
		}
		if !(l.To >= l.From) {
			problems = append(problems, fmt.Sprintf("line %d has to < from", k))
		}
		next = l.To + 1
		for i := max(l.From, 0); i <= l.To && i < len(lower); i++ {
			if !reHeaderEnd.MatchString(lower[i].Text) {
				continue
			}
			j := i + 1
			for j < len(lower) && lower[j].Indent > lower[i].Indent {
				j++
			}
			blockEnd := j - 1
			if blockEnd > i && l.To > i && l.To < blockEnd {
				problems = append(problems, fmt.Sprintf("line %d takes the header at %d and only part of its block (%d..%d); take all of it or stop at the header", k, i, i+1, blockEnd))
			}
		}
	}
	if next != len(lower) {
		problems = append(problems, fmt.Sprintf("lines cover up to %d, but the lower level has %d lines (0..%d)", next-1, len(lower), len(lower)-1))
	}
	return problems
}

// Fixed is a line copied from base (or kept from an earlier build), with the base line it came from.
type Fixed struct {
	Line *Line
	Src  *Line
}

// FixedFromBase is the base lines at this level whose lower lines all reappear unchanged, in a row, in head: head
// copies them.
func FixedFromBase(lower []*Line, baseLower, baseUpper []*Line) []Fixed {
	key := func(l *Line) string { return fmt.Sprintf("%d|%s", l.Indent, js.Norm(l.Text)) }
	B, Hs := baseLower, lower
	bk := make([]string, len(B))
	for i := range B {
		bk[i] = key(B[i])
	}
	hk := make([]string, len(Hs))
	for j := range Hs {
		hk[j] = key(Hs[j])
	}
	dp := make([][]int32, len(B)+1)
	for i := range dp {
		dp[i] = make([]int32, len(Hs)+1)
	}
	for i := len(B) - 1; i >= 0; i-- {
		for j := len(Hs) - 1; j >= 0; j-- {
			if bk[i] == hk[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	toHead := map[int]int{}
	i, j := 0, 0
	for i < len(B) && j < len(Hs) {
		if bk[i] == hk[j] {
			toHead[i] = j
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			i++
		} else {
			j++
		}
	}
	var fixed []Fixed
	for _, u := range baseUpper {
		var hs []int
		ok := true
		for k := u.From; k <= u.To; k++ {
			x, has := toHead[k]
			if !has {
				ok = false
				break
			}
			if len(hs) > 0 && x != hs[len(hs)-1]+1 {
				ok = false
				break
			}
			hs = append(hs, x)
		}
		if !ok || len(hs) == 0 {
			continue
		}
		fixed = append(fixed, Fixed{Line: &Line{From: hs[0], To: hs[len(hs)-1], Indent: u.Indent, Text: u.Text, Fixed: true}, Src: u})
	}
	return fixed
}

var reReturnWord = regexp.MustCompile(`\breturn\b`)

// reThrowWord is a throw in pseudocode (raise, panic in other languages): the other way out of a function.
var reThrowWord = regexp.MustCompile(`(?i)\b(?:throw|throws|rethrow|rethrows|raise|raises|panic|panics)\b`)

// LineRules is the rules for one rewritten level: short lines, one step each, and every return and throw stays
// visible.
func LineRules(lines []*Line, lower []*Line, maxLen int) []string {
	var problems []string
	for k, l := range lines {
		if l.Fixed || l.Frozen {
			continue
		}
		t := l.Text
		if js.Len(t) > maxLen+8 {
			problems = append(problems, fmt.Sprintf(`line %d is %d characters ("%s"), limit %d`, k, js.Len(t), js.Short(t, 40), maxLen))
		}
		if strings.Contains(t, ";") {
			problems = append(problems, fmt.Sprintf(`line %d chains steps with ";" ("%s")`, k, js.Short(t, 40)))
		}
		if strings.Contains(t, "\n") {
			problems = append(problems, fmt.Sprintf("line %d has a line break", k))
		}
		// a return is how the function succeeds: it must stay visible at every level
		for i := max(l.From, 0); i <= l.To && i < len(lower); i++ {
			if reReturnWord.MatchString(lower[i].Text) && !reReturnWord.MatchString(t) {
				problems = append(problems, fmt.Sprintf(`line %d hides "%s" (lower line %d); a return must stay visible: keep it as its own line or say "return" in the text`, k, lower[i].Text, i))
			}
			// a throw is how it fails: a line over one that drops it reads as if the error went on
			if reThrowWord.MatchString(lower[i].Text) && !reThrowWord.MatchString(t) {
				w := strings.ToLower(reThrowWord.FindString(lower[i].Text))
				problems = append(problems, fmt.Sprintf(`line %d hides "%s" (lower line %d); a %s must stay visible: keep it as its own line or say "%s" in the text`, k, lower[i].Text, i, w, w))
			}
		}
	}
	return problems
}

var keepStop = set("with from into then else when each that this only have over false true null undefined defined")
var reLongWord = regexp.MustCompile(`[A-Za-z_$][\w$]{3,}`)
var reTag = regexp.MustCompile(`\s+#\s.*$`)

// Untag removes an appended "  # …" comment.
func Untag(t string) string { return reTag.ReplaceAllString(t, "") }

// LostWords is the words of 4+ letters of an earlier line that a rewrite of it dropped.
func LostWords(prior, text string) []string {
	var out []string
	for _, w := range js.Uniq(reLongWord.FindAllString(Untag(prior), -1)) {
		if keepStop[strings.ToLower(w)] || js.HasWordFold(text, w) {
			continue
		}
		out = append(out, w)
	}
	return out
}

// SameOverSameCode gives a head line over code the change left alone the text of the base line over that same
// code: the code reads the same, so a different text would show a change that is not there. It returns how many
// lines it set.
func SameOverSameCode(lvls [][2][]*Line, h2b map[int]int, added map[int]bool) int {
	n := 0
	for _, pair := range lvls {
		// only a line alone over its code on both sides: several lines over one code line ("For you", if count > 0,
		// <em> {count}) say different parts of it, and none of them stands for another
		at := map[[2]int]*Line{}
		bn, hn := map[[2]int]int{}, map[[2]int]int{}
		for _, b := range pair[0] {
			at[[2]int{b.S, b.E}] = b
			bn[[2]int{b.S, b.E}]++
		}
		for _, h := range pair[1] {
			hn[[2]int{h.S, h.E}]++
		}
		for _, h := range pair[1] {
			if h.S < 1 || h.E < h.S || hn[[2]int{h.S, h.E}] > 1 {
				continue
			}
			// every code line under it unchanged and in a row in base: nothing deleted between them either
			s := h2b[h.S]
			same := s > 0
			for k := h.S; same && k <= h.E; k++ {
				same = !added[k] && h2b[k] == s+k-h.S
			}
			r := [2]int{s, s + h.E - h.S}
			b := at[r]
			if !same || b == nil || bn[r] > 1 || b.Text == h.Text {
				continue
			}
			h.Text = b.Text
			h.Fixed = true
			n++
		}
	}
	return n
}
