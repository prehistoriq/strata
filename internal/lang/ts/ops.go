package ts

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

const opID = `[A-Za-z_$][\w$]*`
const opChain = `(?:` + opID + `(?:\?\.|\.))*(` + opID + `)`

var (
	reDefCheck = regexp.MustCompile(`(` + opChain + `)\s*(!==?|===?)\s*(undefined|null)\b`)
	reNullish  = regexp.MustCompile(`(` + opChain + `)\s*\?\?\s*(` + opChain + `)`)
)

// isW is \w (no "$"): what \b looks at.
func isW(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func boundary(t string, p int) bool {
	a := p > 0 && isW(t[p-1])
	b := p < len(t) && isW(t[p])
	return a != b
}

func skipSpace(t string, p int) int {
	for p < len(t) && (t[p] == ' ' || t[p] == '\t' || t[p] == '\n' || t[p] == '\r' || t[p] == '\v' || t[p] == '\f') {
		p++
	}
	return p
}

// identEnd is the end of an identifier that starts at p, or p.
func identEnd(t string, p int) int {
	if p >= len(t) || !js.IsIdentStart(t[p]) {
		return p
	}
	p++
	for p < len(t) && js.IsWord(t[p]) {
		p++
	}
	return p
}

// chainAt parses a ?.-or-.-separated chain of identifiers at p: the start and end of each identifier.
func chainAt(t string, p int) [][2]int {
	var ids [][2]int
	for {
		e := identEnd(t, p)
		if e == p {
			return ids
		}
		ids = append(ids, [2]int{p, e})
		switch {
		case strings.HasPrefix(t[e:], "?."):
			p = e + 2
		case strings.HasPrefix(t[e:], "."):
			p = e + 1
		default:
			return ids
		}
	}
}

func codeOnly(line string) string {
	t := js.RemoveLineComment(line)
	return js.ReplaceStrings(t, func(string) string { return `""` })
}

// operatorsIn is the operators in one code line.
func operatorsIn(line string) []lang.Op {
	t := codeOnly(line)
	var out []lang.Op
	// (?:^|[^!=\w$])!\s*(chain)\b(?!\s*[(\w$]): the chain may give back parts until it is not followed by a call
	for i := 0; i < len(t); i++ {
		if t[i] != '!' || (i > 0 && (t[i-1] == '!' || t[i-1] == '=' || js.IsWord(t[i-1]))) {
			continue
		}
		j := skipSpace(t, i+1)
		ids := chainAt(t, j)
		for k := len(ids) - 1; k >= 0; k-- {
			end := ids[k][1]
			if !boundary(t, end) {
				continue
			}
			q := skipSpace(t, end)
			if q < len(t) && (t[q] == '(' || js.IsWord(t[q])) {
				continue
			}
			out = append(out, lang.Op{Op: "!", Tok: t[ids[k][0]:end], Code: "!" + t[j:end]})
			i = end - 1
			break
		}
	}
	for _, m := range reDefCheck.FindAllStringSubmatch(t, -1) {
		op := "undef"
		if strings.HasPrefix(m[3], "!") {
			op = "defined"
		}
		out = append(out, lang.Op{Op: op, Tok: m[2], Code: m[1] + " " + m[3] + " " + m[4]})
	}
	// (a ?? Infinity only says "no limit": not an operator a reader needs)
	for _, m := range reNullish.FindAllStringSubmatch(t, -1) {
		if m[3] != "Infinity" {
			out = append(out, lang.Op{Op: "??", Tok: m[2], Tok2: m[4], Code: m[1] + " ?? " + m[3]})
		}
	}
	return out
}
