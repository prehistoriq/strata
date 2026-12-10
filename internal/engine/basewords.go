package engine

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

// Base words: in a changed group, the head text keeps the words of the base text, so the two read as one line
// edited and a reader sees only what the change did. A word may go when the change took it out of the code: the
// base function has it, and the head code under the group does not (the rule "Other version" would reject it).
//
// The mirror holds too: the head text does not name code that did not change and the base text leaves out, which a
// reader would take for new.
//
// "Keep" means in order, as a word diff aligns them, and one word may go: a reworded or reordered line reads as a
// change of every word, and a line whose code changed may need one of its words to change.
//
// The rule is soft. It is asked for in the first two answers only, after every other rule passes, so it never
// costs a line its honesty, and a group it cannot hold (a line too long to keep every word) keeps the last answer.

// BaseWordsKey marks the cache keys of head answers asked under this rule.
const BaseWordsKey = "basewords1"

// slotIndex is the index of sl in slots, or -1.
func slotIndex(slots []*lang.Slot, sl *lang.Slot) int {
	for j, x := range slots {
		if x == sl {
			return j
		}
	}
	return -1
}

// baseTries is the number of answers in which the builder asks for the base words.
const baseTries = 2

// pairGroups joins base lines and head lines that share code: a head code line that maps (toBase) into a base
// line's code range. Each group has lines on both sides.
func pairGroups(base, head []*Line, toBase map[int]int) [][2][]int {
	parent := make([]int, len(base)+len(head))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	paired := make([]bool, len(parent))
	for j, h := range head {
		for n := h.S; n <= h.E; n++ {
			b, ok := toBase[n]
			if !ok {
				continue
			}
			for i, bl := range base {
				if b >= bl.S && b <= bl.E {
					parent[find(i)] = find(len(base) + j)
					paired[i], paired[len(base)+j] = true, true
				}
			}
		}
	}
	by := map[int]*[2][]int{}
	var order []int
	for x := range parent {
		if !paired[x] {
			continue
		}
		root := find(x)
		g, ok := by[root]
		if !ok {
			g = &[2][]int{}
			by[root] = g
			order = append(order, root)
		}
		if x < len(base) {
			g[0] = append(g[0], x)
		} else {
			g[1] = append(g[1], x-len(base))
		}
	}
	var out [][2][]int
	for _, root := range order {
		if g := by[root]; len(g[0]) > 0 && len(g[1]) > 0 {
			out = append(out, *g)
		}
	}
	return out
}

var reCamelEdge = regexp.MustCompile(`([a-z0-9])([A-Z])`)

// codeWords is code as lower-case words: an identifier also counts as its camelCase parts.
func codeWords(code string) string {
	return strings.ToLower(code + "\n" + reCamelEdge.ReplaceAllString(code, "$1 $2"))
}

// LostBaseWords is the words of 4+ letters of a base text that its head text does not keep in order (the longest
// common run of them, as a word diff aligns the two), when more than one is lost. A word the change took out of the
// code does not count: one in the base function's code (oldFn) and not in the head code under the line.
func LostBaseWords(baseText, headText, oldFn, headUnder string) []string {
	old, under := codeWords(oldFn), codeWords(headUnder)
	var keep []string
	for _, w := range reLongWord.FindAllString(Untag(baseText), -1) {
		lw := strings.ToLower(w)
		if keepStop[lw] || (HasTok(old, lw) && !HasTok(under, lw)) {
			continue
		}
		keep = append(keep, w)
	}
	var head []string
	for _, w := range reLongWord.FindAllString(Untag(headText), -1) {
		head = append(head, strings.ToLower(w))
	}
	// longest common subsequence, case-folded
	n, m := len(keep), len(head)
	T := make([][]int, n+1)
	for i := range T {
		T[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if strings.ToLower(keep[i]) == head[j] {
				T[i][j] = T[i+1][j+1] + 1
			} else {
				T[i][j] = max(T[i+1][j], T[i][j+1])
			}
		}
	}
	if n-T[0][0] <= 1 {
		return nil
	}
	var lost []string
	for i, j := 0, 0; i < n; {
		switch {
		case j < m && strings.ToLower(keep[i]) == head[j]:
			i, j = i+1, j+1
		case j < m && T[i][j+1] >= T[i+1][j]:
			j++
		default:
			lost = append(lost, keep[i])
			i++
		}
	}
	return js.Uniq(lost)
}

// GainedWords is the words of 4+ letters of a head text that its base text does not have, though the base code
// under the base text has them and no changed line does: the head names code that did not change, which the base
// line left out, so a reader takes it for new.
func GainedWords(baseText, headText, baseUnder, changedCode string) []string {
	bt, under, changed := codeWords(Untag(baseText)), codeWords(baseUnder), codeWords(changedCode)
	var out []string
	for _, w := range reLongWord.FindAllString(Untag(headText), -1) {
		lw := strings.ToLower(w)
		if keepStop[lw] || HasTok(bt, lw) || !HasTok(under, lw) || HasTok(changed, lw) {
			continue
		}
		out = append(out, w)
	}
	return js.Uniq(out)
}

