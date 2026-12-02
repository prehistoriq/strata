package skeleton

import (
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/tree"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tsts "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// toy is a Grammar with one statement of its own, of the kind own.
type toy struct {
	own  string
	kind Kind
}

func (g toy) Kind(n *N) Kind {
	if n.Kind == g.own {
		return g.kind
	}
	return Plain
}
func (g toy) Own(n *N) bool { return n.Kind == g.own }
func (g toy) OwnSlots(c *Cutter, n *N, depth int) {
	c.Add(&lang.Slot{Kind: "own", Depth: depth})
}
func (toy) Unwrap(n *N) *N               { return n }
func (toy) If(n *N) (cond, then, els *N) { return nil, nil, nil }
func (toy) Body(n *N) *N                 { return nil }
func (toy) Try(n *N) ([]*N, []Clause)    { return nil, nil }
func (toy) Stmts(n *N) []*N              { return n.NK() }
func (toy) Value(n *N) *N                { return nil }
func (toy) FoldsNested() bool            { return true }
func (toy) NoStep(n *N) bool             { return false }
func (toy) FnBody(n *N) *N               { return nil }
func (toy) FnName(n *N) string           { return "" }
func (toy) ExitValue(v *N) string        { return "" }

// A statement a language claims is cut by the language, whatever its kind.
func TestOwnWins(t *testing.T) {
	src, err := tree.Parse(sitter.NewLanguage(tsts.LanguageTypescript()), "a.ts", "a();\nthrow b;\nc();\n", "comment")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []Kind{Plain, Alone, Throw} {
		c := New(src, &lang.Lexicon{}, toy{own: "throw_statement", kind: kind}, nil)
		c.Walk(src.Root.NK(), 0)
		var got []string
		for _, s := range c.Slots {
			got = append(got, s.Kind)
		}
		if strings.Join(got, " ") != "run own run" {
			t.Errorf("kind %d: %v", kind, got)
		}
	}
}
