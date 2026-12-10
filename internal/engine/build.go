package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

// Version names the rules and prompts; model answers are cached under it.
const Version = "pseudo-v3"

// Builder builds functions. It is safe to use from several goroutines; each Build has its own state.
type Builder struct {
	Model   model.Asker
	Cache   *model.Cache
	Prompts *prompts.Set
	Rule3   string // fn (default), hunk or moved
	Log     func(string)
}

// Input is one function to build.
type Input struct {
	Name     string // the function's name (head's, or base's for a deleted function)
	File     string // the head path (the base path for a deleted file)
	BaseFile string // the base path, when the file was renamed
	PR       string
	Base     lang.File // nil when the file is new
	Head     lang.File // nil when the file is deleted
	Map      *gitx.LineMap
	Prior    *levels.Data // an earlier build of this function: its lines stay where still valid (freeze)
	Status   string       // "new" or "deleted" builds only that side; else both sides are looked for
}

// side is one version of the function while it is built.
type side struct {
	tag    string
	file   string
	lines  []string
	ctx    *Ctx
	edges  map[int]bool // the lines a change of either version starts at, or ends right before
	opened map[int]bool // the lines of functions that the other version opens
	base   *side        // head only: the base side, whose lines the head keeps the words of (basewords.go)
	toBase map[int]int  // head only: a head code line's base line, unchanged (h2b) or paired (p2b)
}

// Changed reports a line whose code changed: a comment or a blank line is no code.
func (s *side) Changed(n int) bool {
	return s.ctx.Changed[n] && !IsComment(s.ctx.Lex, lineAt(s.lines, n))
}

func (s *side) Edge(n int) bool { return s.edges[n] }

func (s *side) Opened(n int) bool { return s.opened[n] }

func (s *side) ChangedTokens(a, b int) []string { return ChangedTokens(s.ctx, s.lines, a, b) }

type run struct {
	*Builder
	name         string
	prior        *levels.Data
	stats        levels.Stats
	fallbacks    []string
	ruleMisses   []string
	lastProblems []string
}

func (r *run) log(format string, a ...any) {
	if r.Log != nil {
		r.Log(fmt.Sprintf(format, a...))
	}
}

func (r *run) key(parts ...string) string { return model.KeyFor(r.Model, Version, parts...) }

// sideKey is key, with the side's language when its lexicon has an ID.
func (r *run) sideKey(S *side, parts ...string) string {
	if id := S.ctx.Lex.ID; id != "" {
		parts = append(parts, "lang:"+id)
	}
	return r.key(parts...)
}

func (r *run) ask(prompt string) (string, error) {
	ans, cost, err := r.Model.Ask(prompt)
	r.stats.Cost += cost
	r.stats.Calls++
	return ans, err
}

// FirstJSON is the JSON value in a model answer: from the first open bracket to the first close bracket that
// makes it parse, so text after the JSON (which may hold brackets of its own) does not break it.
func FirstJSON(text string, open, close byte) (any, bool) {
	a := strings.IndexByte(text, open)
	if a < 0 {
		return nil, false
	}
	for b := strings.IndexByte(text[a:], close); b >= 0; {
		var v any
		if json.Unmarshal([]byte(text[a:a+b+1]), &v) == nil {
			return v, true
		}
		n := strings.IndexByte(text[a+b+1:], close)
		if n < 0 {
			break
		}
		b = b + 1 + n
	}
	return nil, false
}

// ---------- level 3: phrases for the skeleton ----------

var (
	reBacktick = regexp.MustCompile("`")
	reCondBody = regexp.MustCompile(`\b(throw|return)\b|:`)
)

func (r *run) passes(S *side, sl *lang.Slot) bool {
	t := lang.Render(sl)
	return len(TokenRules(t, S.ctx, S.lines, sl.S, sl.E, 2)) == 0 && js.Len(sl.Phrase) <= 55 && !strings.Contains(sl.Phrase, ";") && !(sl.Prior != "" && len(LostWords(sl.Prior, t)) > 0)
}

