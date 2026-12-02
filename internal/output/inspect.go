package output

import (
	"github.com/prehistoriq/strata/internal/engine"
	"github.com/prehistoriq/strata/internal/inspect"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/store"
)

// Parse is one parsed file: its functions cut into slots, and its names. `git strata parse` writes it.
type Parse struct {
	Head
	File      string      `json:"file"`
	Rev       string      `json:"rev,omitempty"` // the revision it was read at; absent for a file on disk
	Language  string      `json:"language"`      // typescript, tsx, javascript, … (new languages add values)
	Lines     int         `json:"lines"`
	Functions []*ParsedFn `json:"functions"`
	Names     NameList    `json:"names"`
}

// ParsedFn is one named function and its slots.
type ParsedFn struct {
	Name      string  `json:"name"` // f, Class.method, obj.method, default, describe("x").it("y")
	Owner     string  `json:"owner,omitempty"`
	Member    string  `json:"member,omitempty"`
	Start     int     `json:"start"` // its lines, leading comments included
	End       int     `json:"end"`
	Signature string  `json:"signature"`
	Slots     []*Slot `json:"slots"`
}

// Slot is one line of level 3 before any phrase: a run of statements, a condition, a loop head, a return, …
type Slot struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Depth     int    `json:"depth"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Code      string `json:"code,omitempty"`      // the code the model phrases
	Text      string `json:"text,omitempty"`      // a line the builder writes itself (the model writes none)
	Exit      string `json:"exit,omitempty"`      // a guard's exits ("throw", "return x")
	Condition string `json:"condition,omitempty"` // a condition's code
	Line      string `json:"line"`                // the slot as a level-3 line, with "…" where the phrase goes
}

// NameList is a file's bindings and the uses of names.
type NameList struct {
	Bindings []*Binding `json:"bindings"`
	Refs     []*Ref     `json:"refs"`
}

// Binding is one declared name and where it can be seen.
type Binding struct {
	ID          int    `json:"id"` // refs point at it by this id
	Name        string `json:"name"`
	Line        int    `json:"line"`
	Kind        string `json:"kind"` // param, const, let, var, function, class, import, catch, type, interface, enum
	Scope       Range  `json:"scope"`
	Function    *Range `json:"function"` // the function it is declared in; null at file level
	IsFunction  bool   `json:"isFunction"`
	Module      string `json:"module,omitempty"` // an import's module
	Text        string `json:"text,omitempty"`
	Declaration Range  `json:"declaration"`
}

// Ref is one use of a name.
type Ref struct {
	Name    string `json:"name"`
	Line    int    `json:"line"`
	Binding *int   `json:"binding"` // the binding's id; null for a global or a builtin
	Write   bool   `json:"write"`
	Call    bool   `json:"call"`
	Member  bool   `json:"member"`         // a property called on a value: name is the property
	Object  *int   `json:"object"`         // for a member call on a plain name: that name's binding id
	Text    string `json:"text,omitempty"` // for a write: the assignment
}

// Range is a run of lines, 1-based, inclusive.
type Range struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// ParseOf is the document of parse; rev is "" for a file on disk.
func ParseOf(p *inspect.Parsed, rev string) *Parse {
	d := &Parse{Head: head(KindParse), File: p.Path, Rev: rev, Language: p.Language, Lines: p.Lines, Functions: []*ParsedFn{},
		Names: NameList{Bindings: []*Binding{}, Refs: []*Ref{}}}
	for _, f := range p.Functions {
		x := &ParsedFn{Name: f.Fn.Name, Owner: f.Fn.Owner, Member: f.Fn.Member, Start: f.Fn.S, End: f.Fn.E, Signature: f.Sig, Slots: []*Slot{}}
		for _, s := range f.Slots {
			x.Slots = append(x.Slots, &Slot{ID: s.ID, Kind: s.Kind, Depth: s.Depth, Start: s.S, End: s.E, Code: s.Code, Text: s.Text,
				Exit: s.Exit, Condition: s.Cond, Line: lang.Render(s)})
		}
		d.Functions = append(d.Functions, x)
	}
	if p.Names == nil {
		return d
	}
	// under --fn, a binding is kept when it is declared in the functions or a kept use points at it (an import, a
	// module constant), so every id in refs names a listed binding
	used := map[int]bool{}
	for _, r := range p.Names.Refs {
		if p.In(r.Line) {
			used[r.Decl] = true
			if r.Member {
				used[r.Obj] = true
			}
		}
	}
	for i, b := range p.Names.Bindings {
		if !p.In(b.Line) && !used[i] {
			continue
		}
		x := &Binding{ID: i, Name: b.Name, Line: b.Line, Kind: b.Kind, Scope: Range{b.S, b.E}, IsFunction: b.Func, Module: b.Module,
			Text: b.Text, Declaration: Range{b.DS, b.DE}}
		if b.FnS > 0 {
			x.Function = &Range{b.FnS, b.FnE}
		}
		d.Names.Bindings = append(d.Names.Bindings, x)
	}
	for _, r := range p.Names.Refs {
		if !p.In(r.Line) {
			continue
		}
		x := &Ref{Name: r.Name, Line: r.Line, Write: r.Write, Call: r.Call, Member: r.Member, Text: r.Text}
		if r.Decl >= 0 {
			n := r.Decl
			x.Binding = &n
		}
		if r.Member && r.Obj >= 0 {
			n := r.Obj
			x.Object = &n
		}
		d.Names.Refs = append(d.Names.Refs, x)
	}
	return d
}

// DiffDoc is what a pair changed, per function: `git strata diff` writes it.
type DiffDoc struct {
	Head
	Change      Change       `json:"change"`
	Functions   []*ChangedFn `json:"functions"`
	Outside     []FileLines  `json:"outside"`     // changed lines outside any function, per file
	Unsupported []FileLines  `json:"unsupported"` // changed files in languages the tool does not read
}

// ChangedFn is one changed function: where it is on each side and how its code changed.
type ChangedFn struct {
	File         string    `json:"file"`
	BaseFile     string    `json:"baseFile,omitempty"`
	Name         string    `json:"name"`
	Status       string    `json:"status"` // changed, new, deleted
	MovedFrom    string    `json:"movedFrom,omitempty"`
	ChangedLines int       `json:"changedLines"`
	Base         *Place    `json:"base"` // null for a new function
	Head         *Place    `json:"head"` // null for a deleted function
	Code         CodeDiff  `json:"code"`
	Spans        SpanSides `json:"spans"`
}

// Place is where a function is on one side.
type Place struct {
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Signature string `json:"signature"`
}

// SpanSides are the changed spans of each side.
type SpanSides struct {
	Base []*Span `json:"base"`
	Head []*Span `json:"head"`
}

// Span is one run of tokens that differ between an old statement and its new version.
type Span struct {
	Line   int      `json:"line"` // on its side
	Last   int      `json:"last"` // the statement's last line
	Tokens []string `json:"tokens"`
	Need   []string `json:"need"` // the tokens a pseudocode line over it must show
}

// DiffOf is the document of diff.
func DiffOf(x *inspect.Diff, pr *store.PRRef) *DiffDoc {
	d := &DiffDoc{Head: head(KindDiff), Change: changeOf(x.Base, x.Head, pr), Functions: []*ChangedFn{}, Outside: []FileLines{}, Unsupported: []FileLines{}}
	for _, o := range x.Outside {
		d.Outside = append(d.Outside, FileLines{o.File, o.Lines})
	}
	for _, u := range x.Unsupported {
		d.Unsupported = append(d.Unsupported, FileLines{u.File, u.Lines})
	}
	for _, f := range x.Functions {
		c := &ChangedFn{File: f.File, BaseFile: f.BaseFile, Name: f.Name, Status: f.Status, MovedFrom: f.MovedFrom, ChangedLines: f.Changed,
			Code:  CodeDiff{Added: ints(f.Added), Deleted: ints(f.Deleted), Hunks: []Hunk{}, HeadToBase: strMap(f.H2B), ChangedHeadToBase: strMap(f.P2B)},
			Spans: SpanSides{Base: spans(f.Spans.Base), Head: spans(f.Spans.Head)}}
		for _, h := range f.Hunks {
			c.Code.Hunks = append(c.Code.Hunks, Hunk{h.Os, h.Oc, h.Ns, h.Nc})
		}
		if f.Base != nil {
			c.Base = &Place{f.Base.S, f.Base.E, f.BaseSig}
		}
		if f.Head != nil {
			c.Head = &Place{f.Head.S, f.Head.E, f.HeadSig}
		}
		d.Functions = append(d.Functions, c)
	}
	return d
}

func spans(ss []engine.Span) []*Span {
	out := []*Span{}
	for _, s := range ss {
		out = append(out, &Span{Line: s.N, Last: s.Last, Tokens: nz(s.Toks), Need: nz(s.Need)})
	}
	return out
}
