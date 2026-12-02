package app

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/upper"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/store"
	"github.com/prehistoriq/strata/internal/view"
)

// Show writes a build as text: a summary, then each function at one level ("1", "2", "3" or "code"), or the text
// above level 1 ("summary").
func Show(w io.Writer, b *store.Build, level, fn string, c view.Colors) {
	m := b.Meta
	if level == "summary" {
		showSummary(w, b)
		return
	}
	what := m.Base[:12] + ".." + m.Head[:12]
	if m.PR != nil {
		what = fmt.Sprintf("%s/%s#%d %s (%s)", m.PR.Owner, m.PR.Repo, m.PR.Number, m.PR.Title, what)
	}
	if m.Base == EmptyTree {
		what = "tree of " + m.Head[:12] + " (git strata init: every function, as new)"
		if len(m.Paths) > 0 {
			what = "tree of " + m.Head[:12] + ", files under " + strings.Join(m.Paths, ", ") + " (git strata init: every function, as new)"
		}
	}
	fmt.Fprintf(w, "%s%s%s\n", c.Bold, what, c.Reset)
	fmt.Fprintf(w, "%sbuild %s · %s · %d functions · %s%s\n", c.Faint, b.Commit[:12], strings.Join(m.Wrote(), ", "), len(b.Funcs), m.Spent(), c.Reset)
	for _, n := range SkipNotes(m) {
		fmt.Fprintf(w, "%s%s%s\n", c.Faint, n, c.Reset)
	}
	fmt.Fprintf(w, "\n%s%s%s\n", c.Faint, view.Legend, c.Reset)
	for _, d := range b.Funcs {
		if fn != "" && d.Fn != fn {
			continue
		}
		fmt.Fprintln(w)
		if level == "code" {
			view.Code(w, d, c)
			continue
		}
		k := map[string]int{"1": 1, "2": 2, "3": 3}[level]
		if k == 0 {
			k = 2
		}
		view.Level(w, d, k, c)
	}
}

// showSummary writes the text above level 1, or why the build has none.
func showSummary(w io.Writer, b *store.Build) {
	m := b.Meta
	if m.Base == EmptyTree {
		fmt.Fprintf(w, "the tree of %s has only levels 1 to 3 (git strata init); a summary describes a change\n", m.Head[:12])
		return
	}
	what := m.Base[:12] + ".." + m.Head[:12]
	if m.PR != nil {
		what = fmt.Sprintf("%s/%s#%d", m.PR.Owner, m.PR.Repo, m.PR.Number)
	}
	u, err := upper.Read(b.Upper)
	switch {
	case err != nil:
		fmt.Fprintf(w, "this build's text above level 1 cannot be read (upper.json: %v); build it again\n", err)
	case u == nil:
		fmt.Fprintln(w, "this build has no text above level 1: it was built with --no-upper or with --fn naming no changed function, or its diff has only lock files; build it again without those options to get one")
	case u.Summary != nil:
		upper.Unbuilt = Unbuilt(m)
		upper.WriteSummary(w, u, what)
	default:
		c := strings.Join(causes(u.Misses), "; ")
		if strings.Contains(c, "not asked") {
			fmt.Fprintf(w, "this build has no summary above level 1 (%s); build it again without that limit or with a higher one (the levels come from the cache)\n", c)
		} else {
			fmt.Fprintf(w, "this build has no summary above level 1 (%s); build it again (the levels come from the cache, and only the summary is asked again)\n", c)
		}
	}
}

// Ref is one build named by a ref under refs/strata/.
type Ref struct {
	Ref        string
	Name       string       // owner/repo#n, or base..head shortened
	PR         *store.PRRef // a PR build: host, owner, repo, number
	Base, Head string       // a pair build
	Commit     string
	Short      string // the commit, abbreviated as git does
	Created    string
	Subject    string
}

// Refs lists the builds of a repository, newest first. With withPR, a PR build's PR is read from its build.json
// (one git call per PR build); without, PR is nil.
func Refs(repo *gitx.Repo, withPR bool) ([]Ref, error) {
	out, err := repo.Run("for-each-ref", "--sort=-committerdate", "--format=%(refname)%09%(objectname)%09%(objectname:short)%09%(committerdate:iso-strict)%09%(contents:subject)", "refs/strata/")
	if err != nil {
		return nil, err
	}
	var refs []Ref
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.SplitN(l, "\t", 5)
		if len(f) < 5 {
			continue
		}
		r := Ref{Ref: f[0], Name: strings.TrimPrefix(f[0], "refs/strata/"), Commit: f[1], Short: f[2], Created: f[3], Subject: f[4]}
		switch {
		case strings.HasPrefix(r.Name, "pr/"):
			p := strings.Split(strings.TrimPrefix(r.Name, "pr/"), "/")
			if len(p) == 4 {
				r.Name = fmt.Sprintf("%s/%s#%s", p[1], p[2], p[3])
				if !withPR {
					break
				}
				r.PR = buildPR(repo, r.Commit)
				// the ref drops ".com" from the host, so the build's own record is the one to trust
				if n, err := strconv.Atoi(p[3]); r.PR == nil && err == nil && n > 0 {
					r.PR = &store.PRRef{Host: p[0], Owner: p[1], Repo: p[2], Number: n}
				}
			}
		case strings.HasPrefix(r.Name, "tree/"):
			if h := strings.TrimPrefix(r.Name, "tree/"); len(h) >= 12 {
				r.Head = h
				r.Name = "tree:" + h[:12]
			}
		case strings.HasPrefix(r.Name, "pair/"):
			p := strings.Split(strings.TrimPrefix(r.Name, "pair/"), "/")
			if len(p) == 2 && len(p[0]) >= 12 && len(p[1]) >= 12 {
				r.Base, r.Head = p[0], p[1]
				r.Name = p[0][:12] + ".." + p[1][:12]
			}
		}
		refs = append(refs, r)
	}
	return refs, nil
}

