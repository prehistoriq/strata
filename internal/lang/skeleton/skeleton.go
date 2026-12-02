// Package skeleton cuts a function's statements into slots, the lines of level 3: runs of plain statements, guards,
// branches, loops, tries, exits, and the function bodies inside a statement. A language says what its nodes are
// (Grammar); the cutting is the same for every language.
package skeleton

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/tree"
)

// N is a syntax node.
type N = tree.N

// Kind is what a statement is to the skeleton.
type Kind int

const (
	Plain  Kind = iota // joins a run
	If                 // a condition with its branches
	Loop               // a head and a body
	Try                // a body and its clauses
	Return             // leaves the function, with a value or without
	Throw              // leaves it with an error
	Jump               // break, continue
	Block              // statements of its own, with no head
	Alone              // a run of its own: control flow the skeleton does not cut (a switch)
)

// Clause is a part of a Try after its body ("catch", "finally").
type Clause struct {
	Kind  string // the slot's kind
	Line  int
	End   int    // the last line of its head, when it is not Line
	Text  string // the line ("except KeyError:"); "" is the kind
	Stmts []*N
}

// Grammar is what the skeleton asks of a language.
type Grammar interface {
	// Unwrap is the statement inside a wrapper that is no step of its own (a label), or n.
	Unwrap(n *N) *N
	Kind(n *N) Kind
	// If is an If's condition and branches; the else branch may be another If, or nil. The head ends on the line where
	// then starts, so then must start on the head's last line ("{"), not on its first statement's line.
	If(n *N) (cond, then, els *N)
	// Body is a Loop's body; it starts on the head's last line, like If's then.
	Body(n *N) *N
	// Try is a Try's body and its clauses, in order.
	Try(n *N) (body []*N, clauses []Clause)
	// Stmts is a block's statements, or n alone when it is no block.
	Stmts(n *N) []*N
	// Value is what a Return or Throw leaves with, or nil.
	Value(n *N) *N
	// NoStep reports a statement that does nothing by itself ("let x: T"): it has a slot only when it changed.
	NoStep(n *N) bool
	// FnBody is the block of a function node inside a statement; nil when n is no function, or has no block.
	FnBody(n *N) *N
	// FnName names such a function, with its parameters.
	FnName(n *N) string
	// ExitValue is a returned value short enough for a guard's line, or "".
	ExitValue(v *N) string
	// FoldsNested reports that an If whose branch holds only an If that leaves is one guard line, with the outer
	// condition only. A language whose conditions do work ("if err := save(x); err != nil") must not.
	FoldsNested() bool
	// Own reports a statement the language cuts itself, whatever its kind, and OwnSlots cuts it (a return of JSX).
	Own(n *N) bool
	OwnSlots(c *Cutter, n *N, depth int)
}

// MaxRun is the most plain statements one level 3 line holds. 1 is a level below level 3: one line per statement.
var MaxRun = 4

// MaxShort is the longest returned value a line shows as it is.
const MaxShort = 24

// MaxLong is the longest returned value a line shows when the other version's line shows its value.
const MaxLong = 48

var (
	reTrailBrace = regexp.MustCompile(`\{\s*$`)
	reLeadClose  = regexp.MustCompile(`^\s*\}`)
	reHasWord    = regexp.MustCompile(`[\w$]`)
	reLeadJunk   = regexp.MustCompile(`^[\s,)]+`)
)

// Cutter cuts one function.
type Cutter struct {
	Slots []*lang.Slot
	Ctx   lang.Ctx // may be nil

	src         *tree.Source
	lex         *lang.Lexicon
	g           Grammar
	pendingDecl int // first line of skipped NoStep statements, owned by the next slot
}

// New is a cutter for a function of a file.
func New(src *tree.Source, lex *lang.Lexicon, g Grammar, ctx lang.Ctx) *Cutter {
	return &Cutter{src: src, lex: lex, g: g, Ctx: ctx, pendingDecl: -1}
}

