// Package store keeps builds as git objects. One build is one commit; its tree holds build.json and, under fn/, one
// tree per function: pair.json (what belongs to the pair) and the base and head sides. A side is a tree of nodes:
// each level 1 line is a node holding the level 2 nodes it covers, which hold the level 3 nodes, which hold the
// code. A node holds only its text, its indent and its children (or code), so a line that reads the same over the
// same code is the same object on both sides. Positions and flags sit in side.json, keyed by node path.
package store

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/levels"
)

// PRRef names a pull request.
type PRRef struct {
	Host   string `json:"host"`
	Owner  string `json:"owner"`
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
	Body   string `json:"body,omitempty"`
	URL    string `json:"url,omitempty"`
	State  string `json:"state,omitempty"`
}

// FnEntry is one function of a build, or one that was left out.
type FnEntry struct {
	Name    string `json:"name"`
	File    string `json:"file"`
	Status  string `json:"status"` // changed, new, deleted
	Changed int    `json:"changed"`
	Reason  string `json:"reason,omitempty"` // why it was left out
}

// FileCount is changed lines in one file that no build covers.
type FileCount struct {
	File  string `json:"file"`
	Lines int    `json:"lines"`
}

// Meta is build.json.
type Meta struct {
	Engine      string      `json:"engine"`
	Binary      string      `json:"binary,omitempty"`
	Model       string      `json:"model"`
	Models      []string    `json:"models,omitempty"` // the models whose text may be here, when not only Model
	Prompts     string      `json:"prompts"`
	Rule3       string      `json:"rule3"`
	Base        string      `json:"base"`
	Head        string      `json:"head"`
	PR          *PRRef      `json:"pr,omitempty"`
	Functions   []FnEntry   `json:"functions"`
	Skipped     []FnEntry   `json:"skipped"`
	Outside     []FileCount `json:"outside"`
	Unsupported []FileCount `json:"unsupported"`
	Paths       []string    `json:"paths,omitempty"`    // a tree build of only these paths (init --path)
	Tests       bool        `json:"tests,omitempty"`    // a tree build with test functions (init --tests)
	MaxLines    int         `json:"maxLines,omitempty"` // a tree build's --max-lines
	Calls       int         `json:"calls"`
	Cached      int         `json:"cached"`
	Frozen      int         `json:"frozen"`
	Cost        float64     `json:"cost"`
	CostUnknown bool        `json:"costUnknown,omitempty"` // a call came without its price, so Cost is too low
	Created     string      `json:"created"`
}

// Wrote is the models whose text may be in the build.
func (m *Meta) Wrote() []string {
	if len(m.Models) > 0 {
		return m.Models
	}
	return []string{m.Model}
}

// AddModels adds the models of lines kept from an earlier build.
func (m *Meta) AddModels(kept []string) {
	all := []string{m.Model}
	for _, k := range kept {
		if !slices.Contains(all, k) {
			all = append(all, k)
		}
	}
	if len(all) > 1 {
		m.Models = all
	}
}

// Spent is the cost as text.
func (m *Meta) Spent() string {
	s := fmt.Sprintf("$%.2f", m.Cost)
	if m.CostUnknown {
		s += " or more (not every call reported its cost)"
	}
	return s
}

// Build is one build: its metadata and its functions.
type Build struct {
	Meta   Meta
	Funcs  []*levels.Data
	Upper  []byte // upper.json: what sits above level 1 (internal/upper), when built
	Commit string
	Parent string
}

// pairJSON is pair.json: a function's data without its sides.
type pairJSON struct {
	File       string        `json:"file"`
	BaseFile   string        `json:"baseFile,omitempty"`
	Fn         string        `json:"fn"`
	Rule3      string        `json:"rule3"`
	MovedFrom  string        `json:"movedFrom,omitempty"`
	Status     string        `json:"status,omitempty"`
	Fallbacks  []string      `json:"fallbacks"`
	RuleMisses []string      `json:"ruleMisses"`
	Added      []int         `json:"added"`
	Deleted    []int         `json:"deleted"`
	Hunks      []levels.Hunk `json:"hunks"`
	H2B        levels.IntMap `json:"h2b"`
	P2B        levels.IntMap `json:"p2b"`
	Aligned    []string      `json:"aligned"`
	Stats      levels.Stats  `json:"stats"`
}

// lineMeta is what side.json keeps for one node.
type lineMeta struct {
	S         int      `json:"s"`
	E         int      `json:"e"`
	Fixed     bool     `json:"fixed,omitempty"`
	Named     bool     `json:"named,omitempty"`
	Plain     bool     `json:"plain,omitempty"`
	Aligned   bool     `json:"aligned,omitempty"`
	Fallback  bool     `json:"fallback,omitempty"`
	Delta     []string `json:"delta,omitempty"`
	DeltaCode string   `json:"deltaCode,omitempty"`
}

