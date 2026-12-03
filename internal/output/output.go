// Package output is the machine interface of strata: the documents that --output json writes. Every document
// carries the schema name (Schema) and its kind; docs/OUTPUT.md describes them and docs/schema holds the JSON Schema.
//
// The documents are built from a build's own data (store, levels, upper) and the diff the text view uses, so a
// page or a tool that reads them sees the same entries, marks and ranges as the terminal.
package output

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/prehistoriq/strata/internal/app"
	"github.com/prehistoriq/strata/internal/store"
)

// Schema names this version of the documents. A change that breaks a reader gets a new name.
const Schema = "strata/v1"

// Kinds of documents.
const (
	KindBuild   = "build"   // one build: show, build, pr
	KindBuilds  = "builds"  // the builds of a repository: ls
	KindHistory = "history" // the builds of one pair or PR, newest first: log
	KindPlan    = "plan"    // what a build would build: build/pr --dry-run
	KindParse   = "parse"   // one file's functions, slots and names: parse
	KindDiff    = "diff"    // the changed functions of a pair, with line maps and spans: diff
	KindFetch   = "fetch"   // what fetch took from a remote: fetch
	KindPush    = "push"    // what push sent to a remote: push
	KindError   = "error"
)

// Head is the start of every document.
type Head struct {
	Schema string `json:"schema"`
	Kind   string `json:"kind"`
}

func head(kind string) Head { return Head{Schema: Schema, Kind: kind} }

// Write writes a document as one JSON value and a newline; indented when indent is set.
func Write(w io.Writer, doc any, indent bool) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(doc)
}

// PR is the pull request a change belongs to.
type PR struct {
	Host   string `json:"host"`
	Owner  string `json:"owner"`
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
	State  string `json:"state,omitempty"`
}

// Change is the pair of revisions a build or a plan is about.
type Change struct {
	Base string `json:"base"`
	Head string `json:"head"`
	PR   *PR    `json:"pr"`
}

func changeOf(base, head string, p *store.PRRef) Change {
	c := Change{Base: base, Head: head}
	if p != nil {
		c.PR = &PR{Host: p.Host, Owner: p.Owner, Repo: p.Repo, Number: p.Number, Title: p.Title, URL: p.URL, State: p.State}
	}
	return c
}

// LeftOut is what a build does not cover.
type LeftOut struct {
	Functions   []FnEntry   `json:"functions"`   // changed functions not built, with the reason
	Outside     []FileLines `json:"outside"`     // changed lines outside any function, per file
	Unsupported []FileLines `json:"unsupported"` // changed files in languages the tool does not read
}

// FnEntry is a changed function named in a plan or left out of a build.
type FnEntry struct {
	File         string  `json:"file"`
	Name         string  `json:"name"`
	Status       string  `json:"status"` // changed, new, deleted
	ChangedLines int     `json:"changedLines"`
	Reason       string  `json:"reason,omitempty"`
	Estimate     float64 `json:"estimate,omitempty"` // in a plan: the most it may cost, in USD
}

// FileLines is a count of changed lines in one file.
type FileLines struct {
	File  string `json:"file"`
	Lines int    `json:"lines"`
}

func leftOut(skipped []store.FnEntry, outside, unsupported []store.FileCount) LeftOut {
	l := LeftOut{Functions: []FnEntry{}, Outside: []FileLines{}, Unsupported: []FileLines{}}
	for _, s := range skipped {
		l.Functions = append(l.Functions, FnEntry{File: s.File, Name: s.Name, Status: s.Status, ChangedLines: s.Changed, Reason: s.Reason})
	}
	for _, o := range outside {
		l.Outside = append(l.Outside, FileLines{o.File, o.Lines})
	}
	for _, u := range unsupported {
		l.Unsupported = append(l.Unsupported, FileLines{u.File, u.Lines})
	}
	return l
}

// Plan is what build or pr --dry-run would build.
type Plan struct {
	Head
	Change           Change    `json:"change"`
	Functions        []FnEntry `json:"functions"`
	LeftOut          LeftOut   `json:"leftOut"`
	ChangedFunctions int       `json:"changedFunctions"` // in supported files, before any is left out
	Estimate         float64   `json:"estimate"`         // the most the build may cost with no cached answers, USD
}

