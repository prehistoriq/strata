package app

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/model"
)

// failAfter answers like fake n times, then fails.
type failAfter struct {
	fake
	n     int
	err   error
	cost  float64
	asked int
}

func (f *failAfter) Ask(p string) (string, float64, error) {
	f.asked++
	if f.asked > f.n {
		return "", f.cost, f.err
	}
	return f.fake.Ask(p)
}

// twoFns is a repository whose last commit changes two functions.
func twoFns(t *testing.T) *gitx.Repo {
	dir := t.TempDir()
	t.Setenv("STRATA_CACHE", filepath.Join(dir, "cache"))
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(repo, 0o755)
	git(t, repo, "init", "-q")
	fn := func(name, extra string) string {
		return "export function " + name + "(items: Item[]) {\n  let sum = 0\n  for (const it of items) {\n    sum += it.price" + extra + "\n    " + name + "Audit(it.price, it.name)\n  }\n  return sum\n}\n"
	}
	os.WriteFile(filepath.Join(repo, "a.ts"), []byte(fn("one", "")+fn("two", "")), 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "base")
	os.WriteFile(filepath.Join(repo, "a.ts"), []byte(fn("one", " * it.tax")+fn("two", " * it.vat")), 0o644)
	git(t, repo, "commit", "-qam", "head")
	return &gitx.Repo{Dir: repo}
}

func pairRef(t *testing.T, r *gitx.Repo) string {
	b, _ := r.RevParse("HEAD~1")
	h, _ := r.RevParse("HEAD")
	return r.Ref(PairRef(b, h))
}

// A fatal error stops the build: nothing is stored, and the earlier build stays.
func TestBuildFatal(t *testing.T) {
	r := twoFns(t)
	opt := Options{Jobs: 1, Log: &bytes.Buffer{}, NoUpper: true, Yes: true}
	for _, n := range []int{0, 5, 30} { // on the first call, in a rewrite (which falls back), in the second function
		f := &failAfter{n: n, err: &model.Error{Kind: model.Fatal, Err: errors.New("invalid api key")}}
		opt.Asker, opt.Fresh = f, true
		os.RemoveAll(filepath.Dir(CachePath()))
		_, err := Build(r, "HEAD~1", "HEAD", nil, opt)
		if f.asked <= n {
			continue // the whole build took fewer calls
		}
		if err == nil || !strings.Contains(err.Error(), "nothing was stored") || f.asked != n+1 || pairRef(t, r) != "" {
			t.Errorf("after %d answers: %v, %d asked, ref %q", n, err, f.asked, pairRef(t, r))
		}
	}
	opt.Asker = &fake{}
	b, err := Build(r, "HEAD~1", "HEAD", nil, opt)
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Dir(CachePath()))
	old := model.ErrorWait
	model.ErrorWait = 0
	t.Cleanup(func() { model.ErrorWait = old })
	opt.Asker = &failAfter{err: &model.Error{Kind: model.Transient, Err: errors.New("boom")}} // not fatal, but no function is built
	if _, err := Build(r, "HEAD~1", "HEAD", nil, opt); err == nil || pairRef(t, r) != b.Commit {
		t.Errorf("no function built: %v, ref %s, was %s", err, pairRef(t, r), b.Commit)
	}
}

// When the only function's prompt fails, the build leaves it out and still writes the summary.
func TestBuildBadPrompt(t *testing.T) {
	r := twoFns(t)
	f := &badPrompt{}
	b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: f, Fns: []string{"one"}, Jobs: 1, Yes: true})
	if err != nil || len(b.Funcs) != 0 || len(b.Meta.Skipped) != 1 {
		t.Fatalf("%v %+v", err, b)
	}
}

type badPrompt struct{ sumFake }

func (f *badPrompt) Ask(p string) (string, float64, error) {
	if strings.Contains(p, "You explain a pull request") {
		return f.sumFake.Ask(p)
	}
	return "", 0, errors.New("prompt is too long")
}

// A fatal error in the summary call only: the levels are stored, and the build says why there is no summary.
func TestBuildFatalSummary(t *testing.T) {
	r := twoFns(t)
	b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: &fatalSummary{}, Jobs: 1, Yes: true})
	if err != nil || len(b.Funcs) != 2 || !strings.Contains(string(b.Upper), "no credit") {
		t.Fatalf("%v %+v", err, b)
	}
}

