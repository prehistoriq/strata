// Package python is the Python language for the builder, on tree-sitter.
package python

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/tree"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tspy "github.com/tree-sitter/tree-sitter-python/bindings/go"
)

// Language is Python.
var Language lang.Language = language{}

type language struct{}

// ID is python for a .py file (a stub, .pyi, has no code).
func (language) ID(path string) string {
	if strings.HasSuffix(path, ".py") {
		return "python"
	}
	return ""
}

func (language) Parse(path, src string) (lang.File, error) {
	S, err := Parse(path, src)
	if err != nil {
		return nil, err // not a nil *Source in a File
	}
	return S, nil
}

func (language) Lexicon() *lang.Lexicon { return Lexicon }

var reTestPath = regexp.MustCompile(`(^|/)(test_[^/]*|[^/]*_test|conftest|tests)\.py$`)

// IsTest reports a test file. A function's name says nothing on its own: test_connection in db.py is not a test.
func (language) IsTest(path, _ string) bool { return reTestPath.MatchString(path) }

// N is a syntax node.
type N = tree.N

// Source is one parsed version of a file.
type Source struct {
	*tree.Source
	funcs []*fnInfo
}

// Parse parses a file.
func Parse(file, src string) (*Source, error) {
	t, err := tree.Parse(sitter.NewLanguage(tspy.Language()), file, src, "comment")
	if err != nil {
		return nil, err
	}
	S := &Source{Source: t}
	S.index()
	return S, nil
}

// Lexicon is what the engine's rules know about the language.
func (S *Source) Lexicon() *lang.Lexicon { return Lexicon }

// Blocks is the first line of the block around each line.
func (S *Source) Blocks() []int {
	out := make([]int, len(S.Lines())+2)
	var visit func(n *N)
	visit = func(n *N) {
		for _, k := range n.Kids {
			if k.Kind == "block" {
				head := S.LineOf(n)
				for _, st := range k.NK() {
					for l := S.LineOf(st); l <= S.EndLine(st); l++ {
						if l != head { // "if a: b" is one line
							out[l] = head
						}
					}
				}
			}
			visit(k)
		}
	}
	visit(S.Root)
	return out
}
