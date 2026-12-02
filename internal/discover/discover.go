// Package discover finds the functions a pair of revisions changed: for each changed line, the outermost named
// function that holds it, on each side.
package discover

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/langs"
	"github.com/prehistoriq/strata/internal/store"
)

// File is one changed file, parsed.
type File struct {
	Path, OldPath string // OldPath differs when the file was renamed (or a function moved here from it)
	Moved         bool   // a record for one function that moved from OldPath to Path, not a renamed file
	Status        string // A, M, D, R
	Base, Head    lang.File
	BaseSrc       string
	HeadSrc       string
	Map           *gitx.LineMap
}

// Target is one function to build.
type Target struct {
	Name    string
	File    *File
	Status  string // changed, new, deleted
	Changed int    // changed lines in it, both sides
}

// Plan is what a pair changed.
type Plan struct {
	Targets     []*Target // most changed first
	Outside     []store.FileCount
	Unsupported []store.FileCount
}

// Find lists the changed functions of base..head.
func Find(repo *gitx.Repo, base, head string) (*Plan, error) {
	out, err := repo.Run("diff", "--raw", "-M", "-z", base, head)
	if err != nil {
		return nil, err
	}
	numstat := map[string]int{}
	if ns, err := repo.Run("diff", "--numstat", "-M", "-z", base, head); err == nil {
		parseNumstat(ns, numstat)
	}
	plan := &Plan{}
	f := strings.Split(out, "\x00")
	for i := 0; i < len(f); {
		rec := strings.Fields(f[i]) // ":<old mode> <new mode> <old id> <new id> <status>", then the paths
		if len(rec) < 5 {
			i++
			continue
		}
		st := rec[4]
		var file *File
		switch st[0] {
		case 'R', 'C':
			file = &File{Status: st[:1], OldPath: f[i+1], Path: f[i+2]}
			i += 3
		default:
			file = &File{Status: st[:1], OldPath: f[i+1], Path: f[i+1]}
			i += 2
		}
		if file.Status == "C" {
			file.Status = "A"
		}
		submodule := rec[0] == ":160000" || rec[1] == "160000"
		if langs.For(file.Path) == nil || submodule {
			plan.Unsupported = append(plan.Unsupported, store.FileCount{File: file.Path, Lines: numstat[file.Path]})
			continue
		}
		for _, file := range sameLanguage(file) {
			if err := load(repo, base, head, file); err != nil {
				return nil, err
			}
			targets, outside := functions(file)
			plan.Targets = append(plan.Targets, targets...)
			if outside > 0 {
				plan.Outside = append(plan.Outside, store.FileCount{File: file.Path, Lines: outside})
			}
		}
	}
	if err := pairMoves(repo, base, head, plan); err != nil {
		return nil, err
	}
	sort.SliceStable(plan.Targets, func(a, b int) bool { return plan.Targets[a].Changed > plan.Targets[b].Changed })
	return plan, nil
}

// sameLanguage is the file, or, for a rename from one language to another (a.js to a.go), its old file as deleted and
// its new one as added: their functions do not compare.
func sameLanguage(f *File) []*File {
	if f.Status != "R" || baseLanguage(f) == langs.For(f.Path) {
		return []*File{f}
	}
	return []*File{{Path: f.OldPath, OldPath: f.OldPath, Status: "D"}, {Path: f.Path, OldPath: f.Path, Status: "A"}}
}

// baseLanguage is the language a file's base is read as: an old path with no language of its own (a.txt renamed to
// a.ts) is read as the new one.
func baseLanguage(f *File) lang.Language {
	if l := langs.For(f.OldPath); l != nil {
		return l
	}
	return langs.For(f.Path)
}

