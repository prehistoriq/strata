package ts

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

var (
	reSimpleDecl = regexp.MustCompile(`^(?:(?:export\s+)?(?:const|let|var)\s+)?(?:await\s+)?`)
	reSimpleOK   = regexp.MustCompile(`^(?:return\s+)?[\w$.\[\]{}, ]+(?:\s*[-+*/]?=\s*(?:await\s+)?[^=].*)?$`)
)

// simplePhrase is the phrase of a short plain statement, written without the model: its code with the declaration
// keyword, "await" and ";" taken off ("const x = await f(a);" → "x = f(a)", "return x;" → "return x"). A model
// writes the same words for these lines, so asking it costs tokens and lets it slip. Anything else returns "":
// a statement over more than one line, a comment, a template string, a conditional expression, a function, more
// than 45 characters.
//
// Measured against asking the model (3 runs on 6 functions): about 18% of level-3 lines, 11% cheaper, half the
// level-3 errors, levels 1 and 2 unchanged within run-to-run noise.
func simplePhrase(sl *lang.Slot) string {
	if (sl.Kind != "run" && sl.Kind != "return") || sl.S != sl.E {
		return ""
	}
	c := js.Collapse(strings.TrimSpace(sl.Code))
	if strings.ContainsAny(c, "`\n") || strings.Contains(c, "=>") || strings.Contains(c, "function") ||
		strings.Contains(c, "//") || strings.Contains(c, "/*") ||
		strings.Contains(strings.NewReplacer("??", "", "?.", "").Replace(c), "?") {
		return ""
	}
	c = strings.TrimSpace(strings.TrimSuffix(c, ";"))
	c = reSimpleDecl.ReplaceAllString(c, "")
	c = strings.Replace(c, "= await ", "= ", 1)
	if js.Len(c) > 45 || strings.Contains(c, ";") || !reSimpleOK.MatchString(c) {
		return ""
	}
	return c
}
