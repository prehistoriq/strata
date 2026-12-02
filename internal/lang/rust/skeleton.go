package rust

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

// grammar is Rust's statements and expressions, as the skeleton asks for them.
type grammar struct{ S *Source }

var kinds = map[string]skeleton.Kind{
	"if_expression":       skeleton.If,
	"for_expression":      skeleton.Loop,
	"while_expression":    skeleton.Loop,
	"return_expression":   skeleton.Return,
	"break_expression":    skeleton.Jump,
	"continue_expression": skeleton.Jump,
	"block":               skeleton.Block,
}

// control is the expressions that stand as statements of their own, without the ";" around them.
var control = map[string]bool{
	"if_expression": true, "for_expression": true, "while_expression": true, "loop_expression": true, "match_expression": true, "return_expression": true,
	"break_expression": true, "continue_expression": true, "block": true, "unsafe_block": true, "async_block": true, "const_block": true,
}

// inner is the control expression inside a statement, or the statement.
func inner(n *N) *N {
	if n.Kind == "expression_statement" {
		if x := n.First(); x != nil && control[x.Kind] {
			return x
		}
	}
	return n
}

// stmts is a block's statements.
func stmts(b *N) []*N {
	var out []*N
	attr := -1 // where the attributes above the next statement start (#[cfg(unix)]): they are part of it
	for _, k := range b.NK() {
		switch k.Kind {
		case "attribute_item":
			if attr < 0 {
				attr = k.Start
			}
			continue
		case "empty_statement", "label", "inner_attribute_item":
			continue
		}
		n := inner(k)
		if attr >= 0 {
			m := *n
			m.Start, n, attr = attr, &m, -1
		}
		out = append(out, n)
	}
	return out
}

// blockOf is the block of an unsafe, async or const block, or a block itself.
func blockOf(n *N) *N {
	if n == nil || n.Kind == "block" {
		return n
	}
	for _, k := range n.Kids {
		if k.Kind == "block" {
			return k
		}
	}
	return nil
}

// result reports that a node is the value its function returns, without "return": the last expression of the body of a
// function with a result type, also as the last one of a branch or an arm there.
func (g grammar) result(n *N) bool {
	for p := n.Parent; p != nil; n, p = p, p.Parent {
		switch p.Kind {
		case "block":
			k := p.NK()
			if len(k) == 0 || k[len(k)-1].End != n.End || strings.HasSuffix(g.S.T(k[len(k)-1]), ";") {
				return false
			}
			if q := p.Parent; q != nil && (q.Kind == "function_item" || q.Kind == "closure_expression") {
				return q.F("return_type") != nil
			}
		case "expression_statement", "if_expression", "else_clause", "match_block", "match_expression", "unsafe_block":
			if n.Field == "condition" || (p.Kind == "match_expression" && n.Field == "value") {
				return false
			}
		case "match_arm":
			if n.Field != "value" {
				return false
			}
		case "return_expression":
			return true
		default:
			return false
		}
	}
	return false
}

var diverges = map[string]bool{"panic": true, "unreachable": true, "todo": true, "unimplemented": true}

func (g grammar) Kind(n *N) skeleton.Kind {
	if k, ok := kinds[n.Kind]; ok {
		return k
	}
	if g.diverging(n) {
		return skeleton.Plain
	}
	if g.result(n) {
		return skeleton.Return
	}
	return skeleton.Plain
}

// Unwrap: stmts does it.
func (grammar) Unwrap(n *N) *N { return n }

func (grammar) If(n *N) (cond, then, els *N) {
	if a := n.F("alternative"); a != nil {
		els = a.First()
	}
	if cond = n.F("condition"); cond == nil {
		cond = n
	}
	if then = n.F("consequence"); then == nil {
		then = &N{Kind: "block", Start: n.End, End: n.End, Parent: n} // code that does not parse
	}
	return cond, then, els
}

func (grammar) Body(n *N) *N {
	if b := n.F("body"); b != nil {
		return b
	}
	return &N{Kind: "block", Start: n.End, End: n.End, Parent: n}
}

func (grammar) Try(*N) ([]*N, []skeleton.Clause) { return nil, nil }

func (grammar) Stmts(n *N) []*N {
	if b := blockOf(n); b != nil {
		return stmts(b)
	}
	return []*N{n}
}

func (grammar) Value(n *N) *N {
	if n.Kind == "return_expression" {
		return n.First()
	}
	return n
}

