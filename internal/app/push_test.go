package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/store"
)

// drift answers like fake, but a rewrite keeps each lower line's text and marks it with the call ("… (v3)"), as a
// model may word a line differently every time: a line that is not kept from an earlier build reads differently.
type drift struct{ fake }

var reNote = regexp.MustCompile(`\s{2,}⟨.*$`)
var reLower = regexp.MustCompile(`(?m)^\s*(\d+)  (.*)$`)

func (d *drift) Ask(prompt string) (string, float64, error) {
	i := max(strings.LastIndex(prompt, "\nP3:\n"), strings.LastIndex(prompt, "\nP2:\n"))
	if i < 0 || strings.Contains(prompt, "mapping slot id to phrase") {
		return d.fake.Ask(prompt)
	}
	d.calls++
	var out []map[string]any
	for k, m := range reLower.FindAllStringSubmatch(prompt[i:], -1) {
		out = append(out, map[string]any{"from": k, "to": k, "indent": 0, "text": fmt.Sprintf("%s (v%d)", strings.TrimSpace(reNote.ReplaceAllString(m[2], "")), d.calls)})
	}
	b, _ := json.Marshal(out)
	return string(b), 0.01, nil
}

// covered is the text of each line at level k, by the texts of the lower lines it covers: the same key in two builds
// is a line over the same lower lines.
func covered(s *levels.Side, k int) map[string]string {
	out, dupes := map[string]string{}, map[string]bool{}
	lower := s.Levels[k+1]
	for _, l := range s.Levels[k] {
		if l.From < 0 || l.To >= len(lower) {
			continue
		}
		var parts []string
		for _, x := range lower[l.From : l.To+1] {
			parts = append(parts, fmt.Sprintf("%d|%s", x.Indent, x.Text))
		}
		key := strings.Join(parts, "\n")
		if _, dup := out[key]; dup {
			dupes[key] = true
		}
		out[key] = l.Text
	}
	for k := range dupes { // two lines over the same text: ambiguous, not compared
		delete(out, k)
	}
	return out
}

// A new commit pushed to a PR is a new pair, but the build of the PR's last head is its parent: the lines that cover
// what the push did not change keep their words at every level.
func TestPushKeepsPRWording(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STRATA_CACHE", filepath.Join(dir, "cache"))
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
	write("if (items.length === 0) throw new EmptyCart()", "const total = subtotal - discount + shipping + tax")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "base")
	base := git(t, repo, "rev-parse", "HEAD")
	write("if (items.length === 0) return null", "const total = subtotal - discount + shipping + tax")
	git(t, repo, "commit", "-qam", "first push")
	head1 := git(t, repo, "rev-parse", "HEAD")
	write("if (items.length === 0) return null", "const total = Math.round(subtotal - discount + shipping + tax)")
	git(t, repo, "commit", "-qam", "second push")
	head2 := git(t, repo, "rev-parse", "HEAD")

	r := &gitx.Repo{Dir: repo}
	pr := &store.PRRef{Host: "github.com", Owner: "o", Repo: "r", Number: 7}
	f := &drift{}
	var log bytes.Buffer
	b1, err := Build(r, base, head1, pr, Options{Asker: f, Log: &log, NoUpper: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	b2, err := Build(r, base, head2, pr, Options{Asker: f, Log: &log, NoUpper: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if parent := git(t, repo, "log", "-1", "--format=%P", b2.Commit); parent != b1.Commit {
		t.Errorf("the second build's parent is %s, want the PR's earlier build %s\n%s", parent, b1.Commit, log.String())
	}
	_, g1, err := Load(r, base+".."+head1)
	if err != nil {
		t.Fatal(err)
	}
	_, g2, err := Load(r, base+".."+head2)
	if err != nil {
		t.Fatal(err)
	}
	if len(g1.Funcs) != 1 || len(g2.Funcs) != 1 {
		t.Fatalf("functions: %d and %d", len(g1.Funcs), len(g2.Funcs))
	}
	h1, h2 := g1.Funcs[0].Head, g2.Funcs[0].Head
	for _, k := range []int{2, 1} {
		before, after := covered(h1, k), covered(h2, k)
		same := 0
		for key, text := range before {
			if t2, ok := after[key]; ok {
				same++
				if t2 != text {
					t.Errorf("level %d: a line over unchanged lines was %q, now %q", k, text, t2)
				}
			}
		}
		if k == 2 && same == 0 {
			t.Fatalf("level 2: no line covers the same lines in both builds\n1: %v\n2: %v", before, after)
		}
	}
}
