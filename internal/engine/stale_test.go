package engine

import "testing"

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
