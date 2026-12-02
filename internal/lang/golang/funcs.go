package golang

import (
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

type fnInfo struct {
	*lang.Fn
	node *N     // the function: its parameters and body
	recv string // a method's receiver type as written: "Store", "*Store"
}

func info(fn *lang.Fn) *fnInfo { return fn.Node.(*fnInfo) }

func isFn(n *N) bool { return n != nil && n.Kind == "func_literal" }

// stmts is a block's statements: tree-sitter puts them in a list of their own.
func stmts(block *N) []*N {
	var out []*N
	for _, k := range block.NK() {
		if k.Kind == "statement_list" {
			out = append(out, stmts(k)...)
		} else if k.Kind != "empty_statement" {
			out = append(out, k)
		}
	}
	return out
}

// index lists the outermost named functions of the file: functions, methods, and the functions package variables hold
// (a function, a call that takes one, a field of a struct).
func (S *Source) index() {
	seen := map[string]int{}
	add := func(name, owner, member, recv string, node, start *N) {
		if node.F("body") == nil {
			return // declared here, written in assembly
		}
		seen[name]++
		if seen[name] > 1 {
			name += "#" + strconv.Itoa(seen[name]) // init, or a name under build tags
		}
		f := &fnInfo{Fn: &lang.Fn{Name: name, Owner: owner, Member: member, S: S.StartLine(start), E: S.EndLine(node)}, node: node, recv: recv}
		f.Fn.Node = f
		S.funcs = append(S.funcs, f)
	}
	var bound func(v *N, name string, start *N)
	bound = func(v *N, name string, start *N) {
		switch {
		case isFn(v):
			add(name, "", "", "", v, start)
		case v.Kind == "unary_expression":
			bound(v.F("operand"), name, start)
		case v.Kind == "composite_literal":
			for _, e := range v.F("body").NK() {
				if k, x := e.F("key").First(), e.F("value").First(); e.Kind == "keyed_element" && k != nil && isFn(x) {
					m := strings.Trim(S.T(k), "\"`")
					add(name+"."+m, name, m, "", x, e)
				}
			}
		case v.Kind == "call_expression":
			for _, a := range v.F("arguments").NK() {
				if isFn(a) {
					add(name, "", "", "", a, start)
					return
				}
			}
		}
	}
	for _, n := range S.Root.NK() {
		switch n.Kind {
		case "function_declaration":
			add(S.T(n.F("name")), "", "", "", n, n)
		case "method_declaration":
			owner, recv := S.receiver(n)
			m := S.T(n.F("name"))
			add(owner+"."+m, owner, m, recv, n, n)
		case "var_declaration":
			specs := all(n, "var_spec")
			for _, sp := range specs {
				start := sp
				if len(specs) == 1 {
					start = n
				}
				names, vals := sp.Fs("name"), sp.F("value").NK()
				var ids []*N
				for _, x := range names {
					if x.Named {
						ids = append(ids, x)
					}
				}
				for i, v := range vals {
					if i < len(ids) {
						bound(v, S.T(ids[i]), start)
					}
				}
			}
		}
	}
}

// receiver is a method's type name and the receiver type as written, without type parameters.
func (S *Source) receiver(m *N) (name, typ string) {
	p := m.F("receiver").First()
	t := p.F("type")
	for t != nil {
		switch t.Kind {
		case "pointer_type", "parenthesized_type":
			if t.Kind == "pointer_type" {
				typ = "*"
			}
			t = t.First()
			continue
		case "generic_type":
			t = t.F("type")
			continue
		}
		return S.T(t), typ + S.T(t)
	}
	return "_", "_"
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

// Find finds a function by name.
func (S *Source) Find(name string) *lang.Fn {
	for _, f := range S.funcs {
		if f.Name == name {
			f.Fn.Sig = S.SigAs(f.Fn, f.Name)
			return f.Fn
		}
	}
	return nil
}

// params is the parameter names of a list: "ctx, id, opts...", a type where a parameter has no name.
func (S *Source) params(list *N) string {
	var out []string
	for _, p := range list.NK() {
		dots := ""
		if p.Kind == "variadic_parameter_declaration" {
			dots = "..."
		}
		named := false
		for _, x := range p.Fs("name") {
			if x.Named {
				out = append(out, S.T(x)+dots)
				named = true
			}
		}
		if t := p.F("type"); !named && t != nil {
			out = append(out, dots+js.Collapse(S.T(t)))
		}
	}
	return strings.Join(out, ", ")
}

// SigAs is a function's signature, written with the given name: the parameters by name, the results by type.
func (S *Source) SigAs(fn *lang.Fn, name string) string {
	f := info(fn)
	name, _, _ = strings.Cut(name, "#") // the second init is init
	sig := "func " + name
	if strings.HasPrefix(f.recv, "*") {
		if owner, m, ok := strings.Cut(name, "."); ok {
			sig = "func (*" + owner + ")." + m
		}
	}
	if isFn(f.node) {
		sig = name + " = func"
	}
	sig += "(" + S.params(f.node.F("parameters")) + ")"
	if r := f.node.F("result"); r != nil {
		sig += " " + js.Collapse(S.T(r))
	}
	return sig
}
