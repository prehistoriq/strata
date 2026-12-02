// Package ts is the TypeScript, TSX and JavaScript language for the builder, on tree-sitter.
package ts

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/tree"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tsts "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// Language is TypeScript, TSX and JavaScript.
var Language lang.Language = language{}

type language struct{}

// ID is typescript, tsx or javascript, or "" for a file this language does not read (a type declaration is not read).
func (language) ID(path string) string {
	if strings.HasSuffix(path, ".d.ts") {
		return ""
	}
	switch filepath.Ext(path) {
	case ".tsx":
		return "tsx"
	case ".ts", ".mts", ".cts":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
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

var (
	reTestPath = regexp.MustCompile(`\.(test|spec|e2e|bench)\.[cm]?[jt]sx?$|_test\.[cm]?[jt]sx?$`)
	reTestName = regexp.MustCompile(`^(describe|it|test|beforeEach|afterEach|beforeAll|afterAll|describeMatrix|bench)\b`)
)

// IsTest reports a test file by its name, or a function named for a test block (describe, it, test).
func (language) IsTest(path, fn string) bool {
	return reTestPath.MatchString(path) || reTestName.MatchString(fn)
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
	g := tsts.LanguageTypescript()
	if strings.HasSuffix(file, "x") || strings.HasSuffix(file, ".js") || strings.HasSuffix(file, ".mjs") || strings.HasSuffix(file, ".cjs") {
		g = tsts.LanguageTSX()
	}
	t, err := tree.Parse(sitter.NewLanguage(g), file, src, "comment")
	if err != nil {
		return nil, err
	}
	S := &Source{Source: t}
	S.index()
	return S, nil
}

// Lexicon is what the engine's rules know about the language.
func (S *Source) Lexicon() *lang.Lexicon { return Lexicon }
