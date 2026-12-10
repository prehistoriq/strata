package engine

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/golang"
	"github.com/prehistoriq/strata/internal/lang/python"
	"github.com/prehistoriq/strata/internal/lang/rust"
	"github.com/prehistoriq/strata/internal/lang/ts"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

// skeletons is both versions' level 3 as Build cuts it: "kind lines" each. hunks are written as git diff does.
func skeletons(t *testing.T, l lang.Language, file, base, head string, hunks []levels.Hunk) (b, h []*lang.Slot) {
	t.Helper()
	bf, err := l.Parse(file, base)
	if err != nil {
		t.Fatal(err)
	}
	hf, err := l.Parse(file, head)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(tag string, f lang.File) *side {
		return &side{tag: tag, lines: f.Lines(), ctx: &Ctx{Lex: l.Lexicon(), Tag: tag, Changed: map[int]bool{}, OtherNames: NewNames(nil), OtherLits: NewNames(nil)}}
	}
	BS, H := mk("base", bf), mk("head", hf)
	for _, k := range hunks {
		for n := k.Os; n < k.Os+k.Oc; n++ {
			BS.ctx.Changed[n] = true
		}
		for n := k.Ns; n < k.Ns+k.Nc; n++ {
			H.ctx.Changed[n] = true
		}
	}
	h2b := map[int]int{}
	for n, d, i := 1, 0, 0; n <= len(H.lines); n++ {
		for ; i < len(hunks) && n >= hunks[i].Ns+max(hunks[i].Nc, 1) && n > hunks[i].Ns; i++ {
			d += hunks[i].Oc - hunks[i].Nc
		}
		if !H.ctx.Changed[n] {
			h2b[n] = n + d
		}
	}
	b, h, _ = alikeSkeletons(bf, hf, bf.Find("f"), hf.Find("f"), BS, H, &gitx.LineMap{Hunks: hunks, HeadToBase: h2b, Added: H.ctx.Changed, Deleted: BS.ctx.Changed})
	return b, h
}

func cuts(slots []*lang.Slot) string {
	var out []string
	for _, s := range slots {
		out = append(out, fmt.Sprintf("%s %d-%d", s.Kind, s.S, s.E))
	}
	return strings.Join(out, ", ")
}

func TestCutsAlike(t *testing.T) {
	base := "package p\n\nfunc f() {\n\ta()\n\tb()\n\td()\n}\n"
	for _, c := range []struct {
		name, head string
		hunk       levels.Hunk
		b, h       string
	}{
		{"an added statement", "package p\n\nfunc f() {\n\ta()\n\tb()\n\tc()\n\td()\n}\n", levels.Hunk{Os: 5, Oc: 0, Ns: 6, Nc: 1},
			"run 4-5, run 6-6", "run 4-5, run 6-6, run 7-7"},
		{"a removed statement", "package p\n\nfunc f() {\n\ta()\n\td()\n}\n", levels.Hunk{Os: 5, Oc: 1, Ns: 4, Nc: 0},
			"run 4-4, run 5-5, run 6-6", "run 4-4, run 5-5"},
		{"an added comment", "package p\n\nfunc f() {\n\ta()\n\tb()\n\t// note\n\td()\n}\n", levels.Hunk{Os: 5, Oc: 0, Ns: 6, Nc: 1},
			"run 4-6", "run 4-7"},
		{"an added blank line", "package p\n\nfunc f() {\n\ta()\n\tb()\n\n\td()\n}\n", levels.Hunk{Os: 5, Oc: 0, Ns: 6, Nc: 1},
			"run 4-5, run 6-6", "run 4-5, run 7-7"},
	} {
		b, h := skeletons(t, golang.Language, "a.go", base, c.head, []levels.Hunk{c.hunk})
		if cuts(b) != c.b || cuts(h) != c.h {
			t.Errorf("%s: base %s, head %s", c.name, cuts(b), cuts(h))
		}
	}
}

