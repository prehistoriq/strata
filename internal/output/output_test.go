package output

import (
	"bytes"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/app"
	"github.com/prehistoriq/strata/internal/engine"
	"github.com/prehistoriq/strata/internal/inspect"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/store"
	"github.com/prehistoriq/strata/internal/upper"
)

func line(text string, indent, s, e, from, to int) *levels.Line {
	return &levels.Line{Text: text, Indent: indent, S: s, E: e, From: from, To: to}
}

// sample is a build of two functions: total (changed: one line of three) and fresh (new).
func sample(t *testing.T) *store.Build {
	code := []string{"function total(xs) {", "  let s = 0", "  for (const x of xs) s += x", "  return s", "}"}
	newCode := []string{"function total(xs) {", "  let s = 0", "  for (const x of xs) s += x * 2", "  return s", "}", "function fresh() {", "  return 1", "}"}
	side := func(code []string, mid string) *levels.Side {
		return &levels.Side{Sig: "total(xs)", S: 1, E: 5, Code: code, Levels: map[int][]*levels.Line{
			1: {line("start s at 0", 0, 2, 2, 0, 0), line(mid, 0, 3, 3, 1, 1), line("return s", 0, 4, 4, 2, 2)},
			2: {line("s = 0", 0, 2, 2, 0, 0), line(mid, 0, 3, 3, 1, 1), line("return s", 0, 4, 4, 2, 2)},
			3: {line("s = 0", 0, 2, 2, -1, -1), line(mid, 0, 3, 3, -1, -1), line("return s", 0, 4, 4, -1, -1)},
		}}
	}
	total := &levels.Data{File: "src/a.ts", Fn: "total", Base: side(code, "add each x to s"), Head: side(newCode, "add each x doubled to s"),
		Added: []int{3}, Deleted: []int{3}, Hunks: []levels.Hunk{{Os: 3, Oc: 1, Ns: 3, Nc: 1}},
		H2B: levels.IntMap{1: 1, 2: 2, 4: 4, 5: 5}, P2B: levels.IntMap{3: 3}, Stats: levels.Stats{Calls: 3, Cost: 0.123456}}
	fh := &levels.Side{Sig: "fresh()", S: 6, E: 8, Code: newCode, Levels: map[int][]*levels.Line{
		1: {line("return 1", 0, 7, 7, 0, 0)}, 2: {line("return 1", 0, 7, 7, 0, 0)}, 3: {line("return 1", 0, 7, 7, -1, -1)}}}
	fresh := &levels.Data{File: "src/a.ts", Fn: "fresh", Status: "new", Base: levels.Empty(), Head: fh, Added: []int{6, 7, 8}, Hunks: []levels.Hunk{{Os: 5, Oc: 0, Ns: 6, Nc: 3}}}
	s := upper.ParseSummary("In short: Doubles the total. [F1#1]\n## The total doubles\nBefore: the sum. [F1#1]\nNow: twice the sum. [F1#1][a.ts:2-3]\n## Review points\n- Check callers. [S1]\n")
	s.Problems, s.LeftOut = []string{"x"}, []string{"big.json (cut)"}
	u := upper.Data{Version: "v", Kind: upper.KindSummary, Summary: s, Intro: s.Intro.Text, Misses: []string{"y"},
		PR: []upper.Quote{{Src: "doc comment of total", Text: "Sums twice."}},
		Sources: []upper.Source{{ID: "S1", Name: "PR title", Text: "double the total"}, {ID: "S2", Name: "doc comment of total", Text: "Starts at zero.", Fn: "src/a.ts\x00total"},
			{ID: "S3", Name: "doc comment of total", Text: "Sums twice.", Fn: "src/a.ts\x00total"}},
		Fns: []*upper.Fn{{ID: "F1", File: "src/a.ts", Fn: "total"}}}
	uj, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	return &store.Build{Commit: strings.Repeat("c", 40), Upper: uj, Funcs: []*levels.Data{total, fresh},
		Meta: store.Meta{Engine: "e", Model: "sonnet", Models: []string{"sonnet", "opus"}, CostUnknown: true, Prompts: "p", Rule3: "fn", Base: base, Head: head, Created: "2026-11-19T10:00:00Z",
			PR:      &store.PRRef{Host: "github.com", Owner: "o", Repo: "r", Number: 7, Title: "Double"},
			Skipped: []store.FnEntry{{Name: "it", File: "a.test.ts", Status: "new", Changed: 4, Reason: "a test"}}}}
}

