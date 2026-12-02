// Package upper builds what sits above level 1 of a change: one cited summary over the level-1 entries, the diff and
// the authors' stated intent, which is only ever quoted from a source (the tool never writes intent).
//
// The answer is checked against the code, sent back once with its problems, and a sentence that still fails is
// dropped, so a reader never sees it as checked.
package upper

import (
	"encoding/json"

	"github.com/prehistoriq/strata/internal/levels"
)

// Version names the rules and prompts of this package; model answers are cached under it.
const Version = "upper-v1"

// Quote is text copied from a source.
type Quote struct {
	Src  string `json:"src"`
	Text string `json:"text"`
}

// Source is where authors state what they meant: the PR title and description, commit messages, doc comments
// changed in the PR.
type Source struct {
	ID   string `json:"id"`   // S1, S2, …
	Name string `json:"name"` // shown with each quote: "PR title", "doc comment of parseConfig, changed in this PR"
	Text string `json:"text"`
	Fn   string `json:"fn,omitempty"` // a doc comment's function key (file + NUL + name)
}

// Fn is one function of the build, as the summary's citations name it.
type Fn struct {
	ID     string `json:"id"` // F1, F2, …
	File   string `json:"file"`
	Fn     string `json:"fn"`
	Status string `json:"status,omitempty"`
}

// Data is everything above level 1 of one build.
type Data struct {
	Version string       `json:"version"`
	Prompts string       `json:"prompts"`
	PR      []Quote      `json:"pr"`
	Intro   string       `json:"intro,omitempty"` // one sentence: what the change is about
	Sources []Source     `json:"sources"`
	Fns     []*Fn        `json:"fns"`
	Misses  []string     `json:"misses,omitempty"`
	Kind    string       `json:"kind,omitempty"`    // KindSummary, also when the call failed
	Summary *Summary     `json:"summary,omitempty"` // the one-call summary over level 1
	Stats   levels.Stats `json:"stats"`
}

// KindSummary marks the text above level 1 as one summary.
const KindSummary = "summary"

// Read reads a stored upper.json. It is nil, without an error, for a build that has none.
func Read(raw []byte) (*Data, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	d := &Data{}
	return d, json.Unmarshal(raw, d)
}