// baseWordProblems checks each changed group of one level that holds a head line the model wrote (mine): the
// head lines together keep the words of the base lines. The result maps each such head line of a group to the
// group's problem, so a retry asks for every line that may hold the lost words. It is empty on the base side, and for a function only one version has.
func (S *side) baseWordProblems(base, head []*Line, mine func(j int) bool) map[int]string {
	out := map[int]string{}
	if S.toBase == nil || S.base == nil {
		return out
	}
	for _, g := range pairGroups(base, head, S.toBase) {
		var mineJ []int
		for _, j := range g[1] {
			if mine(j) {
				mineJ = append(mineJ, j)
			}
		}
		if len(mineJ) == 0 || len(g[0]) > len(g[1]) {
			continue
		}
		var bt, ht, under []string
		for _, i := range g[0] {
			bt = append(bt, Untag(base[i].Text))
		}
		for _, j := range g[1] {
			ht = append(ht, Untag(head[j].Text))
			under = append(under, text(S.lines, head[j].S, head[j].E))
		}
		lost := LostBaseWords(strings.Join(bt, " / "), strings.Join(ht, " "), S.ctx.OtherText, strings.Join(under, "\n"))
		var bu, changed []string
		for _, i := range g[0] {
			bu = append(bu, text(S.base.lines, base[i].S, base[i].E))
			for n := base[i].S; n <= base[i].E; n++ {
				if S.base.ctx != nil && S.base.Changed(n) {
					changed = append(changed, lineAt(S.base.lines, n))
				}
			}
		}
		for _, j := range g[1] {
			for n := head[j].S; n <= head[j].E; n++ {
				if S.Changed(n) {
					changed = append(changed, lineAt(S.lines, n))
				}
			}
		}
		gained := GainedWords(strings.Join(bt, " / "), strings.Join(ht, " "), strings.Join(bu, "\n"), strings.Join(changed, "\n"))
		if len(lost) == 0 && len(gained) == 0 {
			continue
		}
		if len(lost) > 4 {
			lost = lost[:4]
		}
		if len(gained) > 4 {
			gained = gained[:4]
		}
		var parts []string
		if len(lost) > 0 {
			parts = append(parts, fmt.Sprintf("drops or moves %s of the base version", quoteAll(lost)))
		}
		if len(gained) > 0 {
			parts = append(parts, fmt.Sprintf("names %s, which did not change and the base version leaves out, so a reader takes it for new", quoteAll(gained)))
		}
		msg := fmt.Sprintf(`%s ("%s"); keep the base words in their order and change only what the code change needs, so the two read as one line edited`, strings.Join(parts, ", and "), js.Short(strings.Join(bt, " / "), 60))
		for _, j := range mineJ {
			out[j] = msg
		}
	}
	return out
}

// baseTexts maps each head line that shares code with base lines to their text.
func (S *side) baseTexts(base, head []*Line) map[int]string {
	out := map[int]string{}
	if S.toBase == nil {
		return out
	}
	for _, g := range pairGroups(base, head, S.toBase) {
		var bt []string
		for _, i := range g[0] {
			bt = append(bt, Untag(base[i].Text))
		}
		for _, k := range g[1] {
			out[k] = strings.Join(bt, " / ")
		}
	}
	return out
}

// baseForGaps lists, for each gap of lower lines, the base lines over the same code; found says whether any gap
// has one.
func (S *side) baseForGaps(base, lower []*Line, gaps [][2]int) (out []string, found bool) {
	if S.toBase == nil {
		return nil, false
	}
	for _, g := range gaps {
		seen := map[int]bool{}
		for k := g[0]; k <= g[1] && k < len(lower); k++ {
			for n := lower[k].S; n <= lower[k].E; n++ {
				b, ok := S.toBase[n]
				if !ok {
					continue
				}
				for i, bl := range base {
					if b >= bl.S && b <= bl.E {
						seen[i] = true
					}
				}
			}
		}
		if len(seen) == 0 {
			out = append(out, fmt.Sprintf("  for %d..%d: (no base line; new code)", g[0], g[1]))
			continue
		}
		found = true
		var texts []string
		for _, x := range sortedKeys(seen) {
			texts = append(texts, `"`+Untag(base[x].Text)+`"`)
		}
		out = append(out, fmt.Sprintf("  for %d..%d, the base had: %s", g[0], g[1], strings.Join(texts, ", ")))
	}
	return out, found
}