func TestBuildOf(t *testing.T) {
	d, err := BuildOf(sample(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if d.Schema != Schema || d.Kind != KindBuild || d.Build.Ref != "refs/strata/pr/github/o/r/7" || d.Change.PR.Number != 7 || len(d.Build.Models) != 2 || !d.Build.CostUnknown {
		t.Fatalf("head: %+v %+v", d.Head, d.Build)
	}
	if len(d.Functions) != 2 {
		t.Fatalf("%d functions", len(d.Functions))
	}
	total, fresh := d.Functions[0], d.Functions[1]
	if total.ID != "F1" || fresh.ID != "F2" {
		t.Errorf("ids %s %s: a function the summary does not name gets the next free id", total.ID, fresh.ID)
	}
	if fresh.Status != "new" || fresh.Base != nil || fresh.Head == nil || total.Status != "changed" {
		t.Errorf("sides: %s base %v head %v", fresh.Status, fresh.Base, fresh.Head)
	}
	if total.Stats.AddedLines != 1 || total.Stats.Cost != 0.1235 {
		t.Errorf("stats %+v", total.Stats)
	}
	// the level-1 diff: same, changed, same
	var ops []string
	for _, e := range total.Levels[0].Entries {
		ops = append(ops, e.Op)
	}
	if strings.Join(ops, " ") != "same changed same" {
		t.Errorf("level 1 ops: %v", ops)
	}
	if e := total.Levels[0].Entries[1]; e.Op != "changed" || e.Base[0] != 1 || e.Head[0] != 1 {
		t.Errorf("entry 1 %+v", e)
	}
	if l := total.Head.Levels["1"][1]; l.From == nil || *l.From != 1 || total.Head.Levels["3"][1].From != nil {
		t.Error("from/to: set below level 3, absent at level 3")
	}
	if total.Head.Code.Start != 1 || len(total.Head.Code.Lines) != 5 {
		t.Errorf("code %+v", total.Head.Code)
	}
	if total.Code.ChangedHeadToBase["3"] != 3 || total.Code.Hunks[0].HeadStart != 3 {
		t.Errorf("code diff %+v", total.Code)
	}
	// quotes name their source by id: of two sources with one name, the one that holds the quote
	if q := d.Intent.PR[0]; q.Source != "S3" || q.Name != "doc comment of total" {
		t.Errorf("quote %+v", q)
	}
	if d.Intent.Sources[1].Function != "F1" {
		t.Errorf("sources %+v", d.Intent)
	}
	if len(d.LeftOut.Functions) != 1 || d.LeftOut.Outside == nil {
		t.Errorf("left out %+v", d.LeftOut)
	}

	// --fn keeps one function and its id
	one, _ := BuildOf(sample(t), "fresh")
	if len(one.Functions) != 1 || one.Functions[0].ID != "F2" {
		t.Errorf("--fn: %+v", one.Functions)
	}
}

// A summary's citations name functions by the id the build document gives them.
func TestSummaryBuildIDs(t *testing.T) {
	d, err := BuildOf(sample(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if d.Upper.Kind != "summary" || d.Upper.Summary == nil || d.Upper.Intro != "Doubles the total." {
		t.Fatalf("upper: %+v", d.Upper)
	}
	c := d.Upper.Summary.Sections[0].Lines[1].Cites
	if len(c) != 2 || c[0].Fn != "F1" || *c[0].Entry != 0 || c[1].Path != "a.ts" || d.Functions[0].ID != "F1" || d.Functions[0].Name != "total" {
		t.Errorf("cites %+v, function %s %s", c, d.Functions[0].ID, d.Functions[0].Name)
	}
}

func TestBuildWithoutUpper(t *testing.T) {
	b := sample(t)
	b.Upper = nil
	d, err := BuildOf(b, "")
	if err != nil {
		t.Fatal(err)
	}
	if d.Upper != nil || d.Intent != nil || d.Functions[0].ID != "F1" || d.Functions[1].ID != "F2" {
		t.Errorf("no upper: %+v %+v", d.Upper, d.Intent)
	}
}

// Every key a document writes is a property in the JSON Schema, so the schema and the code do not drift apart.
func TestKeysInSchema(t *testing.T) {
	raw, err := os.ReadFile("../../docs/schema/strata-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	var props func(v any)
	props = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if p, ok := x["properties"].(map[string]any); ok {
				for k := range p {
					known[k] = true
				}
			}
			for _, y := range x {
				props(y)
			}
		case []any:
			for _, y := range x {
				props(y)
			}
		}
	}
	props(schema)
	b, _ := BuildOf(sample(t), "")
	parsed, err := inspect.Parse("a.ts", "export function f(a: number) {\n  const b = a + 1;\n  if (b > 2) return b;\n  return g(b);\n}\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	diff := &inspect.Diff{Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40), Functions: []*inspect.FnDiff{{File: "a.ts", Name: "f", Status: "changed",
		Base: parsed.Functions[0].Fn, Head: parsed.Functions[0].Fn, Added: []int{2}, Deleted: []int{2}, Hunks: []levels.Hunk{{Os: 2, Oc: 1, Ns: 2, Nc: 1}},
		H2B: levels.IntMap{1: 1}, P2B: levels.IntMap{2: 2}, Spans: engine.Spans{Head: []engine.Span{{N: 2, Last: 2, Toks: []string{"1"}, Need: []string{"1"}}}}}}}
	docs := []any{b, ErrorOf("x"), HistoryOf("r", nil), BuildsOf(nil), ParseOf(parsed, strings.Repeat("c", 40)), DiffOf(diff, nil),
		&Plan{Head: head(KindPlan), Estimate: 2, Functions: []FnEntry{{Estimate: 1}}},
		SharedOf(KindFetch, "origin", []app.Moved{{Ref: "refs/strata/tree/a", State: "replaced", From: strings.Repeat("a", 40), To: strings.Repeat("b", 40), Why: "w"}})}
	missing := map[string]bool{}
	var keys func(path string, v any)
	keys = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, y := range x {
				// maps keyed by numbers (levels, line maps) have no fixed keys
				if strings.Trim(k, "0123456789") != "" && !known[k] {
					missing[path+"."+k] = true
				}
				keys(path+"."+k, y)
			}
		case []any:
			for _, y := range x {
				keys(path, y)
			}
		}
	}
	for _, d := range docs {
		var buf bytes.Buffer
		if err := Write(&buf, d, false); err != nil {
			t.Fatal(err)
		}
		var v any
		json.Unmarshal(buf.Bytes(), &v)
		keys("", v)
	}
	if len(missing) > 0 {
		var m []string
		for k := range missing {
			m = append(m, k)
		}
		sort.Strings(m)
		t.Errorf("keys not in the schema: %v", m)
	}
}

