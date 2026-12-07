package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/store"
	"github.com/prehistoriq/strata/internal/upper"
	"github.com/prehistoriq/strata/internal/view"
)

// fake answers like a model that does the minimum: a phrase per slot, one line per lower line.
type fake struct{ calls int }

var reSlot = regexp.MustCompile(`(?m)^(s\d+) \(`)
var reNum = regexp.MustCompile(`(?m)^\s*(\d+)  `)

func (f *fake) Ask(prompt string) (string, float64, error) {
	f.calls++
	if strings.HasPrefix(prompt, "You check a summary of code") {
		return "[]", 0.01, nil // every line is true
	}
	if strings.Contains(prompt, "mapping slot id to phrase") {
		out := map[string]string{}
		for _, m := range reSlot.FindAllStringSubmatch(prompt, -1) {
			out[m[1]] = "step " + m[1]
		}
		b, _ := json.Marshal(out)
		return "here: " + string(b), 0.01, nil
	}
	// a rewrite: the numbered lines of the last level in the prompt
	i := max(strings.LastIndex(prompt, "\nP3:\n"), strings.LastIndex(prompt, "\nP2:\n"))
	if i < 0 {
		return "{}", 0.01, nil // a prompt above level 1: an empty answer, which the rules reject
	}
	n := len(reNum.FindAllString(prompt[i:], -1))
	var out []map[string]any
	for k := 0; k < n; k++ {
		out = append(out, map[string]any{"from": k, "to": k, "indent": 0, "text": fmt.Sprintf("line %d", k)})
	}
	b, _ := json.Marshal(out)
	return string(b), 0.01, nil
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

func TestBuildEndToEnd(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STRATA_CACHE", filepath.Join(dir, "cache"))
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(filepath.Join(repo, "src"), 0o755)
	git(t, repo, "init", "-q")
	base := `export function total(items: Item[]) {
  let sum = 0
  for (const it of items) {
    sum += it.price
  }
  return sum
}

export function gone(x: number) {
  return x * 2
}
`
	head := `export function total(items: Item[], tax = 0) {
  let sum = 0
  for (const it of items) {
    if (!it.free) sum += it.price
  }
  return sum * (1 + tax)
}

export const fresh = (name: string) => {
  const greeting = "hello " + name
  return greeting
}
`
	os.WriteFile(filepath.Join(repo, "src/a.ts"), []byte(base), 0o644)
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("x\n"), 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "base")
	os.WriteFile(filepath.Join(repo, "src/a.ts"), []byte(head), 0o644)
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("y\n"), 0o644)
	git(t, repo, "commit", "-qam", "head")

	r := &gitx.Repo{Dir: repo}
	f := &fake{}
	var log bytes.Buffer
	b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: f, Jobs: 2, Log: &log, NoUpper: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	status := map[string]string{}
	for _, fn := range b.Meta.Functions {
		status[fn.Name] = fn.Status
	}
	if status["total"] != "changed" || status["fresh"] != "new" || status["gone"] != "deleted" {
		t.Fatalf("functions: %+v\n%s", b.Meta.Functions, log.String())
	}
	if len(b.Meta.Unsupported) != 1 || b.Meta.Unsupported[0].File != "README.md" {
		t.Fatalf("unsupported: %+v", b.Meta.Unsupported)
	}
	// the build reads back from git by its range
	_, got, err := Load(r, "HEAD~1..HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if got.Commit != b.Commit || len(got.Funcs) != 3 {
		t.Fatalf("read back %d functions", len(got.Funcs))
	}
	for _, d := range got.Funcs {
		if d.Fn == "fresh" && (len(d.Head.Levels[3]) == 0 || len(d.Base.Levels[3]) != 0) {
			t.Fatal("a new function has only a head side")
		}
	}
	var text bytes.Buffer
	Show(&text, got, "3", "", view.Colors{})
	for _, want := range []string{"### total", "### fresh", "— new", "### gone", "— deleted", "Not read (language not supported): README.md"} {
		if !strings.Contains(text.String(), want) {
			t.Fatalf("show lacks %q:\n%s", want, text.String())
		}
	}
	// a rebuild keeps the earlier lines: no model calls, and the old build is its parent
	calls := f.calls
	b2, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: f, Log: &log, NoUpper: true})
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != calls {
		t.Fatalf("rebuild made %d model calls", f.calls-calls)
	}
	if parent := git(t, repo, "rev-parse", b2.Commit+"^"); parent != b.Commit {
		t.Fatalf("parent %s, want %s", parent, b.Commit)
	}
	if out := git(t, repo, "fsck", "--strict"); strings.Contains(out, "error") {
		t.Fatal(out)
	}
	var sb strings.Builder
	List(&sb, r)
	if !strings.Contains(sb.String(), "..") {
		t.Fatal(sb.String())
	}
	_ = store.FnEntry{}
}

