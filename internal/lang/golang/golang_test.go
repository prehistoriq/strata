package golang

import (
	"fmt"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/lang"
)

func parse(t *testing.T, src string) *Source {
	t.Helper()
	S, err := Parse("a.go", src)
	if err != nil {
		t.Fatal(err)
	}
	return S
}

// slots is a function's slots as "depth kind s-e line", with the phrases the build writes itself.
func slots(t *testing.T, body string) []string {
	t.Helper()
	S := parse(t, "package a\nfunc f() {\n"+body+"\n}\n")
	var out []string
	for _, sl := range S.Skeleton(S.Find("f"), nil) {
		if sl.Text == "" {
			if p := Lexicon.SimplePhrase(sl); p != "" {
				sl.Phrase, sl.HasPhrase = p, true
			}
		}
		out = append(out, fmt.Sprintf("%d %s %d-%d %s", sl.Depth, sl.Kind, sl.S-2, sl.E-2, lang.Render(sl)))
	}
	return out
}

func want(t *testing.T, got []string, lines ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(lines, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(lines, "\n"))
	}
}

func TestFuncs(t *testing.T) {
	S := parse(t, `package a

// F doc
func F(a, b int, xs ...string) (int, error) { return 0, nil }

func (s *Store[T]) Get(ctx context.Context, id string) (v T, err error) { return }
func (Store[T]) name(int) string { return "" }
func init() { a() }
func init() { b() }
func asm(x int) int

var h = func(w Writer) { w.x() }
var cmd = &Command{Use: "x", Run: func(args []string) error { return nil }}
var (
	wrapped = http.HandlerFunc(func(w W, r *R) { w.y() })
	n       = 1
)
`)
	var got []string
	for _, f := range S.Funcs() {
		got = append(got, fmt.Sprintf("%s|%s|%s|%d-%d|%s", f.Name, f.Owner, f.Member, f.S, f.E, f.Sig))
	}
	want(t, got,
		"F|||3-4|func F(a, b, xs...) (int, error)",
		"Store.Get|Store|Get|6-6|func (*Store).Get(ctx, id) (v T, err error)",
		"Store.name|Store|name|7-7|func Store.name(int) string",
		"init|||8-8|func init()",
		"init#2|||9-9|func init()",
		"h|||12-12|h = func(w)",
		"cmd.Run|cmd|Run|13-13|cmd.Run = func(args) error",
		"wrapped|||15-15|wrapped = func(w, r)",
	)
	if f := S.Find("Store.Get"); f == nil || f.Name != "Store.Get" || S.SigAs(f, "Old.Get") != "func (*Old).Get(ctx, id) (v T, err error)" {
		t.Errorf("Store.Get: %+v", f)
	}
	if S.Find("asm") != nil || S.Find("nope") != nil {
		t.Error("a function without a body, or none, is found")
	}
}

func TestIfWithStatement(t *testing.T) {
	want(t, slots(t, `if err := save(x); err != nil {
	return err
}
if v, ok := m[k]; ok {
	use(v)
} else if !ready {
	wait()
} else {
	stop()
}`),
		"1 guard 1-3 if …: return err", "1 if 4-4 if …:", "2 run 5-5 …", "1 elseif 6-6 else if !ready:", "2 run 7-7 …", "1 else 8-8 else:", "2 run 9-9 …")
	S := parse(t, "package a\nfunc f() {\n\tif err := save(x); err != nil {\n\t\treturn err\n\t}\n}\n")
	if c := S.Skeleton(S.Find("f"), nil)[0].Code; c != "err := save(x); err != nil" {
		t.Errorf("the statement before the condition is lost: %q", c)
	}
}

func TestSwitch(t *testing.T) {
	want(t, slots(t, `switch kind {
// small
case "a", "b":
	return 1
case long.Name.Of.A.Value, another.Long.Name.Of.A.Value:
	fallthrough
default:
}
switch {
case x > 1:
	n++
}
switch y := v.(type) {
case *T:
	use(y)
}`),
		"1 switch 1-1 switch …:", "2 case 2-3 case \"a\", \"b\":", "3 return 4-4 return 1", "2 case 5-5 case …:", "3 jump 6-6 fallthrough",
		"2 case 7-7 default:", "1 switch 9-9 switch:", "2 case 10-10 case x > 1:", "3 run 11-11 …", "1 switch 13-13 switch …:", "2 case 14-14 case *T:", "3 run 15-15 …")
}

func TestSelectLoopLabel(t *testing.T) {
	want(t, slots(t, `outer:
// each event
for {
	select {
	case e := <-ch:
		if e == nil {
			break outer
		}
	case <-ctx.Done():
		return
	}
}`),
		"1 loop 1-3 for ever:", "2 switch 4-4 select:", "3 case 5-5 case e := <-ch:", "4 guard 6-8 if e == nil: break outer", "3 case 9-9 case <-ctx.Done():", "4 return 10-10 return")
}

