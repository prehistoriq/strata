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

// #291 DashView: head copied a base line over unchanged code; the check corrected the base line, and the copy takes
// the same correction, while a line head wrote itself keeps its text.
func TestCopyFixes(t *testing.T) {
	copied := &Line{Text: "if lines.length > 0: <Recent>, <ForYou>", Fixed: true}
	own := &Line{Text: "if lines.length > 0: <Recent>, <ForYou>"}
	deeper := &Line{Text: "if lines.length > 0: <Recent>, <ForYou>", Fixed: true}
	f := fixes{{0, "if lines.length > 0: <Recent>, <ForYou>"}: "if lines.length > 0: <ForYou>, <Recent>"}
	copyFixes(f, [3][]*Line{{copied, own}, {deeper}})
	if copied.Text != "if lines.length > 0: <ForYou>, <Recent>" {
		t.Errorf("the copy kept the false text: %q", copied.Text)
	}
	if own.Text != "if lines.length > 0: <Recent>, <ForYou>" || deeper.Text != own.Text {
		t.Errorf("a line that is no copy at that level changed: %q, %q", own.Text, deeper.Text)
	}
}