// Add appends a slot.
func (c *Cutter) Add(o *lang.Slot) {
	if c.pendingDecl >= 0 {
		o.S = min(o.S, c.pendingDecl)
		c.pendingDecl = -1
	}
	o.ID = "s" + strconv.Itoa(len(c.Slots))
	c.Slots = append(c.Slots, o)
}

func (c *Cutter) changed(st *N) bool {
	if c.Ctx == nil {
		return false
	}
	for n := c.src.StartLine(st); n <= c.src.EndLine(st); n++ {
		if c.Ctx.Changed(n) {
			return true
		}
	}
	return false
}

// header is the lines of a statement's head: to the line its block starts on.
func (c *Cutter) header(st, block *N) (int, int) {
	s := c.src.StartLine(st)
	return s, max(s, c.src.LineOf(block))
}

// edge reports a change of either version that starts or ends between two statements.
func (c *Cutter) edge(last, st *N) bool {
	if c.Ctx == nil {
		return false
	}
	for n := c.src.EndLine(last) + 1; n <= c.src.LineOf(st); n++ {
		if c.Ctx.Edge(n) {
			return true
		}
	}
	return false
}

// run adds a run of plain statements: split at blank lines and where a change of either version starts or ends (so
// both versions are split at the same places), at most MaxRun statements per line.
func (c *Cutter) run(run []*N, depth int) {
	S := c.src
	var part []*N
	out := func() {
		if len(part) == 0 {
			return
		}
		s, e := S.StartLine(part[0]), S.EndLine(part[len(part)-1])
		c.Add(&lang.Slot{Kind: "run", Depth: depth, S: s, E: e, Code: S.Text(s, e), Key: S.Tokens(s, e)})
		part = nil
	}
	for _, st := range run {
		if len(part) > 0 {
			last := part[len(part)-1]
			if S.StartLine(st)-S.EndLine(last) > 1 || len(part) >= MaxRun || c.changed(st) != c.changed(last) || c.edge(last, st) {
				out()
			}
		}
		part = append(part, st)
	}
	out()
}

// Walk cuts statements into slots.
func (c *Cutter) Walk(stmts []*N, depth int) {
	S, g := c.src, c.g
	var run []*N
	flush := func() {
		c.run(run, depth)
		run = nil
	}
	for _, st := range stmts {
		st = g.Unwrap(st)
		if g.NoStep(st) && !c.changed(st) {
			// not a step, unless it changed: then it is a line of its own, so its name can show
			flush()
			if c.pendingDecl < 0 {
				c.pendingDecl = S.StartLine(st)
			}
			continue
		}
		kind, own := g.Kind(st), g.Own(st)
		if !(kind == If || kind == Loop || kind == Try || own) {
			if fns := c.Nested(st); len(fns) > 0 {
				flush()
				c.host(st, fns, depth)
				continue
			}
		}
		switch {
		case own:
			flush()
			g.OwnSlots(c, st, depth)
			continue
		case kind == Plain:
			run = append(run, st)
			continue
		case kind == Alone:
			flush()
			run = append(run, st)
			flush()
			continue
		}
		flush()
		switch {
		case kind == If:
			c.branches(st, depth)
		case kind == Loop:
			b := g.Body(st)
			s, e := c.header(st, b)
			head := js.Trim(reTrailBrace.ReplaceAllString(S.Text(s, e), ""))
			c.Add(&lang.Slot{Kind: "loop", Depth: depth, S: s, E: e, Code: head})
			c.Walk(g.Stmts(b), depth+1)
		case kind == Try:
			body, clauses := g.Try(st)
			c.Add(&lang.Slot{Kind: "try", Depth: depth, S: S.StartLine(st), E: S.StartLine(st), Code: "try", Text: "try:"})
			c.Walk(body, depth+1)
			for _, x := range clauses {
				c.Add(&lang.Slot{Kind: x.Kind, Depth: depth, S: x.Line, E: max(x.Line, x.End), Code: x.Kind, Text: cmp.Or(x.Text, x.Kind+":")})
				c.Walk(x.Stmts, depth+1)
			}
		case kind == Throw || kind == Return:
			name := "return"
			if kind == Throw {
				name = "throw"
			}
			s, e := S.StartLine(st), S.EndLine(st)
			sl := &lang.Slot{Kind: name, Depth: depth, S: s, E: e, Code: S.Text(s, e), Key: S.Tokens(s, e)}
			if kind == Return {
				if v := g.Value(st); v == nil {
					sl.Text = "return"
				} else if t := js.Collapse(S.Bare(v)); js.Len(t) <= MaxShort {
					sl.Text = "return " + t
				} else {
					sl.Hides = true
					if js.Len(t) <= MaxLong {
						sl.Long = "return " + t
					}
				}
			}
			c.Add(sl)
		case kind == Jump:
			c.Add(&lang.Slot{Kind: "jump", Depth: depth, S: S.StartLine(st), E: S.EndLine(st), Code: S.T(st), Text: js.Short(c.jump(st), 60)})
		case kind == Block:
			c.Walk(g.Stmts(st), depth)
		}
	}
	flush()
}

