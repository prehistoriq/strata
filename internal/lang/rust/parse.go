// Package rust is the Rust language for the builder, on tree-sitter.
package rust

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/tree"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tsrust "github.com/tree-sitter/tree-sitter-rust/bindings/go"
)

// Language is Rust.
var Language lang.Language = language{}

type language struct{}

// ID is rust for a .rs file.
func (language) ID(path string) string {
	if strings.HasSuffix(path, ".rs") {
		return "rust"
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

var reTestPath = regexp.MustCompile(`(^|/)(benches/.*|tests|[^/]*_tests?)\.rs$`)
var reTestMod = regexp.MustCompile(`(^|::)tests?::`)

// IsTest reports a test file, or a function of a test module (unit tests live beside the code).
func (language) IsTest(path, fn string) bool {
	return reTestPath.MatchString(path) || reTestMod.MatchString(fn)
}

// N is a syntax node.
type N = tree.N

// Source is one parsed version of a file.
type Source struct {
	*tree.Source
	funcs []*fnInfo
}

// Parse parses a file.
func Parse(file, src string) (*Source, error) {
	t, err := tree.Parse(sitter.NewLanguage(tsrust.Language()), file, src, "line_comment", "block_comment")
	if err != nil {
		return nil, err
	}
	S := &Source{Source: t}
	S.index()
	return S, nil
}

// Lexicon is what the engine's rules know about the language.
func (S *Source) Lexicon() *lang.Lexicon { return Lexicon }
