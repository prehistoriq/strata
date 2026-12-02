package golang

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

// Names lists what the file declares at its top level, with no uses: a package's names are visible in its other files,
// so one file cannot say what a name is. A method is its type and name (Store.Get).
func (S *Source) Names() *lang.Names {
	out := &lang.Names{}
	lines := len(S.Lines())
	add := func(id, decl *N, name, kind, module, text string, fn bool) {
		out.Bindings = append(out.Bindings, lang.Binding{Name: name, Line: S.LineOf(id), Kind: kind, S: 1, E: lines,
			Func: fn, Module: module, Text: js.Collapse(text), DS: S.LineOf(decl), DE: S.lastLine(decl)})
	}
	for _, n := range S.Root.NK() {
		switch n.Kind {
		case "function_declaration":
			id := n.F("name")
			add(id, n, S.T(id), "function", "", S.T(id), true)
		case "method_declaration":
			id := n.F("name")
			owner, _ := S.receiver(n)
			name := owner + "." + S.T(id)
			add(id, n, name, "function", "", name, true)
		case "import_declaration":
			for _, sp := range all(n, "import_spec") {
				module := strings.Trim(S.T(sp.F("path")), "\"`")
				id, name := sp.F("path"), importName(module)
				if a := sp.F("name"); a != nil {
					id, name = a, S.T(a)
				}
				add(id, n, name, "import", module, name+" "+module, false)
			}
		case "const_declaration", "var_declaration":
			kind := strings.TrimSuffix(n.Kind, "_declaration")
			for _, sp := range all(n, kind+"_spec") {
				vals := sp.F("value").NK()
				i := 0
				for _, id := range sp.Fs("name") {
					if !id.Named {
						continue
					}
					fn := i < len(vals) && isFn(vals[i])
					i++
					text := S.T(sp)
					if fn {
						text = S.T(id)
					}
					add(id, n, S.T(id), kind, "", text, fn)
				}
			}
		case "type_declaration":
			for _, sp := range append(all(n, "type_spec"), all(n, "type_alias")...) {
				kind := "type"
				if t := sp.F("type"); t != nil && t.Kind == "interface_type" {
					kind = "interface"
				}
				id := sp.F("name")
				add(id, n, S.T(id), kind, "", S.T(id), false)
			}
		}
	}
	return out
}

var reVersion = regexp.MustCompile(`/v\d+$|\.v\d+$`)

// importName is what a package is called by, as its path tells it: rand for math/rand/v2, yaml for gopkg.in/yaml.v3.
func importName(path string) string {
	path = reVersion.ReplaceAllString(path, "")
	return path[strings.LastIndexByte(path, '/')+1:]
}

// lastLine is the line a node's text ends on (a declaration may end with its line break).
func (S *Source) lastLine(n *N) int {
	return S.Line(n.Start + len(strings.TrimRight(S.T(n), " \t\r\n")))
}

// all is the specs of one kind in a declaration, grouped or not; not those inside its values.
func all(n *N, kind string) []*N {
	var out []*N
	for _, k := range n.NK() {
		switch {
		case k.Kind == kind:
			out = append(out, k)
		case strings.HasSuffix(k.Kind, "_list"):
			out = append(out, all(k, kind)...)
		}
	}
	return out
}
