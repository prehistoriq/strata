// Package langs is the list of languages the tool reads. A new language is one entry in all, and its name in Names.
package langs

import (
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/golang"
	"github.com/prehistoriq/strata/internal/lang/python"
	"github.com/prehistoriq/strata/internal/lang/rust"
	"github.com/prehistoriq/strata/internal/lang/ts"
)

var all = []lang.Language{ts.Language, golang.Language, python.Language, rust.Language}

// Names says the languages for people.
const Names = "TypeScript, TSX, JavaScript, Go, Python and Rust"

// For is the language that reads a path, or nil.
func For(path string) lang.Language {
	for _, l := range all {
		if l.ID(path) != "" {
			return l
		}
	}
	return nil
}

// ID names the language a path is read as, or is "" when none reads it.
func ID(path string) string {
	if l := For(path); l != nil {
		return l.ID(path)
	}
	return ""
}