func TestIsTest(t *testing.T) {
	for _, c := range []struct {
		path, name string
		want       bool
	}{
		{"src/router/router.test.ts", "LinearRouter.match", true},
		{"test/main.ts", "helper", true},
		{"apps/web/src/__tests__/x.tsx", "X", true},
		{"src/cache.ts", `describe("x").it("y")`, true},
		{"src/utils/cache.ts", "handleCacheHeaders", false},
		{"src/latest.ts", "testable", false},
	} {
		if got := IsTest(c.path, c.name); got != c.want {
			t.Errorf("%s %s: %v", c.path, c.name, got)
		}
	}
}

func TestSkipNotes(t *testing.T) {
	m := store.Meta{
		Skipped: []store.FnEntry{
			{Name: "it('a')", File: "x/a.test.ts", Reason: "a test (--tests builds tests too)"},
			{Name: "it('b')", File: "x/a.test.ts", Reason: "a test (--tests builds tests too)"},
			{Name: "exportCommand", File: "packages/cli/src/commands/export.ts", Reason: "335 lines, over --max-lines 300"},
		},
		Unsupported: []store.FileCount{{File: "a.css", Lines: 5}, {File: "m.sql", Lines: 120}},
		Outside:     []store.FileCount{{File: "a.ts", Lines: 2}, {File: "b.ts", Lines: 1}},
	}
	got := strings.Join(SkipNotes(m), "\n")
	want := "Not built, read these in the diff: exportCommand in packages/cli/src/commands/export.ts (335 lines, over --max-lines 300); 2 tests\n" +
		"Not read (language not supported): m.sql (120 lines), a.css (5 lines)\n" +
		"Outside any function: 3 changed lines in 2 files (shown only where a function reads them)"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if len(SkipNotes(store.Meta{})) != 0 {
		t.Error("notes for a build that left nothing out")
	}
}

// sumFake answers the summary prompt and keeps it; any other prompt goes to fake.
type sumFake struct {
	fake
	prompts []string
}

func (f *sumFake) Ask(prompt string) (string, float64, error) {
	if strings.Contains(prompt, "You explain a pull request") {
		f.prompts = append(f.prompts, prompt)
		return "In short: The table gains a column for the rows. [db/a.sql:1]\n\n## The table gains a column\n\nNow: each row has a `note` column. [db/a.sql:1]\n", 0.01, nil
	}
	return f.fake.Ask(prompt)
}

