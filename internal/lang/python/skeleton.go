package python

import (
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/skeleton"
)

// Skeleton cuts a function into slots, one per level 3 line.
func (S *Source) Skeleton(fn *lang.Fn, ctx lang.Ctx) []*lang.Slot {
	c := skeleton.New(S.Source, Lexicon, grammar{S}, ctx)
	c.Walk(stmts(info(fn).node.F("body")), 1)
	return c.Slots
}

// grammar is Python's statements, as the skeleton asks for them.
type grammar struct{ S *Source }

var stmtKinds = map[string]skeleton.Kind{
	"if_statement":       skeleton.If,
	"elif_clause":        skeleton.If,
	"for_statement":      skeleton.Loop,
	"while_statement":    skeleton.Loop,
	"try_statement":      skeleton.Try,
	"return_statement":   skeleton.Return,
	"raise_statement":    skeleton.Throw,
	"continue_statement": skeleton.Jump,
	"break_statement":    skeleton.Jump,
	"pass_statement":     skeleton.Jump, // "except KeyError: pass" does something: it swallows the error
	"block":              skeleton.Block,
}

func (grammar) Kind(n *N) skeleton.Kind {
	if n.Kind == "raise_statement" && n.First() == nil {
		return skeleton.Jump // a bare raise has nothing to phrase
	}
	return stmtKinds[n.Kind]
}

func (grammar) Unwrap(n *N) *N { return n }

// body is a block that starts at the ":" of its head, where the head ends.
func (g grammar) body(n *N) *N {
	var b *N
	colon := -1
	for _, k := range n.Kids {
		switch {
		case k.Kind == "block":
			b = k
		case b == nil && !k.Named && g.S.T(k) == ":":
			colon = k.Start
		}
	}
	if b == nil {
		return &N{Kind: "block", Start: n.End, End: n.End, Parent: n} // code that does not parse
	}
	m := *b
	if colon >= 0 {
		m.Start = colon
	}
	return &m
}

// If: an elif is the If in the else of the one before it.
func (g grammar) If(n *N) (cond, then, els *N) {
	p, after := n, n.Kind == "if_statement"
	if n.Kind == "elif_clause" {
		p = n.Parent
	}
	for _, k := range p.Kids {
		if k.Kind == "elif_clause" && k.Start == n.Start {
			after = true
			continue
		}
		if after && k.Kind == "elif_clause" {
			els = k
			break
		}
		if after && k.Kind == "else_clause" {
			m := *g.body(k)
			m.Start = k.Start
			els = &m
			break
		}
	}
	cond = n.F("condition")
	if cond == nil {
		cond = n
	}
	return cond, g.body(n), els
}

func (g grammar) Body(n *N) *N { return g.body(n) }

func (g grammar) Try(n *N) ([]*N, []skeleton.Clause) {
	S := g.S
	var out []skeleton.Clause
	for _, k := range n.NK() {
		kind := map[string]string{"except_clause": "catch", "else_clause": "else", "finally_clause": "finally"}[k.Kind]
		if kind != "" {
			b := g.body(k)
			out = append(out, skeleton.Clause{Kind: kind, Line: S.LineOf(k), End: S.LineOf(b), Text: js.Collapse(strings.TrimSpace(S.Src[k.Start:max(k.Start, b.Start)])) + ":", Stmts: stmts(b)})
		}
	}
	return stmts(g.body(n)), out
}

func (grammar) Stmts(n *N) []*N {
	if n.Kind == "block" {
		return stmts(n)
	}
	return []*N{n}
}

func (grammar) Value(n *N) *N { return n.First() }

// NoStep reports "x: int", "global x" and "nonlocal x".
func (grammar) NoStep(n *N) bool {
	switch n.Kind {
	case "global_statement", "nonlocal_statement":
		return true
	case "expression_statement":
		a := n.First()
		return a != nil && a.Kind == "assignment" && a.F("type") != nil && a.F("right") == nil
	}
	return false
}

// FoldsNested: no, the inner condition is not shown.
func (grammar) FoldsNested() bool { return false }

