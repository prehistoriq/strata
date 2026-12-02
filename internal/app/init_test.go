package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
)

// treeModel answers init's batched prompts: a phrase per slot id, and one line per function for a rewrite.
type treeModel struct {
	calls int
	fail  bool
}

var (
	reTreeSlot = regexp.MustCompile(`(?m)^(f\d+\.s\d+) \(`)
	reTreeFn   = regexp.MustCompile(`(?m)^## (.+?) — about \d+ lines\n((?:\s*\d+  .*\n?)+)`)
)

func (m *treeModel) Ask(p string) (string, float64, error) {
	m.calls++
	if m.fail {
		return "", 0, fmt.Errorf("not logged in")
	}
	if strings.Contains(p, "Write a phrase for each slot") {
		var out []string
		for _, x := range reTreeSlot.FindAllStringSubmatch(p, -1) {
			out = append(out, x[1]+": step")
		}
		return strings.Join(out, "\n"), 0.01, nil
	}
	var out []string
	for _, x := range reTreeFn.FindAllStringSubmatch(p, -1) {
		n := len(strings.Split(strings.TrimRight(x[2], "\n"), "\n"))
		out = append(out, "### "+x[1], fmt.Sprintf("[0-%d] steps, then return", n-1))
	}
	return strings.Join(out, "\n"), 0.01, nil
}

func treeRepo(t *testing.T) *gitx.Repo {
	dir := t.TempDir()
	t.Setenv("STRATA_CACHE", filepath.Join(dir, "cache"))
	files := map[string]string{
		"a/x.ts":      "export function f(n) {\n  const a = n * 2\n  const b = a + 1\n  if (b > 3) {\n    return b\n  }\n  return a\n}\n",
		"a/s.css":     "a {}\nb {}\n",
		"b/y.ts":      "export function g(s) {\n  const t = s.trim()\n  return t.length\n}\n",
		"b/t.css":     "c {}\n",
		"b/dist/z.js": "export function h() { return 1 }\n",
		"b/y.test.ts": "export function k() { return 2 }\n",
	}
	for p, c := range files {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(c), 0o644)
	}
	for _, a := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "one"}} {
		cmd := exec.Command("git", a...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	return &gitx.Repo{Dir: dir}
}

func TestInitStoresNothingWhenTheModelFails(t *testing.T) {
	r := treeRepo(t)
	if _, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{fail: true}, Yes: true}); err == nil {
		t.Fatal("init succeeded with a failing model")
	}
	h, _ := r.RevParse("HEAD")
	if r.Ref(TreeRef(h)) != "" {
		t.Error("a tree was stored although every model call failed")
	}
}

func TestInitPathsMergeAndLeftOut(t *testing.T) {
	r := treeRepo(t)
	b1, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Paths: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(b1.Funcs) != 1 || b1.Funcs[0].Fn != "f" {
		t.Fatalf("first tree: %d functions", len(b1.Funcs))
	}
	b2, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Paths: []string{"b"}})
	if err != nil {
		t.Fatal(err)
	}
	if b2.Parent != b1.Commit {
		t.Errorf("parent %q, want the first tree %q", b2.Parent, b1.Commit)
	}
	var names []string
	for _, d := range b2.Funcs {
		names = append(names, d.Fn)
	}
	if strings.Join(names, ",") != "f,g" {
		t.Errorf("merged tree has %v, want f and g", names)
	}
	if strings.Join(b2.Meta.Paths, ",") != "a,b" {
		t.Errorf("paths %v", b2.Meta.Paths)
	}
	var unsupported, whole []string
	for _, u := range b2.Meta.Unsupported {
		unsupported = append(unsupported, u.File)
	}
	for _, s := range b2.Meta.Skipped {
		whole = append(whole, s.File+":"+s.Reason)
	}
	if u := strings.Join(unsupported, ","); !strings.Contains(u, "a/s.css") || !strings.Contains(u, "b/t.css") {
		t.Errorf("unsupported %v: both trees' css files should be listed", unsupported)
	}
	w := strings.Join(whole, ";")
	if !strings.Contains(w, "b/dist/z.js:generated") || !strings.Contains(w, "b/y.test.ts:a test") {
		t.Errorf("left out %v: the generated and the test file should be listed", whole)
	}
	for _, d := range b2.Funcs {
		if len(d.Head.Levels[1]) == 0 || len(d.Head.Levels[3]) == 0 {
			t.Errorf("%s has empty levels", d.Fn)
		}
	}
}
