package app

import (
	"bytes"
	"fmt"
	"github.com/prehistoriq/strata/internal/baseline"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/engine"
	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/store"
)

// treeModel answers init's batched prompts: a phrase per slot id, and one line per function for a rewrite.
type treeModel struct {
	calls int
	fail  bool
	word  string // the phrase of every slot; "step" when empty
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
			w := m.word
			if w == "" {
				w = "step"
			}
			out = append(out, x[1]+": "+w)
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

// init --from carries an earlier tree to a new commit: a function whose code is unchanged keeps its node (moved to its
// new lines), only changed functions go to the model, and the new tree's parent is the earlier tree.
func TestInitFromEarlierTree(t *testing.T) {
	r := treeRepo(t)
	c1, _ := r.RevParse("HEAD")
	t1, err := Init(r, c1, InitOptions{Asker: &treeModel{}, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	// f moves down two lines (unchanged code), g changes
	x := "const VERSION = 2\n\nexport function f(n) {\n  const a = n * 2\n  const b = a + 1\n  if (b > 3) {\n    return b\n  }\n  return a\n}\n"
	os.WriteFile(filepath.Join(r.Dir, "a/x.ts"), []byte(x), 0o644)
	os.WriteFile(filepath.Join(r.Dir, "b/y.ts"), []byte("export function g(s) {\n  const t = s.trim().toLowerCase()\n  return t.length\n}\n"), 0o644)
	for _, a := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "two"}} {
		cmd := exec.Command("git", a...)
		cmd.Dir = r.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	m := &treeModel{}
	var log []string
	t2, err := Init(r, "HEAD", InitOptions{Asker: m, Yes: true, From: c1, Log: func(s string) { log = append(log, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if t2.Parent != t1.Commit {
		t.Errorf("parent %q, want the earlier tree %q", t2.Parent, t1.Commit)
	}
	fn := map[string]*levels.Data{}
	for _, d := range t2.Funcs {
		fn[d.Fn] = d
	}
	old := map[string]*levels.Data{}
	for _, d := range t1.Funcs {
		old[d.Fn] = d
	}
	if fn["f"] == nil || fn["g"] == nil {
		t.Fatalf("functions %v", fn)
	}
	f1, f2 := old["f"].Head, fn["f"].Head
	if f2.S != f1.S+2 || f2.E != f1.E+2 {
		t.Errorf("f is at %d-%d, want %d-%d", f2.S, f2.E, f1.S+2, f1.E+2)
	}
	for k := 1; k <= 3; k++ {
		if len(f1.Levels[k]) != len(f2.Levels[k]) {
			t.Fatalf("level %d of f: %d lines, was %d", k, len(f2.Levels[k]), len(f1.Levels[k]))
		}
		for i, l := range f2.Levels[k] {
			o := f1.Levels[k][i]
			if l.Text != o.Text || l.S != o.S+2 || l.E != o.E+2 {
				t.Errorf("level %d line %d of f: %q %d-%d, was %q %d-%d", k, i, l.Text, l.S, l.E, o.Text, o.S, o.E)
			}
		}
	}
	if strings.Join(f2.Code[f2.S-1:f2.E], "\n") != strings.Join(strings.Split(x, "\n")[2:10], "\n") {
		t.Errorf("f's code is not the new file's lines")
	}
	// only g went to the model: its chunk's prompts, none for f
	for _, l := range log {
		if strings.Contains(l, "a/x.ts") {
			t.Errorf("f was built again: %s", l)
		}
	}
	if !strings.Contains(strings.Join(log, "\n"), "from the tree of "+c1[:12]+": 1 functions kept") {
		t.Errorf("log:\n%s", strings.Join(log, "\n"))
	}
}

// A merge: init --from takes a changed function's head side from the PR build whose head has the same code, even when
// the merged commit is a squash (another commit id), and builds nothing for it.
func TestInitFromTakesPRHeads(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	if _, err := Init(r, c0, InitOptions{Asker: &treeModel{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	run := func(a ...string) string {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, a...)...)
		cmd.Dir = r.Dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	// the PR changes g on a branch
	trunk := run("rev-parse", "--abbrev-ref", "HEAD")
	run("checkout", "-q", "-b", "pr")
	os.WriteFile(filepath.Join(r.Dir, "b/y.ts"), []byte("export function g(s) {\n  const t = s.trim().toLowerCase()\n  if (!t) return 0\n  return t.length\n}\n"), 0o644)
	run("commit", "-qam", "pr")
	head, _ := r.RevParse("HEAD")
	var log bytes.Buffer
	pb, err := Build(r, c0, head, &store.PRRef{Host: "github.com", Owner: "o", Repo: "r", Number: 3}, Options{Asker: &drift{}, Log: &log, NoUpper: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	// squash merge: main gets a new commit with the PR's files
	run("checkout", "-q", trunk)
	run("checkout", "-q", "pr", "--", ".")
	run("commit", "-qm", "squash")
	merged, _ := r.RevParse("HEAD")
	m := &treeModel{}
	var lines []string
	t1, err := Init(r, merged, InitOptions{Asker: m, Yes: true, From: c0, Log: func(s string) { lines = append(lines, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if m.calls != 0 {
		t.Errorf("the merge made %d model calls; every function was in the earlier tree or the PR build\n%s", m.calls, strings.Join(lines, "\n"))
	}
	if !strings.Contains(strings.Join(lines, "\n"), "1 from builds of changes") {
		t.Errorf("log:\n%s", strings.Join(lines, "\n"))
	}
	var g *levels.Data
	for _, d := range t1.Funcs {
		if d.Fn == "g" {
			g = d
		}
	}
	if g == nil {
		t.Fatal("g is not in the tree")
	}
	var want *levels.Data
	for _, d := range pb.Funcs {
		if d.Fn == "g" {
			want = d
		}
	}
	if got, w := sideText(g.Head), sideText(want.Head); got != w {
		t.Errorf("the tree's g is not the PR's head:\n%s\nPR head:\n%s", got, w)
	}
	for _, ls := range g.Head.Levels {
		for _, l := range ls {
			if engine.Untag(l.Text) != l.Text || len(l.Delta) > 0 || l.DeltaCode != "" {
				t.Errorf("the tree keeps the PR's diff notes: %+v", l)
			}
		}
	}
}

// both answers init's batched prompts like treeModel and a full build's prompts like drift.
type both struct {
	tree  treeModel
	build drift
}

func (b *both) Ask(p string) (string, float64, error) {
	// a full build's prompts: phrases as a JSON map, rewrites of a numbered level, the check of its lines
	if strings.HasPrefix(p, "You check a summary of code") {
		return "[]", 0.01, nil
	}
	if strings.Contains(p, "mapping slot id to phrase") || strings.Contains(p, "\nP3:\n") || strings.Contains(p, "\nP2:\n") {
		return b.build.Ask(p)
	}
	return b.tree.Ask(p)
}

// A merged function that matches neither the earlier tree nor a PR build (here: a direct push to main changing one
// line) is built as a change from its node in the earlier tree: only the lines over the changed code are written
// again, the rest keep their words.
func TestInitFromBuildsAChange(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	t0, err := Init(r, c0, InitOptions{Asker: &both{}, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	// f: one line changed, one line added; no PR build
	x := "export function f(n) {\n  const a = n * 3\n  const b = a + 1\n  if (b > 3) {\n    log(b)\n    return b\n  }\n  return a\n}\n"
	os.WriteFile(filepath.Join(r.Dir, "a/x.ts"), []byte(x), 0o644)
	for _, a := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "push"}} {
		cmd := exec.Command("git", a...)
		cmd.Dir = r.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	m := &both{tree: treeModel{word: "stage"}} // a rebuild by init would say "stage"
	var lines []string
	t1, err := Init(r, "HEAD", InitOptions{Asker: m, Yes: true, From: c0, Log: func(s string) { lines = append(lines, s) }})
	if err != nil {
		t.Fatal(err)
	}
	log := strings.Join(lines, "\n")
	if !strings.Contains(log, "1 built as changes") {
		t.Errorf("f was not built as a change:\n%s", log)
	}
	if m.tree.calls != 0 {
		t.Errorf("init's batched build ran (%d calls); f has a node to build on\n%s", m.tree.calls, log)
	}
	var old, now *levels.Data
	for _, d := range t0.Funcs {
		if d.Fn == "f" {
			old = d
		}
	}
	for _, d := range t1.Funcs {
		if d.Fn == "f" {
			now = d
		}
	}
	if now == nil || old == nil {
		t.Fatalf("f missing:\n%s", log)
	}
	if now.Status != "new" || len(now.Base.Levels[3]) != 0 {
		t.Errorf("the tree's f is not a tree node: status %s", now.Status)
	}
	// lines over unchanged code keep the tree's words: none is init's new wording, and some are the tree's
	if txt := sideText(now.Head); strings.Contains(txt, "stage") {
		t.Errorf("f was rebuilt by init:\n%s", txt)
	}
	kept := 0
	for _, l := range now.Head.Levels[3] {
		for _, o := range old.Head.Levels[3] {
			if engine.Untag(l.Text) == engine.Untag(o.Text) {
				kept++
				break
			}
		}
	}
	if kept < len(old.Head.Levels[3])-2 {
		t.Errorf("only %d of %d level-3 lines of the tree were kept:\nold %v\nnew %v", kept, len(old.Head.Levels[3]), sideText(old.Head), sideText(now.Head))
	}
	for _, ls := range now.Head.Levels {
		for _, l := range ls {
			if engine.Untag(l.Text) != l.Text || len(l.Delta) > 0 {
				t.Errorf("the tree keeps a diff's notes: %+v", l)
			}
		}
	}
}

// A conflict fix: the merged code is the PR's head plus one more line. The merge builds it as a change and freezes the
// head on the PR's head, so the lines the PR wrote keep their words.
func TestInitFromNearPRHead(t *testing.T) {
	// above: lines the merge adds above f (another PR on the same file), so the PR's head lines must move to match
	for _, above := range []string{"", "const A = 1\nconst B = 2\n\n"} {
		t.Run(fmt.Sprintf("%d lines above", strings.Count(above, "\n")), func(t *testing.T) { nearPRHead(t, above) })
	}
}

func nearPRHead(t *testing.T, above string) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	if _, err := Init(r, c0, InitOptions{Asker: &both{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	commit := func(top, extra, msg string) string {
		x := top + "export function f(n) {\n  const a = n * 3\n  const b = a + 1\n  if (b > 3) {\n    return b\n  }\n" + extra + "  return a\n}\n"
		os.WriteFile(filepath.Join(r.Dir, "a/x.ts"), []byte(x), 0o644)
		cmd := exec.Command("git", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qam", msg)
		cmd.Dir = r.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v %s", err, out)
		}
		c, _ := r.RevParse("HEAD")
		return c
	}
	head := commit("", "", "pr")
	f := &both{}
	var log bytes.Buffer
	pb, err := Build(r, c0, head, &store.PRRef{Host: "github.com", Owner: "o", Repo: "r", Number: 4}, Options{Asker: f, Log: &log, NoUpper: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	merged := commit(above, "  audit(a)\n", "merge, with a conflict fix")
	var lines []string
	t1, err := Init(r, merged, InitOptions{Asker: f, Yes: true, From: c0, Log: func(s string) { lines = append(lines, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "1 built as changes") {
		t.Fatalf("log:\n%s", strings.Join(lines, "\n"))
	}
	var pr, now *levels.Data
	for _, d := range pb.Funcs {
		if d.Fn == "f" {
			pr = d
		}
	}
	for _, d := range t1.Funcs {
		if d.Fn == "f" {
			now = d
		}
	}
	// every level-2 or level-1 line over the same lower lines as in the PR's head reads as the PR wrote it
	same := 0
	for _, k := range []int{2, 1} {
		before, after := covered(untagged(pr.Head), k), covered(now.Head, k)
		for key, text := range before {
			if t2, ok := after[key]; ok {
				same++
				if t2 != text {
					t.Errorf("level %d: the PR wrote %q, the merge says %q", k, text, t2)
				}
			}
		}
	}
	if same == 0 {
		t.Errorf("no line covers the same lines as in the PR's head:\nPR %s\nnow %s", sideText(pr.Head), sideText(now.Head))
	}
}

func TestInitFns(t *testing.T) {
	r := treeRepo(t)
	// --fn on a commit with no tree would store a tree of a few functions that looks complete
	if _, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Fns: []string{"g"}}); err == nil || !strings.Contains(err.Error(), "run init") {
		t.Fatalf("--fn with no tree: %v", err)
	}
}

// --fn on a commit that has a tree rebuilds the named functions and keeps the others; with --from (and so in sync) it
// is refused, as the other functions would not be carried forward.
func TestInitFnKeepsTheRest(t *testing.T) {
	r := treeRepo(t)
	if _, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	b, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Fns: []string{"g"}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range b.Funcs {
		names = append(names, d.Fn)
	}
	if slices.Sort(names); strings.Join(names, ",") != "f,g" {
		t.Errorf("functions after init --fn g: %v", names)
	}
	if _, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Fns: []string{"g"}, From: "HEAD"}); err == nil {
		t.Error("--fn with --from was accepted")
	}
	if _, err := Sync(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Fns: []string{"g"}}); err == nil {
		t.Error("sync with --fn was accepted")
	}
}

// The build of changed functions inside init --from shares one --max-calls with the batched build, and stores no
// refs of its own: no pair build, and the earlier tree stays as it was.
func TestInitFromOneBudgetNoRefs(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	if _, err := Init(r, c0, InitOptions{Asker: &both{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	tree0 := r.Ref(TreeRef(c0))
	x := "export function f(n) {\n  const a = n * 3\n  const b = a + 1\n  if (b > 3) {\n    return b\n  }\n  return a\n}\n"
	os.WriteFile(filepath.Join(r.Dir, "a/x.ts"), []byte(x), 0o644)
	os.WriteFile(filepath.Join(r.Dir, "a/w.ts"), []byte("export function w(s) {\n  return s + 1\n}\n"), 0o644)
	for _, a := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "two"}} {
		cmd := exec.Command("git", a...)
		cmd.Dir = r.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	m := &both{}
	var lines []string
	b, err := Init(r, "HEAD", InitOptions{Asker: m, Yes: true, From: c0, MaxCalls: 1, Log: func(s string) { lines = append(lines, s) }})
	if err != nil {
		t.Fatal(err)
	}
	log := strings.Join(lines, "\n")
	if m.tree.calls != 0 {
		t.Errorf("the batched build ran %d calls after the change build used up --max-calls 1:\n%s", m.tree.calls, log)
	}
	skipped := false
	for _, e := range b.Meta.Skipped {
		skipped = skipped || (e.Name == "w" && strings.Contains(e.Reason, "--max-calls"))
	}
	if !skipped {
		t.Errorf("w was not left out at --max-calls: %+v\n%s", b.Meta.Skipped, log)
	}
	if out, _ := r.Run("for-each-ref", "refs/strata/pair/"); strings.TrimSpace(out) != "" {
		t.Errorf("init --from left a pair build: %s", out)
	}
	if r.Ref(TreeRef(c0)) != tree0 {
		t.Error("init --from rewrote the earlier tree")
	}
}

// A PR head that shares only braces with the function is not close.
func TestClosestHead(t *testing.T) {
	side := func(code ...string) builtHead {
		return builtHead{d: &levels.Data{Head: &levels.Side{S: 1, E: len(code), Code: code}}}
	}
	f := &baseline.Fn{S: 1, E: 4, Lines: []string{"function f() {", "  a()", "  b()", "}"}}
	if h := closestHead([]builtHead{side("function g() {", "  x()", "  y()", "}")}, f); h != nil {
		t.Error("a head sharing only a brace is close")
	}
	near := side("function f() {", "  a()", "  c()", "}")
	if h := closestHead([]builtHead{side("function g() {", "  x()", "}"), near}, f); h == nil || h.d != near.d {
		t.Error("the near head was not chosen")
	}
}

// commitAll commits every change in the work tree.
func commitAll(t *testing.T, dir, msg string) string {
	t.Helper()
	for _, a := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", msg}, {"rev-parse", "HEAD"}} {
		cmd := exec.Command("git", a...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		if a[0] == "rev-parse" {
			return strings.TrimSpace(string(out))
		}
	}
	return ""
}

// --from keeps the earlier tree's folders: a tree of a/ stays a tree of a/; an explicit --path with --from is refused,
// as the functions outside it would be dropped.
func TestInitFromKeepsPaths(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	if _, err := Init(r, c0, InitOptions{Asker: &treeModel{}, Yes: true, Paths: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r.Dir, "b/y.ts"), []byte("export function g(s) {\n  return s.length\n}\n"), 0o644)
	commitAll(t, r.Dir, "g")
	if _, err := Init(r, "HEAD", InitOptions{Asker: &both{}, Yes: true, From: c0, Paths: []string{"b"}}); err == nil {
		t.Error("--path with --from was accepted")
	}
	m := &both{}
	b, err := Init(r, "HEAD", InitOptions{Asker: m, Yes: true, From: c0})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Funcs) != 1 || b.Funcs[0].Fn != "f" || strings.Join(b.Meta.Paths, ",") != "a" || m.tree.calls != 0 {
		t.Errorf("functions %d, paths %v, calls %d", len(b.Funcs), b.Meta.Paths, m.tree.calls)
	}
}

// A tree written before trees recorded their file's blob still carries forward: the code is read from git.
func TestInitFromTreeWithoutBlobs(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	t0, err := Init(r, c0, InitOptions{Asker: &treeModel{}, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	objs, err := r.OpenObjects()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range t0.Funcs {
		d.Head.Blob = ""
	}
	t0.Parent = ""
	old, err := store.Write(objs, t0)
	objs.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetRef(TreeRef(c0), old); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r.Dir, "a/s.css"), []byte("a {}\n"), 0o644)
	commitAll(t, r.Dir, "css")
	m := &both{}
	var lines []string
	if _, err := Init(r, "HEAD", InitOptions{Asker: m, Yes: true, From: c0, Log: func(s string) { lines = append(lines, s) }}); err != nil {
		t.Fatal(err)
	}
	if log := strings.Join(lines, "\n"); !strings.Contains(log, "2 functions kept") || m.tree.calls+m.build.calls != 0 {
		t.Errorf("an old tree was not carried forward (%d calls):\n%s", m.tree.calls+m.build.calls, log)
	}
}

// --fn on a tree of some folders keeps the tree to those folders.
func TestInitFnKeepsPaths(t *testing.T) {
	r := treeRepo(t)
	if _, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Paths: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	b, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Fns: []string{"f", "g"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Funcs) != 1 || b.Funcs[0].Fn != "f" || strings.Join(b.Meta.Paths, ",") != "a" {
		t.Errorf("functions %d, paths %v", len(b.Funcs), b.Meta.Paths)
	}
}

// The head of a build with another --rule3 is not taken into the tree: the tree's lines follow one rule.
func TestInitFromSkipsOtherRuleHeads(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	if _, err := Init(r, c0, InitOptions{Asker: &both{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r.Dir, "b/y.ts"), []byte("export function g(s) {\n  const t = s.trim()\n  return t.length + 2\n}\n"), 0o644)
	head := commitAll(t, r.Dir, "g")
	if _, err := Build(r, c0, head, nil, Options{Asker: &both{}, NoUpper: true, Rule3: "hunk"}); err != nil {
		t.Fatal(err)
	}
	var lines []string
	if _, err := Init(r, head, InitOptions{Asker: &both{}, Yes: true, From: c0, Log: func(s string) { lines = append(lines, s) }}); err != nil {
		t.Fatal(err)
	}
	if log := strings.Join(lines, "\n"); !strings.Contains(log, "0 from builds of changes") {
		t.Errorf("a --rule3 hunk head was taken:\n%s", log)
	}
}

// relabel gives the tree of a commit other prompts, as if init had run with --prompts.
func relabel(t *testing.T, r *gitx.Repo, c string) {
	t.Helper()
	tb, err := readTree(r, c)
	if err != nil {
		t.Fatal(err)
	}
	objs, err := r.OpenObjects()
	if err != nil {
		t.Fatal(err)
	}
	defer objs.Close()
	tb.Meta.Prompts, tb.Parent = "other", ""
	id, err := store.Write(objs, tb)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetRef(TreeRef(c), id); err != nil {
		t.Fatal(err)
	}
}

// A tree's lines follow one set of prompts: --from and --fn refuse a tree written with other prompts.
func TestInitOtherPrompts(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	if _, err := Init(r, c0, InitOptions{Asker: &treeModel{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	relabel(t, r, c0)
	if _, err := Init(r, c0, InitOptions{Asker: &treeModel{}, Yes: true, Fns: []string{"g"}}); err == nil || !strings.Contains(err.Error(), "prompts") {
		t.Errorf("--fn on a tree of other prompts: %v", err)
	}
	os.WriteFile(filepath.Join(r.Dir, "a/s.css"), []byte("a {}\n"), 0o644)
	commitAll(t, r.Dir, "css")
	if _, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, From: c0}); err == nil || !strings.Contains(err.Error(), "prompts") {
		t.Errorf("--from a tree of other prompts: %v", err)
	}
}

// --from keeps the earlier tree's choice of tests and --max-lines, as it keeps its folders.
func TestInitFromKeepsTests(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	if _, err := Init(r, c0, InitOptions{Asker: &treeModel{}, Yes: true, Tests: true}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r.Dir, "a/s.css"), []byte("a {}\n"), 0o644)
	commitAll(t, r.Dir, "css")
	b, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, From: c0})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range b.Funcs {
		names = append(names, d.Fn)
	}
	if !slices.Contains(names, "k") || !b.Meta.Tests {
		t.Errorf("the test function was dropped: %v (tests %v)", names, b.Meta.Tests)
	}
}

// A tree written before trees recorded --tests (Tests false) keeps the test functions the command line asks for.
func TestInitFromOldTreeTests(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	tb, err := Init(r, c0, InitOptions{Asker: &treeModel{}, Yes: true, Tests: true})
	if err != nil {
		t.Fatal(err)
	}
	objs, err := r.OpenObjects()
	if err != nil {
		t.Fatal(err)
	}
	tb.Meta.Tests, tb.Parent = false, ""
	old, err := store.Write(objs, tb)
	objs.Close()
	if err != nil {
		t.Fatal(err)
	}
	r.SetRef(TreeRef(c0), old)
	os.WriteFile(filepath.Join(r.Dir, "a/s.css"), []byte("a {}\n"), 0o644)
	commitAll(t, r.Dir, "css")
	b, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, From: c0, Tests: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range b.Funcs {
		found = found || d.Fn == "k"
	}
	if !found {
		t.Error("--tests on an old tree dropped the test function")
	}
}

// A merge that changes no function (docs, config) reads no PR builds.
func TestInitFromNoChangeReadsNoBuilds(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	if _, err := Init(r, c0, InitOptions{Asker: &treeModel{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r.Dir, "README.md"), []byte("docs\n"), 0o644)
	commitAll(t, r.Dir, "docs")
	var lines []string
	b, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, From: c0, Log: func(s string) { lines = append(lines, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "builds of PRs are not read") || b.Meta.Calls != 0 {
		t.Errorf("a docs-only merge read PR builds or called the model:\n%s", strings.Join(lines, "\n"))
	}
}

// An empty side (start 0, no code) is not the code of a one-line function: it must not slice from -1.
func TestSameCodeEmptySide(t *testing.T) {
	lines := []string{"a", "b", "c"}
	if sameCode(&levels.Side{}, lines, 2, 2) {
		t.Fatal("an empty side matched a one-line function")
	}
	if !sameCode(&levels.Side{S: 2, E: 2, Code: lines}, lines, 2, 2) {
		t.Fatal("a side with the same line did not match")
	}
}
