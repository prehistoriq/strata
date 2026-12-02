// Package baseline builds levels 3, 2 and 1 for many functions at once, for a whole revision (git strata init): a
// rough first tree, not the per-function build of a change. Level 3's shape comes from the parsed skeleton, so the
// model writes only phrases; functions are batched into chunks, and each chunk takes one call per level. Levels 2 and
// 1 pass the engine's structure and line rules; the functions that fail are asked again once, in one call with their
// rejected answers, and a level that still breaks the structure is the level below, copied.
package baseline

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/prehistoriq/strata/internal/engine"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

// Version names the batched prompts; their answers are cached under it.
const Version = engine.Version + "-baseline1"

// LongLine is the length over which a line the skeleton writes itself (a JSX child with a render prop, a big
// literal) is raw code, not pseudocode: the model phrases it instead.
const LongLine = 120

// Fn is one function to build.
type Fn struct {
	File, Name string
	Sig        string
	S, E       int
	Slots      []*lang.Slot
	Lex        *lang.Lexicon // the file's language; set when Lines is
	Lines      []string      // the file's lines, for the phrase rules; nil skips them
	Levels     map[int][]*levels.Line
	Problems   []string // rule problems left in the accepted answers
	Fallbacks  []string // levels copied from the level below ("head P3: …" for level 2, "head P2: …" for level 1)
	Built      bool     // false when the build stopped before its chunk
	Over       string   // why it stopped (Builder.Over)
}

// Builder builds the levels of many functions.
type Builder struct {
	Model      model.Asker
	Cache      *model.Cache
	Prompts    *prompts.Set
	Jobs       int           // chunks built at once
	ChunkLines int           // code lines per chunk
	Over       func() string // the limit or error the build has reached, "" when none; then no chunk starts. May be nil
	Log        func(string)

	mu     sync.Mutex
	Calls  int
	Cached int
	Failed int   // model calls that returned an error
	Err    error // the first of them
}

// Build fills the levels of every function.
func (b *Builder) Build(fns []*Fn) {
	if b.Jobs < 1 {
		b.Jobs = 4
	}
	if b.ChunkLines < 1 {
		b.ChunkLines = 400
	}
	for _, f := range fns {
		for _, s := range f.Slots {
			// a long line the skeleton copies from the code is code: phrase it
			if s.Text != "" && len(s.Text) > LongLine && lang.Render(s) == s.Text {
				if s.Code == "" {
					s.Code = s.Text
				}
				s.Text, s.Kind = "", "run"
			}
		}
	}
	chunks := chunk(fns, b.ChunkLines)
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < b.Jobs; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				// asked when the chunk starts, so the chunks that ended before it count
				if b.Over != nil {
					if over := b.Over(); over != "" {
						for _, f := range chunks[i] {
							f.Over = over
						}
						b.log("chunk %d of %d: not built, the build reached %s", i+1, len(chunks), over)
						continue
					}
				}
				b.log("chunk %d of %d: %d functions", i+1, len(chunks), len(chunks[i]))
				b.chunk(chunks[i])
			}
		}()
	}
	for i := range chunks {
		next <- i
	}
	close(next)
	wg.Wait()
}

