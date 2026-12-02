// Package inspect runs the first steps of a build on their own, without the model: parsing a file into functions,
// slots and names (Parse), and finding the changed functions of a pair with their line maps and changed spans
// (Diff). Tools use them through `git strata parse` and `git strata diff`.
package inspect

import (
	"fmt"
	"sort"

	"github.com/prehistoriq/strata/internal/discover"
	"github.com/prehistoriq/strata/internal/engine"
	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/langs"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/store"
)

// Function is one named function of a parsed file and its slots (the lines of level 3, before any phrase).
type Function struct {
	Fn    *lang.Fn
	Sig   string
	Slots []*lang.Slot
}

// Parsed is one parsed file.
type Parsed struct {
	Path      string
	Language  string
	Lines     int
	Functions []Function
	Names     *lang.Names
	// the lines the functions cover when only some were asked for (names outside them are left out); nil for all
	Only [][2]int
}

// Parse parses src as path. With names, only those functions are kept, and only the names within them.
func Parse(path, src string, names []string) (*Parsed, error) {
	lng := langs.For(path)
	if lng == nil {
		return nil, fmt.Errorf("%s: not a supported language (%s are)", path, langs.Names)
	}
	f, err := lng.Parse(path, src)
	if err != nil {
		return nil, err
	}
	p := &Parsed{Path: path, Language: lng.ID(path), Lines: len(f.Lines()), Names: f.Names()}
	var fns []*lang.Fn
	if len(names) == 0 {
		fns = f.Funcs()
	} else {
		for _, n := range names {
			fn := f.Find(n)
			if fn == nil {
				return nil, fmt.Errorf("%s: no function %q", path, n)
			}
			fns = append(fns, fn)
			p.Only = append(p.Only, [2]int{fn.S, fn.E})
		}
	}
	for _, fn := range fns {
		slots := f.Skeleton(fn, nil)
		// a short plain statement is written by the build itself, as in the engine
		for _, sl := range slots {
			if sl.Text == "" {
				if ph := f.Lexicon().SimplePhrase(sl); ph != "" {
					sl.Phrase, sl.HasPhrase = ph, true
					sl.Text = lang.Render(sl)
				}
			}
		}
		p.Functions = append(p.Functions, Function{Fn: fn, Sig: f.SigAs(fn, fn.Name), Slots: slots})
	}
	return p, nil
}

// In reports whether line n is in the asked functions (always true when all were asked for).
func (p *Parsed) In(n int) bool {
	if p.Only == nil {
		return true
	}
	for _, r := range p.Only {
		if n >= r[0] && n <= r[1] {
			return true
		}
	}
	return false
}

// FnDiff is one changed function: where it is on each side, and how its code changed.
type FnDiff struct {
	File, BaseFile string // BaseFile differs when the file was renamed
	Name           string
	Status         string // changed, new, deleted
	MovedFrom      string // a method that moved to another class: its old name
	Changed        int    // changed lines in it, both sides
	Base, Head     *lang.Fn
	BaseSig        string
	HeadSig        string
	BaseLines      []string // the file's lines, for showing code
	HeadLines      []string
	Added, Deleted []int         // changed lines inside the function, head and base
	Hunks          []levels.Hunk // hunks that touch the function
	H2B, P2B       levels.IntMap // head → base for unchanged lines, and for changed lines paired within a hunk
	Spans          engine.Spans  // runs of changed tokens, on each side
}

// Diff is what a pair changed, per function.
type Diff struct {
	Base, Head  string
	Functions   []*FnDiff // most changed first
	Outside     []store.FileCount
	Unsupported []store.FileCount
}

