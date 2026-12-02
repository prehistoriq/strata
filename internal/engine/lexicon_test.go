package engine

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/golang"
	"github.com/prehistoriq/strata/internal/lang/rust"
	"github.com/prehistoriq/strata/internal/lang/ts"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

// hash is a language with "#" comments, "//" as an operator and ":=" as assignment: what the rules must take from
// the lexicon, not from TypeScript.
func hash() *lang.Lexicon {
	cut := func(l string) string { l, _, _ = strings.Cut(l, "#"); return l }
	x := *ts.Lexicon
	x.ID = "hash"
	x.Keywords = lang.Words("def", "let")
	x.Assign = regexp.MustCompile(`^\s*(\w+)\s*:=(.*)$`)
	x.IsComment = func(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), "#") }
	x.CutComment = cut
	x.LineComments = func(c string) string {
		ls := strings.Split(c, "\n")
		for i := range ls {
			ls[i] = cut(ls[i])
		}
		return strings.Join(ls, "\n")
	}
	x.Strip = x.LineComments
	x.NoValue = lang.Words("nil")
	x.Operators = func(l string) []lang.Op {
		if m := regexp.MustCompile(`(\w+) is missing`).FindStringSubmatch(l); m != nil {
			return []lang.Op{{Op: "undef", Tok: m[1], Code: m[0]}}
		}
		return nil
	}
	return &x
}

func TestRulesReadTheLexicon(t *testing.T) {
	x := hash()
	eq(t, CodeNames(x, "def total // divisor # hidden").List, []string{"total", "divisor"})
	eq(t, CodeNames(ts.Lexicon, "def total // divisor # hidden").List, []string{"def", "total"})
	eq(t, IsComment(x, "# note"), true)
	eq(t, IsComment(ts.Lexicon, "# note"), false)
	match(t, OwnSide(&Ctx{Lex: x}, "bogus := nothing(ctx)", []string{"err := fetch(ctx)"}, 1, 1), `assigns "bogus"`)
	eq(t, len(DroppedOperators(x, "user is loaded", []string{"if user is missing"}, 1, 1, map[int]bool{1: true})), 1)
	eq(t, len(DroppedOperators(ts.Lexicon, "user is loaded", []string{"if user is missing"}, 1, 1, map[int]bool{1: true})), 0)
	nilSpan := []Span{{N: 1, Toks: []string{"nil"}, Need: []string{"nil"}}}
	_, m := MissingSpans(x, nilSpan, "limit if set", 1, 1)
	eq(t, len(m), 0)
	_, m = MissingSpans(ts.Lexicon, nilSpan, "limit if set", 1, 1)
	eq(t, len(m), 1)
	sp := SpansOf(x, []levels.Hunk{{Os: 1, Oc: 1, Ns: 1, Nc: 1}}, []string{"total // divisor"}, []string{"total // factor"})
	eq(t, toks(sp.Head), [][]string{{"factor"}})
}

// Equal code of two languages must not share a cached answer; TypeScript keeps the keys it had.
func TestSideKey(t *testing.T) {
	r := &run{Builder: &Builder{Model: noAsk{}}}
	side := func(x *lang.Lexicon) *side { return &side{ctx: &Ctx{Lex: x}} }
	eq(t, r.sideKey(side(ts.Lexicon), "phrase", "a"), r.key("phrase", "a"))
	if r.sideKey(side(hash()), "phrase", "a") == r.key("phrase", "a") {
		t.Error("a language with an ID shares TypeScript's key")
	}
}

