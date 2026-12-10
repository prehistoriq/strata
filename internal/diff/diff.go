// Package diff pairs the base and head lines of one level and marks them. It is the only place that decides the
// marks: the text view, the JSON output and the tests all use it.
package diff

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/levels"
)

type Line = levels.Line

// Op is the mark of one entry: ' ' same, '~' changed, '+' new, '-' removed, '•' same text with code changed below,
// '=' same code grouped differently.
type Op string

const (
	Same    Op = " "
	Changed Op = "~"
	New     Op = "+"
	Removed Op = "-"
	Below   Op = "•"
	Regroup Op = "="
)

// Entry is one entry of a diff. A group (several lines on a side that share code) has Bs and Hs; B and H are then
// their first lines. CtxB and CtxH are the members whose own code did not change.
type Entry struct {
	Op      Op
	B, H    *Line
	Bs, Hs  []*Line
	CtxB    map[int]bool
	CtxH    map[int]bool
	MovedTo bool
}

// IsGroup reports whether the entry is a group.
func (e *Entry) IsGroup() bool { return e.Hs != nil }

// BsOr is the base lines of the entry.
func (e *Entry) BsOr() []*Line {
	if e.Bs != nil {
		return e.Bs
	}
	if e.B != nil {
		return []*Line{e.B}
	}
	return nil
}

// HsOr is the head lines of the entry.
func (e *Entry) HsOr() []*Line {
	if e.Hs != nil {
		return e.Hs
	}
	if e.H != nil {
		return []*Line{e.H}
	}
	return nil
}

// BelowFn reports whether code under a head line h or a base line b changed.
type BelowFn func(h, b *Line) bool

var reTok = regexp.MustCompile(`[a-z_$][\w$]*|\d+`)

func norm(t string) string { return js.Norm(strings.ToLower(t)) }

func toks(t string) []string { return js.Uniq(reTok.FindAllString(strings.ToLower(t), -1)) }

// Sim is the Dice similarity of the word sets of two texts.
func Sim(a, b string) float64 {
	A, B := toks(a), toks(b)
	bs := map[string]bool{}
	for _, x := range B {
		bs[x] = true
	}
	i := 0
	for _, x := range A {
		if bs[x] {
			i++
		}
	}
	d := len(A) + len(B)
	if d == 0 {
		d = 1
	}
	return 2 * float64(i) / float64(d)
}

// WordKey is the sorted set of words of a text: two lines with the same words in any order read the same.
func WordKey(t string) string {
	w := toks(t)
	sort.Strings(w)
	return strings.Join(w, " ")
}

// Corr tells how two lines' code corresponds. Strong: a code line under one maps to a code line under the other
// (unchanged lines through h2b, changed lines through the old/new pairs of their hunk, p2b). Weak: they only share
// a hunk.
type Corr struct {
	maps  []levels.IntMap
	hunks []levels.Hunk
}

// CorrFrom builds the correspondence of a function's data; nil without hunks.
func CorrFrom(d *levels.Data) *Corr {
	if d == nil || d.Hunks == nil {
		return nil
	}
	h2b, p2b := d.H2B, d.P2B
	if h2b == nil {
		h2b = levels.IntMap{}
	}
	if p2b == nil {
		p2b = levels.IntMap{}
	}
	return &Corr{maps: []levels.IntMap{h2b, p2b}, hunks: d.Hunks}
}

// Strong is the strong score of a base and a head line.
func (c *Corr) Strong(b, h *Line) int {
	if b == nil || h == nil || b.Code || h.Code {
		return 0
	}
	score := 0
	for n := h.S; n <= h.E; n++ {
		for _, m := range c.maps {
			if x, ok := m[n]; ok && x != 0 && x >= b.S && x <= b.E {
				score += 2
			}
		}
	}
	return score
}

// Weak is the number of hunks both lines touch.
func (c *Corr) Weak(b, h *Line) int {
	if b == nil || h == nil || b.Code || h.Code {
		return 0
	}
	score := 0
	for _, k := range c.hunks {
		if k.Oc == 0 || k.Nc == 0 {
			continue
		}
		if h.S <= k.Ns+k.Nc-1 && k.Ns <= h.E && b.S <= k.Os+k.Oc-1 && k.Os <= b.E {
			score++
		}
	}
	return score
}

// Row is one row of a group as it shows: an old line ("−"), a new line ("+"), a new line whose own code did not
// change ("≡"), or an old and a new line with the same words, shown once ("•").
type Row struct {
	B, H *Line
	Mark string
}

