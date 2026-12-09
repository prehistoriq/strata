package upper

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/prompts"
)

const sumAnswer = "In short: The PR keeps a cart's key the same when it is saved again. [F1#1][S2]\n\n" +
	"## A retried save keeps its key\n\n" +
	"Before: `cartKey` hashed `updated_at` too. [F1#1]\n" +
	"Now: `cartKey` leaves `updated_at` out. [F1#1-2]\n\n" +
	"The authors say: \"the queued copy stayed and was sent too\" [S2]\n\n" +
	"## Review points\n\n" +
	"- Check the migration grants in `cart.sql`. [db/cart.sql:3-4]\n\n" +
	"## Other changes\n\n" +
	"- Tests for the key. [F2#1]\n"

func TestParseSummary(t *testing.T) {
	s := ParseSummary(sumAnswer)
	if s.Intro == nil || s.Intro.Text != "The PR keeps a cart's key the same when it is saved again." {
		t.Fatalf("intro: %+v", s.Intro)
	}
	if len(s.Intro.Cites) != 2 || s.Intro.Cites[0].Fn != "F1" || *s.Intro.Cites[0].Entry != 0 || s.Intro.Cites[1].Source != "S2" {
		t.Errorf("intro cites: %+v", s.Intro.Cites)
	}
	if len(s.Sections) != 3 || s.Sections[0].Kind != "theme" || s.Sections[1].Kind != "review" || s.Sections[2].Kind != "other" {
		t.Fatalf("sections: %+v", s.Sections)
	}
	th := s.Sections[0]
	if th.Heading != "A retried save keeps its key" || len(th.Lines) != 3 {
		t.Fatalf("theme: %+v", th)
	}
	if th.Lines[0].Kind != "before" || th.Lines[1].Kind != "now" || th.Lines[1].Text != "`cartKey` leaves `updated_at` out." {
		t.Errorf("before/now: %+v %+v", th.Lines[0], th.Lines[1])
	}
	if n := len(th.Lines[1].Cites); n != 2 {
		t.Errorf("a range cites each entry: %d", n)
	}
	r := s.Sections[1].Lines[0]
	if r.Kind != "item" || r.Cites[0].Path != "db/cart.sql" || r.Cites[0].Start != 3 || r.Cites[0].End != 4 {
		t.Errorf("review item: %+v", r)
	}
	var w bytes.Buffer
	WriteSummary(&w, &Data{Summary: s}, "o/r#1")
	if strings.Contains(w.String(), "[F1") || strings.Contains(w.String(), "[S2") || strings.Contains(w.String(), "cart.sql:3") {
		t.Errorf("the text shows citations:\n%s", w.String())
	}
	if !strings.Contains(w.String(), "Before: `cartKey` hashed `updated_at` too.\nNow:    `cartKey` leaves `updated_at` out.") {
		t.Errorf("text:\n%s", w.String())
	}
}

