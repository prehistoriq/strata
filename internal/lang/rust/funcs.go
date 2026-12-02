package rust

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

type fnInfo struct {
	*lang.Fn
	node *N
}

func info(fn *lang.Fn) *fnInfo { return fn.Node.(*fnInfo) }

// start is the first attribute above an item (#[test]), or the item.
func start(n *N) *N {
	if n.Parent == nil {
		return n
	}
	first, seen := n, false
	for k := len(n.Parent.Kids) - 1; k >= 0; k-- {
		x := n.Parent.Kids[k]
		if x == n {
			seen = true
			continue
		}
		if !seen || x.Kind == "comment" {
			continue
		}
		if x.Kind != "attribute_item" {
			break
		}
		first = x
	}
	return first
}

// typeName is a type without its parameters: Store for Store<T>, &Store, m::Store.
func (S *Source) typeName(t *N) string {
	for t != nil {
		switch t.Kind {
		case "generic_type", "reference_type", "pointer_type":
			if x := t.F("type"); x != nil {
				t = x
				continue
			}
		case "scoped_type_identifier":
			if x := t.F("name"); x != nil {
				t = x
				continue
			}
		}
		return js.Collapse(S.T(t))
	}
	return "_"
}

var (
	reNumber   = regexp.MustCompile(`#\d+$`) // what index adds to a name; "r#type" is a name
	reLifetime = regexp.MustCompile(`<'\w+(?:, '\w+)*>|'\w+,? `)
)

// traitName is a trait with its type arguments, so that From<A> and From<B> for one type are two: From<io::Error>.
// Lifetimes and bindings (Iterator<Item = T>) do not tell two impls apart.
func (S *Source) traitName(t *N) string {
	name := S.typeName(t)
	if t.Kind != "generic_type" {
		return name
	}
	var args []string
	for _, a := range t.F("type_arguments").NK() {
		if a.Kind != "lifetime" && a.Kind != "type_binding" {
			args = append(args, reLifetime.ReplaceAllString(js.Collapse(S.T(a)), ""))
		}
	}
	if len(args) == 0 {
		return name
	}
	return name + "<" + strings.Join(args, ", ") + ">"
}

// index lists the named functions of the file: functions, the methods of impl and trait blocks, those of modules.
func (S *Source) index() {
	seen := map[string]int{}
	add := func(name, owner, member string, n *N) {
		if n.F("body") == nil {
			return
		}
		seen[name]++
		if k := seen[name]; k > 1 {
			name += "#" + strconv.Itoa(k) // the same name under another cfg, or for another type parameter
		}
		f := &fnInfo{Fn: &lang.Fn{Name: name, Owner: owner, Member: member, S: S.StartLine(start(n)), E: S.EndLine(n)}, node: n}
		f.Fn.Node = f
		S.funcs = append(S.funcs, f)
	}
	var visit func(nodes []*N, mod, owner, trait string)
	visit = func(nodes []*N, mod, owner, trait string) {
		for _, n := range nodes {
			switch n.Kind {
			case "function_item":
				m := S.T(n.F("name"))
				if owner == "" {
					add(mod+m, "", "", n)
				} else {
					add(mod+owner+"."+trait+m, mod+owner, trait+m, n)
				}
			case "impl_item":
				tr := ""
				if t := n.F("trait"); t != nil {
					tr = S.traitName(t) + "::"
				}
				visit(n.F("body").NK(), mod, S.typeName(n.F("type")), tr)
			case "trait_item":
				visit(n.F("body").NK(), mod, S.T(n.F("name")), "")
			case "mod_item":
				if b := n.F("body"); b != nil {
					visit(b.NK(), mod+S.T(n.F("name"))+"::", "", "")
				}
			}
		}
	}
	visit(S.Root.NK(), "", "", "")
}

// Funcs lists the named functions.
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

// params is the parameter names: "&mut self, a, (b, c)".
func (S *Source) params(list *N) string {
	var out []string
	for _, p := range list.NK() {
		switch p.Kind {
		case "attribute_item":
			continue
		case "parameter":
			if x := p.F("pattern"); x != nil {
				p = x
			}
		}
		out = append(out, js.Collapse(S.T(p)))
	}
	return strings.Join(out, ", ")
}

// SigAs is a function's signature, written with the given name: its modifiers, the parameters by name,
// the result.
func (S *Source) SigAs(fn *lang.Fn, name string) string { return S.sig(info(fn).node, name) }

func (S *Source) sig(n *N, name string) string {
	name = reNumber.ReplaceAllString(name, "")
	out := ""
	for _, k := range n.Kids {
		if k.Kind == "visibility_modifier" || k.Kind == "function_modifiers" {
			out += js.Collapse(S.T(k)) + " "
		}
	}
	out += "fn " + name + "(" + S.params(n.F("parameters")) + ")"
	if r := n.F("return_type"); r != nil {
		out += " -> " + js.Collapse(S.T(r))
	}
	return out
}
