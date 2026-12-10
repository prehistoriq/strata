package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/diff"
	"github.com/prehistoriq/strata/internal/js"
)

// checkPairs asks the model to read each changed pair of lines (the base lines and the head lines a diff shows
// side by side) against both versions of the code, and takes its corrections: a reader takes every difference
// between the − and + texts for a change, so one the code did not make is false even when each line is true of
// its own code ("− refresh = …" / "+ retry = …" when the new code still declares refresh). The single-side check
// cannot see it. Pairs whose lines were all kept from an earlier build that checked them are not read again.
func (r *run) checkPairs(lvls [][2][]*Line, below diff.BelowFn, corr *diff.Corr, B, H *side, rng map[string][2]int) {
	var all []pairShown
	fresh := false
	for k, pair := range lvls {
		for _, e := range diff.Diff(pair[0], pair[1], false, below, corr) {
			if e.Op != diff.Changed {
				continue
			}
			bs, hs := e.BsOr(), e.HsOr()
			if len(bs) == 0 || len(hs) == 0 {
				continue
			}
			for _, l := range append(append([]*Line{}, bs...), hs...) {
				fresh = fresh || !(l.Frozen && l.Checked)
			}
			all = append(all, pairShown{level: k + 1, bs: bs, hs: hs})
		}
	}
	if len(all) == 0 || !fresh {
		return
	}
	refused := r.askPairs(all, lvls, B, H, rng, "", nil)
	// a second look at the pairs that still show a word on one side only, though both versions of the code have
	// it, and at those with a fix that was refused (told why, so the next fix keeps the true part)
	var left []pairShown
	for _, p := range all {
		again := len(oneSided(p, B, H)) > 0
		for _, l := range append(append([]*Line{}, p.bs...), p.hs...) {
			again = again || refused[l] != ""
		}
		if again {
			left = append(left, p)
		}
	}
	if len(left) > 0 {
		r.log("pairs: a second look at %d of %d pairs", len(left), len(all))
		r.askPairs(left, lvls, B, H, rng, "These pairs still show words on one side only, or a fix of theirs was refused. Look again at each such word, and give a fix that keeps to the line's own code lines.\n\n", refused)
	}
}

// lastPairLook gives the pairs the last verify edited one more look, when one of them now shows a name on one side
// only that both codes have (PR 317: verify put "tap icon" back on the old toolbar row alone). Its fixes keep to
// the pair guard, and nothing reads them after.
func (r *run) lastPairLook(lvls [][2][]*Line, below diff.BelowFn, corr *diff.Corr, B, H *side, rng map[string][2]int, eb, eh map[*Line]bool) {
	var left []pairShown
	for k, pair := range lvls {
		for _, e := range diff.Diff(pair[0], pair[1], false, below, corr) {
			if e.Op != diff.Changed {
				continue
			}
			bs, hs := e.BsOr(), e.HsOr()
			if len(bs) == 0 || len(hs) == 0 {
				continue
			}
			hit := false
			for _, l := range bs {
				hit = hit || eb[l]
			}
			for _, l := range hs {
				hit = hit || eh[l]
			}
			p := pairShown{level: k + 1, bs: bs, hs: hs}
			if hit && len(oneSided(p, B, H)) > 0 {
				left = append(left, p)
			}
		}
	}
	if len(left) == 0 {
		return
	}
	r.log("pairs: a last look at %d pairs the check edited", len(left))
	r.askPairs(left, lvls, B, H, rng, "A check against the code edited these pairs, and now they show words on one side only. Look at each such word, and give a fix that keeps to the line's own code lines.\n\n", nil)
}

// withPartners adds to the edited lines of each side the lines a changed pair shows beside them.
func withPartners(lvls [][2][]*Line, below diff.BelowFn, corr *diff.Corr, eb, eh map[*Line]bool) (map[*Line]bool, map[*Line]bool) {
	ob, oh := map[*Line]bool{}, map[*Line]bool{}
	for l := range eb {
		ob[l] = true
	}
	for l := range eh {
		oh[l] = true
	}
	for _, pair := range lvls {
		for _, e := range diff.Diff(pair[0], pair[1], false, below, corr) {
			if e.Op != diff.Changed {
				continue
			}
			bs, hs := e.BsOr(), e.HsOr()
			hit := false
			for _, l := range bs {
				hit = hit || eb[l]
			}
			for _, l := range hs {
				hit = hit || eh[l]
			}
			if !hit {
				continue
			}
			for _, l := range bs {
				ob[l] = true
			}
			for _, l := range hs {
				oh[l] = true
			}
		}
	}
	return ob, oh
}

// pairShown is one changed pair of a level: its old lines beside its new lines.
type pairShown struct {
	level  int
	bs, hs []*Line
}

