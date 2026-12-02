package golang

import (
	"regexp"
	"strings"
)

var reRune = regexp.MustCompile(`^'(?:\\[^'\n]{1,9}|\\'|[^'\\\n])'`)

// scan rewrites Go code: each string literal (and rune) by str, each comment by cmt (line: a "//" comment). Text that
// only looks like the start of one, such as a line inside a raw string, stays as it is.
func scan(code string, str func(lit string) string, cmt func(c string, line bool) string) string {
	var b strings.Builder
	for i := 0; i < len(code); {
		end, isStr, line := 0, false, false
		switch rest := code[i:]; {
		case rest[0] == '"':
			end, isStr = quoted(rest), true
		case rest[0] == '`':
			if k := strings.IndexByte(rest[1:], '`'); k >= 0 {
				end = k + 2
			}
			isStr = true
		case rest[0] == '\'':
			end, isStr = len(reRune.FindString(rest)), true
		case strings.HasPrefix(rest, "//"):
			line = true
			if end = strings.IndexByte(rest, '\n'); end < 0 {
				end = len(rest)
			}
		case strings.HasPrefix(rest, "/*"):
			end = len(rest)
			if k := strings.Index(rest[2:], "*/"); k >= 0 {
				end = k + 4
			}
		}
		switch {
		case end == 0:
			b.WriteByte(code[i])
			end = 1
		case isStr:
			b.WriteString(str(code[i : i+end]))
		default:
			b.WriteString(cmt(code[i:i+end], line))
		}
		i += end
	}
	return b.String()
}

// quoted is the length of the "…" literal t starts with, or 0.
func quoted(t string) int {
	for i := 1; i < len(t) && t[i] != '\n'; i++ {
		switch t[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return 0
}

func same(x string) string          { return x }
func keep(c string, _ bool) string  { return c }
func spaces(string) string          { return " " }
func noComment(string, bool) string { return " " }
func emptyString(string) string     { return `""` }
func noLine(c string, l bool) string {
	if l {
		return ""
	}
	return c
}

func lineComments(code string) string                          { return scan(code, same, noLine) }
func replaceStrings(code string, f func(string) string) string { return scan(code, f, keep) }
func strip(code string) string                                 { return scan(code, spaces, noComment) }
func codeOnly(line string) string                              { return scan(line, emptyString, noLine) }
