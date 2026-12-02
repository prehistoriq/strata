package rust

import (
	"fmt"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/lang"
)

func parse(t *testing.T, src string) *Source {
	t.Helper()
	S, err := Parse("a.rs", src)
	if err != nil {
		t.Fatal(err)
	}
	return S
}

// slots is the slots of a function with a result as "depth kind s-e line", with the phrases the build writes itself.
func slots(t *testing.T, body string) []string {
	t.Helper()
	S := parse(t, "fn f() -> R {\n"+body+"\n}\n")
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
	S := parse(t, `/// Doc.
#[inline]
pub async fn f<T: A>(a: u8, (b, c): (u8, u8)) -> Result<T> { x }

impl<T> Store<T> {
    /// Makes one.
    pub fn new() -> Self { y }
    fn get(&self, id: u8) { z }
}
impl fmt::Display for Store<u8> { fn fmt(&self) -> R { w } }
impl Debug for Store<u8> { fn fmt(&self) -> R { w } }
trait Tr { fn need(&self); fn dflt(&self) -> u8 { 1 } }
mod m { pub fn g() {} impl St { fn h() {} } }
#[cfg(unix)]
fn k() {}
#[cfg(windows)]
fn k() {}
mod tests { #[test] fn t() {} }
`)
	var got []string
	for _, f := range S.Funcs() {
		got = append(got, fmt.Sprintf("%s|%s|%s|%d-%d|%s", f.Name, f.Owner, f.Member, f.S, f.E, f.Sig))
	}
	want(t, got,
		"f|||1-3|pub async fn f(a, (b, c)) -> Result<T>",
		"Store.new|Store|new|6-7|pub fn Store.new() -> Self",
		"Store.get|Store|get|8-8|fn Store.get(&self, id)",
		"Store.Display::fmt|Store|Display::fmt|10-10|fn Store.Display::fmt(&self) -> R",
		"Store.Debug::fmt|Store|Debug::fmt|11-11|fn Store.Debug::fmt(&self) -> R",
		"Tr.dflt|Tr|dflt|12-12|fn Tr.dflt(&self) -> u8",
		"m::g|||13-13|pub fn m::g()", "m::St.h|m::St|h|13-13|fn m::St.h()",
		"k|||14-15|fn k()", "k#2|||16-17|fn k()", "tests::t|||18-18|fn tests::t()")
	if f := S.Find("Store.new"); f == nil || S.SigAs(f, "Old.new") != "pub fn Old.new() -> Self" {
		t.Errorf("Store.new: %+v", f)
	}
}

// A comment is not a statement, above the code, after it or at the end of a block, also a doc comment.
func TestComments(t *testing.T) {
	want(t, slots(t, `// check
if id == 0 {
    return Err(E::Bad);
}
let u = find(id); // slow
/* audit */
log(u);
Ok(u)
// done`),
		"1 guard 1-4 if …: return Err(E::Bad)", "1 run 5-7 …", "1 return 8-8 return Ok(u)")
}

// The last expression is the result, also in the branches and arms there; not of a block that is a value, not with ";".
func TestResults(t *testing.T) {
	want(t, slots(t, `let x =
    if a { 1 }
    else { 2 };
go(x);
if a {
    Ok(1)
} else {
    match b {
        B::C => Err(E::Bad),
        B::D => {
            log();
            Ok(2)
        }
        _ => unreachable!(),
    }
}`),
		"1 run 1-2 x =:", "2 if 2-2 if …:", "3 run 2-2 …", "2 else 3-3 else:", "3 run 3-3 …", "1 run 4-4 …",
		"1 if 5-5 if …:", "2 return 6-6 return Ok(1)", "1 else 7-7 else:", "2 switch 8-8 match b:",
		"3 case 9-9 case B::C: return Err(E::Bad)", "3 case 10-10 case B::D:", "4 run 11-11 …", "4 return 12-12 return Ok(2)",
		"3 case 14-14 case _: unreachable!()")
	S := parse(t, "fn f() {\n    go();\n    stop()\n}\n")
	if sl := S.Skeleton(S.Find("f"), nil); len(sl) != 1 || sl[0].Kind != "run" {
		t.Errorf("a function without a result returns: %+v", sl[0])
	}
	want(t, slots(t, "return match a {\n    1 => x,\n    _ => y,\n};"),
		"1 return 1-1 return:", "2 switch 1-1 match a:", "3 case 2-2 case 1: return x", "3 case 3-3 case _: return y")
}

