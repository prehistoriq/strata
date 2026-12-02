// Package js holds string helpers that behave like their JavaScript counterparts: lengths in UTF-16 units,
// JavaScript white space, and string and comment scanners that need back-references (which Go's RE2 does not have).
package js

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Len is the length of s as JavaScript counts it (UTF-16 code units).
func Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// Slice is s.slice(a, b) in UTF-16 units (b < 0 means to the end).
func Slice(s string, a, b int) string {
	u := utf16.Encode([]rune(s))
	if b < 0 || b > len(u) {
		b = len(u)
	}
	if a < 0 {
		a = 0
	}
	if a >= b {
		return ""
	}
	return string(utf16.Decode(u[a:b]))
}

// Short cuts s to n characters with an ellipsis.
func Short(s string, n int) string {
	if Len(s) > n {
		return Slice(s, 0, n-1) + "…"
	}
	return s
}

// IsSpace is JavaScript's \s.
func IsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// Trim is String.prototype.trim.
func Trim(s string) string { return strings.TrimFunc(s, IsSpace) }

// TrimStart is String.prototype.trimStart.
func TrimStart(s string) string { return strings.TrimLeftFunc(s, IsSpace) }

// Collapse replaces each run of white space with one space (t.replace(/\s+/g, ' ')).
func Collapse(t string) string {
	var b strings.Builder
	sp := false
	for _, r := range t {
		if IsSpace(r) {
			if !sp {
				b.WriteByte(' ')
			}
			sp = true
			continue
		}
		sp = false
		b.WriteRune(r)
	}
	return b.String()
}

// Norm collapses white space and trims.
func Norm(t string) string { return Trim(Collapse(t)) }

// OneLine is the same as Norm (the skeleton's oneLine).
func OneLine(t string) string { return Norm(t) }

// SearchNonSpace is t.search(/\S/): the UTF-16 index of the first character that is not white space, or -1.
func SearchNonSpace(t string) int {
	i := 0
	for _, r := range t {
		if !IsSpace(r) {
			return i
		}
		if r >= 0x10000 {
			i += 2
		} else {
			i++
		}
	}
	return -1
}

// FirstNonSpaceByte is the byte index of the first character that is not white space, or -1.
func FirstNonSpaceByte(t string) int {
	for i, r := range t {
		if !IsSpace(r) {
			return i
		}
	}
	return -1
}

func isLineTerm(r rune) bool { return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 }

// matchString tries the regex (["'`])(?:\\.|(?!\1).)*\1 at byte i of t (t[i] is a quote). It returns the end of
// the match, or -1. "." does not cross a line end. When the escape-aware scan finds no closing quote, the
// regex would backtrack and close at the first quote on the line; that is the fallback.
func matchString(t string, i int) int {
	q := t[i]
	j := i + 1
	for j < len(t) {
		r, w := utf8.DecodeRuneInString(t[j:])
		if isLineTerm(r) {
			break
		}
		if r == '\\' && j+w < len(t) {
			r2, w2 := utf8.DecodeRuneInString(t[j+w:])
			if !isLineTerm(r2) {
				j += w + w2
				continue
			}
		}
		if byte(r) == q && r < 0x80 {
			return j + 1
		}
		j += w
	}
	// fallback: the first quote of the same kind before the line ends
	for k := i + 1; k < len(t); {
		r, w := utf8.DecodeRuneInString(t[k:])
		if isLineTerm(r) {
			return -1
		}
		if r < 0x80 && byte(r) == q {
			return k + 1
		}
		k += w
	}
	return -1
}

// ReplaceStrings replaces each string literal ('…', "…", `…` on one line) with repl(literal).
func ReplaceStrings(t string, repl func(string) string) string {
	var b strings.Builder
	for i := 0; i < len(t); {
		c := t[i]
		if c == '"' || c == '\'' || c == '`' {
			if end := matchString(t, i); end > 0 {
				b.WriteString(repl(t[i:end]))
				i = end
				continue
			}
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

var (
	reBlock   = regexp.MustCompile(`/\*[\s\S]*?\*/`)
	reLineCmt = regexp.MustCompile(`(?m)//.*$`)
)

// RemoveLineComments is t.replace(/\/\/.*$/gm, repl).
func RemoveLineComments(t, repl string) string { return reLineCmt.ReplaceAllLiteralString(t, repl) }

// RemoveLineComment is t.replace(/\/\/.*$/, ”) (no m flag: only a comment on the last line, or a one-line t).
func RemoveLineComment(t string) string {
	// "$" without the m flag is the end of t, and "." does not cross a line end: only the last line can match
	i := strings.LastIndexAny(t, "\n\r  ")
	start := 0
	if i >= 0 {
		_, w := utf8.DecodeRuneInString(t[i:])
		start = i + w
	}
	k := strings.Index(t[start:], "//")
	if k < 0 {
		return t
	}
	return t[:start+k]
}

// StripCode removes block comments, line comments and strings (each becomes a space).
func StripCode(t string) string {
	t = reBlock.ReplaceAllLiteralString(t, " ")
	t = RemoveLineComments(t, " ")
	return ReplaceStrings(t, func(string) string { return " " })
}

// Stringify is JSON.stringify: no HTML escaping, no trailing new line.
func Stringify(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	s := strings.TrimSuffix(buf.String(), "\n")
	// JSON.stringify writes U+2028 and U+2029 as they are; Go escapes them
	s = strings.ReplaceAll(s, ` `, " ")
	return strings.ReplaceAll(s, ` `, " ")
}

// IsWord is \w or $ (an identifier character).
func IsWord(c byte) bool {
	return c == '_' || c == '$' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// IsIdentStart is [A-Za-z_$].
func IsIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// HasWord reports whether w occurs in t with no identifier character on either side ((^|[^\w$])w($|[^\w$])).
func HasWord(t, w string) bool { return len(WordAt(t, w, 0)) > 0 }

// WordAt lists the byte offsets where w occurs in t, from byte from, with no identifier character on either side.
func WordAt(t, w string, from int) []int {
	var out []int
	if w == "" {
		return out
	}
	for i := from; i <= len(t)-len(w); {
		k := strings.Index(t[i:], w)
		if k < 0 {
			break
		}
		p := i + k
		if (p == 0 || !IsWord(t[p-1])) && (p+len(w) == len(t) || !IsWord(t[p+len(w)])) {
			out = append(out, p)
		}
		i = p + 1
	}
	return out
}

// HasWordFold is HasWord, ignoring case.
func HasWordFold(t, w string) bool {
	return regexp.MustCompile(`(?i)(^|[^\w$])` + regexp.QuoteMeta(w) + `($|[^\w$])`).MatchString(t)
}

// Uniq keeps the first of each string, in order.
func Uniq(xs []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// Contains reports whether xs holds x.
func Contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