func TestSlotCode(t *testing.T) {
	first := func(l lang.Language, file, src string) string {
		f, err := l.Parse(file, src)
		if err != nil {
			t.Fatal(err)
		}
		return slotCode(f.Skeleton(f.Find("f"), nil)[0])
	}
	same := func(want bool, l lang.Language, file, a, b string) {
		t.Helper()
		if (first(l, file, a) == first(l, file, b)) != want {
			t.Errorf("%q and %q: same code is not %v", a, b, want)
		}
	}
	goFn := func(s string) string { return "package p\n\nfunc f() {\n" + s + "\n}\n" }
	same(true, golang.Language, "a.go", goFn("\tx := g(a)"), goFn("\t// note\n\tx := g(a) // and more"))
	same(true, golang.Language, "a.go", goFn("\tx := g(a, b)"), goFn("\tx := g(\n\t\ta,\n\t\tb,\n\t)"))
	same(false, golang.Language, "a.go", goFn("\tx := g(a)"), goFn("\tx := g(b)"))
	same(false, golang.Language, "a.go", goFn("\tx := g(\"// a\")"), goFn("\tx := g(\"// b\")"))
	same(true, rust.Language, "a.rs", "fn f() {\n    let x = g(h(a));\n}\n", "fn f() {\n    let x = g(h(\n        a,\n    ));\n}\n")
	same(false, python.Language, "a.py", "def f():\n    x = (a)\n", "def f():\n    x = (a,)\n") // a tuple
	same(false, python.Language, "a.py", "def f():\n    x = \"a b\"\n", "def f():\n    x = \"a  b\"\n")
}

func TestReturnsAlike(t *testing.T) {
	line := func(sl *lang.Slot) string { return lang.Render(sl) }
	// 24 characters is the most a line shows by itself; base's value is longer by 2
	goFn := func(s string) string {
		return "package p\n\nfunc f() int {\n\tif w {\n\t\treturn " + s + "\n\t}\n\treturn 1\n}\n"
	}
	hunk := []levels.Hunk{{Os: 5, Oc: 1, Ns: 5, Nc: 1}}
	b, h := skeletons(t, golang.Language, "a.go", goFn("values[int(lowerIndex)].F"), goFn("values[int(lowerIndex)]"), hunk)
	if got := line(b[0]) + " | " + line(h[0]); got != "if …: return values[int(lowerIndex)].F | if …: return values[int(lowerIndex)]" {
		t.Error(got)
	}
	long := "values[int(lowerIndex)].F" + strings.Repeat(".Field", 5)
	b, h = skeletons(t, golang.Language, "a.go", goFn(long), goFn("values[int(lowerIndex)]"), hunk)
	if got := line(b[0]) + " | " + line(h[0]); got != "if …: return | if …: return" {
		t.Error(got)
	}
	// a return of its own line
	pyFn := func(s string) string { return "def f():\n    x()\n    return " + s + "\n" }
	hunk = []levels.Hunk{{Os: 3, Oc: 1, Ns: 3, Nc: 1}}
	b, h = skeletons(t, python.Language, "a.py", pyFn("values[lower_index_of_it]"), pyFn("values[lower_index]"), hunk)
	if got := line(b[1]) + " | " + line(h[1]); got != "return values[lower_index_of_it] | return values[lower_index]" {
		t.Error(got)
	}
	// a return of nothing is a real difference
	b, h = skeletons(t, python.Language, "a.py", pyFn(strings.Repeat("value.", 20)+"x"), pyFn(""), hunk)
	if b[1].Text != "" || h[1].Text != "return" {
		t.Error(b[1].Text, h[1].Text)
	}
}

func TestOpenedAlike(t *testing.T) {
	long := "function f() {\n  define(a, {\n    set(v) {\n      if (p) {\n        warn()\n      }\n      a.x = v\n    },\n    ok: true,\n  })\n}\n"
	short := "function f() {\n  define(a, {\n    set(v) {\n      a.x = v\n    },\n    ok: true,\n  })\n}\n"
	want := func(name string, slots []*lang.Slot, kinds string) {
		t.Helper()
		var out []string
		for _, s := range slots {
			out = append(out, s.Kind)
		}
		if got := strings.Join(out, " "); got != kinds {
			t.Errorf("%s: %s", name, got)
		}
	}
	b, h := skeletons(t, ts.Language, "a.ts", long, short, []levels.Hunk{{Os: 4, Oc: 3, Ns: 3, Nc: 0}})
	want("base", b, "host if run run tail")
	want("head", h, "host run tail")
	b, h = skeletons(t, ts.Language, "a.ts", short, long, []levels.Hunk{{Os: 3, Oc: 0, Ns: 4, Nc: 3}})
	want("base", b, "host run tail")
	want("head", h, "host if run run tail")
	// a short body on both sides stays in its line
	b, h = skeletons(t, ts.Language, "a.ts", short, strings.Replace(short, "a.x = v", "a.y = v", 1), []levels.Hunk{{Os: 4, Oc: 1, Ns: 4, Nc: 1}})
	want("base", b, "run")
	want("head", h, "run")
}

