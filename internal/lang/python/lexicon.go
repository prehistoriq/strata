package python

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

var (
	reComment     = regexp.MustCompile(`^\s*#`)
	reCommentMark = regexp.MustCompile(`^\s*#+!?\s?`)
)

// Lexicon is Python's lexicon.
var Lexicon = &lang.Lexicon{
	ID: "python",

	Keywords: lang.Words(strings.Fields("and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield match case True False None")...),
	Builtins: lang.Words(strings.Fields("self cls abs all any bool bytes bytearray callable chr classmethod delattr dict dir divmod enumerate eval exec filter float format frozenset getattr globals hasattr hash hex id input int isinstance issubclass iter len list locals map max min next object oct open ord pow print property range repr reversed round set setattr slice sorted staticmethod str sum super tuple type vars zip Exception ValueError TypeError KeyError append items keys values get join split strip")...),
	// the words that change how a function or a name works
	Modifiers: []string{"async", "global", "nonlocal"},
	Values:    []string{"None", "True", "False"},
	NoValue:   lang.Words("None"),

	Token:  regexp.MustCompile(`"[^"\n]{1,20}"|'[^'\n]{1,20}'|[A-Za-z_]\w*|0[xX][\da-fA-F_]+|\d[\d_]*(?:\.\d+)?|:=|\*\*|//|->|==|!=|[^\s\w]`),
	Assign: regexp.MustCompile(`^\s*([A-Za-z_][\w.]*(?:\s*,\s*[A-Za-z_][\w.]*)*)\s*:?=(.*)$`),

	AssignOps: []string{"=", ":="},
	ContEnd:   regexp.MustCompile(`[,(\[{=&|+\-*/\\]\s*$`), // not ":", which ends a head
	ContStart: regexp.MustCompile(`^\s*[.)\]}&|+]`),
	Quotes:    "\"'",
	TopReturn: regexp.MustCompile(`^\s*(?:(?:return|if|elif)\b|(?:async\s+)?def\b.*:\s*return\b)`),
	DropCode: func(text, code string) string {
		return lang.DropNames(replaceStrings(text, emptyString), strip(code))
	},

	IsComment:    reComment.MatchString,
	CommentText:  func(line string) string { return js.Trim(reCommentMark.ReplaceAllString(line, "")) },
	CutComment:   lineComments,
	LineComments: lineComments,
	Strings:      replaceStrings,
	Strip:        strip,

	Operators: operatorsIn,
	OpForms: map[string]string{
		"wrong??": `Python has no "??"; write "or", or the check the code has (e.g. "x if set")`,
		"!":       `write "not x" (or "x missing")`,
		"defined": `write "x is not None" or "x if set", not a bare "x None"`,
		"undef":   `write "x is None" or "no x"`,
	},
	SimplePhrase: simplePhrase,
}

const opChain = `(?:[A-Za-z_]\w*\.)*([A-Za-z_]\w*)`

var (
	reNoneCheck = regexp.MustCompile(`\b(` + opChain + `)\s*(is\s+not\b|is\b|!=|==)\s*None\b`)
	reNot       = regexp.MustCompile(`\bnot\s+(` + opChain + `)`)
	reIsBefore  = regexp.MustCompile(`\bis\s+$`)
	reInAfter   = regexp.MustCompile(`^\s*(?:(?:not\s+)?in\b|is\b|[<>=!]=|[<>])`)
)

// operatorsIn is the operators in one code line: "not x", "x is None", "x is not None".
func operatorsIn(line string) []lang.Op {
	t := codeOnly(line)
	var out []lang.Op
	for _, m := range reNot.FindAllStringSubmatchIndex(t, -1) {
		tok, rest := t[m[4]:m[5]], t[m[3]:]
		// "is not x", "x not in y", "not f(x)", "not x in y": not a name that is negated
		if reIsBefore.MatchString(t[:m[0]]) || tok == "in" || tok == "None" || (rest != "" && strings.IndexByte("([", rest[0]) >= 0) || reInAfter.MatchString(rest) {
			continue
		}
		out = append(out, lang.Op{Op: "!", Tok: tok, Code: "not " + t[m[2]:m[3]]})
	}
	for _, m := range reNoneCheck.FindAllStringSubmatch(t, -1) {
		op := "undef"
		if m[3] != "is" && m[3] != "==" {
			op = "defined"
		}
		out = append(out, lang.Op{Op: op, Tok: m[2], Code: js.Collapse(m[1] + " " + m[3] + " None")})
	}
	return out
}

var reSimpleOK = regexp.MustCompile(`^(?:return\s+)?[\w.\[\]{}, *]+(?:\s*[-+*/]?=\s*(?:await\s+)?[^=].*)?$`)
var reNotSimple = regexp.MustCompile(`\b(?:lambda|if|for)\b|"""|'''|[;#\\]`)

// simplePhrase is the phrase of a short plain statement, written without the model: its code, without "await".
func simplePhrase(sl *lang.Slot) string {
	if (sl.Kind != "run" && sl.Kind != "return") || sl.S != sl.E {
		return ""
	}
	c := js.Collapse(strings.TrimSpace(sl.Code))
	if reNotSimple.MatchString(c) || !reSimpleOK.MatchString(c) {
		return ""
	}
	if c = strings.Replace(c, "= await ", "= ", 1); js.Len(c) > 45 {
		return ""
	}
	return c
}