// askPairs asks for the corrections of pairs and applies them; it returns, for each line a fix of was refused, the
// fix and why. A refused fix from an earlier round shows under its line.
func (r *run) askPairs(pairs []pairShown, lvls [][2][]*Line, B, H *side, rng map[string][2]int, lead string, before map[*Line]string) map[*Line]string {
	refused := map[*Line]string{}
	type item struct {
		l     *Line
		S     *side
		level int
		other string // the other side's code under the pair
	}
	var items []item
	var shown []string
	for _, p := range pairs {
		var rows []string
		for _, x := range []struct {
			ls   []*Line
			S    *side
			mark string
		}{{p.bs, B, "−"}, {p.hs, H, "+"}} {
			other := pairCode(H, p.hs)
			if x.S == H {
				other = pairCode(B, p.bs)
			}
			for _, l := range x.ls {
				items = append(items, item{l, x.S, p.level, other})
				rows = append(rows, fmt.Sprintf("  %d. %s [%s %d-%d] %s%s", len(items), x.mark, x.S.tag, l.S, l.E, strings.Repeat("  ", l.Indent), l.Text))
				if why := before[l]; why != "" {
					rows = append(rows, "     A fix of line "+strconv.Itoa(len(items))+" was refused: "+why)
				}
			}
		}
		if w := oneSided(p, B, H); len(w) > 0 {
			r.log("pairs: L%d [%d-%d]: %s", p.level, p.hs[0].S, p.hs[len(p.hs)-1].E, strings.Join(w, ", "))
			rows = append(rows, "  Words on one side only, though both versions of the code under the pair have them: "+strings.Join(w, ", "))
		}
		shown = append(shown, fmt.Sprintf("Pair %d (level %d):\n%s", len(shown)+1, p.level, strings.Join(rows, "\n")))
	}
	code := func(S *side, mark string) string {
		var out []string
		for n := rng[S.tag][0]; n <= rng[S.tag][1] && n <= len(S.lines); n++ {
			m := " "
			if S.ctx.Changed[n] {
				m = mark
			}
			out = append(out, fmt.Sprintf("%d %s %s", n, m, S.lines[n-1]))
		}
		return strings.Join(out, "\n")
	}
	head := strings.NewReplacer("{NAME}", r.name, "{FILE}", H.file).Replace(r.Prompts.Pairs)
	prompt := head + "\n\nThe old code (base; − marks a line the pull request removed or changed):\n" + code(B, "−") +
		"\n\nThe new code (head; + marks a line the pull request added or changed):\n" + code(H, "+") +
		"\n\n" + lead + "The pairs (each line: its number, − or +, the version and code lines under it, the text):\n" + strings.Join(shown, "\n\n")
	h := sha256.Sum256([]byte(prompt))
	key := r.sideKey(H, "pairs", hex.EncodeToString(h[:]))

	var found []verified
	if v, ok := r.Cache.Get(key); ok && json.Unmarshal(v, &found) == nil {
		r.stats.Cached++
	} else {
		ans, err := r.ask(prompt)
		if err != nil {
			r.log("pairs: %v", err)
			return refused
		}
		raw, ok := FirstJSON(ans, '[', ']')
		if !ok {
			r.log("pairs: no JSON in the answer")
			return refused
		}
		b, _ := json.Marshal(raw)
		if json.Unmarshal(b, &found) != nil {
			r.log("pairs: the answer is not a list of lines")
			return refused
		}
		r.Cache.Put(key, found)
	}
	// the same text over the same code at another level is the same line: a correction of one is true of each,
	// and an answer often names only the first
	was := make([]string, len(items))
	for i, it := range items {
		was[i] = it.l.Text
	}
	done := map[*Line]bool{}
	for _, f := range found {
		if f.Line < 1 || f.Line > len(items) {
			continue
		}
		it := items[f.Line-1]
		l := it.l
		t := strings.TrimSpace(rePairEcho.ReplaceAllString(strings.TrimSpace(f.Text), ""))
		if t == "" || t == l.Text || l.Fixed || done[l] || len([]rune(t)) > len([]rune(l.Text))+40 {
			continue
		}
		t = PlainWords(t, it.S.ctx)
		side := 0
		if it.S == H {
			side = 1
		}
		why := correctionBreaks(it.S, l, t, it.level)
		if why == "" {
			why = pairFixWrong(l, t, it.S, lvls[it.level-1][side], it.other)
		}
		if why != "" {
			r.log("pairs %s [%d-%d]: kept %q, not %q (%s)", it.S.tag, l.S, l.E, l.Text, t, why)
			refused[l] = strconv.Quote(t) + ", because " + why
			continue
		}
		for i, o := range items {
			if o.S != it.S || o.l.S != l.S || o.l.E != l.E || was[i] != was[f.Line-1] || o.l.Fixed || done[o.l] {
				continue
			}
			r.log("pairs %s [%d-%d]: %q -> %q (%s)", o.S.tag, o.l.S, o.l.E, o.l.Text, t, f.Why)
			o.l.Text, o.l.Aligned = t, true
			done[o.l] = true
		}
	}
	return refused
}

