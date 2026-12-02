package ts

import (
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
)

// ---------- JSX: a tree of elements, conditions and loops, written deterministically ----------

func unwrap(n *N) *N {
	for n != nil && n.Kind == "parenthesized_expression" {
		n = n.First()
	}
	return n
}

func isJsx(n *N) bool {
	n = unwrap(n)
	return n != nil && (n.Kind == "jsx_element" || n.Kind == "jsx_self_closing_element" || n.Kind == "jsx_fragment")
}

func isFragment(n *N) bool {
	return n.Kind == "jsx_fragment" || (n.Kind == "jsx_element" && n.F("open_tag") != nil && n.F("open_tag").F("name") == nil)
}

func (S *Source) jsxTag(n *N) string {
	n = unwrap(n)
	if n == nil {
		return ""
	}
	switch {
	case isFragment(n):
		return ">"
	case n.Kind == "jsx_element":
		return S.T(n.F("open_tag").F("name"))
	case n.Kind == "jsx_self_closing_element":
		return S.T(n.F("name"))
	}
	return ""
}

func hasJsxIn(n *N) bool {
	if isJsx(n) {
		return true
	}
	for _, k := range n.Kids {
		if hasJsxIn(k) {
			return true
		}
	}
	return false
}

// shortText shortens prose (JSX text) at a word boundary; code is never cut.
func shortText(t string, n int) string {
	t = js.OneLine(t)
	if js.Len(t) <= n {
		return t
	}
	c := js.Slice(t, 0, n)
	cut := -1
	if b := strings.LastIndex(c, " "); b >= 0 {
		cut = js.Len(c[:b])
	}
	return js.Slice(c, 0, max(cut, n/2)) + " …"
}

// jsxChild is one child of an element: an element, an expression, or a run of text (start and end as the
// TypeScript compiler's JsxText: from the end of the previous child to the start of the next).
type jsxChild struct {
	n          *N
	text       bool
	start, end int
}

func (S *Source) jsxChildren(el *N) []jsxChild {
	var kids []*N
	for _, k := range el.Kids {
		if k.Field == "open_tag" || k.Field == "close_tag" || !k.Named {
			continue
		}
		if k.Kind == "jsx_opening_element" || k.Kind == "jsx_closing_element" || k.Kind == "comment" {
			continue
		}
		kids = append(kids, k)
	}
	prevEnd := el.Start
	if o := el.F("open_tag"); o != nil {
		prevEnd = o.End
	}
	var out []jsxChild
	for i := 0; i < len(kids); i++ {
		k := kids[i]
		if k.Kind == "jsx_text" || k.Kind == "html_character_reference" {
			j := i
			for j+1 < len(kids) && (kids[j+1].Kind == "jsx_text" || kids[j+1].Kind == "html_character_reference") {
				j++
			}
			end := el.End
			if j+1 < len(kids) {
				end = kids[j+1].Start
			} else if c := el.F("close_tag"); c != nil {
				end = c.Start
			}
			if js.Trim(S.Src[prevEnd:end]) != "" {
				out = append(out, jsxChild{n: k, text: true, start: prevEnd, end: end})
			}
			prevEnd = end
			i = j
			continue
		}
		out = append(out, jsxChild{n: k})
		prevEnd = k.End
	}
	return out
}

func (S *Source) jsxExpr(c *N) *N {
	for _, k := range c.NK() {
		return k
	}
	return nil
}

var reClassKey = regexp.MustCompile(`^(className|key)\b`)

func (S *Source) tagLine(n *N, ctx lang.Ctx) string {
	opening := n
	if n.Kind == "jsx_element" {
		opening = n.F("open_tag")
	}
	value := func(a *N) string {
		nk := a.NK()
		name := S.T(nk[0])
		if len(nk) < 2 {
			return name
		}
		init := nk[1]
		if init.Kind == "string" {
			v := S.Src[init.Start+1 : init.End-1]
			if js.Len(v) <= 20 {
				return name + `="` + v + `"`
			}
			return name
		}
		if init.Kind != "jsx_expression" {
			return name
		}
		ex := S.jsxExpr(init)
		if ex == nil {
			return name
		}
		t := js.OneLine(S.T(ex))
		if js.Len(t) <= 24 && t != name {
			return name + "={" + t + "}"
		}
		// a long value: name every changed identifier in it, so a change there shows on the line
		var ch []string
		if ctx != nil {
			ch = ctx.ChangedTokens(S.StartLine(ex), S.EndLine(ex))
			if len(ch) > 4 {
				ch = ch[:4]
			}
		}
		if len(ch) > 0 {
			return name + "={uses " + strings.Join(ch, ", ") + "}"
		}
		return name
	}
	var props []string
	for _, a := range opening.Fs("attribute") {
		var p string
		if a.Kind == "jsx_expression" {
			sp := S.jsxExpr(a)
			if sp != nil && sp.Kind == "spread_element" {
				sp = sp.First()
			}
			if sp == nil {
				continue
			}
			p = "..." + js.OneLine(S.T(sp))
		} else {
			p = value(a)
		}
		if !reClassKey.MatchString(p) {
			props = append(props, p)
		}
	}
	shown := props
	if len(shown) > 4 {
		shown = shown[:4]
	}
	s := strings.Join(shown, " ")
	if len(props) > 4 {
		s += " …"
	}
	if s != "" {
		s = " " + s
	}
	return "<" + S.T(opening.F("name")) + s + ">"
}