// NoStep reports "let x;".
func (grammar) NoStep(n *N) bool {
	return n.Kind == "let_declaration" && n.F("value") == nil
}

func (grammar) FoldsNested() bool { return false }

// FnBody: a closure with a block, or an async block given to a call.
func (grammar) FnBody(n *N) *N {
	switch n.Kind {
	case "closure_expression":
		if b := n.F("body"); b != nil && (b.Kind == "block" || b.Kind == "async_block") {
			return blockOf(b)
		}
	case "async_block":
		return blockOf(n)
	}
	return nil
}

func (g grammar) FnName(n *N) string {
	if n.Kind == "closure_expression" && n.F("parameters") != nil {
		return "closure " + js.Collapse(g.S.T(n.F("parameters")))
	}
	return "async block"
}

// ExitValue: a short value as it is, a long call by its function.
func (g grammar) ExitValue(v *N) string {
	if v == nil {
		return ""
	}
	if t := js.Collapse(g.S.Bare(v)); js.Len(t) <= skeleton.MaxShort {
		return t
	}
	if v.Kind == "call_expression" && v.F("function") != nil {
		f := js.Collapse(g.S.T(v.F("function")))
		if a := v.F("arguments").NK(); len(a) == 1 {
			if x := g.ExitValue(a[0]); x != "" {
				f += "(" + x + ")"
			}
		}
		if js.Len(f) <= 40 {
			return f
		}
	}
	return ""
}

// long reports a node over more than one line.
func (g grammar) long(n *N) bool { return g.S.LineOf(n) != g.S.EndLine(n) }

// opened is the control expression a let, an assignment or a return has as its value, when it is over several lines.
func (g grammar) opened(n *N) *N {
	var v *N
	switch n.Kind {
	case "let_declaration":
		v = n.F("value")
	case "return_expression":
		v = n.First()
	case "expression_statement":
		if x := n.First(); x != nil && x.Kind == "assignment_expression" {
			v = x.F("right")
		}
	}
	if v != nil && control[v.Kind] && v.Kind != "return_expression" && v.Kind != "async_block" && g.long(v) {
		return v
	}
	return nil
}

func (g grammar) Own(n *N) bool {
	switch n.Kind {
	case "match_expression", "loop_expression", "unsafe_block", "const_block", "function_item", "impl_item", "mod_item":
		return true
	case "async_block":
		return true
	case "block":
		return g.S.Src[n.Start] == '#' // under an attribute: #[cfg(unix)] { … }
	case "let_declaration":
		return n.F("alternative") != nil || g.opened(n) != nil
	case "return_expression", "expression_statement":
		return g.opened(n) != nil
	}
	return false
}

const maxHead = 45 // the longest head written as it is
const maxArm = 70  // the longest arm of a match written on one line

func (g grammar) head(a, z int) string { return js.Collapse(strings.TrimSpace(g.S.Src[a:max(a, z)])) }

