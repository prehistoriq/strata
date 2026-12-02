package python

import (
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

type fnInfo struct {
	*lang.Fn
	node  *N // the function: its parameters and body
	whole *N // with its decorators
}

func info(fn *lang.Fn) *fnInfo { return fn.Node.(*fnInfo) }

func isFn(n *N) bool    { return n != nil && n.Kind == "function_definition" }
func isClass(n *N) bool { return n != nil && n.Kind == "class_definition" }

// def is the function or class of a statement, under its decorators.
func def(n *N) *N {
	if n.Kind == "decorated_definition" {
		return n.F("definition")
	}
	return n
}

// stmts is a block's statements, without the docstring of a function or a class.
func stmts(block *N) []*N {
	k := block.NK()
	if len(k) > 0 && (isFn(block.Parent) || isClass(block.Parent)) && k[0].Kind == "expression_statement" {
		if s := k[0].First(); s != nil && (s.Kind == "string" || s.Kind == "concatenated_string") {
			k = k[1:]
		}
	}
	return k
}

// index lists the outermost named functions of the file: functions, and methods of classes, also under an if or a try.
func (S *Source) index() {
	seen := map[string]int{}
	var visit func(nodes []*N, owner string)
	visit = func(nodes []*N, owner string) {
		for _, n := range nodes {
			switch d := def(n); {
			case isFn(d):
				m := S.T(d.F("name"))
				name, member := m, ""
				if owner != "" {
					name, member = owner+"."+m, m
				}
				seen[name]++
				if k := seen[name]; k > 1 {
					name += "#" + strconv.Itoa(k) // an overload, a property's setter
				}
				f := &fnInfo{Fn: &lang.Fn{Name: name, Owner: owner, Member: member, S: S.StartLine(n), E: S.EndLine(d)}, node: d, whole: n}
				f.Fn.Node = f
				S.funcs = append(S.funcs, f)
			case isClass(d):
				name := S.T(d.F("name"))
				if owner != "" {
					name = owner + "." + name
				}
				visit(d.F("body").NK(), name)
			default:
				for _, b := range blocks(n) {
					visit(b.NK(), owner)
				}
			}
		}
	}
	visit(S.Root.NK(), "")
}

// blocks is the blocks of an if, a try, a with or a loop.
func blocks(n *N) []*N {
	var out []*N
	switch n.Kind {
	case "if_statement", "try_statement", "with_statement", "for_statement", "while_statement", "elif_clause", "else_clause", "except_clause", "finally_clause":
		for _, k := range n.NK() {
			if k.Kind == "block" {
				out = append(out, k)
			} else {
				out = append(out, blocks(k)...)
			}
		}
	}
	return out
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

// params is the parameter names: "self, a, *args, **kw".
func (S *Source) params(list *N) string {
	var out []string
	for _, p := range list.NK() {
		switch p.Kind {
		case "default_parameter", "typed_default_parameter":
			p = p.F("name")
		case "typed_parameter":
			p = p.First()
		}
		out = append(out, S.T(p))
	}
	return strings.Join(out, ", ")
}

// head is "async def name(params) -> result".
func (S *Source) head(d *N, name string) string {
	t := "def " + name + "(" + S.params(d.F("parameters")) + ")"
	if d.Has("async", S.Src) {
		t = "async " + t
	}
	if r := d.F("return_type"); r != nil {
		t += " -> " + js.Collapse(S.T(r))
	}
	return t
}

// decorators is a definition's decorators on one line, each followed by a space: they change what a function is.
func (S *Source) decorators(whole *N) string {
	out := ""
	for _, k := range whole.NK() {
		if k.Kind == "decorator" {
			out += js.Collapse(S.T(k)) + " "
		}
	}
	return out
}

// SigAs is a function's signature, written with the given name: its decorators, the parameters by name, the result.
func (S *Source) SigAs(fn *lang.Fn, name string) string {
	f := info(fn)
	name, _, _ = strings.Cut(name, "#")
	return S.decorators(f.whole) + S.head(f.node, name)
}
