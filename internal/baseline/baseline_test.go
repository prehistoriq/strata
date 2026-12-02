package baseline

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/inspect"
	"github.com/prehistoriq/strata/internal/lang/rust"
	"github.com/prehistoriq/strata/internal/lang/ts"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

// fake answers a phrase prompt with "do <id>" for every slot id, and a rewrite prompt with one line per function
// that covers all of it, or with a line that breaks the structure on the first try when broken is set.
type fake struct {
	calls  int
	broken bool
}

var (
	reSlotID = regexp.MustCompile(`(?m)^(f\d+\.s\d+) \(`)
	reFnHead = regexp.MustCompile(`(?m)^## (.+?) — about \d+ lines\n((?:\s*\d+  .*\n?)+)`)
)

func (f *fake) Ask(p string) (string, float64, error) {
	f.calls++
	if strings.Contains(p, "Write a phrase for each slot") {
		var out []string
		for _, m := range reSlotID.FindAllStringSubmatch(p, -1) {
			out = append(out, m[1]+": do "+m[1])
		}
		return strings.Join(out, "\n"), 0.01, nil
	}
	var out []string
	for _, m := range reFnHead.FindAllStringSubmatch(p, -1) {
		n := len(strings.Split(strings.TrimRight(m[2], "\n"), "\n"))
		out = append(out, "### "+m[1])
		if f.broken && !strings.Contains(p, "were rejected") {
			out = append(out, "[1-1] a line that skips line 0")
			continue
		}
		out = append(out, fmt.Sprintf("[0-%d] run it, then return result", n-1))
	}
	return strings.Join(out, "\n"), 0.01, nil
}

const src = `export function total(items, rate) {
  let sum = 0
  for (const it of items) {
    if (!it.price) continue
    sum += it.price * it.count
  }
  const tax = sum * rate
  if (tax > 100) {
    log("big tax", tax)
  }
  return sum + tax
}

export function other(a) {
  const b = a * 2
  const c = b + 1
  const d = c * c
  if (d > 10) {
    return d
  }
  return c
}
`