func TestLoopsLetElse(t *testing.T) {
	want(t, slots(t, `'outer: for (i, r) in rows {
    loop {
        break 'outer;
    }
    while let Some(n) = it.next() { continue; }
}
let Some(v) = opt else {
    return None;
};
unsafe {
    ffi();
}
#[cfg(unix)]
unix();
#[cfg(windows)]
{
    win();
}
fn inner(a: u8) -> u8 { a }
v`),
		"1 loop 1-1 for …:", "2 loop 2-2 loop:", "3 jump 3-3 break 'outer", "2 loop 5-5 for …:", "3 jump 5-5 continue",
		"1 run 7-7 …", "1 else 7-7 else:", "2 return 8-8 return None", "1 with 10-10 unsafe:", "2 run 11-11 …", "1 run 13-14 …",
		"1 with 15-16 #[cfg(windows)]:", "2 run 17-17 …", "1 fnhead 19-19 fn inner(a) -> u8:", "2 return 19-19 return a", "1 return 20-20 return v")
}

// A closure or an async block of several lines is opened; a nested guard keeps its own line.
func TestClosuresNested(t *testing.T) {
	want(t, slots(t, `spawn(async move {
    a();
    b();
    c();
});
let h = |k: u8| -> u8 {
    a();
    b();
    k
};
if a {
    if let Err(e) = save(x) {
        return Err(e);
    }
}
h`),
		"1 host 1-1 …:", "2 run 2-4 …", "1 host 6-6 …:", "2 run 7-8 …", "2 return 9-9 return k",
		"1 if 11-11 if …:", "2 guard 12-14 if …: return Err(e)", "1 return 16-16 return h")
}

func TestLexicon(t *testing.T) {
	x := Lexicon
	for in, out := range map[string]string{
		`let a = "x // y"; // note`:    `let a =  ;  `,
		`let l: &'a str = r#"a "b""#;`: `let l: &'a str =  ;`,
		`let c = '"'; f(b'x', "y")`:    `let c =  ; f( ,  )`,
		`a /* b /* c */ d */ e`:        `a   e`,
		`impl<'a> X<'a> {`:             `impl<'a> X<'a> {`,
		`it "open`:                     `it "open`,
		`let r = attr"s`:               `let r = attr"s`,
	} {
		if got := x.Strip(in); got != out {
			t.Errorf("%q: %q, want %q", in, got, out)
		}
	}
	if !x.IsComment("  // x") || x.IsComment("*p = 1;") || x.CommentText("/// Doc.") != "Doc." {
		t.Error("comments")
	}
	for in, out := range map[string]string{
		"if !ok && self.user.is_some() {": "! ok, defined user",
		"if x.is_none() || !f(y) {":       "undef x",
		"if a != b { m!(c) }":             "",
		`let s = "!x";`:                   "",
	} {
		var got []string
		for _, o := range x.Operators(in) {
			got = append(got, o.Op+" "+o.Tok)
		}
		if strings.Join(got, ", ") != out {
			t.Errorf("%s: %q, want %q", in, strings.Join(got, ", "), out)
		}
	}
	for _, in := range []string{"store = Store::new()", "t = Instant::now()"} {
		if got := x.DropCode(in, ""); strings.Contains(got, "new") || strings.Contains(got, "now") {
			t.Errorf("%s: %q", in, got)
		}
	}
	if got := x.DropCode("uses the new path", "x = 1"); !strings.Contains(got, "new") {
		t.Errorf("a comparison is lost: %q", got)
	}
}