// GroupRows orders a group's rows: its changed old lines, then its new lines in order. An old line whose own code
// did not change is not shown: its code is on the new side. But when that would leave a new row with no old one
// (code added inside an old line: "<PullPage>" gains "signed={pasted}"), the old lines show, so a reader sees
// what the line was before.
func GroupRows(e *Entry) []Row {
	rows := groupRows(e, e.CtxB)
	hasOld, hasNew := false, false
	for _, r := range rows {
		hasOld = hasOld || r.Mark == "−"
		hasNew = hasNew || r.Mark == "+"
	}
	if hasNew && !hasOld && len(e.CtxB) > 0 {
		return groupRows(e, nil)
	}
	return rows
}

func groupRows(e *Entry, ctxB map[int]bool) []Row {
	bs, hs := e.BsOr(), e.HsOr()
	twin := map[int]*Line{}
	taken := map[int]bool{}
	twinned := map[*Line]bool{}
	for i, b := range bs {
		if ctxB[i] {
			continue
		}
		for j, h := range hs {
			if !taken[j] && WordKey(h.Text) == WordKey(b.Text) {
				twin[j] = b
				taken[j] = true
				twinned[b] = true
				break
			}
		}
	}
	var rows []Row
	for i, b := range bs {
		if !ctxB[i] && !twinned[b] {
			rows = append(rows, Row{B: b, Mark: "−"})
		}
	}
	for j, h := range hs {
		if b, ok := twin[j]; ok {
			rows = append(rows, Row{B: b, H: h, Mark: "•"})
		} else if e.CtxH[j] {
			rows = append(rows, Row{H: h, Mark: "≡"})
		} else {
			rows = append(rows, Row{H: h, Mark: "+"})
		}
	}
	return rows
}

// GroupBelow is the below test for an entry that may be a group.
func GroupBelow(below BelowFn, e *Entry) bool {
	for _, b := range e.BsOr() {
		if below(nil, b) {
			return true
		}
	}
	for _, h := range e.HsOr() {
		if below(h, nil) {
			return true
		}
	}
	return false
}