// branches adds an If: one guard line when all it does is leave, else its branches.
func (c *Cutter) branches(st *N, depth int) {
	S, g := c.src, c.g
	cond, then, els := g.If(st)
	if els == nil && c.exitOnly(then) {
		var ex, long, bare orderedSet
		hides, tooLong := c.exits(then, &ex, &long, &bare)
		sl := &lang.Slot{Kind: "guard", Depth: depth, S: S.StartLine(st), E: S.EndLine(st), Code: S.T(cond), Exit: strings.Join(ex.xs, " / "),
			Hides: hides, Bare: strings.Join(bare.xs, " / ")}
		if !tooLong {
			sl.Long = strings.Join(long.xs, " / ")
		}
		c.Add(sl)
		return
	}
	for cur, kind := st, "if"; cur != nil; kind = "elseif" {
		cond, then, els := g.If(cur)
		s, e := c.header(cur, then)
		c.Add(&lang.Slot{Kind: kind, Depth: depth, S: s, E: e, Code: S.T(cond), Cond: S.T(cond)})
		c.Walk(g.Stmts(then), depth+1)
		if els != nil && g.Kind(els) == If {
			cur = els
			continue
		}
		if els != nil {
			c.Add(&lang.Slot{Kind: "else", Depth: depth, S: S.LineOf(els), E: S.LineOf(els), Code: "else", Text: "else:"})
			c.Walk(g.Stmts(els), depth+1)
		}
		cur = nil
	}
}

// exitOnly reports a branch that does nothing but leave.
func (c *Cutter) exitOnly(n *N) bool {
	switch c.g.Kind(n) {
	case Block:
		st := c.g.Stmts(n)
		for _, x := range st {
			if !c.exitOnly(x) {
				return false
			}
		}
		return len(st) > 0
	case Return, Throw, Jump:
		return true
	case If:
		if !c.g.FoldsNested() {
			return false
		}
		_, then, els := c.g.If(n)
		return els == nil && c.exitOnly(then)
	}
	return false
}

type orderedSet struct {
	xs   []string
	seen map[string]bool
}

func (o *orderedSet) add(x string) {
	if o.seen == nil {
		o.seen = map[string]bool{}
	}
	if !o.seen[x] {
		o.seen[x] = true
		o.xs = append(o.xs, x)
	}
}

// jump is a break, continue or goto on one line, with its label and value.
func (c *Cutter) jump(st *N) string {
	return js.Collapse(strings.TrimSpace(strings.TrimSuffix(c.src.Bare(st), ";")))
}

// reJump is a jump with its label, then a value (Rust's break 'outer value).
var reJump = regexp.MustCompile(`^(break\s+'\w+|(?:break|continue|goto)\s+'?[\w$]+$|\w+)(.*)$`)

// jumpParts is a jump with its label ("break 'outer", "goto fail"), and its value.
func jumpParts(t string) (to, value string) {
	if m := reJump.FindStringSubmatch(t); m != nil {
		return m[1], strings.TrimSpace(m[2])
	}
	return t, ""
}

