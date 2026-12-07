package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/diff"
)

// checkPairs asks the model to read each changed pair of lines (the base lines and the head lines a diff shows
// side by side) against both versions of the code, and takes its corrections: a reader takes every difference
// between the − and + texts for a change, so one the code did not make is false even when each line is true of
// its own code ("− refresh = …" / "+ retry = …" when the new code still declares refresh). The single-side check
// cannot see it. Pairs whose lines were all kept from an earlier build that checked them are not read again.
func (r *run) checkPairs(lvls [][2][]*Line, below diff.BelowFn, corr *diff.Corr, B, H *side, rng map[string][2]int) {
	type item struct {
		l *Line
		S *side
	}
	var items []item
	var shown []string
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
			var rows []string
			for _, x := range []struct {
				ls   []*Line
				S    *side
				mark string
			}{{bs, B, "−"}, {hs, H, "+"}} {
				for _, l := range x.ls {
					items = append(items, item{l, x.S})
					fresh = fresh || !(l.Frozen && l.Checked)
					rows = append(rows, fmt.Sprintf("  %d. %s [%s %d-%d] %s%s", len(items), x.mark, x.S.tag, l.S, l.E, strings.Repeat("  ", l.Indent), l.Text))
				}
			}
			shown = append(shown, fmt.Sprintf("Pair %d (level %d):\n%s", len(shown)+1, k+1, strings.Join(rows, "\n")))
		}
	}
	if len(shown) == 0 || !fresh {
		return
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
		"\n\nThe pairs (each line: its number, − or +, the version and code lines under it, the text):\n" + strings.Join(shown, "\n\n")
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

// rePairEcho is the label the prompt puts before a pair's line ("3. + [head 40-52] "), when an answer copies it.
var rePairEcho = regexp.MustCompile(`^(?:\d+\.\s*)?(?:[−+]\s+)?(?:\[(?:base|head) \d+-\d+\]\s*)?`)
