// Package tree is the syntax tree every tree-sitter language shares: nodes copied into plain Go, and the positions and
// text of a parsed file.
package tree

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// N is a syntax node, copied out of tree-sitter once so the rest of the code is plain Go.
type N struct {
	Kind   string
	Start  int // byte offsets
	End    int
	Named  bool
	Field  string
	Kids   []*N
	Parent *N
}

// F is the first child in field f.
func (n *N) F(f string) *N {
	if n == nil {
		return nil
	}
	for _, k := range n.Kids {
		if k.Field == f {
			return k
		}
	}
	return nil
}

// Fs is every child in field f.
func (n *N) Fs(f string) []*N {
	var out []*N
	for _, k := range n.Kids {
		if k.Field == f {
			out = append(out, k)
		}
	}
	return out
}

// NK is the named children that are not comments.
func (n *N) NK() []*N {
	var out []*N
	if n == nil {
		return out
	}
	for _, k := range n.Kids {
		if k.Named && k.Kind != "comment" {
			out = append(out, k)
		}
	}
	return out
}

// First is the first named child that is not a comment.
func (n *N) First() *N {
	k := n.NK()
	if len(k) == 0 {
		return nil
	}
	return k[0]
}

// Has reports whether n has an anonymous child token t (a keyword or operator).
func (n *N) Has(t string, src string) bool {
	for _, k := range n.Kids {
		if !k.Named && src[k.Start:k.End] == t {
			return true
		}
	}
	return false
}

// Source is one parsed version of a file.
type Source struct {
	File    string
	Src     string
	Root    *N
	lines   []string
	starts  []int    // byte offset of each line
	tokEnds []int    // end of each token (not comments), in order
	notes   [][2]int // the comments, start and end
	toks    []*N     // what Tokens joins: the same, without the last comma of arguments or parameters
}

// Parse parses a file with a grammar. comments is what the grammar calls its comments; here each becomes a "comment".
func Parse(g *sitter.Language, file, src string, comments ...string) (*Source, error) {
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(g); err != nil {
		return nil, err
	}
	tree := p.Parse([]byte(src), nil)
	if tree == nil {
		return nil, fmt.Errorf("%s: parse failed", file)
	}
	defer tree.Close()
	S := &Source{File: file, Src: src, lines: strings.Split(src, "\n")}
	S.starts = []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			S.starts = append(S.starts, i+1)
		}
	}
	var copyNode func(n *sitter.Node, parent *N, field string) *N
	copyNode = func(n *sitter.Node, parent *N, field string) *N {
		m := &N{Kind: n.Kind(), Start: int(n.StartByte()), End: int(n.EndByte()), Named: n.IsNamed(), Field: field, Parent: parent}
		c := n.ChildCount()
		if slices.Contains(comments, m.Kind) {
			m.Kind, c = "comment", 0 // its parts are not code
			S.notes = append(S.notes, [2]int{m.Start, m.End})
		}
		first := len(S.toks)
		if c == 0 && m.Kind != "comment" && m.End > m.Start {
			S.tokEnds = append(S.tokEnds, m.End)
			if m.Kind != "line_continuation" { // Python's "\\" at a line's end is layout
				S.toks = append(S.toks, m)
			}
		}
		for i := uint(0); i < c; i++ {
			m.Kids = append(m.Kids, copyNode(n.Child(i), m, n.FieldNameForChild(uint32(i))))
		}
		if c > 0 && ownText(n, src) {
			S.toks = append(S.toks[:first], m)
		}
		// a trailing comment that tree-sitter put inside a node (a statement without ";") is not part of it, as
		// for the TypeScript compiler
		for k := len(m.Kids) - 1; k >= 0 && m.Kids[k].Kind == "comment"; k-- {
			if k > 0 {
				m.End = m.Kids[k-1].End
			}
		}
		return m
	}
	S.Root = copyNode(tree.RootNode(), nil, "")
	sort.Ints(S.tokEnds)
	S.toks = slices.DeleteFunc(S.toks, S.lastComma)
	sort.SliceStable(S.toks, func(a, b int) bool { return S.toks[a].Start < S.toks[b].Start })
	return S, nil
}