// OwnSlots cuts what Rust has besides statements: match, loop, unsafe, let … else, a value that is a block, an inner item.
func (g grammar) OwnSlots(c *skeleton.Cutter, n *N, depth int) {
	S := g.S
	s := S.StartLine(n)
	switch n.Kind {
	case "match_expression":
		b := n.F("body")
		if b == nil {
			return
		}
		on := ""
		if v := n.F("value"); v != nil {
			on = js.Collapse(S.T(v))
		}
		sl := &lang.Slot{Kind: "switch", Depth: depth, S: s, E: max(s, S.LineOf(b)), Code: on}
		if js.Len(on) <= maxHead && !strings.Contains(on, ";") {
			sl.Text = "match " + on + ":"
		}
		c.Add(sl)
		for _, k := range b.NK() {
			if k.Kind == "match_arm" {
				g.arm(c, k, depth+1)
			}
		}
	case "loop_expression":
		b := g.Body(n)
		c.Add(&lang.Slot{Kind: "loop", Depth: depth, S: s, E: max(s, S.LineOf(b)), Code: g.head(n.Start, b.Start), Text: g.head(n.Start, b.Start) + ":"})
		c.Walk(stmts(b), depth+1)
	case "unsafe_block", "const_block", "async_block":
		b := blockOf(n)
		if b == nil {
			return
		}
		c.Add(&lang.Slot{Kind: "with", Depth: depth, S: s, E: max(s, S.LineOf(b)), Code: g.head(n.Start, b.Start), Text: g.head(n.Start, b.Start) + ":"})
		c.Walk(stmts(b), depth+1)
	case "block":
		k := n.Kids[0]
		h := g.head(n.Start, k.Start)
		c.Add(&lang.Slot{Kind: "with", Depth: depth, S: s, E: max(s, S.LineOf(k)), Code: h, Text: h + ":"})
		c.Walk(stmts(n), depth+1)
	case "function_item":
		if b := n.F("body"); b != nil {
			c.Add(&lang.Slot{Kind: "fnhead", Depth: depth, S: s, E: max(s, S.LineOf(b)), Code: S.T(n.F("name")), Text: S.sig(n, S.T(n.F("name"))) + ":"})
			c.Walk(stmts(b), depth+1)
		}
	case "impl_item", "mod_item":
		b := n.F("body")
		if b == nil {
			c.Add(&lang.Slot{Kind: "run", Depth: depth, S: s, E: S.EndLine(n), Code: S.T(n)})
			return
		}
		h := g.head(n.Start, b.Start)
		c.Add(&lang.Slot{Kind: "fnhead", Depth: depth, S: s, E: max(s, S.LineOf(b)), Code: h, Text: h + ":"})
		c.Walk(stmts(b), depth+1)
	default:
		if v := g.opened(n); v != nil { // "let x = match …": the name, then the value below it
			h := strings.TrimSpace(strings.TrimSuffix(g.head(n.Start, v.Start), "="))
			h = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(h, "let "), "mut "))
			kind := "run"
			if n.Kind == "return_expression" {
				kind, h = "return", "return"
			} else {
				h += " ="
			}
			c.Add(&lang.Slot{Kind: kind, Depth: depth, S: s, E: max(s, S.LineOf(v)), Code: h, Text: h + ":"})
			c.Walk([]*N{v}, depth+1)
			if n.F("alternative") == nil {
				return
			}
		} else {
			a := n.F("alternative")
			code := strings.TrimSpace(S.Src[n.Start:a.Start])
			code = strings.TrimSpace(strings.TrimSuffix(code, "else"))
			c.Add(&lang.Slot{Kind: "run", Depth: depth, S: s, E: max(s, S.LineOf(a)), Code: code})
		}
		a := n.F("alternative")
		c.Add(&lang.Slot{Kind: "else", Depth: depth, S: S.LineOf(a), E: S.LineOf(a), Code: "else", Text: "else:"})
		c.Walk(stmts(a), depth+1)
	}
}

// arm is one arm of a match: on one line when it is short, else the case and its statements below it.
func (g grammar) arm(c *skeleton.Cutter, k *N, depth int) {
	S := g.S
	p, v := k.F("pattern"), k.F("value")
	if p == nil || v == nil {
		return
	}
	s := S.StartLine(k)
	if at := k.First(); at != nil && at.Kind == "attribute_item" {
		s = S.StartLine(at)
	}
	pat, val := js.Collapse(S.Bare(p)), js.Collapse(S.Bare(v))
	ret := !control[v.Kind] && g.Kind(v) == skeleton.Return
	if v.Kind != "block" && !control[v.Kind] || v.Kind == "return_expression" || v.Kind == "break_expression" || v.Kind == "continue_expression" {
		t := val
		if ret {
			t = "return " + t
		}
		if line := "case " + pat + ": " + t; js.Len(line) <= maxArm && !strings.ContainsAny(line, ";`") && len(c.Nested(v)) == 0 {
			c.Add(&lang.Slot{Kind: "case", Depth: depth, S: s, E: S.EndLine(v), Code: pat + " => " + val, Text: line})
			return
		}
	}
	if v.Kind == "unit_expression" || (v.Kind == "block" && len(stmts(v)) == 0) {
		c.Add(&lang.Slot{Kind: "case", Depth: depth, S: s, E: S.EndLine(v), Code: pat + " => {}", Text: "case " + pat + ": nothing"})
		return
	}
	sl := &lang.Slot{Kind: "case", Depth: depth, S: s, E: max(s, S.LineOf(v)), Code: pat}
	if v.Kind != "block" {
		sl.E = max(s, S.EndLine(p))
	}
	if js.Len(pat) <= maxHead && !strings.Contains(pat, ";") {
		sl.Text = "case " + pat + ":"
	}
	c.Add(sl)
	if v.Kind == "block" {
		c.Walk(stmts(v), depth+1)
	} else {
		c.Walk([]*N{v}, depth+1)
	}
}

func (g grammar) diverging(n *N) bool {
	return n.Kind == "macro_invocation" && n.F("macro") != nil && diverges[g.S.T(n.F("macro"))]
}