// pairMoves makes one changed function of a function the pair deleted from one file and added to another under the
// same name (a move, often with edits): its base is the old file, its head the new one, with a line map between
// them, so it reads as a change and not as a drop and an unrelated new function. A name that is new or deleted more
// than once in one language is left alone.
func pairMoves(repo *gitx.Repo, base, head string, plan *Plan) error {
	type key struct {
		name string
		lang lang.Language
	}
	news, dels := map[key][]*Target{}, map[key][]*Target{}
	for _, t := range plan.Targets {
		switch t.Status {
		case "new":
			k := key{t.Name, langs.For(t.File.Path)}
			news[k] = append(news[k], t)
		case "deleted":
			k := key{t.Name, baseLanguage(t.File)}
			dels[k] = append(dels[k], t)
		}
	}
	drop := map[*Target]bool{}
	for k, ns := range news {
		name, ds := k.name, dels[k]
		if len(ns) != 1 || len(ds) != 1 || ns[0].File.Path == ds[0].File.OldPath {
			continue
		}
		n, d := ns[0], ds[0]
		hfn, bfn := n.File.Head.Find(name), d.File.Base.Find(name)
		if hfn == nil || bfn == nil {
			continue
		}
		m, err := repo.LineMap(base, head, d.File.OldPath, n.File.Path, len(d.File.Base.Lines()))
		if err != nil {
			return err
		}
		markMoved(m, d.File.Base, n.File.Head)
		f := &File{Path: n.File.Path, OldPath: d.File.OldPath, Status: "R", Moved: true,
			Base: d.File.Base, Head: n.File.Head, BaseSrc: d.File.BaseSrc, HeadSrc: n.File.HeadSrc, Map: m}
		changed := 0
		for l := hfn.S; l <= hfn.E; l++ {
			if m.Added[l] {
				changed++
			}
		}
		for l := bfn.S; l <= bfn.E; l++ {
			if m.Deleted[l] {
				changed++
			}
		}
		drop[n], drop[d] = true, true
		plan.Targets = append(plan.Targets, &Target{Name: name, File: f, Status: "changed", Changed: changed})
	}
	var keep []*Target
	for _, t := range plan.Targets {
		if !drop[t] {
			keep = append(keep, t)
		}
	}
	plan.Targets = keep
	return nil
}

// parseNumstat reads "added<TAB>deleted<TAB>path" records (a rename has an empty path, then old and new).
func parseNumstat(s string, out map[string]int) {
	f := strings.Split(s, "\x00")
	for i := 0; i < len(f); i++ {
		parts := strings.SplitN(f[i], "\t", 3)
		if len(parts) < 3 {
			continue
		}
		var a, d int
		fmt.Sscan(parts[0], &a)
		fmt.Sscan(parts[1], &d)
		path := parts[2]
		if path == "" && i+2 < len(f) {
			path = f[i+2]
			i += 2
		}
		out[path] = a + d
	}
}

func load(repo *gitx.Repo, base, head string, f *File) error {
	var err error
	if f.Status != "A" {
		if f.BaseSrc, err = repo.Show(base, f.OldPath); err != nil {
			return err
		}
		if f.Base, err = baseLanguage(f).Parse(f.OldPath, f.BaseSrc); err != nil {
			return err
		}
	}
	if f.Status != "D" {
		if f.HeadSrc, err = repo.Show(head, f.Path); err != nil {
			return err
		}
		if f.Head, err = langs.For(f.Path).Parse(f.Path, f.HeadSrc); err != nil {
			return err
		}
	}
	if f.Base != nil && f.Head != nil {
		if f.Map, err = repo.LineMap(base, head, f.OldPath, f.Path, len(f.Base.Lines())); err == nil {
			markMoved(f.Map, f.Base, f.Head)
		}
		return err
	}
	// a new or deleted file: every line is added or deleted
	f.Map = &gitx.LineMap{HeadToBase: map[int]int{}, Added: map[int]bool{}, Deleted: map[int]bool{}}
	if f.Head != nil {
		for n := 1; n <= len(f.Head.Lines()); n++ {
			f.Map.Added[n] = true
		}
	}
	if f.Base != nil {
		for n := 1; n <= len(f.Base.Lines()); n++ {
			f.Map.Deleted[n] = true
		}
	}
	return nil
}

