package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/golang"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

// verifyAsker phrases every slot the same and, when asked to check the lines, flags the first one.
type verifyAsker struct {
	phraseAsker
	fix     string
	checked []string
}

func (a *verifyAsker) Ask(q string) (string, float64, error) {
	if strings.HasPrefix(q, "You check a summary of code") {
		a.checked = append(a.checked, q)
		return `Here: [{"line": 1, "why": "the code passes b, not c", "text": "L3 [4-4] ` + a.fix + `"}]`, 0, nil
	}
	return a.phraseAsker.Ask(q)
}

// A line the check finds false takes the corrected text, and the check sees the code and every line it covers.
func TestVerifyCorrectsAFalseLine(t *testing.T) {
	P, err := prompts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cache, err := model.OpenCache(filepath.Join(t.TempDir(), "cache.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	src := "package p\n\nfunc f() {\n\tconfig.scan(a, b)\n}\n"
	f, err := golang.Language.Parse("a.go", src)
	if err != nil {
		t.Fatal(err)
	}
	var file lang.File = f
	m := &gitx.LineMap{Hunks: []levels.Hunk{{Os: 0, Oc: 0, Ns: 1, Nc: 5}}, HeadToBase: map[int]int{}, Added: map[int]bool{4: true}, Deleted: map[int]bool{}}
	a := &verifyAsker{phraseAsker: phraseAsker{phrase: "config.scan(a, c)"}, fix: "config.scan(a, b)"}
	d, err := (&Builder{Model: a, Cache: cache, Prompts: P}).Build(Input{Name: "f", File: "a.go", Head: file, Map: m, Status: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.checked) == 0 || !strings.Contains(a.checked[0], "4: \tconfig.scan(a, b)") || !strings.Contains(a.checked[0], "config.scan(a, c)") {
		t.Fatalf("want a check showing the code and the lines, got %d:\n%s", len(a.checked), strings.Join(a.checked, "\n---\n"))
	}
	// the repair then writes "…" for the c it cannot find in the code; a second check reads just those lines
	if len(a.checked) != 2 || strings.Contains(a.checked[1], "L1 [") || !strings.Contains(a.checked[1], "L2 [4-4] config.scan(a, …)") {
		t.Fatalf("want a second check of the lines the repair edited, got %d:\n%s", len(a.checked), strings.Join(a.checked, "\n---\n"))
	}
	got := ""
	for _, k := range []int{1, 2, 3} {
		for _, l := range d.Head.Levels[k] {
			got += l.Text + "\n"
		}
	}
	if !strings.Contains(got, "config.scan(a, b)") || strings.Contains(got, "L3 [") {
		t.Errorf("the flagged line kept its false text:\n%s", got)
	}
	// the answer is cached: building again asks nothing
	a2 := &verifyAsker{phraseAsker: phraseAsker{phrase: "config.scan(a, c)"}, fix: "config.scan(a, b)"}
	if _, err := (&Builder{Model: a2, Cache: cache, Prompts: P}).Build(Input{Name: "f", File: "a.go", Head: file, Map: m, Status: "new"}); err != nil {
		t.Fatal(err)
	}
	if len(a2.checked) != 0 {
		t.Errorf("want the check answered from the cache, asked %d times", len(a2.checked))
	}
}

// A correction that opens with where a line is not ("not in keeps:") reads as a condition, and is not taken
// (PullHistory, PR 301).
func TestNotPlace(t *testing.T) {
	for _, s := range []string{"not in keeps: section = (k) => render section", "not inside section: keeps = head_sha", "outside the loop: x"} {
		if !reNotPlace.MatchString(s) {
			t.Errorf("%q should read as a place said as where it is not", s)
		}
	}
	for _, s := range []string{"if not in keeps: drop it", "after </DevFrame>: <Links>", "notify in order: a, b"} {
		if reNotPlace.MatchString(s) {
			t.Errorf("%q is fine", s)
		}
	}
}

// Reading a few lines, verify shows the lines each sits in, unnumbered, so its indent does not seem to put it
// inside the line listed before it (ForYou, PR 291).
func TestVerifyLinesShowWhereALineSits(t *testing.T) {
	li := &Line{Text: "<li>", S: 139, E: 158, Indent: 0}
	link := &Line{Text: "<Link aria-label>", S: 151, E: 157, Indent: 1}
	done := &Line{Text: "<ol> done", S: 178, E: 200, Indent: 0}
	btn := &Line{Text: "<button> Seen", S: 191, E: 198, Indent: 1}
	lv := [3][]*Line{nil, nil, {li, link, done, btn}}
	lines, shown, lo, hi := verifyLines(lv, map[*Line]bool{link: true, btn: true})
	want := []string{
		"·. L3 [139-158] <li>",
		"1. L3 [151-157]   <Link aria-label>",
		"·. L3 [178-200] <ol> done",
		"2. L3 [191-198]   <button> Seen",
	}
	if strings.Join(shown, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(shown, "\n"), strings.Join(want, "\n"))
	}
	if len(lines) != 2 || lines[0] != link || lines[1] != btn || lo != 151 || hi != 198 {
		t.Errorf("lines %v, range %d-%d", lines, lo, hi)
	}
	// reading every line, none is context
	if _, shown, _, _ := verifyLines(lv, nil); strings.Contains(strings.Join(shown, "\n"), "·") {
		t.Errorf("context shown when every line is read:\n%s", strings.Join(shown, "\n"))
	}
}
