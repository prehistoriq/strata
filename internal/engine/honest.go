package engine

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/lang"
)

// Honest calls and keys: a line may only show a call the code under it makes, and only an object key the code
// under it writes. A name passes rule 2 when it is anywhere in the function, so "return mail(subject, html)"
// passes for a function that has a value named mail and calls nothing by that name; these rules catch that.

var (
	// a call in a line has no space before its "(": "v5 (v9)" is a word and an aside
	reTextCall   = regexp.MustCompile(`([A-Za-z_$][\w$]*(?:\??\.[A-Za-z_$][\w$]*)*)\(`)
	reTextQuoted = regexp.MustCompile("\"[^\"]*\"|`[^`]*`")
	reTextBraces = regexp.MustCompile(`(^|[^$\w])\{([^{}]*)\}`)
	reKeyItem    = regexp.MustCompile(`^([A-Za-z_$][\w$]*)\s*(?::.*)?$`)
)

// pseudoWords are words a line may write before "(" that are not calls: "if (x)", "not (a or b)".
var pseudoWords = lang.Words("if", "for", "while", "switch", "catch", "not", "and", "or", "return", "await",
	"function", "async", "typeof", "of", "in", "with", "else", "each", "when", "unless", "per", "by", "as")

// plainCode is the code without its comment lines and line comments.
func plainCode(x *lang.Lexicon, code []string) string {
	var out []string
	for _, l := range code {
		if x.IsComment != nil && x.IsComment(l) {
			continue
		}
		if x.CutComment != nil {
			l = x.CutComment(l)
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// called reports that the code calls name: name(…), name?.(…), name<T>(…), a tagged template name`…`, or a
// component <name …>.
func called(code, name string) bool {
	q := regexp.QuoteMeta(name)
	re := regexp.MustCompile(`(?:^|[^\w$])` + q + `\s*!?\s*(?:\?\.)?\s*(?:<[^()\n]*>)?\s*[(` + "`" + `]|<` + q + `[\s/>]`)
	return re.MatchString(code)
}

// InventedCalls is the calls a line shows that the code under it does not make, as the text writes them.
func InventedCalls(x *lang.Lexicon, text string, code []string) []string {
	t := reTextQuoted.ReplaceAllString(text, `""`)
	plain := plainCode(x, code)
	var out []string
	for _, m := range reTextCall.FindAllStringSubmatchIndex(t, -1) {
		full := t[m[2]:m[3]]
		if m[2] > 0 && (t[m[2]-1] == '<' || t[m[2]-1] == '.') {
			continue
		}
		name := lastPart(strings.ReplaceAll(full, "?.", "."))
		if name == "" || pseudoWords[strings.ToLower(name)] || x.Keywords[name] {
			continue
		}
		if !called(plain, name) {
			out = append(out, full)
		}
	}
	return out
}

// hasKey reports that the code writes key as an object key, a shorthand property, a destructured name, or a
// component prop: key: …, { key, … }, key = …, key={…}.
func hasKey(code, key string) bool {
	q := regexp.QuoteMeta(key)
	re := regexp.MustCompile(`(?m)(?:^|[^\w$.])` + q + `\s*\??\s*:|(?:^|[^$\w]\{|,)\s*(?:\.\.\.)?` + q + `\s*(?:,|\}|$)|(?:^|[^\w$.])` + q + `\s*=[^=>]`)
	return re.MatchString(code)
}

// InventedKeys is the keys a line shows inside {…} that the code under it does not write: "return {repo,
// content}" over an object whose repo is only inside a string.
func InventedKeys(x *lang.Lexicon, text string, code []string) []string {
	t := reTextQuoted.ReplaceAllString(text, `""`)
	plain := plainCode(x, code)
	var out []string
	for _, m := range reTextBraces.FindAllStringSubmatch(t, -1) {
		for _, item := range strings.Split(m[2], ",") {
			k := reKeyItem.FindStringSubmatch(strings.TrimSpace(item))
			if k == nil || x.Keywords[k[1]] {
				continue
			}
			if !hasKey(plain, k[1]) {
				out = append(out, k[1])
			}
		}
	}
	return out
}

// honestProblems is OwnSide's part for calls and keys.
func honestProblems(x *lang.Lexicon, text string, code []string) []string {
	var problems []string
	for _, f := range InventedCalls(x, text, code) {
		problems = append(problems, fmt.Sprintf(`calls "%s(...)", which the code under it does not call`, f))
	}
	if a, b := OutOfOrder(x, text, code); a != "" {
		problems = append(problems, fmt.Sprintf(`shows %s(…) before %s(…), but the code under it has %s first; keep the code's order`, a, b, b))
	}
	for _, k := range InventedKeys(x, text, code) {
		problems = append(problems, fmt.Sprintf(`shows the key "%s", which the code under it does not write as a key; show only its real keys`, k))
	}
	return problems
}

var reKeyProblem = regexp.MustCompile(`^shows the key "([^"]+)"`)

// dropKey takes key out of every {…} in text where it stands as an item, with its comma; a ${…} stays.
func dropKey(text, key string) string {
	var out strings.Builder
	at := 0
	for _, m := range reBraceBody.FindAllStringIndex(text, -1) {
		if m[0] > 0 && text[m[0]-1] == '$' {
			continue
		}
		inner := text[m[0]+1 : m[1]-1]
		var keep []string
		for _, item := range strings.Split(inner, ",") {
			if k := reKeyItem.FindStringSubmatch(strings.TrimSpace(item)); k == nil || k[1] != key {
				keep = append(keep, strings.TrimSpace(item))
			}
		}
		lead := inner[:len(inner)-len(strings.TrimLeft(inner, " "))]
		trail := inner[len(strings.TrimRight(inner, " ")):]
		out.WriteString(text[at:m[0]] + "{" + lead + strings.Join(keep, ", ") + trail + "}")
		at = m[1]
	}
	return out.String() + text[at:]
}

var reBraceBody = regexp.MustCompile(`\{[^{}]*\}`)

var (
	reElementRow = regexp.MustCompile(`^\s*<[A-Za-z]`)
	reIfWordRow  = regexp.MustCompile(`(?i)\b(if|unless|when)\b`)
)

// OutOfOrder is the first pair of calls an element row ("<span> a(i), b(i)") shows in another order than the code
// under it has them: the children of an element read in the code's order, and a row that swaps them describes
// another output. A row with "if" may put its condition last, and is not checked.
func OutOfOrder(x *lang.Lexicon, text string, code []string) (first, second string) {
	if !reElementRow.MatchString(text) || reIfWordRow.MatchString(text) {
		return "", ""
	}
	t := reTextQuoted.ReplaceAllString(text, `""`)
	plain := plainCode(x, code)
	last, lastName := -1, ""
	seen := map[string]bool{}
	for _, m := range reTextCall.FindAllStringSubmatch(t, -1) {
		name := lastPart(strings.ReplaceAll(m[1], "?.", "."))
		if name == "" || seen[name] || pseudoWords[strings.ToLower(name)] {
			continue
		}
		seen[name] = true
		loc := regexp.MustCompile(`(?:^|[^\w$])` + regexp.QuoteMeta(name) + `\s*\(`).FindStringIndex(plain)
		if loc == nil {
			continue
		}
		if loc[0] < last {
			return lastName, name
		}
		last, lastName = loc[0], name
	}
	return "", ""
}
