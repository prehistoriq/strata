package discover

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// commit writes the files (an empty text deletes one) and commits them.
func commit(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if text == "" {
			os.Remove(p)
			continue
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-qm", "x")
}

// A function that moves out of a file renamed from a path no language reads is one changed function.
func TestMoveFromUnreadPath(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	rest := ""
	for _, n := range strings.Fields("a b c d e f g h") {
		rest += "export function " + n + "(x) {\n  const y = x + 1;\n  return y * 2;\n}\n"
	}
	mv := "export function mv(x) {\n  const total = x.total;\n  const tax = total * 2;\n  return total + tax;\n}\n"
	commit(t, dir, map[string]string{"old.es6": rest + mv})
	commit(t, dir, map[string]string{"old.es6": "", "old.js": rest, "b.js": strings.Replace(mv, "* 2", "* 3", 1)})
	plan, err := Find(&gitx.Repo{Dir: dir}, "HEAD~1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Targets) != 1 || plan.Targets[0].Name != "mv" || plan.Targets[0].Status != "changed" || !plan.Targets[0].File.Moved {
		for _, x := range plan.Targets {
			t.Errorf("%s %s in %s", x.Name, x.Status, x.File.Path)
		}
	}
}

// Functions of two languages do not pair: not in a move, not in a rename from one language to the other.
func TestTwoLanguages(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	body := "\n\tconst1 := 1\n\tconst2 := 2\n\tconst3 := 3\n\tconst4 := 4\n"
	mv := "export function mv(x) {\n  const total = x.total;\n  const tax = total * 2;\n  return total + tax;\n}\n"
	commit(t, dir, map[string]string{
		"a.js": mv + "export function stay() { return 1; }\n",
		"x.js": "function same() {" + body + "}\n",
		"y.js": "function gone() {\n  return 1;\n}\nfunction left() {}\n"})
	commit(t, dir, map[string]string{
		"a.js": "export function stay() { return 1; }\n", "b.js": strings.Replace(mv, "* 2", "* 3", 1), "c.go": "package c\n\nfunc mv() {}\n",
		"x.js": "", "x.go": "func same() {" + body + "}\n",
		"y.js": "function left() {}\n", "z.go": "package z\n\nfunc gone() {}\n"})
	plan, err := Find(&gitx.Repo{Dir: dir}, "HEAD~1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, x := range plan.Targets {
		got[x.Name+" "+x.Status+" "+x.File.Path] = true
	}
	for _, w := range []string{"mv changed b.js", "mv new c.go", "same deleted x.js", "same new x.go", "gone deleted y.js", "gone new z.go"} {
		if !got[w] {
			t.Errorf("no %q in %v", w, got)
		}
	}
	if len(got) != 6 {
		t.Errorf("%v", got)
	}
}

// A submodule whose path looks like a source file is listed, not read.
func TestSubmodule(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package p\n\nfunc f() {\n\ta()\n}\n"), 0o644)
	run("add", ".")
	run("commit", "-qm", "base")
	sha := strings.Repeat("1", 40) // as in a clone without the submodule
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package p\n\nfunc f() {\n\tb()\n}\n"), 0o644)
	run("add", ".")
	run("update-index", "--add", "--cacheinfo", "160000,"+sha+",vend/discord.py")
	run("commit", "-qm", "head")
	p, err := Find(&gitx.Repo{Dir: dir}, "HEAD~1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Targets) != 1 || p.Targets[0].Name != "f" || len(p.Unsupported) != 1 || p.Unsupported[0].File != "vend/discord.py" {
		t.Errorf("%+v %+v", p.Targets, p.Unsupported)
	}
	// and one that the change removes
	if p, err = Find(&gitx.Repo{Dir: dir}, "HEAD", "HEAD~1"); err != nil || len(p.Unsupported) != 1 {
		t.Errorf("%v %+v", err, p)
	}
}

// A Python statement that only moves into or out of a block is a change; in Go it is layout.
func TestIndentation(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write := func(name, src string) { os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644) }
	run("init", "-q")
	write("a.py", "def f(a):\n    if a:\n        g()\n        save(a)\n")
	write("b.go", "package p\n\nfunc f() {\n\ta()\n}\n")
	run("add", ".")
	run("commit", "-qm", "base")
	write("a.py", "def f(a):\n    if a:\n        g()\n    save(a)\n")
	write("b.go", "package p\n\nfunc f() {\n\t\ta()\n}\n")
	run("commit", "-qam", "head")
	p, err := Find(&gitx.Repo{Dir: dir}, "HEAD~1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Targets) != 1 || p.Targets[0].File.Path != "a.py" || !p.Targets[0].File.Map.Added[4] || p.Targets[0].File.Map.Added[3] {
		t.Errorf("%+v", p.Targets)
	}
}