// markMoved makes changed the lines that are the same but for white space and are now in another block, in a language
// whose blocks are indentation. A block that is new, gone or only has another head ("if a:" to "if b:") does not count:
// its own line tells.
func markMoved(m *gitx.LineMap, base, head lang.File) {
	bn, ok := base.(lang.Nested)
	hn, ok2 := head.(lang.Nested)
	if !ok || !ok2 {
		return
	}
	bb, hb := bn.Blocks(), hn.Blocks()
	x := head.Lexicon()
	same := func(n int, l string) int { // the base line of an unchanged line of code
		if strings.TrimSpace(l) == "" || x.IsComment(l) {
			return 0
		}
		return m.HeadToBase[n]
	}
	// a changed head may be the old one that it shares an unchanged line directly under it with ("if a:" to "if b:")
	votes := map[int]map[int]int{} // by head's, then by base's
	for i, l := range head.Lines() {
		if o := same(i+1, l); o > 0 {
			if h, b := hb[i+1], bb[o]; h > 0 && b > 0 && m.Added[h] && m.Deleted[b] {
				if votes[h] == nil {
					votes[h] = map[int]int{}
				}
				votes[h][b]++
			}
		}
	}
	word := func(lines []string, n int) string {
		return strings.SplitN(strings.TrimSpace(lines[n-1])+" ", " ", 2)[0]
	}
	holds := func(b, o int) bool {
		for o = bb[o]; o > 0; o = bb[o] {
			if o == b {
				return true
			}
		}
		return false
	}
	// of two: the one of the same word, the outer one (the inner is gone, and freed its lines), the one with more lines
	pair, paired := map[int]int{}, map[int]bool{}
	for h, of := range votes {
		kind := func(b int) bool { return word(base.Lines(), b) == word(head.Lines(), h) }
		bs := slices.Sorted(maps.Keys(of))
		best := bs[0]
		for _, b := range bs[1:] {
			switch {
			case kind(b) != kind(best):
				if kind(b) {
					best = b
				}
			case !holds(best, b) && of[b] > of[best]:
				best = b
			}
		}
		pair[h], paired[best] = best, true
	}
	inBase := func(o int) int {
		for o = bb[o]; o > 0 && m.Deleted[o] && !paired[o]; {
			o = bb[o]
		}
		return o
	}
	inHead := func(n int) int { // as a base line
		for n = hb[n]; n > 0; n = hb[n] {
			if o := m.HeadToBase[n]; o > 0 {
				return o
			}
			if o := pair[n]; o > 0 {
				return o
			}
		}
		return 0
	}
	var moved []int
	for i, l := range head.Lines() {
		if o := same(i+1, l); o > 0 && inHead(i+1) != inBase(o) {
			moved = append(moved, i+1)
		}
	}
	m.Change(moved)
}

// functions maps the changed lines of a file to its functions.
func functions(f *File) ([]*Target, int) {
	count := map[string]int{}
	inBase, inHead := map[string]bool{}, map[string]bool{}
	outside := 0
	owner := func(fns []*lang.Fn, n int) *lang.Fn {
		for _, fn := range fns {
			if n >= fn.S && n <= fn.E {
				return fn
			}
		}
		return nil
	}
	var hf, bf []*lang.Fn
	if f.Head != nil {
		hf = f.Head.Funcs()
		for _, fn := range hf {
			inHead[fn.Name] = true
		}
	}
	if f.Base != nil {
		bf = f.Base.Funcs()
		for _, fn := range bf {
			inBase[fn.Name] = true
		}
	}
	tally := func(fns []*lang.Fn, lines []string, changed map[int]bool) {
		for n := range changed {
			if n > len(lines) || strings.TrimSpace(lines[n-1]) == "" {
				continue
			}
			if fn := owner(fns, n); fn != nil {
				count[fn.Name]++
			} else {
				outside++
			}
		}
	}
	if f.Head != nil {
		tally(hf, f.Head.Lines(), f.Map.Added)
	}
	if f.Base != nil {
		tally(bf, f.Base.Lines(), f.Map.Deleted)
	}
	// a method that moved to another class: a new method whose name a deleted method of another class had
	movedTo := map[string]string{}
	for _, fn := range hf { // in source order: of two new methods of one name, the first is the moved one
		if name := fn.Name; count[name] > 0 && !inBase[name] && f.Base != nil {
			if b := lang.MovedFrom(f.Base, f.Head, name); b != nil && movedTo[b.Name] == "" {
				movedTo[b.Name] = name
			}
		}
	}
	var out []*Target
	seen := map[string]bool{}
	add := func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		t := &Target{Name: name, File: f, Changed: count[name]}
		switch {
		case inHead[name] && inBase[name]:
			t.Status = "changed"
		case inHead[name]:
			t.Status = "new"
			for b, h := range movedTo {
				if h == name {
					t.Status = "changed"
					t.Changed += count[b]
				}
			}
		default:
			t.Status = "deleted"
		}
		out = append(out, t)
	}
	// in source order: head's functions, then base's that head no longer has
	for _, fn := range hf {
		if count[fn.Name] > 0 {
			add(fn.Name)
		}
	}
	for _, fn := range bf {
		if count[fn.Name] > 0 && movedTo[fn.Name] == "" {
			add(fn.Name)
		}
	}
	return out, outside
}