// parse: a plain use has no object; a member call's object is its receiver; under --fn every id a use points at is
// listed; a short plain statement is a line the build writes itself.
func TestParseNames(t *testing.T) {
	src := "import path from \"path\";\nconst LIMIT = 3;\n\nexport function f(p: string) {\n  const b = path.basename(p);\n  return b.length > LIMIT;\n}\n\nexport function g() {\n  return 1;\n}\n"
	parsed, err := inspect.Parse("a.ts", src, []string{"f"})
	if err != nil {
		t.Fatal(err)
	}
	d := ParseOf(parsed, "")
	ids := map[int]string{}
	for _, b := range d.Names.Bindings {
		ids[b.ID] = b.Name
	}
	for _, r := range d.Names.Refs {
		if r.Binding != nil && ids[*r.Binding] == "" {
			t.Errorf("ref %s line %d points at binding %d, which is not listed", r.Name, r.Line, *r.Binding)
		}
		switch {
		case r.Member && r.Name == "basename":
			if r.Object == nil || ids[*r.Object] != "path" {
				t.Errorf("basename: object %v, want the binding of path", r.Object)
			}
		case !r.Member && r.Object != nil:
			t.Errorf("plain use %s line %d has object %d", r.Name, r.Line, *r.Object)
		}
	}
	if ids[0] != "path" {
		t.Errorf("the import used in f is listed: %v", ids)
	}
	var lines []string
	for _, s := range d.Functions[0].Slots {
		lines = append(lines, s.Line)
	}
	if lines[0] != "b = path.basename(p)" || d.Functions[0].Slots[0].Text == "" {
		t.Errorf("simple statement: %q (text %q)", lines[0], d.Functions[0].Slots[0].Text)
	}
}

func TestTreeBuildRef(t *testing.T) {
	b := &store.Build{Meta: store.Meta{Base: app.EmptyTree, Head: strings.Repeat("a", 40), Functions: []store.FnEntry{}}, Commit: strings.Repeat("b", 40)}
	d, err := BuildOf(b, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "refs/strata/tree/" + strings.Repeat("a", 40); d.Build.Ref != want {
		t.Errorf("ref %q, want %q", d.Build.Ref, want)
	}
}
