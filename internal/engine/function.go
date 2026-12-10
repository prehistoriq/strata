package engine

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/prehistoriq/strata/internal/diff"
	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/levels"
)

// ErrNotFound is returned when the function is in neither version.
var ErrNotFound = fmt.Errorf("function not found")

func text(lines []string, s, e int) string { return strings.Join(slice(lines, s, e), "\n") }

var reCalledCall = regexp.MustCompile(`\??\.`)

// Build builds the three levels of one function, base and head.
func (b *Builder) Build(in Input) (*levels.Data, error) {
	r := &run{Builder: b, name: in.Name, prior: in.Prior}
	if b.Rule3 == "" {
		b.Rule3 = "fn"
	}
	var hfn, bfn *lang.Fn
	if in.Head != nil && in.Status != "deleted" {
		hfn = in.Head.Find(in.Name)
	}
	movedFrom := ""
	if in.Base != nil && in.Status != "new" {
		bfn = in.Base.Find(in.Name)
		if bfn == nil && hfn != nil {
			if bfn = lang.MovedFrom(in.Base, in.Head, in.Name); bfn != nil {
				movedFrom = bfn.Owner + "." + bfn.Member
			}
		}
	}
	if hfn == nil && bfn == nil {
		return nil, fmt.Errorf("%s: %w", in.Name, ErrNotFound)
	}
	if hfn == nil || bfn == nil {
		return r.buildOneSided(in, bfn, hfn)
	}
	baseFile := in.BaseFile
	if baseFile == "" {
		baseFile = in.File
	}
	H := &side{tag: "head", file: in.File, lines: in.Head.Lines()}
	BS := &side{tag: "base", file: baseFile, lines: in.Base.Lines()}
	m := in.Map
	hT, bT := text(H.lines, hfn.S, hfn.E), text(BS.lines, bfn.S, bfn.E)
	// both versions are in one language (discover splits a rename between two)
	lex := in.Head.Lexicon()
	spans := SpansOf(lex, m.Hunks, BS.lines, H.lines)
	rng := map[string][2]int{"base": {bfn.S, bfn.E}, "head": {hfn.S, hfn.E}}
	textOf := func(x string, a, n int) string {
		if x == "head" {
			return text(H.lines, a, a+n-1)
		}
		return text(BS.lines, a, a+n-1)
	}
	H.ctx = &Ctx{Lex: lex, Tag: "head", Changed: m.Added, OtherNames: CodeNames(lex, bT), OtherLits: LiteralsOf(lex, bT), FnNames: CodeNames(lex, hT), FileNames: RawNames(strings.Join(H.lines, "\n")), OtherText: bT, HunkOther: Rule3Other(lex, b.Rule3, m.Hunks, textOf, "head", rng), Spans: spans.Head, OtherSpans: spans.Base}
	BS.ctx = &Ctx{Lex: lex, Tag: "base", Changed: m.Deleted, OtherNames: CodeNames(lex, hT), OtherLits: LiteralsOf(lex, hT), FnNames: CodeNames(lex, bT), FileNames: RawNames(strings.Join(BS.lines, "\n")), OtherText: hT, HunkOther: Rule3Other(lex, b.Rule3, m.Hunks, textOf, "base", rng), Spans: spans.Base, OtherSpans: spans.Head}

	bSlots, hSlots, p2b := alikeSkeletons(in.Base, in.Head, bfn, hfn, BS, H, m)
	H.base, H.toBase = BS, map[int]int{}
	for n := hfn.S; n <= hfn.E; n++ {
		if x, ok := m.HeadToBase[n]; ok && x != 0 {
			H.toBase[n] = x
		} else if x, ok := p2b[n]; ok {
			H.toBase[n] = x
		}
	}
	if err := r.phraseSlots(BS, bSlots, nil); err != nil {
		return nil, err
	}
	if err := r.phraseSlots(H, hSlots, bSlots); err != nil {
		return nil, err
	}
	b3, h3 := asLevel(bSlots), asLevel(hSlots)
	t2 := func(n int) int { return max(6, jsRound(float64(n)*0.55)) }
	t1 := func(n int) int { return max(4, jsRound(float64(n)*0.45)) }
	b2 := r.rewrite(BS, b3, t2(len(b3)), "P3", nil, 70)
	h2 := r.rewrite(H, h3, t2(len(h3)), "P3", &baseRef{b3, b2}, 70)
	b1 := r.rewrite(BS, b2, t1(len(b2)), "P2", nil, 56)
	h1 := r.rewrite(H, h2, t1(len(h2)), "P2", &baseRef{b2, b1}, 56)

	sides := []struct {
		S  *side
		lv [3][]*Line
	}{{BS, [3][]*Line{b1, b2, b3}}, {H, [3][]*Line{h1, h2, h3}}}
	r.verify(sides[0].S, sides[0].lv, nil)
	r.verify(sides[1].S, sides[1].lv, nil)
	checked := [2]map[*Line]string{textsOf(sides[0].lv), textsOf(sides[1].lv)}
	r.repair(sides[0].S, sides[0].lv)
	r.repair(sides[1].S, sides[1].lv)

	// a difference in wording must be a difference in code: in each changed group, a name that only one side's
	// text shows but both sides' code has goes on both
	h2b := levels.IntMap{}
	for n := hfn.S; n <= hfn.E; n++ {
		if x, ok := m.HeadToBase[n]; ok && x != 0 {
			h2b[n] = x
		}
	}
	below := func(h, bb *Line) bool {
		if h != nil {
			for n := h.S; n <= h.E; n++ {
				if m.Added[n] {
					return true
				}
			}
		}
		if bb != nil {
			for n := bb.S; n <= bb.E; n++ {
				if m.Deleted[n] {
					return true
				}
			}
		}
		return false
	}
	pairs := [][2][]*Line{{b1, h1}, {b2, h2}, {b3, h3}}
	aligned := AlignWording(lex, pairs, &levels.Data{Hunks: m.Hunks, H2B: h2b, P2B: p2b}, below, BS.lines, H.lines)
	// a difference between the two sides' words is read as a change: one the code did not make is corrected
	r.checkPairs(pairs, below, diff.CorrFrom(&levels.Data{Hunks: m.Hunks, H2B: h2b, P2B: p2b}), BS, H, rng)
	// the repairs, the alignment and the pair check edit text the check has read: what they changed is read
	// again, as shown
	// with each edited line its pair on the other side: a fix the check makes on one side only would read as a
	// change (PR 302: verify took span and className off the new <Top> row and left them on the old one)
	eb, eh := withPartners(pairs, below, diff.CorrFrom(&levels.Data{Hunks: m.Hunks, H2B: h2b, P2B: p2b}), editedSince(checked[0], sides[0].lv), editedSince(checked[1], sides[1].lv))
	read := [2]map[*Line]string{textsOf(sides[0].lv), textsOf(sides[1].lv)}
	r.verify(sides[0].S, sides[0].lv, eb)
	r.verify(sides[1].S, sides[1].lv, eh)
	r.lastPairLook(pairs, below, diff.CorrFrom(&levels.Data{Hunks: m.Hunks, H2B: h2b, P2B: p2b}), BS, H, rng, editedSince(read[0], sides[0].lv), editedSince(read[1], sides[1].lv))
	// last: a head line over code the change left alone reads as the base line over it, whatever edited either
	if k := SameOverSameCode([][2][]*Line{{b1, h1}, {b2, h2}, {b3, h3}}, h2b, m.Added); k > 0 {
		r.log("head: %d lines over unchanged code take the base text", k)
	}

	d := &levels.Data{
		File: in.File, Fn: in.Name, PR: levels.PR(in.PR), Rule3: b.Rule3, MovedFrom: movedFrom,
		Fallbacks: r.fallbacks, RuleMisses: r.ruleMisses,
		Base:  &levels.Side{Sig: in.Base.SigAs(bfn, orName(movedFrom, in.Name)), S: bfn.S, E: bfn.E, Levels: map[int][]*Line{1: b1, 2: b2, 3: b3}, Code: slice(BS.lines, 1, bfn.E)},
		Head:  &levels.Side{Sig: in.Head.SigAs(hfn, in.Name), S: hfn.S, E: hfn.E, Levels: map[int][]*Line{1: h1, 2: h2, 3: h3}, Code: slice(H.lines, 1, hfn.E)},
		Added: sortedKeys(m.Added), Deleted: sortedKeys(m.Deleted), Hunks: m.Hunks, H2B: h2b, P2B: levels.IntMap{}, Aligned: aligned,
	}
	if in.BaseFile != "" && in.BaseFile != in.File {
		d.BaseFile = in.BaseFile
	}
	for n, o := range p2b {
		if n >= hfn.S && n <= hfn.E {
			d.P2B[n] = o
		}
	}
	for _, lv := range [][3][]*Line{sides[0].lv, sides[1].lv} {
		for _, ls := range lv {
			for _, l := range ls {
				l.AlignedBefore = false
			}
		}
	}
	r.deltas(d, BS, rng, textOf)
	r.deltas(d, H, rng, textOf)
	d.Stats = r.stats
	r.log("%s: P3 %d/%d, P2 %d/%d, P1 %d/%d; model calls %d, cached answers %d, fallbacks %d, rule misses %d, frozen lines %d; cost $%.2f", in.Name, len(b3), len(h3), len(b2), len(h2), len(b1), len(h1), r.stats.Calls, r.stats.Cached, len(r.fallbacks), len(r.ruleMisses), r.stats.Frozen, r.stats.Cost)
	return d, nil
}

