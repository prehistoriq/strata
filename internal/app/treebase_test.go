package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/engine"
	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/store"
)

// sideText is a side's lines at levels 3, 2 and 1, for comparing two builds.
func sideText(s *levels.Side) string {
	var b strings.Builder
	for _, k := range []int{3, 2, 1} {
		for _, l := range s.Levels[k] {
			b.WriteString(strings.Repeat("  ", l.Indent) + engine.Untag(l.Text) + "\n")
		}
		b.WriteString("--\n")
	}
	return b.String()
}

// A PR's base side is read from the tree of its base commit: the build keeps the tree's lines where they pass the
// rules, rebuilds the rest, and writes the upgraded function back into the tree. A second PR on the same base then
// reads the same base, word for word, even with no cached answers.
func TestPRBaseFromTree(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STRATA_CACHE", filepath.Join(dir, "cache1"))
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(filepath.Join(repo, "src"), 0o755)
	git(t, repo, "init", "-q")
	write := func(stmt2, stmt7 string) {
		src := `export function checkout(cart: Cart, user: User) {
  const items = cart.items.filter((it) => it.qty > 0)
  ` + stmt2 + `
  const subtotal = items.reduce((s, it) => s + it.price * it.qty, 0)
  const discount = user.member ? subtotal * 0.1 : 0
  const shipping = subtotal > 50 ? 0 : 5
  const tax = (subtotal - discount) * cart.taxRate
  ` + stmt7 + `
  return { items, total, shipping }
}
`
		os.WriteFile(filepath.Join(repo, "src/cart.ts"), []byte(src), 0o644)
	}
	stmt2, stmt7 := "if (items.length === 0) throw new EmptyCart()", "const total = subtotal - discount + shipping + tax"
	write(stmt2, stmt7)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "base")
	base := git(t, repo, "rev-parse", "HEAD")
	r := &gitx.Repo{Dir: repo}
	if _, err := Init(r, base, InitOptions{Asker: &treeModel{}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	tree1 := r.Ref(TreeRef(base))

	// PR 1 changes one statement
	write("if (items.length === 0) return null", stmt7)
	git(t, repo, "commit", "-qam", "pr 1")
	head1 := git(t, repo, "rev-parse", "HEAD")
	var log bytes.Buffer
	f := &drift{}
	b1, err := Build(r, base, head1, &store.PRRef{Host: "github.com", Owner: "o", Repo: "r", Number: 1}, Options{Asker: f, Log: &log, NoUpper: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if !strings.Contains(log.String(), "base from the tree "+tree1[:12]) {
		t.Errorf("the build did not read its base from the tree:\n%s", log.String())
	}
	// the tree now holds the upgraded base: a new commit on the old tree
	tree2 := r.Ref(TreeRef(base))
	if tree2 == tree1 {
		t.Fatalf("the tree was not updated\n%s", log.String())
	}
	if p := git(t, repo, "log", "-1", "--format=%P", tree2); p != tree1 {
		t.Errorf("the updated tree's parent is %q, want %s", p, tree1)
	}
	objs, err := r.OpenObjects()
	if err != nil {
		t.Fatal(err)
	}
	defer objs.Close()
	tb, err := store.Read(objs, tree2)
	if err != nil {
		t.Fatal(err)
	}
	_, g1, err := Load(r, base+".."+head1)
	if err != nil {
		t.Fatal(err)
	}
	if len(tb.Funcs) != 1 || len(g1.Funcs) != 1 || tb.Funcs[0].Status != "new" {
		t.Fatalf("functions: tree %d, build %d", len(tb.Funcs), len(g1.Funcs))
	}
	if got, want := sideText(tb.Funcs[0].Head), sideText(g1.Funcs[0].Base); got != want {
		t.Errorf("the tree's function is not the build's base side:\ntree:\n%s\nbuild base:\n%s", got, want)
	}
	for _, ls := range tb.Funcs[0].Head.Levels {
		for _, l := range ls {
			if engine.Untag(l.Text) != l.Text {
				t.Errorf("the tree keeps a PR's note: %q", l.Text)
			}
		}
	}
	_ = b1
	// a rebuild of PR 1 that reads the same base writes no new tree commit
	if _, err := Build(r, base, head1, &store.PRRef{Host: "github.com", Owner: "o", Repo: "r", Number: 1}, Options{Asker: f, Log: &log, NoUpper: true}); err != nil {
		t.Fatal(err)
	}
	if now := r.Ref(TreeRef(base)); now != tree2 {
		t.Errorf("a rebuild with the same base moved the tree\n%s", log.String())
	}
	// a build with another --rule3 does not write its base sides into the tree
	log.Reset()
	if _, err := Build(r, base, head1, nil, Options{Asker: f, Log: &log, NoUpper: true, Rule3: "hunk"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "prompts or --rule3 differ") || r.Ref(TreeRef(base)) != tree2 {
		t.Errorf("a --rule3 hunk build wrote to the tree\n%s", log.String())
	}

	// PR 2, on the same base, with no cached answers (another machine, say): the same base, word for word
	t.Setenv("STRATA_CACHE", filepath.Join(dir, "cache2"))
	git(t, repo, "checkout", "-q", base)
	write(stmt2, "const total = Math.round(subtotal - discount + shipping + tax)")
	git(t, repo, "commit", "-qam", "pr 2")
	head2 := git(t, repo, "rev-parse", "HEAD")
	log.Reset()
	if _, err := Build(r, base, head2, &store.PRRef{Host: "github.com", Owner: "o", Repo: "r", Number: 2}, Options{Asker: f, Log: &log, NoUpper: true}); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	_, g2, err := Load(r, base+".."+head2)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sideText(g2.Funcs[0].Base), sideText(g1.Funcs[0].Base); got != want {
		t.Errorf("two PRs on one base read the base differently:\nPR 2:\n%s\nPR 1:\n%s\n%s", got, want, log.String())
	}
	// and with --fresh, the tree is not read
	log.Reset()
	if _, err := Build(r, base, head2, nil, Options{Asker: f, Log: &log, NoUpper: true, Fresh: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log.String(), "base from the tree") {
		t.Errorf("--fresh read the tree:\n%s", log.String())
	}
}