// DiffOf finds the changed functions of base..head (only those named, when names is not empty).
func DiffOf(repo *gitx.Repo, base, head string, names []string) (*Diff, error) {
	var err error
	if base, err = repo.RevParse(base); err != nil {
		return nil, err
	}
	if head, err = repo.RevParse(head); err != nil {
		return nil, err
	}
	plan, err := discover.Find(repo, base, head)
	if err != nil {
		return nil, err
	}
	d := &Diff{Base: base, Head: head, Outside: plan.Outside, Unsupported: plan.Unsupported}
	for _, t := range plan.Targets {
		if len(names) > 0 && !contains(names, t.Name) {
			continue
		}
		d.Functions = append(d.Functions, fnDiff(t))
	}
	if len(names) > 0 {
		for _, n := range names {
			if !d.has(n) {
				return nil, fmt.Errorf("no changed function %q in %s..%s", n, base[:12], head[:12])
			}
		}
	}
	return d, nil
}

func (d *Diff) has(name string) bool {
	for _, f := range d.Functions {
		if f.Name == name {
			return true
		}
	}
	return false
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func fnDiff(t *discover.Target) *FnDiff {
	f := t.File
	x := &FnDiff{File: f.Path, Name: t.Name, Status: t.Status, Changed: t.Changed, H2B: levels.IntMap{}, P2B: levels.IntMap{}}
	if f.OldPath != f.Path {
		x.BaseFile = f.OldPath
	}
	if f.Head != nil && t.Status != "deleted" {
		x.Head = f.Head.Find(t.Name)
		x.HeadLines = f.Head.Lines()
	}
	if f.Base != nil && t.Status != "new" {
		x.BaseLines = f.Base.Lines()
		x.Base = f.Base.Find(t.Name)
		// a method that moved to another class, as the builder finds it
		if x.Base == nil && x.Head != nil {
			if x.Base = lang.MovedFrom(f.Base, f.Head, t.Name); x.Base != nil {
				x.MovedFrom = x.Base.Owner + "." + x.Base.Member
			}
		}
	}
	in := func(fn *lang.Fn, n int) bool { return fn != nil && n >= fn.S && n <= fn.E }
	if x.Head != nil {
		x.HeadSig = f.Head.SigAs(x.Head, t.Name)
	}
	if x.Base != nil {
		name := t.Name
		if x.MovedFrom != "" {
			name = x.MovedFrom
		}
		x.BaseSig = f.Base.SigAs(x.Base, name)
	}
	m := f.Map
	for n := range m.Added {
		if in(x.Head, n) {
			x.Added = append(x.Added, n)
		}
	}
	for n := range m.Deleted {
		if in(x.Base, n) {
			x.Deleted = append(x.Deleted, n)
		}
	}
	sort.Ints(x.Added)
	sort.Ints(x.Deleted)
	for _, h := range m.Hunks {
		// a hunk touches the function when its old lines meet the base function or its new lines the head one
		if overlaps(h.Os, h.Oc, x.Base) || overlaps(h.Ns, h.Nc, x.Head) {
			x.Hunks = append(x.Hunks, h)
		}
	}
	if x.Head != nil {
		for n := x.Head.S; n <= x.Head.E; n++ {
			if b, ok := m.HeadToBase[n]; ok && b != 0 {
				x.H2B[n] = b
			}
		}
	}
	if x.Base != nil && x.Head != nil {
		for n, b := range engine.PairsOf(f.Head.Lexicon(), x.Hunks, x.BaseLines, x.HeadLines) {
			if in(x.Head, n) {
				x.P2B[n] = b
			}
		}
		sp := engine.SpansOf(f.Head.Lexicon(), x.Hunks, x.BaseLines, x.HeadLines)
		for _, s := range sp.Base {
			if in(x.Base, s.N) {
				x.Spans.Base = append(x.Spans.Base, s)
			}
		}
		for _, s := range sp.Head {
			if in(x.Head, s.N) {
				x.Spans.Head = append(x.Spans.Head, s)
			}
		}
	}
	return x
}

// overlaps reports whether a hunk's lines (start, count; a count of 0 is a point after start) meet a function.
func overlaps(start, count int, fn *lang.Fn) bool {
	if fn == nil {
		return false
	}
	if count == 0 {
		return start >= fn.S && start < fn.E
	}
	return start <= fn.E && start+count-1 >= fn.S
}
