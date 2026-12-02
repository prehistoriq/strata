package python

import (
	"strings"

	"github.com/prehistoriq/strata/internal/js"
)

// scan rewrites Python code: each string literal by str, each comment by cmt. Text that only looks like the start of a
// string, such as a line inside a longer one, stays as it is.
func scan(code string, str, cmt func(string) string) string {
	var b strings.Builder
	for i := 0; i < len(code); {
		if code[i] == '#' {
			end := strings.IndexByte(code[i:], '\n')
			if end < 0 {
				end = len(code) - i
			}
			b.WriteString(cmt(code[i : i+end]))
			i += end
			continue
		}
		if n := literal(code[i:]); n > 0 && (i == 0 || !js.IsWord(code[i-1]) || !js.IsIdentStart(code[i])) {
			b.WriteString(str(code[i : i+n]))
			i += n
			continue
		}
		b.WriteByte(code[i])
		i++
	}
	return b.String()
}

// literal is the length of the string literal t starts with (r"…", f'…', """…"""), or 0.
func literal(t string) int {
	p := 0
	for p < len(t) && p < 2 && strings.IndexByte("rRbBfFuUtT", t[p]) >= 0 {
		p++
	}
	if p >= len(t) || (t[p] != '"' && t[p] != '\'') {
		return 0
	}
	q := t[p : p+1]
	triple := strings.HasPrefix(t[p:], q+q+q)
	if triple {
		q += q + q
	}
	for i := p + len(q); i < len(t); i++ {
		switch {
		case t[i] == '\\':
			i++
		case strings.HasPrefix(t[i:], q):
			return i + len(q)
		case t[i] == '\n' && !triple:
			return 0
		}
	}
	return 0
}

func same(x string) string         { return x }
func space(string) string          { return " " }
func none(string) string           { return "" }
func emptyString(string) string    { return `""` }
func lineComments(c string) string { return scan(c, same, none) }
func strip(c string) string        { return scan(c, space, space) }
func codeOnly(line string) string  { return scan(line, emptyString, none) }

func replaceStrings(c string, f func(string) string) string { return scan(c, f, same) }