// pairFixWrong says why a pair correction t of line l cannot be taken, or "": it names something of the
// function's code that the line's own code lines do not have (PR 302: "rules" put on PullTop's <Top> row, which
// starts after rules is built), or it copies in another row of its level ("<p> \"Asking GitHub…\"" put on the
// row above it, PR 287).
//
// A word counts as a name when the other side's code under the pair has it as one: the fix carries it over. A
// word that is only prose there ("merge message payload") may stay, and so may a leading place ("after
// </DevFrame>: "), which names what is outside the line on purpose.
func pairFixWrong(l *Line, t string, S *side, level []*Line, other string) string {
	// its own code: its lines and those of the rows under it (a parent's range can stop where its children's start)
	in := func(n int) bool { return n >= l.S && n <= l.E }
	for k, o := range level {
		if o != l {
			continue
		}
		for _, c := range level[k+1:] {
			if c.Indent <= l.Indent {
				break
			}
			prev, c := in, c
			in = func(n int) bool { return prev(n) || (n >= c.S && n <= c.E) }
		}
	}
	var own, all strings.Builder
	for n, c := range S.lines {
		c = S.ctx.Lex.CutComment(c)
		all.WriteString(c + "\n")
		if in(n + 1) {
			own.WriteString(c + "\n")
		}
	}
	was := map[string]bool{}
	for _, w := range rePairTok.FindAllString(l.Text, -1) {
		was[w] = true
	}
	for _, w := range rePairTok.FindAllString(rePlacePrefix.ReplaceAllString(t, ""), -1) {
		if len(w) >= 3 && !was[w] && hasName(other, w) && hasName(all.String(), w) && !hasWord(own.String(), w) {
			return w + " is not in its code lines"
		}
	}
	for _, o := range level {
		if o != l && len([]rune(o.Text)) >= 8 && strings.Contains(t, o.Text) && !strings.Contains(l.Text, o.Text) {
			return "it copies the row " + strconv.Quote(o.Text)
		}
	}
	return ""
}

// rePlacePrefix is a line's leading place: "after </DevFrame>: ", "in the effect: ".
var rePlacePrefix = regexp.MustCompile(`^(after|before|in|inside) [^:]{1,40}: `)

// hasName reports name t in code: a tag as written, else a whole name.
func hasName(code, t string) bool {
	if strings.HasPrefix(t, "<") {
		return strings.Contains(code, t)
	}
	return regexp.MustCompile(`(^|[^\w$.])` + regexp.QuoteMeta(t) + `($|[^\w$])`).MatchString(code)
}

// hasWord reports t in code as a whole word, a member name (res.json) included.
func hasWord(code, t string) bool {
	if strings.HasPrefix(t, "<") {
		return strings.Contains(code, t)
	}
	return regexp.MustCompile(`(^|[^\w$])` + regexp.QuoteMeta(t) + `($|[^\w$])`).MatchString(code)
}

// rePascal is a name in PascalCase of two parts or more (IconTap, ReviewProvider): a component, type or class.
var rePascal = regexp.MustCompile(`\b[A-Z][a-z0-9]+(?:[A-Z][a-z0-9]+)+\b`)

// reCamelPart is one part of a PascalCase name.
var reCamelPart = regexp.MustCompile(`[A-Z][a-z0-9]+`)

// hasPart reports a plain word t as one part of a PascalCase name in code, case aside: "tap" for <IconTap />.
// Parts of lowercase names (setChosen, useState) are left out, or every "set" and "use" would count.
func hasPart(code, t string) bool {
	if strings.ContainsAny(t, "<.$_") {
		return false
	}
	for _, n := range rePascal.FindAllString(code, -1) {
		for _, part := range reCamelPart.FindAllString(n, -1) {
			if strings.EqualFold(part, t) {
				return true
			}
		}
	}
	return false
}

// pairCode is the code under lines, comments cut and strings blanked.
func pairCode(S *side, ls []*Line) string {
	var b strings.Builder
	for _, l := range ls {
		for n := l.S; n <= l.E && n <= len(S.lines); n++ {
			if n >= 1 {
				b.WriteString(namesOnly(S.ctx.Lex.CutComment(S.lines[n-1])))
				b.WriteString("\n")
			}
		}
	}
	return b.String()
}