func TestSummaryChecks(t *testing.T) {
	c := &sumCheck{
		entries: map[string]*sumEntry{"F1#1": {code: "const cartKey = hash(updated_at)"}, "F1#2": {code: "omit updated_at"}, "F2#1": {code: "test('key')"}, "F2#2": {code: "x"}},
		changed: []string{"F1#1", "F1#2", "F2#1", "F2#2"},
		diff:    "+++ b/db/cart.sql\n+grant select\n+const cartKey = 1\n",
		files:   map[string]bool{"db/cart.sql": true},
		sources: "S2 PR body:\nthe queued copy stayed and was sent too",
	}
	got := strings.Join(c.problems(sumAnswer), "\n")
	if !strings.Contains(got, "F2#2") {
		t.Errorf("an uncited changed entry is not reported:\n%s", got)
	}
	if strings.Contains(got, "quote") || strings.Contains(got, "no citation") {
		t.Errorf("false problems:\n%s", got)
	}
	bad := "## X\n\nNow `fooBar` keeps 42 runs and the server is told twice about it. [F9#1]\nIt says \"something nobody ever wrote here\" [S2]\nThis line has six words and no proof.\n"
	got = strings.Join(c.problems(bad), "\n")
	for _, want := range []string{"F9#1 is cited but does not exist", "`fooBar` is not in the code", "number 42", "not word for word", "no citation"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

// An element written as its tag is in the code when the code opens or closes it, with or without attributes.
func TestSummaryTagNames(t *testing.T) {
	c := &sumCheck{entries: map[string]*sumEntry{"F1#1": {code: "<time className={k} dateTime={d}>"}}, diff: "+      </time>\n", fnNames: "Ago"}
	if got := strings.Join(c.problems("- `Ago` gives `<time>` and `</time>` a class. [F1#1]"), "\n"); strings.Contains(got, "not in the code") {
		t.Errorf("a tag the code opens is taken for invented:\n%s", got)
	}
	if got := strings.Join(c.problems("- `Ago` gives `<timer>` a class. [F1#1]"), "\n"); !strings.Contains(got, "`<timer>` is not in the code") {
		t.Errorf("a tag the code does not have passes:\n%s", got)
	}
}

func TestSummaryDangling(t *testing.T) {
	c := &sumCheck{entries: map[string]*sumEntry{}, sources: "S2 PR body:\nx"}
	for _, bad := range []string{"- Old queued carts may be stored once more, as the authors warn in [S2].", "- Per [S2], one cart whose first try reached the server is stored again."} {
		if got := strings.Join(c.problems(bad), "\n"); !strings.Contains(got, "reads broken") {
			t.Errorf("not caught: %s\n%s", bad, got)
		}
	}
	for _, ok := range []string{"- The key is built in one place now, as the PR description says. [S2]", "It checks the sign-in, and then `isOwner()` is false and `cart.owner.id` is read. [S2]"} {
		if got := strings.Join(c.problems(ok), "\n"); strings.Contains(got, "reads broken") {
			t.Errorf("false alarm: %s", got)
		}
	}
}

func TestResolvePath(t *testing.T) {
	f := map[string]bool{"packages/cli/src/commands/export.ts": true, "apps/web/src/export.ts": true, "packages/cli/src/api.ts": true}
	if got := resolvePath(f, "api.ts"); got != "packages/cli/src/api.ts" {
		t.Errorf("api.ts: %s", got)
	}
	if got := resolvePath(f, "export.ts"); got != "export.ts" {
		t.Errorf("two files end in export.ts, so it stays: %s", got)
	}
	if got := resolvePath(f, "commands/export.ts"); got != "packages/cli/src/commands/export.ts" {
		t.Errorf("commands/export.ts: %s", got)
	}
}

func TestCitationForms(t *testing.T) {
	line := "Now: the key is stable [F1#1, F2#3] and the build reads `a[0]` and the target [Makefile:3-5,9][F1#2-3, S2]."
	got := citesOf(line)
	var keys []string
	for _, c := range got {
		switch {
		case c.Fn != "":
			keys = append(keys, fmt.Sprintf("%s#%d", c.Fn, *c.Entry+1))
		case c.Path != "":
			keys = append(keys, fmt.Sprintf("%s:%d-%d", c.Path, c.Start, c.End))
		default:
			keys = append(keys, c.Source)
		}
	}
	if strings.Join(keys, " ") != "F1#1 F2#3 Makefile:3-5 Makefile:9-9 F1#2 F1#3 S2" {
		t.Errorf("cites: %v", keys)
	}
	if s := stripCites(line); s != "Now: the key is stable and the build reads `a[0]` and the target." {
		t.Errorf("strip: %q", s)
	}
	if s := stripCites("See [the docs](https://x) for more."); s != "See [the docs](https://x) for more." {
		t.Errorf("a link is not a citation: %q", s)
	}
}

func TestBackwardsRangeNoPanic(t *testing.T) {
	c := &sumCheck{entries: map[string]*sumEntry{}, files: map[string]bool{"a.go": true}, diff: "+++ b/a.go\n",
		file: func(string, bool) []string { return make([]string, 30) }}
	got := strings.Join(c.problems("The loop runs over every row of the table. [a.go:20-5]\nIt reads entries in order. [F1#4-2]"), "\n")
	if !strings.Contains(got, "[a.go:20-5]") || !strings.Contains(got, "[F1#4-2]") || !strings.Contains(got, "cannot be read") {
		t.Errorf("backwards ranges are not reported:\n%s", got)
	}
	if c.hunk("a.go", 20, 5) != "" {
		t.Error("hunk of a backwards range")
	}
}

func TestQuoteAcrossCode(t *testing.T) {
	c := &sumCheck{entries: map[string]*sumEntry{}, diff: "+ say(`Hi, ${first}`)", sources: "S1 body:\nthe greeting says hello"}
	got := strings.Join(c.problems("Before: it said `\"Hi\"` and the first name, and a note said \"the greeting says hello\". [S1]"), "\n")
	if strings.Contains(got, "word for word") {
		t.Errorf("a quote mark in code paired with the text:\n%s", got)
	}
}

func TestBoldBeforeLine(t *testing.T) {
	s := ParseSummary("## Theme\n**Before:** the key was **random**. [F1#1]\n**Now:** it is fixed. [F1#1]\n**Review points**\n- Check it. [F1#1]\n")
	if len(s.Sections) != 2 || s.Sections[0].Lines[0].Kind != "before" || s.Sections[0].Lines[1].Kind != "now" || s.Sections[1].Kind != "review" {
		t.Fatalf("sections: %+v", s.Sections)
	}
}

func TestFitPatch(t *testing.T) {
	f := func(name string, n int) string {
		return "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n@@ -1 +1 @@\n" + strings.Repeat("+x\n", n)
	}
	p := f("a.go", 10) + f("big.go", 100) + f("c.go", 10)
	got, left := fitPatch(p, len(f("a.go", 10))+len(f("c.go", 10)))
	if got != f("a.go", 10)+f("c.go", 10) || strings.Join(left, ",") != "big.go" {
		t.Errorf("kept %q, left %v", got, left)
	}
	got, left = fitPatch(f("big.go", 100), 120)
	if !strings.HasPrefix(got, "diff --git a/big.go") || len(got) > 120 || strings.Join(left, ",") != "big.go (cut)" {
		t.Errorf("cut %q, left %v", got, left)
	}
	// a large multi-hunk file first does not push out the small files after it
	hunks := func(name string, n int) string {
		h := "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n"
		for i := 0; i < n; i++ {
			h += fmt.Sprintf("@@ -%d +%d @@\n+line %d\n", i+1, i+1, i)
		}
		return h
	}
	big, one, two := hunks("a/gen.json", 400), f("src/one.ts", 10), f("src/two.ts", 10)
	got, left = fitPatch(big+one+two, len(one)+len(two)+3000)
	if !strings.Contains(got, "+++ b/src/one.ts") || !strings.Contains(got, "+++ b/src/two.ts") || strings.Join(left, ",") != "a/gen.json (cut)" ||
		!strings.Contains(got, "@@ -2 +2 @@") || len(got) > len(one)+len(two)+3000 || !strings.HasPrefix(got, "diff --git a/a/gen.json") {
		t.Errorf("small files kept, big one cut: left %v, %d bytes", left, len(got))
	}
	if got, left := fitPatch("short", 100); got != "short" || left != nil {
		t.Error("a short diff is kept whole")
	}
}

// sumAnswers answers the summary prompt from a list, one answer per call.
type sumAnswers struct {
	list  []string
	calls int
}

func (a *sumAnswers) Ask(string) (string, float64, error) {
	a.calls++
	return a.list[min(a.calls, len(a.list))-1], 0.01, nil
}

func TestBuildSummaryRetry(t *testing.T) {
	a := &sumAnswers{list: []string{
		"In short: The limit changes. [F1#1]\n\n## The default limit is higher\n\nNow: `o.limit ?? 20` is used. [F9#1]\n",
		"In short: The limit changes. [F1#1]\n\n## The default limit is higher\n\nBefore: the limit was `o.limit || 10`. [F1#1]\nNow: it is `o.limit ?? 20`. [F1#1][a.ts:2]\n\n## Functions\n\n- F1: The default limit goes from 10 to 20. [F1#1]\n",
	}}
	b := builder(t, nil)
	b.Model = a
	b.File = func(path string, head bool) []string { return fixture().Head.Code }
	patch := "diff --git a/src/a.ts b/src/a.ts\n--- a/src/a.ts\n+++ b/src/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	d := b.BuildSummary([]*levels.Data{fixture()}, "Raise the limit", patch, nil)
	if a.calls != 2 || d.Stats.Calls != 2 || d.Kind != KindSummary {
		t.Fatalf("calls %d/%d kind %q", a.calls, d.Stats.Calls, d.Kind)
	}
	if len(d.Misses) == 0 || !strings.Contains(strings.Join(d.Misses, " "), "F9#1") {
		t.Errorf("first answer's problems: %v", d.Misses)
	}
	if d.Summary == nil || len(d.Summary.Problems) != 0 || d.Intro != "The limit changes." {
		t.Fatalf("summary: %+v", d.Summary)
	}
	now := d.Summary.Sections[0].Lines[1]
	if now.Kind != "now" || len(now.Cites) != 2 || now.Cites[1].Path != "src/a.ts" {
		t.Errorf("now line and its resolved path: %+v", now)
	}
	if len(d.Fns) != 1 || d.Fns[0].ID != "F1" {
		t.Errorf("fns: %+v", d.Fns)
	}
	// a second build asks nothing: both answers are cached
	a.calls = 0
	if d2 := b.BuildSummary([]*levels.Data{fixture()}, "Raise the limit", patch, nil); a.calls != 0 || d2.Stats.Cached != 2 {
		t.Errorf("cached: calls %d, cached %d", a.calls, d2.Stats.Cached)
	}
}

func TestSummaryInput(t *testing.T) {
	blocks, entries := summaryBlocks([]*levels.Data{fixture()})
	text, _, changed, _ := fitInput(blocks, "", 1<<30)
	if !strings.HasPrefix(text, "F1 f (a.ts, changed)\n  #1 [~] was: limit = o.limit || 10  ->  now: limit = o.limit ?? 20\n  #2 [ ] return run(limit)\n") {
		t.Errorf("text:\n%s", text)
	}
	if strings.Join(changed, ",") != "F1#1" || entries["F1#2"] == nil || !strings.Contains(entries["F1#1"].code, "o.limit ?? 20") {
		t.Errorf("changed %v, entries %v", changed, entries)
	}
}

func TestSummaryFailedCall(t *testing.T) {
	b := builder(t, nil)
	b.Model = failing{}
	d := b.BuildSummary([]*levels.Data{fixture()}, "", "", nil)
	if d.Summary != nil || d.Kind != KindSummary || len(d.Misses) != 1 || !strings.HasPrefix(d.Misses[0], "model: ") {
		t.Errorf("failed call: %+v", d)
	}
	b.DiffError = "git diff failed: boom"
	if d := b.BuildSummary([]*levels.Data{fixture()}, "", "", nil); !strings.Contains(strings.Join(d.Misses, " "), "diff: git diff failed") {
		t.Errorf("failed call: %+v", d)
	}
}

type failing struct{}

func (failing) Ask(string) (string, float64, error) { return "", 0, fmt.Errorf("rate limited") }

func TestSummaryInputBelow(t *testing.T) {
	d := fixture()
	d.Added, d.Deleted = []int{2, 3}, []int{2, 3}
	blocks, _ := summaryBlocks([]*levels.Data{d})
	text, _, changed, _ := fitInput(blocks, "", 1<<30)
	if !strings.Contains(text, "#2 [•] return run(limit)") || strings.Join(changed, ",") != "F1#1,F1#2" {
		t.Errorf("a below entry is marked and must be cited:\n%s\n%v", text, changed)
	}
	if p, _ := prompts.Load(""); !strings.Contains(p.Summary, "[•]") {
		t.Error("the prompt does not explain [•]")
	}
}

func TestSummaryNumbers(t *testing.T) {
	c := newSumCheck(map[string]*sumEntry{"F1#1": {code: "limit = 20"}}, nil,
		"diff --git a/a.ts b/a.ts\nindex 3a20f71..9c4711e 100644\n--- a/a.ts\n+++ b/a.ts\n@@ -12,5 +12,5 @@\n+limit = 300\n+const v2 = 1.5\n", "", nil)
	got := strings.Join(c.problems("The limit is now 4711 [F1#1].\nNow: the factor is 4711.5 [F1#1].\nIt waits 644 ms and 12 more [F1#1]."), "\n")
	for _, n := range []string{"4711 ", "4711.5", "644", "12 "} {
		if !strings.Contains(got, "number "+strings.TrimSpace(n)+" ") {
			t.Errorf("number %s is not checked:\n%s", n, got)
		}
	}
	if got := c.problems("The limit is now 300 and the factor 1.5 [F1#1]."); len(got) != 0 {
		t.Errorf("numbers in the code: %v", got)
	}
}

func TestSummaryDanglingNarrow(t *testing.T) {
	c := &sumCheck{entries: map[string]*sumEntry{"F1#1": {code: "x"}}, sources: "S2 body:\nx"}
	for _, bad := range []string{"- The key is new, as [S2] says.", "- It changes the key ([S2]).", "- Old runs are stored again, see [F1#1]."} {
		if got := strings.Join(c.problems(bad), "\n"); !strings.Contains(got, "reads broken") {
			t.Errorf("not caught: %s\n%s", bad, got)
		}
	}
	for _, ok := range []string{"- The key no longer depends on the file a function comes from [F1#1].", "- The value is set by [F1#1]."} {
		if got := strings.Join(c.problems(ok), "\n"); strings.Contains(got, "reads broken") {
			t.Errorf("false alarm: %s\n%s", ok, got)
		}
	}
}

func TestSummaryQuoteForms(t *testing.T) {
	c := newSumCheck(map[string]*sumEntry{}, nil, "", "S2 body:\nWe don’t send it twice: the queued copy stayed and was sent too.", nil)
	got := strings.Join(c.problems("The authors say \"we don't send it twice\" and \"the queued copy stayed … sent too\". [S2]"), "\n")
	if strings.Contains(got, "word for word") {
		t.Errorf("a quote with ’ or … is word for word:\n%s", got)
	}
}

func TestMarkText(t *testing.T) {
	s := ParseSummary("In short: adds support for C# [F1#1]\n## Parsing of C#\n**Review points**\n- x\n")
	if s.Intro.Text != "adds support for C#" || s.Sections[0].Heading != "Parsing of C#" || s.Sections[1].Heading != "Review points" {
		t.Errorf("intro %q, headings %q %q", s.Intro.Text, s.Sections[0].Heading, s.Sections[1].Heading)
	}
	if s := ParseSummary("**In short:** it works. [F1#1]\n"); s.Intro.Text != "it works." {
		t.Errorf("bold intro: %q", s.Intro.Text)
	}
}

func TestBuildSummaryRetryFails(t *testing.T) {
	b := builder(t, nil)
	b.Model = &firstThenFail{first: "In short: x. [F9#1]\n\n## The limit changes\n\nNow: it is higher. [F1#1]\n"}
	d := b.BuildSummary([]*levels.Data{fixture()}, "", "", nil)
	if d.Summary == nil || !strings.Contains(strings.Join(d.Summary.Problems, " "), "the retry failed") {
		t.Errorf("a failed retry leaves no trace: %+v", d.Summary)
	}
}

type firstThenFail struct {
	first string
	n     int
}

func (f *firstThenFail) Ask(string) (string, float64, error) {
	f.n++
	if f.n == 1 {
		return f.first, 0, nil
	}
	return "", 0, fmt.Errorf("overloaded")
}

func TestBeforeNowKeepsCode(t *testing.T) {
	s := ParseSummary("## Globs\nNow: the config matches `src/**/*.ts` and calls `f(**kw)`. [F1#1]\n**Before:** it read `a ** b`. [F1#1]\n**Now**: done. [F1#1]\n")
	l := s.Sections[0].Lines
	if l[0].Kind != "now" || l[0].Text != "the config matches `src/**/*.ts` and calls `f(**kw)`." || l[1].Kind != "before" || l[1].Text != "it read `a ** b`." || l[2].Kind != "now" || l[2].Text != "done." {
		t.Errorf("lines: %+v %+v %+v", l[0], l[1], l[2])
	}
}

func TestNumbersPathsAndParticles(t *testing.T) {
	c := newSumCheck(map[string]*sumEntry{"F1#1": {code: "const Max = 150_000"}}, nil, "diff --git a/x y.go b/x y.go\n--- a/x y.go\t\n+++ b/x y.go\t\n@@ -1 +1 @@\n+const Max = 150_000\n", "", nil)
	if got := c.problems("The diff limit is now 150,000 bytes [F1#1].\nIt calls `f(1,2)` with 7 and 8, and is 150000 too [F1#1]."); strings.Contains(strings.Join(got, " "), "150") {
		t.Errorf("separators: %v", got)
	}
	if got := strings.Join(c.problems("It calls f with 77 [F1#1]."), " "); !strings.Contains(got, "number 77") {
		t.Errorf("a number not in the code: %v", got)
	}
	for _, ok := range []string{"The button shows only when the user is signed in [F1#1].", "The user stays logged in [F1#1]."} {
		if got := strings.Join(c.problems(ok), " "); strings.Contains(got, "reads broken") {
			t.Errorf("false alarm: %s %s", ok, got)
		}
	}
	if !c.files["x y.go"] || diffName("diff --git a/x y.go b/x y.go\n+++ b/x y.go\t\n") != "x y.go" {
		t.Errorf("a path with a space: %v", c.files)
	}
}

func TestRetryWeight(t *testing.T) {
	entries := map[string]*sumEntry{}
	var changed []string
	for i := 1; i <= 8; i++ {
		k := fmt.Sprintf("F1#%d", i)
		entries[k], changed = &sumEntry{code: "x"}, append(changed, k)
	}
	c := newSumCheck(entries, changed, "+x\n", "", nil)
	first := "The change touches one line of the function. [F1#1]"
	second := "The change touches every line of the function. [F1#1-8]\nIt reads the old value and the new one too. [F1#9]"
	if c.weight(second) >= c.weight(first) || len(c.problems(second)) <= len(c.problems(first))-1 {
		t.Errorf("weights %d %d", c.weight(first), c.weight(second))
	}
}

func TestBuildSummaryDrops(t *testing.T) {
	ans := "In short: The limit changes. [F1#1]\n\n## The default limit is higher\n\nNow: it is `o.limit ?? 20`. [F1#1]\nIt also calls `inventedName` 4711 times. [F1#1]\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{ans}}
	b.Locks = []string{"pnpm-lock.yaml"}
	patch := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	d := b.BuildSummary([]*levels.Data{fixture()}, "", patch, nil)
	var w bytes.Buffer
	WriteSummary(&w, d, "o/r#1")
	if strings.Contains(w.String(), "inventedName") || !strings.Contains(w.String(), "o.limit ?? 20") {
		t.Errorf("the failing sentence is shown:\n%s", w.String())
	}
	if !strings.Contains(strings.Join(d.Summary.Problems, " "), "dropped: It also calls") || !strings.Contains(w.String(), "1 unchecked claim removed") {
		t.Errorf("problems %v\n%s", d.Summary.Problems, w.String())
	}
	if !strings.Contains(w.String(), "1 lock file") || strings.Contains(w.String(), "size limit") {
		t.Errorf("lock file not named:\n%s", w.String())
	}
}

// After a drop, the problems are those of the kept text: an entry only the dropped sentence cited is uncited, the
// dropped sentence is listed once, and a heading left without lines is not shown.
func TestBuildSummaryDropRecount(t *testing.T) {
	ans := "In short: The limit changes. [S1]\n\n## The default limit is higher\n\nNow: it calls `inventedName` 4711 times. [F1#1]\n\n## The title says why\n\nThe title asks for a higher limit. [S1]\n\n## Review points\n\n- Check the callers. [S1]\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{ans}}
	d := b.BuildSummary([]*levels.Data{fixture()}, "", "+x\n", []Source{{ID: "S1", Name: "PR title", Text: "x"}})
	p := strings.Join(d.Summary.Problems, "\n")
	if strings.Count(p, "inventedName") != 1 || !strings.Contains(p, "cited nowhere: F1#1") {
		t.Errorf("problems:\n%s", p)
	}
	for _, sec := range d.Summary.Sections {
		if sec.Heading == "The default limit is higher" {
			t.Errorf("an empty heading is kept: %+v", sec)
		}
	}
}

func TestCitePaths(t *testing.T) {
	patch := "diff --git a/src/routes/+page.svelte b/src/routes/+page.svelte\n--- a/src/routes/+page.svelte\n+++ b/src/routes/+page.svelte\n@@ -12,2 +12,3 @@\n+x\n" +
		"diff --git a/src/über.ts b/src/über.ts\n--- a/src/über.ts\n+++ b/src/über.ts\n@@ -1 +1 @@\n+y\n" +
		"diff --git a/app/[slug]/page.tsx b/app/[slug]/page.tsx\n--- a/app/[slug]/page.tsx\n+++ b/app/[slug]/page.tsx\n@@ -3 +3 @@\n+z\n" +
		"diff --git a/db/schema.sql b/db/schema.sql\nnew file mode 100644\n--- /dev/null\n+++ b/db/schema.sql\n@@ -0,0 +1,620 @@\n+create table a ();\n" +
		"diff --git a/old.ts b/new.ts\nsimilarity index 100%\nrename from old.ts\nrename to new.ts\n" +
		"diff --git a/img.png b/img.png\nBinary files a/img.png and b/img.png differ\n"
	c := newSumCheck(map[string]*sumEntry{}, nil, patch, "", nil)
	for _, line := range []string{
		"The page now loads the list on the server side [src/routes/+page.svelte:12-14].",
		"The helper file gains a new export for the rows [src/über.ts:1].",
		"The slug page reads its parameter from the route [app/[slug]/page.tsx:3].",
		"The schema gains a table for the audit rows [db/schema.sql:1-620].",
		"The module file moves to a new name in the tree [new.ts:1-2].",
		"The logo image is replaced by a new one here [img.png:1].",
	} {
		if got := c.problems(line); len(got) != 0 {
			t.Errorf("%s\n%v", line, got)
		}
		if s := stripCites(line); strings.Contains(s, "[") {
			t.Errorf("not stripped: %s", s)
		}
	}
	if got := strings.Join(c.problems("The schema gains a table for the rows [db/schema.sql:1-9999]."), " "); !strings.Contains(got, "at most") || strings.Contains(got, "number 9999") {
		t.Errorf("a range over the limit: %s", got)
	}
}

func TestUnitsAndQuotes(t *testing.T) {
	patch := "diff --git a/cfg.yaml b/cfg.yaml\n--- a/cfg.yaml\n+++ b/cfg.yaml\n@@ -1 +1 @@\n-timeout: 10s\n+timeout: 30s\n+mem: '512Mi'\n"
	c := newSumCheck(map[string]*sumEntry{}, nil, patch, "", nil)
	if got := c.problems("The request timeout is now 30 seconds instead of 10 seconds, with 512 MiB [cfg.yaml:1]."); len(got) != 0 {
		t.Errorf("numbers with units in the code: %v", got)
	}
	if got := strings.Join(c.problems("It names v2 and 4711 now [cfg.yaml:1]."), " "); !strings.Contains(got, "number 4711") {
		t.Errorf("prose numbers are still checked: %s", got)
	}
	if got := c.problems(`The "draft" state is kept as "open" now [cfg.yaml:1].`); len(got) != 0 {
		t.Errorf("two short quotes: %v", got)
	}
	if got := strings.Join(c.problems(`It says "the whole sentence is invented here" [cfg.yaml:1].`), " "); !strings.Contains(got, "word for word") {
		t.Errorf("a long false quote: %s", got)
	}
}

func TestBuildSummaryBadHeadings(t *testing.T) {
	ans := "In short: The limit changes. [F1#1]\n\n## The default limit is higher\n\nNow: it is `o.limit ?? 20`. [F1#1]\n\n" +
		"**The `inventedName` path goes away**\n\nThe old fallback of the limit is removed here. [F1#1]\n\n" +
		"## Uses `alsoInvented` now\n\n- The limit reads its value from the options. [F1#1]\n\n## Review points\n\n- Check the callers. [F1#1]\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{ans}}
	patch := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	d := b.BuildSummary([]*levels.Data{fixture()}, "", patch, nil)
	var w bytes.Buffer
	WriteSummary(&w, d, "o/r#1")
	out := w.String()
	if strings.Contains(out, "inventedName") || strings.Contains(out, "alsoInvented") || strings.Contains(out, "old fallback") || strings.Contains(out, "reads its value") {
		t.Errorf("a failing heading's section is shown:\n%s", out)
	}
	if !strings.Contains(out, "o.limit ?? 20") || !strings.Contains(out, "## Review points") {
		t.Errorf("good sections are lost:\n%s", out)
	}
	if n := strings.Count(strings.Join(d.Summary.Problems, "\n"), "dropped with its section"); n != 2 {
		t.Errorf("problems: %v", d.Summary.Problems)
	}
}

func TestBoldHeadingNoCitation(t *testing.T) {
	c := newSumCheck(map[string]*sumEntry{"F1#1": {code: "x"}}, nil, "+x\n", "", nil)
	if got := c.problems("**A retried save keeps its own key now**\n\nThe save keeps its key across retries. [F1#1]"); len(got) != 0 {
		t.Errorf("a bold heading: %v", got)
	}
}

func TestMissingSourcesRangesHosts(t *testing.T) {
	c := newSumCheck(map[string]*sumEntry{"F1#1": {code: "x"}}, nil, "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n+x = 2\n+port = 8080\n", "S1 PR title:\nraise it",
		func(string, bool) []string { return []string{"x = 2"} })
	c.srcIDs = map[string]bool{"S1": true}
	if !c.badFacts("The authors say the old value broke the release pipeline badly. [S9]") {
		t.Error("a missing source passes")
	}
	if !c.badFacts("The value of `x` is now 2 everywhere in the code. [a.go:400-450]") {
		t.Error("a range past the file's end passes")
	}
	line := "Requests now go to the proxy on port 8080 at [localhost:8080] by default. [F1#1]"
	if got := c.problems(line); len(got) != 0 || !strings.Contains(stripCites(line), "[localhost:8080]") {
		t.Errorf("a host in prose: %v %q", got, stripCites(line))
	}
	if cs := citesOf("It changes [Makefile:3] too."); len(cs) != 1 || cs[0].Path != "Makefile" {
		t.Errorf("Makefile: %+v", cs)
	}
}

func TestSummaryShape(t *testing.T) {
	b := builder(t, nil)
	a := &sumAnswers{list: []string{"I cannot summarize this."}}
	b.Model, b.DiffError = a, "git diff failed: boom"
	d := b.BuildSummary(nil, "", "diff --git a/db/a.sql b/db/a.sql\n--- a/db/a.sql\n+++ b/db/a.sql\n@@ -1 +1 @@\n+x\n", nil)
	m := strings.Join(d.Misses, "\n")
	if a.calls != 2 || d.Summary != nil || !strings.Contains(m, "In short") || !strings.Contains(m, "no theme section") || !strings.Contains(m, "diff: git diff failed: boom") {
		t.Errorf("calls %d, misses:\n%s", a.calls, m)
	}
	if p := shapeProblems("- In short: x. [F1#1]\n## A\nNow: y. [F1#1]"); len(p) != 1 {
		t.Errorf("a bulleted In short: %v", p)
	}
}

func TestShapeFromParse(t *testing.T) {
	if p := shapeProblems("- In short: The limit changes. [F1#1]\n\n## The default limit is higher\n\nNow: x. [F1#1]\n"); len(p) != 1 || !strings.Contains(p[0], "In short") {
		t.Errorf("a bulleted In short: %v", p)
	}
	if p := shapeProblems("In short: It changes. [F1#1]\n\n## Review points\n\n- Check it. [F1#1]\n"); len(p) != 1 || !strings.Contains(p[0], "theme") {
		t.Errorf("only review points: %v", p)
	}
	c := newSumCheck(nil, nil, "+x\n", "", nil)
	if got := strings.Join(c.problems("Other changes include a rewrite of the whole retry loop and new tests."), " "); !strings.Contains(got, "no citation") {
		t.Errorf("an uncited sentence starting with Other changes: %s", got)
	}
}

// Each sentence of a paragraph is checked and dropped on its own.
func TestParagraphSentences(t *testing.T) {
	patch := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	ans := "# The `pager` refactor\n\nIn short: The limit changes. [F1#1]\n\n## The default limit is higher\n\n" +
		"The default is now `o.limit ?? 20`, so a missing limit gives more items [F1#1]. It also calls `inventedName` once per request [F1#1].\n\n" +
		"- Now: it reads `o.limit` first. It never reads `fooBar` [F1#1].\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{ans}}
	d := b.BuildSummary([]*levels.Data{fixture()}, "", patch, nil)
	var w bytes.Buffer
	WriteSummary(&w, d, "o/r#1")
	out := w.String()
	if !strings.Contains(out, "The default is now `o.limit ?? 20`, so a missing limit gives more items.") || strings.Contains(out, "inventedName") || strings.Contains(out, "fooBar") {
		t.Errorf("per-sentence drop:\n%s", out)
	}
	if !strings.Contains(out, "In short: The limit changes.") {
		t.Errorf("a failing title took the intro:\n%s", out)
	}
	c := newSumCheck(map[string]*sumEntry{"F1#1": {code: "x"}}, nil, "+x\n", "", nil)
	if got := strings.Join(c.problems("The default is now set [F1#1]. The service now pages every list with a default limit for all callers."), " "); !strings.Contains(got, "no citation") {
		t.Errorf("an uncited sentence after the paragraph's last citation: %s", got)
	}
	if cs := citesOf("It uses [docs/My File.md:3-5, src/a.ts:1]."); len(cs) != 2 || cs[0].Path != "docs/My File.md" || cs[0].End != 5 || cs[1].Path != "src/a.ts" {
		t.Errorf("a path with spaces: %+v", cs)
	}
	if got := splitSentences("It works, e.g. here. Then `x` runs [F1#1]. 3 tests pass."); len(got) != 3 {
		t.Errorf("sentences: %q", got)
	}
}

// "# " headings after the start are sections: a failing one takes its lines, a passing one after it is kept.
func TestHashSections(t *testing.T) {
	patch := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	ans := "In short: The limit changes. [F1#1]\n\n# Uses `alsoInvented` now\n\n- The limit reads its value from the options. [F1#1]\n\n" +
		"# The default limit is higher\n\nNow: it is `o.limit ?? 20`. [F1#1]\n\n# Review points\n\n- Check the callers. [F1#1]\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{ans}}
	d := b.BuildSummary([]*levels.Data{fixture()}, "", patch, nil)
	var w bytes.Buffer
	WriteSummary(&w, d, "o/r#1")
	out := w.String()
	if strings.Contains(out, "reads its value") || strings.Contains(out, "alsoInvented") || !strings.Contains(out, "o.limit ?? 20") || !strings.Contains(out, "## The default limit is higher") {
		t.Errorf("# sections:\n%s\n%v", out, d.Summary.Problems)
	}
}

func TestLongBracketsAndAbbreviations(t *testing.T) {
	var parts []string
	entries := map[string]*sumEntry{}
	for i := 1; i <= 40; i++ {
		parts = append(parts, fmt.Sprintf("F%d#10-12", i))
		for k := 10; k <= 12; k++ {
			entries[fmt.Sprintf("F%d#%d", i, k)] = &sumEntry{code: "x"}
		}
	}
	line := "- Tests cover the new limit in every handler. [" + strings.Join(parts, ", ") + "]"
	c := newSumCheck(entries, nil, "+x\n", "", nil)
	if cs := citesOf(line); len(cs) != 120 || strings.Contains(stripCites(line), "[") || len(c.problems(line)) != 0 {
		t.Errorf("a long bracket: %d cites, %v", len(cs), c.problems(line))
	}
	if got := splitSentences("The client now retries every failed call, e.g. `fetchUser` and others. [F1#1]"); len(got) != 1 {
		t.Errorf("e.g.: %q", got)
	}
	if got := strings.Join(c.problems("10. Check every handler for the new limit. [F1#10]"), " "); strings.Contains(got, "number 10") {
		t.Errorf("an item number: %s", got)
	}
}

func TestFirstNames(t *testing.T) {
	var n []string
	for i := 0; i < 25; i++ {
		n = append(n, fmt.Sprintf("f%d", i))
	}
	if got := firstNames(n, 20); !strings.HasSuffix(got, "f19 and 5 more") || firstNames(n[:2], 20) != "f0, f1" {
		t.Errorf("%q", got)
	}
}

// recorder answers the summary prompt and keeps the size of each prompt.
type recorder struct{ sizes []int }

func (r *recorder) Ask(p string) (string, float64, error) {
	r.sizes = append(r.sizes, len(p))
	return "In short: Many functions change. [F1#1]\n\n## Every function changes\n\nNow: each one changes. [F1#1]\n", 0, nil
}

// Level 1 and the authors' words stay inside the prompt budget, however many functions there are.
func TestPromptBudget(t *testing.T) {
	var funcs []*levels.Data
	for i := 0; i < 600; i++ {
		d := fixture()
		d.Fn = fmt.Sprintf("handlerNumber%03dWithALongName", i)
		funcs = append(funcs, d)
	}
	r := &recorder{}
	b := builder(t, nil)
	b.Model = r
	d := b.BuildSummary(funcs, "", "+x\n", []Source{{ID: "S1", Name: "PR body", Text: strings.Repeat("words ", 30000)}})
	for _, n := range r.sizes {
		if n > MaxSummaryPrompt+20000 { // the retry adds the first answer and its problems
			t.Errorf("a prompt of %d bytes", n)
		}
	}
	if d.Summary == nil {
		t.Fatal("no summary")
	}
	blocks, _ := summaryBlocks(funcs[:3])
	full := len(blocks[0].full)*3 + len("S1 x")
	if l1, _, ch, left := fitInput(blocks, "S1 x", full); l1 != blocks[0].full+blocks[1].full+blocks[2].full || len(left) != 0 || len(ch) != 3 {
		t.Errorf("everything fits: %v", left)
	}
	if l1, _, _, _ := fitInput(blocks, "S1 x", full-10); strings.Contains(l1, "#2 [ ]") || !strings.Contains(l1, "#1 [~]") {
		t.Errorf("short form: %s", l1)
	}
	if _, _, ch, left := fitInput(blocks, "S1 x", len(blocks[0].short)+len(blocks[1].short)+80); strings.Join(left, ",") != "F3" || len(ch) != 2 {
		t.Errorf("left out %v, changed %v", left, ch)
	}
}

// A failing bold title, or a title after "---", does not take the In short line with it.
func TestTitleKeepsIntro(t *testing.T) {
	patch := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	for _, top := range []string{"**Summary of `inventedName`**", "---\n# The `inventedName` change"} {
		ans := top + "\n\nIn short: The limit changes. [F1#1]\n\n## The default limit is higher\n\nNow: it is `o.limit ?? 20`. [F1#1]\n"
		b := builder(t, nil)
		b.Model = &sumAnswers{list: []string{ans}}
		d := b.BuildSummary([]*levels.Data{fixture()}, "", patch, nil)
		if d.Summary.Intro == nil || d.Summary.Intro.Text != "The limit changes." || strings.Contains(strings.Join(d.Summary.Problems, " "), "In short") {
			t.Errorf("%q: intro %+v, problems %v", top, d.Summary.Intro, d.Summary.Problems)
		}
	}
}

func TestSpaceSeparatedCites(t *testing.T) {
	if cs := citesOf("It waits [F1#2 src/a.ts:3-5]."); len(cs) != 2 || cs[0].Fn != "F1" || cs[1].Path != "src/a.ts" {
		t.Errorf("space-separated: %+v", cs)
	}
	if cs := citesOf("It reads [src/a.ts:3-5 src/b.ts:7-9]."); len(cs) != 2 || cs[1].Path != "src/b.ts" || cs[1].Start != 7 {
		t.Errorf("two paths: %+v", cs)
	}
	if cs := citesOf("It reads [docs/My File.md:3-5]."); len(cs) != 1 || cs[0].Path != "docs/My File.md" {
		t.Errorf("a path with a space: %+v", cs)
	}
	if got := splitSentences("Retries now wait longer (e.g. `backoff` doubles each time) for the client [F1#1]."); len(got) != 1 {
		t.Errorf("(e.g.: %q", got)
	}
}

func TestMethodNamesAndSQLComments(t *testing.T) {
	d := fixture()
	d.Fn = "Store.save"
	patch := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	ans := "In short: `Store.save` now takes a higher limit. [F1#1]\n\n## The default limit is higher\n\nNow: `Store.save` uses `o.limit ?? 20`. [F1#1]\n\n## Functions\n\n- F1: The default limit goes from 10 to 20. [F1#1]\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{ans}}
	s := b.BuildSummary([]*levels.Data{d}, "", patch, nil)
	if s.Summary.Intro == nil || len(s.Summary.Problems) != 0 {
		t.Errorf("a method name: intro %+v, problems %v", s.Summary.Intro, s.Summary.Problems)
	}
	sql := "diff --git a/db/q.sql b/db/q.sql\n--- a/db/q.sql\n+++ b/db/q.sql\n@@ -1,2 +1 @@\n--- Retry every 300 seconds for each long running query here\n select 1;\n"
	c := newSumCheck(nil, nil, sql, "", nil)
	if got := c.problems(`Before: the comment said "for each long running query here", with 300 seconds [db/q.sql:1].`); len(got) != 0 {
		t.Errorf("a removed SQL comment: %v", got)
	}
}

func TestFitPatchSourceFirst(t *testing.T) {
	f := func(name string, n int) string {
		return "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n@@ -1 +1 @@\n" + strings.Repeat("+x\n", n)
	}
	gen, src := f("dist/index.js", 200), f("src/index.ts", 50)
	got, left := fitPatch(gen+src, len(src)+100)
	if !strings.Contains(got, "+++ b/src/index.ts") || strings.Join(left, ",") != "dist/index.js" {
		t.Errorf("left %v", left)
	}
}

func TestVersionsDashesAndRetryShape(t *testing.T) {
	patch := "diff --git a/.github/workflows/ci.yml b/.github/workflows/ci.yml\n--- a/.github/workflows/ci.yml\n+++ b/.github/workflows/ci.yml\n@@ -3 +3 @@\n-    node-version: 18.x\n+    node-version: 20.x\n+    image: postgres:16.2\n"
	c := newSumCheck(nil, nil, patch, "", nil)
	if got := c.problems("CI now runs on Node 20 instead of Node 18, with Postgres 16 [.github/workflows/ci.yml:3-4]."); len(got) != 0 {
		t.Errorf("versions in code: %v", got)
	}
	for _, line := range []string{"The key stays the same. [F1#2–4]", "The key stays the same. [F1#2, #3]", "The key stays the same. [F1 #2]"} {
		if cs := citesOf(line); len(cs) == 0 || strings.Contains(stripCites(line), "[") {
			t.Errorf("%s: %+v %q", line, cs, stripCites(line))
		}
	}
	if s := stripCites("It changes. [F1#x]"); strings.Contains(s, "[") {
		t.Errorf("an unreadable citation is shown: %q", s)
	}
	first := "In short: The schema gains a table. [db/m.sql:1]\n\n## A table for audit rows\n\nThe new table holds one row per audit event in the system.\nIt also keeps the actor of each event for the audit log.\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{first, "I cannot add more citations."}}
	d := b.BuildSummary(nil, "", "diff --git a/db/m.sql b/db/m.sql\nnew file mode 100644\n--- /dev/null\n+++ b/db/m.sql\n@@ -0,0 +1 @@\n+create table audit (id int);\n", nil)
	if d.Summary.Intro == nil || len(d.Summary.Sections) == 0 {
		t.Errorf("a refusal replaced the answer: %+v", d.Summary)
	}
}

func TestThreePartVersionsAndSourceCut(t *testing.T) {
	c := newSumCheck(nil, nil, "diff --git a/.nvmrc b/.nvmrc\n--- a/.nvmrc\n+++ b/.nvmrc\n@@ -1 +1 @@\n-18.19.0\n+20.11.1\n", "", nil)
	if got := c.problems("The project now runs on Node 20 instead of Node 18 [.nvmrc:1-1]."); len(got) != 0 {
		t.Errorf("three-part versions: %v", got)
	}
	f := func(name string, n int) string {
		h := "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n"
		for i := 0; i < n; i++ {
			h += fmt.Sprintf("@@ -%d +%d @@\n+line %d\n", i+1, i+1, i)
		}
		return h
	}
	_, left := fitPatch(f("dist/a.js", 1000)+f("src/b.ts", 1000), 15000)
	if strings.Join(left, ",") != "dist/a.js,src/b.ts (cut)" {
		t.Errorf("left %v", left)
	}
}

// Two refusals are no summary: the build keeps none, and building again asks again.
func TestRefusalsAreNoSummary(t *testing.T) {
	b := builder(t, nil)
	a := &sumAnswers{list: []string{"I can't help with that."}}
	b.Model = a
	d := b.BuildSummary([]*levels.Data{fixture()}, "", "+x\n", nil)
	if d.Summary != nil || d.Kind != KindSummary || !strings.Contains(strings.Join(d.Misses, " "), "no answer was a summary") || a.calls != 2 {
		t.Fatalf("refusals: %+v calls %d", d, a.calls)
	}
	b.BuildSummary([]*levels.Data{fixture()}, "", "+x\n", nil)
	if a.calls != 4 {
		t.Errorf("a rebuild asked %d times", a.calls-2)
	}
}

// A summary with themes but no well-formed In short is kept, with the problem recorded.
func TestNoIntroKept(t *testing.T) {
	ans := "- In short: The limit changes. [F1#1]\n\n## The default limit is higher\n\nNow: it is `o.limit ?? 20`. [F1#1]\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{ans}}
	patch := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	d := b.BuildSummary([]*levels.Data{fixture()}, "", patch, nil)
	if d.Summary == nil || len(d.Summary.Sections) == 0 || !strings.Contains(strings.Join(d.Summary.Problems, " "), "In short") {
		t.Errorf("summary: %+v misses %v", d.Summary, d.Misses)
	}
}

// A full summary from the retry beats a refusal first answer, even with a few problems of its own.
func TestRetrySummaryBeatsRefusal(t *testing.T) {
	retry := "In short: The schema gains a table for audit rows. [db/m.sql:1]\n\n## A table for audit rows\n\n" +
		"The new table holds one row for every audit event here.\nIt keeps the actor of each event for the audit log too.\nThe rows are never deleted by the cleanup job at night.\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{"I can't help with that.", retry}}
	d := b.BuildSummary(nil, "", "diff --git a/db/m.sql b/db/m.sql\nnew file mode 100644\n--- /dev/null\n+++ b/db/m.sql\n@@ -0,0 +1 @@\n+create table audit (id int);\n", nil)
	if d.Summary == nil || d.Summary.Intro == nil {
		t.Errorf("the retry's summary was lost: %+v %v", d.Summary, d.Misses)
	}
}

// A first answer with a theme section is kept over a retry with only an In short.
func TestThemeBeatsIntroOnly(t *testing.T) {
	patch := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{"## The default limit is higher\n\nNow: it is `o.limit ?? 20`. [F1#1]\n", "In short: The limit changes. [F1#1]\n"}}
	d := b.BuildSummary([]*levels.Data{fixture()}, "", patch, nil)
	if d.Summary == nil || len(d.Summary.Sections) == 0 {
		t.Errorf("the themed answer was lost: %v", d.Misses)
	}
}

func TestFencesAndLoneLabels(t *testing.T) {
	ans := "In short: Retries go up. [F1#1]\n\n## Retries go up\n\nThe config now asks for more tries. [F1#1]\n```yaml\n# how often to try\nretries: 5\n```\n**Before:**\nThe job tried three times. [F1#1]\n"
	s := ParseSummary(ans)
	if len(s.Sections) != 1 || len(s.Sections[0].Lines) != 2 || s.Sections[0].Lines[1].Kind != "before" {
		t.Fatalf("sections: %+v", s.Sections)
	}
	if p := shapeProblems(ans); len(p) != 1 || !strings.Contains(p[0], "fenced") {
		t.Errorf("a fence is a shape problem: %v", p)
	}
	for _, l := range sentenceLines(ans) {
		if strings.Contains(l, "retries: 5") {
			t.Errorf("a fence line is checked as a sentence")
		}
	}
}

func TestEmptyParensAndDiffPrefix(t *testing.T) {
	if s := stripCites("It changes `x` ([F1#2])."); s != "It changes `x`." {
		t.Errorf("%q", s)
	}
	if s := stripCites("It calls `f()` now [F1#2]."); s != "It calls `f()` now." {
		t.Errorf("code keeps its parens: %q", s)
	}
	if got := resolvePath(map[string]bool{"src/a.ts": true}, "b/src/a.ts"); got != "src/a.ts" {
		t.Errorf("b/ prefix: %s", got)
	}
}

// An answer whose every theme the checks drop is no summary: the build keeps none, and building again asks again.
func TestAllThemesDropped(t *testing.T) {
	ans := "In short: It now calls `inventedName`. [F1#1]\n\n## `inventedName` replaces the limit [F1#1]\n\nNow: it is `o.limit ?? 20`. [F1#1]\n"
	patch := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-  const limit = o.limit || 10\n+  const limit = o.limit ?? 20\n"
	b := builder(t, nil)
	a := &sumAnswers{list: []string{ans}}
	b.Model = a
	d := b.BuildSummary([]*levels.Data{fixture()}, "", patch, nil)
	if d.Summary != nil || !strings.Contains(strings.Join(d.Misses, " "), "dropped every theme") {
		t.Fatalf("summary %+v misses %v", d.Summary, d.Misses)
	}
	n := a.calls
	b.BuildSummary([]*levels.Data{fixture()}, "", patch, nil)
	if a.calls == n {
		t.Error("a rebuild asked nothing")
	}
}

func TestBoldLabelColonOutside(t *testing.T) {
	s := ParseSummary("In short: It retries. [F1#1]\n\n## Saves retry on failure\n\n**Before**:\n`save` gave up after one try [F1#1].\n**Now**:\n`save` tries again [F1#1].\n")
	if len(s.Sections) != 1 || s.Sections[0].Heading != "Saves retry on failure" || len(s.Sections[0].Lines) != 2 ||
		s.Sections[0].Lines[0].Kind != "before" || s.Sections[0].Lines[1].Kind != "now" {
		t.Errorf("sections: %+v", s.Sections)
	}
}

// A deleted and a new function with the same body are one rename: the prompt says so, and no entry needs a citation.
func TestRenameInSummary(t *testing.T) {
	old, nw := fixture(), fixture()
	old.Fn, old.Status, old.Head = "oldName", "deleted", nil
	nw.Fn, nw.Status, nw.Base = "newName", "new", nil
	nw.Head = fixture().Base
	blocks, _ := summaryBlocks([]*levels.Data{old, nw})
	text, _, changed, _ := fitInput(blocks, "", 1<<30)
	if !strings.Contains(text, "renamed from oldName, same body") || len(changed) != 0 {
		t.Errorf("rename: %v\n%s", changed, text)
	}
}

func TestLoneLabelKeepsCitations(t *testing.T) {
	s := ParseSummary("In short: x grows. [F1#1]\n\n## X is now larger\n\n**Before:** [F1#2]\nx was one in the old code of the file.\n")
	l := s.Sections[0].Lines[0]
	if l.Kind != "before" || len(l.Cites) != 1 || l.Cites[0].Fn != "F1" || *l.Cites[0].Entry != 1 || !strings.Contains(s.markdown(), "[F1#2]") {
		t.Errorf("line %+v\n%s", l, s.markdown())
	}
}

// A paragraph may end with the sources of all its sentences; a sentence after its last citation has none.
func TestParagraphCitations(t *testing.T) {
	c := newSumCheck(map[string]*sumEntry{"F1#1": {code: "x"}}, nil, "+x\n", "", nil)
	if got := c.problems("The key now ignores the coupon field of a cart. It also ignores the currency of a cart. [F1#1]"); len(got) != 0 {
		t.Errorf("a paragraph cited at its end: %v", got)
	}
	if got := strings.Join(c.problems("The first sentence here has its source. [F1#1] The second one after it has none at all."), " "); !strings.Contains(got, "no citation") {
		t.Errorf("a sentence after the last citation: %s", got)
	}
}

func TestWholeFileCitation(t *testing.T) {
	patch := "diff --git a/db/m.sql b/db/m.sql\nnew file mode 100644\n--- /dev/null\n+++ b/db/m.sql\n@@ -0,0 +1 @@\n+create table audit (id int);\n"
	c := newSumCheck(nil, nil, patch, "", func(string, bool) []string { return []string{"create table audit (id int);"} })
	line := "The migration adds a table for the audit rows [db/m.sql]."
	if cs := citesOf(line); len(cs) != 1 || cs[0].Path != "db/m.sql" || strings.Contains(stripCites(line), "[") {
		t.Errorf("whole file: %+v %q", cs, stripCites(line))
	}
	if got := c.problems(line); len(got) != 0 {
		t.Errorf("problems: %v", got)
	}
	for _, prose := range []string{"See [the docs] for more.", "It works, e.g. [like this]."} {
		if cs := citesOf(prose); len(cs) != 0 {
			t.Errorf("prose read as a citation: %s", prose)
		}
	}
}

// The Functions section holds one line per changed function: what changed, and a reason only with its source.
func TestFunctionLines(t *testing.T) {
	ans := sumAnswer + "\n## Functions\n\n- F1: `cartKey` leaves `updated_at` out of the hash. [F1#1-2]\n- **F2** (`keyTest`) — tests the key. [F2#1]\n"
	s := ParseSummary(ans)
	if len(s.Fns) != 2 || s.Fns[0].Fn != "F1" || s.Fns[0].Text != "`cartKey` leaves `updated_at` out of the hash." || s.Fns[1].Fn != "F2" || s.Fns[1].Text != "tests the key." {
		t.Fatalf("fns: %+v %+v", s.Fns[0], s.Fns[1])
	}
	if len(s.Sections) != 3 || len(s.Sections[2].Lines) != 1 {
		t.Errorf("the Functions section is no section: %+v", s.Sections)
	}
	if md := s.markdown(); !strings.Contains(md, "## Functions\n\n- F1: `cartKey` leaves `updated_at` out of the hash. [F1#1-2]\n") {
		t.Errorf("markdown:\n%s", md)
	}
	c := newSumCheck(map[string]*sumEntry{"F1#1": {code: "cartKey updated_at"}, "F1#2": {code: "x"}, "F2#1": {code: "y"}, "F3#1": {code: "z"}},
		[]string{"F1#1", "F2#1", "F3#1"}, "+cartKey updated_at\n", "S2 PR body:\nthe queued copy stayed", nil)
	got := strings.Join(c.problems(ans), "\n")
	if !strings.Contains(got, `no line under "## Functions": F3`) || strings.Contains(got, "F1,") {
		t.Errorf("coverage:\n%s", got)
	}
	why := "## Functions\n\n- F1: `cartKey` leaves `updated_at` out so that a retry keeps its key. [F1#1]\n- F2: tests the key, because \"the queued copy stayed\". [F2#1][S2]\n- F9: nothing. [F1#1]\n"
	got = strings.Join(c.problems(why), "\n")
	if !strings.Contains(got, "F1 gives a reason without the source") || strings.Contains(got, "F2 gives a reason") || !strings.Contains(got, "F9 names no function") {
		t.Errorf("reasons:\n%s", got)
	}
	var w bytes.Buffer
	WriteSummary(&w, &Data{Summary: s, Fns: []*Fn{{ID: "F1", File: "cart.ts", Fn: "cartKey"}, {ID: "F2", File: "cart.test.ts", Fn: "keyTest"}}}, "o/r#1")
	if !strings.Contains(w.String(), "## Functions\n\n- cartKey (cart.ts): `cartKey` leaves `updated_at` out of the hash.\n") {
		t.Errorf("text:\n%s", w.String())
	}
}

// A Functions line may not claim that nothing else is there: #298 said "setup creates only doFetch" where base was
// still created. A condition ("only when") passes; a word that still claims it after the retry leaves its sentence,
// and a sentence about level 1 or the diff goes.
func TestFunctionLineOverclaims(t *testing.T) {
	for in, want := range map[string]string{
		"setup creates only `doFetch` and `reader`.":  "only",
		"`mint(id)` returns `config.mint` directly.":  "directly",
		"It retries only when `res.status` is 429.":   "",
		"It not only retries, it logs.":               "",
		"`justOnce` is set.":                          "",
		"It simply passes `line` to `notifySubject`.": "simply",
	} {
		if got := overclaim(in); got != want {
			t.Errorf("overclaim(%q) = %q, want %q", in, got, want)
		}
	}
	c := newSumCheck(map[string]*sumEntry{"F1#1": {code: "doFetch reader base"}}, []string{"F1#1"}, "+doFetch reader base\n", "", nil)
	ans := sumAnswer + "\n## Functions\n\n- F1: Only `doFetch` is new. It creates only `doFetch` and `reader`. Level 1 also lists `base`. [F1#1]\n"
	got := strings.Join(c.problems(ans), "\n")
	for _, p := range []string{`F1 says "Only"`, "F1 talks of level 1", "F1 has 3 sentences"} {
		if !strings.Contains(got, p) {
			t.Errorf("want %q in the problems:\n%s", p, got)
		}
	}
	s := ParseSummary(ans)
	dropFacts(s, c)
	if len(s.Fns) != 1 || s.Fns[0].Text != "`doFetch` is new. It creates `doFetch` and `reader`." || len(s.Fns[0].Cites) == 0 {
		t.Errorf("fns: %+v", s.Fns[0])
	}
	for in, want := range map[string]string{
		"Only the comment above `factsOf` changed.": "The comment above `factsOf` changed.",
		"It returns `x` directly.":                  "It returns `x`.",
		"`onlyOnce` is just set.":                   "`onlyOnce` is set.",
		// the condition "only if" stays; the later overclaim goes
		"Retries only if `ok` is false, and returns only the token.": "Retries only if `ok` is false, and returns the token.",
	} {
		if got := unclaim(in); got != want {
			t.Errorf("unclaim(%q) = %q, want %q", in, got, want)
		}
	}
}

// A function whose only change is a comment has no changed entry, but its comment is a source: it needs a line.
func TestCommentOnlyFunctionLine(t *testing.T) {
	d := fixture()
	d.Base = d.Head // the level-1 lines and the code read the same
	d.Added, d.Deleted, d.Hunks, d.P2B, d.H2B = nil, nil, nil, nil, levels.IntMap{1: 1, 2: 2, 3: 3, 4: 4}
	if bl, _ := summaryBlocks([]*levels.Data{d}); len(bl[0].changed) != 0 {
		t.Fatalf("changed: %v", bl[0].changed)
	}
	ans := "In short: A comment explains the limit. [S1]\n\n## The limit is explained\n\nA comment now says why the limit is low. [S1]\n"
	b := builder(t, nil)
	b.Model = &sumAnswers{list: []string{ans, ans}}
	src := []Source{{ID: "S1", Name: "comment added in f", Text: "keep it low for the API", Fn: d.File + "\x00" + d.Fn}}
	s := b.BuildSummary([]*levels.Data{d}, "", "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -1 +1,2 @@\n+// keep it low for the API\n", src)
	if got := strings.Join(s.Summary.Problems, " "); !strings.Contains(got, `no line under "## Functions": F1`) {
		t.Errorf("problems: %s", got)
	}
}