// ownText reports a node with text of its own around its children, which no token has: a Python string with an escape,
// the format of an f-string, the quotes of a Rust raw string. It is one token.
func ownText(n *sitter.Node, src string) bool {
	at, own := n.StartByte(), false
	gap := func(to uint) {
		if at < to {
			t := src[at:to]
			own = own || strings.Trim(t, " \t\r\n\v\f\\") != "" || n.Kind() == "string_content" // white space in a string is text
		}
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		k := n.Child(i)
		gap(k.StartByte())
		at = max(at, k.EndByte())
	}
	gap(n.EndByte())
	return own
}

// lastComma reports the comma after the last argument or parameter: a formatter's choice, not code. (After the last
// item of other lists it can mean something: "(x,)" is a tuple.)
func (S *Source) lastComma(n *N) bool {
	if n.Named || S.T(n) != "," || n.Parent == nil || !(strings.Contains(n.Parent.Kind, "argument") || strings.Contains(n.Parent.Kind, "parameter")) {
		return false
	}
	kids := n.Parent.Kids
	for i := slices.Index(kids, n) + 1; i < len(kids); i++ {
		if kids[i].Kind != "comment" {
			return S.T(kids[i]) == ")"
		}
	}
	return false
}

// Tokens is the code of lines s..e without its comments and layout, to compare versions.
func (S *Source) Tokens(s, e int) string {
	var out []string
	i := sort.Search(len(S.toks), func(i int) bool { return S.Line(S.toks[i].Start) >= s })
	for ; i < len(S.toks) && S.Line(S.toks[i].Start) <= e; i++ {
		out = append(out, S.T(S.toks[i]))
	}
	return strings.Join(out, " ")
}

// Lines is the file's lines.
func (S *Source) Lines() []string { return S.lines }

// Line is the 1-based line of byte offset p.
func (S *Source) Line(p int) int {
	return sort.Search(len(S.starts), func(i int) bool { return S.starts[i] > p })
}

// T is a node's text.
func (S *Source) T(n *N) string { return S.Src[n.Start:n.End] }

// Bare is a node's text without its comments.
func (S *Source) Bare(n *N) string { return S.Code(n.Start, n.End) }

// Code is the text from byte a to b without its comments.
func (S *Source) Code(a, b int) string {
	var out strings.Builder
	for i := sort.Search(len(S.notes), func(i int) bool { return S.notes[i][0] >= a }); i < len(S.notes) && S.notes[i][1] <= b; i++ {
		out.WriteString(strings.TrimRight(S.Src[a:S.notes[i][0]], " \t"))
		a = S.notes[i][1]
	}
	out.WriteString(S.Src[a:b])
	return out.String()
}

// Text is lines s..e joined.
func (S *Source) Text(s, e int) string {
	if s < 1 {
		s = 1
	}
	if e > len(S.lines) {
		e = len(S.lines)
	}
	if s > e {
		return ""
	}
	return strings.Join(S.lines[s-1:e], "\n")
}

func isWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

// StartLine is the TypeScript compiler's start line of a statement: comments on their own lines above it belong to
// it, a trailing comment of the line before does not. (getFullStart is the end of the previous token.)
func (S *Source) StartLine(n *N) int {
	start := n.Start
	k := sort.SearchInts(S.tokEnds, start+1) - 1 // last token end <= start
	f := 0
	if k >= 0 {
		f = S.tokEnds[k]
	}
	p := f
	for p < len(S.Src) && isWS(S.Src[p]) {
		p++
	}
	if f > 0 && S.Line(p) == S.Line(f) && p < start { // a trailing comment of the previous line
		if nl := strings.IndexByte(S.Src[p:], '\n'); nl >= 0 && p+nl < start {
			p = p + nl + 1
			for p < len(S.Src) && isWS(S.Src[p]) {
				p++
			}
		}
	}
	if p > start {
		p = start
	}
	return S.Line(p)
}

// EndLine is the line of a node's end.
func (S *Source) EndLine(n *N) int { return S.Line(n.End) }

// LineOf is the line of a node's first token.
func (S *Source) LineOf(n *N) int { return S.Line(n.Start) }
