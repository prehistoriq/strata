package ts

import (
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/skeleton"
)

// Skeleton cuts a function into slots, one per level 3 line.
func (S *Source) Skeleton(fn *lang.Fn, ctx lang.Ctx) []*lang.Slot {
	c := skeleton.New(S.Source, Lexicon, grammar{S}, ctx)
	b := body(info(fn).node)
	switch {
	case isBlock(b):
		c.Walk(b.NK(), 1)
	case isJsx(b):
		l := S.LineOf(b)
		c.Add(&lang.Slot{Kind: "jsxreturn", Depth: 1, S: l, E: l, Code: "return", Text: "return:"})
		S.jsxSlots(b, 2, c.Add, ctx)
	case b != nil:
		c.Add(&lang.Slot{Kind: "return", Depth: 1, S: S.StartLine(b), E: S.EndLine(b), Code: S.T(b)})
	}
	return c.Slots
}

// grammar is TypeScript's statements, as the skeleton asks for them.
type grammar struct{ S *Source }

var stmtKinds = map[string]skeleton.Kind{
	"if_statement":       skeleton.If,
	"for_statement":      skeleton.Loop,
	"for_in_statement":   skeleton.Loop,
	"while_statement":    skeleton.Loop,
	"do_statement":       skeleton.Loop,
	"try_statement":      skeleton.Try,
	"return_statement":   skeleton.Return,
	"throw_statement":    skeleton.Throw,
	"continue_statement": skeleton.Jump,
	"break_statement":    skeleton.Jump,
	"statement_block":    skeleton.Block,
	"switch_statement":   skeleton.Alone,
}

func (grammar) Kind(n *N) skeleton.Kind { return stmtKinds[n.Kind] }

func isRet(n *N) bool { return n.Kind == "return_statement" }

// retExpr is the expression of a return or throw statement, or nil.
func retExpr(n *N) *N { return n.First() }

// Unwrap: a labeled statement ("ROUTES: for (…)") is its statement; the label stays in the code of its line.
func (grammar) Unwrap(n *N) *N {
	for n.Kind == "labeled_statement" && n.F("body") != nil {
		n = n.F("body")
	}
	return n
}

// If: the condition is without its parentheses, the else branch is the statement after "else".
func (grammar) If(n *N) (cond, then, els *N) {
	cond = n.F("condition")
	if cond != nil && cond.Kind == "parenthesized_expression" {
		if x := cond.First(); x != nil {
			cond = x
		}
	}
	if a := n.F("alternative"); a != nil {
		els = a.First()
	}
	return cond, n.F("consequence"), els
}

func (grammar) Body(n *N) *N { return n.F("body") }

func (g grammar) Try(n *N) ([]*N, []skeleton.Clause) {
	var out []skeleton.Clause
	if c := n.F("handler"); c != nil {
		out = append(out, skeleton.Clause{Kind: "catch", Line: g.S.LineOf(c), Stmts: c.F("body").NK()})
	}
	if f := n.F("finalizer"); f != nil {
		out = append(out, skeleton.Clause{Kind: "finally", Line: g.S.LineOf(f.F("body")), Stmts: f.F("body").NK()})
	}
	return n.F("body").NK(), out
}

func (grammar) Stmts(n *N) []*N {
	if isBlock(n) {
		return n.NK()
	}
	return []*N{n}
}

func (grammar) Value(n *N) *N { return retExpr(n) }

// FoldsNested: yes, though the inner condition is not shown.
func (grammar) FoldsNested() bool { return true }

func (grammar) NoStep(n *N) bool { return bareDecl(n) }

func (grammar) FnBody(n *N) *N {
	if b := body(n); isFn(n) && isBlock(b) {
		return b
	}
	return nil
}

func (g grammar) FnName(n *N) string { return g.S.fnName(n) }

// ExitValue: JSX by its tag, a short value as it is, a long one by what it is.
func (g grammar) ExitValue(v *N) string {
	switch {
	case v == nil:
		return ""
	case g.S.jsxTag(v) != "":
		return "<" + g.S.jsxTag(v) + ">"
	case js.Len(g.S.T(v)) <= skeleton.MaxShort:
		return g.S.T(v)
	}
	return g.S.retSummary(v)
}

func (grammar) Own(n *N) bool { return isRet(n) && retExpr(n) != nil && isJsx(retExpr(n)) }

func (g grammar) OwnSlots(c *skeleton.Cutter, n *N, depth int) {
	c.Add(&lang.Slot{Kind: "jsxreturn", Depth: depth, S: g.S.StartLine(n), E: g.S.LineOf(n), Code: "return", Text: "return:"})
	g.S.jsxSlots(retExpr(n), depth+1, c.Add, c.Ctx)
}

// bareDecl reports "let x: T" (every declarator without a value).
func bareDecl(n *N) bool {
	if n.Kind != "lexical_declaration" && n.Kind != "variable_declaration" {
		return false
	}
	ds := 0
	for _, d := range n.NK() {
		if d.Kind == "variable_declarator" {
			ds++
			if d.F("value") != nil {
				return false
			}
		}
	}
	return ds > 0
}

func (S *Source) fnName(fn *N) string {
	params := S.shortParams(fn)
	name := ""
	if nm := fn.F("name"); nm != nil {
		name = S.T(nm)
	}
	p := fn.Parent
	if name == "" && p != nil && (p.Kind == "pair" || p.Kind == "variable_declarator") {
		if p.Kind == "pair" {
			name = S.T(p.F("key"))
		} else {
			name = S.T(p.F("name"))
		}
	}
	if name == "" && p != nil && p.Kind == "arguments" && p.Parent != nil && p.Parent.Kind == "call_expression" {
		parts := strings.Split(S.T(p.Parent.F("function")), ".")
		callee := parts[len(parts)-1]
		args := p.NK()
		which := ""
		if len(args) > 1 {
			if args[0] == fn {
				which = " ok"
			} else {
				which = " error"
			}
		}
		name = callee + which + " callback"
	}
	if name == "" {
		name = "callback"
	}
	return name + "(" + params + ")"
}

// retSummary names a returned value too long to show whole, so a guard never reads as a bare return when it
// returns something: a call by its function ("fail", "res.json"), a new object by its class ("new Response"), an
// object literal by its keys ("{status, headers}"); "" when none fits.
func (S *Source) retSummary(e *N) string {
	e = unwrap(e)
	if e == nil {
		return ""
	}
	if e.Kind == "await_expression" {
		e = unwrap(e.First())
	}
	if e == nil {
		return ""
	}
	short := func(t string) string {
		if t = js.OneLine(t); js.Len(t) <= 32 {
			return t
		}
		return ""
	}
	switch e.Kind {
	case "call_expression":
		if f := e.F("function"); f != nil {
			return short(S.T(f))
		}
	case "new_expression":
		if c := e.F("constructor"); c != nil {
			if t := short(S.T(c)); t != "" {
				return "new " + t
			}
		}
	case "object":
		var keys []string
		for _, c := range e.NK() {
			switch c.Kind {
			case "pair":
				if k := c.F("key"); k != nil {
					keys = append(keys, strings.Trim(S.T(k), `"'`))
				}
			case "shorthand_property_identifier":
				keys = append(keys, S.T(c))
			case "spread_element":
				keys = append(keys, S.T(c))
			}
		}
		if len(keys) > 0 && len(keys) <= 4 {
			return short("{" + strings.Join(keys, ", ") + "}")
		}
	}
	return ""
}
