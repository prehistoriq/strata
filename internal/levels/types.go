// Package levels holds the data of one built function: the levels of each side and the line map between them.
// Data has a JSON form (one function in one file), which the store's tests read their fixtures from.
package levels

import (
	"encoding/json"
	"strconv"
)

// Line is one pseudocode line (or, in a diff of code, one code line).
type Line struct {
	Text   string `json:"text"`
	Indent int    `json:"indent"`
	S      int    `json:"s"` // code range under the line, 1-based, inclusive
	E      int    `json:"e"`
	// From..To is the range of lower-level lines this line covers; -1 at level 3
	From int `json:"-"`
	To   int `json:"-"`

	Fixed     bool     `json:"fixed,omitempty"`   // copied from base (or kept from an earlier build)
	Named     bool     `json:"named,omitempty"`   // a repair appended names or operators
	Plain     bool     `json:"plain,omitempty"`   // a repair turned an invented name into plain words
	Aligned   bool     `json:"aligned,omitempty"` // a name was added to match the other side's wording
	Fallback  bool     `json:"fallback,omitempty"`
	Checked   bool     `json:"checked,omitempty"`   // the model read it against its code (engine verify)
	Delta     []string `json:"delta,omitempty"`     // what changed under a line, for a "•" note
	DeltaCode string   `json:"deltaCode,omitempty"` // else the first changed code line, shortened

	// build-time only
	AlignedBefore bool `json:"-"`
	Frozen        bool `json:"-"`

	// diff of code: a code line
	Code bool `json:"-"`
	N    int  `json:"-"`
}

// MarshalJSON writes from/to only when the line has a range.
func (l Line) MarshalJSON() ([]byte, error) {
	type plain Line
	j := struct {
		From *int `json:"from,omitempty"`
		To   *int `json:"to,omitempty"`
		plain
	}{plain: plain(l)}
	if l.From >= 0 {
		f, t := l.From, l.To
		j.From, j.To = &f, &t
	}
	return json.Marshal(j)
}

// UnmarshalJSON reads a line; a missing from/to is -1.
func (l *Line) UnmarshalJSON(b []byte) error {
	type plain Line
	var j struct {
		From *int `json:"from"`
		To   *int `json:"to"`
		plain
	}
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	*l = Line(j.plain)
	l.From, l.To = -1, -1
	if j.From != nil {
		l.From = *j.From
	}
	if j.To != nil {
		l.To = *j.To
	}
	return nil
}

// Side is one version of a function.
type Side struct {
	Sig    string          `json:"sig"`
	S      int             `json:"s"`
	E      int             `json:"e"`
	Levels map[int][]*Line `json:"levels"`         // 1, 2, 3
	Code   []string        `json:"code"`           // the file's lines up to E
	Blob   string          `json:"blob,omitempty"` // the file's blob id, when known
}

// Hunk is one hunk of the zero-context diff: old start and count, new start and count.
type Hunk struct {
	Os int `json:"os"`
	Oc int `json:"oc"`
	Ns int `json:"ns"`
	Nc int `json:"nc"`
}

// IntMap is a map from line to line, written with string keys as JSON objects are.
type IntMap map[int]int

// MarshalJSON writes the keys in order.
func (m IntMap) MarshalJSON() ([]byte, error) {
	s := map[string]int{}
	for k, v := range m {
		s[strconv.Itoa(k)] = v
	}
	return json.Marshal(s)
}

// UnmarshalJSON reads string keys.
func (m *IntMap) UnmarshalJSON(b []byte) error {
	var s map[string]int
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*m = IntMap{}
	for k, v := range s {
		n, err := strconv.Atoi(k)
		if err != nil {
			return err
		}
		(*m)[n] = v
	}
	return nil
}

// Data is one built function.
type Data struct {
	File       string   `json:"file"`
	BaseFile   string   `json:"baseFile,omitempty"` // when the file was renamed
	Fn         string   `json:"fn"`
	PR         PR       `json:"pr"`
	Rule3      string   `json:"rule3"`
	MovedFrom  string   `json:"movedFrom,omitempty"`
	Status     string   `json:"status,omitempty"` // "", "new" or "deleted"
	Fallbacks  []string `json:"fallbacks"`
	RuleMisses []string `json:"ruleMisses"`
	Base       *Side    `json:"base"`
	Head       *Side    `json:"head"`
	Added      []int    `json:"added"`
	Deleted    []int    `json:"deleted"`
	Hunks      []Hunk   `json:"hunks"`
	H2B        IntMap   `json:"h2b"`
	P2B        IntMap   `json:"p2b"`
	Aligned    []string `json:"aligned"`
	Stats      Stats    `json:"stats"`
}

// Stats of one build of one function.
type Stats struct {
	Calls  int     `json:"calls"`
	Cached int     `json:"cached"`
	Frozen int     `json:"frozen"`
	Cost   float64 `json:"cost"`
}

// PR is a PR number or name.
type PR string

// SideOf returns the base or the head side.
func (d *Data) SideOf(tag string) *Side {
	if tag == "base" {
		return d.Base
	}
	return d.Head
}

// Below reports whether code under h (head) or b (base) changed: the "changed below" test of the diff.
func (d *Data) Below() func(h, b *Line) bool {
	add, del := map[int]bool{}, map[int]bool{}
	for _, n := range d.Added {
		add[n] = true
	}
	for _, n := range d.Deleted {
		del[n] = true
	}
	return func(h, b *Line) bool {
		if h != nil {
			for n := h.S; n <= h.E; n++ {
				if add[n] {
					return true
				}
			}
		}
		if b != nil {
			for n := b.S; n <= b.E; n++ {
				if del[n] {
					return true
				}
			}
		}
		return false
	}
}

// Empty is an empty side, for a new or a deleted function (no lines at any level).
func Empty() *Side { return &Side{Levels: map[int][]*Line{1: {}, 2: {}, 3: {}}} }

// String is the PR as text.
func (p PR) String() string { return string(p) }
