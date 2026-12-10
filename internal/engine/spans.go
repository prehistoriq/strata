package engine

import (
	"regexp"
	"sort"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/levels"
)

// ---------- changed spans: what changed inside a line that both versions still have ----------

// IsComment reports a blank or comment line.
func IsComment(x *lang.Lexicon, t string) bool { return js.Trim(t) == "" || x.IsComment(t) }

func splitToks(x *lang.Lexicon, t string) []string {
	t = x.CutComment(t)
	t = x.Strings(t, func(m string) string {
		if js.Len(m) > 22 {
			return `""`
		}
		return m
	})
	return x.Token.FindAllString(t, -1)
}

var (
	reQuoteStart = regexp.MustCompile("^[\"'`]")
	reIdentStart = regexp.MustCompile(`^[A-Za-z_$]`)
	reDigitStart = regexp.MustCompile(`^\d`)
)

// visibleTok reports a token a reviewer can see in pseudocode: a name, a modifier, a number or a short string
// (not punctuation, keywords or common built-ins).
func visibleTok(x *lang.Lexicon) func(string) bool {
	return func(t string) bool {
		switch {
		case reQuoteStart.MatchString(t):
			return reHasW.MatchString(t)
		case reIdentStart.MatchString(t):
			return js.Contains(x.Modifiers, t) || js.Contains(x.Values, t) || (!x.Keywords[t] && !x.Builtins[t] && js.Len(t) > 1)
		default:
			return reDigitStart.MatchString(t) && len(t) > 0
		}
	}
}

func filter(xs []string, f func(string) bool) []string {
	var out []string
	for _, x := range xs {
		if f(x) {
			out = append(out, x)
		}
	}
	return out
}

func tokSim(x *lang.Lexicon, a, b string) float64 {
	A, B := NewNames(filter(splitToks(x, a), visibleTok(x))), NewNames(filter(splitToks(x, b), visibleTok(x)))
	i := 0
	for _, t := range A.List {
		if B.Has(t) {
			i++
		}
	}
	d := len(A.List) + len(B.List)
	if d == 0 {
		d = 1
	}
	return 2 * float64(i) / float64(d)
}

// hunkPairs pairs old and new code lines inside one hunk: the same count pairs in order; otherwise each new line
// takes the most alike old line after the last pair.
func hunkPairs(x *lang.Lexicon, olds, news []int, baseLines, headLines []string) [][2]int {
	var pairs [][2]int
	if len(olds) == len(news) {
		for k := range olds {
			pairs = append(pairs, [2]int{olds[k], news[k]})
		}
		return pairs
	}
	from := 0
	for _, n := range news {
		best, bs := -1, 0.3
		for k := from; k < len(olds); k++ {
			if v := tokSim(x, lineAt(baseLines, olds[k]), lineAt(headLines, n)); v > bs {
				bs, best = v, k
			}
		}
		if best >= 0 {
			pairs = append(pairs, [2]int{olds[best], n})
			from = best + 1
		}
	}
	return pairs
}

func hunkLines(x *lang.Lexicon, start, count int, lines []string) []int {
	var out []int
	for k := 0; k < count; k++ {
		if !IsComment(x, lineAt(lines, start+k)) {
			out = append(out, start+k)
		}
	}
	return out
}

// PairsOf maps each changed head line to its old version, for every hunk (the diff pairs lines by these too).
func PairsOf(x *lang.Lexicon, hunks []levels.Hunk, baseLines, headLines []string) levels.IntMap {
	out := levels.IntMap{}
	for _, h := range hunks {
		if h.Oc == 0 || h.Nc == 0 {
			continue
		}
		for _, p := range hunkPairs(x, hunkLines(x, h.Os, h.Oc, baseLines), hunkLines(x, h.Ns, h.Nc, headLines), baseLines, headLines) {
			out[p[1]] = p[0]
		}
	}
	return out
}

// Span is one run of tokens that differ between an old statement and its new version.
type Span struct {
	N    int      // the line, on its side
	Last int      // the last line of the statement
	Toks []string // the visible tokens
	Need []string // the tokens a line over it must show
}

// Spans is the changed spans of both sides.
type Spans struct{ Base, Head []Span }

