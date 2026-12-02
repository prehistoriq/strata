package engine

import (
	"regexp"
	"sort"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

// ---------- operators: a token from changed code keeps the operator that changes what it means ----------

// Op is one operator in a code line.
type Op = lang.Op

const opID = `[A-Za-z_$][\w$]*`
const opPre = `(?:` + opID + `(?:\?\.|\.))*`

func skipSpace(t string, p int) int {
	for p < len(t) && (t[p] == ' ' || t[p] == '\t' || t[p] == '\n' || t[p] == '\r' || t[p] == '\v' || t[p] == '\f') {
		p++
	}
	return p
}

var (
	reChainSep  = regexp.MustCompile(`\?\.`)
	reNullishTx = regexp.MustCompile(`\?\?`)
	reElse      = regexp.MustCompile(`(?i)\b(else|otherwise|fallback|defaults?\s+to)\b`)
)

func ri(pattern string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + pattern) }

// assigns reports that the text after a mention makes it what the line assigns ("x = …", "x, y = …").
func assigns(x *lang.Lexicon, rest string) bool {
	p := skipSpace(rest, 0)
	for _, op := range x.AssignOps {
		if e := p + len(op); strings.HasPrefix(rest[p:], op) && (e >= len(rest) || rest[e] != '=') {
			return true
		}
	}
	if p < len(rest) && rest[p] == ',' {
		if k := strings.IndexByte(rest[p+1:], '='); k >= 0 {
			q := p + 1 + k + 1
			if q >= len(rest) || rest[q] != '=' {
				return true
			}
		}
	}
	return false
}

// KeepsOperator reports whether the text keeps the operator. Only checked when the text mentions the token other
// than as what it assigns.
func KeepsOperator(x *lang.Lexicon, o Op, text string, chainOnly bool) bool {
	t := regexp.QuoteMeta(o.Tok)
	R := func(p string) bool { return ri(p).MatchString(text) }
	none := noValue(x)
	// when the code also has a plain variable of the same name, only the full chain (options.maxTokens) is this one
	chain := regexp.MustCompile(`(?:` + opID + `(?:\?\.|\.))+` + t).FindString(o.Code)
	chain = reChainSep.ReplaceAllString(chain, ".")
	if chainOnly && chain != "" && !strings.Contains(reChainSep.ReplaceAllString(text, "."), chain) {
		return true
	}
	mentions := false
	for _, p := range js.WordAt(text, o.Tok, 0) {
		if !assigns(x, text[p+len(o.Tok):]) {
			mentions = true
			break
		}
	}
	if !mentions || hasCode(text, o.Code) {
		return true
	}
	switch o.Op {
	case "!":
		return R(`!\s*`+opPre+t+`\b`) || R(`\b(not|no|unless|without)\s+`+opPre+t+`\b`) || R(`\b`+t+`\s+(is\s+)?(missing|unset|absent|empty|blank|falsy|not\s+found|not\s+set)\b`) || R(`\b`+t+`\b[^,;]*\bor\s+throw\b`)
	case "defined":
		return R(t+`\s*!==?\s*`+none) || R(`\b`+t+`\s+(is\s+)?(defined|set|present|given|some)\b`) || R(`\b`+t+`\s+is\s+not\s+`+none+`\b`) || R(`\b`+t+`\s+(if|when)\s+(defined|set|present|given)\b`) || R(`\b(if|when)\s+`+opPre+t+`\s+(is\s+)?(defined|set|present|given)\b`) || R(`\bunless\s+`+opPre+t+`\s+(is\s+)?(`+none+`|missing)\b`) || R(`\b`+t+`\s+unless\s+(`+none+`|missing)\b`)
	case "undef":
		return R(t+`\s*===?\s*`+none) || R(`\b`+t+`\s+(is\s+)?(`+none+`|missing|unset)\b`) || R(`\bno\s+`+opPre+t+`\b`)
	case "??":
		return reNullishTx.MatchString(text) || reElse.MatchString(text)
	}
	return true
}

// hasCode reports that the text has the operator as the code writes it ("x is not None").
func hasCode(text, code string) bool {
	_, after, ok := strings.Cut(js.Collapse(text), js.Collapse(code))
	return ok && (after == "" || !js.IsWord(after[0]))
}

// noValue matches a word that means no value (undefined, null, nil).
func noValue(x *lang.Lexicon) string {
	var ws []string
	for w := range x.NoValue {
		ws = append(ws, regexp.QuoteMeta(w))
	}
	sort.Strings(ws)
	return `(?:` + strings.Join(ws, "|") + `)`
}

// plainVar reports a plain variable of that name in code: not after "." and not an object key ("maxSize:").
func plainVar(x *lang.Lexicon, code, tok string) bool {
	c := reChainSep.ReplaceAllString(code, ".")
	for i := 0; i <= len(c)-len(tok); {
		k := strings.Index(c[i:], tok)
		if k < 0 {
			return false
		}
		p := i + k
		before := p == 0 || !(js.IsWord(c[p-1]) || c[p-1] == '.')
		e := p + len(tok)
		after := e == len(c) || !(js.IsWord(c[e]) || (x.KeyColon && c[e] == ':'))
		if before && after {
			return true
		}
		i = p + 1
	}
	return false
}

// DroppedOperators is the operators on changed code lines under [s, e] that the text drops or rewords wrongly.
func DroppedOperators(x *lang.Lexicon, text string, lines []string, s, e int, changed map[int]bool) []Op {
	var out []Op
	code := x.Strings(x.LineComments(strings.Join(slice(lines, s, e), "\n")), func(string) string { return `""` })
	for n := s; n <= e; n++ {
		if !changed[n] {
			continue
		}
		for _, o := range x.Operators(lineAt(lines, n)) {
			if KeepsOperator(x, o, text, plainVar(x, code, o.Tok)) {
				continue
			}
			dup := false
			for _, y := range out {
				if y.Code == o.Code {
					dup = true
				}
			}
			if !dup {
				out = append(out, o)
			}
		}
	}
	// and the other way: a "??" the text writes must be in the code ("!== undefined" lets null through, "??" not)
	if reNullishTx.MatchString(text) && !reNullishTx.MatchString(code) {
		w := Op{Op: "wrong??", Tok: "??", Code: "no ?? in the code"}
		for _, o := range x.Operators(code) {
			if o.Op == "defined" || o.Op == "undef" {
				w.Code = o.Code
				break
			}
		}
		out = append(out, w)
	}
	return out
}

// slice is lines s..e (1-based, inclusive), clamped.
func slice(lines []string, s, e int) []string {
	if s < 1 {
		s = 1
	}
	if e > len(lines) {
		e = len(lines)
	}
	if s > e {
		return nil
	}
	return lines[s-1 : e]
}
