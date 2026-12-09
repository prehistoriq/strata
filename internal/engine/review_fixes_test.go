package engine

import (
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/lang/python"
	"github.com/prehistoriq/strata/internal/lang/ts"
	"github.com/prehistoriq/strata/internal/levels"
)

// A bare {label} over {item.label} shows the value the code reads: it is no invented key, and repair keeps it.
func TestInventedKeysMember(t *testing.T) {
	code := []string{"<span>{item.label}</span>", "<b>{row?.count}</b>"}
	eq(t, InventedKeys(ts.Lexicon, "<span> {label}", code), []string(nil))
	eq(t, InventedKeys(ts.Lexicon, "<b> {count}", code), []string(nil))
	// a key: value item is still a key the object must write
	eq(t, InventedKeys(ts.Lexicon, "return {label: x}", code), []string{"label"})
	// a member inside a string is no member
	eq(t, InventedKeys(ts.Lexicon, "{label}", []string{`say("see item.label")`}), []string{"label"})
}

// Python and Go write a dict or map key quoted: it is the code's key, and its value is the code's value.
func TestInventedKeysQuoted(t *testing.T) {
	code := []string{`    return {"repo": r, "content": c}`}
	eq(t, InventedKeys(python.Lexicon, "return {repo, content}", code), []string(nil))
	eq(t, len(InventedValues(python.Lexicon, "return {repo: r, content: c}", code)), 0)
	eq(t, InventedValues(python.Lexicon, "return {repo: x}", code), [][2]string{{"repo", "x"}})
	eq(t, InventedKeys(python.Lexicon, "return {repo, owner}", code), []string{"owner"})
}

// A name the new function still has, outside the line's own range, is not stale: the parent row keeps it.
func TestDropStaleKeepsNamesTheFunctionHas(t *testing.T) {
	head := []string{"function List() {", "  return <ul>", "    {pullRequests.map(p => <li>{p.title}</li>)}", "  </ul>", "}"}
	S := &side{tag: "head", lines: head, ctx: &Ctx{Lex: ts.Lexicon, Tag: "head", OtherText: "return <ol>{pullRequests.map(p => <li>{repoName}</li>)}</ol>"}}
	parent := &Line{Text: "<ul> of pullRequests", S: 2, E: 2}
	gone := &Line{Text: "<li> repoName", S: 3, E: 3}
	child := &Line{Text: "pullRequests.map: <li> p.title", S: 3, E: 3}
	dropStale(S, [3][]*Line{{parent}, {child}, {gone}})
	eq(t, parent.Text, "<ul> of pullRequests")
	eq(t, child.Text, "pullRequests.map: <li> p.title")
	if strings.Contains(gone.Text, "repoName") {
		t.Errorf("a name only the old code has stays: %q", gone.Text)
	}
}

// A model correction that breaks a rule the line kept is refused: too long for its level, a hidden return or
// throw, a chained step, a name its code does not have.
func TestCorrectionBreaks(t *testing.T) {
	code := []string{"function f(id) {", "  if (fresh(id)) return cache.get(id)", "  throw new Error(id)", "}"}
	S := &side{tag: "head", lines: code, ctx: &Ctx{Lex: ts.Lexicon, Tag: "head"}}
	ret := &Line{Text: "return cached user if fresh", S: 2, E: 2}
	thr := &Line{Text: "throw Error(id)", S: 3, E: 3}
	for _, c := range []struct {
		l     *Line
		t     string
		level int
		want  string
	}{
		{ret, "return cache.get(id) if fresh(id)", 1, ""},
		{ret, "if cache is fresh, the cached user from the store map by its id key", 2, "hides the return"},
		{ret, "return cache.get(id) if fresh(id), the cached user from the store map by its id key here", 1, "over the level's"},
		{ret, "check fresh(id); return cache.get(id)", 2, `chains steps`},
		{thr, "fail with Error(id)", 2, "hides the throw"},
		{ret, "return lookup(id) if fresh(id)", 2, "names what its code does not have"},
	} {
		got := correctionBreaks(S, c.l, c.t, c.level)
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.t, got, c.want)
		}
	}
}

// A changed token stays a change when the same token sits on an added line that is not next to its pair: only
// a split-off or joined neighbour counts as where it moved.
func TestSpansMovedOnlyToANeighbour(t *testing.T) {
	base := []string{"result = await retry(alpha, beta, gamma)", "const total = compute(items, options)"}
	head := []string{"result = await refresh(alpha, beta, gamma)", "const total = compute(items, settings)", "log(retry)"}
	sp := SpansOf(ts.Lexicon, []levels.Hunk{{Os: 1, Oc: 2, Ns: 1, Nc: 3}}, base, head)
	found := false
	for _, s := range sp.Base {
		if s.N == 1 && strings.Contains(strings.Join(s.Toks, " "), "retry") {
			found = true
		}
	}
	if !found {
		t.Errorf("the removed retry on base line 1 is no span: %+v", sp.Base)
	}
	// a split: the token went to the line right below, so it did not change
	sp = SpansOf(ts.Lexicon, []levels.Hunk{{Os: 1, Oc: 1, Ns: 1, Nc: 2}}, []string{"x = load(a, retry)"}, []string{"x = load(a,", "  retry)"})
	for _, s := range sp.Base {
		if strings.Contains(strings.Join(s.Toks, " "), "retry") {
			t.Errorf("a token split onto the next line is a span: %+v", sp.Base)
		}
	}
}

// Lines over the same code are Named only when a sibling shows a changed name for them.
func TestEnforceNamesSiblingsNamedOnlyWhenLeaning(t *testing.T) {
	code := []string{"<Row a={x} b={y} />"}
	ctx := &Ctx{Lex: ts.Lexicon, Tag: "head", Changed: map[int]bool{}}
	a, b := &Line{Text: "<Row> a", S: 1, E: 1}, &Line{Text: "b", S: 1, E: 1}
	EnforceNames(ctx, code, []*Line{a, b}, 1)
	if a.Named || b.Named {
		t.Errorf("siblings that lean on nothing are Named: %v %v", a.Named, b.Named)
	}
}
