package output

import (
	"fmt"
	"strconv"

	"github.com/prehistoriq/strata/internal/app"
	"github.com/prehistoriq/strata/internal/diff"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/store"
	"github.com/prehistoriq/strata/internal/upper"
)

// Build is one build: show, build and pr write it.
type Build struct {
	Head
	Build     BuildInfo   `json:"build"`
	Change    Change      `json:"change"`
	LeftOut   LeftOut     `json:"leftOut"`
	Upper     *UpperInfo  `json:"upper"`  // the summary above level 1; null when the build has none (--no-upper)
	Intent    *Intent     `json:"intent"` // null when the build has no summary above level 1
	Functions []*Function `json:"functions"`
}

// BuildInfo is how a build was made.
type BuildInfo struct {
	Commit      string   `json:"commit"`
	Parent      string   `json:"parent,omitempty"` // the build it was rebuilt on
	Ref         string   `json:"ref"`
	Created     string   `json:"created"`
	Engine      string   `json:"engine"`
	Binary      string   `json:"binary,omitempty"`
	Model       string   `json:"model"`
	Models      []string `json:"models,omitempty"` // the models whose text may be in the build, when not only model
	Prompts     string   `json:"prompts"`
	Rule3       string   `json:"rule3"`
	Cost        float64  `json:"cost"`                  // USD, all levels and the summary above level 1
	CostUnknown bool     `json:"costUnknown,omitempty"` // a call came without its price, so cost is too low
	Calls       int      `json:"calls"`
	Cached      int      `json:"cached"`
	Frozen      int      `json:"frozen"`
	Paths       []string `json:"paths,omitempty"` // a tree build of only these paths (init --path)
}

// UpperInfo is how the summary above level 1 was made.
type UpperInfo struct {
	Version string   `json:"version"`
	Prompts string   `json:"prompts"`
	Cost    float64  `json:"cost"`
	Calls   int      `json:"calls"`
	Cached  int      `json:"cached"`
	Kind    string   `json:"kind,omitempty"`  // "summary" (also when its call failed)
	Misses  []string `json:"misses"`          // the problems of the first answer, or "model: …" when the call failed
	Intro   string   `json:"intro,omitempty"` // one sentence on what the whole PR does
	// Summary is the one-call summary over level 1: its text without citations, and
	// for each line the level-1 entries (function id, entry index), head line ranges or sources it rests on
	Summary *upper.Summary `json:"summary,omitempty"`
}

// Intent is what the authors said they meant, only ever quoted from its source.
type Intent struct {
	PR      []Quote  `json:"pr"` // quotes about the whole change
	Sources []Source `json:"sources"`
}

// Quote is text copied from a source.
type Quote struct {
	Source string `json:"source"` // the source's id, in intent.sources
	Name   string `json:"name"`   // the source's name, as the text view shows it with the quote
	Text   string `json:"text"`
}

// Source is a place where authors state intent: PR title and description, commit messages, changed doc comments.
type Source struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Text     string `json:"text"`
	Function string `json:"function,omitempty"` // a doc comment's function id
}

// Function is one built function.
type Function struct {
	ID        string    `json:"id"` // F1, F2, …; citations refer to functions by it
	File      string    `json:"file"`
	BaseFile  string    `json:"baseFile,omitempty"` // the base path, when the file was renamed
	Name      string    `json:"name"`
	Status    string    `json:"status"` // changed, new, deleted
	MovedFrom string    `json:"movedFrom,omitempty"`
	Signature Signature `json:"signature"`
	Base      *Side     `json:"base"` // null for a new function
	Head      *Side     `json:"head"` // null for a deleted function
	Code      CodeDiff  `json:"code"`
	Levels    []Level   `json:"levels"` // 1, 2, 3
	Notes     Notes     `json:"notes"`
	Stats     Stats     `json:"stats"`
}

// Signature is the function's signature on each side ("" on a missing side).
type Signature struct {
	Base string `json:"base"`
	Head string `json:"head"`
}

