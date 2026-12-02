package python

import (
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

// Names lists what the file declares at its top level (also under an if or a try), with no uses.
func (S *Source) Names() *lang.Names {
	out := &lang.Names{}
	lines := len(S.Lines())
	add := func(id, decl *N, name, kind, module, text string, fn bool) {
		out.Bindings = append(out.Bindings, lang.Binding{Name: name, Line: S.LineOf(id), Kind: kind, S: 1, E: lines,
			Func: fn, Module: module, Text: js.Collapse(text), DS: S.LineOf(decl), DE: S.EndLine(decl)})
	}
	var visit func(nodes []*N)
	visit = func(nodes []*N) {
		for _, n := range nodes {
			switch d := def(n); d.Kind {
			case "function_definition", "class_definition":
				id := d.F("name")
				add(id, n, S.T(id), strings.TrimSuffix(d.Kind, "_definition"), "", S.T(id), true)
			case "import_statement", "import_from_statement", "future_import_statement":
				from := ""
				if m := d.F("module_name"); m != nil {
					from = S.T(m)
				}
				for _, x := range d.Fs("name") {
					if !x.Named {
						continue
					}
					id, name, module := x, S.T(x), from
					if x.Kind == "aliased_import" {
						id = x.F("alias")
						name = S.T(id)
						if from == "" {
							module = S.T(x.F("name"))
						}
					} else if from == "" {
						module = name
						name, _, _ = strings.Cut(name, ".") // import a.b binds a
					}
					add(id, n, name, "import", module, name+" "+module, false)
				}
			case "type_alias_statement":
				if id := d.First(); id != nil {
					add(id, n, S.T(id), "type", "", S.T(id), false)
				}
			case "expression_statement":
				a := d.First()
				if a == nil || a.Kind != "assignment" {
					continue
				}
				ids := []*N{a.F("left")}
				if ids[0] != nil && (ids[0].Kind == "pattern_list" || ids[0].Kind == "tuple_pattern") {
					ids = ids[0].NK()
				}
				for _, id := range ids {
					if id != nil && id.Kind == "identifier" {
						add(id, n, S.T(id), "var", "", S.T(a), a.F("right") != nil && a.F("right").Kind == "lambda")
					}
				}
			default:
				for _, b := range blocks(d) {
					visit(b.NK())
				}
			}
		}
	}
	visit(S.Root.NK())
	return out
}
