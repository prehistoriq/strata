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

// reNotPlace is a line that opens with where it is not ("not in keeps:", "outside the loop:").
var reNotPlace = regexp.MustCompile(`(?i)^\s*(?:not\s+(?:in|inside|under|within)|outside(?:\s+of)?)\b[^:]*:`)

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
func (r *run) verify(S *side, lv [3][]*Line, only map[*Line]bool) {
	if only != nil && len(only) == 0 {
		return
	}
	lines, shown, lo, hi := verifyLines(lv, only)
	if len(lines) == 0 {
		return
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
	if len(shown) > len(lines) {
		prompt += "\n\nA line with · for a number only shows what the numbered lines under it sit in: leave it."
	}
	h := sha256.Sum256([]byte(prompt))
	key := r.sideKey(S, "verify", hex.EncodeToString(h[:]))

	var found []verified
	if v, ok := r.Cache.Get(key); ok && json.Unmarshal(v, &found) == nil {
		r.stats.Cached++
	} else {
		ans, err := r.ask(prompt)
		if err != nil {
			r.log("verify %s: %v", S.tag, err)
			return
		}
		raw, ok := FirstJSON(ans, '[', ']')
		if !ok {
			r.log("verify %s: no JSON in the answer", S.tag)
			return
		}
		b, _ := json.Marshal(raw)
		if json.Unmarshal(b, &found) != nil {
			r.log("verify %s: the answer is not a list of lines", S.tag)
			return
		}
		r.Cache.Put(key, found)
	}
	ok = true
	for _, f := range found {
		if f.Line < 1 || f.Line > len(lines) {
			continue
		}
		l := lines[f.Line-1]
		t := strings.TrimSpace(reEcho.ReplaceAllString(strings.TrimSpace(f.Text), ""))
		if t == "" || t == l.Text || len([]rune(t)) > len([]rune(l.Text))+40 {
			continue
		}
		// a place said as where a line is not ("not in keeps: …") reads as a condition the code does not have
		if reNotPlace.MatchString(t) && !reNotPlace.MatchString(l.Text) {
			r.log("verify %s [%d-%d]: kept %q, not %q (a place said as where it is not)", S.tag, l.S, l.E, l.Text, t)
			continue
		}
		if only != nil {
			t = PlainWords(t, S.ctx)
		}
		r.log("verify %s [%d-%d]: %q -> %q (%s)", S.tag, l.S, l.E, l.Text, t, f.Why)
		l.Text = t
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

// verifyLines lists the lines verify reads, numbered for the answer, and the code range under them. With only,
// each line it reads comes after the lines it sits in at its level, shown with · and no number, so an indented
// line does not seem to sit in whatever line was listed before it (ForYou, PR 291: a <Link> in a waiting <li>
// read as inside the done list's <button>).
func verifyLines(lv [3][]*Line, only map[*Line]bool) (lines []*Line, shown []string, lo, hi int) {
	for k, ls := range lv {
		var stack []*Line
		put := map[*Line]bool{}
		for _, l := range ls {
			for len(stack) > 0 && stack[len(stack)-1].Indent >= l.Indent {
				stack = stack[:len(stack)-1]
			}
			read := !(l.Fixed || l.S < 1 || strings.TrimSpace(l.Text) == "") &&
				!(only != nil && !only[l] || only == nil && l.Frozen && l.Checked)
			if read {
				if only != nil {
					for _, a := range stack {
						if !put[a] {
							put[a] = true
							shown = append(shown, fmt.Sprintf("·. L%d [%d-%d] %s%s", k+1, a.S, a.E, strings.Repeat("  ", a.Indent), a.Text))
						}
					}
				}
				put[l] = true
				lines = append(lines, l)
				shown = append(shown, fmt.Sprintf("%d. L%d [%d-%d] %s%s", len(lines), k+1, l.S, l.E, strings.Repeat("  ", l.Indent), l.Text))
				if lo == 0 || l.S < lo {
					lo = l.S
				}
				hi = max(hi, l.E)
			}
			stack = append(stack, l)
		}
	}
	return
}