// Side is one version of a function: its code and its lines at each level.
type Side struct {
	Start  int                `json:"start"` // the function's lines in the file, 1-based, inclusive
	End    int                `json:"end"`
	Code   Code               `json:"code"`
	Levels map[string][]*Line `json:"levels"` // "1", "2", "3"
}

// Code is a run of a file's lines.
type Code struct {
	Start int      `json:"start"` // the line number of lines[0]; it may be before the function's start (leading comments)
	Lines []string `json:"lines"`
}

// Line is one pseudocode line.
type Line struct {
	Text   string `json:"text"`
	Indent int    `json:"indent"`
	Start  int    `json:"start"` // the code lines under it, 1-based, inclusive
	End    int    `json:"end"`
	// the lines of the level below it, as indexes into that level's lines; absent at level 3 (its children are code)
	From *int `json:"from,omitempty"`
	To   *int `json:"to,omitempty"`

	Fixed     bool     `json:"fixed,omitempty"`     // copied from the other side or kept from an earlier build
	Named     bool     `json:"named,omitempty"`     // a repair appended names or operators
	Plain     bool     `json:"plain,omitempty"`     // a repair turned an invented name into plain words
	Aligned   bool     `json:"aligned,omitempty"`   // a name was added to match the other side's wording
	Fallback  bool     `json:"fallback,omitempty"`  // the level could not be compressed: the line below, copied
	Delta     []string `json:"delta,omitempty"`     // what changed under a line whose text did not
	DeltaCode string   `json:"deltaCode,omitempty"` // else the first changed code line, shortened
}

// CodeDiff is how the code changed: the zero-context diff of the file, and the line maps the level diff uses.
type CodeDiff struct {
	Added   []int  `json:"added"`   // head lines added or changed
	Deleted []int  `json:"deleted"` // base lines deleted or changed
	Hunks   []Hunk `json:"hunks"`
	// head line → base line, for unchanged lines; and for changed lines paired old/new within a hunk
	HeadToBase        map[string]int `json:"headToBase"`
	ChangedHeadToBase map[string]int `json:"changedHeadToBase"`
}

// Hunk is one hunk of the zero-context diff.
type Hunk struct {
	BaseStart int `json:"baseStart"`
	BaseCount int `json:"baseCount"`
	HeadStart int `json:"headStart"`
	HeadCount int `json:"headCount"`
}

// Level is the diff of one level: base and head lines paired and marked. A change's covers are indexes into the
// level-1 entries.
type Level struct {
	Level   int      `json:"level"`
	Entries []*Entry `json:"entries"`
}

// Entry is one entry of a level diff.
type Entry struct {
	// same, changed, new, removed, below (same text, code under it changed), regroup (same code, grouped differently)
	Op   string `json:"op"`
	Base []int  `json:"base"` // indexes into the side's lines at this level
	Head []int  `json:"head"`
	Rows []*Row `json:"rows,omitempty"` // a changed group (several lines sharing code), in display order
}

// Row is one row of a changed group.
type Row struct {
	Mark string `json:"mark"` // removed, added, context (its own code did not change), below (same text, code changed)
	Base *int   `json:"base,omitempty"`
	Head *int   `json:"head,omitempty"`
}

// Notes are what the build of a function had to fall back on.
type Notes struct {
	Fallbacks  []string `json:"fallbacks"`  // levels that could not be compressed
	RuleMisses []string `json:"ruleMisses"` // rules a level still failed after repair
	Aligned    []string `json:"aligned"`    // names added to match the other side's wording
}

// Stats of one function's build.
type Stats struct {
	AddedLines   int     `json:"addedLines"` // within the function
	DeletedLines int     `json:"deletedLines"`
	Calls        int     `json:"calls"`
	Cached       int     `json:"cached"`
	Frozen       int     `json:"frozen"`
	Cost         float64 `json:"cost"`
}

