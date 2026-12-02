package golang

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

// grammar is Go's statements, as the skeleton asks for them.
type grammar struct{ S *Source }

var stmtKinds = map[string]skeleton.Kind{
	"if_statement":          skeleton.If,
	"for_statement":         skeleton.Loop,
	"return_statement":      skeleton.Return,
	"break_statement":       skeleton.Jump,
	"continue_statement":    skeleton.Jump,
	"goto_statement":        skeleton.Jump,
	"fallthrough_statement": skeleton.Jump,
	"block":                 skeleton.Block,
	"defer_statement":       skeleton.Alone, // runs when the function ends
	"go_statement":          skeleton.Alone, // runs beside it
}

func (grammar) Kind(n *N) skeleton.Kind { return stmtKinds[n.Kind] }

// Unwrap: a labeled statement is its statement, from the label on (the label has a line of its own in Go).
func (grammar) Unwrap(n *N) *N {
	for n.Kind == "labeled_statement" {
		k := n.NK()
		if len(k) < 2 {
			return n // a label at the end of a block
		}
		m := *k[len(k)-1]
		m.Start = n.Start
		n = &m
	}
	return n
}

// If: the condition holds the statement before it ("v, ok := m[k]; ok").
func (grammar) If(n *N) (cond, then, els *N) {
	cond = n.F("condition")
	if i := n.F("initializer"); i != nil && cond != nil {
		m := *cond
		m.Start = i.Start
		cond = &m
	}
	return cond, n.F("consequence"), n.F("alternative")
}

func (grammar) Body(n *N) *N { return n.F("body") }

// Try: Go has none.
func (grammar) Try(n *N) ([]*N, []skeleton.Clause) { return nil, nil }

func (grammar) Stmts(n *N) []*N {
	if n.Kind == "block" {
		return stmts(n)
	}
	return []*N{n}
}

func (grammar) Value(n *N) *N { return n.First() }

// FoldsNested: no, the inner condition often holds the call (if err := walk(id); err != nil).
func (grammar) FoldsNested() bool { return false }

// NoStep reports "var x T" (every name without a value).
func (grammar) NoStep(n *N) bool {
	if n.Kind != "var_declaration" {
		return false
	}
	specs := all(n, "var_spec")
	for _, sp := range specs {
		if sp.F("value") != nil {
			return false
		}
	}
	return len(specs) > 0
}

func (grammar) FnBody(n *N) *N {
	if isFn(n) {
		return n.F("body")
	}
	return nil
}

// FnName names a function literal by what it is given to: a variable, a field, a call.
func (g grammar) FnName(n *N) string {
	S, name := g.S, "func"
	switch p := n.Parent; {
	case p == nil:
	case p.Kind == "literal_element" && p.Parent != nil && p.Parent.F("key") != nil:
		name = S.T(p.Parent.F("key"))
	case p.Kind == "expression_list" && p.Parent != nil && p.Parent.F("left") != nil:
		name = js.Collapse(S.T(p.Parent.F("left")))
	case p.Kind == "argument_list" && p.Parent != nil && p.Parent.F("function") != nil:
		name = last(S.T(p.Parent.F("function"))) + " callback"
	}
	return name + "(" + S.params(n.F("parameters")) + ")"
}

func last(chain string) string { return chain[strings.LastIndexByte(chain, '.')+1:] }

// ExitValue: a short value as it is, a long one by what it is: each value of a list, a call by its function, a
// struct by its type.
func (g grammar) ExitValue(v *N) string {
	if v == nil {
		return ""
	}
	if t := js.Collapse(g.S.Bare(v)); js.Len(t) <= skeleton.MaxShort {
		return t
	}
	var out []string
	for _, x := range v.NK() {
		t := g.short(x)
		if t == "" {
			return ""
		}
		out = append(out, t)
	}
	if t := strings.Join(out, ", "); js.Len(t) <= 40 {
		return t
	}
	return ""
}

func (g grammar) short(x *N) string {
	if t := js.Collapse(g.S.Bare(x)); js.Len(t) <= 16 {
		return t
	}
	switch x.Kind {
	case "call_expression":
		return js.Collapse(g.S.T(x.F("function")))
	case "composite_literal":
		return js.Collapse(g.S.T(x.F("type")))
	case "unary_expression":
		if t := g.short(x.F("operand")); t != "" {
			return g.S.T(x.F("operator")) + t
		}
	}
	return ""
}

var switches = map[string]string{
	"expression_switch_statement": "switch", "type_switch_statement": "switch", "select_statement": "select",
}

func (grammar) Own(n *N) bool { return switches[n.Kind] != "" }

// maxCase is the longest case written as it is.
const maxCase = 45

// OwnSlots cuts a switch or a select: its head, then a line for each case with the case's statements under it.
func (g grammar) OwnSlots(c *skeleton.Cutter, n *N, depth int) {
	S, word := g.S, switches[n.Kind]
	open, key := n, n
	for _, k := range n.Kids {
		if !k.Named && S.T(k) == word {
			key = k
		}
		if !k.Named && S.T(k) == "{" {
			open = k
			break
		}
	}
	s, e := S.StartLine(n), S.LineOf(open)
	head := strings.TrimSpace(S.Src[n.Start:open.Start])
	on := strings.TrimSpace(S.Code(key.End, open.Start))
	sl := &lang.Slot{Kind: "switch", Depth: depth, S: s, E: max(s, e), Code: on}
	if on == "" {
		sl.Code, sl.Text = head, word+":"
	}
	c.Add(sl)
	for _, k := range n.NK() {
		if !strings.HasSuffix(k.Kind, "_case") {
			continue
		}
		colon := k
		for _, x := range k.Kids {
			if !x.Named && S.T(x) == ":" {
				colon = x
				break
			}
		}
		cs := S.StartLine(k)
		sl := &lang.Slot{Kind: "case", Depth: depth + 1, S: cs, E: max(cs, S.LineOf(colon))}
		sl.Code = js.Collapse(strings.TrimSpace(strings.TrimPrefix(S.Code(k.Start, colon.Start), "case")))
		switch {
		case k.Kind == "default_case":
			sl.Code, sl.Text = "default", "default:"
		case js.Len(sl.Code) <= maxCase && !strings.ContainsAny(sl.Code, ";`"):
			sl.Text = "case " + sl.Code + ":"
		}
		c.Add(sl)
		var body []*N
		for _, x := range k.NK() {
			if x.Kind == "statement_list" {
				body = append(body, stmts(x)...)
			}
		}
		c.Walk(body, depth+2)
	}
}