// A deferred call and a goroutine are lines of their own; a deferred function is opened.
func TestDeferGo(t *testing.T) {
	want(t, slots(t, `mu.Lock()
defer mu.Unlock()
go worker(ch)
x := 1
defer func() {
	if r := recover(); r != nil {
		log(r)
	}
	done()
}()`),
		"1 run 1-1 …", "1 run 2-2 defer mu.Unlock()", "1 run 3-3 go worker(ch)", "1 run 4-4 x = 1",
		"1 host 5-5 …:", "2 if 6-6 if …:", "3 run 7-7 …", "2 run 9-9 …")
}

func TestExits(t *testing.T) {
	want(t, slots(t, `if a == nil {
	return nil, fmt.Errorf("no row %q in the store: %w", id, err)
}
if b == nil {
	return &Result{Name: "something long", Value: 12345}
}
var n int
return n`),
		"1 guard 1-3 if a == nil: return nil, fmt.Errorf", "1 guard 4-6 if b == nil: return &Result", "1 return 7-8 return n")
}

// An if inside an if is a line of its own: its condition may hold the call.
func TestNestedGuards(t *testing.T) {
	want(t, slots(t, `if e.Tree {
	if err := walk(e.ID); err != nil {
		return err
	}
}
if dir != nil {
	if _, o, n := slug(dir); o == owner && n == name {
		return dir
	}
}
if status != "A" {
	if src, err = show(base); err != nil {
		return err
	}
	if file, err = parse(src); err != nil {
		return err
	}
}
if x == nil {
	return nil
}`),
		"1 if 1-1 if e.Tree:", "2 guard 2-4 if …: return err",
		"1 if 6-6 if dir != nil:", "2 guard 7-9 if …: return dir",
		"1 if 11-11 if …:", "2 guard 12-14 if …: return err", "2 guard 15-17 if …: return err",
		"1 guard 19-21 if x == nil: return nil")
}

func TestLexicon(t *testing.T) {
	x := Lexicon
	for in, out := range map[string]string{
		`a := "http://x" // note`: `a :=    `,
		"b := `x // y` + '\"'":    "b :=   +  ",
		`c /* d */ := e`:          `c   := e`,
		`it's "open`:              `it's "open`,
	} {
		if got := x.Strip(in); got != out {
			t.Errorf("%q: %q, want %q", in, got, out)
		}
	}
	if got := x.CutComment(`u := "http://x" // y`); got != `u := "http://x" ` {
		t.Errorf("%q", got)
	}
	if !x.IsComment("\t// x") || x.IsComment("*p = 1") {
		t.Error("IsComment")
	}
	if x.CommentText("//go:build linux") != "" || x.CommentText("// F does it.") != "F does it." {
		t.Error("CommentText")
	}
	ops := func(l string) string {
		var out []string
		for _, o := range x.Operators(l) {
			out = append(out, o.Op+" "+o.Tok)
		}
		return strings.Join(out, ", ")
	}
	for in, out := range map[string]string{
		"if !ok && s.user != nil {":          "! ok, defined user",
		"if err != nil || parseErr != nil {": "",
		"if err == nil {":                    "undef err",
		"if !strings.HasPrefix(a, b) {":      "",
		"if a != b { // !x":                  "",
		`s := "x != nil"`:                    "",
	} {
		if got := ops(in); got != out {
			t.Errorf("%s: %q, want %q", in, got, out)
		}
	}
	for in, out := range map[string]string{"now := time.Now()": "", "errors.New(x)": "", `s = "new"`: "new"} {
		if got := x.DropCode(in, "now := time.Now()"); strings.Contains(got, "now") || strings.Contains(got, "New") || (out != "" && strings.Contains(got, out)) {
			t.Errorf("%s: %q", in, got)
		}
	}
	if got := x.DropCode("uses the new path", "x := 1"); !strings.Contains(got, "new") {
		t.Errorf("a comparison is lost: %q", got)
	}
}

func TestSimplePhrase(t *testing.T) {
	for _, c := range []struct{ kind, code, want string }{
		{"run", "x := f(a)", "x = f(a)"},
		{"run", "a, b := b, a", "a, b = b, a"},
		{"run", "var n = 3", "n = 3"},
		{"run", "var n int = 3", ""},
		{"run", "f := func() {}", ""},
		{"run", "x := 1 // why", ""},
		{"run", "go worker(ch)", "go worker(ch)"},
		{"return", "return x, nil", "return x, nil"},
		{"guard", "err != nil", "err != nil"},
		{"guard", "err := f(); err != nil", ""},
		{"loop", "for", "ever"},
		{"loop", "for i := range n", ""},
	} {
		if got := simplePhrase(&lang.Slot{Kind: c.kind, Code: c.code, S: 1, E: 1}); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.kind, c.code, got, c.want)
		}
	}
}

