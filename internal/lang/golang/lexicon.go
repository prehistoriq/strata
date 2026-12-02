package golang

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

var (
	reComment     = regexp.MustCompile(`^\s*(//|/\*)`) // not "*": "*p = x" is code
	reCommentMark = regexp.MustCompile(`^\s*(//|/\*)\s?`)
	reDirective   = regexp.MustCompile(`^\s*//(go:|line |nolint|export )`)
	reNewCode     = regexp.MustCompile(`\bnew\(|\b(?:New|Now)\b`)
)

// Lexicon is Go's lexicon.
var Lexicon = &lang.Lexicon{
	ID: "go",

	Keywords: lang.Words(strings.Fields("break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var true false nil iota")...),
	// err and ctx are in nearly every function: a change is seldom about them
	Builtins: lang.Words(strings.Fields("any bool byte comparable complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune string uint uint8 uint16 uint32 uint64 uintptr append cap clear close complex copy delete imag len make max min new panic print println real recover err ctx fmt errors Errorf Sprintf Printf Println Error String")...),
	// the words that change when or where a call runs
	Modifiers: []string{"defer", "go"},
	Values:    []string{"nil", "true", "false", "iota"},
	NoValue:   lang.Words("nil"),

	Token:  regexp.MustCompile("\"[^\"\\n]{1,20}\"|`[^`\\n]{1,20}`|" + `'[^'\n]{1,8}'|[A-Za-z_]\w*|0[xX][\da-fA-F_]+|\d[\d_]*(?:\.\d+)?|:=|<-|&&|\|\||[^\s\w]`),
	Assign: regexp.MustCompile(`^\s*([A-Za-z_][\w.]*(?:\s*,\s*[A-Za-z_][\w.]*)*)\s*:?=(.*)$`),

	AssignOps: []string{"=", ":="},
	ContEnd:   regexp.MustCompile(`[,(\[{?:=&|+\-*/]\s*$`),
	ContStart: regexp.MustCompile(`^\s*[?:.)\]}&|+]`),
	KeyColon:  true,
	Quotes:    "\"`",
	// "func f() int { return 1 }" is one line; a switch is not here: its returns depend on the case, and the text must say so
	TopReturn: regexp.MustCompile(`^\s*(?:(?:return|if)\b|func\b.*\{\s*return\b)`),
	DropCode: func(text, code string) string {
		text = reNewCode.ReplaceAllString(replaceStrings(text, emptyString), "")
		return lang.DropNames(text, strip(code))
	},

	IsComment: reComment.MatchString,
	CommentText: func(line string) string {
		if reDirective.MatchString(line) {
			return ""
		}
		return js.Trim(strings.TrimSuffix(js.Trim(reCommentMark.ReplaceAllString(line, "")), "*/"))
	},
	CutComment:   lineComments,
	LineComments: lineComments,
	Strings:      replaceStrings,
	Strip:        strip,

	Operators: operatorsIn,
	OpForms: map[string]string{
		"wrong??": `Go has no "??"; write the check the code has (e.g. "x if set")`,
		"!":       `write "!x" or "not x" (or "x missing")`,
		"defined": `write "x if set" or "x != nil", not a bare "x nil"`,
		"undef":   `write "x == nil" or "no x"`,
	},
	SimplePhrase: simplePhrase,
}

const opChain = `(?:[A-Za-z_]\w*\.)*([A-Za-z_]\w*)`

var (
	reNilCheck = regexp.MustCompile(`(` + opChain + `)\s*(!=|==)\s*nil\b`)
	reNot      = regexp.MustCompile(`(?:^|[^!=\w])!(` + opChain + `)`)
	reErrName  = regexp.MustCompile(`^(err|err[A-Z0-9]\w*|\w*Err)$`)
)

// operatorsIn is the operators in one code line. "err != nil" is none: "if err" can only mean it.
func operatorsIn(line string) []lang.Op {
	t := codeOnly(line)
	var out []lang.Op
	for _, m := range reNot.FindAllStringSubmatchIndex(t, -1) {
		if end := m[3]; end < len(t) && strings.IndexByte("([.{", t[end]) >= 0 {
			continue // !f(x): a call, an index, not a name
		}
		out = append(out, lang.Op{Op: "!", Tok: t[m[4]:m[5]], Code: "!" + t[m[2]:m[3]]})
	}
	for _, m := range reNilCheck.FindAllStringSubmatch(t, -1) {
		op := "undef"
		if m[3] == "!=" {
			op = "defined"
		}
		if op == "defined" && reErrName.MatchString(m[2]) {
			continue
		}
		out = append(out, lang.Op{Op: op, Tok: m[2], Code: m[1] + " " + m[3] + " nil"})
	}
	return out
}

var (
	reSimpleDecl = regexp.MustCompile(`^(?:var|const)\s+(\w+\s*=)`)
	reSimpleOK   = regexp.MustCompile(`^(?:return\s+)?[\w.\[\]{}&*, ]+(?:\s*[-+*/]?:?=\s*[^=].*)?$`)
	reSimpleCall = regexp.MustCompile(`^(?:defer|go)\s+[\w.]+\(.*\)$`)
	reSimpleCond = regexp.MustCompile(`^!?[\w.]+(?:\s*(?:==|!=)\s*(?:nil|true|false|\d+))?$`)
	reBareFor    = regexp.MustCompile(`^(?:\w+:\s*)?for$`)
)

// maxSimple is the longest phrase written without the model.
const maxSimple = 45

// simplePhrase is the phrase of a short plain statement, written without the model: its code, with "=" for ":=". A
// short condition (err != nil, !ok) and a short deferred call are their own phrase too. "" asks the model.
func simplePhrase(sl *lang.Slot) string {
	c := js.Collapse(strings.TrimSpace(sl.Code))
	if sl.Kind == "loop" {
		if reBareFor.MatchString(js.Collapse(strings.TrimSpace(strip(sl.Code)))) {
			return "ever"
		}
		return ""
	}
	if strings.ContainsAny(c, "`;") || strings.Contains(c, "func") || strings.Contains(c, "//") || strings.Contains(c, "/*") {
		return ""
	}
	switch sl.Kind {
	case "guard", "if", "elseif":
		if reSimpleCond.MatchString(c) && js.Len(c) <= maxSimple {
			return c
		}
	case "run", "return":
		if sl.S != sl.E {
			return ""
		}
		if reSimpleCall.MatchString(c) && js.Len(c) <= maxSimple {
			return c
		}
		c = reSimpleDecl.ReplaceAllString(c, "$1")
		if reSimpleOK.MatchString(c) && !strings.HasPrefix(c, "var ") && !strings.HasPrefix(c, "const ") && !strings.HasPrefix(c, "type ") {
			if c = strings.Replace(c, " := ", " = ", 1); js.Len(c) <= maxSimple {
				return c
			}
		}
	}
	return ""
}
