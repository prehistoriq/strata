package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/store"
	"github.com/prehistoriq/strata/internal/upper"
	"github.com/prehistoriq/strata/internal/view"
)

func showUpper(t *testing.T, u *upper.Data, level string) string {
	j, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	b := &store.Build{Meta: store.Meta{Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40)}, Upper: j}
	var w bytes.Buffer
	Show(&w, b, level, "", view.Colors{})
	return w.String()
}

// A build whose summary call failed says so.
func TestShowWithoutSummary(t *testing.T) {
	failed := &upper.Data{Kind: upper.KindSummary, Misses: []string{"these changed level-1 entries are cited nowhere: F1#1", "model: claude: rate limited"}, Fns: []*upper.Fn{{ID: "F1", File: "a.ts", Fn: "f"}}}
	if got := showUpper(t, failed, "summary"); !strings.Contains(got, "no summary") || !strings.Contains(got, "rate limited") || strings.Contains(got, "F1#1") {
		t.Errorf("failed summary:\n%s", got)
	}
	limited := &upper.Data{Kind: upper.KindSummary, Misses: []string{"model: not asked, the build reached --max-calls 3"}}
	if got := showUpper(t, limited, "summary"); !strings.Contains(got, "--max-calls 3") || strings.Contains(got, "--max-cost") {
		t.Errorf("limited summary:\n%s", got)
	}
	ok := &upper.Data{Kind: upper.KindSummary, Summary: upper.ParseSummary("In short: It works. [F1#1]\n## A thing changes\nNow: it does. [F1#1]\n")}
	if got := showUpper(t, ok, "summary"); !strings.Contains(got, "In short: It works.") || strings.Contains(got, "[F1") {
		t.Errorf("summary:\n%s", got)
	}
}

// The summary's footer names the functions without levels and the files whose diff was left out.
func TestShowSummaryFooter(t *testing.T) {
	s := upper.ParseSummary("In short: It works. [F1#1]\n## A thing changes\nNow: it does. [F1#1]\n")
	s.LeftOut, s.NoLevels = []string{"gen.json (cut)"}, []string{"F1"}
	j, _ := json.Marshal(&upper.Data{Kind: upper.KindSummary, Summary: s, Fns: []*upper.Fn{{ID: "F1", File: "a.ts", Fn: "total"}}})
	b := &store.Build{Upper: j, Meta: store.Meta{Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40),
		Skipped: []store.FnEntry{{Name: "big", File: "a.ts", Reason: "over --max-fns", Changed: 9}, {Name: "it", File: "a.test.ts", Reason: "a test"}}}}
	var w bytes.Buffer
	Show(&w, b, "summary", "", view.Colors{})
	if !strings.Contains(w.String(), "(not shown: 1 file over the size limit, 1 function's level 1 over the size limit, some functions without levels; see -o json)") || strings.Contains(w.String(), "No levels built") {
		t.Errorf("footer:\n%s", w.String())
	}
}