// chunk groups functions in order, up to n code lines each; a longer function is a chunk of its own.
func chunk(fns []*Fn, n int) [][]*Fn {
	var out [][]*Fn
	var cur []*Fn
	lines := 0
	for _, f := range fns {
		k := f.E - f.S + 1
		if len(cur) > 0 && lines+k > n {
			out = append(out, cur)
			cur, lines = nil, 0
		}
		cur = append(cur, f)
		lines += k
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

func (b *Builder) log(f string, a ...any) {
	if b.Log != nil {
		b.Log(fmt.Sprintf(f, a...))
	}
}

// ask sends a prompt, or reads its answer from the cache. An answer is cached only when usable says it parses, so
// a broken answer is asked again on the next run, not replayed.
func (b *Builder) ask(prompt string, usable func(string) bool) string {
	key := model.KeyFor(b.Model, Version, prompt)
	if b.Cache != nil {
		if v, ok := b.Cache.Get(key); ok {
			var s string
			if json.Unmarshal(v, &s) == nil && usable(s) {
				b.mu.Lock()
				b.Cached++
				b.mu.Unlock()
				return s
			}
		}
	}
	ans, _, err := b.Model.Ask(prompt)
	b.mu.Lock()
	b.Calls++
	if err != nil {
		b.Failed++
		if b.Err == nil {
			b.Err = err
		}
	}
	b.mu.Unlock()
	if err != nil {
		b.log("model: %v", err)
		return ""
	}
	if b.Cache != nil && usable(ans) {
		b.Cache.Put(key, ans)
	}
	return ans
}

func hasIDs(s string) bool    { return len(idLines(s)) > 0 }
func hasBlocks(s string) bool { return len(blocks(s)) > 0 }

func (b *Builder) chunk(fns []*Fn) {
	for _, f := range fns {
		f.Built = true
	}
	b.phrases(fns)
	for _, f := range fns {
		f.Levels = map[int][]*levels.Line{3: level3(f.Slots)}
	}
	b.rewrite(fns, 3, 2, 0.55, 6, 70)
	b.rewrite(fns, 2, 1, 0.45, 4, 56)
}

var reIDLine = regexp.MustCompile(`^\s*[` + "`" + `*-]*\s*(f\d+\.s\d+)\s*[:=]\s*(.*?)\s*$`)

// phrases writes every slot's phrase, one call for the chunk (and one more for the slots the answer left out).
func (b *Builder) phrases(fns []*Fn) {
	P := b.Prompts
	var body []string
	todo := map[string]*lang.Slot{}
	owner := map[string]*Fn{}
	for k, f := range fns {
		var parts []string
		for _, s := range f.Slots {
			if s.Text != "" {
				continue
			}
			id := fmt.Sprintf("f%d.%s", k, s.ID)
			todo[id], owner[id] = s, f
			head := id + " (" + s.Kind
			if s.Exit != "" {
				head += ", body: " + s.Exit
			}
			head += ") — write " + P.Kinds[s.Kind]
			var code []string
			for _, l := range strings.Split(s.Code, "\n") {
				code = append(code, "    | "+l)
			}
			parts = append(parts, head+":\n"+strings.Join(code, "\n"))
		}
		if len(parts) > 0 {
			body = append(body, fmt.Sprintf("## f%d: %s, function %s\n%s", k, f.File, f.Name, strings.Join(parts, "\n\n")))
		}
	}
	if len(todo) == 0 {
		return
	}
	prompt := P.Style + "\n\nBelow are the slots of several functions. Write a phrase for each slot. The skeleton (if / for / try / throw) is added around your phrase; do not repeat \"if\", \"for\" or \"throw\".\n\n" +
		strings.Join(body, "\n\n") + "\n\nAnswer in plain text, no code fences: one line per slot above, \"<slot id>: <phrase>\" (e.g. \"f0.s3: fetch user\")."
	got := idLines(b.ask(prompt, hasIDs))
	// the engine's phrase rules, per function (a phrase that fails goes into the one retry, with its problems)
	checks := map[*lang.Slot]func(*lang.Slot) []string{}
	for _, f := range fns {
		if f.Lines != nil {
			chk := engine.PhraseProblems(f.Lex, f.Lines, f.S, f.E, f.Slots)
			for _, s := range f.Slots {
				checks[s] = chk
			}
		}
	}
	problems := func(s *lang.Slot, p string) []string {
		if p == "" {
			return []string{"no phrase"}
		}
		if chk := checks[s]; chk != nil {
			s.Phrase, s.HasPhrase = p, true
			defer func() { s.Phrase, s.HasPhrase = "", false }()
			return chk(s)
		}
		return nil
	}
	var again []string
	why := map[string][]string{}
	for id, s := range todo {
		if p := problems(s, got[id]); len(p) > 0 {
			again, why[id] = append(again, id), p
		}
	}
	if len(again) > 0 {
		sort.Strings(again)
		var lines []string
		for _, id := range again {
			l := "- " + id
			if got[id] != "" {
				l += fmt.Sprintf(": you wrote %q; problems: %s", got[id], strings.Join(why[id], "; "))
			} else {
				l += ": left out"
			}
			lines = append(lines, l)
		}
		retry := idLines(b.ask(prompt+"\n\nThese phrases are missing or broke the rules; answer for just these ids:\n"+strings.Join(lines, "\n"), hasIDs))
		for _, id := range again {
			// a slot left out takes any retry phrase (its problems are recorded below); a broken one, a better one
			if p := retry[id]; p != "" && (got[id] == "" || len(problems(todo[id], p)) < len(why[id])) {
				got[id] = p
			}
		}
	}
	for id, s := range todo {
		p := got[id]
		if p == "" {
			p = "…"
		}
		s.Phrase, s.HasPhrase = p, true
		if left := problems(s, got[id]); len(left) > 0 {
			owner[id].Problems = append(owner[id].Problems, fmt.Sprintf("level 3 %s: %s", s.ID, strings.Join(left, "; ")))
		}
		s.Phrase, s.HasPhrase = p, true
	}
}

func idLines(t string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(t, "\n") {
		if m := reIDLine.FindStringSubmatch(l); m != nil && m[2] != "" {
			out[m[1]] = strings.TrimSpace(reTick.ReplaceAllString(strings.Trim(m[2], `"`), ""))
		}
	}
	return out
}

func level3(slots []*lang.Slot) []*levels.Line {
	var out []*levels.Line
	for _, s := range slots {
		out = append(out, &levels.Line{Indent: s.Depth - 1, Text: lang.Render(s), S: s.S, E: s.E, From: -1, To: -1})
	}
	return out
}

var (
	reHead  = regexp.MustCompile(`^#{2,3}\s+(.+?)\s*(?:—.*)?$`)
	reRange = regexp.MustCompile(`^\[(\d+)(?:\s*-\s*(\d+))?\]( *)(.*)$`)
	reTick  = regexp.MustCompile("`")
)

// blocks reads an answer of "### key" headers, each followed by "[from-to] text" lines (two spaces per indent).
func blocks(t string) map[string][]*levels.Line {
	out := map[string][]*levels.Line{}
	cur := ""
	for _, l := range strings.Split(t, "\n") {
		if m := reHead.FindStringSubmatch(l); m != nil {
			cur = strings.TrimSpace(m[1])
			out[cur] = nil // a later block for the same key replaces an earlier one (the model corrected itself)
			continue
		}
		if m := reRange.FindStringSubmatch(l); m != nil && cur != "" {
			from, _ := strconv.Atoi(m[1])
			to := from
			if m[2] != "" {
				to, _ = strconv.Atoi(m[2])
			}
			out[cur] = append(out[cur], &levels.Line{From: from, To: to, Indent: max(0, len(m[3])-1) / 2, Text: strings.TrimSpace(m[4])})
		}
	}
	return out
}

func key(f *Fn) string { return f.File + " :: " + f.Name }

// pick is a function's block: by its full key, or by its bare name when the model wrote only that and no other
// function of the chunk has the name (then the function counts as missing, and goes to the retry).
func pick(ans map[string][]*levels.Line, f *Fn, unique bool) []*levels.Line {
	if ls, ok := ans[key(f)]; ok {
		return ls
	}
	if !unique {
		return nil
	}
	if ls, ok := ans[f.Name]; ok {
		return ls
	}
	return nil
}

// rewrite writes level `to` from level `from` for every function of a chunk.
func (b *Builder) rewrite(fns []*Fn, from, to int, ratio float64, minimum, maxLen int) {
	type job struct {
		f    *Fn
		want int
	}
	var jobs []job
	for _, f := range fns {
		lower := f.Levels[from]
		want := max(minimum, int(math.Floor(float64(len(lower))*ratio+0.5)))
		if len(lower) <= want {
			f.Levels[to] = copyUp(lower)
			continue
		}
		jobs = append(jobs, job{f, want})
	}
	if len(jobs) == 0 {
		return
	}
	rules := strings.SplitN(b.Prompts.Rewrite, "\n", 2)
	rule := ""
	if len(rules) == 2 {
		rule = strings.NewReplacer("{MAXLEN}", strconv.Itoa(maxLen), "{WANT}", "the given number of", "{NAME}", "the function", "{FILE}", "its file").Replace(rules[1])
	}
	promptFor := func(js []job, extra string) string {
		var parts []string
		for _, j := range js {
			var num []string
			for i, l := range j.f.Levels[from] {
				num = append(num, fmt.Sprintf("%3d  %s%s", i, strings.Repeat("  ", l.Indent), l.Text))
			}
			parts = append(parts, fmt.Sprintf("## %s — about %d lines\n%s", key(j.f), j.want, strings.Join(num, "\n")))
		}
		return b.Prompts.Style + "\n\nBelow is pseudocode of several functions, one numbered line each. Rewrite EACH function one level higher, in about the number of lines given. Each new line covers a run of consecutive lines below (\"from\"..\"to\", inclusive), and together the new lines cover every line once, in order.\n" +
			rule + "\n\n" + strings.Join(parts, "\n\n") + extra +
			"\n\nAnswer in plain text, no code fences. For each function: a line \"### <the header after ## , before —>\", then its lines, each \"[from-to] \" + two spaces per indent level + text."
	}
	problems := func(f *Fn, ls []*levels.Line) []string {
		if len(ls) == 0 {
			return []string{"answer is not a non-empty array"}
		}
		lower := f.Levels[from]
		for _, l := range ls {
			if l.From < 0 || l.To >= len(lower) || l.To < l.From {
				return []string{fmt.Sprintf("line \"%s\" covers %d..%d, outside 0..%d", l.Text, l.From, l.To, len(lower)-1)}
			}
		}
		return append(engine.Check(ls, lower), engine.LineRules(ls, lower, maxLen)...)
	}
	names := map[string]int{}
	for _, f := range fns {
		names[f.Name]++
	}
	first := blocks(b.ask(promptFor(jobs, ""), hasBlocks))
	var bad []job
	var why [][]string
	var prev [][]*levels.Line
	for _, j := range jobs {
		ls := pick(first, j.f, names[j.f.Name] == 1)
		if p := problems(j.f, ls); len(p) > 0 {
			bad, why, prev = append(bad, j), append(why, p), append(prev, ls)
			continue
		}
		j.f.Levels[to] = finish(ls, j.f.Levels[from])
	}
	if len(bad) == 0 {
		return
	}
	var extra []string
	for i, j := range bad {
		var was []string
		for _, l := range prev[i] {
			was = append(was, fmt.Sprintf("[%d-%d] %s%s", l.From, l.To, strings.Repeat("  ", l.Indent), l.Text))
		}
		p := why[i]
		if len(p) > 6 {
			p = p[:6]
		}
		extra = append(extra, fmt.Sprintf("### %s\nyour answer:\n%s\nproblems:\n- %s", key(j.f), strings.Join(was, "\n"), strings.Join(p, "\n- ")))
	}
	var js []job
	for _, j := range bad {
		js = append(js, j)
	}
	second := blocks(b.ask(promptFor(js, "\n\nYour answers for these functions were rejected:\n"+strings.Join(extra, "\n\n")+"\nAnswer again with the whole corrected lines of each: keep what was right, fix only these."), hasBlocks))
	for i, j := range bad {
		ls, p := pick(second, j.f, names[j.f.Name] == 1), []string(nil)
		if p = problems(j.f, ls); len(p) >= len(why[i]) {
			ls, p = prev[i], why[i]
		}
		if len(ls) == 0 || len(engine.Check(ls, j.f.Levels[from])) > 0 || hasRangeError(ls, len(j.f.Levels[from])) {
			// no answer keeps the structure: the level below stands in
			j.f.Levels[to] = copyUp(j.f.Levels[from])
			// the engine's fallback names: the text view notes "this level shows the level below"
			j.f.Fallbacks = append(j.f.Fallbacks, fmt.Sprintf("head P%d: %s", from, p[0]))
			continue
		}
		j.f.Levels[to] = finish(ls, j.f.Levels[from])
		for _, x := range p {
			j.f.Problems = append(j.f.Problems, fmt.Sprintf("level %d: %s", to, x))
		}
	}
}

func hasRangeError(ls []*levels.Line, n int) bool {
	for _, l := range ls {
		if l.From < 0 || l.To >= n || l.To < l.From {
			return true
		}
	}
	return false
}

// finish gives each line its code range and the indent of the shallowest line it covers, as the engine does.
func finish(ls, lower []*levels.Line) []*levels.Line {
	var out []*levels.Line
	for _, l := range ls {
		c := *l
		c.S, c.E = math.MaxInt, 0
		c.Indent = math.MaxInt
		for i := l.From; i <= l.To; i++ {
			c.S, c.E = min(c.S, lower[i].S), max(c.E, lower[i].E)
			c.Indent = min(c.Indent, lower[i].Indent)
		}
		c.Text = reTick.ReplaceAllString(l.Text, "")
		out = append(out, &c)
	}
	return out
}

// copyUp is a level that repeats the level below, one line each.
func copyUp(lower []*levels.Line) []*levels.Line {
	var out []*levels.Line
	for i, l := range lower {
		c := *l
		c.From, c.To = i, i
		out = append(out, &c)
	}
	return out
}