// stripQuotes is a token without a quote at its start and its end.
func stripQuotes(x string) string {
	const quotes = "\"'`"
	if x != "" && strings.IndexByte(quotes, x[0]) >= 0 {
		x = x[1:]
	}
	if x != "" && strings.IndexByte(quotes, x[len(x)-1]) >= 0 {
		x = x[:len(x)-1]
	}
	return x
}

// SpansOf finds the changed spans: each changed line is paired with its old (or new) version in the same hunk, the
// two are diffed token by token, and each run of differing tokens is one span. Spans of one statement merge.
func SpansOf(x *lang.Lexicon, hunks []levels.Hunk, baseLines, headLines []string) Spans {
	vis := visibleTok(x)
	var base, head []Span
	for _, h := range hunks {
		if h.Oc == 0 || h.Nc == 0 {
			continue
		}
		olds, news := hunkLines(x, h.Os, h.Oc, baseLines), hunkLines(x, h.Ns, h.Nc, headLines)
		pairs := hunkPairs(x, olds, news, baseLines, headLines)
		// the tokens of each line a hunk left without a pair, each side: a token a paired line lost or gained that
		// sits on such a line next to its partner (a run of unpaired lines right above or below it) moved there, a
		// line split or joined; the same token on an unpaired line elsewhere in the hunk is another change
		loose := map[string]map[int]map[string]bool{"base": {}, "head": {}}
		near := func(side string, ln int, tok string) bool {
			for _, step := range []int{-1, 1} {
				for k := ln + step; loose[side][k] != nil; k += step {
					if loose[side][k][tok] {
						return true
					}
				}
			}
			return false
		}
		// a line left without a pair in a hunk that changed both sides: its span is what the other side of the
		// hunk does not have
		for _, side := range []string{"base", "head"} {
			ns, lines, otherNs, otherLines := olds, baseLines, news, headLines
			if side == "head" {
				ns, lines, otherNs, otherLines = news, headLines, olds, baseLines
			}
			paired := map[int]bool{}
			for _, p := range pairs {
				if side == "base" {
					paired[p[0]] = true
				} else {
					paired[p[1]] = true
				}
			}
			otherToks := map[string]bool{}
			for _, n := range otherNs {
				for _, t := range splitToks(x, lineAt(otherLines, n)) {
					otherToks[t] = true
				}
			}
			for _, n := range ns {
				if paired[n] {
					continue
				}
				loose[side][n] = map[string]bool{}
				for _, w := range splitToks(x, lineAt(lines, n)) {
					loose[side][n][w] = true
				}
				var t []string
				for _, w := range filter(splitToks(x, lineAt(lines, n)), vis) {
					if !otherToks[w] {
						t = append(t, stripQuotes(w))
					}
				}
				t = js.Uniq(t)
				if len(t) > 0 {
					if side == "base" {
						base = append(base, Span{N: n, Toks: t})
					} else {
						head = append(head, Span{N: n, Toks: t})
					}
				}
			}
		}
		for _, p := range pairs {
			o, n := p[0], p[1]
			A, B := splitToks(x, lineAt(baseLines, o)), splitToks(x, lineAt(headLines, n))
			dp := make([][]int32, len(A)+1)
			for i := range dp {
				dp[i] = make([]int32, len(B)+1)
			}
			for i := len(A) - 1; i >= 0; i-- {
				for j := len(B) - 1; j >= 0; j-- {
					if A[i] == B[j] {
						dp[i][j] = dp[i+1][j+1] + 1
					} else {
						dp[i][j] = max(dp[i+1][j], dp[i][j+1])
					}
				}
			}
			i, j := 0, 0
			var ra, rb []string
			flush := func() {
				a := filter(filter(ra, vis), func(x string) bool { return !js.Contains(B, x) && !near("head", n, x) })
				b := filter(filter(rb, vis), func(x string) bool { return !js.Contains(A, x) && !near("base", o, x) })
				if len(a) > 0 {
					var t []string
					for _, w := range a {
						t = append(t, stripQuotes(w))
					}
					base = append(base, Span{N: o, Toks: js.Uniq(t)})
				}
				if len(b) > 0 {
					var t []string
					for _, w := range b {
						t = append(t, stripQuotes(w))
					}
					head = append(head, Span{N: n, Toks: js.Uniq(t)})
				}
				ra, rb = nil, nil
			}
			for i < len(A) || j < len(B) {
				if i < len(A) && j < len(B) && A[i] == B[j] {
					flush()
					i++
					j++
				} else if j < len(B) && (i == len(A) || dp[i][j+1] >= dp[i+1][j]) {
					rb = append(rb, B[j])
					j++
				} else {
					ra = append(ra, A[i])
					i++
				}
			}
			flush()
		}
	}
	// one span per statement: spans on the same line, or on lines that continue one statement, merge
	cont := func(lines []string, n int) bool {
		return x.ContEnd.MatchString(lineAt(lines, n)) || x.ContStart.MatchString(lineAt(lines, n+1))
	}
	merge := func(spans []Span, lines []string) []Span {
		sort.SliceStable(spans, func(a, b int) bool { return spans[a].N < spans[b].N })
		var merged []Span
		for _, sp := range spans {
			if k := len(merged); k > 0 {
				prev := &merged[k-1]
				if sp.N == prev.Last || (sp.N == prev.Last+1 && cont(lines, prev.Last)) {
					prev.Toks = js.Uniq(append(append([]string{}, prev.Toks...), sp.Toks...))
					prev.Last = sp.N
					continue
				}
			}
			sp.Last = sp.N
			merged = append(merged, sp)
		}
		for k := range merged {
			merged[k].Need = needOf(x, merged[k].Toks)
		}
		return merged
	}
	return Spans{Base: merge(base, baseLines), Head: merge(head, headLines)}
}

