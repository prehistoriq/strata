package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
)

// shareSetup is a remote and two clones of it, a and b, at the commits c0 <- c1 <- c2 of main.
func shareSetup(t *testing.T) (remote string, a, b *gitx.Repo, c []string) {
	t.Helper()
	dir := t.TempDir()
	run := func(in string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		cmd.Dir = in
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	remote = filepath.Join(dir, "remote.git")
	run(dir, "init", "-q", "--bare", "-b", "main", remote)
	run(dir, "clone", "-q", remote, "a")
	for i := 0; i < 3; i++ {
		run(filepath.Join(dir, "a"), "commit", "-q", "--allow-empty", "-m", "c")
		c = append(c, run(filepath.Join(dir, "a"), "rev-parse", "HEAD"))
	}
	run(filepath.Join(dir, "a"), "push", "-q", "origin", "main")
	run(dir, "clone", "-q", remote, "b")
	return remote, &gitx.Repo{Dir: filepath.Join(dir, "a")}, &gitx.Repo{Dir: filepath.Join(dir, "b")}, c
}

// build stands in for a strata build: a commit on top of parent ("" for a first build), stored at ref.
func build(t *testing.T, r *gitx.Repo, ref, parent, msg string) string {
	t.Helper()
	args := []string{"commit-tree", EmptyTree, "-m", msg}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	cmd := exec.Command("git", append([]string{"-C", r.Dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(out))
	if err := r.SetRef(ref, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func states(ms []Moved) map[string]string {
	s := map[string]string{}
	for _, m := range ms {
		s[m.Ref] = m.State
	}
	return s
}

var quiet = func(string, ...any) {}

// One machine builds and pushes; another fetches what it needs: the tree of the newest ancestor, and the PR builds.
func TestFetchTakesTheNearestTreeAndThePRBuilds(t *testing.T) {
	_, a, b, c := shareSetup(t)
	pr := "refs/strata/pr/github/o/r/7"
	build(t, a, TreeRef(c[0]), "", "tree 0")
	t1 := build(t, a, TreeRef(c[1]), "", "tree 1")
	p1 := build(t, a, pr, "", "pr 1")
	ms, err := Push(a, "origin")
	if err != nil {
		t.Fatal(err)
	}
	if s := states(ms); s[TreeRef(c[0])] != "pushed" || s[TreeRef(c[1])] != "pushed" || s[pr] != "pushed" {
		t.Fatalf("push: %v", s)
	}
	// b is at c2, which has no tree: it takes c1's, the newest ancestor's, not c0's, and says sync builds c2's
	var logged []string
	ms, err = Fetch(b, "origin", c[2], func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) })
	if err != nil {
		t.Fatal(err)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "git strata sync "+c[2]) {
		t.Fatalf("fetch of an ancestor's tree logged %q", logged)
	}
	if out, _ := b.Run("for-each-ref", stageNS); out != "" {
		t.Fatalf("fetch left staged refs: %s", out)
	}
	// the user's FETCH_HEAD is not strata's to write
	if _, err := os.Stat(filepath.Join(b.Dir, ".git", "FETCH_HEAD")); err == nil {
		t.Fatal("fetch wrote FETCH_HEAD")
	}
	if s := states(ms); len(s) != 2 || s[TreeRef(c[1])] != "fetched" || s[pr] != "fetched" {
		t.Fatalf("fetch: %v", s)
	}
	if b.Ref(TreeRef(c[1])) != t1 || b.Ref(pr) != p1 || b.Ref(TreeRef(c[0])) != "" {
		t.Fatal("the refs are not the remote's")
	}
	// nothing new: everything current
	if ms, _ = Fetch(b, "origin", c[2], quiet); states(ms)[pr] != "current" {
		t.Fatalf("second fetch: %v", states(ms))
	}
	if ms, _ = Push(b, "origin"); len(ms) != 2 || states(ms)[pr] != "current" {
		t.Fatalf("push of what came from the remote: %v", ms)
	}
}

// A rebuild on the remote's build is a fast-forward: push sends it and fetch takes it. A rebuild here that is not
// pushed yet is kept by fetch.
func TestPushAndFetchFastForward(t *testing.T) {
	_, a, b, c := shareSetup(t)
	tree := TreeRef(c[2])
	t0 := build(t, a, tree, "", "tree")
	Push(a, "origin")
	Fetch(b, "origin", c[2], quiet)
	// b's PR build writes upgraded base sides back: a new commit on the tree
	t1 := build(t, b, tree, t0, "write-back")
	if ms, _ := Fetch(b, "origin", c[2], quiet); states(ms)[tree] != "kept" || b.Ref(tree) != t1 {
		t.Fatalf("fetch did not keep the local write-back: %v", ms)
	}
	if ms, _ := Push(b, "origin"); states(ms)[tree] != "pushed" {
		t.Fatalf("push: %v", ms)
	}
	if ms, _ := Fetch(a, "origin", c[2], quiet); states(ms)[tree] != "updated" || a.Ref(tree) != t1 {
		t.Fatalf("a did not fast-forward: %v", ms)
	}
}

// Two machines build the same tree: the first push stays; the second is skipped, never forced, and fetch takes the
// first one on the second machine too.
func TestTheFirstPushWins(t *testing.T) {
	_, a, b, c := shareSetup(t)
	tree := TreeRef(c[2])
	ta := build(t, a, tree, "", "a's tree")
	tb := build(t, b, tree, "", "b's tree")
	if ms, _ := Push(a, "origin"); states(ms)[tree] != "pushed" {
		t.Fatalf("a: %v", ms)
	}
	ms, err := Push(b, "origin")
	if err != nil {
		t.Fatal(err)
	}
	if s := states(ms); s[tree] != "skipped" || !strings.Contains(ms[0].Why, "fetch") {
		t.Fatalf("b: %+v", ms)
	}
	ms, _ = Fetch(b, "origin", c[2], quiet)
	if states(ms)[tree] != "replaced" || b.Ref(tree) != ta {
		t.Fatalf("b kept its own: %v (b has %s, a pushed %s, b built %s)", ms, b.Ref(tree), ta, tb)
	}
	// the dropped build has no reflog, so its id must reach the user to stay recoverable
	if !strings.Contains(ms[0].Why, tb) {
		t.Fatalf("replaced does not name the dropped build %s: %+v", tb, ms[0])
	}
	// and a build on top of the winner goes through
	build(t, b, tree, ta, "write-back")
	if ms, _ := Push(b, "origin"); states(ms)[tree] != "pushed" {
		t.Fatalf("b after fetch: %v", ms)
	}
}

// Between b's fetch and push, a pushes a rebuild: git refuses b's push, and push says so instead of forcing it.
func TestPushRefusedByARace(t *testing.T) {
	remote, a, b, c := shareSetup(t)
	tree := TreeRef(c[2])
	t0 := build(t, a, tree, "", "tree")
	Push(a, "origin")
	Fetch(b, "origin", c[2], quiet)
	build(t, b, tree, t0, "b's write-back")
	// a's rebuild reaches the remote while b still thinks it has t0
	ta := build(t, a, tree, t0, "a's write-back")
	Push(a, "origin")
	rr := &gitx.Repo{Dir: remote}
	if rr.Ref(tree) != ta {
		t.Fatal("a's push did not land")
	}
	ms, err := Push(b, "origin")
	if err != nil {
		t.Fatal(err)
	}
	if s := states(ms)[tree]; s != "skipped" && s != "refused" {
		t.Fatalf("b's push: %+v", ms)
	}
	if rr.Ref(tree) != ta {
		t.Fatal("b's push replaced a's")
	}
}

// When git itself refuses a ref (here a hook on the remote; in life a push that lost a race after the listing),
// push reports it refused, with git's reason, and leaves the remote's ref alone.
func TestPushReportsWhatGitRefused(t *testing.T) {
	remote, a, _, c := shareSetup(t)
	hook := filepath.Join(remote, "hooks", "pre-receive")
	if err := exec.Command("sh", "-c", "printf '#!/bin/sh\\nexit 1\\n' > "+hook+" && chmod +x "+hook).Run(); err != nil {
		t.Fatal(err)
	}
	tree := TreeRef(c[2])
	build(t, a, tree, "", "tree")
	ms, err := Push(a, "origin")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].State != "refused" || ms[0].Why == "" {
		t.Fatalf("push: %+v", ms)
	}
	if (&gitx.Repo{Dir: remote}).Ref(tree) != "" {
		t.Fatal("the refused ref is on the remote")
	}
}

// With no tree on the remote, fetch still lists the PR builds in order.
func TestFetchSortsThePRBuildsWithNoTree(t *testing.T) {
	_, a, b, c := shareSetup(t)
	for _, n := range []string{"3", "1", "2", "5", "4"} {
		build(t, a, prNS+"github/o/r/"+n, "", "pr "+n)
	}
	if _, err := Push(a, "origin"); err != nil {
		t.Fatal(err)
	}
	ms, err := Fetch(b, "origin", c[2], quiet)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(ms); i++ {
		if ms[i-1].Ref > ms[i].Ref {
			t.Fatalf("not in order: %v", ms)
		}
	}
	if len(ms) != 5 {
		t.Fatalf("want 5 PR builds, got %v", ms)
	}
}

// A remote whose fetch config maps refs/strata/* (the old way to share builds) does not let git move the local refs
// behind fetch's back: a write-back here is still kept.
func TestFetchIgnoresTheRemotesFetchConfig(t *testing.T) {
	_, a, b, c := shareSetup(t)
	tree := TreeRef(c[2])
	t0 := build(t, a, tree, "", "tree")
	Push(a, "origin")
	Fetch(b, "origin", c[2], quiet)
	if _, err := b.Run("config", "--add", "remote.origin.fetch", "+refs/strata/*:refs/strata/*"); err != nil {
		t.Fatal(err)
	}
	t1 := build(t, b, tree, t0, "write-back")
	ms, err := Fetch(b, "origin", c[2], quiet)
	if err != nil {
		t.Fatal(err)
	}
	if states(ms)[tree] != "kept" || b.Ref(tree) != t1 {
		t.Fatalf("the remote's fetch config moved the local write-back: %v (b has %s, built %s)", ms, b.Ref(tree), t1)
	}
}

// A push of more refs than one git push sends goes out in batches, and every ref is reported.
func TestPushSendsInBatches(t *testing.T) {
	defer func(n int) { pushBatch = n }(pushBatch)
	pushBatch = 2
	_, a, b, c := shareSetup(t)
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		build(t, a, prNS+"github/o/r/"+n, "", "pr "+n)
	}
	ms, err := Push(a, "origin")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.State != "pushed" {
			t.Fatalf("batched push: %+v", ms)
		}
	}
	if ms, _ = Fetch(b, "origin", c[2], quiet); len(ms) != 5 {
		t.Fatalf("the remote has %d of the 5 PR builds: %v", len(ms), ms)
	}
}