type sideJSON struct {
	Path  string              `json:"path"`
	Blob  string              `json:"blob"`
	S     int                 `json:"s"`
	E     int                 `json:"e"`
	Sig   string              `json:"sig"`
	Lines map[string]lineMeta `json:"lines"`
}

func pretty(v any) []byte {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

// FnPath is the path of a function's tree in a build: fn/<file>/<function>, the name escaped so it is one entry.
func FnPath(file, fn string) []string {
	parts := append([]string{"fn"}, strings.Split(file, "/")...)
	return append(parts, url.PathEscape(fn))
}

func ordinal(i, n int) string {
	w := max(3, len(strconv.Itoa(n-1)))
	return fmt.Sprintf("%0*d", w, i)
}

// writeSide stores one side as a tree of nodes.
func writeSide(o *gitx.Objects, s *levels.Side, path string) (string, error) {
	meta := sideJSON{Path: path, Blob: s.Blob, S: s.S, E: s.E, Sig: s.Sig, Lines: map[string]lineMeta{}}
	var node func(k int, l *levels.Line, key string) (string, error)
	node = func(k int, l *levels.Line, key string) (string, error) {
		meta.Lines[key] = lineMeta{S: l.S, E: l.E, Fixed: l.Fixed, Named: l.Named, Plain: l.Plain, Aligned: l.Aligned, Fallback: l.Fallback, Delta: l.Delta, DeltaCode: l.DeltaCode}
		var es []gitx.Entry
		t, err := o.Blob([]byte(l.Text))
		if err != nil {
			return "", err
		}
		ind, err := o.Blob([]byte(strconv.Itoa(l.Indent)))
		if err != nil {
			return "", err
		}
		es = append(es, gitx.Entry{Name: "text", ID: t}, gitx.Entry{Name: "indent", ID: ind})
		if k == 3 {
			code, err := o.Blob([]byte(strings.Join(slice(s.Code, l.S, l.E), "\n")))
			if err != nil {
				return "", err
			}
			es = append(es, gitx.Entry{Name: "code", ID: code})
		} else {
			kids := s.Levels[k+1]
			n := l.To - l.From + 1
			for i := 0; i < n; i++ {
				c := l.From + i
				if c < 0 || c >= len(kids) {
					return "", fmt.Errorf("level %d line %q covers %d..%d, outside the level below", k, l.Text, l.From, l.To)
				}
				id, err := node(k+1, kids[c], key+"."+strconv.Itoa(i))
				if err != nil {
					return "", err
				}
				es = append(es, gitx.Entry{Name: ordinal(i, n), Tree: true, ID: id})
			}
		}
		return o.Tree(es)
	}
	var es []gitx.Entry
	top := s.Levels[1]
	for i, l := range top {
		id, err := node(1, l, strconv.Itoa(i))
		if err != nil {
			return "", err
		}
		es = append(es, gitx.Entry{Name: ordinal(i, len(top)), Tree: true, ID: id})
	}
	sj, err := o.Blob(pretty(meta))
	if err != nil {
		return "", err
	}
	es = append(es, gitx.Entry{Name: "side.json", ID: sj})
	return o.Tree(es)
}

func slice(lines []string, s, e int) []string {
	if s < 1 {
		s = 1
	}
	if e > len(lines) {
		e = len(lines)
	}
	if s > e {
		return nil
	}
	return lines[s-1 : e]
}

func empty(s *levels.Side) bool { return s == nil || len(s.Levels[1]) == 0 && len(s.Levels[3]) == 0 }

// writeFn stores one function.
func writeFn(o *gitx.Objects, d *levels.Data) (string, error) {
	p := pairJSON{File: d.File, BaseFile: d.BaseFile, Fn: d.Fn, Rule3: d.Rule3, MovedFrom: d.MovedFrom, Status: d.Status, Fallbacks: nz(d.Fallbacks), RuleMisses: nz(d.RuleMisses),
		Added: nzi(d.Added), Deleted: nzi(d.Deleted), Hunks: d.Hunks, H2B: d.H2B, P2B: d.P2B, Aligned: nz(d.Aligned), Stats: d.Stats}
	if p.Hunks == nil {
		p.Hunks = []levels.Hunk{}
	}
	pj, err := o.Blob(pretty(p))
	if err != nil {
		return "", err
	}
	es := []gitx.Entry{{Name: "pair.json", ID: pj}}
	basePath := d.File
	if d.BaseFile != "" {
		basePath = d.BaseFile
	}
	for _, x := range []struct {
		name, path string
		s          *levels.Side
	}{{"base", basePath, d.Base}, {"head", d.File, d.Head}} {
		if empty(x.s) {
			continue
		}
		id, err := writeSide(o, x.s, x.path)
		if err != nil {
			return "", fmt.Errorf("%s %s: %w", d.Fn, x.name, err)
		}
		es = append(es, gitx.Entry{Name: x.name, Tree: true, ID: id})
	}
	return o.Tree(es)
}

func nz(x []string) []string {
	if x == nil {
		return []string{}
	}
	return x
}

func nzi(x []int) []int {
	if x == nil {
		return []int{}
	}
	return x
}

// dir is a folder of a tree being written.
type dir struct {
	files map[string]string
	dirs  map[string]*dir
	trees map[string]string // finished subtrees
}

func newDir() *dir {
	return &dir{files: map[string]string{}, dirs: map[string]*dir{}, trees: map[string]string{}}
}

func (d *dir) put(path []string, tree string) {
	if len(path) == 1 {
		d.trees[path[0]] = tree
		return
	}
	c := d.dirs[path[0]]
	if c == nil {
		c = newDir()
		d.dirs[path[0]] = c
	}
	c.put(path[1:], tree)
}

func (d *dir) write(o *gitx.Objects) (string, error) {
	var es []gitx.Entry
	for n, id := range d.files {
		es = append(es, gitx.Entry{Name: n, ID: id})
	}
	for n, id := range d.trees {
		es = append(es, gitx.Entry{Name: n, Tree: true, ID: id})
	}
	for n, c := range d.dirs {
		id, err := c.write(o)
		if err != nil {
			return "", err
		}
		es = append(es, gitx.Entry{Name: n, Tree: true, ID: id})
	}
	return o.Tree(es)
}

// Write stores a build as a commit (with the earlier build as its parent) and returns the commit id.
func Write(o *gitx.Objects, b *Build) (string, error) {
	root := newDir()
	for _, d := range b.Funcs {
		id, err := writeFn(o, d)
		if err != nil {
			return "", err
		}
		root.put(FnPath(d.File, d.Fn), id)
	}
	m := b.Meta
	if m.Functions == nil {
		m.Functions = []FnEntry{}
	}
	if m.Skipped == nil {
		m.Skipped = []FnEntry{}
	}
	if m.Outside == nil {
		m.Outside = []FileCount{}
	}
	if m.Unsupported == nil {
		m.Unsupported = []FileCount{}
	}
	bj, err := o.Blob(pretty(m))
	if err != nil {
		return "", err
	}
	root.files["build.json"] = bj
	if len(b.Upper) > 0 {
		uj, err := o.Blob(b.Upper)
		if err != nil {
			return "", err
		}
		root.files["upper.json"] = uj
	}
	tree, err := root.write(o)
	if err != nil {
		return "", err
	}
	msg := fmt.Sprintf("strata build %s..%s\n\n", short(m.Base), short(m.Head))
	if m.PR != nil {
		msg = fmt.Sprintf("strata build of %s/%s#%d (%s..%s)\n\n", m.PR.Owner, m.PR.Repo, m.PR.Number, short(m.Base), short(m.Head))
	}
	msg += fmt.Sprintf("engine: %s\nmodel: %s\nprompts: %s\nfunctions: %d built, %d left out\nmodel calls: %d, cached: %d, frozen lines: %d\ncost: %s\n",
		m.Engine, strings.Join(m.Wrote(), ", "), m.Prompts, len(m.Functions), len(m.Skipped), m.Calls, m.Cached, m.Frozen, m.Spent())
	return o.Commit(tree, b.Parent, msg)
}

func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// Read reads a build from its commit.
func Read(o *gitx.Objects, commit string) (*Build, error) {
	root, err := o.ReadTree(commit)
	if err != nil {
		return nil, err
	}
	b := &Build{Commit: commit}
	var fnTree string
	for _, e := range root {
		switch e.Name {
		case "build.json":
			_, data, err := o.Read(e.ID)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(data, &b.Meta); err != nil {
				return nil, err
			}
		case "upper.json":
			_, data, err := o.Read(e.ID)
			if err != nil {
				return nil, err
			}
			b.Upper = data
		case "fn":
			fnTree = e.ID
		}
	}
	if fnTree == "" {
		return b, nil
	}
	blobs := map[string][]string{} // file blob id -> lines
	var walk func(id string) error
	walk = func(id string) error {
		es, err := o.ReadTree(id)
		if err != nil {
			return err
		}
		for _, e := range es {
			if e.Name == "pair.json" {
				d, err := readFn(o, es, blobs)
				if err != nil {
					return err
				}
				if b.Meta.PR != nil {
					d.PR = levels.PR(strconv.Itoa(b.Meta.PR.Number))
				}
				b.Funcs = append(b.Funcs, d)
				return nil
			}
		}
		for _, e := range es {
			if e.Tree {
				if err := walk(e.ID); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(fnTree); err != nil {
		return nil, err
	}
	// in the order of build.json (ranked), the rest by file
	order := map[string]int{}
	for i, f := range b.Meta.Functions {
		order[f.File+"\x00"+f.Name] = i + 1
	}
	rank := func(d *levels.Data) int {
		if r := order[d.File+"\x00"+d.Fn]; r > 0 {
			return r
		}
		return len(order) + 1
	}
	sort.SliceStable(b.Funcs, func(x, y int) bool { return rank(b.Funcs[x]) < rank(b.Funcs[y]) })
	return b, nil
}

func readFn(o *gitx.Objects, es []gitx.Entry, blobs map[string][]string) (*levels.Data, error) {
	d := &levels.Data{Base: levels.Empty(), Head: levels.Empty()}
	for _, e := range es {
		switch e.Name {
		case "pair.json":
			_, data, err := o.Read(e.ID)
			if err != nil {
				return nil, err
			}
			var p pairJSON
			if err := json.Unmarshal(data, &p); err != nil {
				return nil, err
			}
			d.File, d.BaseFile, d.Fn, d.Rule3, d.MovedFrom, d.Status = p.File, p.BaseFile, p.Fn, p.Rule3, p.MovedFrom, p.Status
			d.Fallbacks, d.RuleMisses, d.Added, d.Deleted, d.Hunks, d.H2B, d.P2B, d.Aligned, d.Stats = p.Fallbacks, p.RuleMisses, p.Added, p.Deleted, p.Hunks, p.H2B, p.P2B, p.Aligned, p.Stats
		case "base", "head":
			s, err := readSide(o, e.ID, blobs)
			if err != nil {
				return nil, err
			}
			if e.Name == "base" {
				d.Base = s
			} else {
				d.Head = s
			}
		}
	}
	return d, nil
}

func readSide(o *gitx.Objects, id string, blobs map[string][]string) (*levels.Side, error) {
	es, err := o.ReadTree(id)
	if err != nil {
		return nil, err
	}
	s := levels.Empty()
	var meta sideJSON
	var nodes []gitx.Entry
	for _, e := range es {
		if e.Name == "side.json" {
			_, data, err := o.Read(e.ID)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(data, &meta); err != nil {
				return nil, err
			}
		} else if e.Tree {
			nodes = append(nodes, e)
		}
	}
	s.Sig, s.S, s.E, s.Blob = meta.Sig, meta.S, meta.E, meta.Blob
	var node func(k int, id, key string) (*levels.Line, error)
	node = func(k int, id, key string) (*levels.Line, error) {
		es, err := o.ReadTree(id)
		if err != nil {
			return nil, err
		}
		l := &levels.Line{From: -1, To: -1}
		var kids []gitx.Entry
		for _, e := range es {
			switch {
			case e.Name == "text":
				_, t, err := o.Read(e.ID)
				if err != nil {
					return nil, err
				}
				l.Text = string(t)
			case e.Name == "indent":
				_, t, err := o.Read(e.ID)
				if err != nil {
					return nil, err
				}
				l.Indent, _ = strconv.Atoi(string(t))
			case e.Tree:
				kids = append(kids, e)
			}
		}
		m := meta.Lines[key]
		l.S, l.E, l.Fixed, l.Named, l.Plain, l.Aligned, l.Fallback, l.Delta, l.DeltaCode = m.S, m.E, m.Fixed, m.Named, m.Plain, m.Aligned, m.Fallback, m.Delta, m.DeltaCode
		if k < 3 {
			l.From = len(s.Levels[k+1])
			for i, c := range kids {
				cl, err := node(k+1, c.ID, key+"."+strconv.Itoa(i))
				if err != nil {
					return nil, err
				}
				s.Levels[k+1] = append(s.Levels[k+1], cl)
			}
			l.To = len(s.Levels[k+1]) - 1
		}
		return l, nil
	}
	for i, e := range nodes {
		l, err := node(1, e.ID, strconv.Itoa(i))
		if err != nil {
			return nil, err
		}
		s.Levels[1] = append(s.Levels[1], l)
	}
	if meta.Blob != "" {
		lines, ok := blobs[meta.Blob]
		if !ok {
			_, data, err := o.Read(meta.Blob)
			if err != nil {
				return nil, fmt.Errorf("file %s: %w", meta.Path, err)
			}
			lines = strings.Split(string(data), "\n")
			blobs[meta.Blob] = lines
		}
		s.Code = slice(lines, 1, s.E)
	}
	return s, nil
}
