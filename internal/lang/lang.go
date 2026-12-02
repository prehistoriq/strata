// Package lang is the language seam: what the builder needs from a parser. A language turns a file into named
// functions, and a function into skeleton slots (the lines of level 3).
package lang

import (
	"regexp"
	"strings"
)

// Slot is one line of level 3. Kind decides how the model's phrase becomes the line.
type Slot struct {
	ID     string
	Kind   string // run, host, fnhead, tail, guard, if, elseif, else, loop, try, catch, finally, switch, case, with, jsxreturn, jsx, throw, return, jump
	Depth  int
	S, E   int    // code lines under the slot
	Code   string // the code the model phrases
	Text   string // a line written without the model ("" when the model writes it)
	Exit   string // a guard's exits ("throw", "return x")
	Single bool   // a host with one function body: the line ends with ":"
	Cond   string
	Key    string // Code without comments and layout, to find the same code in the other version ("" is Code itself)

	Returns bool  // a host that is a return
	Opens   []int // the lines of the functions whose bodies are opened below this host

	// a guard's exits or a return's line, when the other version's line shows the value and this one does not (or
	// the reverse): what to write so that both do the same
	Hides bool   // a returned value is not in Exit or Text, because it is long
	Long  string // Exit or Text with the hidden values too; "" when one is too long for that
	Bare  string // Exit with no values

	// build state
	Phrase        string
	HasPhrase     bool
	Reused        bool
	Prior         string
	Frozen        bool
	Aligned       bool
	AlignedBefore bool
	KeptPrior     bool
}

// Ctx is what the skeleton may ask about the change: whether a line's code changed, whether a change of either
// version starts or ends right before a line, whether the other version opens the function that starts on a line, and
// the names the change added or removed.
type Ctx interface {
	Changed(n int) bool
	Edge(n int) bool
	Opened(n int) bool
	ChangedTokens(s, e int) []string
}

// Fn is one named function of a file.
type Fn struct {
	Name   string // its identity: f, Class.method, obj.method, default, describe("x").it("y")
	Owner  string // the class or object, for a method
	Member string // the method name
	S, E   int    // its lines, leading comments included
	Sig    string // a one-line signature: "async function f(a, b)", "method A.m(x)", "const f = (a) =>"
	Node   any    // the language's node
}

// Language reads the files of one language (or of a family that shares a parser).
type Language interface {
	// ID names the language a path is read as ("typescript", "tsx"), or is "" when this language does not read it.
	ID(path string) string
	Parse(path, src string) (File, error)
	// Lexicon is what the engine's rules know about the language's text.
	Lexicon() *Lexicon
	// IsTest reports a test file (fn "") or a test function, by the language's own naming.
	IsTest(path, fn string) bool
}

// File is one parsed version of a file.
type File interface {
	Lines() []string
	// Lexicon is the file's language's lexicon.
	Lexicon() *Lexicon
	// Funcs lists the outermost named functions, in source order.
	Funcs() []*Fn
	// Find finds a function by name.
	Find(name string) *Fn
	// Skeleton cuts a function into slots; ctx may be nil.
	Skeleton(fn *Fn, ctx Ctx) []*Slot
	// SigAs is the signature of fn written with another name (a method that moved keeps its old class name).
	SigAs(fn *Fn, name string) string
	// Names is the file's bindings and their uses. Every language lists at least what a file declares at its top
	// level: a page cuts a file into its parts by them. A language that does not resolve names has no Refs.
	Names() *Names
}

// MovedFrom is the base method that head's method name came from, when it moved to another class: one of the same
// member name whose own name head no longer has. nil when there is none.
func MovedFrom(base, head File, name string) *Fn {
	if !strings.Contains(name, ".") {
		return nil
	}
	member := name[strings.LastIndexByte(name, '.')+1:]
	for _, b := range base.Funcs() {
		if b.Owner != "" && b.Member == member && head.Find(b.Name) == nil {
			return b
		}
	}
	return nil
}

// Nested is a File whose blocks are made by indentation alone (Python): a line can move into or out of a block with no
// change of its text.
type Nested interface {
	// Blocks is, for each line (1-based), the line that the block around it starts with ("if a:"); 0 for none.
	Blocks() []int
}

// Render is a slot's line: the phrase wrapped in the skeleton ("if <phrase>:", "return <phrase>").
func Render(sl *Slot) string {
	if sl.Text != "" {
		return sl.Text
	}
	p := "…"
	if sl.HasPhrase {
		p = sl.Phrase
	}
	// the skeleton adds "return" / "throw"; a phrase that already starts with it would say it twice
	switch sl.Kind {
	case "return":
		p = reReturn.ReplaceAllString(p, "")
	case "throw":
		p = reThrow.ReplaceAllString(p, "")
	}
	switch sl.Kind {
	case "host":
		if sl.Single {
			return p + ":"
		}
		return p
	case "guard":
		return "if " + p + ": " + sl.Exit
	case "if":
		return "if " + p + ":"
	case "elseif":
		return "else if " + p + ":"
	case "loop":
		return "for " + p + ":"
	case "switch":
		return "switch " + p + ":"
	case "case":
		return "case " + p + ":"
	case "with":
		return "with " + p + ":"
	case "throw":
		return "throw " + p
	case "return":
		return "return " + p
	}
	return p
}

var reReturn = regexp.MustCompile(`(?i)^return\s+`)
var reThrow = regexp.MustCompile(`(?i)^throw\s+`)

// Binding is one name a file declares, and where it can be seen: what a compiler's name resolution finds.
type Binding struct {
	Name   string
	Line   int    // line of the declared name
	Kind   string // param, const, let, var, function, class, import, catch, type, interface, enum
	S, E   int    // lines of its scope (the block, function or file it is visible in)
	FnS    int    // lines of the function it is declared in (0 at file level)
	FnE    int    //
	Func   bool   // its value is a function (a declaration, an arrow, a function expression, useCallback(fn))
	Module string // for an import: the module it comes from
	Text   string // its own declaration ("listed = await list()", "status: number", "{ open }"), to compare versions
	DS, DE int    // lines of the whole declaration (a function's definition, a const with its value)
}

// TypeKind reports whether a binding kind names a type: a type alias, an interface or an enum. An enum is a value
// too, so uses resolve to it; a type alias or an interface takes no uses.
func TypeKind(kind string) bool { return kind == "type" || kind == "interface" || kind == "enum" }

// Ref is one use of a name: a read, a write or a call.
type Ref struct {
	Name   string
	Line   int
	Decl   int    // index in Names.Bindings; -1 when the file does not declare it (a global or a builtin)
	Write  bool   // an assignment or update target
	Call   bool   // the function of a call
	Member bool   // a property called on a value ("x.name(…)"): Name is the property, Decl is -1
	Obj    int    // for a member call on a plain name ("path.basename(…)"): that name's binding, else -1
	Text   string // for a write: the assignment ("count = 5"), to compare versions
}

// Names is a file's bindings and the uses of each.
type Names struct {
	Bindings []Binding
	Refs     []Ref
}