// exits lists how a branch leaves ("throw", "return x"): as a guard's line says it, with the values it hides in full, and
// without values. hides: the line leaves a value out; tooLong: one that does not fit in full either.
func (c *Cutter) exits(n *N, out, long, bare *orderedSet) (hides, tooLong bool) {
	all := func(x string) {
		out.add(x)
		long.add(x)
		bare.add(x)
	}
	for _, x := range c.g.Stmts(n) {
		switch c.g.Kind(x) {
		case Throw:
			all("throw")
		case Return:
			v := c.g.Value(x)
			if v == nil {
				all("return")
				continue
			}
			bare.add("return")
			if t := c.g.ExitValue(v); t != "" {
				out.add("return " + t)
				long.add("return " + t)
				continue
			}
			hides = true
			out.add("return")
			t := js.Collapse(c.src.Bare(v))
			tooLong = tooLong || js.Len(t) > MaxLong
			long.add("return " + t)
		case Jump:
			t := c.jump(x)
			to, value := jumpParts(t)
			bare.add(to)
			long.add(t)
			if value == "" || js.Len(t) <= MaxShort {
				out.add(t)
				continue
			}
			out.add(to)
			hides, tooLong = true, tooLong || js.Len(value) > MaxLong
		case If:
			_, then, _ := c.g.If(x)
			h, l := c.exits(then, out, long, bare)
			hides, tooLong = hides || h, tooLong || l
		}
	}
	return hides, tooLong
}

// Nested is the outermost function bodies inside a statement that are opened, not folded: those of 4+ lines, and
// those of 2+ lines that the other version opens.
func (c *Cutter) Nested(st *N) []*N {
	var out []*N
	var visit func(n *N)
	visit = func(n *N) {
		if b := c.g.FnBody(n); b != nil {
			lines := c.src.EndLine(b) - c.src.LineOf(b)
			if lines >= 4 || lines > 0 && c.Ctx != nil && c.Ctx.Opened(c.src.LineOf(n)) {
				out = append(out, n)
			}
			return
		}
		for _, k := range n.Kids {
			visit(k)
		}
	}
	for _, k := range st.Kids {
		visit(k)
	}
	return out
}

// host adds a statement that holds function bodies: one line for the statement, then each body opened below it.
func (c *Cutter) host(st *N, fns []*N, depth int) {
	S, g := c.src, c.g
	s0 := S.StartLine(st)
	e0 := max(s0, S.LineOf(g.FnBody(fns[0])))
	code := S.T(st)
	for k := len(fns) - 1; k >= 0; k-- {
		b := g.FnBody(fns[k])
		a, z := b.Start-st.Start, b.End-st.Start
		code = code[:a] + "{ … }" + code[z:]
	}
	single := len(fns) == 1
	var opens []int
	for _, fn := range fns {
		opens = append(opens, S.LineOf(fn))
	}
	c.Add(&lang.Slot{Kind: "host", Depth: depth, S: s0, E: e0, Code: code, Single: single, Opens: opens, Returns: g.Kind(st) == Return})
	for k, fn := range fns {
		b := g.FnBody(fn)
		d := depth + 1
		if !single {
			d = depth + 2
			l, name := S.LineOf(fn), g.FnName(fn)
			c.Add(&lang.Slot{Kind: "fnhead", Depth: depth + 1, S: l, E: max(l, S.LineOf(b)), Code: name, Text: name + ":"})
		}
		c.Walk(g.Stmts(b), d)
		// code after this body (more arguments, an effect's dependency list): its own line, from the code
		from, to := S.EndLine(b), S.EndLine(st)
		if k+1 < len(fns) {
			to = S.LineOf(fns[k+1]) - 1
		}
		tail := reLeadClose.ReplaceAllString(S.Text(from, to), "")
		if plain := c.lex.LineComments(tail); reHasWord.MatchString(plain) {
			t := js.OneLine(reLeadJunk.ReplaceAllString(plain, ""))
			sl := &lang.Slot{Kind: "tail", Depth: depth, S: from, E: to, Code: tail}
			if js.Len(t) <= 60 {
				sl.Text = "… " + t
			}
			c.Add(sl)
		}
	}
}
