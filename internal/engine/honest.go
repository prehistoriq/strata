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
	for _, kv := range InventedValues(x, text, code) {
		problems = append(problems, fmt.Sprintf(`shows "%s: %s", but the code under it does not give %s that value; show the key alone or its real value`, kv[0], kv[1], kv[0]))
	}
	for _, fa := range InventedArgs(x, text, code) {
		problems = append(problems, fmt.Sprintf(`passes "%s" to "%s(…)", but the code under it never does; show only the arguments the code passes`, fa[1], fa[0]))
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

// reCodeRef is a value or an argument written as code: a name or a dotted chain. Anything else ("text about
// repo", "…") is a description, and is not checked against the code.
var reCodeRef = regexp.MustCompile(`^[A-Za-z_$][\w$]*(?:\??\.[A-Za-z_$][\w$]*)*$`)

// balanced is s from 0 up to the first sep at depth 0 that closes nothing open: the end of one argument or one
// value. Quotes are skipped whole.
func balanced(s string, stop func(c byte) bool) string {
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			if j := strings.IndexByte(s[i+1:], c); j >= 0 {
				i += j + 1
			}
		case c == '(' || c == '[' || c == '{':
			depth++
		case (c == ')' || c == ']' || c == '}') && depth > 0:
			depth--
		case depth == 0 && stop(c):
			return s[:i]
		}
	}
	return s
}

// hasRef reports that code names ref: a dotted ref as written, a plain one as a whole word or one camelCase part
// of a name ("act" in actOf), never inside another word ("repo" is not in "repository").
func hasRef(code, ref string) bool {
	if strings.Contains(ref, ".") {
		return regexp.MustCompile(`(?:^|[^\w$])` + regexp.QuoteMeta(ref) + `(?:[^\w$]|$)`).MatchString(code)
	}
	return HasTok(codeWords(code), strings.ToLower(ref))
}

// codeValues is the value text of each key: … the code writes, up to the comma or brace that ends it.
func codeValues(code, key string) []string {
	var out []string
	re := regexp.MustCompile(`(?:^|[^\w$.])` + regexp.QuoteMeta(key) + `\s*\??\s*:`)
	for _, m := range re.FindAllStringIndex(code, -1) {
		rest := strings.TrimLeft(code[m[1]:], " \t\n")
		out = append(out, balanced(rest, func(c byte) bool { return c == ',' || c == '}' || c == ']' || c == ')' || c == ';' }))
	}
	return out
}

// InventedValues is the key: value items a line shows inside {…} whose value is a name the code does not write
// for that key: "{username: repo}" over code that writes username: "Prehistoriq".
func InventedValues(x *lang.Lexicon, text string, code []string) [][2]string {
	t := reTextQuoted.ReplaceAllString(text, `""`)
	plain := plainCode(x, code)
	var out [][2]string
	for _, m := range reTextBraces.FindAllStringSubmatch(t, -1) {
		for _, item := range strings.Split(m[2], ",") {
			k, v, ok := strings.Cut(item, ":")
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if !ok || !reCodeRef.MatchString(k) || !reCodeRef.MatchString(v) || x.Keywords[v] {
				continue
			}
			vals := codeValues(plain, k)
			if len(vals) == 0 {
				continue // InventedKeys names the key
			}
			found := false
			for _, cv := range vals {
				if hasRef(cv, v) {
					found = true
					break
				}
			}
			if !found {
				out = append(out, [2]string{k, v})
			}
		}
	}
	return out
}

// codeArgs is the argument text of each call of name in code; a method's receiver counts as an argument, so
// "join(a, b)" reads [a, b].join("\n") as written.
func codeArgs(code, name string) []string {
	var out []string
	re := regexp.MustCompile(`(?:^|[^\w$])(` + regexp.QuoteMeta(name) + `)\s*!?\s*(?:\?\.)?\s*(?:<[^()\n]*>)?\s*\(`)
	for _, m := range re.FindAllStringSubmatchIndex(code, -1) {
		args := balanced(code[m[1]:], func(c byte) bool { return c == ')' })
		out = append(out, receiver(code[:m[2]])+" "+args)
	}
	return out
}

