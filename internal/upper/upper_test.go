package upper

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/lang/ts"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

func fixture() *levels.Data {
	line := func(t string, n int) *levels.Line { return &levels.Line{Text: t, S: n, E: n, From: -1, To: -1} }
	base := []string{"function f(o) {", "  const limit = o.limit || 10", "  return run(limit)", "}"}
	head := []string{"function f(o) {", "  const limit = o.limit ?? 20", "  return run(limit)", "}"}
	side := func(code []string, l1 string) *levels.Side {
		return &levels.Side{Sig: "function f(o)", S: 1, E: 4, Code: code, Levels: map[int][]*levels.Line{
			1: {line(l1, 2), line("return run(limit)", 3)}, 2: {}, 3: {}}}
	}
	return &levels.Data{File: "a.ts", Fn: "f", Base: side(base, "limit = o.limit || 10"), Head: side(head, "limit = o.limit ?? 20"),
		Added: []int{2}, Deleted: []int{2}, Hunks: []levels.Hunk{{Os: 2, Oc: 1, Ns: 2, Nc: 1}}, H2B: levels.IntMap{1: 1, 3: 3, 4: 4}, P2B: levels.IntMap{2: 2}}
}

func builder(t *testing.T, a model.Asker) *Builder {
	c, err := model.OpenCache(filepath.Join(t.TempDir(), "c.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	P, err := prompts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	return &Builder{Model: a, Cache: c, Prompts: P}
}

func TestQuoteOK(t *testing.T) {
	src := "The upload size ceiling is UPLOAD_SIZE_CEILING unless `maxSize` says otherwise.\nThe quota stops the upload either way."
	for _, c := range []struct {
		q  string
		ok bool
	}{
		{"The upload size ceiling is UPLOAD_SIZE_CEILING unless maxSize says otherwise.", true},
		{"size ceiling is UPLOAD_SIZE_CEILING … The quota stops the upload", true},
		{"The size ceiling is LIMITS.max_size", false},
		{"quota", false},
	} {
		if got := QuoteOK(c.q, src); got != c.ok {
			t.Errorf("%q: %v, want %v", c.q, got, c.ok)
		}
	}
}

func TestDocComment(t *testing.T) {
	code := []string{
		"import x from 'y'",
		"",
		"/**",
		" * Reads the config.",
		" *",
		" * @param env the environment",
		" */",
		"export function cfg(env) {",
		"  return env",
		"}",
	}
	got := DocComment(ts.Lexicon, &levels.Side{S: 8, E: 10, Code: code})
	if !strings.HasPrefix(got, "Reads the config.") || !strings.Contains(got, "@param env") {
		t.Errorf("doc comment: %q", got)
	}
	if DocComment(ts.Lexicon, &levels.Side{S: 2, E: 3, Code: []string{"x", "function f() {", "}"}}) != "" {
		t.Errorf("no comment expected")
	}
}

func TestSources(t *testing.T) {
	d := &levels.Data{File: "a.ts", Fn: "cfg",
		Base: &levels.Side{S: 2, E: 3, Code: []string{"// old words", "function cfg() {", "}"}},
		Head: &levels.Side{S: 2, E: 3, Code: []string{"// new words", "function cfg() {", "}"}}}
	s := Sources("Title", "<!-- template -->\nBody text", []Commit{{Sha: "abcdef123", Message: "Title"}, {Sha: "1234567aa", Message: "more"}}, []*levels.Data{d})
	var names []string
	for _, x := range s {
		names = append(names, x.Name)
	}
	want := "PR title|PR description|commit 1234567|doc comment of cfg, changed in this PR"
	if strings.Join(names, "|") != want {
		t.Errorf("sources: %v", names)
	}
	if s[1].Text != "Body text" {
		t.Errorf("body: %q", s[1].Text)
	}
}

// No upper.json reads as nothing above level 1; a summary build, also a failed one, reads as it is.
func TestRead(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want bool
	}{
		{"", false},
		{`{"kind":"summary","fns":[]}`, true},
		{`{"summary":{"sections":[]}}`, true},
	} {
		d, err := Read([]byte(c.raw))
		if err != nil || (d != nil) != c.want {
			t.Errorf("%s: %+v %v", c.raw, d, err)
		}
	}
	if _, err := Read([]byte("{")); err == nil {
		t.Error("a broken upper.json is an error")
	}
}

// A function deleted from a file renamed from an unread path has that path: it has no doc comment to quote, and no
// language to read one with.
func TestSourcesUnreadPath(t *testing.T) {
	d := &levels.Data{File: "old.es6", Fn: "gone", Base: &levels.Side{S: 2, E: 3, Code: []string{"// doc", "function gone() {", "}"}}}
	if got := Sources("title", "", nil, []*levels.Data{d}); len(got) != 1 || got[0].Name != "PR title" {
		t.Errorf("%+v", got)
	}
}
