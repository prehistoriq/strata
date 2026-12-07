package engine

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/golang"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

func TestLostBaseWords(t *testing.T) {
	cases := []struct {
		name, base, head, oldFn, under string
		want                           []string
	}{
		{
			name:  "a reworded line loses the base words",
			base:  "return Prehistoriq message mentioning discordId, with quote",
			head:  "return Prehistoriq mention of discordId, with quote",
			oldFn: "return { content: `<@${discordId}> ${quote}` }",
			under: "return { content: `<@${discordId}> ${repo} ${quote}` }",
			want:  []string{"message", "mentioning"},
		},
		{
			name:  "the base line edited keeps them",
			base:  "return Prehistoriq message mentioning discordId, with quote",
			head:  "return Prehistoriq message mentioning discordId, repo, with quote",
			oldFn: "return { content: `<@${discordId}> ${quote}` }",
			under: "return { content: `<@${discordId}> ${repo} ${quote}` }",
		},
		{
			name:  "a reordered line loses the words it moved",
			base:  "action link labelled by act(i), says(i), i.href",
			head:  "link to i.href labelled by act(i)",
			oldFn: "<a href={i.href} aria-label={act(i) + says(i)}>",
			under: "<a href={i.href} aria-label={act(i)}>",
			want:  []string{"action", "href"},
		},
		{
			name:  "a word the change took out of the code may go, also as a camelCase part",
			base:  "gather inbox, lines, waiting count and repo count",
			head:  "gather inbox, lines and waiting count",
			oldFn: "const repoCount = inbox.repos.length; const waiting = inbox.waiting",
			under: "const waiting = inbox.waiting",
		},
		{
			name:  "a removed name is a removed word, even when a new name contains it",
			base:  "remember user and name",
			head:  "remember usernameHash",
			oldFn: "remember(user, name)",
			under: "remember(usernameHash)",
		},
		{
			name:  "one lost word is allowed",
			base:  "skip render when empty",
			head:  "skip drawing when empty",
			oldFn: "if (!x) return",
			under: "if (!x) return",
		},
	}
	for _, c := range cases {
		got := LostBaseWords(c.base, c.head, c.oldFn, c.under)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPairGroups(t *testing.T) {
	base := []*Line{{S: 10, E: 11}, {S: 12, E: 12}, {S: 13, E: 14}}
	head := []*Line{{S: 20, E: 20}, {S: 21, E: 23}, {S: 24, E: 24}}
	// head 20 is base 10; head 21..23 holds base 12 and 13; head 24 is new
	toBase := map[int]int{20: 10, 21: 12, 22: 13}
	got := pairGroups(base, head, toBase)
	want := [][2][]int{{{0}, {0}}, {{1, 2}, {1}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestBaseWordProblemsNamesEveryLineOfASplit(t *testing.T) {
	// base line 0 over code line 1; the head splits that code into two lines, 0 and 1
	base := []*Line{{S: 1, E: 1, Text: "gather inbox lines and waiting count"}}
	head := []*Line{{S: 1, E: 1, Text: "gather inbox lines"}, {S: 2, E: 2, Text: "total of everything"}}
	S := &side{
		lines:  []string{"a = inbox.lines", "b = inbox.waiting.length"},
		ctx:    &Ctx{OtherText: "a = inbox.lines; b = inbox.waiting.length"},
		base:   &side{},
		toBase: map[int]int{1: 1, 2: 1},
	}
	got := S.baseWordProblems(base, head, func(int) bool { return true })
	if len(got) != 2 || got[0] == "" || got[0] != got[1] {
		t.Errorf("want the same problem on both head lines, got %v", got)
	}
}

// isVerify is a check of the lines against their code, on one side or across a changed pair, which these tests
// answer with "all true".
func isVerify(q string) bool { return strings.HasPrefix(q, "You check a ") }

// scriptAsker gives its answers in turn, then fails.
type scriptAsker struct {
	answers []string
	prompts []string
}

func (a *scriptAsker) Ask(q string) (string, float64, error) {
	if isVerify(q) {
		return "[]", 0, nil
	}
	a.prompts = append(a.prompts, q)
	if len(a.prompts) > len(a.answers) {
		return "", 0, errors.New("timed out")
	}
	return a.answers[len(a.prompts)-1], 0, nil
}

// A head phrase that breaks no rule but loses the base words is asked again once; when that call fails, the
// honest phrase stays and the build goes on.
func TestBaseWordsRetryFailureKeepsHonestPhrase(t *testing.T) {
	src := func(arg string) string {
		return "package p\n\nfunc f() {\n\tconfig.files.scan(folder, depth, fileNames, " + arg + ")\n}\n"
	}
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
	hunks := []levels.Hunk{{Os: 4, Oc: 1, Ns: 4, Nc: 1}}
	m := &gitx.LineMap{Hunks: hunks, HeadToBase: map[int]int{}, Added: map[int]bool{4: true}, Deleted: map[int]bool{4: true}}
	a := &scriptAsker{answers: []string{
		`{"s0": "scan folder to depth for fileNames and extensions"}`,
		`{"s0": "walk the tree for suffixes"}`,
	}}
	in := Input{Name: "f", File: "a.go", Base: parse(src("extensions")), Head: parse(src("suffixes")), Map: m}
	d, err := (&Builder{Model: a, Cache: cache, Prompts: P}).Build(in)
	if err != nil {
		t.Fatalf("build failed: %v (prompts: %d)\n%s", err, len(a.prompts), a.prompts[len(a.prompts)-1][max(0, len(a.prompts[len(a.prompts)-1])-700):])
	}
	if len(a.prompts) != 3 || !strings.Contains(a.prompts[2], "keep the base words") {
		t.Fatalf("want a third prompt asking for the base words, got %d prompts", len(a.prompts))
	}
	if got := d.Head.Levels[3][0].Text; !strings.Contains(got, "walk the tree for suffixes") {
		t.Errorf("head kept %q, want the honest phrase", got)
	}
}

// A head line that names unchanged code its base line left out reads as if that code were new (emailOf, PR 291).
func TestGainedWords(t *testing.T) {
	code := "return {\n  to,\n  subject: notifySubject(line),\n  html,\n  text,\n  headers: mailHeaders(offUrl),\n}"
	changed := "  subject: notifySubject(line),\n  subject: `[${first.repo.owner}/${first.repo.name}] ${notifySubject(line)}`,"
	got := GainedWords("return to, notifySubject(line), html, text", "return to, subject, html, text, mailHeaders(offUrl)", code, changed)
	eq(t, got, []string{"mailHeaders", "offUrl"})
	if got := GainedWords("return to, notifySubject(line), html, text", "return to, subject with owner/repo prefix, html, text", code, changed); len(got) != 0 {
		t.Errorf("the changed line's words and the base words are not gained: %v", got)
	}
}