// What a Python line is moved by: another block around it, not its white space.
func TestMovedLines(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q")
	for i, c := range []struct {
		name, base, head string
		added            []int
		deleted          []int
	}{
		{"out of an if", "def f(a):\n    if a:\n        g()\n        save(a)\n", "def f(a):\n    if a:\n        g()\n    save(a)\n", []int{4}, []int{4}},
		{"into the else (git's own diff)", "def f(a):\n    if a:\n        g()\n        h()\n    else:\n        k()\n", "def f(a):\n    if a:\n        g()\n    else:\n        h()\n        k()\n", []int{5}, []int{4}},
		{"a whole block out of a loop", "def f(a):\n    for x in a:\n        g(x)\n        if x:\n            h(x)\n", "def f(a):\n    for x in a:\n        g(x)\n    if x:\n        h(x)\n", []int{4}, []int{4}},
		{"out of an if with another condition", "def f(a):\n    if a:\n        g()\n        save(a)\n", "def f(a):\n    if a > 1:\n        g()\n    save(a)\n", []int{2, 4}, []int{2, 4}},
		{"a comment above a changed head", "def f(u):\n    if u.ok:\n        g()\n        save(u)\n", "def f(u):\n    # why\n    if u.ok2:\n        g()\n    save(u)\n", []int{2, 3, 5}, []int{2, 4}},
		{"a head over two lines", "def f(u):\n    if u.ok and u.b:\n        g()\n        save(u)\n", "def f(u):\n    if (u.ok and\n            u.b):\n        g()\n    save(u)\n", []int{2, 3, 5}, []int{2, 4}},
		{"a statement becomes a head", "def f(p):\n    h = open(p)\n    g(h)\n    done(p)\n", "def f(p):\n    with open(p) as h:\n        g(h)\n        done(p)\n", []int{2}, []int{2}},
		{"a run, and a deleted line after it", "def f(a):\n    if a:\n        g(a)\n        h(a)\n        k(a)\n        gone(a)\n", "def f(a):\n    if a:\n        g(a)\n    h(a)\n    k(a)\n", []int{4, 5}, []int{4, 5, 6}},
		{"a moved line above a change", "def f(a):\n    if a:\n        g(a)\n        h(a)\n    k(a)\n    l(a)\n", "def f(a):\n    if a:\n        g(a)\n    h(a)\n    k(a)\n    m(a)\n", []int{4, 6}, []int{4, 6}},
		{"an early return", "def f(u):\n    if u.active:\n        a = load(u)\n        for x in a:\n            send(x)\n        log(a)\n    return u\n", "def f(u):\n    if not u.active:\n        return u\n    a = load(u)\n    for x in a:\n        send(x)\n    log(a)\n    return u\n", []int{2, 3}, []int{2}},
		{"an early continue", "def f(u):\n    for x in u:\n        if x.ok:\n            g(x)\n            h(x)\n", "def f(u):\n    for x in u:\n        if not x.ok:\n            continue\n        g(x)\n        h(x)\n", []int{3, 4}, []int{3}},
		{"two heads for one", "def f(u):\n    if u.ok:\n        g(u)\n        h(u)\n    k(u)\n", "def f(u):\n    if u.a:\n        z(u)\n    if u.ok and u.b:\n        g(u)\n    h(u)\n    k(u)\n", []int{2, 3, 4, 6}, []int{2, 4}},
		{"a changed def without its with", "def f(a):\n    log(a)\n    open(a)\n    with lock:\n        g(a)\n        h(a)\n        k(a)\n    close(a)\n", "def f(a, b):\n    log(a)\n    open(a)\n    g(a)\n    h(a)\n    k(a)\n    close(a)\n", []int{1}, []int{1, 4}},
		{"a changed def without its with, and two lines more in it", "def f(a):\n    log(a)\n    with lock:\n        g(a)\n        h(a)\n        k(a)\n", "def f(a, b):\n    log(a)\n    g(a)\n    h(a)\n    k(a)\n", []int{1}, []int{1, 3}},
		{"a changed if without its inner if", "def f(a):\n    if a:\n        log(a)\n        if z:\n            g(a)\n            h(a)\n", "def f(a):\n    if b:\n        log(a)\n        g(a)\n        h(a)\n", []int{2}, []int{2, 4}},
		{"wrapped", "def f(order):\n    g()\n    h()\n    return order\n", "def f(order):\n    if order:\n        g()\n        h()\n        return order\n", []int{2}, nil},
		{"unwrapped", "def f(a):\n    if a:\n        g()\n        h()\n", "def f(a):\n    g()\n    h()\n", nil, []int{2}},
		{"into a class", "def f(self):\n    g()\n", "class A:\n    def f(self):\n        g()\n", []int{1}, nil},
		{"tabs", "def f(a):\n\tif a:\n\t\tg()\n", "def f(a):\n    if a:\n        g()\n", nil, nil},
		{"layout", "def f(a):\n    g(a,\n      b)\n    x=1\n", "def f(a):\n    g(a,\n            b)\n    x = 1\n", nil, nil},
		{"a one-line if", "def f(a):\n    if a: g()\n    h()\n", "def f(a):\n    h()\n", nil, []int{2}},
		{"a comment", "def f(a):\n    if a:\n        g()\n        # note\n    h()\n", "def f(a):\n    if a:\n        g()\n    # note\n    h()\n", nil, nil},
	} {
		path := fmt.Sprintf("a%d.py", i)
		os.WriteFile(filepath.Join(dir, path), []byte(c.base), 0o644)
		run("add", ".")
		run("commit", "-qm", "base")
		os.WriteFile(filepath.Join(dir, path), []byte(c.head), 0o644)
		run("commit", "-qam", "head")
		f := &File{Path: path, OldPath: path, Status: "M"}
		if err := load(&gitx.Repo{Dir: dir}, "HEAD~1", "HEAD", f); err != nil {
			t.Fatal(err)
		}
		lines := func(m map[int]bool) (out []int) {
			for n := range m {
				out = append(out, n)
			}
			slices.Sort(out)
			return out
		}
		if a, d := lines(f.Map.Added), lines(f.Map.Deleted); !slices.Equal(a, c.added) || !slices.Equal(d, c.deleted) {
			t.Errorf("%s: added %v, deleted %v, hunks %v", c.name, a, d, f.Map.Hunks)
		}
		for n := range f.Map.Added {
			if f.Map.HeadToBase[n] != 0 {
				t.Errorf("%s: line %d is added and mapped", c.name, n)
			}
		}
		if c.name == "a run, and a deleted line after it" && len(f.Map.Hunks) != 2 {
			t.Errorf("%s: %v", c.name, f.Map.Hunks)
		}
		last := 0
		for _, k := range f.Map.Hunks {
			if k.Os < last {
				t.Errorf("%s: hunks out of order: %v", c.name, f.Map.Hunks)
			}
			last = k.Os
		}
	}
}

// One method of A is gone and two of its name are new: the first is the moved one, in every run.
func TestMovedMethodOnce(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	m := func(c string) string { return "class " + c + ":\n    def run(self):\n        go" + c + "(self)\n\n" }
	run("init", "-q")
	os.WriteFile(filepath.Join(dir, "a.py"), []byte(m("A")), 0o644)
	run("add", ".")
	run("commit", "-qm", "base")
	os.WriteFile(filepath.Join(dir, "a.py"), []byte(m("B")+m("C")), 0o644)
	run("commit", "-qam", "head")
	for i := 0; i < 5; i++ {
		p, err := Find(&gitx.Repo{Dir: dir}, "HEAD~1", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, x := range p.Targets {
			got = append(got, x.Name+" "+x.Status)
		}
		slices.Sort(got)
		if strings.Join(got, ", ") != "B.run changed, C.run new" {
			t.Fatal(got)
		}
	}
}