// receiver is the expression before ".name" at the end of s: a chain of names, calls and bracketed parts, or ""
// when s does not end in ".".
func receiver(s string) string {
	switch {
	case strings.HasSuffix(s, "?."):
		s = s[:len(s)-2]
	case strings.HasSuffix(s, "."):
		s = s[:len(s)-1]
	default:
		return ""
	}
	isName := func(c byte) bool {
		return c == '_' || c == '$' || c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
	}
	i := len(s) - 1
	for i >= 0 {
		switch c := s[i]; {
		case c == ')' || c == ']':
			depth := 0
			for ; i >= 0; i-- {
				if s[i] == ')' || s[i] == ']' {
					depth++
				} else if s[i] == '(' || s[i] == '[' {
					if depth--; depth == 0 {
						break
					}
				}
			}
			i--
		case isName(c) || c == '.' || c == '!' || c == '?':
			i--
		default:
			return s[i+1:]
		}
	}
	return s[max(i+1, 0):]
}

// InventedArgs is the arguments a line gives a real call that no call of it in the code under the line passes:
// "notifySubject(repo, owner)" over code that calls notifySubject(line). Only an argument written as a name is
// checked; "f(the user's line)" describes, and passes.
func InventedArgs(x *lang.Lexicon, text string, code []string) [][2]string {
	t := reTextQuoted.ReplaceAllString(text, `""`)
	plain := plainCode(x, code)
	var out [][2]string
	for _, m := range reTextCall.FindAllStringSubmatchIndex(t, -1) {
		name := lastPart(strings.ReplaceAll(t[m[2]:m[3]], "?.", "."))
		if name == "" || pseudoWords[strings.ToLower(name)] || x.Keywords[name] {
			continue
		}
		calls := codeArgs(plain, name)
		if len(calls) == 0 {
			continue // InventedCalls names the call
		}
		for _, a := range strings.Split(balanced(t[m[1]:], func(c byte) bool { return c == ')' }), ",") {
			a = strings.TrimSpace(a)
			if !reCodeRef.MatchString(a) || x.Keywords[a] {
				continue
			}
			found := false
			for _, ca := range calls {
				if hasRef(ca, a) {
					found = true
					break
				}
			}
			if !found {
				out = append(out, [2]string{t[m[2]:m[3]], a})
			}
		}
	}
	return out
}

var (
	reValueProblem = regexp.MustCompile(`^shows "([^"]+): ([^"]+)",`)
	reArgProblem   = regexp.MustCompile(`^passes "([^"]+)" to "([^"]+)\(`)
)

// dropValue writes key: value as the bare key, as the code's own key: "{username: repo}" becomes "{username}".
func dropValue(text, key, value string) string {
	re := regexp.MustCompile(`([{,]\s*)` + regexp.QuoteMeta(key) + `\s*:\s*` + regexp.QuoteMeta(value) + `(\s*[,}])`)
	return re.ReplaceAllString(text, "${1}"+key+"${2}")
}

// dropArg takes arg out of the arguments of the call fn in text; a call left with none shows "…".
func dropArg(text, fn, arg string) string {
	re := regexp.MustCompile(regexp.QuoteMeta(fn) + `\(`)
	loc := re.FindStringIndex(text)
	if loc == nil {
		return text
	}
	inner := balanced(text[loc[1]:], func(c byte) bool { return c == ')' })
	var keep []string
	for _, a := range strings.Split(inner, ",") {
		if strings.TrimSpace(a) != arg {
			keep = append(keep, strings.TrimSpace(a))
		}
	}
	args := strings.Join(keep, ", ")
	if args == "" {
		args = "…"
	}
	return text[:loc[1]] + args + text[loc[1]+len(inner):]
}