func TestSlotCodeKeepsText(t *testing.T) {
	key := func(l lang.Language, file, src string) string {
		f, err := l.Parse(file, src)
		if err != nil {
			t.Fatal(err)
		}
		return slotCode(f.Skeleton(f.Find("f"), nil)[0])
	}
	py := func(s string) string { return "def f():\n    " + s + "\n" }
	for _, c := range [][2]string{
		{`log("hello\n")`, `log("goodbye\n")`},
		{`log(f"{total:.2f} {name}")`, `log(f"{total:.4f} {name}")`},
		{`log(b"a\x00b")`, `log(b"c\x00d")`},
		{`log("\n \n")`, `log("\n  \n")`},
	} {
		if a, b := key(python.Language, "a.py", py(c[0])), key(python.Language, "a.py", py(c[1])); a == b {
			t.Errorf("%s and %s are the same code: %s", c[0], c[1], a)
		}
	}
	rs := func(s string) string { return "fn f() {\n    log(" + s + ");\n}\n" }
	for _, c := range [][2]string{{`r"a"`, `"a"`}, {`r#"a"#`, `br"a"`}, {`"a\n"`, `"b\n"`}} {
		if a, b := key(rust.Language, "a.rs", rs(c[0])), key(rust.Language, "a.rs", rs(c[1])); a == b {
			t.Errorf("%s and %s are the same code: %s", c[0], c[1], a)
		}
	}
	if a, b := key(python.Language, "a.py", py("x = g(a, \\\n        b)")), key(python.Language, "a.py", py("x = g(a, b)  # note")); a != b {
		t.Errorf("layout is code: %q %q", a, b)
	}
}

func TestOpenedOneLineBody(t *testing.T) {
	one := "package p\n\nfunc f() {\n\tdefer func() { cleanup(work) }()\n}\n"
	many := "package p\n\nfunc f() {\n\tdefer func() {\n\t\ta()\n\t\tb()\n\t\tcleanup(work)\n\t}()\n}\n"
	b, h := skeletons(t, golang.Language, "a.go", one, many, []levels.Hunk{{Os: 4, Oc: 1, Ns: 4, Nc: 5}})
	if got := cuts(b); got != "run 4-4" {
		t.Errorf("base: %s", got)
	}
	if got := cuts(h); !strings.HasPrefix(got, "host 4-4") {
		t.Errorf("head: %s", got)
	}
}

func TestLongReturnKeepsHead(t *testing.T) {
	base := "fn f(x: u8) -> u8 {\n    return compute_the_long_value(first_argument, second_argument, third);\n}\n"
	head := "fn f(x: u8) -> u8 {\n    return match x {\n        1 => 2,\n        _ => 3,\n    };\n}\n"
	_, h := skeletons(t, rust.Language, "a.rs", base, head, []levels.Hunk{{Os: 2, Oc: 1, Ns: 2, Nc: 4}})
	if h[0].Text != "return:" {
		t.Errorf("%q", h[0].Text)
	}
}

func TestReturnOfClosure(t *testing.T) {
	for _, src := range []string{
		"fn f(v: V) -> R {\n    return Ok(v.map(|y| {\n        a(y);\n        b(y);\n        c(y);\n        y\n    }));\n}\n",
		"fn f(v: V) -> R {\n    v.iter().map(|y| {\n        a(y);\n        b(y);\n        c(y);\n        y\n    }).collect()\n}\n",
	} {
		f, err := rust.Language.Parse("a.rs", src)
		if err != nil {
			t.Fatal(err)
		}
		slots := f.Skeleton(f.Find("f"), nil)
		ctx := &Ctx{Lex: rust.Lexicon, Slots: slots}
		if p := OwnSide(ctx, "return v mapped", f.Lines(), slots[0].S, slots[0].E); len(p) > 0 {
			t.Errorf("%s: %v", src, p)
		}
		if p := OwnSide(ctx, "return v mapped", f.Lines(), 2, len(f.Lines())-2); len(p) > 0 { // the line above: all of it
			t.Errorf("%s: %v", src, p)
		}
		if p := OwnSide(ctx, "return y", f.Lines(), 3, 5); len(p) == 0 {
			t.Error("a closure's body returns")
		}
	}
}