func fns(t *testing.T) []*Fn {
	p, err := inspect.Parse("a.ts", src, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []*Fn
	for _, f := range p.Functions {
		out = append(out, &Fn{File: "a.ts", Name: f.Fn.Name, Sig: f.Sig, S: f.Fn.S, E: f.Fn.E, Slots: f.Slots, Lex: ts.Lexicon})
	}
	return out
}

func TestBuildBatched(t *testing.T) {
	P, _ := prompts.Load("")
	m := &fake{}
	fs := fns(t)
	b := &Builder{Model: m, Prompts: P, ChunkLines: 400}
	b.Build(fs)
	// one chunk: one phrase call and one level-2 call; a one-line level 2 is within level 1's size, so level 1 is
	// that line, with no call
	if m.calls != 2 {
		t.Errorf("%d calls, want 2 (phrases, level 2)", m.calls)
	}
	for _, f := range fs {
		for _, k := range []int{1, 2, 3} {
			if len(f.Levels[k]) == 0 {
				t.Fatalf("%s level %d is empty", f.Name, k)
			}
		}
		for _, l := range f.Levels[3] {
			if strings.Contains(l.Text, "…") {
				t.Errorf("%s: a slot without a phrase: %q", f.Name, l.Text)
			}
		}
		if l := f.Levels[2][0]; l.S != f.Levels[3][0].S || f.Levels[2][len(f.Levels[2])-1].E != f.Levels[3][len(f.Levels[3])-1].E {
			t.Errorf("%s: level 2 does not cover level 3's code", f.Name)
		}
	}
}

func TestBrokenAnswerAskedAgainOnce(t *testing.T) {
	P, _ := prompts.Load("")
	m := &fake{broken: true}
	fs := fns(t)
	b := &Builder{Model: m, Prompts: P, ChunkLines: 400}
	b.Build(fs)
	// phrases, level 2, its one re-ask (level 1 needs no call, as above)
	if m.calls != 3 {
		t.Errorf("%d calls, want 3", m.calls)
	}
	for _, f := range fs {
		if len(f.Fallbacks) > 0 {
			t.Errorf("%s: the corrected answer was not taken", f.Name)
		}
	}
}

func TestChunkByFunction(t *testing.T) {
	fs := []*Fn{{S: 1, E: 100}, {S: 1, E: 250}, {S: 1, E: 500}, {S: 1, E: 10}}
	got := chunk(fs, 400)
	if len(got) != 3 || len(got[0]) != 2 || len(got[1]) != 1 || len(got[2]) != 1 {
		t.Errorf("chunks %v", got)
	}
}

func TestBlocksReadsBareNamesAndSingleLines(t *testing.T) {
	ans := blocks("### total\n[0-2] a\n[3]   b\n### a.ts :: other\n[0-4] c\nWait, correcting:\n### a.ts :: other\n[0-5] d")
	f := &Fn{File: "a.ts", Name: "total"}
	ls := pick(ans, f, true)
	if len(ls) != 2 || ls[1].From != 3 || ls[1].To != 3 || ls[1].Indent != 1 {
		t.Errorf("total: %+v", ls)
	}
	if o := pick(ans, &Fn{File: "a.ts", Name: "other"}, true); len(o) != 1 || o[0].To != 5 {
		t.Errorf("other: the corrected block should win: %+v", o)
	}
}

func TestPickBareNameOnlyWhenUnique(t *testing.T) {
	ans := blocks("### render\n[0-1] x")
	if pick(ans, &Fn{File: "b.ts", Name: "render"}, false) != nil {
		t.Error("a bare name shared by two functions of the chunk was taken")
	}
	if pick(ans, &Fn{File: "b.ts", Name: "render"}, true) == nil {
		t.Error("a unique bare name was not taken")
	}
	if pick(blocks("### a.ts :: render\n[0-1] x"), &Fn{File: "b.ts", Name: "render"}, true) != nil {
		t.Error("another file's block was taken")
	}
}

type failing struct{ calls int }

func (f *failing) Ask(string) (string, float64, error) { f.calls++; return "", 0, fmt.Errorf("boom") }

func TestFailedCallsCounted(t *testing.T) {
	P, _ := prompts.Load("")
	m := &failing{}
	b := &Builder{Model: m, Prompts: P}
	b.Build(fns(t))
	if b.Failed == 0 || b.Failed != m.calls || b.Err == nil {
		t.Errorf("failed %d of %d calls, err %v", b.Failed, m.calls, b.Err)
	}
}

type badThenGood struct{ calls int }

func (m *badThenGood) Ask(p string) (string, float64, error) {
	m.calls++
	return "no ids here", 0, nil
}

func TestUnusableAnswersNotCached(t *testing.T) {
	P, _ := prompts.Load("")
	c, err := model.OpenCache(t.TempDir() + "/c.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b := &Builder{Model: &badThenGood{}, Prompts: P, Cache: c}
	b.Build(fns(t))
	if c.Len() != 0 {
		t.Errorf("%d unusable answers were cached", c.Len())
	}
}

func TestPhraseRulesRetry(t *testing.T) {
	P, _ := prompts.Load("")
	fs := fns(t)
	lines := strings.Split(src, "\n")
	for _, f := range fs {
		f.Lines = lines
	}
	m := &long{}
	b := &Builder{Model: m, Prompts: P}
	b.Build(fs)
	if !m.retried {
		t.Error("phrases over 55 characters were not asked again")
	}
}

// long writes phrases over 55 characters first, short ones when asked again
type long struct{ retried bool }

func (m *long) Ask(p string) (string, float64, error) {
	if strings.Contains(p, "Write a phrase for each slot") {
		w := " " + strings.Repeat("very long words ", 5)
		if strings.Contains(p, "broke the rules") {
			m.retried, w = true, ""
		}
		var out []string
		for _, x := range reSlotID.FindAllStringSubmatch(p, -1) {
			out = append(out, x[1]+": do it"+w)
		}
		return strings.Join(out, "\n"), 0, nil
	}
	return (&fake{}).Ask(p)
}

// leaveOut leaves every slot out of the first answer and fills the retry with phrases over 55 characters
type leaveOut struct{}

func (leaveOut) Ask(p string) (string, float64, error) {
	if strings.Contains(p, "Write a phrase for each slot") {
		if !strings.Contains(p, "broke the rules") {
			return "nothing useful", 0, nil
		}
		var out []string
		for _, x := range reSlotID.FindAllStringSubmatch(p, -1) {
			out = append(out, x[1]+": "+strings.Repeat("a rather long phrase ", 4))
		}
		return strings.Join(out, "\n"), 0, nil
	}
	return (&fake{}).Ask(p)
}

func TestLeftOutSlotTakesAnImperfectRetry(t *testing.T) {
	P, _ := prompts.Load("")
	fs := fns(t)
	for _, f := range fs {
		f.Lines = strings.Split(src, "\n")
	}
	(&Builder{Model: leaveOut{}, Prompts: P}).Build(fs)
	for _, f := range fs {
		for _, l := range f.Levels[3] {
			if strings.Contains(l.Text, "…") {
				t.Fatalf("%s: a left-out slot stayed empty although the retry answered: %q", f.Name, l.Text)
			}
		}
		if len(f.Problems) == 0 {
			t.Errorf("%s: the long phrases were not recorded as rule misses", f.Name)
		}
	}
}

// Rust's results have no "return" in the code: the rule needs the slots to know them.
func TestRustReturn(t *testing.T) {
	src := "fn f(v: V) -> R {\n    compute_the_result_of(first, with_options, and_more_of_them)\n}\n"
	p, err := inspect.Parse("a.rs", src, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := p.Functions[0]
	fn := &Fn{File: "a.rs", Name: "f", Sig: f.Sig, S: f.Fn.S, E: f.Fn.E, Slots: f.Slots, Lex: rust.Lexicon, Lines: strings.Split(src, "\n")}
	P, _ := prompts.Load("")
	m := &fake{}
	(&Builder{Model: m, Prompts: P, ChunkLines: 400}).Build([]*Fn{fn})
	if m.calls != 1 {
		t.Errorf("%d calls, want 1: a phrase of a result was sent back", m.calls)
	}
}