// namesOnly blanks a code line's strings, keeping a template's ${…} parts: a word in a string is not a name (PR
// 302: "said" in "as GitHub said earlier" is not the variable said).
func namesOnly(c string) string {
	return js.ReplaceStrings(c, func(lit string) string {
		var keep []string
		for _, m := range reTemplatePart.FindAllStringSubmatch(lit, -1) {
			keep = append(keep, m[1])
		}
		if lit[0] != '`' || len(keep) == 0 {
			return `""`
		}
		return "(" + strings.Join(keep, ", ") + ")"
	})
}

var reTemplatePart = regexp.MustCompile(`\$\{([^}]*)\}`)

// rePairTok is a name in a summary line: an identifier, a dotted path, or a tag.
var rePairTok = regexp.MustCompile(`</?[A-Za-z][\w.-]*>|[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*`)

// oneSided lists the names a pair shows on one side only while the code under both sides has them, each with the
// side that shows it ("className (− only)"): a reader takes each for a change the code did not make.
func oneSided(p pairShown, B, H *side) []string {
	toks := func(ls []*Line) map[string]bool {
		m := map[string]bool{}
		for _, l := range ls {
			for _, t := range rePairTok.FindAllString(l.Text, -1) {
				if len(t) >= 3 {
					m[t] = true
				}
			}
		}
		return m
	}
	has := func(code, t string) bool { return hasName(code, t) || hasPart(code, t) }
	bt, ht := toks(p.bs), toks(p.hs)
	bc, hc := pairCode(B, p.bs), pairCode(H, p.hs)
	var out []string
	for _, x := range []struct {
		mine, other map[string]bool
		mark        string
	}{{bt, ht, "−"}, {ht, bt, "+"}} {
		var ws []string
		for t := range x.mine {
			if !x.other[t] && has(bc, t) && has(hc, t) {
				ws = append(ws, t)
			}
		}
		sort.Strings(ws)
		for _, w := range ws {
			out = append(out, w+" ("+x.mark+" only)")
		}
	}
	return append(out, attrOneSided(p, bc, hc)...)
}

// attrOneSided lists the names one row of a pair shows inside an attribute's braces (aria-label={…}) and its
// partner's same attribute leaves out, while that attribute in both codes still has them: "act in aria-label (−
// only)" (ForYou, PR 291). A name the partner row shows elsewhere would pass oneSided, and still read as gone from
// the label.
func attrOneSided(p pairShown, bc, hc string) []string {
	join := func(ls []*Line) string {
		var t []string
		for _, l := range ls {
			t = append(t, l.Text)
		}
		return strings.Join(t, "\n")
	}
	br, hr := attrValues(join(p.bs)), attrValues(join(p.hs))
	bv, hv := attrValues(bc), attrValues(hc)
	var out []string
	for _, x := range []struct {
		mine, other map[string]string
		mark        string
	}{{br, hr, "−"}, {hr, br, "+"}} {
		var names []string
		for a := range x.mine {
			if _, ok := x.other[a]; ok {
				names = append(names, a)
			}
		}
		sort.Strings(names)
		for _, a := range names {
			theirs := map[string]bool{}
			for _, t := range rePairTok.FindAllString(x.other[a], -1) {
				theirs[t] = true
			}
			seen := map[string]bool{}
			for _, t := range rePairTok.FindAllString(x.mine[a], -1) {
				if len(t) < 3 || theirs[t] || seen[t] || !hasName(bv[a], t) || !hasName(hv[a], t) {
					continue
				}
				seen[t] = true
				out = append(out, t+" in "+a+" ("+x.mark+" only)")
			}
		}
	}
	return out
}

// reAttrOpen opens an attribute's braces: aria-label={
var reAttrOpen = regexp.MustCompile(`([A-Za-z][\w-]*)=\{`)

// attrValues maps each attribute written name={…} in s to what its braces hold, the values of one name joined.
func attrValues(s string) map[string]string {
	out := map[string]string{}
	for _, m := range reAttrOpen.FindAllStringSubmatchIndex(s, -1) {
		depth, i := 1, m[1]
		for ; i < len(s) && depth > 0; i++ {
			switch s[i] {
			case '{':
				depth++
			case '}':
				depth--
			}
		}
		name := s[m[2]:m[3]]
		if out[name] != "" {
			out[name] += " "
		}
		out[name] += s[m[1]:max(m[1], i-1)]
	}
	return out
}

// rePairEcho is the label the prompt puts before a pair's line ("3. + [head 40-52] "), when an answer copies it.
var rePairEcho = regexp.MustCompile(`^(?:\d+\.\s*)?(?:[−+]\s+)?(?:\[(?:base|head) \d+-\d+\]\s*)?`)
