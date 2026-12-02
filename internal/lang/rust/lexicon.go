package rust

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

var (
	reComment     = regexp.MustCompile(`^\s*(//|/\*)`) // not "*": "*x = 1" is code
	reCommentMark = regexp.MustCompile(`^\s*(//[/!]?|/\*+!?)\s?`)
	reNewCode     = regexp.MustCompile(`(?:::|\b)(?:new|now)\(|::(?:new|now)\b`)
)

// Lexicon is Rust's lexicon.
var Lexicon = &lang.Lexicon{
	ID: "rust",

	Keywords: lang.Words(strings.Fields("as async await break case const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while yield")...),
	Builtins: lang.Words(strings.Fields("bool char f32 f64 i8 i16 i32 i64 i128 isize u8 u16 u32 u64 u128 usize str String Vec Option Some None Result Ok Err Box Rc Arc Default Clone Copy Debug From Into Iterator println print eprintln format vec panic assert assert_eq unreachable todo write writeln iter into_iter collect map clone unwrap expect into len push as_ref as_str to_string to_owned")...),
	// the words that change how a function or a value works
	Modifiers: []string{"pub", "async", "unsafe", "mut", "move", "const", "static"},
	Values:    []string{"None", "true", "false"},
	NoValue:   lang.Words("None"),

	Token:  regexp.MustCompile(`"[^"\n]{1,20}"|'[^'\n]{1,6}'|[A-Za-z_]\w*|0[xXbo][\da-fA-F_]+|\d[\d_]*(?:\.\d+)?|=>|->|::|&&|\|\||==|!=|\.\.=?|[^\s\w]`),
	Assign: regexp.MustCompile(`^\s*([A-Za-z_][\w.]*(?:\s*,\s*[A-Za-z_][\w.]*)*)\s*=(.*)$`),

	AssignOps:   []string{"="},
	TreeReturns: true, // a last expression returns without "return"
	ContEnd:     regexp.MustCompile(`[,(\[{=&|+\-*/]\s*$`),
	ContStart:   regexp.MustCompile(`^\s*[.)\]}&|+?]`),
	KeyColon:    true,
	Quotes:      "\"",
	DropCode: func(text, code string) string {
		text = reNewCode.ReplaceAllString(replaceStrings(text, emptyString), "")
		return lang.DropNames(text, strip(code))
	},

	IsComment: reComment.MatchString,
	CommentText: func(line string) string {
		return js.Trim(strings.TrimSuffix(js.Trim(reCommentMark.ReplaceAllString(line, "")), "*/"))
	},
	CutComment:   lineComments,
	LineComments: lineComments,
	Strings:      replaceStrings,
	Strip:        strip,

	Operators: operatorsIn,
	OpForms: map[string]string{
		"wrong??": `Rust has no "??"; write "else", or the check the code has (e.g. "x if set")`,
		"!":       `write "!x" or "not x" (or "x missing")`,
		"defined": `write "x if set" or "x is some"`,
		"undef":   `write "x is none" or "no x"`,
	},
	SimplePhrase: simplePhrase,
}

const opChain = `(?:[A-Za-z_]\w*\.)*([A-Za-z_]\w*)`

var (
	reOption = regexp.MustCompile(`\b(` + opChain + `)\.is_(some|none)\(\)`)
	reNot    = regexp.MustCompile(`(?:^|[^!=\w])!(` + opChain + `)`)
)

// operatorsIn is the operators in one code line: !x, x.is_some(), x.is_none().
func operatorsIn(line string) []lang.Op {
	t := codeOnly(line)
	var out []lang.Op
	for _, m := range reNot.FindAllStringSubmatchIndex(t, -1) {
		if end := m[3]; end < len(t) && strings.IndexByte("([.{!:", t[end]) >= 0 {
			continue // !f(x): not a name
		}
		out = append(out, lang.Op{Op: "!", Tok: t[m[4]:m[5]], Code: "!" + t[m[2]:m[3]]})
	}
	for _, m := range reOption.FindAllStringSubmatch(t, -1) {
		op := "undef"
		if m[3] == "some" {
			op = "defined"
		}
		out = append(out, lang.Op{Op: op, Tok: m[2], Code: m[1] + ".is_" + m[3] + "()"})
	}
	return out
}

var (
	reSimpleDecl = regexp.MustCompile(`^let\s+(?:mut\s+)?(\w+\s*=)`)
	reControl    = regexp.MustCompile(`\b(?:if|else|match|loop|while|for|fn|unsafe|async)\b`)
	reSimpleOK   = regexp.MustCompile(`^(?:return\s+)?[\w.\[\]{}&*, ]+(?:\s*[-+*/]?=\s*[^=].*)?$`)
)

// simplePhrase is the phrase of a short plain statement, written without the model: its code without "let" and ";".
func simplePhrase(sl *lang.Slot) string {
	if (sl.Kind != "run" && sl.Kind != "return") || sl.S != sl.E {
		return ""
	}
	c := strings.TrimSpace(strings.TrimSuffix(js.Collapse(strings.TrimSpace(sl.Code)), ";"))
	if strings.ContainsAny(c, ";|") || strings.Contains(c, "//") || strings.Contains(c, "/*") || reControl.MatchString(c) {
		return ""
	}
	c = reSimpleDecl.ReplaceAllString(c, "$1")
	if js.Len(c) > 45 || strings.HasPrefix(c, "let ") || !reSimpleOK.MatchString(c) {
		return ""
	}
	return c
}