func (r *run) phraseSlots(S *side, slots, baseSlots []*lang.Slot) error {
	r.freezeSlots(S, slots)
	// head: a slot with the same code as a base slot keeps the base phrase, no model
	if baseSlots != nil {
		for _, sl := range slots {
			if sl.Text != "" {
				continue
			}
			for _, b := range baseSlots {
				if b.Kind == sl.Kind && slotCode(b) == slotCode(sl) {
					sl.Phrase, sl.HasPhrase, sl.Reused = b.Phrase, b.HasPhrase, true
					break
				}
			}
		}
	}
	// a short plain statement is its own phrase: no model, and the same words every time
	for _, sl := range slots {
		if sl.Text == "" && !sl.HasPhrase {
			if p := S.ctx.Lex.SimplePhrase(sl); p != "" {
				sl.Phrase, sl.HasPhrase = p, true
			}
		}
	}
	slotKey := func(sl *lang.Slot) string { return r.sideKey(S, "phrase", sl.Kind, js.Norm(sl.Code), sl.Exit) }
	if baseSlots != nil {
		// a head phrase is asked to keep the base phrase's words: its answer depends on the base, and an answer
		// from before that rule does not hold it
		bt := S.baseTexts(asLevel(baseSlots), asLevel(slots))
		slotKey = func(sl *lang.Slot) string {
			return r.sideKey(S, "phrase", sl.Kind, js.Norm(sl.Code), sl.Exit, BaseWordsKey, bt[slotIndex(slots, sl)])
		}
	}
	for _, sl := range slots {
		if sl.Text != "" || sl.HasPhrase {
			continue
		}
		if v, ok := r.Cache.Get(slotKey(sl)); ok {
			var p string
			if json.Unmarshal(v, &p) == nil {
				sl.Phrase, sl.HasPhrase = p, true
				if r.passes(S, sl) {
					r.stats.Cached++
				} else {
					sl.Phrase, sl.HasPhrase = "", false
				}
			}
		}
	}
	var todo []*lang.Slot
	for _, sl := range slots {
		if sl.Text == "" && !sl.HasPhrase {
			todo = append(todo, sl)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	defer func() {
		for _, sl := range todo {
			if sl.HasPhrase && sl.Phrase != "" && sl.Phrase != "…" && r.passes(S, sl) {
				r.Cache.Put(slotKey(sl), sl.Phrase)
			}
		}
	}()
	if err := r.askPhrases(S, todo, baseSlots); err != nil {
		return err
	}
	// last guarantee: a phrase that still lost the earlier line's words is the earlier line again
	for _, sl := range todo {
		if sl.Prior != "" && sl.HasPhrase && sl.Phrase != "" && len(LostWords(sl.Prior, lang.Render(sl))) > 0 {
			sl.Text = Untag(sl.Prior)
			sl.KeptPrior = true
			r.ruleMisses = append(r.ruleMisses, fmt.Sprintf(`%s %s: kept the earlier "%s"`, S.tag, sl.ID, js.Short(sl.Text, 40)))
		}
	}
	return nil
}

func indent(n int) string { return strings.Repeat("  ", max(n, 0)) }

func (r *run) askPhrases(S *side, todo, baseSlots []*lang.Slot) error {
	P := r.Prompts
	ref := ""
	if baseSlots != nil {
		var b []string
		for _, s := range baseSlots {
			b = append(b, "  "+indent(s.Depth-1)+lang.Render(s))
		}
		ref = "\nThe base version of this function was written like this (reuse its wording where the code does the same thing):\n" + strings.Join(b, "\n") + "\n"
	}
	var bLines []*Line
	at := map[*lang.Slot]int{}
	var bt map[int]string
	if baseSlots != nil {
		bLines = asLevel(baseSlots)
		bt = S.baseTexts(bLines, asLevel(S.ctx.Slots))
		for j, sl := range S.ctx.Slots {
			at[sl] = j
		}
	}
	var body []string
	for _, sl := range todo {
		head := sl.ID + " (" + sl.Kind
		if sl.Exit != "" {
			head += ", body: " + sl.Exit
		}
		head += ") — write " + P.Kinds[sl.Kind]
		if sl.Prior != "" {
			head += ` (an earlier version said "` + Untag(sl.Prior) + `": keep every step and name it says, change only what the rules need)`
		} else if j, ok := at[sl]; ok {
			if t := bt[j]; t != "" {
				head += ` (the base version said "` + t + `": keep its words, change only what the code change needs)`
			}
		}
		var code []string
		for _, l := range strings.Split(sl.Code, "\n") {
			code = append(code, "    | "+l)
		}
		body = append(body, head+":\n"+strings.Join(code, "\n"))
	}
	intro := strings.NewReplacer("{FILE}", S.file, "{NAME}", r.name).Replace(P.Phrases)
	prompt := P.Style + "\n\n" + intro + "\n" + ref + "\nSlots:\n" + strings.Join(body, "\n\n") + "\n\nAnswer with only a JSON object mapping slot id to phrase."
	q := prompt
	honestPhrase := map[*lang.Slot]string{} // the last phrase of a slot that broke no rule but base words
	softOnly := false                       // the last answer broke only base words: it can stand as it is
	for attempt := 0; attempt < 3; attempt++ {
		ans, err := r.ask(q)
		if err != nil {
			if softOnly {
				// the retry was only for wording: an honest answer is not lost to a failed call
				r.log("%s phrases: asking again for base words failed (%v); keeping the honest phrases", S.tag, err)
				return nil
			}
			return err
		}
		got := map[string]any{}
		if v, ok := FirstJSON(ans, '{', '}'); ok {
			if m, ok := v.(map[string]any); ok {
				got = m
			}
		} else {
			r.log("%s phrases: answer was not JSON, asking again", S.tag)
		}
		for _, sl := range todo {
			if p, ok := got[sl.ID].(string); ok && p != "" {
				sl.Phrase, sl.HasPhrase = js.Trim(js.Collapse(reBacktick.ReplaceAllString(p, ""))), true
			}
		}
		type why struct {
			sl *lang.Slot
			p  []string
		}
		var whys []why
		softOnly = true
		mine := map[*lang.Slot]bool{}
		for _, sl := range todo {
			mine[sl] = true
		}
		baseLost := map[*lang.Slot]string{}
		if baseSlots != nil && attempt < baseTries {
			for j, p := range S.baseWordProblems(bLines, asLevel(S.ctx.Slots), func(j int) bool { return mine[S.ctx.Slots[j]] && S.ctx.Slots[j].HasPhrase }) {
				baseLost[S.ctx.Slots[j]] = p
			}
		}
		for _, sl := range todo {
			var p []string
			if !sl.HasPhrase || sl.Phrase == "" {
				p = append(p, "missing")
				softOnly = false
			} else {
				if js.Len(sl.Phrase) > 55 {
					p = append(p, "over 45 characters")
				}
				if strings.Contains(sl.Phrase, ";") {
					p = append(p, `chains steps with ";"`)
				}
				if (sl.Kind == "guard" || sl.Kind == "if") && reCondBody.MatchString(sl.Phrase) {
					p = append(p, "the condition contains its body")
				}
				p = append(p, TokenRules(lang.Render(sl), S.ctx, S.lines, sl.S, sl.E, 2)...)
				if sl.Prior != "" {
					if lost := LostWords(sl.Prior, lang.Render(sl)); len(lost) > 0 {
						if len(lost) > 4 {
							lost = lost[:4]
						}
						p = append(p, fmt.Sprintf("drops %s from the earlier version; keep them", quoteAll(lost)))
					}
				}
				if len(p) == 0 {
					honestPhrase[sl] = sl.Phrase
				} else {
					softOnly = false
				}
				if len(p) == 0 && baseLost[sl] != "" {
					p = append(p, baseLost[sl])
					r.log("%s %s: base words: %s", S.tag, sl.ID, baseLost[sl])
				}
			}
			if len(p) > 0 {
				whys = append(whys, why{sl, p})
			}
		}
		if len(whys) == 0 {
			return nil
		}
		r.lastProblems = nil
		var again []string
		for _, w := range whys {
			r.lastProblems = append(r.lastProblems, fmt.Sprintf("%s %s: %s", S.tag, w.sl.ID, strings.Join(w.p, "; ")))
			again = append(again, fmt.Sprintf(`%s: "%s" — %s`, w.sl.ID, w.sl.Phrase, strings.Join(w.p, "; ")))
		}
		r.log("%s phrases: %d broke the rules, asking again", S.tag, len(whys))
		q = prompt + "\n\nThese phrases broke the rules. Rewrite only these:\n" + strings.Join(again, "\n") + "\nAnswer with a JSON object for just these ids."
	}
	// a slot whose last phrase broke a hard rule keeps its earlier phrase that broke none
	var misses []string
	for _, m := range r.lastProblems {
		restored := false
		for sl, p := range honestPhrase {
			if strings.HasPrefix(m, S.tag+" "+sl.ID+": ") {
				sl.Phrase, restored = p, true
			}
		}
		if !restored {
			misses = append(misses, m)
		}
	}
	for _, sl := range todo {
		if !sl.HasPhrase {
			sl.Phrase, sl.HasPhrase = "…", true
		}
	}
	r.ruleMisses = append(r.ruleMisses, misses...)
	return nil
}

func asLevel(slots []*lang.Slot) []*Line {
	var out []*Line
	for _, sl := range slots {
		l := &Line{Indent: sl.Depth - 1, Text: lang.Render(sl), S: sl.S, E: sl.E, From: -1, To: -1}
		if sl.Aligned {
			l.Aligned, l.AlignedBefore = true, true
		}
		out = append(out, l)
	}
	return out
}

// ---------- freeze: keep an earlier build's lines, so a rebuild only rewrites what a rule change touched ----------

// freezeSlots keeps, at level 3, the earlier build's line for a slot with the same code range.
func (r *run) freezeSlots(S *side, slots []*lang.Slot) {
	if r.prior == nil {
		return
	}
	ps := r.prior.SideOf(S.tag)
	if ps == nil {
		return
	}
	for _, sl := range slots {
		if sl.Text != "" {
			continue
		}
		var p *Line
		for _, l := range ps.Levels[3] {
			if l.S == sl.S && l.E == sl.E && l.Indent == sl.Depth-1 {
				p = l
				break
			}
		}
		if p == nil {
			continue
		}
		t := Untag(p.Text)
		wordingOk := len(OwnSide(S.ctx, t, S.lines, sl.S, sl.E)) == 0
		for _, o := range DroppedOperators(S.ctx.Lex, t, S.lines, sl.S, sl.E, S.ctx.Changed) {
			if !strings.Contains(p.Text, o.Code) {
				wordingOk = false
			}
		}
		sl.Prior = p.Text
		if ((p.Named || p.Plain || p.Aligned) && wordingOk) || len(TokenRules(t, S.ctx, S.lines, sl.S, sl.E, 2)) == 0 {
			sl.Text, sl.Frozen = t, true
			sl.Aligned, sl.AlignedBefore = p.Aligned, p.Aligned
			r.stats.Frozen++
		}
	}
}

// frozen is the earlier build's lines at one level that are kept, and those a rule rejected (rewritten from their
// wording).
type frozen struct {
	lines    []*Line
	rejected []*Line
}

// span is the code range under lower lines from..to.
func span(lower []*Line, from, to int) (int, int) {
	s, e := lower[from].S, math.MinInt
	for i := from; i <= to && i < len(lower); i++ {
		e = max(e, lower[i].E)
	}
	return s, e
}

func (r *run) frozenLines(S *side, lower []*Line, label string, maxLen int) *frozen {
	out := &frozen{}
	if r.prior == nil || r.prior.SideOf(S.tag) == nil {
		return out
	}
	k := 1
	if label == "P3" {
		k = 2
	}
	ps := r.prior.SideOf(S.tag)
	strip := func(ls []*Line, ranged bool) []*Line {
		var o []*Line
		for _, l := range ls {
			if ranged && l.From < 0 {
				continue
			}
			c := *l
			c.Text = Untag(l.Text)
			o = append(o, &c)
		}
		return o
	}
	cand := FixedFromBase(lower, strip(ps.Levels[k+1], false), strip(ps.Levels[k], true))
	keep := func(f Fixed) bool {
		s, e := span(lower, f.Line.From, f.Line.To)
		if f.Src.Fixed {
			return true
		}
		// an earlier build's line over code this change rewrote may name what only the old version has
		c0 := *f.Line
		c0.Fixed, c0.Frozen = false, false
		if len(StaleProblems(S.tag, []*Line{&c0}, lower[f.Line.From:f.Line.To+1], S.lines, S.ctx.OtherText)) > 0 {
			return false
		}
		if f.Src.Named || f.Src.Plain || f.Src.Aligned {
			if len(OwnSide(S.ctx, f.Line.Text, S.lines, s, e)) > 0 {
				return false
			}
			for _, o := range DroppedOperators(S.ctx.Lex, f.Line.Text, S.lines, s, e, S.ctx.Changed) {
				if !strings.Contains(f.Src.Text, o.Code) {
					return false
				}
			}
			return true
		}
		c := *f.Line
		c.Fixed = false
		return len(TokenRules(f.Line.Text, S.ctx, S.lines, s, e, 1)) == 0 && len(LineRules([]*Line{&c}, lower, maxLen)) == 0
	}
	for _, f := range cand {
		if keep(f) {
			l := *f.Line
			l.Fixed, l.Plain, l.Aligned, l.AlignedBefore, l.Frozen, l.Checked = f.Src.Fixed, f.Src.Plain, f.Src.Aligned, f.Src.Aligned, true, f.Src.Checked
			out.lines = append(out.lines, &l)
		} else {
			out.rejected = append(out.rejected, &Line{From: f.Line.From, To: f.Line.To, Indent: f.Line.Indent, Text: f.Src.Text})
		}
	}
	return out
}

// ---------- levels 2 and 1: rewrite a level into fewer lines ----------

func withRange(l *Line, lower []*Line) *Line {
	c := *l
	c.S, c.E = span(lower, l.From, l.To)
	return &c
}

func fallback(lower []*Line) []*Line {
	var out []*Line
	for i, l := range lower {
		out = append(out, &Line{From: i, To: i, Indent: l.Indent, Text: l.Text, S: l.S, E: l.E, Fallback: true})
	}
	return out
}

type baseRef struct{ lower, upper []*Line }

func pairsJSON(ls []*Line, ranged bool) string {
	var v [][]any
	for _, l := range ls {
		if ranged {
			v = append(v, []any{l.From, l.To, l.Indent, l.Text})
		} else {
			v = append(v, []any{l.Indent, l.Text})
		}
	}
	if v == nil {
		v = [][]any{}
	}
	return js.Stringify(v)
}

type cachedLine struct {
	From   int    `json:"from"`
	To     int    `json:"to"`
	Indent int    `json:"indent"`
	Text   string `json:"text"`
	Fixed  bool   `json:"fixed,omitempty"`
}

func (r *run) rewrite(S *side, lower []*Line, target int, label string, ref *baseRef, maxLen int) []*Line {
	// a level of three lines or fewer has nothing to fold: the level above is the same lines
	if len(lower) <= 3 {
		var out []*Line
		for i, l := range lower {
			out = append(out, &Line{From: i, To: i, Indent: l.Indent, Text: l.Text, S: l.S, E: l.E, Fixed: l.Fixed, Named: l.Named, Plain: l.Plain, Aligned: l.Aligned})
		}
		return out
	}
	if r.prior != nil && r.prior.SideOf(S.tag) != nil {
		fz := r.frozenLines(S, lower, label, maxLen)
		ranged := func(ls []*Line) []*Line {
			var out []*Line
			for _, l := range ls {
				c := withRange(l, lower)
				c.Frozen = false
				out = append(out, c)
			}
			return out
		}
		r.stats.Frozen += len(fz.lines)
		if len(Check(fz.lines, lower)) == 0 {
			return ranged(fz.lines)
		}
		out, err := r.rewriteUncached(S, lower, target, label, ref, maxLen, fz.lines, fz.rejected)
		if err != nil {
			r.fallbacks = append(r.fallbacks, fmt.Sprintf("%s %s: %v", S.tag, label, err))
			r.log("%s %s: falling back to the level below (%v)", S.tag, label, err)
			return fallback(lower)
		}
		// last guarantee: a rewritten line that still lost the earlier line's words is the earlier line again
		for _, p := range fz.rejected {
			var cover []int
			for i, l := range out {
				if l.From >= p.From && l.To <= p.To {
					cover = append(cover, i)
				}
			}
			if len(cover) == 0 || out[cover[0]].From != p.From || out[cover[len(cover)-1]].To != p.To {
				continue
			}
			var texts []string
			for _, i := range cover {
				texts = append(texts, out[i].Text)
			}
			if len(LostWords(p.Text, strings.Join(texts, " "))) == 0 {
				continue
			}
			kept := &Line{From: p.From, To: p.To, Indent: p.Indent, Text: Untag(p.Text), Named: true}
			out = append(out[:cover[0]], append([]*Line{kept}, out[cover[0]+len(cover):]...)...)
			r.ruleMisses = append(r.ruleMisses, fmt.Sprintf(`%s %s: kept the earlier "%s"`, S.tag, label, js.Short(Untag(p.Text), 40)))
		}
		return ranged(out)
	}
	refKey := ""
	if ref != nil {
		refKey = "[" + pairsJSON(ref.lower, false) + "," + pairsJSON(ref.upper, true) + "]"
	}
	if ref != nil {
		refKey += BaseWordsKey
	}
	key := r.sideKey(S, "rewrite", label, strconv.Itoa(target), strconv.Itoa(maxLen), pairsJSON(lower, false), refKey)
	tokenOk := func(ls []*Line) bool {
		for _, l := range ls {
			if !l.Fixed && len(TokenRules(l.Text, S.ctx, S.lines, l.S, l.E, 1)) > 0 {
				return false
			}
		}
		return true
	}
	if v, ok := r.Cache.Get(key); ok {
		var cl []cachedLine
		if json.Unmarshal(v, &cl) == nil && len(cl) > 0 {
			var ls []*Line
			valid := true
			for _, c := range cl {
				if c.From < 0 || c.From >= len(lower) || c.To >= len(lower) {
					valid = false
					break
				}
				ls = append(ls, withRange(&Line{From: c.From, To: c.To, Indent: c.Indent, Text: c.Text, Fixed: c.Fixed}, lower))
			}
			if valid && tokenOk(ls) {
				r.stats.Cached++
				return ls
			}
		}
	}
	out, err := r.rewriteUncached(S, lower, target, label, ref, maxLen, nil, nil)
	if err != nil {
		// keep the build: the level becomes a copy of the level below, flagged
		r.fallbacks = append(r.fallbacks, fmt.Sprintf("%s %s: %v", S.tag, label, err))
		r.log("%s %s: falling back to the level below (%v)", S.tag, label, err)
		return fallback(lower)
	}
	if tokenOk(out) {
		var cl []cachedLine
		for _, l := range out {
			cl = append(cl, cachedLine{l.From, l.To, l.Indent, l.Text, l.Fixed})
		}
		r.Cache.Put(key, cl)
	}
	return out
}

func (r *run) rewriteUncached(S *side, lower []*Line, target int, label string, ref *baseRef, maxLen int, fz, prior []*Line) ([]*Line, error) {
	// lines already written: an earlier build's (frozen), then base lines over unchanged lower lines
	var fromBase []Fixed
	if ref != nil {
		fromBase = FixedFromBase(lower, ref.lower, ref.upper)
	}
	fixed := append([]*Line{}, fz...)
	for _, b := range fromBase {
		// a base line is copied only over code this change left alone: lower lines can read the same ("<p>") over
		// changed code, and the copy would then describe what the new code no longer does
		if S.ctx != nil && changedUnder(S.ctx.Changed, lower, b.Line.From, b.Line.To) {
			continue
		}
		overlap := false
		for _, f := range fz {
			if b.Line.From <= f.To && f.From <= b.Line.To {
				overlap = true
			}
		}
		if !overlap {
			fixed = append(fixed, b.Line)
		}
	}
	sort.SliceStable(fixed, func(a, b int) bool { return fixed[a].From < fixed[b].From })
	covered := map[int]bool{}
	for _, f := range fixed {
		for k := f.From; k <= f.To; k++ {
			covered[k] = true
		}
	}
	var gaps [][2]int
	for i := range lower {
		if covered[i] {
			continue
		}
		if n := len(gaps); n > 0 && gaps[n-1][1] == i-1 {
			gaps[n-1][1] = i
		} else {
			gaps = append(gaps, [2]int{i, i})
		}
	}
	if ref != nil {
		r.log("%s %s: %d lines copied from base, %d gaps for the model", S.tag, label, len(fixed), len(gaps))
	}
	if len(gaps) == 0 {
		var out []*Line
		for _, l := range fixed {
			out = append(out, withRange(l, lower))
		}
		return out, nil
	}
	return r.rewriteGaps(S, lower, target, label, ref, maxLen, fixed, gaps, prior)
}

// modelLines reads a model answer as lines; ok is false when it is not an array. A field of the wrong type gets a
// value no check accepts.
func modelLines(v any) ([]*Line, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	num := func(x any) int {
		if f, ok := x.(float64); ok && f == math.Trunc(f) {
			return int(f)
		}
		return math.MinInt32
	}
	var out []*Line
	for _, x := range arr {
		m, _ := x.(map[string]any)
		l := &Line{From: num(m["from"]), To: num(m["to"]), Indent: num(m["indent"])}
		switch t := m["text"].(type) {
		case string:
			l.Text = t
		case nil:
			l.Text = "undefined"
		default:
			b, _ := json.Marshal(t)
			l.Text = string(b)
		}
		out = append(out, l)
	}
	return out, true
}

func (r *run) rewriteGaps(S *side, lower []*Line, target int, label string, ref *baseRef, maxLen int, fixed []*Line, gaps [][2]int, prior []*Line) ([]*Line, error) {
	var numbered []string
	for i, l := range lower {
		t := ChangedTokens(S.ctx, S.lines, l.S, l.E)
		if len(t) > 4 {
			t = t[:4]
		}
		under, _ := MissingSpans(S.ctx.Lex, S.ctx.Spans, "", l.S, l.E)
		var sp []string
		for _, x := range under {
			sp = append(sp, strings.Join(x.need(), " and "))
		}
		if len(sp) > 3 {
			sp = sp[:3]
		}
		line := fmt.Sprintf("%3d  %s%s", i, indent(l.Indent), l.Text)
		if len(t) > 0 {
			v := "added"
			if S.tag == "base" {
				v = "removed"
			}
			line += "      ⟨" + v + ": " + strings.Join(t, ", ") + "⟩"
		}
		if len(sp) > 0 {
			line += "      ⟨changed here: " + strings.Join(sp, "; ") + "⟩"
		}
		numbered = append(numbered, line)
	}
	refText := ""
	if ref != nil {
		var bl, bu []string
		for i, l := range ref.lower {
			bl = append(bl, fmt.Sprintf("%3d  %s%s", i, indent(l.Indent), l.Text))
		}
		for _, l := range ref.upper {
			bu = append(bu, fmt.Sprintf("  [%d-%d] %s%s", l.From, l.To, indent(l.Indent), l.Text))
		}
		refText = "\nThe base version, at the level below and at this level (reuse a base line verbatim when it covers the same lower lines with the same meaning; write new text only where the behavior changed):\nbase lower level:\n" + strings.Join(bl, "\n") + "\nbase at this level:\n" + strings.Join(bu, "\n") + "\n"
	}
	gapNote := ""
	if len(fixed) > 0 {
		var g, f []string
		for _, x := range gaps {
			g = append(g, fmt.Sprintf("%d..%d", x[0], x[1]))
		}
		for _, x := range fixed {
			f = append(f, fmt.Sprintf("  [%d-%d] %s%s", x.From, x.To, indent(x.Indent), x.Text))
		}
		gapNote = "\nSome lines are already written (marked \"fixed\" below). Write new lines ONLY for these ranges of lower lines: " + strings.Join(g, ", ") + ". Your lines must cover exactly those ranges, in order.\nAlready written:\n" + strings.Join(f, "\n")
		if ref != nil {
			var u []string
			for _, x := range ref.upper {
				same := false
				for _, y := range fixed {
					if y.Text == x.Text {
						same = true
					}
				}
				if !same {
					u = append(u, "  "+indent(x.Indent)+x.Text)
				}
			}
			// each gap with the base lines over its code, so the model edits the right line; with no gap over base
			// code (all of it is new), no base line is shown, so the model keeps no removed line's words
			per, found := S.baseForGaps(ref.upper, lower, gaps)
			if found {
				u = per
			}
			if found || S.toBase == nil {
				gapNote += "\nThe base version wrote the changed part like this; keep its words and change only what the code change needs, so each changed line reads as the base line edited:\n" + strings.Join(u, "\n") + "\n"
			}
		}
	}
	priorNote := ""
	if len(prior) > 0 {
		var p []string
		for _, x := range prior {
			p = append(p, fmt.Sprintf("  [%d-%d] %s", x.From, x.To, Untag(x.Text)))
		}
		priorNote = "\nAn earlier version had these lines for some of those ranges. Keep everything each says (every step and name); change only what the rules below need:\n" + strings.Join(p, "\n") + "\n"
	}
	// changed regions keep more detail than the rest: they are what the reviewer reads
	want := target
	if len(fixed) > 0 {
		n := 0
		for _, g := range gaps {
			n += g[1] - g[0] + 1
		}
		want = max(1, int(math.Floor(float64(n)*math.Min(0.8, float64(target)/float64(len(lower))+0.2)+0.5)))
	}
	head := strings.NewReplacer("{NAME}", r.name, "{FILE}", S.file, "{WANT}", strconv.Itoa(want), "{MAXLEN}", strconv.Itoa(maxLen)).Replace(r.Prompts.Rewrite)
	refPart := refText
	if len(fixed) > 0 {
		refPart = ""
	}
	prompt := r.Prompts.Style + "\n\n" + head + "\n" + refPart + gapNote + "\n" + priorNote + label + ":\n" + strings.Join(numbered, "\n") + "\n\nAnswer with only a JSON array of {\"from\": n, \"to\": n, \"indent\": n, \"text\": \"...\"}."
	isCovered := func(i int) bool {
		for _, f := range fixed {
			if i >= f.From && i <= f.To {
				return true
			}
		}
		return false
	}
	finish := func(lines []*Line) []*Line {
		var out []*Line
		for _, l := range lines {
			c := withRange(l, lower)
			ind := math.MaxInt
			for i := l.From; i <= l.To; i++ {
				ind = min(ind, lower[i].Indent)
			}
			c.Indent = ind
			c.Text = reBacktick.ReplaceAllString(l.Text, "")
			out = append(out, c)
		}
		return out
	}
	var best []*Line
	var bestProblems []string
	bestHonest := false // best breaks no rule but the soft one, base words
	// up to 5 tries: an answer that is not a JSON array is asked again as is; a broken one gets the problems listed
	for attempt := 0; attempt < 5; attempt++ {
		ans, err := r.ask(prompt)
		if err != nil {
			if bestHonest {
				// the retry was only for wording: an honest answer is not lost to a failed call
				r.log("%s %s: asking again for base words failed (%v); keeping the honest answer", S.tag, label, err)
				return finish(best), nil
			}
			return nil, err
		}
		v, _ := FirstJSON(ans, '[', ']')
		lines, isArr := modelLines(v)
		if isArr && len(fixed) > 0 {
			var keep []*Line
			for _, l := range lines {
				if !isCovered(l.From) {
					keep = append(keep, l)
				}
			}
			lines = append(append([]*Line{}, fixed...), keep...)
			sort.SliceStable(lines, func(a, b int) bool { return lines[a].From < lines[b].From })
		}
		var problems []string
		if !isArr {
			problems = []string{"answer is not a non-empty array"}
		} else {
			problems = append(Check(lines, lower), LineRules(lines, lower, maxLen)...)
			if len(problems) == 0 {
				problems = append(StaleProblems(S.tag, lines, lower, S.lines, S.ctx.OtherText), QuoteProblems(lines, lower, S.lines)...)
			}
		}
		if len(problems) == 0 {
			for k, l := range lines {
				if l.Fixed || l.Frozen {
					continue
				}
				s0, e0 := span(lower, l.From, l.To)
				for _, p := range TokenRules(l.Text, S.ctx, S.lines, s0, e0, 1) {
					problems = append(problems, fmt.Sprintf(`line %d ("%s") %s`, k, js.Short(l.Text, 40), p))
				}
			}
		}
		if len(problems) == 0 {
			for _, p := range prior {
				var texts []string
				for _, l := range lines {
					if l.From >= p.From && l.To <= p.To {
						texts = append(texts, l.Text)
					}
				}
				if lost := LostWords(p.Text, strings.Join(texts, " ")); len(lost) > 0 {
					if len(lost) > 4 {
						lost = lost[:4]
					}
					problems = append(problems, fmt.Sprintf(`the lines for %d..%d drop %s from the earlier version ("%s"); keep them`, p.From, p.To, quoteAll(lost), js.Short(Untag(p.Text), 50)))
				}
			}
		}
		// base words, soft: reported with the other problems, so one answer can fix both
		var soft []string
		structured := isArr && len(Check(lines, lower)) == 0 && len(LineRules(lines, lower, maxLen)) == 0
		if structured && ref != nil && attempt < baseTries {
			var ranged []*Line
			for _, l := range lines {
				ranged = append(ranged, withRange(l, lower))
			}
			ps := S.baseWordProblems(ref.upper, ranged, func(j int) bool { return !ranged[j].Fixed && !ranged[j].Frozen })
			for k := range lines {
				if p, ok := ps[k]; ok {
					soft = append(soft, fmt.Sprintf(`line %d ("%s") %s`, k, js.Short(lines[k].Text, 40), p))
					r.log("%s %s: base words: line %d %s", S.tag, label, k, p)
				}
			}
		}
		hard := problems
		honest := len(hard) == 0
		problems = append(append([]string{}, hard...), soft...)
		if len(problems) == 0 {
			return finish(lines), nil
		}
		top := problems
		if len(top) > 3 {
			top = top[:3]
		}
		r.log("%s %s: attempt %d rejected: %s", S.tag, label, attempt+1, strings.Join(top, "; "))
		// the best answer so far: right structure, only names missing (the name guarantee repairs those later); one
		// that breaks only the soft rule is never traded for one that breaks a hard rule
		if structured && (best == nil || honest || !bestHonest) {
			best, bestProblems, bestHonest = lines, hard, honest
		}
		if attempt >= 2 && best != nil {
			if bestHonest {
				return finish(best), nil
			}
			for _, p := range bestProblems {
				r.ruleMisses = append(r.ruleMisses, fmt.Sprintf("%s %s: %s", S.tag, label, p))
			}
			return finish(best), nil
		}
		if !isArr {
			continue
		}
		six := problems
		if len(six) > 6 {
			six = six[:6]
		}
		var b []string
		for _, p := range six {
			b = append(b, "- "+p)
		}
		prompt += "\n\nYour previous answer was rejected:\n" + strings.Join(b, "\n") + "\nAnswer again with the whole corrected JSON array."
	}
	return nil, errors.New("could not rewrite " + label)
}

// PhraseProblems checks level-3 phrases of a new function (one side, no change rules), as the builder checks its own:
// the token rules, at most 55 characters, one step. It returns a checker for the slots of the function at s..e of a
// file's lines; a phrase that passes gives no problems.
func PhraseProblems(x *lang.Lexicon, lines []string, s, e int, slots []*lang.Slot) func(sl *lang.Slot) []string {
	ctx := &Ctx{Lex: x, Tag: "head", Changed: map[int]bool{}, OtherNames: NewNames(nil), OtherLits: NewNames(nil), FnNames: CodeNames(x, text(lines, s, e)), FileNames: RawNames(strings.Join(lines, "\n")), Slots: slots}
	return func(sl *lang.Slot) []string {
		p := TokenRules(lang.Render(sl), ctx, lines, sl.S, sl.E, 2)
		if js.Len(sl.Phrase) > 55 {
			p = append(p, "over 55 characters")
		}
		if strings.Contains(sl.Phrase, ";") {
			p = append(p, `chains steps with ";"`)
		}
		if (sl.Kind == "guard" || sl.Kind == "if") && reCondBody.MatchString(sl.Phrase) {
			p = append(p, "the condition contains its body")
		}
		return p
	}
}

var reWord4 = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9_]{3,}\b`)

// StaleProblems: a line of the new version must not name a word that only the old version's code has (a line
// reused from the old version's wording over code this change removed reads as if the new code still did it).
func StaleProblems(tag string, lines, lower []*Line, code []string, otherText string) []string {
	if tag != "head" || otherText == "" || len(lower) == 0 {
		return nil
	}
	s, e := lower[0].S, lower[0].E
	for _, l := range lower {
		s, e = min(s, l.S), max(e, l.E)
	}
	head := strings.ToLower(text(code, s, e))
	old := strings.ToLower(otherText)
	var out []string
	for k, l := range lines {
		if l.Fixed || l.Frozen {
			continue
		}
		stale := ""
		for _, w := range reWord4.FindAllString(Untag(l.Text), -1) {
			lw := strings.ToLower(w)
			if HasTok(old, lw) && !strings.Contains(head, lw) {
				stale = w
				break
			}
		}
		// a chain a.b counts whole: "repo.name" is stale where the new code only has inboxRepo and name elsewhere
		if stale == "" {
			for _, c := range reDotChain.FindAllString(Untag(l.Text), -1) {
				lc := strings.ToLower(c)
				if strings.Contains(old, lc) && !strings.Contains(head, lc) {
					stale = c
					break
				}
			}
		}
		if stale != "" {
			out = append(out, fmt.Sprintf(`line %d names "%s", which only the old version has; describe what this version does`, k, stale))
		}
	}
	return out
}

var reDotChain = regexp.MustCompile(`[A-Za-z_$][\w$]*(?:\??\.[A-Za-z_$][\w$]*)+`)

var (
	reLineQuote = regexp.MustCompile(`"([^"]{3,})"`)
	reTemplate  = regexp.MustCompile(`\$\{[^}]*\}`)
)