// BuildOf is the document of one build; fn, when set, keeps only the functions of that name.
func BuildOf(b *store.Build, fn string) (*Build, error) {
	m := b.Meta
	ref := app.PairRef(m.Base, m.Head)
	switch {
	case m.PR != nil:
		ref = app.PRRef(m.PR)
	case m.Base == app.EmptyTree:
		ref = app.TreeRef(m.Head)
	}
	d := &Build{
		Head: head(KindBuild),
		Build: BuildInfo{Commit: b.Commit, Parent: b.Parent, Ref: ref, Created: m.Created, Engine: m.Engine, Binary: m.Binary, Model: m.Model, Models: m.Models,
			Prompts: m.Prompts, Rule3: m.Rule3, Cost: round(m.Cost), CostUnknown: m.CostUnknown, Calls: m.Calls, Cached: m.Cached, Frozen: m.Frozen, Paths: m.Paths},
		Change:    changeOf(m.Base, m.Head, m.PR),
		LeftOut:   leftOut(m.Skipped, m.Outside, m.Unsupported),
		Functions: []*Function{},
	}
	u, err := upper.Read(b.Upper)
	if err != nil {
		return nil, fmt.Errorf("upper.json: %v", err)
	}
	byKey := map[string]*upper.Fn{}
	taken := map[string]bool{}
	var srcs []upper.Source
	if u != nil {
		srcs = u.Sources
		for _, f := range u.Fns {
			byKey[f.File+"\x00"+f.Fn] = f
			taken[f.ID] = true
		}
	}
	idOf := map[string]string{} // file NUL name → function id
	next := 1
	for _, ld := range b.Funcs {
		key := ld.File + "\x00" + ld.Fn
		uf := byKey[key]
		id := ""
		if uf != nil {
			id = uf.ID
		} else {
			for ; taken[id] || id == ""; next++ {
				id = "F" + strconv.Itoa(next)
			}
			taken[id] = true
		}
		idOf[key] = id
		if fn != "" && ld.Fn != fn {
			continue
		}
		d.Functions = append(d.Functions, function(id, ld))
	}
	if u == nil {
		return d, nil
	}
	d.Upper = &UpperInfo{Version: u.Version, Prompts: u.Prompts, Cost: round(u.Stats.Cost), Calls: u.Stats.Calls, Cached: u.Stats.Cached, Misses: nz(u.Misses), Intro: u.Intro, Kind: u.Kind, Summary: u.Summary}
	d.Intent = &Intent{PR: quotes(srcs, u.PR), Sources: []Source{}}
	for _, s := range u.Sources {
		d.Intent.Sources = append(d.Intent.Sources, Source{ID: s.ID, Name: s.Name, Text: s.Text, Function: idOf[s.Fn]})
	}
	return d, nil
}