// FnBody: a lambda has no block, and a function is a statement, which OwnSlots cuts.
func (grammar) FnBody(*N) *N { return nil }

func (g grammar) FnName(n *N) string { return g.S.T(n) }

// ExitValue: a short value as it is, a long one by what it is: each value of a list, a call by its function.
func (g grammar) ExitValue(v *N) string {
	if v == nil {
		return ""
	}
	if t := js.Collapse(g.S.Bare(v)); js.Len(t) <= skeleton.MaxShort {
		return t
	}
	vals := []*N{v}
	if v.Kind == "expression_list" {
		vals = v.NK()
	}
	var out []string
	for _, x := range vals {
		t := js.Collapse(g.S.Bare(x))
		if x.Kind == "call" && x.F("function") != nil {
			t = js.Collapse(g.S.T(x.F("function")))
		}
		out = append(out, t)
	}
	if t := strings.Join(out, ", "); js.Len(t) <= 40 {
		return t
	}
	return ""
}

func (grammar) Own(n *N) bool {
	switch d := def(n); d.Kind {
	case "function_definition", "class_definition", "with_statement", "match_statement":
		return true
	case "for_statement", "while_statement":
		return d.F("alternative") != nil
	}
	return false
}

// maxHead is the longest head written as it is.
const maxHead = 45

// OwnSlots cuts a with, a match, a loop with an else, and a function or class inside the function.
func (g grammar) OwnSlots(c *skeleton.Cutter, n *N, depth int) {
	S, d := g.S, def(n)
	b := g.body(d)
	s := S.StartLine(n)
	e := max(s, S.LineOf(b))
	// head is the code before the ":", without its first words
	head := func(x, b *N, words ...string) string {
		t := js.Collapse(strings.TrimSpace(S.Src[x.Start:max(x.Start, b.Start)]))
		for _, w := range words {
			t = strings.TrimSpace(strings.TrimPrefix(t, w))
		}
		return t
	}
	// add is the head's line: as it is when it is short, else with the model's phrase
	add := func(kind, word, code string, depth, s, e int) {
		sl := &lang.Slot{Kind: kind, Depth: depth, S: s, E: e, Code: code}
		if js.Len(code) <= maxHead && !strings.ContainsAny(code, ";#") {
			sl.Text = word + " " + code + ":"
		}
		c.Add(sl)
	}
	switch d.Kind {
	case "function_definition":
		c.Add(&lang.Slot{Kind: "fnhead", Depth: depth, S: s, E: e, Code: S.T(d.F("name")), Text: S.decorators(n) + S.head(d, S.T(d.F("name"))) + ":"})
		c.Walk(stmts(b), depth+1)
	case "class_definition":
		c.Add(&lang.Slot{Kind: "fnhead", Depth: depth, S: s, E: e, Code: S.T(d.F("name")), Text: S.decorators(n) + head(d, b) + ":"})
		c.Walk(stmts(b), depth+1)
	case "with_statement":
		word := "with"
		if d.Has("async", S.Src) {
			word = "async with"
		}
		add("with", word, head(d, b, "async", "with"), depth, s, e)
		c.Walk(stmts(b), depth+1)
	case "match_statement":
		add("switch", "match", head(d, b, "match"), depth, s, e)
		for _, k := range b.NK() {
			if k.Kind == "case_clause" {
				cb := g.body(k)
				cs := S.StartLine(k)
				add("case", "case", head(k, cb, "case"), depth+1, cs, max(cs, S.LineOf(cb)))
				c.Walk(stmts(cb), depth+2)
			}
		}
	default: // a loop with an else
		c.Add(&lang.Slot{Kind: "loop", Depth: depth, S: s, E: e, Code: head(d, b)})
		c.Walk(stmts(b), depth+1)
		x := d.F("alternative")
		c.Add(&lang.Slot{Kind: "else", Depth: depth, S: S.LineOf(x), E: S.LineOf(x), Code: "else", Text: "else (no break):"})
		c.Walk(stmts(g.body(x)), depth+1)
	}
}