// QuoteProblems: a quoted text in a line must be in the code under the line (up to a "…" that shortens it; a
// template's ${…} matches anything), or the line puts words in the code's mouth ("Sent 0 runs" for a code that says
// "Nothing waits").
func QuoteProblems(lines, lower []*Line, code []string) []string {
	var out []string
	for k, l := range lines {
		if l.Fixed || l.Frozen || l.From < 0 || l.To >= len(lower) {
			continue
		}
		s, e := span(lower, l.From, l.To)
		under := strings.ToLower(text(code, s, e))
		for _, m := range reLineQuote.FindAllStringSubmatch(l.Text, -1) {
			q := strings.ToLower(strings.TrimSpace(m[1]))
			if i := strings.Index(q, "…"); i >= 0 {
				q = strings.TrimSpace(q[:i])
			}
			if js.Len(q) < 3 || strings.Contains(under, q) || templateHas(under, q) {
				continue
			}
			out = append(out, fmt.Sprintf(`line %d quotes "%s", which is not in the code under it; quote the code's own text or say it in words`, k, m[1]))
			break
		}
	}
	return out
}

// templateHas reports whether a template literal of the code, with each ${…} matching any text, reads q.
func templateHas(code, q string) bool {
	for _, t := range regexp.MustCompile("`[^`]*`").FindAllString(code, -1) {
		parts := reTemplate.Split(strings.Trim(t, "`"), -1)
		var re []string
		for _, p := range parts {
			re = append(re, regexp.QuoteMeta(p))
		}
		if ok, _ := regexp.MatchString(strings.Join(re, ".*"), q); ok && len(parts) > 1 {
			return true
		}
	}
	return false
}

// changedUnder reports whether any code line under lower lines from..to changed.
func changedUnder(changed map[int]bool, lower []*Line, from, to int) bool {
	if from < 0 || to >= len(lower) {
		return false
	}
	s, e := span(lower, from, to)
	for n := s; n <= e; n++ {
		if changed[n] {
			return true
		}
	}
	return false
}
