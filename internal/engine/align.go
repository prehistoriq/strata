package engine

import (
	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/levels"
)

// ---------- the two versions' level 3 alike: a difference in the skeleton must be a difference in code ----------

// slotCode is a slot's code to compare with the other version's.
func slotCode(sl *lang.Slot) string {
	if sl.Key != "" {
		return sl.Key
	}
	return js.Norm(sl.Code)
}

// edges is, per version, the lines a change starts at or ends right before. The version that a change does not
// touch has them too, at the place of the change. A change of comments only has none.
func edges(x *lang.Lexicon, hunks []levels.Hunk, base, head []string) (b, h map[int]bool) {
	b, h = map[int]bool{}, map[int]bool{}
	isCode := func(lines []string, a, n int) bool {
		for k := a; k < a+n; k++ {
			if !x.IsComment(lineAt(lines, k)) { // a blank line splits a run, as code does
				return true
			}
		}
		return false
	}
	mark := func(out map[int]bool, a, n int) {
		if n == 0 {
			out[a+1] = true // after line a
			return
		}
		out[a], out[a+n] = true, true
	}
	for _, k := range hunks {
		if isCode(base, k.Os, k.Oc) || isCode(head, k.Ns, k.Nc) {
			mark(b, k.Os, k.Oc)
			mark(h, k.Ns, k.Nc)
		}
	}
	return b, h
}

// alignReturns makes both versions of a changed guard show the returned value, or neither, and both versions of a
// changed return when the longer value fits: a value is left out by its length, and a change of a few characters must
// not read as a change of what is returned.
func alignReturns(hunks []levels.Hunk, base, head []*lang.Slot) {
	in := func(slots []*lang.Slot, kind string, a, n int) []*lang.Slot {
		var out []*lang.Slot
		for _, sl := range slots {
			if n > 0 && sl.Kind == kind && sl.S < a+n && sl.E >= a {
				out = append(out, sl)
			}
		}
		return out
	}
	for _, k := range hunks {
		for _, kind := range []string{"guard", "return"} {
			bs, hs := in(base, kind, k.Os, k.Oc), in(head, kind, k.Ns, k.Nc)
			if len(bs) != len(hs) {
				continue // not one for one
			}
			for i := range bs {
				alignReturn(bs[i], hs[i])
			}
		}
	}
}

func alignReturn(a, b *lang.Slot) {
	if a.Hides == b.Hides {
		return
	}
	if b.Hides {
		a, b = b, a // a hides its value, b shows it
	}
	if a.Kind == "guard" {
		if a.Long != "" {
			a.Exit, a.Hides = a.Long, false
		} else if b.Bare != "" {
			b.Exit, b.Hides = b.Bare, true
		}
		return
	}
	if a.Long != "" && b.Text != "" && b.Text != "return" { // "return": it returns nothing, a real difference
		a.Text, a.Hides = a.Long, false
	}
}

// opened is, per version, the lines of the functions inside statements that the other version's level 3 opens: a body
// is opened by its length, and a few lines added to it must not read as a change of the statement around it. h2b and
// p2b are the head lines that are, or replace, a base line.
func opened(h2b, p2b map[int]int, base, head []*lang.Slot) (b, h map[int]bool) {
	b, h = map[int]bool{}, map[int]bool{}
	in := map[int]bool{}
	for _, sl := range base {
		for _, n := range sl.Opens {
			in[n] = true
		}
	}
	for _, m := range []map[int]int{h2b, p2b} {
		for hn, bn := range m {
			if in[bn] {
				h[hn] = true
			}
		}
	}
	for _, sl := range head {
		for _, n := range sl.Opens {
			for _, m := range []map[int]int{h2b, p2b} {
				if bn := m[n]; bn != 0 {
					b[bn] = true
				}
			}
		}
	}
	return b, h
}

// alikeSkeletons is both versions' level 3, cut alike. It sets what the skeleton asks of each side.
func alikeSkeletons(base, head lang.File, bfn, hfn *lang.Fn, BS, H *side, m *gitx.LineMap) (b, h []*lang.Slot, p2b levels.IntMap) {
	x := H.ctx.Lex
	BS.edges, H.edges = edges(x, m.Hunks, BS.lines, H.lines)
	p2b = PairsOf(x, m.Hunks, BS.lines, H.lines)
	b, h = base.Skeleton(bfn, BS), head.Skeleton(hfn, H)
	BS.opened, H.opened = opened(m.HeadToBase, p2b, b, h)
	b, h = base.Skeleton(bfn, BS), head.Skeleton(hfn, H)
	alignReturns(m.Hunks, b, h)
	BS.ctx.Slots, H.ctx.Slots = b, h
	return b, h, p2b
}
