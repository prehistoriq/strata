package inspect

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
)

const base = `export function checkoutTotal(cart: Cart, coupon?: Coupon): number {
  let total = 0;
  for (const item of cart.items) {
    total += item.price * item.qty;
  }
  if (coupon) {
    total -= total * coupon.percent / 100;
  }
  return Math.round(total * 100) / 100;
}

export function unchanged(a: number) {
  return a + 1;
}
`

const head = `export function checkoutTotal(cart: Cart, coupon?: Coupon): number {
  let total = 0;
  for (const item of cart.items) {
    if (item.qty <= 0) continue;
    total += item.price * item.qty;
  }
  if (coupon && total >= coupon.minTotal) {
    total -= total * coupon.percent / 100;
  }
  return Math.round(total * 100) / 100;
}

export function unchanged(a: number) {
  return a + 1;
}

export function fresh() {
  return 1;
}
`

func TestParse(t *testing.T) {
	p, err := Parse("src/checkout.ts", head, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Language != "typescript" || len(p.Functions) != 3 {
		t.Fatalf("%s, %d functions", p.Language, len(p.Functions))
	}
	f := p.Functions[0]
	if f.Fn.Name != "checkoutTotal" || f.Fn.S != 1 || f.Fn.E != 11 || len(f.Slots) == 0 {
		t.Fatalf("%+v, %d slots", f.Fn, len(f.Slots))
	}
	var kinds []string
	for _, s := range f.Slots {
		kinds = append(kinds, s.Kind)
	}
	if got := strings.Join(kinds, " "); got != "run loop guard run if run return" {
		t.Errorf("slots: %s", got)
	}
	// --fn keeps one function and only the names inside it
	one, err := Parse("src/checkout.ts", head, []string{"fresh"})
	if err != nil {
		t.Fatal(err)
	}
	if len(one.Functions) != 1 || one.In(2) || !one.In(18) {
		t.Errorf("--fn fresh: %d functions, In(2)=%v", len(one.Functions), one.In(2))
	}
	if _, err := Parse("src/checkout.ts", head, []string{"nope"}); err == nil {
		t.Error("an unknown function is an error")
	}
	if _, err := Parse("README.md", "# x", nil); err == nil {
		t.Error("an unsupported file is an error")
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestDiffOf(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	file := filepath.Join(dir, "src", "checkout.ts")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte(base), 0o644)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-qm", "base")
	os.WriteFile(file, []byte(head), 0o644)
	git(t, dir, "commit", "-qam", "head")

	d, err := DiffOf(&gitx.Repo{Dir: dir}, "HEAD~1", "HEAD", nil)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]*FnDiff{}
	for _, f := range d.Functions {
		by[f.Name] = f
	}
	if len(d.Functions) != 2 || by["checkoutTotal"] == nil || by["fresh"] == nil {
		t.Fatalf("functions: %v (unchanged must not be listed)", by)
	}
	c := by["checkoutTotal"]
	if c.Status != "changed" || c.Base == nil || c.Head == nil {
		t.Fatalf("%+v", c)
	}
	if fmt.Sprint(c.Added) != "[4 7]" || fmt.Sprint(c.Deleted) != "[6]" {
		t.Errorf("added %v deleted %v", c.Added, c.Deleted)
	}
	if c.H2B[5] != 4 || c.P2B[7] != 6 {
		t.Errorf("h2b[5]=%d p2b[7]=%d", c.H2B[5], c.P2B[7])
	}
	if len(c.Spans.Head) == 0 || !strings.Contains(strings.Join(c.Spans.Head[0].Toks, " "), "minTotal") {
		t.Errorf("head spans %+v", c.Spans.Head)
	}
	if f := by["fresh"]; f.Status != "new" || f.Base != nil || f.Head == nil || len(f.Deleted) != 0 {
		t.Errorf("fresh: %+v", f)
	}
	if _, err := DiffOf(&gitx.Repo{Dir: dir}, "HEAD~1", "HEAD", []string{"unchanged"}); err == nil {
		t.Error("asking for an unchanged function is an error")
	}
}
