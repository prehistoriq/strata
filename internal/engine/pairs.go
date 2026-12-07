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
	r.askPairs(all, lvls, B, H, rng, "")
	// a second look at the pairs that still show a word on one side only, though both versions of the code have it
	var left []pairShown
	for _, p := range all {
		if len(oneSided(p, B, H)) > 0 {
			left = append(left, p)
		}
	}
	if len(left) > 0 {
		r.log("pairs: a second look at %d of %d pairs", len(left), len(all))
		r.askPairs(left, lvls, B, H, rng, "These pairs still show words on one side only. Look again at each such word.\n\n")
	}
}

// pairShown is one changed pair of a level: its old lines beside its new lines.
type pairShown struct {
	level  int
	bs, hs []*Line
}

func (r *run) askPairs(pairs []pairShown, lvls [][2][]*Line, B, H *side, rng map[string][2]int, lead string) {
	type item struct {
		l     *Line
		S     *side
		level int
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
			for _, l := range x.ls {
				items = append(items, item{l, x.S, p.level})
				rows = append(rows, fmt.Sprintf("  %d. %s [%s %d-%d] %s%s", len(items), x.mark, x.S.tag, l.S, l.E, strings.Repeat("  ", l.Indent), l.Text))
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
			return
		}
		raw, ok := FirstJSON(ans, '[', ']')
		if !ok {
			r.log("pairs: no JSON in the answer")
			return
		}
		b, _ := json.Marshal(raw)
		if json.Unmarshal(b, &found) != nil {
			r.log("pairs: the answer is not a list of lines")
			return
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
		if why := pairFixWrong(l, t, it.S, lvls[it.level-1][side]); why != "" {
			r.log("pairs %s [%d-%d]: kept %q, not %q (%s)", it.S.tag, l.S, l.E, l.Text, t, why)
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
}

// pairFixWrong says why a pair correction t of line l cannot be taken, or "": it names something of the
// function's code that the line's own code lines do not have (PR 302: "rules" put on PullTop's <Top> row, which
// starts after rules is built), or it copies in another row of its level ("<p> \"Asking GitHub…\"" put on the
// row above it, PR 287).
func pairFixWrong(l *Line, t string, S *side, level []*Line) string {
	var own, all strings.Builder
	for n, c := range S.lines {
		c = S.ctx.Lex.CutComment(c)
		all.WriteString(c + "\n")
		if n+1 >= l.S && n+1 <= l.E {
			own.WriteString(c + "\n")
		}
	}
	was := map[string]bool{}
	for _, w := range rePairTok.FindAllString(l.Text, -1) {
		was[w] = true
	}
	for _, w := range rePairTok.FindAllString(t, -1) {
		if len(w) >= 3 && !was[w] && hasName(all.String(), w) && !hasWord(own.String(), w) {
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
	code := func(S *side, ls []*Line) string {
		var b strings.Builder
		for _, l := range ls {
			for n := l.S; n <= l.E && n <= len(S.lines); n++ {
				if n >= 1 {
					b.WriteString(S.ctx.Lex.CutComment(S.lines[n-1]))
					b.WriteString("\n")
				}
			}
		}
		return b.String()
	}
	has := hasName
	bt, ht := toks(p.bs), toks(p.hs)
	bc, hc := code(B, p.bs), code(H, p.hs)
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
	return out
}

// rePairEcho is the label the prompt puts before a pair's line ("3. + [head 40-52] "), when an answer copies it.
var rePairEcho = regexp.MustCompile(`^(?:\d+\.\s*)?(?:[−+]\s+)?(?:\[(?:base|head) \d+-\d+\]\s*)?`)