func TestCompareWordsOfCode(t *testing.T) {
	for _, c := range []struct {
		l    lang.Language
		text string
		code string
	}{{rust.Language, "s = State::New", "s = State::New;"}, {python.Language, "s = Status.NEW", "s = Status.NEW"}, {python.Language, "s = Now()", "s = Now()"},
		{golang.Language, "d = NOW", "d = NOW"}, {rust.Language, "k = previously", "k = previously;"}} {
		if p := OwnSide(&Ctx{Lex: c.l.Lexicon()}, c.text, []string{c.code}, 1, 1); len(p) > 0 {
			t.Errorf("%s: %v", c.text, p)
		}
		if p := OwnSide(&Ctx{Lex: c.l.Lexicon()}, "the new way", []string{"x = 1"}, 1, 1); len(p) == 0 {
			t.Error("a comparison passed")
		}
	}
}

// The function itself starts on a changed line: its base line is the paired one.
func TestOpenedPairedLine(t *testing.T) {
	long := "function f() {\n  define(alpha, beta, {\n    update(value) {\n      if (p) {\n        warn()\n      }\n      a.x = v\n    },\n  })\n}\n"
	short := "function f() {\n  define(alpha, beta, {\n    update(value, extra) {\n      a.x = v\n    },\n  })\n}\n"
	b, h := skeletons(t, ts.Language, "a.ts", long, short, []levels.Hunk{{Os: 3, Oc: 4, Ns: 3, Nc: 1}})
	if b[0].Kind != "host" || h[0].Kind != "host" {
		t.Errorf("base %s, head %s", cuts(b), cuts(h))
	}
}

// phraseAsker answers every slot with one phrase, and keeps the prompts.
type phraseAsker struct {
	phrase  string
	prompts []string
}

var reSlotID = regexp.MustCompile(`(?m)^(s\d+) \(`)

func (a *phraseAsker) Ask(q string) (string, float64, error) {
	if isVerify(q) {
		return "[]", 0, nil
	}
	a.prompts = append(a.prompts, q)
	var out []string
	for _, m := range reSlotID.FindAllStringSubmatch(q, -1) {
		out = append(out, fmt.Sprintf("%q: %q", m[1], a.phrase))
	}
	return "{" + strings.Join(out, ", ") + "}", 0, nil
}

