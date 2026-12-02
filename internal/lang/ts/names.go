package ts

import (
	"strings"

	"github.com/prehistoriq/strata/internal/lang"
)

// declKinds is the TypeScript declarations that name a type or an enum, and the binding kind of each.
var declKinds = map[string]string{"type_alias_declaration": "type", "interface_declaration": "interface", "enum_declaration": "enum"}

// Names resolves the file's names with JavaScript's scope rules: const, let, class and catch bindings are visible in
// their block, var and function declarations in their function, parameters in their function, imports in the file.
// Every identifier that is not a declared name, a property or a type is a use, resolved to the innermost binding
// whose scope holds it. Type aliases, interfaces and enums are bindings too (block-scoped, like a class), so a tool can
// cut a file into its parts. A use resolves to an enum, never to a type alias or an interface: those name no value,
// and a const or class of the same name may share the scope.
func (S *Source) Names() *lang.Names {
	out := &lang.Names{}
	byScope := map[*N][]int{} // scope node → its bindings
	scopeOf := map[*N]bool{}
	isFn := func(n *N) bool { return fnKinds[n.Kind] }
	isScope := func(n *N) bool {
		switch n.Kind {
		case "program", "statement_block", "for_statement", "for_in_statement", "catch_clause", "class_body", "switch_body":
			return true
		}
		return isFn(n)
	}
	enclosing := func(n *N, fnOnly bool) *N {
		for p := n.Parent; p != nil; p = p.Parent {
			if (fnOnly && (isFn(p) || p.Kind == "program")) || (!fnOnly && isScope(p)) {
				return p
			}
		}
		return S.Root
	}
	fnOf := func(n *N) (int, int) {
		for p := n.Parent; p != nil; p = p.Parent {
			if isFn(p) {
				return S.LineOf(p), S.EndLine(p)
			}
		}
		return 0, 0
	}
	norm := func(t string) string { return strings.Join(strings.Fields(t), " ") }
	declText := func(id *N) string {
		// the smallest construct that declares the name: a declarator, a parameter, an import specifier, a pattern
		for p := id.Parent; p != nil; p = p.Parent {
			switch p.Kind {
			case "variable_declarator", "required_parameter", "optional_parameter", "import_specifier", "catch_clause":
				if p.Kind == "catch_clause" {
					return S.T(id)
				}
				return norm(S.T(p))
			case "formal_parameters", "statement_block", "program":
				return S.T(id)
			}
		}
		return S.T(id)
	}
	declNode := func(id *N) *N {
		for p := id.Parent; p != nil; p = p.Parent {
			switch p.Kind {
			case "lexical_declaration", "variable_declaration", "function_declaration", "generator_function_declaration", "class_declaration", "type_alias_declaration", "interface_declaration", "enum_declaration", "required_parameter", "optional_parameter", "import_statement", "catch_clause":
				return p
			case "formal_parameters", "statement_block", "program":
				return id
			}
		}
		return id
	}
	add := func(id *N, kind string, scope *N, fn bool, module string) {
		fs, fe := fnOf(id)
		text := declText(id)
		dn := declNode(id)
		if kind == "function" || kind == "class" || lang.TypeKind(kind) {
			text = S.T(id) // a function's body is not its binding
		}
		b := lang.Binding{Name: S.T(id), Line: S.LineOf(id), Kind: kind, S: S.LineOf(scope), E: S.EndLine(scope), FnS: fs, FnE: fe, Func: fn, Module: module, Text: text + " " + module, DS: S.LineOf(dn), DE: S.EndLine(dn)}
		if !lang.TypeKind(kind) || kind == "enum" { // a type's name is not a value: "User" in "User.parse()" is the const
			scopeOf[scope] = true
			byScope[scope] = append(byScope[scope], len(out.Bindings))
		}
		out.Bindings = append(out.Bindings, b)
	}
	declared := map[*N]bool{} // identifier nodes that are names being declared
	var pattern func(p *N, kind string, scope *N, fn bool)
	pattern = func(p *N, kind string, scope *N, fn bool) {
		if p == nil {
			return
		}
		switch p.Kind {
		case "identifier", "shorthand_property_identifier_pattern":
			declared[p] = true
			add(p, kind, scope, fn, "")
		case "object_pattern", "array_pattern":
			for _, k := range p.NK() {
				pattern(k, kind, scope, false)
			}
		case "pair_pattern":
			pattern(p.F("value"), kind, scope, false)
		case "rest_pattern":
			pattern(p.First(), kind, scope, false)
		case "assignment_pattern":
			pattern(p.F("left"), kind, scope, false)
		case "object_assignment_pattern":
			pattern(p.F("left"), kind, scope, false)
		}
	}
	params := func(fn *N) {
		if p := fn.F("parameter"); p != nil { // x => …
			pattern(p, "param", fn, false)
		}
		for _, p := range fn.F("parameters").NK() {
			switch p.Kind {
			case "required_parameter", "optional_parameter":
				pattern(p.F("pattern"), "param", fn, false)
			default:
				pattern(p, "param", fn, false)
			}
		}
	}
	fnValue := func(v *N) bool {
		if v == nil {
			return false
		}
		if isFn(v) || v.Kind == "class" {
			return true
		}
		// useCallback(() => …), memo(function …): a call whose first argument is a function
		if v.Kind == "call_expression" {
			if a := v.F("arguments").First(); a != nil && isFn(a) {
				return true
			}
		}
		return false
	}
	var walk func(n *N)
	walk = func(n *N) {
		switch {
		case n.Kind == "variable_declarator":
			kind := "var"
			scope := enclosing(n, true)
			if d := n.Parent; d != nil && d.Kind == "lexical_declaration" {
				kind = "const"
				if d.Has("let", S.Src) {
					kind = "let"
				}
				scope = enclosing(n, false)
			}
			pattern(n.F("name"), kind, scope, fnValue(n.F("value")))
		case n.Kind == "function_declaration" || n.Kind == "generator_function_declaration":
			if id := n.F("name"); id != nil {
				declared[id] = true
				add(id, "function", enclosing(n, false), true, "")
			}
			params(n)
		case n.Kind == "class_declaration":
			if id := n.F("name"); id != nil {
				declared[id] = true
				add(id, "class", enclosing(n, false), true, "")
			}
		case declKinds[n.Kind] != "":
			if id := n.F("name"); id != nil {
				declared[id] = true
				add(id, declKinds[n.Kind], enclosing(n, false), false, "")
			}
		case isFn(n):
			if id := n.F("name"); id != nil && n.Kind == "function_expression" {
				declared[id] = true
				add(id, "function", n, true, "")
			}
			params(n)
		case n.Kind == "catch_clause":
			pattern(n.F("parameter"), "catch", n, false)
		case n.Kind == "for_in_statement":
			kind := "var"
			if n.Has("const", S.Src) || n.Has("let", S.Src) {
				kind = "const"
			}
			scope := n
			if kind == "var" {
				scope = enclosing(n, true)
			}
			if n.Has("const", S.Src) || n.Has("let", S.Src) || n.Has("var", S.Src) {
				pattern(n.F("left"), kind, scope, false)
			}
		case n.Kind == "import_statement":
			module := ""
			if s := n.F("source"); s != nil && len(S.T(s)) >= 2 {
				module = S.T(s)[1 : len(S.T(s))-1]
			}
			var imp func(k *N)
			imp = func(k *N) {
				switch k.Kind {
				case "import_specifier":
					id := k.F("alias")
					if id == nil {
						id = k.F("name")
					}
					if id != nil {
						declared[id] = true
						add(id, "import", S.Root, false, module)
					}
					return
				case "identifier":
					declared[k] = true
					add(k, "import", S.Root, false, module)
					return
				}
				for _, c := range k.NK() {
					imp(c)
				}
			}
			if c := n.First(); c != nil && c.Kind == "import_clause" {
				imp(c)
			}
		}
		for _, k := range n.Kids {
			walk(k)
		}
	}
	walk(S.Root)

	resolve := func(n *N, name string) int {
		for p := n.Parent; p != nil; p = p.Parent {
			if !scopeOf[p] {
				continue
			}
			for _, i := range byScope[p] {
				if out.Bindings[i].Name == name {
					return i
				}
			}
		}
		return -1
	}
	var uses func(n *N)
	uses = func(n *N) {
		switch n.Kind {
		case "identifier", "shorthand_property_identifier":
			if !declared[n] && n.Parent != nil && n.Parent.Kind != "jsx_closing_element" {
				name := S.T(n)
				r := lang.Ref{Name: name, Line: S.LineOf(n), Decl: resolve(n, name), Obj: -1}
				p := n.Parent
				switch {
				case (p.Kind == "assignment_expression" || p.Kind == "augmented_assignment_expression") && p.F("left") == n:
					r.Write, r.Text = true, norm(S.T(p))
				case p.Kind == "update_expression":
					r.Write, r.Text = true, norm(S.T(p))
				case p.Kind == "call_expression" && p.F("function") == n:
					r.Call = true
				}
				out.Refs = append(out.Refs, r)
			}
		case "call_expression":
			if f := n.F("function"); f != nil && f.Kind == "member_expression" {
				if p := f.F("property"); p != nil {
					obj := -1
					if o := f.F("object"); o != nil && o.Kind == "identifier" {
						obj = resolve(o, S.T(o))
					}
					out.Refs = append(out.Refs, lang.Ref{Name: S.T(p), Line: S.LineOf(p), Decl: -1, Obj: obj, Call: true, Member: true})
				}
			}
		}
		for _, k := range n.Kids {
			uses(k)
		}
	}
	uses(S.Root)
	return out
}