func nz(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// quotes converts quotes. A quote names its source, and names can repeat (two comments added in one function), so
// the source is the one of that name whose text holds the quote.
func quotes(srcs []upper.Source, qs []upper.Quote) []Quote {
	out := []Quote{}
	for _, q := range qs {
		id := ""
		for _, s := range srcs {
			if s.Name != q.Src {
				continue
			}
			if upper.QuoteOK(q.Text, s.Text) {
				id = s.ID
				break
			}
			if id == "" {
				id = s.ID
			}
		}
		out = append(out, Quote{Source: id, Name: q.Src, Text: q.Text})
	}
	return out
}

func status(s string) string {
	if s == "" {
		return "changed"
	}
	return s
}

func function(id string, d *levels.Data) *Function {
	f := &Function{ID: id, File: d.File, BaseFile: d.BaseFile, Name: d.Fn, Status: status(d.Status), MovedFrom: d.MovedFrom,
		Notes: Notes{Fallbacks: nz(d.Fallbacks), RuleMisses: nz(d.RuleMisses), Aligned: nz(d.Aligned)}}
	if d.Base != nil {
		f.Signature.Base = d.Base.Sig
	}
	if d.Head != nil {
		f.Signature.Head = d.Head.Sig
	}
	base, head := d.Base, d.Head
	if base == nil {
		base = levels.Empty()
	}
	if head == nil {
		head = levels.Empty()
	}
	f.Base, f.Head = side(base), side(head)
	f.Code = CodeDiff{Added: ints(d.Added), Deleted: ints(d.Deleted), Hunks: []Hunk{}, HeadToBase: strMap(d.H2B), ChangedHeadToBase: strMap(d.P2B)}
	for _, h := range d.Hunks {
		f.Code.Hunks = append(f.Code.Hunks, Hunk{h.Os, h.Oc, h.Ns, h.Nc})
	}
	f.Stats = Stats{AddedLines: count(d.Added, head.S, head.E), DeletedLines: count(d.Deleted, base.S, base.E),
		Calls: d.Stats.Calls, Cached: d.Stats.Cached, Frozen: d.Stats.Frozen, Cost: round(d.Stats.Cost)}
	dd := *d
	dd.Base, dd.Head = base, head
	for k := 1; k <= 3; k++ {
		f.Levels = append(f.Levels, Level{Level: k, Entries: entries(diff.Diff(base.Levels[k], head.Levels[k], false, dd.Below(), diff.CorrFrom(&dd)), base.Levels[k], head.Levels[k])})
	}
	if base.E == 0 {
		f.Base = nil
	}
	if head.E == 0 {
		f.Head = nil
	}
	return f
}

func side(s *levels.Side) *Side {
	out := &Side{Start: s.S, End: s.E, Code: Code{Start: s.S, Lines: []string{}}, Levels: map[string][]*Line{}}
	// the code from the first level-3 line (leading comments included) to the end
	c0 := s.S
	for _, l := range s.Levels[3] {
		if l.S > 0 {
			c0 = min(c0, l.S)
		}
	}
	if c0 >= 1 && s.E >= c0 && s.E <= len(s.Code) {
		out.Code = Code{Start: c0, Lines: append([]string{}, s.Code[c0-1:s.E]...)}
	}
	for k := 1; k <= 3; k++ {
		ls := []*Line{}
		for _, l := range s.Levels[k] {
			x := &Line{Text: l.Text, Indent: l.Indent, Start: l.S, End: l.E, Fixed: l.Fixed, Named: l.Named, Plain: l.Plain, Aligned: l.Aligned,
				Fallback: l.Fallback, Delta: l.Delta, DeltaCode: l.DeltaCode}
			if k < 3 && l.From >= 0 {
				a, b := l.From, l.To
				x.From, x.To = &a, &b
			}
			ls = append(ls, x)
		}
		out.Levels[strconv.Itoa(k)] = ls
	}
	return out
}

var opName = map[diff.Op]string{diff.Same: "same", diff.Changed: "changed", diff.New: "new", diff.Removed: "removed", diff.Below: "below", diff.Regroup: "regroup"}

var rowName = map[string]string{"−": "removed", "+": "added", "≡": "context", "•": "below"}

func entries(es []*diff.Entry, bs, hs []*levels.Line) []*Entry {
	bi, hi := index(bs), index(hs)
	out := []*Entry{}
	for _, e := range es {
		x := &Entry{Op: opName[e.Op], Base: []int{}, Head: []int{}}
		for _, l := range e.BsOr() {
			x.Base = append(x.Base, bi[l])
		}
		for _, l := range e.HsOr() {
			x.Head = append(x.Head, hi[l])
		}
		if e.Op == diff.Changed && e.IsGroup() {
			for _, r := range diff.GroupRows(e) {
				row := &Row{Mark: rowName[r.Mark]}
				if r.B != nil {
					n := bi[r.B]
					row.Base = &n
				}
				if r.H != nil {
					n := hi[r.H]
					row.Head = &n
				}
				x.Rows = append(x.Rows, row)
			}
		}
		out = append(out, x)
	}
	return out
}

func index(ls []*levels.Line) map[*levels.Line]int {
	m := map[*levels.Line]int{}
	for i, l := range ls {
		m[l] = i
	}
	return m
}

func ints(s []int) []int {
	if s == nil {
		return []int{}
	}
	return s
}

func count(ns []int, s, e int) int {
	n := 0
	for _, x := range ns {
		if x >= s && x <= e {
			n++
		}
	}
	return n
}

func strMap(m levels.IntMap) map[string]int {
	out := map[string]int{}
	for k, v := range m {
		out[strconv.Itoa(k)] = v
	}
	return out
}
