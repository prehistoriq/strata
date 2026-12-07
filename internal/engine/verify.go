package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// reEcho is the label the prompt puts before a line ("3. L2 [38-71] "), when an answer copies it into the text.
var reEcho = regexp.MustCompile(`^(?:\d+\.\s*)?L[123]\s*\[\d+-\d+\]\s*`)

// verified is one line the check found false: its number in the prompt, why, and the corrected text.
type verified struct {
	Line int    `json:"line"`
	Why  string `json:"why"`
	Text string `json:"text"`
}

// verify asks the model to read every line it wrote on this side, at all three levels, against the code under
// it, and takes the smallest correction for each line it finds false: other arguments than the code passes, a
// thing shown inside what the code has beside it, a condition on the wrong branch, a value the code does not
// have. A line copied from the other side is left alone, and so is one kept from an earlier build that checked
// it; one kept from a build before the check is read. The repairs run after, so a correction still holds to the
// rules on names and calls.
//
// With only, it reads just those lines: the ones a repair or the alignment edited after the first read. Their
// corrections pass PlainWords again, since no repair runs after them.
func (r *run) verify(S *side, lv [3][]*Line, only map[*Line]bool) fixes {
	if only != nil && len(only) == 0 {
		return nil
	}
	var lines []*Line
	var levelOf []int
	var shown []string
	lo, hi := 0, 0
	for k, ls := range lv {
		for _, l := range ls {
			if l.Fixed || l.S < 1 || strings.TrimSpace(l.Text) == "" {
				continue
			}
			if only != nil && !only[l] || only == nil && l.Frozen && l.Checked {
				continue
			}
			lines = append(lines, l)
			levelOf = append(levelOf, k)
			shown = append(shown, fmt.Sprintf("%d. L%d [%d-%d] %s%s", len(lines), k+1, l.S, l.E, strings.Repeat("  ", l.Indent), l.Text))
			if lo == 0 || l.S < lo {
				lo = l.S
			}
			hi = max(hi, l.E)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	ok := false
	defer func() {
		for _, l := range lines {
			l.Checked = ok
		}
	}()
	var code []string
	for n := lo; n <= hi && n <= len(S.lines); n++ {
		code = append(code, fmt.Sprintf("%d: %s", n, S.lines[n-1]))
	}
	head := strings.NewReplacer("{NAME}", r.name, "{FILE}", S.file).Replace(r.Prompts.Verify)
	prompt := head + "\n\nThe code:\n" + strings.Join(code, "\n") + "\n\nThe summary lines (level, the code lines under it, the text):\n" + strings.Join(shown, "\n")
	h := sha256.Sum256([]byte(prompt))
	key := r.sideKey(S, "verify", hex.EncodeToString(h[:]))

	var found []verified
	if v, ok := r.Cache.Get(key); ok && json.Unmarshal(v, &found) == nil {
		r.stats.Cached++
	} else {
		ans, err := r.ask(prompt)
		if err != nil {
			r.log("verify %s: %v", S.tag, err)
			return nil
		}
		raw, ok := FirstJSON(ans, '[', ']')
		if !ok {
			r.log("verify %s: no JSON in the answer", S.tag)
			return nil
		}
		b, _ := json.Marshal(raw)
		if json.Unmarshal(b, &found) != nil {
			r.log("verify %s: the answer is not a list of lines", S.tag)
			return nil
		}
		r.Cache.Put(key, found)
	}
	ok = true
	out := fixes{}
	for _, f := range found {
		if f.Line < 1 || f.Line > len(lines) {
			continue
		}
		l := lines[f.Line-1]
		t := strings.TrimSpace(reEcho.ReplaceAllString(strings.TrimSpace(f.Text), ""))
		if t == "" || t == l.Text || len([]rune(t)) > len([]rune(l.Text))+40 {
			continue
		}
		if only != nil {
			t = PlainWords(t, S.ctx)
		}
		r.log("verify %s [%d-%d]: %q -> %q (%s)", S.tag, l.S, l.E, l.Text, t, f.Why)
		out[fixKey{levelOf[f.Line-1], l.Text}] = t
		l.Text = t
	}
	return out
}

// fixKey is a line the check corrected: its level and the text it had.
type fixKey struct {
	level int
	text  string
}

// fixes is what the check corrected on one side, the old text to the new.
type fixes map[fixKey]string

// copyFixes gives a line head copied from base the correction the check made to that base line: the check skips
// a copy, and the code under both is the same, so the copy is false where the base line was.
func copyFixes(f fixes, lv [3][]*Line) {
	for k, ls := range lv {
		for _, l := range ls {
			if t, ok := f[fixKey{k, l.Text}]; ok && l.Fixed {
				l.Text = t
			}
		}
	}
}

// textsOf is each line's text, to see later which ones changed.
func textsOf(lv [3][]*Line) map[*Line]string {
	out := map[*Line]string{}
	for _, ls := range lv {
		for _, l := range ls {
			out[l] = l.Text
		}
	}
	return out
}

// editedSince is the lines whose text is not what it was.
func editedSince(was map[*Line]string, lv [3][]*Line) map[*Line]bool {
	out := map[*Line]bool{}
	for _, ls := range lv {
		for _, l := range ls {
			if t, ok := was[l]; !ok || t != l.Text {
				out[l] = true
			}
		}
	}
	return out
}
