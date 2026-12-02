package upper

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/prehistoriq/strata/internal/js"
	"github.com/prehistoriq/strata/internal/levels"
	"github.com/prehistoriq/strata/internal/model"
	"github.com/prehistoriq/strata/prompts"
)

// Builder builds the summary above level 1.
type Builder struct {
	Model     model.Asker
	Cache     *model.Cache
	Prompts   *prompts.Set
	Log       func(string)
	File      FileFunc // reads a whole file at base or head, to check a citation past a hunk
	Locks     []string // changed lock files, which the summary's diff leaves out and its footer names
	DiffError string   // why the change's diff could not be read for the summary, when it could not
}

// FileFunc reads a whole file at head (true) or base (false); nil when git cannot show it.
type FileFunc func(path string, head bool) []string

func (b *Builder) log(format string, a ...any) {
	if b.Log != nil {
		b.Log(fmt.Sprintf(format, a...))
	}
}

// cachedAsk asks the model through the cache; a failed call is not cached.
func (b *Builder) cachedAsk(kind, prompt string, st *levels.Stats) (string, error) {
	key := b.askKey(kind, prompt)
	var ans string
	if v, ok := b.Cache.Get(key); ok && json.Unmarshal(v, &ans) == nil && ans != "" { // "" marks a forgotten answer
		st.Cached++
		return ans, nil
	}
	a, cost, err := b.Model.Ask(prompt)
	st.Calls++
	st.Cost += cost
	if err != nil {
		return "", err
	}
	b.Cache.Put(key, a)
	return a, nil
}

// askKey is the cache key of one prompt above level 1.
func (b *Builder) askKey(kind, prompt string) string {
	return model.KeyFor(b.Model, Version, kind, prompt)
}

// forget makes the cache ask a prompt again next time (an answer that is not a summary at all).
func (b *Builder) forget(kind, prompt string) {
	b.Cache.Put(b.askKey(kind, prompt), "")
}

func fill(t string, kv ...string) string {
	r := strings.NewReplacer(kv...)
	return r.Replace(t)
}

// body is a function's code without its first line (which holds its name), for finding renames.
func body(s *levels.Side) string {
	if s == nil || s.E <= s.S || s.E > len(s.Code) {
		return ""
	}
	var out []string
	for _, l := range s.Code[s.S:s.E] {
		out = append(out, strings.TrimSpace(l))
	}
	return strings.Join(out, "\n")
}

var reEllipsisSplit = regexp.MustCompile(`\s*(?:…|\.\.\.)\s*`)

// normQuote is text for comparing quotes with sources: one line, single spaces, no markdown emphasis or comment marks.
func normQuote(t string) string {
	t = strings.NewReplacer("`", "", "**", "", "“", `"`, "”", `"`, "’", "'", "\n", " ").Replace(t)
	return strings.ToLower(js.Norm(t))
}

// QuoteOK reports whether every part of a quote (parts joined by "…") is word for word in the source.
func QuoteOK(q, source string) bool {
	src := normQuote(source)
	n := 0
	for _, part := range reEllipsisSplit.Split(q, -1) {
		p := normQuote(part)
		if p == "" {
			continue
		}
		if len(strings.Fields(p)) < 2 && n == 0 && len(p) < 8 {
			return false // a word or two is not a statement
		}
		if !strings.Contains(src, p) {
			return false
		}
		n++
	}
	return n > 0
}