func TestNames(t *testing.T) {
	S := parse(t, `package a

import (
	"net/http"
	tea "example.com/bubble/v2"
)

const limit = 10

var (
	a, b = 1, 2
	fn   = func() {}
)

type Store struct{ rows int }
type Reader interface{ Read() }

func F() { x := 1; _ = x }
func (s *Store) Get() {}
`)
	var got []string
	for _, b := range S.Names().Bindings {
		got = append(got, fmt.Sprintf("%s %s %d-%d %s fn=%v", b.Kind, b.Name, b.DS, b.DE, b.Module, b.Func))
		if b.S != 1 || b.E != len(S.Lines()) || b.FnS != 0 {
			t.Errorf("%s: visible %d-%d, in a function at %d", b.Name, b.S, b.E, b.FnS)
		}
	}
	want(t, got,
		"import http 3-6 net/http fn=false", "import tea 3-6 example.com/bubble/v2 fn=false", "const limit 8-8  fn=false",
		"var a 10-13  fn=false", "var b 10-13  fn=false", "var fn 10-13  fn=true",
		"type Store 15-15  fn=false", "interface Reader 16-16  fn=false", "function F 18-18  fn=true", "function Store.Get 19-19  fn=true")
}

func TestIsTest(t *testing.T) {
	if !Language.IsTest("a_test.go", "helper") || Language.IsTest("db.go", "TestConnection") {
		t.Error("a test is a _test.go file")
	}
}

// Code that does not parse, or is empty, does not stop a build.
func TestBrokenCode(t *testing.T) {
	src := "package a\n\nfunc (s *S) F(a int) (int, error) {\n\tswitch x := a; x {\n\tcase 1:\n\t\tif err := g(); err != nil {\n\t\t\treturn 0, err\n\t\t}\n\tdefault:\n\t}\n\tfor { break }\n\tgo func() { h() }()\n\treturn 1, nil\n}\n\nvar c = &C{Run: func() { x() }}\n"
	for i := 0; i <= len(src); i++ {
		for _, s := range []string{src[:i], src[i:], src[:i] + src[min(i+5, len(src)):]} {
			S := parse(t, s)
			S.Names()
			for _, f := range S.Funcs() {
				S.Skeleton(f, nil)
			}
		}
	}
}

func TestJumpsAndLabels(t *testing.T) {
	f, err := Language.Parse("a.go", "package p\n\nfunc f() {\nouter:\n\tfor {\n\t\tfor {\n\t\t\tif a {\n\t\t\t\tcontinue outer\n\t\t\t}\n\t\t\tif b {\n\t\t\t\tgoto fail\n\t\t\t}\n\t\t}\n\t}\nswitchLoop:\n\tswitch x {\n\tcase 1:\n\t\tbreak switchLoop\n\t}\nfail:\n\tg()\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	var exits, heads []string
	for _, s := range f.Skeleton(f.Find("f"), nil) {
		if s.Kind == "guard" {
			exits = append(exits, s.Exit)
		}
		if s.Kind == "switch" {
			heads = append(heads, s.Code)
		}
	}
	if strings.Join(exits, "|") != "continue outer|goto fail" || strings.Join(heads, "|") != "x" {
		t.Errorf("exits %q, heads %q", exits, heads)
	}
}

func TestTextWithoutComments(t *testing.T) {
	f, err := Language.Parse("a.go", "package p\n\nimport (\n\t\"math/rand/v2\"\n\t\"gopkg.in/yaml.v3\"\n)\n\nfunc f() {\n\tswitch x /* why */ {\n\tcase A, // first\n\t\tB:\n\t\tg()\n\t}\n\tif z {\n\t\treturn a, // why\n\t\t\tb\n\t}\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range f.Skeleton(f.Find("f"), nil) {
		switch s.Kind {
		case "switch":
			got = append(got, s.Code)
		case "case":
			got = append(got, s.Text)
		case "guard":
			got = append(got, s.Exit)
		}
	}
	if strings.Join(got, "|") != "x|case A, B:|return a, b" {
		t.Errorf("%q", got)
	}
	var names []string
	for _, b := range f.Names().Bindings {
		if b.Kind == "import" {
			names = append(names, b.Name)
		}
	}
	if strings.Join(names, " ") != "rand yaml" {
		t.Error(names)
	}
}