func (s Spans) Side(tag string) []Span {
	if tag == "base" {
		return s.Base
	}
	return s.Head
}

// rankTok ranks the tokens a span must show: CONSTANTS and camelCase, then plain names, then null, undefined,
// true, false and modifiers.
func rankTok(x *lang.Lexicon, t string) int {
	if reRank0.MatchString(t) || reConst.MatchString(t) {
		return 0
	}
	if js.Contains(x.Values, t) || js.Contains(x.Modifiers, t) {
		return 2
	}
	return 1
}

var reRank0 = regexp.MustCompile(`[a-z][A-Z]|_|^\d`)

func needOf(x *lang.Lexicon, toks []string) []string {
	type r struct {
		rank, i int
		t       string
	}
	var rs []r
	for i, t := range toks {
		rs = append(rs, r{rankTok(x, t), i, t})
	}
	sort.SliceStable(rs, func(a, b int) bool {
		if rs[a].rank != rs[b].rank {
			return rs[a].rank < rs[b].rank
		}
		return rs[a].i < rs[b].i
	})
	if len(rs) > 2 {
		rs = rs[:2]
	}
	sort.SliceStable(rs, func(a, b int) bool { return rs[a].i < rs[b].i })
	out := []string{}
	for _, r := range rs {
		out = append(out, r.t)
	}
	return out
}

// HasTok reports the token in the text, as a whole word, case kept.
func HasTok(text, tok string) bool { return js.HasWord(text, tok) }

var reDefinedWord = regexp.MustCompile(`(?i)\b(defined|undefined|set|null|missing)\b`)

func (sp Span) need() []string {
	if sp.Need != nil {
		return sp.Need
	}
	if len(sp.Toks) > 0 {
		return sp.Toks[:1]
	}
	return nil
}

// MissingSpans is the spans under a line over [s, e], and those its text leaves out (a span counts as shown when
// its key tokens are in the text, case kept).
func MissingSpans(x *lang.Lexicon, spans []Span, text string, s, e int) (under, missing []Span) {
	shown := func(t string) bool {
		return HasTok(text, t) || (x.NoValue[t] && reDefinedWord.MatchString(text))
	}
	for _, sp := range spans {
		if sp.N < s || sp.N > e {
			continue
		}
		under = append(under, sp)
		all := true
		for _, t := range sp.need() {
			if !shown(t) {
				all = false
				break
			}
		}
		if !all {
			missing = append(missing, sp)
		}
	}
	return under, missing
}
