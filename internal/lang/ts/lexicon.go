package ts

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

var (
	reComment     = regexp.MustCompile(`^\s*(//|/\*|\*)`)
	reNewClass    = regexp.MustCompile(`\bnew\s+[A-Z]\w*`)
	reCommentMark = regexp.MustCompile(`^\s*(/\*\*?|\*/|\*|//)\s?`)
)

// Lexicon is the lexicon of TypeScript, TSX and JavaScript.
var Lexicon = &lang.Lexicon{
	Keywords:  lang.Words(strings.Fields("const let var return await async function if else for while do throw new true false null undefined typeof instanceof of in this break continue try catch finally void import export from type interface extends class switch case default delete yield super as is keyof readonly private public protected static get set")...),
	Builtins:  lang.Words(strings.Fields("Date now Error JSON Math Object Array Promise String Number Boolean Buffer console length push map filter slice join parse stringify toString trim includes keys values entries min max floor ceil abs some every find forEach reduce split replace test match then catch resolve reject Set Map")...),
	Modifiers: []string{"private", "public", "protected", "static", "readonly", "async", "export"},
	Values:    []string{"undefined", "null", "true", "false"},
	NoValue:   lang.Words("undefined", "null"),

	Token:  regexp.MustCompile(`"[^"\n]{1,20}"|'[^'\n]{1,20}'|[A-Za-z_$][\w$]*|\d+(?:\.\d+)?|\?\?|\?\.|=>|[^\s\w]`),
	Assign: regexp.MustCompile(`^\s*([A-Za-z_$][\w$.]*(?:\s*,\s*[A-Za-z_$][\w$.]*)*)\s*=(.*)$`),

	AssignOps: []string{"="},
	ContEnd:   regexp.MustCompile(`[,(\[{?:=&|+\-*/]\s*$`),
	ContStart: regexp.MustCompile(`^\s*[?:.)\]}&|+]`),
	KeyColon:  true,
	Quotes:    "\"'",
	Interp:    regexp.MustCompile(`\$\{([^{}\x60]*)\}`),
	TopReturn: regexp.MustCompile(`^\s*(return|if)\b`),
	// "now" or "new" that the code under the line holds as a name (const now = useRef(…)) is code, not a comparison
	DropCode: func(text, code string) string {
		return lang.DropNames(reNewClass.ReplaceAllString(text, ""), js.StripCode(code))
	},

	IsComment: reComment.MatchString,
	CommentText: func(line string) string {
		return js.Trim(strings.TrimSuffix(js.Trim(reCommentMark.ReplaceAllString(line, "")), "*/"))
	},
	CutComment:   js.RemoveLineComment,
	LineComments: func(code string) string { return js.RemoveLineComments(code, "") },
	Strings:      js.ReplaceStrings,
	Strip:        js.StripCode,

	Operators: operatorsIn,
	OpForms: map[string]string{
		"wrong??": `the code has no "??" here; write the check it has (e.g. "x if defined")`,
		"!":       `write "!x" or "not x" (or "x missing")`,
		"defined": `write "x if defined" or "x !== undefined", not a bare "x undefined"`,
		"undef":   `write "x undefined" or "no x"`,
		"??":      `keep "??" (or "else"); "or" means something else`,
	},
	SimplePhrase: simplePhrase,
}