// What a TypeScript lexicon passed or refused wrongly on Go code.
func TestGoRules(t *testing.T) {
	x := golang.Lexicon
	code := []string{"	user, err := s.load(ctx, id)", "	if err != nil || user == nil {", "		return nil, ErrNoUser", "	}"}
	match(t, OwnSide(&Ctx{Lex: x}, "account := s.load(ctx, id)", code, 1, 1), `assigns "account"`)
	match(t, OwnSide(&Ctx{Lex: x}, "user, err = s.fetch(ctx, id)", code, 1, 1), `calls "s\.fetch`)
	eq(t, len(OwnSide(&Ctx{Lex: x}, "user, err := s.load(ctx, id)", code, 1, 1)), 0)
	eq(t, len(OwnSide(&Ctx{Lex: x}, "r, ok = v.(Reader)", []string{"r, ok := v.(Reader)"}, 1, 1)), 0)
	eq(t, len(OwnSide(&Ctx{Lex: x}, "now = time.Now()", []string{"now := time.Now()"}, 1, 1)), 0)
	match(t, OwnSide(&Ctx{Lex: x}, "now loads user", code, 1, 1), `says "now"`)
	match(t, OwnSide(&Ctx{Lex: x}, "return label by kind", []string{"	switch k {", "	case 1:", "		return a", "	}"}, 1, 4), `says "return"`)
	eq(t, len(OwnSide(&Ctx{Lex: x}, "if k is 1: return label", []string{"	switch k {", "	case 1:", "		return a", "	}"}, 1, 4)), 0)
	eq(t, len(OwnSide(&Ctx{Lex: x}, "return n", []string{"func n() int { return 1 }"}, 1, 1)), 0)
	match(t, OwnSide(&Ctx{Lex: x}, "return label", []string{"	f(func() {", "		return a", "	})"}, 1, 3), `says "return"`)
	dropped := func(text string) int { return len(DroppedOperators(x, text, code, 2, 2, map[int]bool{2: true})) }
	for text, n := range map[string]int{"if err or user": 1, "if err or no user": 0, "if err or user == nil": 0, "if err or user is nil": 0, "user := load": 0} {
		if dropped(text) != n {
			t.Errorf("%s: %d dropped, want %d", text, dropped(text), n)
		}
	}
	eq(t, LiteralsOf(x, "a := `raw one` + \"two\"").List, []string{"raw one", "two"})
	eq(t, CodeNames(x, "u := \"http://host/path\" // note\nuse(u, total)").List, []string{"use", "total"})
	sp := SpansOf(x, []levels.Hunk{{Os: 1, Oc: 1, Ns: 1, Nc: 1}}, []string{"run(ctx, limit)"}, []string{"go run(ctx, nil)"})
	eq(t, toks(sp.Head), [][]string{{"go", "nil"}})
}

// Rust's returns are known from the skeleton: a last expression returns, one inside a closure or a match does not.
func TestTreeReturns(t *testing.T) {
	src := "fn f(a: u8) -> R {\n    go(|x| -> u8 {\n        a();\n        b();\n        x\n    });\n    if a == 1 {\n        return Err(a);\n    }\n    match a {\n        2 => {\n            log();\n            Ok(2)\n        }\n        _ => Ok(3),\n    };\n    Ok(a)\n}\n"
	S, err := rust.Parse("a.rs", src)
	if err != nil {
		t.Fatal(err)
	}
	ctx := &Ctx{Lex: rust.Lexicon, Slots: S.Skeleton(S.Find("f"), nil)}
	says := func(text string, s, e int) int { return len(OwnSide(ctx, text, S.Lines(), s, e)) }
	eq(t, says("return Ok(a)", 17, 17), 0)
	eq(t, says("return the result", 10, 17), 0)
	eq(t, says("return on error", 7, 9), 0)
	eq(t, says("return x", 2, 6), 1) // only its closure returns
	eq(t, says("return x", 5, 5), 0)
	eq(t, says("return Ok", 10, 16), 1) // a case of a match that is no result
	eq(t, len(OwnSide(&Ctx{Lex: ts.Lexicon}, "return a", []string{"  f(() => {", "    return a", "  })"}, 1, 3)), 1)
}

// The phrase and rewrite steps ask the model again for equal code of another language.
func TestStepsKeyByLanguage(t *testing.T) {
	cache, err := model.OpenCache(filepath.Join(t.TempDir(), "cache.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	m := countAsk{&asked}
	P, err := prompts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	line := func(t string) *Line { return &Line{S: 1, E: 1, Text: t} }
	step := func(x *lang.Lexicon) int {
		r := &run{Builder: &Builder{Model: m, Cache: cache, Prompts: P}, name: "f"}
		code := []string{"load(user, limit)"}
		S := &side{tag: "head", file: "a", lines: code, ctx: &Ctx{Lex: x, Tag: "head", OtherNames: NewNames(nil), OtherLits: NewNames(nil), FnNames: CodeNames(x, code[0]), FileNames: RawNames(code[0])}}
		before := asked
		if err := r.phraseSlots(S, []*lang.Slot{{ID: "s0", Kind: "run", Depth: 1, S: 1, E: 1, Code: code[0]}}, nil); err != nil {
			t.Fatal(err)
		}
		r.rewrite(S, []*Line{line("load user"), line("load limit"), line("load user"), line("load limit")}, 1, "L2", nil, 90)
		return asked - before
	}
	first, again, other := step(ts.Lexicon), step(ts.Lexicon), step(golang.Lexicon)
	if first != 2 || again != 0 || other != 2 {
		t.Errorf("asked %d, %d again, %d for Go; want 2, 0, 2", first, again, other)
	}
}

type countAsk struct{ n *int }

func (c countAsk) Ask(q string) (string, float64, error) {
	*c.n++
	if strings.Contains(q, "Slots:") {
		return `{"s0": "load user"}`, 0, nil
	}
	return `[{"from": 0, "to": 3, "indent": 0, "text": "load user"}]`, 0, nil
}

type noAsk struct{}

func (noAsk) Ask(string) (string, float64, error) { return "", 0, nil }
