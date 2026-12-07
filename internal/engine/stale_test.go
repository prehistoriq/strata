package engine

import (
	"testing"

	"github.com/prehistoriq/strata/internal/levels"
)

func TestStaleProblems(t *testing.T) {
	code := []string{"function HomePage() {", "  return <main>", "    <SiteHeader login={v} />", "  </main>", "}"}
	lower := []*Line{{Text: "return:", S: 2, E: 2}, {Text: "<SiteHeader login>", S: 3, E: 3}, {Text: "</main>", S: 4, E: 4}}
	old := `<p>Beta (^42) joins the banner once it is built.</p>`
	stale := []*Line{{Text: "<main> with SiteHeader", From: 0, To: 1}, {Text: "<p> note on Beta and 42, joins", From: 2, To: 2}}
	if len(StaleProblems("head", stale, lower, code, old)) == 0 {
		t.Error("a line naming words only the old code has passed")
	}
	if len(StaleProblems("base", stale, lower, code, old)) != 0 {
		t.Error("the base side was checked")
	}
	fresh := []*Line{{Text: "<main> with SiteHeader login", From: 0, To: 2}}
	if p := StaleProblems("head", fresh, lower, code, old); len(p) != 0 {
		t.Errorf("a line about the new code failed: %v", p)
	}
}

func TestStaleChain(t *testing.T) {
	// #291 DashView: the new code counts inboxRepo; repo.owner and repo.name are only in the old code
	code := []string{"  const where = inbox ? new Set(inbox.waiting.map(inboxRepo)).size : 0"}
	lower := []*Line{{Text: "where = inbox ? unique inboxRepo count : 0", S: 1, E: 1}}
	old := "const where = inbox\n ? new Set(inbox.waiting.map((i) => `${i.repo.owner}/${i.repo.name}`)).size\n : 0"
	stale := []*Line{{Text: "where by repo.name inboxRepo, 0", From: 0, To: 0}}
	if len(StaleProblems("head", stale, lower, code, old)) == 0 {
		t.Error("a line naming repo.name, which only the old code has, passed")
	}
	fresh := []*Line{{Text: "where = count of unique inboxRepo", From: 0, To: 0}}
	if p := StaleProblems("head", fresh, lower, code, old); len(p) != 0 {
		t.Errorf("a line about the new code failed: %v", p)
	}
}

func TestQuoteProblems(t *testing.T) {
	code := []string{"function s(done) {", "  if (!done.length) out(\"Nothing waits to be sent here.\")", "  else out(`Sent ${done.length} runs`)", "}"}
	lower := []*Line{{Text: "if !done.length: out(\"Nothing waits…\")", S: 2, E: 2}, {Text: "else out(Sent n runs)", S: 3, E: 3}}
	ok := []*Line{{Text: `say "Nothing waits…" if nothing was sent`, From: 0, To: 0}, {Text: `else say "Sent 3 runs"`, From: 1, To: 1}}
	if p := QuoteProblems(ok, lower, code); len(p) != 0 {
		t.Errorf("quotes of the code failed: %v", p)
	}
	bad := []*Line{{Text: `out("All clear") if done empty`, From: 0, To: 0}}
	if len(QuoteProblems(bad, lower, code)) == 0 {
		t.Error("a quote the code does not have passed")
	}
}

func TestFrozenLineStale(t *testing.T) {
	// #291 DashView: an earlier build's line names repo.name, which the new code no longer has
	code := []string{"  const where = inbox ? new Set(inbox.waiting.map(inboxRepo)).size : 0"}
	lower := []*Line{{Text: "where = inbox ? unique inboxRepo count : 0", S: 1, E: 1}}
	old := "const where = inbox\n ? new Set(inbox.waiting.map((i) => `${i.repo.owner}/${i.repo.name}`)).size\n : 0"
	r := &run{prior: &levels.Data{Head: &levels.Side{Levels: map[int][]*Line{
		1: {{From: 0, To: 0, Text: "where by repo.name inboxRepo, 0"}},
		2: {{From: 0, To: 0, Text: lower[0].Text}},
	}}}}
	S := &side{tag: "head", lines: code, ctx: &Ctx{OtherText: old}}
	fz := r.frozenLines(S, lower, "P1", 80)
	if len(fz.lines) != 0 || len(fz.rejected) != 1 {
		t.Errorf("an earlier build's stale line was kept: %d kept, %d rejected", len(fz.lines), len(fz.rejected))
	}
}

func TestDropWord(t *testing.T) {
	// #287 ReviewProvider: a word inside a phrase leaves "…", not "set error to if live"
	if got := dropWord("set error to e.message if live", "e.message"); got != "set error to … if live" {
		t.Errorf("got %q", got)
	}
	if got := dropWord("compute lines, waiting, where by repo.name inboxRepo, 0", "repo.name"); got != "compute lines, waiting, where by … inboxRepo, 0" {
		t.Errorf("got %q", got)
	}
	if got := dropWord("a, Beta, b", "Beta"); got != "a, b" {
		t.Errorf("got %q", got)
	}
	if got := dropWord("f(Beta, b)", "Beta"); got != "f(b)" {
		t.Errorf("got %q", got)
	}
	if got := dropWord("BetaMax and Beta", "Beta"); got != "BetaMax and …" {
		t.Errorf("got %q", got)
	}
}

func TestStaleRepairCodeNamesOnly(t *testing.T) {
	for w, want := range map[string]bool{"repo.name": true, "TOKEN_FOR_MS": true, "inboxRepo": true, "minute": false, "Beta": false} {
		if got := reCodeName.MatchString(w); got != want {
			t.Errorf("%s: got %v", w, got)
		}
	}
}
