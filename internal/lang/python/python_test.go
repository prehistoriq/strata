package python

import (
	"fmt"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/lang"
)

func parse(t *testing.T, src string) *Source {
	t.Helper()
	S, err := Parse("a.py", src)
	if err != nil {
		t.Fatal(err)
	}
	return S
}

// slots is a function's slots as "depth kind s-e line", with the phrases the build writes itself.
func slots(t *testing.T, body string) []string {
	t.Helper()
	S := parse(t, "def f():\n    "+strings.ReplaceAll(body, "\n", "\n    ")+"\n")
	var out []string
	for _, sl := range S.Skeleton(S.Find("f"), nil) {
		if sl.Text == "" {
			if p := Lexicon.SimplePhrase(sl); p != "" {
				sl.Phrase, sl.HasPhrase = p, true
			}
		}
		out = append(out, fmt.Sprintf("%d %s %d-%d %s", sl.Depth, sl.Kind, sl.S-1, sl.E-1, lang.Render(sl)))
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
	S := parse(t, `# about f
@app.route("/x")
async def f(a, b: int = 1, *args, c=None, **kw) -> int:
    def inner(): pass
    return 1

class Store(Base):
    """Doc."""
    x = 1
    @property
    def size(self): return 1
    @size.setter
    def size(self, v): self.v = v
    class Row:
        def get(self, /, k, *, d): ...

if sys.platform == "win32":
    def g(): pass
else:
    def g(): pass
try:
    import a
except ImportError:
    def h(): pass
k = lambda x: x
`)
	var got []string
	for _, f := range S.Funcs() {
		got = append(got, fmt.Sprintf("%s|%s|%s|%d-%d|%s", f.Name, f.Owner, f.Member, f.S, f.E, f.Sig))
	}
	want(t, got,
		`f|||1-5|@app.route("/x") async def f(a, b, *args, c, **kw) -> int`,
		"Store.size|Store|size|10-11|@property def Store.size(self)",
		"Store.size#2|Store|size|12-13|@size.setter def Store.size(self, v)",
		"Store.Row.get|Store.Row|get|15-15|def Store.Row.get(self, /, k, *, d)",
		"g|||18-18|def g()", "g#2|||20-20|def g()", "h|||24-24|def h()")
	if f := S.Find("Store.size"); f == nil || S.SigAs(f, "Old.size") != "@property def Old.size(self)" {
		t.Errorf("Store.size: %+v", f)
	}
}

// A head ends at its ":", also when the body starts on the next line.
func TestHeads(t *testing.T) {
	want(t, slots(t, `for i, x in enumerate(xs):  # each
    go(i)
while True:
    break
if (a and
        b):
    go(a)
elif c: go(c)
else:
    go(d)`),
		"1 loop 1-1 for …:", "2 run 2-2 …", "1 loop 3-3 for …:", "2 jump 4-4 break", "1 if 5-6 if …:", "2 run 7-7 …",
		"1 elseif 8-8 else if …:", "2 run 8-8 …", "1 else 9-9 else:", "2 run 10-10 …")
}

func TestGuards(t *testing.T) {
	want(t, slots(t, `if not x: return None
if x is None:
    raise ValueError("no x")
if a:
    if (m := find(a)):
        return m
if b:
    return first, make_result(b, "long value", 12345)
return x`),
		"1 guard 1-1 if …: return None", "1 guard 2-3 if …: throw", "1 if 4-4 if …:", "2 guard 5-6 if …: return m",
		"1 guard 7-8 if …: return first, make_result", "1 return 9-9 return x")
}

func TestTry(t *testing.T) {
	want(t, slots(t, `try:
    load()
except (KeyError, OSError) as e:
    raise
except ValueError:
    pass
else:
    ok()
finally:
    close()`),
		"1 try 1-1 try:", "2 run 2-2 …", "1 catch 3-3 except (KeyError, OSError) as e:", "2 jump 4-4 raise", "1 catch 5-5 except ValueError:", "2 jump 6-6 pass",
		"1 else 7-7 else:", "2 run 8-8 …", "1 finally 9-9 finally:", "2 run 10-10 …")
}

func TestLongExcept(t *testing.T) {
	want(t, slots(t, "try:\n    load()\nexcept (\n    KeyError,\n    OSError,\n):\n    pass"),
		"1 try 1-1 try:", "2 run 2-2 …", "1 catch 3-6 except ( KeyError, OSError, ):", "2 jump 7-7 pass")
}

func TestWithMatchLoopElse(t *testing.T) {
	want(t, slots(t, `with open(p) as fh, lock:
    read(fh)
async with session.get(url, headers=headers, timeout=timeout) as resp:
    use(resp)
match cmd:
    # go
    case [x, y] if x:
        return 1
    case _:
        pass
for x in xs:
    if x: break
else:
    none()`),
		"1 with 1-1 with open(p) as fh, lock:", "2 run 2-2 …", "1 with 3-3 with …:", "2 run 4-4 …",
		"1 switch 5-5 match cmd:", "2 case 6-7 case [x, y] if x:", "3 return 8-8 return 1", "2 case 9-9 case _:", "3 jump 10-10 pass",
		"1 loop 11-11 for …:", "2 guard 12-12 if …: break", "1 else 13-13 else (no break):", "2 run 14-14 …")
}

// A function or a class inside a function is opened; a docstring, a declaration without a value and "global" are no steps.
func TestInner(t *testing.T) {
	want(t, slots(t, `"""Doc."""
n: int
global q
@wraps(fn)
def wrapper(*args):
    """Inner doc."""
    return fn(*args)
class C(Base):
    def m(self):
        return 1
return wrapper`),
		"1 fnhead 2-5 @wraps(fn) def wrapper(*args):", "2 return 7-7 return fn(*args)", "1 fnhead 8-8 class C(Base):", "2 fnhead 9-9 def m(self):", "3 return 10-10 return 1", "1 return 11-11 return wrapper")
}

func TestLexicon(t *testing.T) {
	x := Lexicon
	for in, out := range map[string]string{
		`a = "x # y" # note`:     `a =    `,
		`b = f'{x}' + r"\n"`:     `b =   +  `,
		"c = \"\"\"a\n# b\"\"\"": `c =  `,
		`bar"s" `:                `bar  `,
		`it's "open`:             `it's "open`,
	} {
		if got := x.Strip(in); got != out {
			t.Errorf("%q: %q, want %q", in, got, out)
		}
	}
	if !x.IsComment("  # x") || x.IsComment("x // y") || x.CommentText("#  note") != "note" {
		t.Error("comments")
	}
	for in, out := range map[string]string{
		"if not user and s.row is not None:": "! user, defined row",
		"if x is None or y == None:":         "undef x, undef y",
		"if x not in y and a is not b:":      "",
		"if not f(x) or not a.b(c):":         "",
		"if not x in y:":                     "",
		`s = "x is None" # not x`:            "",
	} {
		var got []string
		for _, o := range x.Operators(in) {
			got = append(got, o.Op+" "+o.Tok)
		}
		if strings.Join(got, ", ") != out {
			t.Errorf("%s: %q, want %q", in, strings.Join(got, ", "), out)
		}
	}
	if got := x.DropCode("now = datetime.now()", "now = datetime.now()"); strings.Contains(got, "now") {
		t.Errorf("%q", got)
	}
	if got := x.DropCode("uses the new path", "x = 1"); !strings.Contains(got, "new") {
		t.Errorf("a comparison is lost: %q", got)
	}
}

func TestSimplePhrase(t *testing.T) {
	for _, c := range []struct{ kind, code, want string }{
		{"run", "x = f(a)", "x = f(a)"},
		{"run", "x = await f(a)", "x = f(a)"},
		{"run", "a, b = b, a", "a, b = b, a"},
		{"run", "x = a if b else c", ""},
		{"run", "x = [y for y in z]", ""},
		{"run", "x = 1  # why", ""},
		{"return", "return a, b", "return a, b"},
		{"guard", "x", ""},
	} {
		if got := simplePhrase(&lang.Slot{Kind: c.kind, Code: c.code, S: 1, E: 1}); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.kind, c.code, got, c.want)
		}
	}
}