// The default build writes a summary also for a change with no function (SQL only); lock files are left out of
// its diff and named; --fn naming nothing asks for no summary.
func TestBuildSummaryDefault(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STRATA_CACHE", filepath.Join(dir, "cache"))
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(filepath.Join(repo, "db"), 0o755)
	git(t, repo, "init", "-q")
	os.WriteFile(filepath.Join(repo, "db/a.sql"), []byte("create table a (id int);\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "yarn.lock"), []byte("a@1\n"), 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "base")
	os.WriteFile(filepath.Join(repo, "db/a.sql"), []byte("create table a (id int, note text);\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "yarn.lock"), []byte("a@2\n"), 0o644)
	git(t, repo, "commit", "-qam", "head")
	r := &gitx.Repo{Dir: repo}
	var log bytes.Buffer

	f := &sumFake{}
	if b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: f, Log: &log, Fns: []string{"nothing"}}); err != nil || len(f.prompts) != 0 || len(b.Upper) != 0 {
		t.Errorf("--fn naming nothing asked for a summary: %d prompts, %v", len(f.prompts), err)
	}
	b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: f, Log: &log, Fresh: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if len(f.prompts) != 1 || !strings.Contains(f.prompts[0], "+create table a (id int, note text);") || strings.Contains(f.prompts[0], "a@2") {
		t.Fatalf("summary prompts %d:\n%s", len(f.prompts), strings.Join(f.prompts, "\n---\n"))
	}
	var u upper.Data
	if err := json.Unmarshal(b.Upper, &u); err != nil || u.Summary == nil || strings.Join(u.Summary.Locks, ",") != "yarn.lock" || len(u.Summary.Problems) != 0 {
		t.Fatalf("summary: %+v %v", u.Summary, err)
	}
}

// The summary's diff is the raw blobs: a textconv filter (git-crypt) does not run, so its output never reaches the model.
func TestPatchNoTextconv(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	os.MkdirAll(repo, 0o755)
	git(t, repo, "init", "-q")
	git(t, repo, "config", "diff.dec.textconv", "sed s/ENC:/PLAIN-/")
	os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("secret.bin diff=dec\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "secret.bin"), []byte("ENC:abc\n"), 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "base")
	os.WriteFile(filepath.Join(repo, "secret.bin"), []byte("ENC:xyz\n"), 0o644)
	git(t, repo, "commit", "-qam", "head")
	p, err := Patch(&gitx.Repo{Dir: repo}, "HEAD~1", "HEAD")
	if err != nil || strings.Contains(p, "PLAIN-") || !strings.Contains(p, "+ENC:xyz") {
		t.Errorf("patch ran textconv: %v\n%s", err, p)
	}
}

// When the levels reach --max-cost, the summary is not asked for, and the build says why.
func TestBuildMaxCostNoSummary(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STRATA_CACHE", filepath.Join(dir, "cache"))
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(filepath.Join(repo, "src"), 0o755)
	git(t, repo, "init", "-q")
	base := "export function total(items: Item[]) {\n  let sum = 0\n  for (const it of items) {\n    sum += it.price\n  }\n  return sum\n}\n"
	head := "export function total(items: Item[], tax = 0) {\n  let sum = 0\n  for (const it of items) {\n    if (!it.free) sum += it.price\n  }\n  return sum * (1 + tax)\n}\n"
	os.WriteFile(filepath.Join(repo, "src/a.ts"), []byte(base), 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "base")
	os.WriteFile(filepath.Join(repo, "src/a.ts"), []byte(head), 0o644)
	git(t, repo, "commit", "-qam", "head")
	f := &sumFake{}
	var log bytes.Buffer
	b, err := Build(&gitx.Repo{Dir: repo}, "HEAD~1", "HEAD", nil, Options{Asker: f, Log: &log, MaxCost: 0.001, Yes: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	var u upper.Data
	if json.Unmarshal(b.Upper, &u) != nil || u.Kind != upper.KindSummary || u.Summary != nil || len(f.prompts) != 0 || !strings.Contains(strings.Join(u.Misses, " "), "not asked") || len(u.Fns) != 1 {
		t.Errorf("max-cost: %d summary prompts, %+v\n%s", len(f.prompts), u, log.String())
	}
}

func TestGenerated(t *testing.T) {
	for _, c := range []struct {
		path, src string
		want      bool
	}{
		{"a.pb.go", "package p\n", true}, {"a_pb2.py", "", true}, {"a.go", "// Code generated by mockgen. DO NOT EDIT.\n\npackage p\n", true},
		{"a.py", "# -*- coding: utf-8 -*-\n# Generated by the protocol buffer compiler.  DO NOT EDIT!\n", true},
		{"z.go", "//go:build x\n\n/*\nCopyright The Authors.\n\nLicensed under it.\n*/\n\n// Code generated by deepcopy-gen. DO NOT EDIT.\n\npackage v1\n", true},
		{"a.go", "package p\n\n// f is called by the code generated from x; do not edit it.\nfunc f() {}\n", false}, {"pb.go", "package p\n", false},
		{"gen.py", "import sys\n\nHEADER = \"\"\"\\\n# Code generated by gen.py. DO NOT EDIT.\n\"\"\"\n", false}, {"a.go", "// A license.\n\n// Code generated by x. DO NOT EDIT.\npackage p\n", true},
	} {
		if got := generated(c.path, c.src); got != c.want {
			t.Errorf("%s %q: %v", c.path, c.src, got)
		}
	}
}

// Generated files are left out of a build and of init, and do not take the places of written functions.
func TestGeneratedLeftOut(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STRATA_CACHE", filepath.Join(dir, "cache"))
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(repo, 0o755)
	git(t, repo, "init", "-q")
	write := func(body string) {
		os.WriteFile(filepath.Join(repo, "a.go"), []byte("// Code generated by x. DO NOT EDIT.\n\npackage p\n\nfunc made() {\n"+body+body+"}\n"), 0o644)
		os.WriteFile(filepath.Join(repo, "b.go"), []byte("package p\n\nfunc written() {\n"+body+"}\n"), 0o644)
		git(t, repo, "add", ".")
		git(t, repo, "commit", "-qm", "x")
	}
	write("\ta()\n")
	write("\tb()\n")
	plan := func(fns ...string) *Plan {
		var got *Plan
		var log bytes.Buffer
		if _, err := Build(&gitx.Repo{Dir: repo}, "HEAD~1", "HEAD", nil, Options{DryRun: true, MaxFns: 1, Fns: fns, Planned: func(p *Plan) { got = p }, Log: &log}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	p := plan()
	if len(p.Targets) != 1 || p.Targets[0].Name != "written" || len(p.Skipped) != 1 || p.Skipped[0].Reason != "generated code" {
		t.Errorf("%+v", p)
	}
	if p = plan("made"); len(p.Targets) != 1 || p.Targets[0].Name != "made" {
		t.Errorf("asked for by name: %+v", p)
	}
	b, err := Init(&gitx.Repo{Dir: repo}, "HEAD", InitOptions{Asker: &sumFake{}, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Meta.Skipped) != 1 || b.Meta.Skipped[0].File != "a.go" || len(b.Meta.Functions) != 1 {
		t.Errorf("init: %+v", b.Meta)
	}
}
