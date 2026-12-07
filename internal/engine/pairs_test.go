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