// PlanOf is the document of a dry run.
func PlanOf(p *app.Plan) *Plan {
	d := &Plan{Head: head(KindPlan), Change: changeOf(p.Base, p.Head, p.PR), Functions: []FnEntry{},
		LeftOut: leftOut(p.Skipped, p.Outside, p.Unsupported), ChangedFunctions: p.Changed, Estimate: round(p.Estimate)}
	for _, t := range p.Targets {
		d.Functions = append(d.Functions, FnEntry{File: t.File, Name: t.Name, Status: t.Status, ChangedLines: t.Changed, Estimate: round(t.Estimate)})
	}
	return d
}

// BuildRef is one build named by a ref: ls.
type BuildRef struct {
	Ref     string `json:"ref"`
	Name    string `json:"name"` // owner/repo#n, or base..head shortened
	PR      *PR    `json:"pr"`   // host, owner, repo and number only
	Base    string `json:"base,omitempty"`
	Head    string `json:"head,omitempty"`
	Commit  string `json:"commit"`
	Created string `json:"created"`
	Subject string `json:"subject"`
}

// Builds is the list of a repository's builds.
type Builds struct {
	Head
	Builds []BuildRef `json:"builds"`
}

// BuildsOf is the document of ls.
func BuildsOf(refs []app.Ref) *Builds {
	d := &Builds{Head: head(KindBuilds), Builds: []BuildRef{}}
	for _, r := range refs {
		b := BuildRef{Ref: r.Ref, Name: r.Name, Base: r.Base, Head: r.Head, Commit: r.Commit, Created: r.Created, Subject: r.Subject}
		if r.PR != nil {
			b.PR = &PR{Host: r.PR.Host, Owner: r.PR.Owner, Repo: r.PR.Repo, Number: r.PR.Number}
		}
		d.Builds = append(d.Builds, b)
	}
	return d
}

// HistoryEntry is one build in the history of a ref.
type HistoryEntry struct {
	Commit  string `json:"commit"`
	Parent  string `json:"parent,omitempty"` // the build it was rebuilt on
	Created string `json:"created"`
	Subject string `json:"subject"`
}

// History is the builds of one pair or PR, newest first: each rebuild is a commit on the one before.
type History struct {
	Head
	Ref    string         `json:"ref"`
	Builds []HistoryEntry `json:"builds"`
}

// HistoryOf is the document of log.
func HistoryOf(ref string, es []app.LogEntry) *History {
	d := &History{Head: head(KindHistory), Ref: ref, Builds: []HistoryEntry{}}
	for _, e := range es {
		d.Builds = append(d.Builds, HistoryEntry{Commit: e.Commit, Parent: e.Parent, Created: e.Created, Subject: e.Subject})
	}
	return d
}

// SharedRef is what fetch or push did to one tree or PR build.
type SharedRef struct {
	Ref   string `json:"ref"`
	State string `json:"state"`
	From  string `json:"from,omitempty"` // fetch: the local commit before; push: the remote's
	To    string `json:"to,omitempty"`   // the commit after
	Why   string `json:"why,omitempty"`
}

// Shared is the document of fetch and push.
type Shared struct {
	Head
	Remote string      `json:"remote"`
	Refs   []SharedRef `json:"refs"`
}

// SharedOf is the document of fetch (kind fetch) or push (kind push).
func SharedOf(kind, remote string, ms []app.Moved) *Shared {
	d := &Shared{Head: head(kind), Remote: remote, Refs: []SharedRef{}}
	for _, m := range ms {
		d.Refs = append(d.Refs, SharedRef{Ref: m.Ref, State: m.State, From: m.From, To: m.To, Why: m.Why})
	}
	return d
}

// Error is the document written (to stderr) when a command fails.
type Error struct {
	Head
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

// ErrorOf is the document of a failure.
func ErrorOf(msg string) *Error {
	e := &Error{Head: head(KindError)}
	e.Error.Message = strings.TrimSpace(msg)
	return e
}

func round(x float64) float64 {
	return float64(int64(x*10000+0.5)) / 10000
}