type fatalSummary struct{ fake }

func (f *fatalSummary) Ask(p string) (string, float64, error) {
	if strings.Contains(p, "You explain a pull request") {
		return "", 0, &model.Error{Kind: model.Fatal, Err: errors.New("no credit")}
	}
	return f.fake.Ask(p)
}

// init stops at a fatal error: one prompt sent, one error, no chunk after it.
func TestInitFatal(t *testing.T) {
	r := twoFns(t)
	f := &failAfter{err: &model.Error{Kind: model.Fatal, Err: errors.New("no credit")}}
	var log []string
	_, err := Init(r, "HEAD", InitOptions{Asker: f, ChunkLines: 1, Jobs: 1, Yes: true, Log: func(s string) { log = append(log, s) }})
	if err == nil || !strings.Contains(err.Error(), "the build stopped: no credit") || f.asked != 1 || !strings.Contains(strings.Join(log, "\n"), "chunk 2 of 2: not built") {
		t.Errorf("%v, %d asked\n%s", err, f.asked, strings.Join(log, "\n"))
	}
}

// failFn answers like fake, but fails for the function two.
type failFn struct{ fake }

func (f *failFn) Ask(p string) (string, float64, error) {
	if strings.Contains(p, "function two") {
		f.calls++
		return "", 0.5, errors.New("boom")
	}
	return f.fake.Ask(p)
}

// What a failed function cost is in the build's cost.
func TestBuildFailedCost(t *testing.T) {
	r := twoFns(t)
	f := &failFn{}
	b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: f, Jobs: 1, NoUpper: true, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	want := float64(f.calls-1)*0.01 + 0.5
	if len(b.Funcs) != 1 || math.Abs(b.Meta.Cost-want) > 1e-9 || b.Meta.Calls != f.calls {
		t.Errorf("%d functions, %d calls of %d, cost %v, want %v", len(b.Funcs), b.Meta.Calls, f.calls, b.Meta.Cost, want)
	}
}

func TestBuildMaxCalls(t *testing.T) {
	r := twoFns(t)
	b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: &fake{}, MaxCalls: 1, Jobs: 1, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Funcs) != 1 || len(b.Meta.Skipped) != 1 || b.Meta.Skipped[0].Reason != "over --max-calls 1" || !strings.Contains(string(b.Upper), "reached --max-calls 1") {
		t.Errorf("%d functions, left out %+v\n%s", len(b.Funcs), b.Meta.Skipped, b.Upper)
	}
	tree, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, MaxCalls: 1, ChunkLines: 1, Jobs: 1, Yes: true})
	if err != nil || len(tree.Meta.Skipped) == 0 || !strings.Contains(tree.Meta.Skipped[0].Reason, "--max-calls 1") {
		t.Errorf("init: %v %+v", err, tree)
	}
}

// A rebuild with another model keeps the earlier lines, and the build names both models.
func TestBuildModels(t *testing.T) {
	r := twoFns(t)
	opt := Options{Asker: &fake{}, Model: "sonnet", Jobs: 1, NoUpper: true, Yes: true}
	b, err := Build(r, "HEAD~1", "HEAD", nil, opt)
	if err != nil || b.Meta.Models != nil {
		t.Fatalf("%v %v", err, b.Meta.Models)
	}
	opt.Model = "openrouter:a/b"
	f := &fake{}
	opt.Asker = f
	b, err = Build(r, "HEAD~1", "HEAD", nil, opt)
	want := []string{"openrouter:a/b", "sonnet"}
	if err != nil || f.calls != 0 || b.Meta.Frozen == 0 || !slices.Equal(b.Meta.Models, want) {
		t.Errorf("%v, %d calls, models %v", err, f.calls, b.Meta.Models)
	}
	// sonnet's text is still there a rebuild later
	if b, err = Build(r, "HEAD~1", "HEAD", nil, opt); err != nil || !slices.Equal(b.Meta.Models, want) {
		t.Errorf("%v, models %v", err, b.Meta.Models)
	}
	opt.Fresh = true
	if b, err = Build(r, "HEAD~1", "HEAD", nil, opt); err != nil || b.Meta.Models != nil {
		t.Errorf("fresh: %v, models %v", err, b.Meta.Models)
	}
}