// mapOf is the JSX callback of a .map(), if e is one: item name, list, returned JSX.
func (S *Source) mapOf(e *N) (string, string, *N, bool) {
	e = unwrap(e)
	if e == nil || e.Kind != "call_expression" {
		return "", "", nil, false
	}
	f := e.F("function")
	if f == nil || f.Kind != "member_expression" || S.T(f.F("property")) != "map" {
		return "", "", nil, false
	}
	args := e.F("arguments").NK()
	if len(args) == 0 || !(args[0].Kind == "arrow_function" || args[0].Kind == "function_expression" || args[0].Kind == "function") {
		return "", "", nil, false
	}
	cb := args[0]
	b := body(cb)
	if isBlock(b) {
		var r *N
		for _, x := range b.NK() {
			if isRet(x) {
				r = x
				break
			}
		}
		b = nil
		if r != nil {
			b = retExpr(r)
		}
	}
	if !isJsx(b) {
		return "", "", nil, false
	}
	item := "item"
	if ps := S.params(cb); len(ps) > 0 && ps[0] != nil {
		item = S.T(ps[0])
	}
	return js.OneLine(item), js.OneLine(S.T(f.F("object"))), b, true
}

func (S *Source) jsxSlots(node *N, depth int, add func(*lang.Slot), ctx lang.Ctx) {
	node = unwrap(node)
	fixed := func(n *N, text string, d int) {
		add(&lang.Slot{Kind: "jsx", Depth: d, S: S.StartLine(n), E: S.EndLine(n), Code: S.T(n), Text: text})
	}
	var expr func(e *N, d int)
	var child func(c jsxChild, d int)
	expr = func(e *N, d int) {
		e = unwrap(e)
		if e == nil {
			return
		}
		if isJsx(e) {
			S.jsxSlots(e, d, add, ctx)
			return
		}
		if e.Kind == "binary_expression" && e.F("operator") != nil && S.T(e.F("operator")) == "&&" && isJsx(e.F("right")) {
			l := e.F("left")
			add(&lang.Slot{Kind: "jsx", Depth: d, S: S.StartLine(e), E: S.Line(l.End), Code: S.T(l), Text: "if " + js.OneLine(S.T(l)) + ":"})
			S.jsxSlots(e.F("right"), d+1, add, ctx)
			return
		}
		if e.Kind == "ternary_expression" && (isJsx(e.F("consequence")) || isJsx(e.F("alternative"))) {
			c := e.F("condition")
			add(&lang.Slot{Kind: "jsx", Depth: d, S: S.StartLine(e), E: S.Line(c.End), Code: S.T(c), Text: "if " + js.OneLine(S.T(c)) + ":"})
			expr(e.F("consequence"), d+1)
			wf := e.F("alternative")
			add(&lang.Slot{Kind: "jsx", Depth: d, S: S.LineOf(wf), E: S.LineOf(wf), Code: "else", Text: "else:"})
			expr(wf, d+1)
			return
		}
		if item, lst, b, ok := S.mapOf(e); ok {
			add(&lang.Slot{Kind: "jsx", Depth: d, S: S.StartLine(e), E: S.LineOf(e), Code: strings.Split(S.T(e), "=>")[0], Text: "for each " + item + " in " + lst + ":"})
			S.jsxSlots(b, d+1, add, ctx)
			return
		}
		fixed(e, "{"+js.OneLine(S.T(e))+"}", d)
	}
	child = func(c jsxChild, d int) {
		if c.text {
			t := S.Src[c.start:c.end]
			if js.Trim(t) != "" {
				p := c.start + js.FirstNonSpaceByte(t)
				add(&lang.Slot{Kind: "jsx", Depth: d, S: S.Line(p), E: S.Line(c.end), Code: t, Text: `"` + shortText(t, 50) + `"`})
			}
			return
		}
		if c.n.Kind == "jsx_expression" {
			if x := S.jsxExpr(c.n); x != nil {
				expr(x, d)
			}
			return
		}
		S.jsxSlots(c.n, d, add, ctx)
	}
	if isFragment(node) {
		for _, c := range S.jsxChildren(node) {
			child(c, depth)
		}
		return
	}
	if node.Kind == "jsx_self_closing_element" {
		fixed(node, S.tagLine(node, ctx), depth)
		return
	}
	if node.Kind != "jsx_element" {
		fixed(node, "{"+js.OneLine(S.T(node))+"}", depth)
		return
	}
	kids := S.jsxChildren(node)
	onlyText := true
	for _, c := range kids {
		if c.text {
			continue
		}
		if c.n.Kind == "jsx_expression" {
			if x := S.jsxExpr(c.n); x != nil && !hasJsxIn(x) {
				continue
			}
		}
		onlyText = false
	}
	if onlyText {
		var inner []string
		for _, c := range kids {
			if c.text {
				inner = append(inner, `"`+shortText(S.Src[c.start:c.end], 40)+`"`)
			} else {
				inner = append(inner, "{"+js.OneLine(S.T(S.jsxExpr(c.n)))+"}")
			}
		}
		t := S.tagLine(node, ctx)
		if len(inner) > 0 && strings.Join(inner, " ") != "" {
			t += " " + strings.Join(inner, " ")
		}
		fixed(node, t, depth)
		return
	}
	o := node.F("open_tag")
	add(&lang.Slot{Kind: "jsx", Depth: depth, S: S.StartLine(node), E: S.EndLine(o), Code: S.T(o), Text: S.tagLine(node, ctx)})
	for _, c := range kids {
		child(c, depth+1)
	}
}