func TestNames(t *testing.T) {
	S := parse(t, `use std::{fs, io::{self, Read as R}};
use a::b::*;
const N: u8 = 1;
static S: u8 = 2;
#[derive(Debug)]
pub struct St { a: u8 }
enum En { A }
trait Tr {}
type A = u8;
fn f() { let x = 1; }
impl Tr for St { fn m(&self) {} }
mod inner { fn g() {} }
`)
	var got []string
	for _, b := range S.Names().Bindings {
		got = append(got, fmt.Sprintf("%s %s %d-%d %s", b.Kind, b.Name, b.DS, b.DE, b.Module))
		if b.S != 1 || b.E != len(S.Lines()) || b.FnS != 0 {
			t.Errorf("%s: visible %d-%d, in a function at %d", b.Name, b.S, b.E, b.FnS)
		}
	}
	want(t, got, "import fs 1-1 std::fs", "import io 1-1 std::io", "import R 1-1 std::io::Read", "import * 2-2 a::b", "const N 3-3 ", "const S 4-4 ",
		"type St 5-6 ", "enum En 7-7 ", "interface Tr 8-8 ", "type A 9-9 ", "function f 10-10 ", "function St.Tr::m 11-11 ", "type inner 12-12 ")
}

func TestIsTest(t *testing.T) {
	for _, c := range []struct {
		path, fn string
		want     bool
	}{{"src/a.rs", "tests::t", true}, {"src/a.rs", "m::test::t", true}, {"src/a.rs", "latest::t", false}, {"src/a_test.rs", "f", true}, {"src/tests.rs", "f", true}, {"src/a.rs", "test_x", false}} {
		if Language.IsTest(c.path, c.fn) != c.want {
			t.Errorf("%s %s: %v", c.path, c.fn, !c.want)
		}
	}
}

// Code that does not parse, or is empty, does not stop a build.
func TestBrokenCode(t *testing.T) {
	src := "/// D\n#[a]\npub fn f(a: u8) -> R {\n    let Some(v) = o else { return None; };\n    let y = match a {\n        1 | 2 if b => { go(); 3 }\n        _ => return 1,\n    };\n    'l: loop { if x { break 'l; } else { y } }\n    unsafe { z() }\n    spawn(async move { a() });\n    // c\n    if a { Ok(1) } else { Err(2) }\n}\nimpl T for S<u8> { fn m(&self) {} }\nuse a::{b, c::{self, D as E}, f::*};\nmod m { const N: u8 = 1; }\n"
	for i := 0; i <= len(src); i++ {
		for _, s := range []string{src[:i], src[i:], src[:i] + src[min(i+5, len(src)):], src[:i] + "{" + src[i:]} {
			S := parse(t, s)
			S.Names()
			for _, f := range S.Funcs() {
				S.Skeleton(f, nil)
			}
		}
	}
}

func TestTraitArgs(t *testing.T) {
	f, err := Language.Parse("a.rs", "impl From<io::Error> for MyErr {\n    fn from(e: io::Error) -> Self { a(e) }\n}\nimpl From<ParseErr> for MyErr {\n    fn from(e: ParseErr) -> Self { b(e) }\n}\nimpl<'de> Deserialize<'de> for MyErr {\n    fn de(d: D) -> Self { c(d) }\n}\nimpl fmt::Display for MyErr {\n    fn fmt(&self) { d() }\n}\nimpl<'a> From<&'a str> for MyErr {\n    fn from(e: &'a str) -> Self { e() }\n}\nimpl From<Cow<'a, str>> for MyErr {\n    fn from(e: X) -> Self { e() }\n}\nimpl From<Foo<'a, 'b>> for MyErr {\n    fn from(e: X) -> Self { e() }\n}\nimpl T {\n    fn r#type(&self) {}\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range f.Funcs() {
		names = append(names, x.Name)
	}
	if got := strings.Join(names, " "); got != "MyErr.From<io::Error>::from MyErr.From<ParseErr>::from MyErr.Deserialize::de MyErr.Display::fmt MyErr.From<&str>::from MyErr.From<Cow<str>>::from MyErr.From<Foo>::from T.r#type" {
		t.Error(got)
	}
	fns := f.Funcs()
	if got := fns[len(fns)-1].Sig; got != "fn T.r#type(&self)" {
		t.Error(got)
	}
	bound := map[string]bool{}
	for _, b := range f.Names().Bindings {
		bound[b.Name] = true
	}
	for _, x := range fns {
		if !bound[x.Name] {
			t.Errorf("no binding for %s", x.Name)
		}
	}
}