func orName(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// jsRound is Math.round.
func jsRound(x float64) int { return int(math.Floor(x + 0.5)) }

func sortedKeys(m map[int]bool) []int {
	var out []int
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

var reCallsProblem = regexp.MustCompile(`^calls "([^"]+)\(\.\.\.\)"`)

var (
	reStaleProblem = regexp.MustCompile(`names "([^"]+)", which only the old version has`)
	// reCodeName is a name only code writes: a.b, snake_case or camelCase
	reCodeName   = regexp.MustCompile(`[.\w$]\.[\w$]|_|[a-z0-9][A-Z]`)
	reSpaces     = regexp.MustCompile(`\s{2,}`)
	reSpaceComma = regexp.MustCompile(`\s+,|,(?:\s*,)+`)
	reOpenComma  = regexp.MustCompile(`([(\[{])\s*,\s*`)
	reCommaClose = regexp.MustCompile(`\s*,\s*([)\]}])`)
)

// dropWord takes word out of text where it stands whole: an item of a list ("a, word, b") leaves with its comma,
// and a word inside a phrase ("set error to word if live") becomes "…", so the phrase does not read as another
// one. It tidies the spaces and commas it leaves.
func dropWord(text, word string) string {
	q := regexp.QuoteMeta(word)
	item := regexp.MustCompile(`(^|[,([{]\s*)` + q + `(\s*(?:[,)\]}]|$))`)
	for item.MatchString(text) {
		text = item.ReplaceAllString(text, "$1$2")
	}
	text = regexp.MustCompile(`(^|[^\w$.])`+q+`([^\w$]|$)`).ReplaceAllString(text, "$1…$2")
	text = reSpaceComma.ReplaceAllString(reSpaces.ReplaceAllString(text, " "), ",")
	text = reOpenComma.ReplaceAllString(reCommaClose.ReplaceAllString(text, "$1"), "$1")
	return strings.Trim(strings.TrimSpace(text), ",")
}

// repair applies the guarantees that hold after all retries: no invented names, no invented calls, no dropped
// operators, and the changed names and spans shown (as a comment when the text still leaves them out).
func (r *run) repair(S *side, lv [3][]*Line) {
	// rule 2, guaranteed: no invented names left at any level
	for _, ls := range lv {
		for _, l := range ls {
			if t := PlainWords(l.Text, S.ctx); t != l.Text {
				l.Text, l.Plain = t, true
			}
		}
	}
	// own side, guaranteed for calls and keys: "f(args)" where the code under it never calls f becomes "f of args",
	// and a key the object under it does not have leaves its {…}
	for _, ls := range lv {
		for _, l := range ls {
			if l.Fixed {
				continue
			}
			// each fix is made on the text as the one before left it: the problems are found again after each
			for range 8 {
				before := l.Text
				for _, p := range OwnSide(S.ctx, l.Text, S.lines, l.S, l.E) {
					if r.fixOwn(S, l, p) && l.Text != before {
						break
					}
				}
				if l.Text == before {
					break
				}
			}
		}
	}
	dropStale(S, lv)
	// operators, guaranteed: a line that still drops one gets the code form as a comment
	for _, ls := range lv {
		for _, l := range ls {
			if l.Fixed {
				continue
			}
			if lost := DroppedOperators(S.ctx.Lex, Untag(l.Text), S.lines, l.S, l.E, S.ctx.Changed); len(lost) > 0 {
				var codes []string
				for _, o := range lost {
					codes = append(codes, o.Code)
				}
				l.Text = l.Text + "  # " + strings.Join(codes, ", ")
				l.Named = true
			}
		}
	}
	// rule 3, guaranteed: 2 changed names per line at level 3, 1 at levels 2 and 1
	EnforceNames(S.ctx, S.lines, lv[2], 2)
	EnforceNames(S.ctx, S.lines, lv[1], 1)
	EnforceNames(S.ctx, S.lines, lv[0], 1)
}

// dropStale is repair's guarantee on stale names: on the new version, a code name only the old code has leaves
// the line.
func dropStale(S *side, lv [3][]*Line) {
	// stale names, guaranteed on the new version: a code name only the old code has leaves the line. The check
	// reads the line's own range, which stops where a parent's children start; a name the new function still has
	// anywhere ("<ul> of pullRequests" over a .map on the child lines) is not stale, and stays
	fs, fe := 0, 0
	for _, ls := range lv {
		for _, l := range ls {
			if l.S >= 1 && (fs == 0 || l.S < fs) {
				fs = l.S
			}
			fe = max(fe, l.E)
		}
	}
	fnCode := strings.ToLower(text(S.lines, fs, fe))
	for _, ls := range lv {
		for _, l := range ls {
			for range 4 {
				ps := StaleProblems(S.tag, []*Line{l}, []*Line{{S: l.S, E: l.E}}, S.lines, S.ctx.OtherText)
				m := reStaleProblem.FindStringSubmatch(strings.Join(ps, "\n"))
				// a plain word ("every minute") may describe the new code too: only a code name is taken out
				if m == nil || !reCodeName.MatchString(m[1]) || fs > 0 && inCode(fnCode, strings.ToLower(m[1])) {
					break
				}
				l.Text, l.Plain = dropWord(l.Text, m[1]), true
			}
		}
	}
}

// inCode reports name in lower-cased code: a dotted chain as written, else a whole word.
func inCode(code, name string) bool {
	if strings.Contains(name, ".") {
		return strings.Contains(code, name)
	}
	return HasTok(code, name)
}

// fixOwn makes the repair for one of OwnSide's problems on l, and reports that it is one repair knows.
func (r *run) fixOwn(S *side, l *Line, p string) bool {
	if k := reKeyProblem.FindStringSubmatch(p); k != nil {
		l.Text, l.Plain = dropKey(l.Text, k[1]), true
		return true
	}
	if k := reValueProblem.FindStringSubmatch(p); k != nil {
		l.Text, l.Plain = dropValue(l.Text, k[1], k[2]), true
		return true
	}
	if k := reTargetProblem.FindStringSubmatch(p); k != nil {
		re := regexp.MustCompile(`^(\s*)` + regexp.QuoteMeta(k[2]) + `(\s*=)`)
		l.Text, l.Plain = re.ReplaceAllString(l.Text, "${1}"+k[3]+"${2}"), true
		return true
	}
	if k := reAttrValProblem.FindStringSubmatch(p); k != nil {
		l.Text, l.Plain = strings.Replace(l.Text, k[1]+"="+k[2], k[1], 1), true
		return true
	}
	if k := reUsesTextProblem.FindStringSubmatch(p); k != nil {
		l.Text, l.Plain = strings.Replace(l.Text, "uses "+k[1], k[2], 1), true
		return true
	}
	if k := reArgProblem.FindStringSubmatch(p); k != nil {
		l.Text, l.Plain = elideArgs(l.Text, k[1], k[2], plainLines(S.ctx.Lex, slice(S.lines, l.S, l.E))), true
		return true
	}
	m := reCallsProblem.FindStringSubmatch(p)
	if m == nil {
		return false
	}
	re := regexp.MustCompile(regexp.QuoteMeta(m[1]) + `\s*\(([^()]*)\)`)
	if loc := re.FindStringSubmatchIndex(l.Text); loc != nil {
		l.Text = l.Text[:loc[0]] + lastPart(m[1]) + " of " + l.Text[loc[2]:loc[3]] + l.Text[loc[1]:]
	}
	l.Plain = true
	return true
}

var (
	reCalledChain = regexp.MustCompile(`[A-Za-z_$][\w$]*(?:\??\.[A-Za-z_$][\w$]*)+`)
	reQuoteEnds   = regexp.MustCompile(`^"|"$`)
)

// chainsIn lists the chains a.b.c in t, each with whether it is called (followed by "(").
func chainsIn(t string) (called, values []string) {
	for i := 0; i < len(t); {
		if !js.IsIdentStart(t[i]) {
			i++
			continue
		}
		loc := reCalledChain.FindStringIndex(t[i:])
		if loc == nil || loc[0] != 0 {
			i++
			continue
		}
		end := i + loc[1]
		q := skipSpace(t, end)
		if q < len(t) && t[q] == '(' {
			called = append(called, t[i:end])
			i = end
			continue
		}
		// (?![\w$.?(]|\s*\(): a value, when nothing follows that continues it
		if end == len(t) || !(js.IsWord(t[end]) || t[end] == '.' || t[end] == '?' || t[end] == '(') {
			values = append(values, t[i:end])
			i = end
			continue
		}
		i++
	}
	return called, values
}

// deltas records what changed under each line, for a "•" line (same text both sides) to say it: the changed
// values (spans) and the names this side added or removed, each at most once, the ones the line shows left out.
func (r *run) deltas(d *levels.Data, S *side, rng map[string][2]int, textOf func(string, int, int) string) {
	sd := d.SideOf(S.tag)
	hunkCtx := *S.ctx
	hunkCtx.HunkOther = Rule3Other(S.ctx.Lex, "hunk", d.Hunks, textOf, S.tag, rng)
	for _, k := range []int{1, 2, 3} {
		for _, l := range sd.Levels[k] {
			var vals []string
			for _, sp := range S.ctx.Spans {
				if sp.N >= l.S && sp.N <= l.E {
					vals = append(vals, sp.need()...)
				}
			}
			var under []string
			for n := l.S; n <= l.E; n++ {
				if S.ctx.Changed[n] {
					under = append(under, lineAt(S.lines, n))
				}
			}
			u := strings.Join(under, "\n")
			var names []string
			for _, t := range ChangedTokens(&hunkCtx, S.lines, l.S, l.E) {
				names = append(names, reQuoteEnds.ReplaceAllString(t, ""))
			}
			// a dotted name stays whole (selection.queues, not selection, queues); a chain that is called, like
			// this.ctx.storage.get(...), is how a value is read, not the value: left out, with its parts
			called, values := chainsIn(u)
			calledParts := map[string]bool{}
			for _, c := range called {
				for _, p := range reCalledCall.Split(c, -1) {
					calledParts[p] = true
				}
			}
			names = filter(names, func(x string) bool { return !calledParts[x] || plainUse(u, x) })
			for _, c := range values {
				parts := reCalledCall.Split(c, -1)
				hit := false
				for _, p := range parts {
					if js.Contains(names, p) {
						hit = true
					}
				}
				if hit {
					rest := filter(names, func(x string) bool { return !js.Contains(parts, x) })
					names = append([]string{strings.ReplaceAll(c, "?.", ".")}, rest...)
				}
			}
			var delta []string
			for _, t := range js.Uniq(append(append([]string{}, vals...), names...)) {
				if !HasTok(Untag(l.Text), t) {
					delta = append(delta, t)
				}
			}
			if len(delta) > 3 {
				delta = delta[:3]
			}
			if len(delta) > 0 {
				l.Delta = delta
				continue
			}
			// nothing to name: the first changed code line itself, shortened
			for n := l.S; n <= l.E; n++ {
				if S.ctx.Changed[n] && !IsComment(S.ctx.Lex, lineAt(S.lines, n)) {
					if l.DeltaCode != "" {
						l.DeltaCode = strings.TrimSuffix(l.DeltaCode, "…") + "…" // more than this line changed
						break
					}
					l.DeltaCode = js.Short(js.Collapse(js.Trim(lineAt(S.lines, n))), 40)
				}
			}
		}
	}
}

// plainUse is (^|[^\w$.])x(?![\w$]|\s*[.(]): x used as a value, not called and not the start of a chain.
func plainUse(t, x string) bool {
	for i := 0; i <= len(t)-len(x); {
		k := strings.Index(t[i:], x)
		if k < 0 {
			return false
		}
		p := i + k
		e := p + len(x)
		if (p == 0 || !(js.IsWord(t[p-1]) || t[p-1] == '.')) && !(e < len(t) && js.IsWord(t[e])) {
			q := skipSpace(t, e)
			if !(q < len(t) && (t[q] == '.' || t[q] == '(')) {
				return true
			}
		}
		i = p + 1
	}
	return false
}

// buildOneSided builds a function that is new (only head) or deleted (only base): the levels of that side, with no
// change rules (all of it is new or removed), and every line marked "+" or "−".
func (r *run) buildOneSided(in Input, bfn, hfn *lang.Fn) (*levels.Data, error) {
	tag, fn, file := "head", hfn, in.Head
	if hfn == nil {
		tag, fn, file = "base", bfn, in.Base
	}
	path := in.File
	if tag == "base" && in.BaseFile != "" {
		path = in.BaseFile
	}
	S := &side{tag: tag, file: path, lines: file.Lines()}
	t := text(S.lines, fn.S, fn.E)
	S.ctx = &Ctx{Lex: file.Lexicon(), Tag: tag, Changed: map[int]bool{}, OtherNames: NewNames(nil), OtherLits: NewNames(nil), FnNames: CodeNames(file.Lexicon(), t), FileNames: RawNames(strings.Join(S.lines, "\n"))}
	slots := file.Skeleton(fn, S)
	S.ctx.Slots = slots
	if err := r.phraseSlots(S, slots, nil); err != nil {
		return nil, err
	}
	l3 := asLevel(slots)
	l2 := r.rewrite(S, l3, max(6, jsRound(float64(len(l3))*0.55)), "P3", nil, 70)
	l1 := r.rewrite(S, l2, max(4, jsRound(float64(len(l2))*0.45)), "P2", nil, 56)
	r.verify(S, [3][]*Line{l1, l2, l3}, nil)
	read := textsOf([3][]*Line{l1, l2, l3})
	r.repair(S, [3][]*Line{l1, l2, l3})
	r.verify(S, [3][]*Line{l1, l2, l3}, editedSince(read, [3][]*Line{l1, l2, l3}))
	for _, ls := range [][]*Line{l1, l2, l3} {
		for _, l := range ls {
			l.AlignedBefore = false
		}
	}
	var lines []int
	for n := fn.S; n <= fn.E; n++ {
		lines = append(lines, n)
	}
	sd := &levels.Side{Sig: file.SigAs(fn, in.Name), S: fn.S, E: fn.E, Levels: map[int][]*Line{1: l1, 2: l2, 3: l3}, Code: slice(S.lines, 1, fn.E)}
	d := &levels.Data{File: in.File, Fn: in.Name, PR: levels.PR(in.PR), Rule3: r.Rule3, Fallbacks: r.fallbacks, RuleMisses: r.ruleMisses,
		Base: levels.Empty(), Head: levels.Empty(), Added: []int{}, Deleted: []int{}, H2B: levels.IntMap{}, P2B: levels.IntMap{}, Aligned: []string{}}
	if in.Map != nil {
		d.Hunks = in.Map.Hunks
	}
	if d.Hunks == nil {
		d.Hunks = []levels.Hunk{}
	}
	if tag == "head" {
		d.Status, d.Head, d.Added = "new", sd, lines
	} else {
		d.Status, d.Base, d.Deleted = "deleted", sd, lines
	}
	if in.BaseFile != "" && in.BaseFile != in.File {
		d.BaseFile = in.BaseFile
	}
	d.Stats = r.stats
	r.log("%s (%s): P3 %d, P2 %d, P1 %d; model calls %d, cached answers %d; cost $%.2f", in.Name, d.Status, len(l3), len(l2), len(l1), r.stats.Calls, r.stats.Cached, r.stats.Cost)
	return d, nil
}
