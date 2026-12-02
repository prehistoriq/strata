package langs

import (
	"testing"

	"github.com/prehistoriq/strata/internal/lang"
)

func TestID(t *testing.T) {
	for path, want := range map[string]string{
		"a.ts": "typescript", "a.mts": "typescript", "a.cts": "typescript", "a.tsx": "tsx",
		"a.js": "javascript", "a.jsx": "javascript", "a.mjs": "javascript", "a.cjs": "javascript",
		"a.d.ts": "", "a.py": "python", "a.pyi": "", "py": "", "a.rs": "rust", "rs": "", "a.go": "go", "a_test.go": "go", "go": "", "ts": "", "Makefile": "",
	} {
		if got := ID(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
		if (For(path) == nil) != (want == "") {
			t.Errorf("%s: For %v", path, For(path))
		}
	}
}

// A language has everything the engine asks of it: a nil function would stop a build. Its lexicon's ID is its own:
// two languages with one ID would share cached answers.
func TestLexiconsComplete(t *testing.T) {
	ids := map[string]lang.Language{}
	for _, l := range all {
		x := l.Lexicon()
		if x.Token == nil || x.Assign == nil || x.IsComment == nil || x.CommentText == nil || x.CutComment == nil || x.LineComments == nil ||
			x.Strings == nil || x.Strip == nil || x.Operators == nil || x.SimplePhrase == nil || x.AssignOps == nil || x.Quotes == "" || (x.TopReturn == nil && !x.TreeReturns) || x.ContEnd == nil || x.ContStart == nil ||
			x.DropCode == nil || len(x.OpForms) == 0 || len(x.Keywords) == 0 || len(x.NoValue) == 0 {
			t.Errorf("%T: an incomplete lexicon", l)
		}
		if other, ok := ids[x.ID]; ok {
			t.Errorf("%T and %T have one lexicon ID %q", other, l, x.ID)
		}
		ids[x.ID] = l
	}
}

// A page cuts a file into its parts by the names declared at its top level: every language lists them, visible in the
// whole file.
func TestNames(t *testing.T) {
	samples := map[string]string{ // by Lexicon.ID
		"":       "import { a } from \"./a\";\nconst n = 1;\nexport function f() { return a(n); }\n",
		"go":     "package p\n\nimport \"fmt\"\n\nconst n = 1\n\nfunc f() { fmt.Println(n) }\n",
		"python": "import os\n\nn = 1\n\ndef f():\n    return os.path(n)\n",
		"rust":   "use std::fs;\n\nconst N: u8 = 1;\n\nfn f() -> u8 { fs::x(N) }\n",
	}
	paths := map[string]string{"": "a.ts", "go": "a.go", "python": "a.py", "rust": "a.rs"}
	for _, l := range all {
		id := l.Lexicon().ID
		src, ok := samples[id]
		if !ok {
			t.Errorf("%T: no sample", l)
			continue
		}
		f, err := l.Parse(paths[id], src)
		if err != nil {
			t.Fatal(err)
		}
		kinds := map[string]bool{}
		for _, b := range f.Names().Bindings {
			if b.S == 1 && b.E >= len(f.Lines()) {
				kinds[b.Kind] = true
			}
		}
		if !kinds["import"] || !(kinds["const"] || kinds["var"]) || !kinds["function"] {
			t.Errorf("%T: top-level names of kinds %v", l, kinds)
		}
	}
}
