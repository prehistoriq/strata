package engine

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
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

// plainLines is code without its comments, as lines.
func plainLines(x *lang.Lexicon, code []string) []string {
	return strings.Split(plainCode(x, code), "\n")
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
	// a quoted key ("repo": r) is how Python, Go and JSON write one
	re := regexp.MustCompile(`(?m)(?:^|[^\w$.])` + q + `\s*\??\s*:|(?:^|[^\w$.])["']` + q + `["']\s*:|(?:^|[^$\w]\{|,)\s*(?:\.\.\.)?` + q + `\s*(?:,|\}|$)|(?:^|[^\w$.])` + q + `\s*=[^=>]`)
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
			// a bare {label} over {item.label} shows the value the code reads, not a key it writes
			bare := !strings.Contains(item, ":")
			if !hasKey(plain, k[1]) && !(bare && hasMember(plain, k[1])) {
				out = append(out, k[1])
			}
		}
	}
	return out
}

// hasMember reports that code reads name as a member, outside its strings: item.label, item?.label.
func hasMember(code, name string) bool {
	return regexp.MustCompile(`[\w$\])]\??\.` + regexp.QuoteMeta(name) + `(?:[^\w$]|$)`).MatchString(namesOnly(code))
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
	for _, av := range FixedAttrValues(x, text, code) {
		problems = append(problems, fmt.Sprintf(`shows %s=%s, but the code under it computes %s as %s; show the attribute alone or say in plain words how its value is made`, av[0], av[1], av[0], av[2]))
	}
	for _, u := range TextOnlyUses(x, text, code) {
		problems = append(problems, fmt.Sprintf(`says it uses %s, but the code under it has %s only in the text %q it shows; show that text, or name a value the code uses`, u[0], u[0], u[1]))
	}
	for _, fa := range InventedArgs(x, text, code) {
		problems = append(problems, fmt.Sprintf(`shows "%s(%s)", but the code under it calls it as %s(%s); write the arguments as the code does, or "…" for the ones left out`, fa[0], fa[1], lastPart(fa[0]), fa[2]))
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
	re := regexp.MustCompile(`(?:^|[^\w$.])(?:` + regexp.QuoteMeta(key) + `|["']` + regexp.QuoteMeta(key) + `["'])\s*\??\s*:`)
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

var (
	reTextAttrLit = regexp.MustCompile(`(?:^|[\s<])([A-Za-z][\w-]*)=("[^"]*"|\[[^\]]*\]|[A-Za-z_$][\w$.]*\b)`)
	reTagText     = regexp.MustCompile(`>[^<>{}]+<`)
	reCodeLit     = regexp.MustCompile(`^(?:"([^"]*)"|'([^']*)'|` + "`([^`$]*)`" + `)$`)
)

// FixedAttrValues is the attributes a line shows with a value the code under it does not give them: one fixed
// string (className="k-ago") where the code writes an expression that is more than that string
// (className={className ? `k-ago ${className}` : "k-ago"}), or a bare word (faces=one) that is no name in the
// code's expression, only a word in one of its strings. It gives the attribute, the value shown and the code's
// expression.
func FixedAttrValues(x *lang.Lexicon, text string, code []string) [][3]string {
	c := strings.Join(code, "\n")
	var out [][3]string
	for _, m := range reTextAttrLit.FindAllStringSubmatchIndex(text, -1) {
		attr, val := text[m[2]:m[3]], text[m[4]:m[5]]
		bare := val[0] != '"' && val[0] != '['
		if bare && m[5] < len(text) && text[m[5]] == '(' {
			continue // a call is for the call checks
		}
		loc := regexp.MustCompile(`(?:^|[\s<])` + regexp.QuoteMeta(attr) + `\s*=\s*`).FindStringIndex(c)
		if loc == nil {
			continue
		}
		rest := c[loc[1]:]
		var expr string
		switch {
		case strings.HasPrefix(rest, "{"):
			expr = strings.TrimSpace(balanced(rest[1:], func(b byte) bool { return b == '}' }))
		case strings.HasPrefix(rest, `"`):
			if end := strings.Index(rest[1:], `"`); end >= 0 {
				expr = rest[:end+2]
			}
		}
		if expr == "" {
			continue
		}
		if bare {
			names := expr
			if x != nil && x.Strip != nil {
				names = x.Strip(expr)
			}
			// the text between tags (<span>No one assigned</span>) is words, not names
			names = reTagText.ReplaceAllString(names, "><")
			if hasRef(names, val) {
				continue
			}
		} else if v := reCodeLit.FindStringSubmatch(expr); v != nil && v[1]+v[2]+v[3] == strings.Trim(strings.Trim(val, "[]"), `"`) {
			continue
		}
		expr = strings.Join(strings.Fields(expr), " ")
		if r := []rune(expr); len(r) > 60 {
			expr = string(r[:57]) + "…"
		}
		out = append(out, [3]string{attr, val, expr})
	}
	return out
}

var reAttrValProblem = regexp.MustCompile(`^shows ([A-Za-z][\w-]*)=("[^"]*"|\[[^\]]*\]|[A-Za-z_$][\w$.]*), but the code under it computes `)

// codeArgs is the argument list of each call of name in code, each argument as written.
func codeArgs(code, name string) [][]string {
	var out [][]string
	re := regexp.MustCompile(`(?:^|[^\w$])(` + regexp.QuoteMeta(name) + `)\s*!?\s*(?:\?\.)?\s*(?:<[^()\n]*>)?\s*\(`)
	for _, m := range re.FindAllStringSubmatchIndex(code, -1) {
		inner := balanced(code[m[1]:], func(c byte) bool { return c == ')' })
		args := splitArgs(inner)
		// a definition, function f(a: T) or f(a: T): R {, lists its parameters by name
		if reDefBefore.MatchString(code[:m[2]]) || reDefAfter.MatchString(code[min(m[1]+len(inner)+1, len(code)):]) {
			for reTypeArgs.MatchString(inner) {
				inner = reTypeArgs.ReplaceAllString(inner, "")
			}
			args = splitArgs(inner)
			for i, a := range args {
				args[i] = strings.TrimSpace(reParamRest.ReplaceAllString(a, ""))
			}
		}
		out = append(out, args)
	}
	return out
}

var (
	reDefBefore = regexp.MustCompile(`(?:^|[^\w$])function\s*\*?\s*$`)
	reDefAfter  = regexp.MustCompile(`^\s*(?::\s*[^{=;\n]+)?\{`)
	reTypeArgs  = regexp.MustCompile(`<[^<>()]*>`)
	reParamRest = regexp.MustCompile(`(?s)\??\s*[:=].*$`)
)

// splitArgs is an argument list split at its top-level commas; "" is no arguments.
func splitArgs(s string) []string {
	var out []string
	for {
		a := balanced(s, func(c byte) bool { return c == ',' })
		if t := strings.TrimSpace(a); t != "" || len(a) < len(s) {
			out = append(out, t)
		}
		if len(a) >= len(s) {
			return out
		}
		s = s[len(a)+1:]
	}
}

var (
	reArgSpace = regexp.MustCompile(`\s+`)
	reArgAs    = regexp.MustCompile(`\s+as\s+[\w$.<>\[\]|" ]+$`)
)

// argForm is an argument as compared: no white space, one kind of quote, no trailing comma, no "as T".
func argForm(a string) string {
	a = reArgAs.ReplaceAllString(strings.TrimSpace(a), "")
	a = reNonNull.ReplaceAllString(a, "$1$2")
	a = strings.ReplaceAll(reArgSpace.ReplaceAllString(a, ""), "'", `"`)
	a = strings.ReplaceAll(a, ",}", "}")
	return strings.ReplaceAll(a, ",]", "]")
}

var (
	reNonNull   = regexp.MustCompile(`([\w$)\]])!($|[.\[(])`)
	reTplHole   = regexp.MustCompile(`\$\{([^{}]*)\}`)
	reOneString = regexp.MustCompile("^(?:\"[^\"]*\"|'[^']*'|`[^`]*`)$")
)

// bareForm is a string argument as a line may write it without its quotes: "PUT" as PUT, `v-${go.sha}` as v-go.sha.
func bareForm(a string) string {
	a = strings.TrimSpace(a)
	if !reOneString.MatchString(a) {
		return ""
	}
	return reTplHole.ReplaceAllString(a[1:len(a)-1], "$1")
}

func isElided(a string) bool { a = strings.TrimSpace(a); return a == "…" || a == "..." }

// reWordsArg is an argument written in words: two names side by side, which code writes only after a keyword
var (
	reWordsArg = regexp.MustCompile(`(?:^|[^\w$.])([A-Za-z_$][\w$]*)\s+[A-Za-z_$]`)
	argKeyword = lang.Words("new", "typeof", "await", "void", "as", "instanceof", "in", "of", "keyof", "yield", "delete")
)

// argFits reports that one argument a line shows stands for the code's: as the code writes it, or in words whose
// names of the function are all in that argument ("timeout from now" for Date.now() + timeout).
func argFits(shown, code, fn string) bool {
	if argForm(shown) == argForm(code) || bareForm(code) != "" && argForm(shown) == argForm(bareForm(code)) {
		return true
	}
	t := reTextQuoted.ReplaceAllString(shown, `""`)
	m := reWordsArg.FindStringSubmatch(t)
	if m == nil || argKeyword[m[1]] {
		return false
	}
	have, all := codeWords(code), codeWords(fn)
	for _, w := range reIdentWord.FindAllString(t, -1) {
		if lw := strings.ToLower(w); HasTok(all, lw) && !HasTok(have, lw) {
			return false
		}
	}
	return true
}

var reIdentWord = regexp.MustCompile(`[A-Za-z_$][\w$]*`)

// argsMatch reports that the arguments a line shows are the code's, in order: each one fits its argument, or is
// "…" for one or more of them.
func argsMatch(shown, code []string, fn string) bool {
	if len(shown) == 0 {
		return len(code) == 0
	}
	if isElided(shown[0]) {
		for k := 1; k <= len(code); k++ {
			if argsMatch(shown[1:], code[k:], fn) {
				return true
			}
		}
		return false
	}
	return len(code) > 0 && argFits(shown[0], code[0], fn) && argsMatch(shown[1:], code[1:], fn)
}

// InventedArgs is the calls a line shows with arguments no call of it in the code under the line passes, as
// [call, shown arguments, the code's arguments]: "setGo(sha)" over setGo({ sha }), "ago(d, tz)" over
// ago(d, now, tz). A call shows its arguments as the code writes them, or "…" in place of some or all of them.
func InventedArgs(x *lang.Lexicon, text string, code []string) [][3]string {
	t := reTextQuoted.ReplaceAllStringFunc(text, func(q string) string { return strings.Repeat("\x00", len(q)) })
	plain := plainCode(x, code)
	var out [][3]string
	for _, m := range reTextCall.FindAllStringSubmatchIndex(t, -1) {
		name := lastPart(strings.ReplaceAll(t[m[2]:m[3]], "?.", "."))
		if name == "" || pseudoWords[strings.ToLower(name)] || x.Keywords[name] {
			continue
		}
		calls := codeArgs(plain, name)
		if len(calls) == 0 {
			continue // InventedCalls names the call
		}
		inner := balanced(t[m[1]:], func(c byte) bool { return c == ')' })
		if m[1]+len(inner) >= len(t) {
			continue // no closing ")": not a call as code writes one
		}
		shown := splitArgs(text[m[1] : m[1]+len(inner)])
		ok := false
		for _, ca := range calls {
			if argsMatch(shown, ca, plain) {
				ok = true
				break
			}
		}
		if !ok {
			out = append(out, [3]string{text[m[2]:m[3]], text[m[1] : m[1]+len(inner)], strings.Join(calls[0], ", ")})
		}
	}
	return out
}

var (
	reValueProblem  = regexp.MustCompile(`^shows "([^"]+): ([^"]+)", but the code under it does not give `)
	reTargetProblem = regexp.MustCompile(`^assigns (.+)\(…\) to "([^"]+)", but the code under it assigns it to "([^"]+)"`)
	reArgProblem    = regexp.MustCompile(`^shows "([^"(]+)\((.*)\)", but the code under it calls it as `)
)

// dropValue writes key: value as the bare key, as the code's own key: "{username: repo}" becomes "{username}".
func dropValue(text, key, value string) string {
	re := regexp.MustCompile(`([{,]\s*)` + regexp.QuoteMeta(key) + `\s*:\s*` + regexp.QuoteMeta(value) + `(\s*[,}])`)
	return re.ReplaceAllString(text, "${1}"+key+"${2}")
}

// elideArgs writes the call fn(args) in text with the arguments that fit the code's, in order, and "…" for the rest:
// "fail(400)" over fail(400, message) becomes "fail(400, …)", "setGo(sha)" over setGo({ sha }) "setGo(…)".
func elideArgs(text, fn, args string, code []string) string {
	shown, fnCode := splitArgs(args), strings.Join(code, "\n")
	best := []string{"…"}
	for _, ca := range codeArgs(fnCode, lastPart(strings.ReplaceAll(fn, "?.", "."))) {
		var keep []string
		for i := 0; i < len(shown) && i < len(ca) && argFits(shown[i], ca[i], fnCode); i++ {
			keep = append(keep, shown[i])
		}
		if len(keep) < len(ca) {
			keep = append(keep, "…")
		}
		if len(keep) > len(best) || len(keep) == len(best) && keep[len(keep)-1] != "…" {
			best = keep
		}
	}
	return strings.Replace(text, fn+"("+args+")", fn+"("+strings.Join(best, ", ")+")", 1)
}

var (
	reUsesWord  = regexp.MustCompile(`\buses ([a-z]+)\b`)
	reShownText = regexp.MustCompile(`>([^<>{}]+)<|"([^"]*)"|'([^']*)'`)
)

// TextOnlyUses is each word a line says it "uses" that the code under it has only inside text it shows (an
// element's text or a string), with that text: "uses one" over <span>No one on it</span> reads as a value named
// one. A word the code also has as a name is not one of them.
func TextOnlyUses(x *lang.Lexicon, text string, code []string) [][2]string {
	plain := plainCode(x, code)
	names := plain
	if x != nil && x.Strip != nil {
		names = x.Strip(plain)
	}
	names = reTagText.ReplaceAllString(names, "><")
	var out [][2]string
	for _, m := range reUsesWord.FindAllStringSubmatch(text, -1) {
		w := m[1]
		if hasRef(names, w) {
			continue
		}
		for _, s := range reShownText.FindAllStringSubmatch(plain, -1) {
			shown := strings.TrimSpace(s[1] + s[2] + s[3])
			if js.HasWord(shown, w) {
				out = append(out, [2]string{w, shown})
				break
			}
		}
	}
	return out
}

var reUsesTextProblem = regexp.MustCompile(`^says it uses ([a-z]+), but the code under it has [a-z]+ only in the text ("(?:[^"\\]|\\.)*") it shows`)