// buildPR reads the PR a build was made for from its build.json; nil when it has none or can not be read.
func buildPR(repo *gitx.Repo, commit string) *store.PRRef {
	out, err := repo.Run("show", commit+":build.json")
	if err != nil {
		return nil
	}
	var m struct {
		PR *store.PRRef `json:"pr"`
	}
	if json.Unmarshal([]byte(out), &m) != nil || m.PR == nil || m.PR.Number < 1 {
		return nil
	}
	return &store.PRRef{Host: m.PR.Host, Owner: m.PR.Owner, Repo: m.PR.Repo, Number: m.PR.Number}
}

// List writes the builds of a repository.
func List(w io.Writer, repo *gitx.Repo) error {
	refs, err := Refs(repo, false)
	if err != nil {
		return err
	}
	if len(refs) == 0 {
		fmt.Fprintln(w, "no builds yet (git strata build <base>..<head>, or git strata pr <number>)")
		return nil
	}
	for _, r := range refs {
		fmt.Fprintf(w, "%-40s %s %s\n", r.Name, r.Short, r.Created[:min(10, len(r.Created))])
	}
	return nil
}

// LogEntry is one build in the history of a ref.
type LogEntry struct {
	Commit, Short, Parent, Created, Subject string
}

// Log lists the builds of a ref, newest first: a rebuild is a commit on the build before it.
func Log(repo *gitx.Repo, ref string) ([]LogEntry, error) {
	out, err := repo.Run("log", "--format=%H%x09%h%x09%P%x09%aI%x09%s", ref)
	if err != nil {
		return nil, err
	}
	var es []LogEntry
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.SplitN(l, "\t", 5)
		if len(f) < 5 {
			continue
		}
		e := LogEntry{Commit: f[0], Short: f[1], Created: f[3], Subject: f[4]}
		if ps := strings.Fields(f[2]); len(ps) > 0 {
			e.Parent = ps[0]
		}
		es = append(es, e)
	}
	return es, nil
}

// causes are the misses that say why a summary build has none (a model call, the diff), without the checks of an
// answer, which name level-1 entries the text view never shows; the JSON keeps them all.
func causes(misses []string) []string {
	var out []string
	for _, m := range misses {
		if strings.HasPrefix(m, "model:") || strings.HasPrefix(m, "diff:") {
			out = append(out, m)
		}
	}
	return out
}

// Unbuilt names the changed functions the build left out (the five most changed, then a count; tests as a count),
// or "" when it left none out.
func Unbuilt(m store.Meta) string {
	tests, made := 0, 0
	var named []string
	sk := append([]store.FnEntry{}, m.Skipped...)
	sort.SliceStable(sk, func(i, j int) bool { return sk[i].Changed > sk[j].Changed })
	for _, s := range sk {
		if strings.HasPrefix(s.Reason, "a test") {
			tests++
			continue
		}
		if s.Reason == "generated code" {
			made++
			continue
		}
		named = append(named, fmt.Sprintf("%s in %s (%s)", s.Name, s.File, s.Reason))
	}
	if len(named) == 0 && tests == 0 && made == 0 {
		return ""
	}
	parts := firstOf(named, 5)
	if made > 0 {
		parts = append(parts, plural(made, "generated function"))
	}
	if tests > 0 {
		parts = append(parts, plural(tests, "test"))
	}
	return strings.Join(parts, "; ") + allIn(len(named) > 5)
}

// SkipNotes says in at most three lines what a build left out: changed functions not built (tests counted, the
// others named with their reason, the most changed first, since a reviewer must read those in the diff), changed lines outside functions, and
// changed files in languages the tool does not read (named, the most changed first). The full lists are in -o json.
func SkipNotes(m store.Meta) []string {
	var notes []string
	if u := Unbuilt(m); u != "" {
		head := "Not built, read these in the diff: "
		if m.Base == EmptyTree {
			head = "Not built, read these in the code: "
		}
		notes = append(notes, head+u)
	}
	if len(m.Unsupported) > 0 {
		us := append([]store.FileCount{}, m.Unsupported...)
		sort.SliceStable(us, func(i, j int) bool { return us[i].Lines > us[j].Lines })
		var fs []string
		for _, u := range us {
			fs = append(fs, fmt.Sprintf("%s (%d lines)", u.File, u.Lines))
		}
		notes = append(notes, "Not read (language not supported): "+strings.Join(firstOf(fs, 4), ", ")+allIn(len(fs) > 4))
	}
	if len(m.Outside) > 0 {
		n := 0
		for _, o := range m.Outside {
			n += o.Lines
		}
		notes = append(notes, fmt.Sprintf("Outside any function: %s in %s (shown only where a function reads them)", plural(n, "changed line"), plural(len(m.Outside), "file")))
	}
	return notes
}

// allIn points to the full lists when a note was cut.
func allIn(cut bool) string {
	if cut {
		return " (all in -o json)"
	}
	return ""
}

// firstOf keeps the first n items and counts the rest.
func firstOf(xs []string, n int) []string {
	if len(xs) <= n {
		return xs
	}
	return append(append([]string{}, xs[:n]...), fmt.Sprintf("%d more", len(xs)-n))
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