func lcs(n, m int, eq func(i, j int) bool) [][]int32 {
	dp := make([][]int32, n+1)
	for i := range dp {
		dp[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if eq(i, j) {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	return dp
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Diff diffs two lists of lines. Code lines (isCode) pair only when equal. Pseudocode lines pair by code when corr
// is given (groups of lines that share code), else by text: LCS, then leftovers that read alike.
func Diff(B, Hs []*Line, isCode bool, below BelowFn, corr *Corr) []*Entry {
	// without a below test, nothing is regrouped
	regroup := below != nil
	if below == nil {
		below = func(h, b *Line) bool { return false }
	}
	key := func(l *Line) string {
		if isCode {
			return js.Collapse(js.Trim(l.Text))
		}
		return norm(l.Text)
	}
	bk := make([]string, len(B))
	for i, b := range B {
		bk[i] = key(b)
	}
	hk := make([]string, len(Hs))
	for j, h := range Hs {
		hk[j] = key(h)
	}
	dp := lcs(len(B), len(Hs), func(i, j int) bool { return bk[i] == hk[j] })
	var pairs [][2]int
	i, j := 0, 0
	// with code correspondence, code decides every pair (lines that read the same are not pinned first)
	if corr != nil && !isCode {
		i = len(B)
	}
	for i < len(B) && j < len(Hs) {
		if bk[i] == hk[j] {
			pairs = append(pairs, [2]int{i, j})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			i++
		} else {
			j++
		}
	}
	var out []*Entry
	bi, hj := 0, 0
	span := func(bEnd, hEnd int) {
		bs, hs := B[bi:bEnd], Hs[hj:hEnd]
		if corr != nil && !isCode {
			out = append(out, byCode(bs, hs, below, corr, key)...)
			return
		}
		used := map[int]bool{}
		match := make([]int, len(hs))
		for k, h := range hs {
			match[k] = -1
			if isCode {
				continue
			}
			// same depth pairs from 0.4 similarity; one level apart (a wrapper added or removed) needs 0.6
			best, bestS := -1, 0.0
			for x, b := range bs {
				if used[x] || abs(b.Indent-h.Indent) > 1 {
					continue
				}
				s := Sim(b.Text, h.Text)
				need := 0.6
				if b.Indent == h.Indent {
					need = 0.4
				}
				if s > need && s > bestS {
					bestS, best = s, x
				}
			}
			if best >= 0 {
				used[best] = true
			}
			match[k] = best
		}
		// one removed and one new line left at the same depth, in the same place: that is one changed line
		if !isCode {
			var indents []int
			seen := map[int]bool{}
			for _, h := range hs {
				if !seen[h.Indent] {
					seen[h.Indent] = true
					indents = append(indents, h.Indent)
				}
			}
			for _, ind := range indents {
				var hkk, bkk []int
				for k := range hs {
					if match[k] < 0 && hs[k].Indent == ind {
						hkk = append(hkk, k)
					}
				}
				for k := range bs {
					if !used[k] && bs[k].Indent == ind {
						bkk = append(bkk, k)
					}
				}
				if len(hkk) == 1 && len(bkk) == 1 {
					match[hkk[0]] = bkk[0]
					used[bkk[0]] = true
				}
			}
		}
		next := 0
		for k, h := range hs {
			if match[k] >= 0 {
				for ; next < match[k]; next++ {
					if !used[next] {
						out = append(out, &Entry{Op: Removed, B: bs[next]})
					}
				}
				next = match[k] + 1
				out = append(out, &Entry{Op: Changed, B: bs[match[k]], H: h})
			} else {
				out = append(out, &Entry{Op: New, H: h})
			}
		}
		for ; next < len(bs); next++ {
			if !used[next] {
				out = append(out, &Entry{Op: Removed, B: bs[next]})
			}
		}
	}
	for _, p := range pairs {
		span(p[0], p[1])
		b, h := B[p[0]], Hs[p[1]]
		op := Same
		if !isCode && below(h, b) {
			op = Below
		}
		out = append(out, &Entry{Op: op, B: b, H: h})
		bi, hj = p[0]+1, p[1]+1
	}
	span(len(B), len(Hs))
	// a new, removed or changed line with no new or removed code under it is the same code, grouped or worded
	// differently: "≡"
	if !isCode && regroup {
		for _, e := range out {
			switch {
			case e.Op == Changed && !GroupBelow(below, e):
				e.Op = Regroup
			case e.Op == New && !below(e.H, nil):
				e.Op = Regroup
			case e.Op == Removed && !below(nil, e.B):
				e.Op = Regroup
			}
		}
	}
	return out
}

type group struct{ b, h []int }

// byCode pairs lines by code, as groups: lines whose code corresponds (strong) join one group, however many on each
// side, so a line is "+" or "−" only when none of its code exists on the other side.
func byCode(bs, hs []*Line, below BelowFn, corr *Corr, key func(*Line) string) []*Entry {
	var out []*Entry
	// union-find over "b<k>" and "h<j>", in the order nodes are first seen
	parent := map[string]string{}
	var order []string
	node := func(x string) string {
		if _, ok := parent[x]; !ok {
			parent[x] = x
			order = append(order, x)
		}
		return x
	}
	find := func(x string) string {
		for parent[x] != x {
			x = parent[x]
		}
		return x
	}
	for j, h := range hs {
		for k, b := range bs {
			if corr.Strong(b, h) > 0 {
				bn := find(node("b" + itoa(k)))
				hn := find(node("h" + itoa(j)))
				parent[bn] = hn
			}
		}
	}
	var groups []*group
	byRoot := map[string]*group{}
	var roots []string
	for _, x := range order {
		r := find(x)
		g, ok := byRoot[r]
		if !ok {
			g = &group{}
			byRoot[r] = g
			roots = append(roots, r)
		}
		n := atoi(x[1:])
		if x[0] == 'b' {
			g.b = append(g.b, n)
		} else {
			g.h = append(g.h, n)
		}
	}
	for _, r := range roots {
		groups = append(groups, byRoot[r])
	}
	// lines with no shared code but in the same hunk: best match first, one to one
	inG := func(side byte, i int) bool {
		for _, g := range groups {
			xs := g.b
			if side == 'h' {
				xs = g.h
			}
			for _, x := range xs {
				if x == i {
					return true
				}
			}
		}
		return false
	}
	type weak struct {
		score float64
		j, k  int
	}
	var ws []weak
	for j, h := range hs {
		if inG('h', j) {
			continue
		}
		for k, b := range bs {
			if inG('b', k) {
				continue
			}
			if sc := corr.Weak(b, h); sc > 0 {
				ws = append(ws, weak{float64(sc) + Sim(b.Text, h.Text)/2, j, k})
			}
		}
	}
	sort.SliceStable(ws, func(a, b int) bool { return ws[a].score > ws[b].score })
	usedH, usedB := map[int]bool{}, map[int]bool{}
	for _, w := range ws {
		if !usedH[w.j] && !usedB[w.k] {
			usedH[w.j], usedB[w.k] = true, true
			groups = append(groups, &group{b: []int{w.k}, h: []int{w.j}})
		}
	}
	// keep groups in order: groups that cross or interleave merge into one
	for _, g := range groups {
		sort.Ints(g.b)
		sort.Ints(g.h)
	}
	sort.SliceStable(groups, func(x, y int) bool { return groups[x].b[0] < groups[y].b[0] })
	var merged []*group
	for _, g := range groups {
		if n := len(merged); n > 0 {
			prev := merged[n-1]
			if g.h[0] < prev.h[len(prev.h)-1] || g.b[0] < prev.b[len(prev.b)-1] {
				prev.b = uniqSorted(append(prev.b, g.b...))
				prev.h = uniqSorted(append(prev.h, g.h...))
				continue
			}
		}
		merged = append(merged, g)
	}
	// a line with no pair that sits between a group's lines belongs to that group (else it prints after it)
	taken := func(side byte, x int) bool {
		for _, g := range merged {
			xs := g.b
			if side == 'h' {
				xs = g.h
			}
			for _, y := range xs {
				if y == x {
					return true
				}
			}
		}
		return false
	}
	for _, g := range merged {
		for _, side := range []byte{'b', 'h'} {
			xs := &g.b
			if side == 'h' {
				xs = &g.h
			}
			lo, hi := (*xs)[0], (*xs)[len(*xs)-1]
			for x := lo + 1; x < hi; x++ {
				if !taken(side, x) {
					*xs = append(*xs, x)
				}
			}
			sort.Ints(*xs)
		}
	}
	// a line just past a group that reads as one of the group's lines on the other side, with no twin there yet,
	// is that line: it joins the group, so the two show once ("•") and not as a "−" and a separate "+"
	for _, g := range merged {
		for _, side := range []byte{'b', 'h'} {
			xs, ys, own, other := &g.b, g.h, bs, hs
			if side == 'h' {
				xs, ys, own, other = &g.h, g.b, hs, bs
			}
			twinless := func(t string) bool {
				k := WordKey(t)
				have, want := 0, 0
				for _, y := range ys {
					if WordKey(other[y].Text) == k {
						want++
					}
				}
				for _, x := range *xs {
					if WordKey(own[x].Text) == k {
						have++
					}
				}
				return want > have
			}
			for _, x := range []int{(*xs)[0] - 1, (*xs)[len(*xs)-1] + 1} {
				if x >= 0 && x < len(own) && !taken(side, x) && twinless(own[x].Text) {
					*xs = append(*xs, x)
					sort.Ints(*xs)
				}
			}
		}
	}
	gb, gh := map[int]bool{}, map[int]bool{}
	for _, g := range merged {
		for _, x := range g.b {
			gb[x] = true
		}
		for _, x := range g.h {
			gh[x] = true
		}
	}
	i, j := 0, 0
	for _, g := range merged {
		for ; i < g.b[0]; i++ {
			if !gb[i] {
				out = append(out, &Entry{Op: Removed, B: bs[i]})
			}
		}
		for ; j < g.h[0]; j++ {
			if !gh[j] {
				out = append(out, &Entry{Op: New, H: hs[j]})
			}
		}
		var B_, H_ []*Line
		for _, k := range g.b {
			B_ = append(B_, bs[k])
		}
		for _, k := range g.h {
			H_ = append(H_, hs[k])
		}
		// a pair that reads the same (same words, any order) is one line: "•" if code under it changed
		if len(B_) == 1 && len(H_) == 1 {
			if key(B_[0]) == key(H_[0]) || WordKey(B_[0].Text) == WordKey(H_[0].Text) {
				op := Same
				if below(H_[0], B_[0]) {
					op = Below
				}
				out = append(out, &Entry{Op: op, B: B_[0], H: H_[0]})
			} else {
				out = append(out, &Entry{Op: Changed, B: B_[0], H: H_[0]})
			}
			continue
		}
		// members whose own code did not change are context inside the group ("≡"), not part of the change
		ctxB, ctxH := map[int]bool{}, map[int]bool{}
		for k, b := range B_ {
			if !below(nil, b) {
				ctxB[k] = true
			}
		}
		for k, h := range H_ {
			if !below(h, nil) {
				ctxH[k] = true
			}
		}
		out = append(out, &Entry{Op: Changed, B: B_[0], H: H_[0], Bs: B_, Hs: H_, CtxB: ctxB, CtxH: ctxH})
	}
	for ; i < len(bs); i++ {
		if !gb[i] {
			out = append(out, &Entry{Op: Removed, B: bs[i]})
		}
	}
	for ; j < len(hs); j++ {
		if !gh[j] {
			out = append(out, &Entry{Op: New, H: hs[j]})
		}
	}
	return out
}

func uniqSorted(xs []int) []int {
	sort.Ints(xs)
	out := xs[:0]
	for k, x := range xs {
		if k == 0 || x != xs[k-1] {
			out = append(out, x)
		}
	}
	return out
}

func itoa(n int) string { return strconv.Itoa(n) }

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
