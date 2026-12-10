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
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

// pairAsker phrases base and head apart and, when asked to check the pairs, corrects the first head line.
type pairAsker struct {
	base, head, fix string
	pairs           []string
}

var reHeadItem = regexp.MustCompile(`(?m)^\s*(\d+)\. \+ \[head`)

func (a *pairAsker) Ask(q string) (string, float64, error) {
	if strings.HasPrefix(q, "You check a diff of two summaries") {
		a.pairs = append(a.pairs, q)
		m := reHeadItem.FindStringSubmatch(q)
		if m == nil {
			return "[]", 0, nil
		}
		return fmt.Sprintf(`[{"line": %s, "why": "keep is still there", "text": "+ [head 4-4] %s"}]`, m[1], a.fix), 0, nil
	}
	if isVerify(q) {
		return "[]", 0, nil
	}
	phrase := a.base
	if strings.Contains(q, "go(c)") {
		phrase = a.head
	}
	var out []string
	for _, m := range reSlotID.FindAllStringSubmatch(q, -1) {
		out = append(out, fmt.Sprintf("%q: %q", m[1], phrase))
	}
	return "{" + strings.Join(out, ", ") + "}", 0, nil
}

// A head line that drops what the new code still has reads as its removal: the pair check, which sees both
// versions of the code, puts it back (ReviewProvider's refresh, PR 287).
func TestCheckPairsPutsBackWhatStayed(t *testing.T) {
	P, err := prompts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cache, err := model.OpenCache(filepath.Join(t.TempDir(), "cache.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	parse := func(s string) lang.File {
		f, err := golang.Language.Parse("a.go", s)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	src := func(arg string) string { return "package p\n\nfunc f() {\n\tx := keep(a) + go(" + arg + ")\n}\n" }
	m := &gitx.LineMap{Hunks: []levels.Hunk{{Os: 4, Oc: 1, Ns: 4, Nc: 1}}, HeadToBase: map[int]int{}, Added: map[int]bool{4: true}, Deleted: map[int]bool{4: true}}
	a := &pairAsker{base: "x = keep(a) + go(b)", head: "x = go(c)", fix: "x = keep(a) + go(c)"}
	in := Input{Name: "f", File: "a.go", Base: parse(src("b")), Head: parse(src("c")), Map: m}
	d, err := (&Builder{Model: a, Cache: cache, Prompts: P}).Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.pairs) != 1 || !strings.Contains(a.pairs[0], "4 − \tx := keep(a) + go(b)") || !strings.Contains(a.pairs[0], "4 + \tx := keep(a) + go(c)") {
		t.Fatalf("want one check showing both versions of the code, got %d:\n%s", len(a.pairs), strings.Join(a.pairs, "\n---\n"))
	}
	for _, k := range []int{1, 2, 3} {
		for _, l := range d.Head.Levels[k] {
			if !strings.Contains(l.Text, "keep(a)") {
				t.Errorf("L%d head %q drops keep(a), which the new code still has", k, l.Text)
			}
		}
	}
	// the answer is cached: building again asks nothing new
	a2 := &pairAsker{base: a.base, head: a.head, fix: a.fix}
	if _, err := (&Builder{Model: a2, Cache: cache, Prompts: P}).Build(in); err != nil {
		t.Fatal(err)
	}
	if len(a2.pairs) != 0 {
		t.Errorf("want the pair check answered from the cache, asked %d times", len(a2.pairs))
	}
}

// firstFix answers the pair check with a correction of its first head line only.
type firstFix struct{ fix string }

func (a firstFix) Ask(q string) (string, float64, error) {
	m := reHeadItem.FindStringSubmatch(q)
	if m == nil {
		return "[]", 0, nil
	}
	return fmt.Sprintf(`[{"line": %s, "why": "refresh is still there", "text": %q}]`, m[1], a.fix), 0, nil
}

// The same text over the same code at two levels is one line to a reader: a correction the answer gives for the
// first is taken for both, else the other level still reads as the removal (ReviewProvider's L2, PR 287).
func TestCheckPairsFixesEachCopy(t *testing.T) {
	P, err := prompts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cache, err := model.OpenCache(filepath.Join(t.TempDir(), "cache.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	mk := func(tag string, code []string) *side {
		return &side{tag: tag, file: "a.go", lines: code, ctx: &Ctx{Lex: golang.Language.Lexicon(), Tag: tag, Changed: map[int]bool{2: true}, FnNames: NewNames(nil), FileNames: NewNames(nil)}}
	}
	B := mk("base", []string{"func f() {", "\trefresh := load", "}"})
	H := mk("head", []string{"func f() {", "\trefresh := load; retry := again", "}"})
	line := func(text string) *Line { return &Line{Text: text, S: 2, E: 2} }
	var lvls [][2][]*Line
	for range 2 {
		lvls = append(lvls, [2][]*Line{{line("refresh = load")}, {line("retry = again")}})
	}
	const fix = "refresh = load, retry = again"
	r := &run{Builder: &Builder{Model: firstFix{fix}, Cache: cache, Prompts: P}, name: "f"}
	r.checkPairs(lvls, nil, nil, B, H, map[string][2]int{"base": {1, 3}, "head": {1, 3}})
	for k, p := range lvls {
		if got := p[1][0].Text; got != fix {
			t.Errorf("L%d head reads %q, want %q", k+1, got, fix)
		}
	}
}

// A word one side shows and the other leaves out, while the code under both has it, reads as a change: the pair
// check is told of each (PR 299's Ago: "</time>" on + only; Commits: "className" on − only).
func TestOneSided(t *testing.T) {
	mk := func(tag string, code []string) *side {
		return &side{tag: tag, lines: code, ctx: &Ctx{Lex: golang.Language.Lexicon(), Tag: tag}}
	}
	B := mk("base", []string{`<time className={className}>{ago(d)}</time>`, `{exactly.tip}`})
	H := mk("head", []string{`<time className={k(className)}>{ago(d)}</time>`, `{exactly.tip}`})
	p := pairShown{
		bs: []*Line{{Text: "<time className> ago(d), exactly.tip", S: 1, E: 2}},
		hs: []*Line{{Text: "<time k + className> ago(d) </time>, exactly.tip", S: 1, E: 2}},
	}
	got := strings.Join(oneSided(p, B, H), "; ")
	if got != "</time> (+ only)" {
		t.Errorf("got %q, want %q", got, "</time> (+ only)")
	}
	// a word in a string is not a name (PR 302: "said" in "as GitHub said earlier"); a template's ${…} part is
	B = mk("base", []string{`<Top note={stale ? "as GitHub said earlier" : ` + "`${n} ok`" + `}>`})
	H = mk("head", []string{`<Top note={said ?? n}>`})
	p = pairShown{
		bs: []*Line{{Text: "<Top note>", S: 1, E: 1}},
		hs: []*Line{{Text: "<Top note={said}>, n", S: 1, E: 1}},
	}
	if got := strings.Join(oneSided(p, B, H), "; "); got != "" {
		t.Errorf("got %q, want none", got)
	}
	p.hs[0].Text = "<Top note={said}>, then"
	p.bs[0].Text = "<Top note> then"
	if got := strings.Join(oneSided(p, B, H), "; "); got != "" {
		t.Errorf("got %q, want none", got)
	}
	// a word that is part of a component's name in both codes counts (PR 317: "tap icon" for <IconTap />);
	// a part of a lowercase name does not, so "set" does not count for setChosen
	B = mk("base", []string{`<span><IconTap /></span>`, `setChosen(x)`})
	H = mk("head", []string{`<span className={lead}><IconTap /></span>`, `setChosen(x)`})
	p = pairShown{
		bs: []*Line{{Text: "show tap icon, set chosen", S: 1, E: 2}},
		hs: []*Line{{Text: "<span lead> showing title", S: 1, E: 2}},
	}
	if got := strings.Join(oneSided(p, B, H), "; "); got != "icon (− only); tap (− only); span (+ only)" {
		t.Errorf("got %q, want icon and tap", got)
	}
	// a name one row shows in an attribute's braces and its partner leaves out of the same attribute (PR 291)
	B = mk("base", []string{"<Link href={i.href} aria-label={`${act(i)}: ${says(i)}`}>{act(i)}</Link>"})
	H = mk("head", []string{"<Link href={i.href} aria-label={`${act(i)}: ${inboxRepo(i)} · ${says(i)}`}>{act(i)}</Link>"})
	p = pairShown{
		bs: []*Line{{Text: "<Link href={i.href} aria-label={`${act(i)}: ${says(i)}`}> {act(i)}", S: 1, E: 1}},
		hs: []*Line{{Text: "<Link href={i.href} aria-label={uses inboxRepo, says(i)}> {act(i)}", S: 1, E: 1}},
	}
	if got := strings.Join(oneSided(p, B, H), "; "); got != "act in aria-label (− only)" {
		t.Errorf("got %q, want act in aria-label", got)
	}
	if got := namesOnly(`x = "said" + ` + "`${n} ok`"); got != `x = "" + (n)` {
		t.Errorf("namesOnly: %q", got)
	}
}

// A pair correction may not name what its own code lines lack, nor copy in another row of its level.
func TestPairFixWrong(t *testing.T) {
	S := &side{tag: "head", lines: []string{
		`said := join(approved, rules)`,
		`return <Top note={said}>`,
		`  <p className="x">Asking</p>`,
		`body := res.json()`,
		`json := 1`,
		`message := 2`,
	}, ctx: &Ctx{Lex: golang.Language.Lexicon(), Tag: "head"}}
	top := &Line{Text: "<Top note={said}>", S: 2, E: 3}
	child := &Line{Text: `<p className> "Asking"`, S: 3, E: 3}
	level := []*Line{top, child}
	for _, c := range []struct {
		l    *Line
		t    string
		want string
	}{
		{top, "<Top note={said}>, rules", "rules is not in its code lines"},
		{top, `<Top note={said}>: <p className> "Asking"`, `it copies the row "<p className> \"Asking\""`},
		{child, `<p className="x"> "Asking"`, ""},
		{&Line{Text: "body = res", S: 4, E: 4}, "body = res json", ""},
		// a prose word the other side's code does not have as a name, and a leading place, may stay
		{top, "<Top note={said}> as the message", ""},
		{child, `after </Top>: <p className> "Asking"`, ""},
	} {
		if got := pairFixWrong(c.l, c.t, S, level, "<Top note={rules}>\n</Top>"); got != c.want {
			t.Errorf("%q: got %q, want %q", c.t, got, c.want)
		}
	}
}

// A row's own code takes in the rows under it: a parent whose range stops where its children's start may name
// what they hold (PR 287: "ask" in ReviewProvider's value memo).
func TestPairFixWrongChildren(t *testing.T) {
	S := &side{tag: "head", lines: []string{
		`value := memo(view,`,
		`  send(ask))`,
		`ask := 1`,
	}, ctx: &Ctx{Lex: golang.Language.Lexicon(), Tag: "head"}}
	parent := &Line{Text: "value = memo with view", S: 1, E: 1}
	child := &Line{Text: "send", S: 2, E: 2, Indent: 1}
	if got := pairFixWrong(parent, "value = memo with view, ask", S, []*Line{parent, child}, "memo(view, ask)"); got != "" {
		t.Errorf("got %q, want none", got)
	}
	if got := pairFixWrong(parent, "value = memo with view, ask", S, []*Line{parent}, "memo(view, ask)"); got == "" {
		t.Errorf("without the child row the fix should be refused")
	}
}

// refusedThenFixed answers with a fix that names code outside its line, then, told why it was refused, a true one.
type refusedThenFixed struct {
	bad, good string
	told      *bool
}

func (a refusedThenFixed) Ask(q string) (string, float64, error) {
	m := reHeadItem.FindStringSubmatch(q)
	if m == nil {
		return "[]", 0, nil
	}
	fix := a.bad
	if strings.Contains(q, "was refused: ") {
		*a.told, fix = true, a.good
	}
	return fmt.Sprintf(`[{"line": %s, "why": "refresh is still there", "text": %q}]`, m[1], fix), 0, nil
}

// A refused fix is asked for again, with the reason: the true part of it is not lost (PR 291's discordMerged kept
// dropping "no mentions allowed" when its fix also took a word from the other side).
func TestCheckPairsRetriesARefusedFix(t *testing.T) {
	P, err := prompts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cache, err := model.OpenCache(filepath.Join(t.TempDir(), "cache.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	mk := func(tag string, code []string) *side {
		return &side{tag: tag, file: "a.go", lines: code, ctx: &Ctx{Lex: golang.Language.Lexicon(), Tag: tag, Changed: map[int]bool{2: true}, FnNames: NewNames(nil), FileNames: NewNames(nil)}}
	}
	B := mk("base", []string{"func f() {", "\trefresh := load(rules)", "}", "rules := 1"})
	H := mk("head", []string{"func f() {", "\trefresh := load; retry := again", "}", "rules := 1"})
	lvls := [][2][]*Line{{{{Text: "refresh = load", S: 2, E: 2}}, {{Text: "retry = again", S: 2, E: 2}}}}
	told := false
	a := refusedThenFixed{bad: "refresh = load, retry = again, rules", good: "refresh = load, retry = again", told: &told}
	r := &run{Builder: &Builder{Model: a, Cache: cache, Prompts: P}, name: "f"}
	r.checkPairs(lvls, nil, nil, B, H, map[string][2]int{"base": {1, 4}, "head": {1, 4}})
	if !told {
		t.Fatal("the second look was not told the fix was refused")
	}
	if got := lvls[0][1][0].Text; got != a.good {
		t.Errorf("head reads %q, want %q", got, a.good)
	}
}

// A line edited on one side brings its pair on the other side into the next check.
func TestWithPartners(t *testing.T) {
	b, h := &Line{Text: "<Top a, span>", S: 1, E: 1}, &Line{Text: "<Top a, span, said>", S: 1, E: 1}
	other := &Line{Text: "x", S: 3, E: 3}
	lvls := [][2][]*Line{{{b, other}, {h, other}}}
	below := func(hh, bb *Line) bool { return hh == h || bb == b }
	eb, eh := withPartners(lvls, below, nil, map[*Line]bool{}, map[*Line]bool{h: true})
	if !eb[b] || !eh[h] || eb[other] || eh[other] {
		t.Fatalf("base %v, head %v", eb, eh)
	}
}

// fixHead answers a pair prompt with one fix for its head line, and counts the prompts.
type fixHead struct {
	fix   string
	asked *int
}

func (a fixHead) Ask(q string) (string, float64, error) {
	*a.asked++
	m := reHeadItem.FindStringSubmatch(q)
	if m == nil {
		return "[]", 0, nil
	}
	return fmt.Sprintf(`[{"line": %s, "why": "the icon is still there", "text": %q}]`, m[1], a.fix), 0, nil
}

// A pair the last verify edited into showing a name on one side only gets one more look (PR 317); a pair it did not
// edit is left alone.
func TestLastPairLook(t *testing.T) {
	P, err := prompts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cache, err := model.OpenCache(filepath.Join(t.TempDir(), "cache.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	mk := func(tag string, code []string) *side {
		return &side{tag: tag, file: "a.go", lines: code, ctx: &Ctx{Lex: golang.Language.Lexicon(), Tag: tag, Changed: map[int]bool{2: true}, FnNames: NewNames(nil), FileNames: NewNames(nil)}}
	}
	B := mk("base", []string{"func f() {", "\tshow(IconTap, title)", "}"})
	H := mk("head", []string{"func f() {", "\tlead(IconTap, title)", "}"})
	b := &Line{Text: "show tap icon and title", S: 2, E: 2}
	h := &Line{Text: "lead showing title", S: 2, E: 2}
	lvls := [][2][]*Line{{{b}, {h}}}
	asked := 0
	r := &run{Builder: &Builder{Model: fixHead{fix: "lead showing tap icon and title", asked: &asked}, Cache: cache, Prompts: P}, name: "f"}
	rng := map[string][2]int{"base": {1, 3}, "head": {1, 3}}
	r.lastPairLook(lvls, nil, nil, B, H, rng, map[*Line]bool{}, map[*Line]bool{})
	if asked != 0 {
		t.Fatalf("asked %d times about a pair the check did not edit", asked)
	}
	r.lastPairLook(lvls, nil, nil, B, H, rng, map[*Line]bool{b: true}, map[*Line]bool{})
	if got := h.Text; got != "lead showing tap icon and title" {
		t.Errorf("head reads %q", got)
	}
}
