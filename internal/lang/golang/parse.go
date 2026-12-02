// Package golang is the Go language for the builder, on tree-sitter.
package golang

import (
	"strings"

	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/tree"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tsgo "github.com/tree-sitter/tree-sitter-go/bindings/go"
)

// Language is Go.
var Language lang.Language = language{}

type language struct{}

// ID is go for a .go file.
func (language) ID(path string) string {
	if strings.HasSuffix(path, ".go") {
		return "go"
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

// IsTest reports a test file. A function's name says nothing on its own: TestConnection in db.go is not a test.
func (language) IsTest(path, _ string) bool { return strings.HasSuffix(path, "_test.go") }

// N is a syntax node.
type N = tree.N

// Source is one parsed version of a file.
type Source struct {
	*tree.Source
	funcs []*fnInfo
}

// Parse parses a file.
func Parse(file, src string) (*Source, error) {
	t, err := tree.Parse(sitter.NewLanguage(tsgo.Language()), file, src, "comment")
	if err != nil {
		return nil, err
	}
	S := &Source{Source: t}
	S.index()
	return S, nil
}

// Lexicon is what the engine's rules know about the language.
func (S *Source) Lexicon() *lang.Lexicon { return Lexicon }