func TestNames(t *testing.T) {
	S := parse(t, `import os.path
import numpy as np
from a.b import c, d as e

LIMIT = 10
a, b = 1, 2
n: int = 3
obj.x = 4
try:
    import fast
except ImportError:
    fast = None
@dec
def f(): x = 1
class C:
    y = 1
`)
	var got []string
	for _, b := range S.Names().Bindings {
		got = append(got, fmt.Sprintf("%s %s %d-%d %s", b.Kind, b.Name, b.DS, b.DE, b.Module))
		if b.S != 1 || b.E != len(S.Lines()) || b.FnS != 0 {
			t.Errorf("%s: visible %d-%d, in a function at %d", b.Name, b.S, b.E, b.FnS)
		}
	}
	want(t, got, "import os 1-1 os.path", "import np 2-2 numpy", "import c 3-3 a.b", "import e 3-3 a.b", "var LIMIT 5-5 ", "var a 6-6 ", "var b 6-6 ", "var n 7-7 ",
		"import fast 10-10 fast", "var fast 12-12 ", "function f 13-14 ", "class C 15-16 ")
}

func TestIsTest(t *testing.T) {
	for p, w := range map[string]bool{"a/test_x.py": true, "x_test.py": true, "conftest.py": true, "latest_x.py": false, "db.py": false} {
		if Language.IsTest(p, "test_x") != w {
			t.Errorf("%s: %v", p, !w)
		}
	}
}

// Code that does not parse, or is empty, does not stop a build.
func TestBrokenCode(t *testing.T) {
	src := "@d\nclass C:\n    async def f(self, a: int = 1):\n        \"\"\"D\"\"\"\n        if a: return 1\n        elif b:\n            pass\n        else:\n            raise\n        for x in y:\n            go()\n        else: z()\n        try:\n            p()\n        except E as e:\n            q()\n        with a as b:\n            c()\n        match x:\n            case 1: pass\n        def g(): pass\n\nimport a.b as c\nfrom x import (y, z as w)\nk = lambda q: q\n"
	for i := 0; i <= len(src); i++ {
		for _, s := range []string{src[:i], src[i:], src[:i] + src[min(i+5, len(src)):], src[:i] + "(" + src[i:]} {
			S := parse(t, s)
			S.Names()
			for _, f := range S.Funcs() {
				S.Skeleton(f, nil)
			}
		}
	}
}
