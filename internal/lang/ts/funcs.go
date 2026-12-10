package ts

import (
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

type fnInfo struct {
	*lang.Fn
	node  *N // the function: its parameters and body
	start *N // the node its start line is taken from (an export wraps a declaration)
}

var fnKinds = map[string]bool{
	"function_declaration": true, "generator_function_declaration": true, "function_expression": true, "function": true,
	"generator_function": true, "arrow_function": true, "method_definition": true,
}

func isFn(n *N) bool { return n != nil && fnKinds[n.Kind] }

// body is a function's body (a statement block or an expression).
func body(n *N) *N { return n.F("body") }

func isBlock(n *N) bool { return n != nil && n.Kind == "statement_block" }

var suiteCalls = map[string]bool{"describe": true, "context": true, "suite": true}

// index lists the outermost named functions of the file.
func (S *Source) index() {
	seen := map[string]int{}
	add := func(name, owner, member string, node, start *N) {
		seen[name]++
		if seen[name] > 1 {
			name = name + "#" + strconv.Itoa(seen[name])
		}
		if start == nil {
			start = node
		}
		f := &fnInfo{Fn: &lang.Fn{Name: name, Owner: owner, Member: member, S: S.StartLine(start), E: S.EndLine(node)}, node: node, start: start}
		f.Fn.Node = f
		S.funcs = append(S.funcs, f)
	}
	var visit func(n *N, prefix string)
	class := func(c *N, name string) {
		for _, m := range c.F("body").NK() {
			switch m.Kind {
			case "method_definition":
				if body(m) != nil {
					mem := S.T(m.F("name"))
					add(name+"."+mem, name, mem, m, nil)
				}
			case "public_field_definition", "field_definition":
				if v := m.F("value"); isFn(v) {
					mem := S.T(m.F("name"))
					add(name+"."+mem, name, mem, v, nil)
				}
			}
		}
	}
	object := func(o *N, name string) {
		for _, p := range o.NK() {
			switch p.Kind {
			case "method_definition":
				mem := S.T(p.F("name"))
				add(name+"."+mem, name, mem, p, nil)
			case "pair":
				if v := p.F("value"); isFn(v) {
					mem := strings.Trim(S.T(p.F("key")), `"'`)
					add(name+"."+mem, name, mem, v, nil)
				}
			}
		}
	}
	// a value bound to a name: a function, an object of methods, a class, or a call that wraps a function
	bound := func(v *N, name string, start *N) bool {
		switch {
		case v == nil:
			return false
		case isFn(v):
			add(name, "", "", v, start)
		case v.Kind == "object":
			object(v, name)
		case v.Kind == "class":
			class(v, name)
		case v.Kind == "call_expression":
			for _, a := range v.F("arguments").NK() {
				if isFn(a) {
					add(name, "", "", a, start)
					return true
				}
			}
			return false
		default:
			return false
		}
		return true
	}
	visit = func(n *N, prefix string) {
		switch n.Kind {
		case "export_statement":
			if d := n.F("declaration"); d != nil {
				if d.Kind == "function_declaration" || d.Kind == "generator_function_declaration" {
					name := "default"
					if nm := d.F("name"); nm != nil {
						name = S.T(nm)
					}
					add(prefix+name, "", "", d, n)
					return
				}
				visit(d, prefix)
				return
			}
			if v := n.F("value"); v != nil {
				if !bound(v, prefix+"default", n) {
					visit(v, prefix)
				}
			}
			return
		case "function_declaration", "generator_function_declaration":
			name := "default"
			if nm := n.F("name"); nm != nil {
				name = S.T(nm)
			}
			add(prefix+name, "", "", n, nil)
			return
		case "class_declaration", "abstract_class_declaration":
			class(n, prefix+S.T(n.F("name")))
			return
		case "lexical_declaration", "variable_declaration":
			for _, d := range n.NK() {
				if d.Kind != "variable_declarator" {
					continue
				}
				if nm := d.F("name"); nm != nil && nm.Kind == "identifier" {
					if bound(d.F("value"), prefix+S.T(nm), nil) {
						continue
					}
				}
				visit(d, prefix)
			}
			return
		case "expression_statement":
			e := n.First()
			if e != nil && e.Kind == "assignment_expression" {
				if v := e.F("right"); isFn(v) {
					add(prefix+js.Collapse(S.T(e.F("left"))), "", "", v, nil)
					return
				}
			}
			if e != nil && e.Kind == "call_expression" {
				callee := S.calleeName(e.F("function"))
				base := strings.Split(callee, ".")[0]
				args := e.F("arguments").NK()
				label := callee
				if len(args) > 0 && (args[0].Kind == "string" || args[0].Kind == "template_string") {
					label = callee + "(" + js.Short(S.T(args[0]), 70) + ")"
				}
				var cb *N
				for _, a := range args {
					if isFn(a) && isBlock(body(a)) {
						cb = a
						break
					}
				}
				if cb != nil {
					if suiteCalls[base] {
						for _, st := range body(cb).NK() {
							visit(st, prefix+label+".")
						}
						return
					}
					add(prefix+label, "", "", cb, nil)
					return
				}
			}
		}
		if isFn(n) {
			if isBlock(body(n)) {
				add(prefix+"anonymous", "", "", n, nil)
			}
			return
		}
		for _, k := range n.NK() {
			visit(k, prefix)
		}
	}
	visit(S.Root, "")
}

// Funcs lists the outermost named functions.
func (S *Source) Funcs() []*lang.Fn {
	out := make([]*lang.Fn, len(S.funcs))
	for i, f := range S.funcs {
		out[i] = f.Fn
		out[i].Sig = S.SigAs(f.Fn, f.Name)
	}
	return out
}

// Find finds a function by name. A name that is not an outermost function is looked for anywhere: the first
// function declaration or variable with a function value of that name.
func (S *Source) Find(name string) *lang.Fn {
	for _, f := range S.funcs {
		if f.Name == name {
			f.Fn.Sig = S.SigAs(f.Fn, f.Name)
			return f.Fn
		}
	}
	if strings.Contains(name, ".") {
		return nil
	}
	var hit *fnInfo
	var visit func(n *N)
	visit = func(n *N) {
		if hit != nil {
			return
		}
		if (n.Kind == "function_declaration" || n.Kind == "generator_function_declaration") && n.F("name") != nil && S.T(n.F("name")) == name {
			start := n
			if n.Parent != nil && n.Parent.Kind == "export_statement" {
				start = n.Parent
			}
			hit = &fnInfo{Fn: &lang.Fn{Name: name}, node: n, start: start}
		} else if n.Kind == "variable_declarator" && n.F("name") != nil && S.T(n.F("name")) == name && isFn(n.F("value")) && n.F("value").Kind != "method_definition" {
			hit = &fnInfo{Fn: &lang.Fn{Name: name}, node: n.F("value"), start: n.F("value")}
		}
		for _, k := range n.Kids {
			visit(k)
		}
	}
	visit(S.Root)
	if hit == nil {
		return nil
	}
	hit.Fn.S, hit.Fn.E = S.StartLine(hit.start), S.EndLine(hit.node)
	hit.Fn.Node = hit
	hit.Fn.Sig = S.SigAs(hit.Fn, name)
	return hit.Fn
}

func info(fn *lang.Fn) *fnInfo { return fn.Node.(*fnInfo) }

// params is a function's parameter nodes (the pattern of each).
func (S *Source) params(f *N) []*N {
	if p := f.F("parameter"); p != nil {
		return []*N{p}
	}
	var out []*N
	for _, p := range f.F("parameters").NK() {
		switch p.Kind {
		case "required_parameter", "optional_parameter":
			if pat := p.F("pattern"); pat != nil {
				out = append(out, pat)
			} else {
				out = append(out, p.First())
			}
		case "assignment_pattern":
			out = append(out, p.F("left"))
		default:
			out = append(out, p)
		}
	}
	return out
}

// paramIdent is a parameter's name when it is a plain identifier ("args" for ...args).
func (S *Source) paramIdent(p *N) (string, bool) {
	if p == nil {
		return "", false
	}
	if p.Kind == "rest_pattern" {
		p = p.First()
		if p == nil {
			return "", false
		}
	}
	if p.Kind == "identifier" || p.Kind == "this" {
		return S.T(p), true
	}
	return "", false
}

// sigParams writes parameters for a signature: names, { a, b } for an object pattern, else […].
func (S *Source) sigParams(f *N) string {
	var out []string
	for _, p := range S.params(f) {
		if id, ok := S.paramIdent(p); ok {
			out = append(out, id)
			continue
		}
		if p != nil && p.Kind == "object_pattern" {
			var names []string
			for _, e := range p.NK() {
				switch e.Kind {
				case "shorthand_property_identifier_pattern":
					names = append(names, S.T(e))
				case "pair_pattern":
					// the caller writes the key; the local name follows it, so "onChoose: setChosen" names both
					v := e.F("value")
					if v != nil && v.Kind == "assignment_pattern" {
						v = v.F("left")
					}
					k, local := S.T(e.F("key")), S.T(v)
					if k != local && v != nil && v.Kind == "identifier" {
						k += ": " + local
					}
					names = append(names, k)
				case "object_assignment_pattern":
					names = append(names, S.T(e.F("left")))
				case "rest_pattern":
					names = append(names, S.T(e.First()))
				}
			}
			out = append(out, "{ "+strings.Join(names, ", ")+" }")
			continue
		}
		out = append(out, "[…]")
	}
	return strings.Join(out, ", ")
}

// shortParams writes parameters as the skeleton's fnName: names, else {…}.
func (S *Source) shortParams(f *N) string {
	var out []string
	for _, p := range S.params(f) {
		if id, ok := S.paramIdent(p); ok {
			out = append(out, id)
		} else {
			out = append(out, "{…}")
		}
	}
	return strings.Join(out, ", ")
}

// modifiers that stay visible in a signature (private, static, async): dropping one is a change a reviewer must see
func (S *Source) modifiers(f *N) string {
	var out []string
	for _, k := range f.Kids {
		if k.Field == "name" || k.Field == "parameters" || k.Field == "parameter" || k.Field == "body" {
			break
		}
		t := S.T(k)
		if js.Contains([]string{"private", "protected", "public", "static", "async"}, t) {
			out = append(out, t+" ")
		}
	}
	return strings.Join(out, "")
}

// SigAs is a function's signature, written with the given name.
func (S *Source) SigAs(fn *lang.Fn, name string) string {
	f := info(fn).node
	asy := S.modifiers(f)
	params := S.sigParams(f)
	switch f.Kind {
	case "method_definition":
		return asy + "method " + name + "(" + params + ")"
	case "arrow_function", "function_expression", "function", "generator_function":
		// a callback of a call (a test, a route): the call, then the callback
		if f.Parent != nil && f.Parent.Kind == "arguments" {
			call := lastLabel(name)
			if strings.HasSuffix(call, ")") {
				return strings.TrimSuffix(call, ")") + ", " + asy + "(" + params + ") =>"
			}
			return call + "(" + asy + "(" + params + ") =>"
		}
		parts := strings.Split(name, ".")
		return "const " + parts[len(parts)-1] + " = " + asy + "(" + params + ") =>"
	}
	n := name
	if nm := f.F("name"); nm != nil {
		n = S.T(nm)
	}
	return asy + "function " + n + "(" + params + ")"
}

// lastLabel is the last call of a name like describe("a").it("b") (dots inside strings do not split it).
func lastLabel(name string) string {
	depth, quote, start := 0, byte(0), 0
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == '.' && depth == 0 && i+1 < len(name) && name[i+1] != '.':
			// a dot between calls starts a new label only after a closing parenthesis
			if i > 0 && name[i-1] == ')' {
				start = i + 1
			}
		}
	}
	return name[start:]
}

// calleeName is a call's callee as a short name: a curried call (it.each([...])) keeps its function, not its
// arguments, and white space is collapsed.
func (S *Source) calleeName(n *N) string {
	if n == nil {
		return ""
	}
	if n.Kind == "call_expression" {
		return S.calleeName(n.F("function")) + "(…)"
	}
	return js.Short(js.Collapse(S.T(n)), 60)
}