// When every call takes too long, or the model refuses every function's prompt, the earlier build stays.
func TestBuildAllFail(t *testing.T) {
	r := twoFns(t)
	b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: &fake{}, Jobs: 1, NoUpper: true, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []error{&model.Error{Kind: model.Bad, Began: true, Err: context.DeadlineExceeded}, errors.New("refused")} {
		for _, fns := range [][]string{nil, {"one"}} {
			if fns != nil && !errors.Is(e, context.DeadlineExceeded) {
				continue // one refused prompt: TestBuildBadPrompt
			}
			os.RemoveAll(filepath.Dir(CachePath()))
			_, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: &failAfter{err: e}, Fns: fns, Fresh: true, Jobs: 1, NoUpper: true, Yes: true})
			if err == nil || !strings.Contains(err.Error(), e.Error()) || pairRef(t, r) != b.Commit {
				t.Errorf("%v, functions %v: %v, ref moved %v", e, fns, err, pairRef(t, r) != b.Commit)
			}
		}
	}
}

// unpriced answers like an Asker, and does not say what a call costs.
type unpriced struct{ model.Asker }

func (m unpriced) Ask(_ context.Context, q model.Request) (model.Answer, error) {
	s, _, err := m.Asker.Ask(q.Prompt)
	return model.Answer{Text: s}, err
}
func (m unpriced) Name() string { return "free:x" }
func (m unpriced) Key() string  { return "free:x" }

// Both kinds of build store the model's name and an unknown cost; a tree that keeps functions names their model too.
func TestCostUnknownStored(t *testing.T) {
	real := openModel
	t.Cleanup(func() { openModel = real })
	r := twoFns(t)
	openModel = func(string, model.Asker) (model.Model, error) { return unpriced{&fake{}}, nil }
	b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Model: "x", Jobs: 1, NoUpper: true, Yes: true})
	if err != nil || !b.Meta.CostUnknown || b.Meta.Model != "free:x" || !strings.Contains(b.Meta.Spent(), "or more") {
		t.Errorf("build: %v %+v", err, b)
	}
	tr := treeRepo(t)
	openModel = real
	if b, err = Init(tr, "HEAD", InitOptions{Asker: &treeModel{}, Model: "x", Paths: []string{"b"}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	openModel = func(string, model.Asker) (model.Model, error) { return unpriced{&treeModel{}}, nil }
	b, err = Init(tr, "HEAD", InitOptions{Paths: []string{"a"}, Yes: true})
	if err != nil || !b.Meta.CostUnknown || !slices.Contains(b.Meta.Models, "free:x") || len(b.Meta.Models) != 2 {
		t.Errorf("init: %v %+v", err, b)
	}
}

// With no function to build, a summary call that fails for good stores nothing over the earlier build.
func TestBuildNoLevelsNoSummary(t *testing.T) {
	r := twoFns(t)
	os.WriteFile(filepath.Join(r.Dir, "a.sql"), []byte("create table x (y int);\n"), 0o644)
	git(t, r.Dir, "add", ".")
	git(t, r.Dir, "commit", "-qm", "sql")
	b, err := Build(r, "HEAD~1", "HEAD", nil, Options{Asker: &sumFake{}, Jobs: 1, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Dir(CachePath()))
	if _, err = Build(r, "HEAD~1", "HEAD", nil, Options{Asker: &fatalSummary{}, Jobs: 1, Yes: true}); err == nil || pairRef(t, r) != b.Commit {
		t.Errorf("%v, ref moved %v", err, pairRef(t, r) != b.Commit)
	}
}

// A dry run checks --model too: an unknown provider or a missing key fails before the plan.
func TestDryRunChecksModel(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(repo, 0o755)
	git(t, repo, "init", "-q")
	os.WriteFile(filepath.Join(repo, "a.go"), []byte("package p\n\nfunc f() {\n\ta()\n}\n"), 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "base")
	os.WriteFile(filepath.Join(repo, "a.go"), []byte("package p\n\nfunc f() {\n\tb()\n}\n"), 0o644)
	git(t, repo, "commit", "-qam", "head")
	t.Setenv("OPENROUTER_API_KEY", "")
	for _, spec := range []string{"openruoter:x/y", "openrouter:x/y"} {
		var log bytes.Buffer
		if _, err := Build(&gitx.Repo{Dir: repo}, "HEAD~1", "HEAD", nil, Options{DryRun: true, Model: spec, Log: &log}); err == nil {
			t.Errorf("%s: no error", spec)
		}
	}
}