// build runs Build itself: what the other tests call in parts.
func build(t *testing.T, l lang.Language, file, base, head, phrase string, hunks []levels.Hunk) (*levels.Data, *phraseAsker) {
	t.Helper()
	P, err := prompts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cache, err := model.OpenCache(filepath.Join(t.TempDir(), "cache.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	parse := func(src string) lang.File {
		if src == "" {
			return nil
		}
		f, err := l.Parse(file, src)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	m := &gitx.LineMap{Hunks: hunks, HeadToBase: map[int]int{}, Added: map[int]bool{}, Deleted: map[int]bool{}}
	for _, k := range hunks {
		for n := k.Os; n < k.Os+k.Oc; n++ {
			m.Deleted[n] = true
		}
		for n := k.Ns; n < k.Ns+k.Nc; n++ {
			m.Added[n] = true
		}
	}
	a := &phraseAsker{phrase: phrase}
	in := Input{Name: "f", File: file, Head: parse(head), Map: m}
	if base == "" {
		in.Status = "new"
	} else {
		in.Base = parse(base)
	}
	d, err := (&Builder{Model: a, Cache: cache, Prompts: P}).Build(in)
	if err != nil {
		t.Fatal(err)
	}
	return d, a
}

func TestBuildAlike(t *testing.T) {
	src := func(s string) string { return "package p\n\nfunc f() {\n" + s + "}\n" }
	long := "\tconfig.files.scan(folder, depth, fileNames, extensions)\n"
	// a comment is no change of code: head takes base's phrase, and the model is asked once
	d, a := build(t, golang.Language, "a.go", src(long), src("\t// note\n"+long), "scan folder", []levels.Hunk{{Os: 3, Oc: 0, Ns: 4, Nc: 1}})
	if len(a.prompts) != 1 || d.Head.Levels[3][0].Text != d.Base.Levels[3][0].Text {
		t.Errorf("%d prompts, base %q, head %q", len(a.prompts), d.Base.Levels[3][0].Text, d.Head.Levels[3][0].Text)
	}
	// both versions are cut where head adds a statement
	d, _ = build(t, golang.Language, "a.go", src("\ta()\n\tb()\n"), src("\ta()\n\tx()\n\tb()\n"), "step", []levels.Hunk{{Os: 4, Oc: 0, Ns: 5, Nc: 1}})
	if len(d.Base.Levels[3]) != 2 || len(d.Head.Levels[3]) != 3 {
		t.Errorf("base %d lines, head %d", len(d.Base.Levels[3]), len(d.Head.Levels[3]))
	}
	// Rust's results are known from the skeleton: "return" over a last expression is asked for once
	rs := func(arg string) string {
		return "fn f(v: V) -> R {\n    compute_the_result_of(" + arg + ", with_options, and_more_of_them)\n}\n"
	}
	for _, c := range []struct{ base, head string }{{rs("first"), rs("second")}, {"", rs("second")}} {
		var hunks []levels.Hunk
		if c.base != "" {
			hunks = []levels.Hunk{{Os: 2, Oc: 1, Ns: 2, Nc: 1}}
		}
		d, _ = build(t, rust.Language, "a.rs", c.base, c.head, "result of second, first", hunks)
		for _, m := range d.RuleMisses {
			if strings.Contains(m, "does not return") {
				t.Errorf("base %q: %s", c.base, m)
			}
		}
	}
}

func TestAlignReturnsEdges(t *testing.T) {
	goFn := func(s ...string) string {
		src := "package p\n\nfunc f() int {\n"
		for _, x := range s {
			src += "\tif w {\n\t\treturn " + x + "\n\t}\n"
		}
		return src + "\treturn 1\n}\n"
	}
	// head's value is the longer one
	b, h := skeletons(t, golang.Language, "a.go", goFn("values[int(lowerIndex)]"), goFn("values[int(lowerIndex)].F"), []levels.Hunk{{Os: 5, Oc: 1, Ns: 5, Nc: 1}})
	if b[0].Exit != "return values[int(lowerIndex)]" || h[0].Exit != "return values[int(lowerIndex)].F" {
		t.Error(b[0].Exit, h[0].Exit)
	}
	// two guards become one: not one for one, so neither changes
	b, h = skeletons(t, golang.Language, "a.go", goFn("a", "values[int(lowerIndex)].F"), goFn("b"), []levels.Hunk{{Os: 4, Oc: 6, Ns: 4, Nc: 3}})
	if b[1].Exit != "return" || h[0].Exit != "return b" {
		t.Error(b[1].Exit, h[0].Exit)
	}
}

func TestJumpExits(t *testing.T) {
	exits := func(l lang.Language, file, src string) string {
		f, err := l.Parse(file, src)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range f.Skeleton(f.Find("f"), nil) {
			if s.Kind == "guard" {
				out = append(out, fmt.Sprintf("%s (%s, %s)", s.Exit, s.Long, s.Bare))
			}
		}
		return strings.Join(out, " | ")
	}
	long := "continue processTheNextMessageInTheQueue"
	if got := exits(golang.Language, "a.go", "package p\n\nfunc f() {\nprocessTheNextMessageInTheQueue:\n\tfor {\n\t\tfor {\n\t\t\tif c {\n\t\t\t\t"+long+"\n\t\t\t}\n\t\t}\n\t}\n}\n"); got != long+" ("+long+", "+long+")" {
		t.Error(got)
	}
	src := "fn f() {\n    let r = 'o: loop {\n        if a { break 'o compute(first_argument); }\n        if b { break 'o 1; }\n        if c { break; }\n        if d { break 'o compute(first_argument, second_argument, third_one); }\n    };\n}\n"
	if got := exits(rust.Language, "a.rs", src); got != "break 'o (break 'o compute(first_argument), break 'o) | break 'o 1 (break 'o 1, break 'o) | break (break, break) | break 'o (, break 'o)" {
		t.Error(got)
	}
	// a jump of its own line
	f, _ := rust.Language.Parse("a.rs", "fn f() {\n    loop {\n        a();\n        break Foo {\n            a: 1,\n            b: 2,\n        };\n    }\n}\n")
	for _, s := range f.Skeleton(f.Find("f"), nil) {
		if s.Kind == "jump" && s.Text != "break Foo { a: 1, b: 2, }" {
			t.Errorf("%q", s.Text)
		}
	}
}

// Each form that a language's hint tells the model to write passes the operator rule.
func TestHintsPass(t *testing.T) {
	for _, c := range []struct {
		l    lang.Language
		code string
		ok   []string
		bad  []string
	}{
		{golang.Language, "if s.conf != nil {", []string{"if conf set", "if conf != nil"}, []string{"if conf nil"}},
		{golang.Language, "if s.conf == nil {", []string{"if conf == nil", "if no conf"}, []string{"if conf"}},
		{python.Language, "if self.conf is not None:", []string{"if conf is not None", "if conf set"}, []string{"if conf None"}},
		{python.Language, "if conf != None:", []string{"if conf is not None"}, nil},
		{python.Language, "if self.conf is None:", []string{"if conf is None", "if no conf"}, []string{"if conf"}},
		{rust.Language, "if self.conf.is_some() {", []string{"if conf set", "if conf is some", "if self.conf.is_some()"}, []string{"if conf none"}},
		{rust.Language, "if self.conf.is_none() {", []string{"if conf is none", "if no conf"}, []string{"if conf"}},
		{python.Language, "if not self.conf:", []string{"if not conf", "if conf missing"}, []string{"if conf"}},
	} {
		dropped := func(text string) bool {
			return len(DroppedOperators(c.l.Lexicon(), text, []string{c.code}, 1, 1, map[int]bool{1: true})) > 0
		}
		for _, s := range c.ok {
			if dropped(s) {
				t.Errorf("%s: %q does not pass", c.code, s)
			}
		}
		for _, s := range c.bad {
			if !dropped(s) {
				t.Errorf("%s: %q passes", c.code, s)
			}
		}
	}
}

func TestFormFeedIsLayout(t *testing.T) {
	f, err := python.Language.Parse("a.py", "import x\n\f\ndef f():\n    a()\n\f\n    c()\n")
	if err != nil {
		t.Fatal(err)
	}
	s := f.Skeleton(f.Find("f"), nil)
	if len(s) != 2 || s[0].Key != "a ( )" || s[1].Key != "c ( )" {
		t.Errorf("%+v", s)
	}
}

// A method that moved comes from the one that head no longer has, not from the first of its name.
func TestMovedFrom(t *testing.T) {
	parse := func(src string) lang.File {
		f, err := python.Language.Parse("a.py", src)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	m := func(c string) string { return "class " + c + ":\n    def __init__(self):\n        a()\n" }
	b, h := parse(m("A")+m("C")), parse(m("A")+m("D"))
	if x := lang.MovedFrom(b, h, "D.__init__"); x == nil || x.Name != "C.__init__" {
		t.Errorf("%+v", x)
	}
	if x := lang.MovedFrom(b, b, "E.__init__"); x != nil {
		t.Errorf("%+v", x)
	}
}

// A note says that code moved only when nothing else changed under the line.
func TestDeltaCodeMore(t *testing.T) {
	src := func(op string) string {
		return "package p\n\nfunc f() {\n\tsend(\n\t\talpha " + op + " beta,\n\t\tgamma)\n}\n"
	}
	d, _ := build(t, golang.Language, "a.go", src("+"), src("-"), "send", []levels.Hunk{{Os: 4, Oc: 3, Ns: 4, Nc: 3}})
	if got := d.Head.Levels[3][0].DeltaCode; got != "send(…" {
		t.Errorf("%q", got)
	}
}
