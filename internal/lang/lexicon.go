package lang

import (
	"regexp"

	"github.com/prehistoriq/strata/internal/js"
)

// Lexicon is what the engine's rules know about a language's text: its words, its comments and strings, its operators.
// The rules read pieces of code (a line, a hunk), not whole files, so a lexicon works on text, not on a tree.
type Lexicon struct {
	// ID is part of the cache key of a model answer, so equal code of two languages does not share one. It is empty
	// for TypeScript and JavaScript, whose answers were cached before there were other languages.
	ID string

	Keywords  map[string]bool // never a name
	Builtins  map[string]bool // names every file may use, not worth naming as a change
	Modifiers []string        // keywords whose change a reviewer must see (private, async)
	Values    []string        // literal words (true, null)
	NoValue   map[string]bool // those that mean no value (null): a text may say "set" or "missing" for them

	Token  *regexp.Regexp // one token of a code line, for comparing two versions of it
	Assign *regexp.Regexp // "x, y = …" in pseudocode: the names, then what follows the "="

	AssignOps []string       // what assigns ("=", ":="), tried in order
	ContEnd   *regexp.Regexp // a line that the next one continues
	ContStart *regexp.Regexp // a line that continues the one before
	KeyColon  bool           // "x:" is a key or a label, not the name x
	Quotes    string         // the marks of a string a reviewer may want to see (" and ')
	TopReturn *regexp.Regexp // the first line of a statement that may return (a return, an if)
	// TreeReturns: what returns is known from the skeleton, not from the text (Rust returns a last expression without
	// "return"); TopReturn is not used.
	TreeReturns bool

	// DropCode is a pseudocode line without the words that are code and only look like a comparison with the other
	// version ("new Foo"); code is the code under the line.
	DropCode func(text, code string) string

	IsComment    func(line string) bool                             // a line that is (inside) a comment
	CommentText  func(line string) string                           // a comment line's text, without its marks
	CutComment   func(line string) string                           // a line without the line comment at its end
	LineComments func(code string) string                           // no line comments
	Strings      func(code string, repl func(string) string) string // every string literal replaced
	Strip        func(code string) string                           // no comments, no strings
	// Interp finds the code inside a string (TypeScript's `…${x}…`): its group 1 is code, whose names count as
	// code names. Nil for a language without it.
	Interp *regexp.Regexp

	Operators    func(line string) []Op // the operators a line that names their operand must keep
	OpForms      map[string]string      // how the text may write an operator, for the model, by Op.Op (and "wrong??")
	SimplePhrase func(sl *Slot) string  // a plain statement written without the model; "" asks the model
}

// Op is one operator in a code line that changes what a name means: !x, x !== undefined, x === undefined, a ?? b.
type Op struct {
	Op   string // "!", "defined", "undef", "??", "wrong??"
	Tok  string // the name it applies to (the last part of a chain)
	Tok2 string
	Code string // the code form
}

// Words is a set of words, for a lexicon's word lists.
func Words(words ...string) map[string]bool {
	m := map[string]bool{}
	for _, w := range words {
		m[w] = true
	}
	return m
}

// reCompare is the words that compare with the other version and can be names: those of the engine's rule (its
// reCompare), without "no longer" and "used to".
var reCompare = regexp.MustCompile(`(?i)\b(?:without|instead|anymore|previously|formerly|was|were|now|new)\b`)

// DropNames is a pseudocode line without the comparing words that are names of the code (State::New, now := …).
func DropNames(text, code string) string {
	return reCompare.ReplaceAllStringFunc(text, func(w string) string {
		if js.HasWord(code, w) {
			return ""
		}
		return w
	})
}
