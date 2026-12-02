package rust

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
)

var (
	reChar = regexp.MustCompile(`^b?'(?:\\[^'\n]{1,10}|\\'|[^'\\\n])'`) // not a lifetime ('a)
	reRaw  = regexp.MustCompile(`^(?:b|c)?r(#*)"`)
	reStr  = regexp.MustCompile(`^(?:b|c)?"`)
)

// scan rewrites Rust code: each string literal (and character) by str, each comment by cmt (line: a "//" comment). Text
// that only looks like the start of one stays as it is.
func scan(code string, str func(string) string, cmt func(c string, line bool) string) string {
	var b strings.Builder
	for i := 0; i < len(code); {
		rest := code[i:]
		word := i > 0 && js.IsWord(code[i-1]) && js.IsWord(code[i])
		switch {
		case strings.HasPrefix(rest, "//"):
			n := strings.IndexByte(rest, '\n')
			if n < 0 {
				n = len(rest)
			}
			b.WriteString(cmt(rest[:n], true))
			i += n
			continue
		case strings.HasPrefix(rest, "/*"):
			n := block(rest)
			b.WriteString(cmt(rest[:n], false))
			i += n
			continue
		}
		if n := literal(rest); n > 0 && !word {
			b.WriteString(str(rest[:n]))
			i += n
			continue
		}
		b.WriteByte(code[i])
		i++
	}
	return b.String()
}

// block is the length of the block comment t starts with; block comments nest.
func block(t string) int {
	depth := 0
	for i := 0; i+1 < len(t); i++ {
		switch t[i : i+2] {
		case "/*":
			depth++
			i++
		case "*/":
			depth--
			i++
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(t)
}

// literal is the length of the string or character literal t starts with, or 0.
func literal(t string) int {
	if c := reChar.FindString(t); c != "" {
		return len(c)
	}
	if m := reRaw.FindStringSubmatch(t); m != nil {
		end := `"` + m[1]
		if k := strings.Index(t[len(m[0]):], end); k >= 0 {
			return len(m[0]) + k + len(end)
		}
		return 0
	}
	m := reStr.FindString(t)
	if m == "" {
		return 0
	}
	for i := len(m); i < len(t); i++ {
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
func space(string) string           { return " " }
func noComment(string, bool) string { return " " }
func emptyString(string) string     { return `""` }
func noLine(c string, l bool) string {
	if l {
		return ""
	}
	return c
}

func lineComments(c string) string { return scan(c, same, noLine) }
func strip(c string) string        { return scan(c, space, noComment) }
func codeOnly(line string) string  { return scan(line, emptyString, noLine) }

func replaceStrings(c string, f func(string) string) string { return scan(c, f, keep) }
