package rust

import (
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

var itemKinds = map[string]string{
	"function_item": "function", "const_item": "const", "static_item": "const", "struct_item": "type", "union_item": "type", "type_item": "type",
	"enum_item": "enum", "trait_item": "interface", "macro_definition": "function",
}

// Names lists what the file declares at its top level, with no uses. A method is its type and name (Store.get).
func (S *Source) Names() *lang.Names {
	out := &lang.Names{}
	lines := len(S.Lines())
	add := func(id, decl *N, name, kind, module string, fn bool) {
		text := name
		if module != "" {
			text += " " + module
		}
		if kind == "const" {
			text = strings.TrimSuffix(js.Collapse(S.T(decl)), ";")
		}
		out.Bindings = append(out.Bindings, lang.Binding{Name: name, Line: S.LineOf(id), Kind: kind, S: 1, E: lines, Func: fn, Module: module, Text: text,
			DS: S.LineOf(start(decl)), DE: S.EndLine(decl)})
	}
	for _, n := range S.Root.NK() {
		switch n.Kind {
		case "use_declaration":
			if a := n.F("argument"); a != nil {
				S.uses(a, "", func(id *N, name, module string) { add(id, n, name, "import", module, false) })
			}
		case "impl_item":
			tr := ""
			if t := n.F("trait"); t != nil {
				tr = S.traitName(t) + "::"
			}
			for _, m := range n.F("body").NK() {
				if m.Kind == "function_item" {
					add(m.F("name"), m, S.typeName(n.F("type"))+"."+tr+S.T(m.F("name")), "function", "", true)
				}
			}
		case "mod_item":
			if n.F("body") != nil {
				add(n.F("name"), n, S.T(n.F("name")), "type", "", false)
			}
		default:
			if k := itemKinds[n.Kind]; k != "" && n.F("name") != nil {
				add(n.F("name"), n, S.T(n.F("name")), k, "", k == "function")
			}
		}
	}
	return out
}

// uses lists the names a use binds, each with its path.
func (S *Source) uses(n *N, prefix string, add func(id *N, name, module string)) {
	join := func(p string) string {
		if prefix == "" {
			return p
		}
		return prefix + "::" + p
	}
	switch n.Kind {
	case "scoped_use_list":
		if p := n.F("path"); p != nil {
			prefix = join(S.T(p))
		}
		S.uses(n.F("list"), prefix, add)
	case "use_list":
		for _, k := range n.NK() {
			S.uses(k, prefix, add)
		}
	case "use_as_clause":
		add(n.F("alias"), S.T(n.F("alias")), join(S.T(n.F("path"))))
	case "use_wildcard":
		add(n, "*", join(strings.TrimSuffix(S.T(n), "::*")))
	case "scoped_identifier":
		add(n, S.T(n.F("name")), join(S.T(n)))
	case "self":
		name := prefix[strings.LastIndex(prefix, ":")+1:]
		add(n, name, prefix)
	default:
		add(n, S.T(n), join(S.T(n)))
	}
}
