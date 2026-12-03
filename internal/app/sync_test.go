package app

import (
	"fmt"
	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/store"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sync finds the newest ancestor with a tree and starts from it; a commit that already has a tree is left alone; with
// no tree anywhere it builds one in full.
func TestSync(t *testing.T) {
	r := treeRepo(t)
	commit := func(msg string) string {
		cmd := exec.Command("git", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qam", msg)
		cmd.Dir = r.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v %s", err, out)
		}
		c, _ := r.RevParse("HEAD")
		return c
	}
	sync := func() (string, *treeModel) {
		m := &treeModel{}
		var lines []string
		if _, err := Sync(r, "HEAD", InitOptions{Asker: m, Yes: true, Log: func(s string) { lines = append(lines, s) }}); err != nil {
			t.Fatal(err)
		}
		return strings.Join(lines, "\n"), m
	}
	c0, _ := r.RevParse("HEAD")

	// no tree anywhere: a full init
	log, m := sync()
	if !strings.Contains(log, "no earlier tree") || m.calls == 0 || r.Ref(TreeRef(c0)) == "" {
		t.Fatalf("no full init (%d calls):\n%s", m.calls, log)
	}
	// up to date: nothing to do
	if log, m = sync(); !strings.Contains(log, "already has a tree") || m.calls != 0 {
		t.Fatalf("a second sync did work (%d calls):\n%s", m.calls, log)
	}
	// two commits later (the middle one with no tree): from c0's tree, only g is built
	os.WriteFile(filepath.Join(r.Dir, "a/s.css"), []byte("a {}\n"), 0o644)
	commit("css")
	os.WriteFile(filepath.Join(r.Dir, "b/y.ts"), []byte("export function g(s) {\n  const t = s.trim()\n  return t.length + 1\n}\n"), 0o644)
	c2 := commit("g")
	log, _ = sync()
	if !strings.Contains(log, "from the tree of "+c0[:12]) || !strings.Contains(log, "1 functions kept") {
		t.Fatalf("not from c0's tree:\n%s", log)
	}
	if r.Ref(TreeRef(c2)) == "" {
		t.Fatal("no tree at HEAD")
	}
}

// In a shallow clone the ancestors with a tree may be cut off: sync says so, and does not build the whole tree.
func TestSyncShallow(t *testing.T) {
	r := treeRepo(t)
	if _, err := Init(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r.Dir, "a/s.css"), []byte("a {}\n"), 0o644)
	commitAll(t, r.Dir, "css")
	dir := filepath.Join(t.TempDir(), "clone")
	for _, a := range [][]string{{"clone", "-q", "--depth", "1", "file://" + r.Dir, dir}, {"-C", dir, "fetch", "-q", "origin", "refs/strata/*:refs/strata/*"}} {
		if out, err := exec.Command("git", a...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	m := &treeModel{}
	_, err := Sync(&gitx.Repo{Dir: dir}, "HEAD", InitOptions{Asker: m, Yes: true})
	if err == nil || !strings.Contains(err.Error(), "shallow") || m.calls != 0 {
		t.Errorf("sync in a shallow clone: %v (%d calls)", err, m.calls)
	}
}

// sync --path: the folders of a first tree; later syncs keep them (and do not refuse the flag).
func TestSyncPathTwice(t *testing.T) {
	r := treeRepo(t)
	for i := 0; i < 2; i++ {
		b, err := Sync(r, "HEAD", InitOptions{Asker: &both{}, Yes: true, Paths: []string{"a"}})
		if err != nil {
			t.Fatalf("sync %d: %v", i+1, err)
		}
		if strings.Join(b.Meta.Paths, ",") != "a" {
			t.Errorf("sync %d: paths %v", i+1, b.Meta.Paths)
		}
		os.WriteFile(filepath.Join(r.Dir, "a/s.css"), []byte(fmt.Sprintf("a { %d }\n", i)), 0o644)
		commitAll(t, r.Dir, "css")
	}
}

// A sync stopped by a limit leaves an unfinished tree; the next sync finishes it.
func TestSyncFinishesAPartialTree(t *testing.T) {
	r := treeRepo(t)
	if _, err := Sync(r, "HEAD", InitOptions{Asker: &both{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	// f changes (a build as a change, which uses the one call) and w is new (left out at --max-calls 1)
	x := "export function f(n) {\n  const a = n * 3\n  const b = a + 1\n  if (b > 3) {\n    return b\n  }\n  return a\n}\n"
	os.WriteFile(filepath.Join(r.Dir, "a/x.ts"), []byte(x), 0o644)
	os.WriteFile(filepath.Join(r.Dir, "a/w.ts"), []byte("export function w(s) {\n  return s + 1\n}\n"), 0o644)
	commitAll(t, r.Dir, "f and w")
	t.Setenv("STRATA_CACHE", filepath.Join(t.TempDir(), "cache"))
	var first []string
	b, err := Sync(r, "HEAD", InitOptions{Asker: &both{}, Yes: true, MaxCalls: 1, Log: func(s string) { first = append(first, s) }})
	if err != nil {
		t.Fatal(err)
	}
	unfinished := func(b *store.Build) int {
		n := 0
		for _, e := range b.Meta.Skipped {
			if strings.HasPrefix(e.Reason, "not built") {
				n++
			}
		}
		return n
	}
	if unfinished(b) == 0 {
		t.Fatalf("the limit left nothing out: %+v\n%s", b.Meta.Skipped, strings.Join(first, "\n"))
	}
	var lines []string
	b, err = Sync(r, "HEAD", InitOptions{Asker: &both{}, Yes: true, Log: func(s string) { lines = append(lines, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if b == nil || unfinished(b) != 0 {
		t.Errorf("the second sync did not finish the tree:\n%s", strings.Join(lines, "\n"))
	}
}

// After the built-in prompts change, the error says how to start a new tree.
func TestSyncOtherPrompts(t *testing.T) {
	r := treeRepo(t)
	c0, _ := r.RevParse("HEAD")
	if _, err := Init(r, c0, InitOptions{Asker: &treeModel{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	relabel(t, r, c0)
	os.WriteFile(filepath.Join(r.Dir, "a/s.css"), []byte("a {}\n"), 0o644)
	commitAll(t, r.Dir, "css")
	if _, err := Sync(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true}); err == nil || !strings.Contains(err.Error(), "git strata init ") {
		t.Errorf("sync on a tree of other prompts: %v", err)
	}
}

// A first tree stopped by a limit, with no tree before it: the next plain sync finishes it with its own folders and tests.
func TestSyncFinishesAFirstTree(t *testing.T) {
	r := treeRepo(t)
	w := "export function w(n) {\n  const a = n * 3\n  const b = a + 1\n  if (b > 3) {\n    return b\n  }\n  return a\n}\n"
	os.WriteFile(filepath.Join(r.Dir, "a/w.ts"), []byte(w), 0o644)
	commitAll(t, r.Dir, "w")
	t.Setenv("STRATA_CACHE", filepath.Join(t.TempDir(), "cache"))
	var first []string
	b, err := Sync(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Paths: []string{"a"}, Tests: true, ChunkLines: 1, Jobs: 1, MaxCalls: 1, Log: func(s string) { first = append(first, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if !unfinished(b) {
		t.Fatalf("the limit left nothing out: %+v\n%s", b.Meta.Skipped, strings.Join(first, "\n"))
	}
	var lines []string
	b, err = Sync(r, "HEAD", InitOptions{Asker: &treeModel{}, Yes: true, Log: func(s string) { lines = append(lines, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if b == nil || unfinished(b) || len(b.Meta.Paths) != 1 || b.Meta.Paths[0] != "a" || !b.Meta.Tests {
		t.Fatalf("the second sync did not finish the tree in its folders:\n%s", strings.Join(lines, "\n"))
	}
	for _, d := range b.Funcs {
		if !strings.HasPrefix(d.File, "a/") {
			t.Errorf("built outside the tree's folders: %s %s", d.File, d.Fn)
		}
	}
}
