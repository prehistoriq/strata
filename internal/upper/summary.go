package upper

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/prehistoriq/strata/internal/diff"
	"github.com/prehistoriq/strata/internal/levels"
)

var reTicked = regexp.MustCompile("`([^`]+)`")

// Summary is the text above level 1 written in one call: a short text over the whole change, where every sentence
// keeps the level-1 entries, diff lines or author sources it rests on. The citations are data: the text view does
// not print them.
type Summary struct {
	Intro    *SumLine      `json:"intro,omitempty"`
	Sections []*SumSection `json:"sections"`
	Fns      []*SumLine    `json:"fns,omitempty"`      // one line per changed function (Fn set): what changed, and why when the authors say
	Problems []string      `json:"problems,omitempty"` // checks the final answer still fails
	LeftOut  []string      `json:"leftOut,omitempty"`  // files whose diff did not fit in the room left ("(cut)": partly read)
	NoLevels []string      `json:"noLevels,omitempty"` // functions (ids) whose level 1 did not fit in the prompt
	Locks    []string      `json:"locks,omitempty"`    // changed lock files, which the summary never reads
}

// SumSection is one part of the summary: a theme (with a heading), the review points or the other changes.
type SumSection struct {
	raw     string     // the heading as the model wrote it, with its citations
	Kind    string     `json:"kind"` // theme, review, other
	Heading string     `json:"heading"`
	Cites   []Cite     `json:"cites,omitempty"`
	Lines   []*SumLine `json:"lines"`
}

// SumLine is one paragraph, Before/Now line or bullet of the summary.
type SumLine struct {
	raw   string // the line as the model wrote it, with its citations, without its bullet or label
	Kind  string `json:"kind"`         // text, before, now, item
	Fn    string `json:"fn,omitempty"` // the function a line of the Functions section is about (F3)
	Text  string `json:"text"`
	Cites []Cite `json:"cites,omitempty"`
}

// Cite is what one sentence rests on: a level-1 entry of a function (Fn, Entry: the index into the function's
// level-1 entries), a range of head lines of a file, or an author source.
type Cite struct {
	Fn     string `json:"fn,omitempty"`
	Entry  *int   `json:"entry,omitempty"`
	Path   string `json:"path,omitempty"`
	Start  int    `json:"start,omitempty"`
	End    int    `json:"end,omitempty"`
	Source string `json:"source,omitempty"`
}

// sumEntry is one numbered level-1 entry in the summary's prompt.
type sumEntry struct {
	text string // the entry as the prompt shows it
	code string // the code under it, both sides
}

var (
	// a bracket that may hold citations: [F3#2], [F3#2,4], [F1#1, F2#3], [path:12-30], [Makefile:3], [S2], mixed
	reBracket   = regexp.MustCompile(`\[((?:[^\[\]\n]|\[[^\[\]\n]*\])+)\](\()?`)
	reTokF      = regexp.MustCompile(`^F(\d+)#(\d+)(?:-(\d+))?$`)
	reTokN      = regexp.MustCompile(`^#?(\d+)(?:-(\d+))?$`)
	reTokS      = regexp.MustCompile(`^S\d+$`)
	reCiteish   = regexp.MustCompile(`F\d+#|\bS\d+\b|[./][^\s\]]*:\d|(?:^|[\s,\[])[A-Z][\w.-]*:\d`)
	reSumItem   = regexp.MustCompile(`^\d+\. `)
	reThousands = regexp.MustCompile(`^\d{1,3}(?:,\d{3})+(?:\.\d+)?$`)
	reBeforeNow = regexp.MustCompile(`^\*{0,2}(Before|Now)\*{0,2}:\*{0,2}`)
	reSumDigits = regexp.MustCompile(`\d+(?:[_,]\d+)*(?:\.\d+)?`)
	reSpaces    = regexp.MustCompile(`\s+`)
	// a citation used as a word, which reads broken once the citation is removed: "as the authors warn in [S2].",
	// "Per [S2], …", "as [S2] says", "(see [F1#2])", "([S2])"; \x01 marks where a citation stood
	reDangling = regexp.MustCompile(`(?i)(?:(?:(?:^|[\s(])(?:per|see|as|according to)|(?:warns?|warned|says?|said|notes?|noted|explains?|explained|states?|stated|writes?|wrote|written|describes?|described|mentions?|mentioned)\s+in)\s*(?:\x01\s*)+(?:[.,;:)]|$|(?:says|notes|explains|warns|writes|puts it)\b))|\(\s*(?:\x01\s*)+\)`)
	reSpacePct = regexp.MustCompile(`\s+([.,;:!?])`)
)

// fnBlock is one function's level-1 entries in the prompt: in full, and short (only the entries that changed).
type fnBlock struct {
	id, full, short string
	changed         []string
}

// summaryBlocks numbers the level-1 entries of every function: F<i> is funcs[i-1], #k its k-th entry (both from 1).
func summaryBlocks(funcs []*levels.Data) ([]fnBlock, map[string]*sumEntry) {
	entries := map[string]*sumEntry{}
	var out []fnBlock
	// a deleted and a new function with the same body in one file are one rename: the new
	// one says so, and neither one's entries need a citation
	renamedFrom, inRename := map[*levels.Data]string{}, map[*levels.Data]bool{}
	for _, n := range funcs {
		if n.Status != "new" {
			continue
		}
		for _, o := range funcs {
			if o.Status == "deleted" && !inRename[o] && o.File == n.File && body(o.Base) != "" && body(o.Base) == body(n.Head) {
				renamedFrom[n], inRename[o], inRename[n] = o.Fn, true, true
				break
			}
		}
	}
	for i, d := range funcs {
		var b, short strings.Builder
		var changed []string
		F := "F" + strconv.Itoa(i+1)
		status := d.Status
		if status == "" {
			status = "changed"
		}
		if old := renamedFrom[d]; old != "" {
			status = "renamed from " + old + ", same body"
		} else if inRename[d] {
			status = "deleted: renamed, same body"
		}
		fmt.Fprintf(&b, "%s %s (%s, %s)\n", F, d.Fn, d.File, status)
		fmt.Fprintf(&short, "%s %s (%s, %s)\n", F, d.Fn, d.File, status)
		base, head := d.Base, d.Head
		if base == nil {
			base = levels.Empty()
		}
		if head == nil {
			head = levels.Empty()
		}
		for k, e := range diff.Diff(base.Levels[1], head.Levels[1], false, d.Below(), diff.CorrFrom(d)) {
			var bt, ht, code []string
			for _, l := range e.BsOr() {
				bt = append(bt, l.Text)
				code = append(code, codeUnder(base, l))
			}
			for _, l := range e.HsOr() {
				ht = append(ht, l.Text)
				code = append(code, codeUnder(head, l))
			}
			op := e.Op
			mark := map[diff.Op]string{diff.Changed: "~", diff.New: "+", diff.Removed: "-", diff.Same: " ", diff.Regroup: "="}[op]
			if mark == "" {
				mark = "•"
			}
			switch d.Status {
			case "new":
				op, mark = diff.New, "+"
			case "deleted":
				op, mark = diff.Removed, "-"
			}
			txt := strings.Join(ht, " / ")
			if len(ht) == 0 {
				txt = strings.Join(bt, " / ")
			}
			if len(bt) > 0 && len(ht) > 0 && op != diff.Same && op != diff.Regroup && strings.Join(bt, "") != strings.Join(ht, "") {
				txt = "was: " + strings.Join(bt, " / ") + "  ->  now: " + strings.Join(ht, " / ")
			}
			key := fmt.Sprintf("%s#%d", F, k+1)
			entries[key] = &sumEntry{text: txt, code: strings.Join(code, "\n")}
			if op != diff.Same && op != diff.Regroup && !inRename[d] {
				changed = append(changed, key)
			}
			fmt.Fprintf(&b, "  #%d [%s] %s\n", k+1, mark, txt)
			if op != diff.Same && op != diff.Regroup {
				fmt.Fprintf(&short, "  #%d [%s] %s\n", k+1, mark, txt)
			}
		}
		b.WriteString("\n")
		short.WriteString("\n")
		out = append(out, fnBlock{id: F, full: b.String(), short: short.String(), changed: changed})
	}
	return out, entries
}

// fitInput makes level 1 and the authors' words fit in budget bytes, leaving room for the diff: first each function
// lists only its changed entries, then the authors' words are cut, then the last functions are left out (named in
// leftOut, and their entries need no citation). The numbers F<i>#k stay as they are.
func fitInput(blocks []fnBlock, sources string, budget int) (level1, src string, changed, leftOut []string) {
	join := func(short bool, n int) string {
		var b strings.Builder
		for _, bl := range blocks[:n] {
			if short {
				b.WriteString(bl.short)
			} else {
				b.WriteString(bl.full)
			}
		}
		return b.String()
	}
	n := len(blocks)
	level1, src = join(false, n), sources
	const note = "(Unchanged entries are left out of this list; their numbers stay.)\n\n"
	if len(level1)+len(src) > budget {
		level1 = note + join(true, n)
	}
	if len(level1)+len(src) > budget && len(src) > budget/4 {
		cutAt := budget / 4
		for cutAt > 0 && !utf8.RuneStart(src[cutAt]) {
			cutAt-- // never cut a letter in two
		}
		src = src[:cutAt] + "\n(the authors' words are cut here)"
	}
	for n > 0 && len(level1)+len(src) > budget {
		n--
		level1 = note + join(true, n)
	}
	for _, bl := range blocks[:n] {
		changed = append(changed, bl.changed...)
	}
	for _, bl := range blocks[n:] {
		leftOut = append(leftOut, bl.id)
	}
	return level1, src, changed, leftOut
}

func codeUnder(s *levels.Side, l *levels.Line) string {
	if s == nil || l.S < 1 || l.E < l.S || l.S > len(s.Code) {
		return ""
	}
	return strings.Join(s.Code[l.S-1:min(l.E, len(s.Code))], "\n")
}

// parseBracket reads the inside of one bracket as citations. ok is false when any part of it is not a citation
// the tool can read (a backwards or huge range, an F number without its function, plain text); bad names that part.
func parseBracket(in string) (cites []Cite, ok bool, bad string) {
	// en and em dashes for a range, and "F1 #2" for "F1#2", are the same citations
	in = reFnSpace.ReplaceAllString(strings.NewReplacer("–", "-", "—", "-").Replace(in), "F$1#")
	// a part between commas may be a path with spaces ([docs/My File.md:3-5]); other parts split on spaces too
	var toks []string
	for _, part := range strings.FieldsFunc(in, func(r rune) bool { return r == ',' || r == ';' }) {
		part = strings.TrimSpace(part)
		if m := reTokPathSp.FindStringSubmatch(part); m != nil && strings.Contains(m[1], " ") && looksLikePath(m[1]) && !allCiteTokens(strings.Fields(part)) {
			toks = append(toks, part)
			continue
		}
		toks = append(toks, strings.Fields(part)...)
	}
	if len(toks) == 0 {
		return nil, false, in
	}
	span := func(a, z string) (int, int, bool) {
		x, _ := strconv.Atoi(a)
		y := x
		if z != "" {
			y, _ = strconv.Atoi(z)
		}
		return x, y, x >= 1 && y >= x && y-x <= MaxCiteLines
	}
	fn, path := "", ""
	entries := func(a, z string) bool {
		x, y, good := span(a, z)
		if !good || y-x >= MaxCiteEntries {
			return false
		}
		for k := x; k <= y; k++ {
			n := k - 1
			cites = append(cites, Cite{Fn: fn, Entry: &n})
		}
		return true
	}
	for _, t := range toks {
		switch m := reTokF.FindStringSubmatch(t); {
		case m != nil:
			fn, path = "F"+m[1], ""
			if !entries(m[2], m[3]) {
				return nil, false, t
			}
		case fn != "" && reTokN.MatchString(t):
			n := reTokN.FindStringSubmatch(t)
			if !entries(n[1], n[2]) {
				return nil, false, t
			}
		case path != "" && reTokN.MatchString(t): // [file:12-30,40-44]
			n := reTokN.FindStringSubmatch(t)
			x, y, good := span(n[1], n[2])
			if !good {
				return nil, false, t
			}
			cites = append(cites, Cite{Path: path, Start: x, End: y})
		case reTokFile.MatchString(t): // a whole file: [db/m.sql]
			fn, path = "", ""
			cites = append(cites, Cite{Path: t})
		case reTokS.MatchString(t):
			fn, path = "", ""
			cites = append(cites, Cite{Source: t})
		case reTokPathSp.MatchString(t) && looksLikePath(reTokPathSp.FindStringSubmatch(t)[1]):
			p := reTokPathSp.FindStringSubmatch(t)
			fn, path = "", p[1]
			x, y, good := span(p[2], p[3])
			if !good {
				return nil, false, t
			}
			cites = append(cites, Cite{Path: p[1], Start: x, End: y})
		default:
			return nil, false, t
		}
	}
	return cites, true, ""
}

var (
	// a path token that may hold spaces, up to its ":<line>" range
	reTokPathSp = regexp.MustCompile(`^(\S(?:.*?\S)?):(\d+)(?:-(\d+))?$`)
	// what a line starts with before its sentences: a bullet, a number, a Before/Now label
	reLinePrefix = regexp.MustCompile(`^(?:[-*] |\d+\. )?(?:\*{0,2}(?:Before|Now)\*{0,2}:\*{0,2}\s*)?`)
)

// splitPrefix cuts a line's bullet or Before/Now label off its sentences.
func splitPrefix(t string) (string, string) {
	p := reLinePrefix.FindString(t)
	return p, t[len(p):]
}

// splitSentences cuts a paragraph into sentences: after ".", "!" or "?" and the citations that follow it, where the
// next sentence starts with a capital letter, a digit, code or a quote. Code and citations are never cut.
func splitSentences(s string) []string {
	m := []byte(maskTicks(s))
	spans, _, _ := citeBrackets(s)
	for _, sp := range spans {
		for i := sp[0]; i < sp[1]; i++ {
			m[i] = 1
		}
	}
	var out []string
	start := 0
	for i := 0; i < len(m); i++ {
		if m[i] != '.' && m[i] != '!' && m[i] != '?' {
			continue
		}
		j := i + 1
		for j < len(m) && (m[j] == ' ' || m[j] == 1) {
			j++
		}
		if j == i+1 || j >= len(m) {
			continue
		}
		c := m[j]
		if w := strings.ToLower(lastWord(s[start : i+1])); w == "e.g." || w == "i.e." || w == "vs." || w == "etc." || w == "cf." {
			continue // an abbreviation does not end a sentence
		}
		if c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == 0 || c == '"' || strings.HasPrefix(s[j:], "“") {
			end := j
			for end > i+1 && m[end-1] == ' ' {
				end--
			}
			out = append(out, strings.TrimSpace(s[start:end]))
			start = j
			i = j - 1
		}
	}
	if rest := strings.TrimSpace(s[start:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

// carryCites gives each sentence of a paragraph that has no citation of its own the citations of the next cited
// sentence after it: a paragraph may end with the sources of all its sentences. A sentence after the paragraph's
// last citation keeps none.
func carryCites(sens []string) []string {
	out := make([]string, len(sens))
	carry := ""
	for i := len(sens) - 1; i >= 0; i-- {
		spans, _, _ := citeBrackets(sens[i])
		if len(spans) > 0 {
			var b strings.Builder
			for _, sp := range spans {
				b.WriteString(sens[i][sp[0]:sp[1]])
			}
			carry = b.String()
			out[i] = sens[i]
			continue
		}
		out[i] = sens[i]
		if carry != "" {
			out[i] = sens[i] + " " + carry
		}
	}
	return out
}

// lastWord is the last space-separated word of s.
func lastWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return strings.TrimLeft(f[len(f)-1], "([\"“'")
}

// sentenceLines is an answer as the checks read it: each heading on its own, and each sentence of a paragraph on its
// own, without the line's bullet, number or Before/Now label.
func sentenceLines(text string) []string {
	var out []string
	for _, raw := range strings.Split(stripFences(text), "\n") {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if isHeading(s) {
			out = append(out, s)
			continue
		}
		_, rest := splitPrefix(s) // a bullet or a number ("10.") is not part of a sentence
		out = append(out, carryCites(splitSentences(rest))...)
	}
	return out
}

var (
	reFnSpace = regexp.MustCompile(`F(\d+)\s+#`)
	// a file cited whole: a path with a "/" or a file extension, no line range
	reTokFile = regexp.MustCompile(`^(?:[\w.@+\-]+/)*[\w@+\-][\w.@+\-]*\.[A-Za-z]\w*$|^[\w.@+\-]+(?:/[\w.@+\-]+)+$`)
)

// allCiteTokens reports whether every word of a part reads as a citation on its own ([F1#2 src/a.ts:3-5]), so the
// part is several citations and not one path with spaces.
func allCiteTokens(words []string) bool {
	for i, w := range words {
		p := reTokPathSp.FindStringSubmatch(w)
		if !(reTokF.MatchString(w) || reTokS.MatchString(w) || p != nil && looksLikePath(p[1]) || i > 0 && reTokN.MatchString(w)) {
			return false
		}
	}
	return true
}

// looksLikePath tells a file from a host or a slice in prose ([localhost:8080], [0:3]): a path holds a "." or a
// "/", or starts with a capital letter (Makefile, Dockerfile).
func looksLikePath(p string) bool {
	return strings.ContainsAny(p, "./") || p != "" && p[0] >= 'A' && p[0] <= 'Z'
}

// maskTicks hides code spans, so a bracket inside code (`a[0]`) is never read as a citation.
func maskTicks(s string) string {
	return reTicked.ReplaceAllStringFunc(s, func(m string) string { return strings.Repeat("\x00", len(m)) })
}

// citeBrackets finds the brackets of a line that are citations (start, end offsets) and those that look like
// citations but cannot be read; a Markdown link [text](url) is neither.
func citeBrackets(line string) (spans [][2]int, cites []Cite, bad []string) {
	masked := maskTicks(line)
	for _, m := range reBracket.FindAllStringSubmatchIndex(masked, -1) {
		if m[4] >= 0 {
			continue // a link
		}
		in := line[m[2]:m[3]]
		c, ok, part := parseBracket(in)
		switch {
		case ok:
			spans = append(spans, [2]int{m[0], m[1]})
			cites = append(cites, c...)
		case reCiteish.MatchString(in):
			bad = append(bad, fmt.Sprintf("[%s] (at %q)", in, part))
		}
	}
	return spans, cites, bad
}

// citeMarked is the line with each citation replaced by \x01, for finding a citation used as a word.
func citeMarked(line string) string {
	spans, _, _ := citeBrackets(line)
	for i := len(spans) - 1; i >= 0; i-- {
		line = line[:spans[i][0]] + "\x01" + line[spans[i][1]:]
	}
	return reTicked.ReplaceAllString(line, "code")
}

// citesOf reads the citations of one line.
func citesOf(line string) []Cite {
	_, c, _ := citeBrackets(line)
	return c
}

// stripCites removes the citations and tidies the spaces they leave.
func stripCites(s string) string {
	spans, _, _ := citeBrackets(s)
	// a bracket that looks like a citation but cannot be read is reported by the checks; it is not shown either
	masked := maskTicks(s)
	for _, m := range reBracket.FindAllStringSubmatchIndex(masked, -1) {
		if m[4] < 0 && reCiteish.MatchString(s[m[2]:m[3]]) {
			if _, ok, _ := parseBracket(s[m[2]:m[3]]); !ok {
				spans = append(spans, [2]int{m[0], m[1]})
			}
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	for i := len(spans) - 1; i >= 0; i-- {
		s = s[:spans[i][0]] + s[spans[i][1]:]
	}
	return strings.TrimSpace(tidy(s))
}

// tidyProse closes the gaps in prose: double spaces, a space before a full stop, and brackets a removed citation
// left empty ("x ([F1#2])." reads "x.").
func tidyProse(s string) string {
	s = reEmptyParen.ReplaceAllString(s, "")
	return reSpacePct.ReplaceAllString(reSpaces.ReplaceAllString(s, " "), "$1")
}

var reEmptyParen = regexp.MustCompile(`\s*\(\s*\)`)

// tidy closes the gaps removed citations leave (double spaces, a space before a full stop), outside code spans only:
// code keeps its own spacing.
func tidy(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range reTicked.FindAllStringIndex(s, -1) {
		b.WriteString(tidyProse(s[last:m[0]]))
		b.WriteString(s[m[0]:m[1]])
		last = m[1]
	}
	b.WriteString(tidyProse(s[last:]))
	return b.String()
}

// isHeading reports whether a line of the answer starts a section: a Markdown heading, or a line that is bold as a
// whole ("**Review points**"). A bold "**Before:** … **x**" line is a Before line, not a heading.
func isHeading(s string) bool {
	if strings.HasPrefix(s, "#") {
		return true
	}
	t := strings.TrimSpace(stripCites(s))
	if reBeforeNow.MatchString(t) || reBeforeNow.MatchString(strings.ReplaceAll(t, "**", "")) {
		return false // a Before/Now label in any bold form ("**Before:**", "**Before**:", "**Now**")
	}
	if l := strings.ToLower(strings.Trim(t, "*: ")); l == "before" || l == "now" {
		return false
	}
	t = strings.TrimRight(t, ": ")
	return strings.HasPrefix(t, "**") && strings.HasSuffix(t, "**") && strings.Count(t, "**") == 2
}

// markText takes the Markdown marks off a heading or label: leading "#"s and a pair of "**" around the text (or
// its start, as in "**In short:** …"); text that ends in "#" ("C#") keeps it.
func markText(s string) string {
	s = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s), "#"))
	if strings.HasPrefix(s, "**") {
		s = strings.TrimPrefix(s, "**")
		if i := strings.Index(s, "**"); i >= 0 {
			s = s[:i] + s[i+2:]
		}
	}
	return strings.TrimSpace(s)
}

// ParseSummary reads the model's Markdown into the summary's parts.
func ParseSummary(text string) *Summary {
	out := &Summary{Sections: []*SumSection{}}
	var cur *SumSection
	pending := "" // a Before/Now label alone on its line names the line after it, and lends it its citations
	var pendingCites []Cite
	pendingRaw := ""
	inFns := false // under "## Functions": each bullet is one function's line
	for _, raw := range strings.Split(stripFences(text), "\n") {
		s := strings.TrimSpace(raw)
		if s == "" || s == "---" {
			continue
		}
		plain := markText(stripCites(s))
		low := strings.ToLower(plain)
		cites := citesOf(s)
		switch {
		case strings.HasPrefix(low, "in short:"):
			r := markText(s)
			r = markText(r[strings.Index(strings.ToLower(r), "in short:")+len("in short:"):])
			out.Intro = &SumLine{raw: r, Kind: "text", Text: markText(plain[len("in short:"):]), Cites: cites}
			continue
		case isHeading(s):
			kind := "theme"
			switch {
			case strings.HasPrefix(low, "review points"):
				kind = "review"
			case strings.HasPrefix(low, "other changes"):
				kind = "other"
			}
			if strings.HasPrefix(s, "# ") && !strings.HasPrefix(s, "## ") && kind == "theme" && cur == nil && len(out.Sections) == 0 && out.Intro == nil {
				continue // a title line
			}
			inFns = strings.TrimRight(low, ": ") == "functions"
			if inFns {
				cur = nil
				continue
			}
			cur = &SumSection{raw: strings.TrimRight(markText(s), ":"), Kind: kind, Heading: strings.TrimRight(plain, ":"), Cites: cites, Lines: []*SumLine{}}
			out.Sections = append(out.Sections, cur)
			continue
		}
		if inFns {
			if l := fnLine(s); l != nil {
				out.Fns = append(out.Fns, l)
			}
			continue
		}
		if cur == nil {
			cur = &SumSection{Kind: "theme", Lines: []*SumLine{}}
			out.Sections = append(out.Sections, cur)
		}
		_, r := splitPrefix(s)
		l := &SumLine{raw: r, Kind: "text", Cites: cites}
		body := stripCites(s)
		switch {
		case strings.HasPrefix(body, "- ") || strings.HasPrefix(body, "* "):
			l.Kind, body = "item", strings.TrimSpace(body[2:])
		case reSumItem.MatchString(body):
			l.Kind, body = "item", strings.TrimSpace(body[strings.Index(body, " ")+1:])
		}
		// the label only loses its bold marks ("**Before:**", "**Now**:"): code in the line keeps its "**" (`src/**/*.ts`)
		if m := reBeforeNow.FindStringSubmatch(body); m != nil {
			l.Kind, body = strings.ToLower(m[1]), strings.TrimSpace(body[len(m[0]):])
		}
		if (l.Kind == "before" || l.Kind == "now") && strings.TrimSpace(body) == "" {
			pending, pendingCites = l.Kind, cites
			pendingRaw = strings.TrimSpace(reBeforeNow.ReplaceAllString(strings.TrimSpace(r), ""))
			continue
		}
		if pending != "" && l.Kind == "text" {
			l.Kind = pending
			if pendingRaw != "" {
				l.raw += " " + pendingRaw
				l.Cites = append(l.Cites, pendingCites...)
			}
		}
		pending, pendingCites, pendingRaw = "", nil, ""
		l.Text = body
		cur.Lines = append(cur.Lines, l)
	}
	return out
}

// reFnLine is the start of a Functions bullet: "- F3: …", "- **F3** — …", "- `F3` (name): …"
var reFnLine = regexp.MustCompile("^[-*]\\s+[*`]{0,2}(F\\d+)[*`]{0,2}(?:\\s*\\([^)]*\\)|\\s+`[^`]*`)?\\s*(?:[:\u2014\u2013-]\\s*)?")

// fnLine reads one bullet of the Functions section; a line that names no function is not one.
func fnLine(s string) *SumLine {
	m := reFnLine.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	r := strings.TrimSpace(s[len(m[0]):])
	if r == "" {
		return nil
	}
	return &SumLine{raw: r, Kind: "item", Fn: m[1], Text: stripCites(r), Cites: citesOf(r)}
}

// dropFacts takes out of a parsed summary each sentence that states a name, number or quote the code does not hold
// (or cites nothing), and each section whose heading does, with its lines; a section left without lines goes too.
// It returns the problems that say what went.
func dropFacts(sum *Summary, chk *sumCheck) []string {
	var dropped []string
	keep := func(l *SumLine) bool {
		sens := splitSentences(l.raw)
		withCites := carryCites(sens)
		var good []string
		for i, sen := range sens {
			if chk.badFacts(withCites[i]) {
				dropped = append(dropped, "dropped: "+cut(stripCites(sen), 120))
				continue
			}
			good = append(good, sen)
		}
		if len(good) == 0 {
			return false
		}
		if len(good) < len(sens) {
			l.raw = strings.Join(good, " ")
			l.Text, l.Cites = stripCites(l.raw), citesOf(l.raw)
		}
		return true
	}
	if sum.Intro != nil && !keep(sum.Intro) {
		sum.Intro = nil
	}
	secs := []*SumSection{}
	for _, sec := range sum.Sections {
		if sec.raw != "" && chk.badFacts(sec.raw) {
			dropped = append(dropped, "dropped with its section: "+cut(sec.Heading, 120))
			continue
		}
		var lines []*SumLine
		for _, l := range sec.Lines {
			if keep(l) {
				lines = append(lines, l)
			}
		}
		if len(lines) > 0 {
			sec.Lines = lines
			secs = append(secs, sec)
		}
	}
	sum.Sections = secs
	var fns []*SumLine
	for _, l := range sum.Fns {
		// a sentence about level 1 or the diff goes, and a word that still claims nothing else is there leaves its
		// sentence (a kept sentence takes the citations it shared with the next one, so none is left without its proof)
		sens := splitSentences(l.raw)
		withCites := carryCites(sens)
		var good, own []string
		for i, sen := range sens {
			if reMeta.MatchString(maskTicks(stripCites(sen))) {
				dropped = append(dropped, "dropped (talks of its inputs): "+cut(stripCites(sen), 120))
				continue
			}
			good, own = append(good, unclaim(withCites[i])), append(own, unclaim(sen))
		}
		if len(good) == 0 {
			continue
		}
		if len(good) == len(sens) {
			good = own // nothing went: each sentence keeps the citations it was written with
		}
		if strings.Join(good, " ") != strings.Join(sens, " ") {
			l.raw = strings.Join(good, " ")
			l.Text, l.Cites = stripCites(l.raw), citesOf(l.raw)
		}
		if keep(l) {
			fns = append(fns, l)
		}
	}
	sum.Fns = fns
	return dropped
}

// markdown writes a parsed summary back as the model's Markdown, citations and all, for checking what is kept.
func (s *Summary) markdown() string {
	var b strings.Builder
	if s.Intro != nil {
		b.WriteString("In short: " + s.Intro.raw + "\n\n")
	}
	for _, sec := range s.Sections {
		if sec.raw != "" {
			b.WriteString("## " + sec.raw + "\n\n")
		}
		for _, l := range sec.Lines {
			b.WriteString(map[string]string{"before": "Before: ", "now": "Now: ", "item": "- "}[l.Kind] + l.raw + "\n")
		}
		b.WriteString("\n")
	}
	if len(s.Fns) > 0 {
		b.WriteString("## Functions\n\n")
		for _, l := range s.Fns {
			b.WriteString("- " + l.Fn + ": " + l.raw + "\n")
		}
	}
	return b.String()
}

// sumCheck finds the problems of one answer.
type sumCheck struct {
	entries map[string]*sumEntry
	changed []string
	diff    string
	files   map[string]bool
	sources string
	file    FileFunc
	srcIDs  map[string]bool // the authors' sources (S1, S2, …); nil when unknown
	textFns []string        // functions whose only change may be a comment (F3): they need a Functions line too
	fnNames string          // the built functions' names as level 1 shows them (Store.save), one per line
	code    string          // the diff's code lines (+, - and context), without git's headers (hashes, modes, @@)
	nums    map[string]bool // the numbers that stand alone in the code lines and the sources
}

// numbersIn lists the numbers that stand alone in a text: not part of a name or a hash ("v2", "9c4711e"); a full
// stop after a number ends the sentence ("is now 300.") and a decimal stays one number ("1.5").
func numbersIn(t string) []string { return numbersOf(t, false) }

// codeNumbers is numbersIn for code, where a number may carry its unit: 30s, 512Mi, 16px, 300ms give 30, 512, 16 and
// 300, so a summary may write "30 seconds".
func codeNumbers(t string) []string { return numbersOf(t, true) }

func numbersOf(t string, units bool) []string {
	var out []string
	for _, m := range reSumDigits.FindAllStringIndex(t, -1) {
		before, after := byte(' '), byte(' ')
		if m[0] > 0 {
			before = t[m[0]-1]
		}
		if m[1] < len(t) {
			after = t[m[1]]
		}
		word := func(c byte) bool {
			return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		}
		letter := after >= 'a' && after <= 'z' || after >= 'A' && after <= 'Z'
		if word(before) || before == '.' || before == '#' || (word(after) && !(units && letter)) {
			continue
		}
		if after == '.' && m[1]+1 < len(t) && word(t[m[1]+1]) {
			if units {
				// a version in code: 20.x holds 20; 20.11.1 holds 20.11 and 20
				v := t[m[0]:m[1]]
				out = append(out, v)
				if i := strings.Index(v, "."); i > 0 {
					out = append(out, v[:i])
				}
			}
			continue // 1.2.3
		}
		if units && strings.Contains(t[m[0]:m[1]], ".") {
			out = append(out, t[m[0]:m[0]+strings.Index(t[m[0]:m[1]], ".")]) // 16.2 in code: Postgres 16
		}
		// one number with its separators taken out: 150_000 (code) and 150,000 (prose) are both 150000; a comma that
		// does not group thousands (f(1,2)) separates numbers
		n := strings.ReplaceAll(t[m[0]:m[1]], "_", "")
		if strings.Contains(n, ",") && !reThousands.MatchString(n) {
			out = append(out, strings.Split(n, ",")...)
			continue
		}
		out = append(out, strings.ReplaceAll(n, ",", ""))
	}
	return out
}

// quotesIn lists the quotes of a sentence of 12 or more characters, pairing quote marks from left to right (open,
// close, open, close), so the text between two short quotes ("draft" … "open") is never read as a quote.
func quotesIn(s string) []string {
	var out []string
	open := -1
	for i, r := range s {
		switch {
		case open < 0 && (r == '"' || r == '“'):
			open = i + len(string(r))
		case open >= 0 && (r == '"' || r == '”'):
			if q := s[open:i]; len([]rune(q)) >= 12 {
				out = append(out, q)
			}
			open = -1
		}
	}
	return out
}

// codeLines is a unified diff without its headers: the lines a reader of the code sees.
func codeLines(d string) string {
	var b strings.Builder
	inHunk := false // "--- " and "+++ " are file headers only before a file's first hunk: inside one, "--- x" is a
	// removed "-- x" (an SQL or Lua comment)
	for _, l := range strings.Split(d, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			inHunk = false
		case strings.HasPrefix(l, "@@"):
			inHunk = true
		case !inHunk:
		case strings.HasPrefix(l, "+"), strings.HasPrefix(l, "-"), strings.HasPrefix(l, " "):
			b.WriteString(l[1:])
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func newSumCheck(entries map[string]*sumEntry, changed []string, patch, sources string, file FileFunc) *sumCheck {
	c := &sumCheck{entries: entries, changed: changed, diff: patch, files: diffFiles(patch), sources: sources, file: file, code: codeLines(patch), nums: map[string]bool{}}
	for _, n := range append(codeNumbers(c.code), numbersIn(sources)...) {
		c.nums[n] = true
	}
	return c
}

// headLines is the number of lines of a file at the head, or 0 when it cannot be read.
func (c *sumCheck) headLines(path string) int {
	if c.file == nil {
		return 0
	}
	return len(c.file(path, true))
}

func (c *sumCheck) hunk(path string, s, e int) string {
	if c.file == nil {
		return ""
	}
	l := c.file(path, true)
	if l == nil || s < 1 || e < s || s > len(l) {
		return ""
	}
	return strings.Join(l[max(0, s-3):min(len(l), e+2)], "\n")
}

func (c *sumCheck) problems(text string) []string {
	var out []string
	for _, p := range c.check(text, true) {
		out = append(out, p.msg)
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// weight counts an answer's problems for choosing between two answers: each uncited changed entry counts once, so
// an answer that leaves many entries uncited does not win over one with a single other problem.
func (c *sumCheck) weight(text string) int {
	n := 0
	for _, p := range c.check(text, true) {
		n += max(p.n, 1)
	}
	return n
}

// shapeProblems are the problems of a whole answer's shape: it has an "In short" sentence and at least one section
// (an empty answer or a refusal is not a summary).
func shapeProblems(text string) []string {
	var out []string
	if stripFences(text) != text {
		out = append(out, "the answer has a fenced code block: write code in backticks inside a sentence instead")
	}
	if in := ParseSummary(text).Intro; in == nil || in.Text == "" {
		out = append(out, "the answer has no \"In short:\" sentence at the start of a line")
	}
	if !hasTheme(text) {
		out = append(out, "the answer has no theme section: write 2 to 6 sections under \"## \" headings that state an effect")
	}
	return out
}

// hasTheme reports whether an answer has a theme section under a heading: without one it is no summary at all.
func hasTheme(text string) bool { return ParseSummary(text).hasTheme() }

// hasTheme reports whether a summary has a theme section under a heading.
func (s *Summary) hasTheme() bool {
	for _, sec := range s.Sections {
		if sec.Kind == "theme" && sec.Heading != "" {
			return true
		}
	}
	return false
}

// stripFences takes fenced code blocks (``` … ```) out of an answer: their lines are code, never headings or
// sentences. An unclosed fence runs to the end.
func stripFences(text string) string {
	if !strings.Contains(text, "```") {
		return text
	}
	var out []string
	in := false
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			in = !in
			continue
		}
		if !in {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// sumProblem is one problem of an answer; fact marks a sentence that states something the code does not hold (a name,
// number or quote not in the code or the authors' words, a citation of nothing), which is dropped when it stays.
type sumProblem struct {
	msg  string
	fact bool
	n    int // the entries an uncited-entries problem names
}

// badFacts reports whether one line of an answer states something the code does not hold.
// reTagName is an element written as its tag alone: <time>, </time>, <Ago />.
var reTagName = regexp.MustCompile(`^</?([A-Za-z][\w.]*)\s*/?>$`)

func (c *sumCheck) badFacts(line string) bool {
	for _, p := range c.check(line, false) {
		if p.fact {
			return true
		}
	}
	return false
}

// check finds the problems of an answer; coverage also asks that every changed entry is cited.
func (c *sumCheck) check(text string, coverage bool) []sumProblem {
	var out []sumProblem
	add := func(fact bool, f string, a ...any) {
		out = append(out, sumProblem{msg: fmt.Sprintf(f, a...), fact: fact})
	}
	seen := map[string]bool{}
	for _, s := range sentenceLines(text) {
		if s == "---" {
			continue
		}
		body := stripCites(s)
		heading := isHeading(s)
		_, cites, bad := citeBrackets(s)
		for _, b := range bad {
			add(false, "the citation %s cannot be read: write [F3#2], [F3#2,4], [F1#1, F2#3], [path/to/file:12-30] or [S2], each range from low to high, at most %d entries or %d lines", b, MaxCiteEntries, MaxCiteLines)
		}
		under := ""
		for _, ct := range cites {
			switch {
			case ct.Fn != "":
				key := fmt.Sprintf("%s#%d", ct.Fn, *ct.Entry+1)
				e := c.entries[key]
				if e == nil {
					add(true, "%s is cited but does not exist (line: %s…)", key, cut(body, 60))
					continue
				}
				seen[key] = true
				under += e.code + "\n" + e.text + "\n"
			case ct.Source != "":
				if c.srcIDs != nil && !c.srcIDs[ct.Source] {
					add(true, "%s is cited but there is no such source (line: %s…)", ct.Source, cut(body, 60))
				}
			case ct.Path != "":
				ct.Path = resolvePath(c.files, ct.Path)
				if ct.Start == 0 { // the whole file
					ct.Start, ct.End = 1, max(1, c.headLines(ct.Path))
				}
				if l := c.headLines(ct.Path); l > 0 && ct.Start > l {
					add(true, "[%s:%d-%d] starts past the file's end (line %d)", ct.Path, ct.Start, ct.End, l)
				}
				if !c.files[ct.Path] {
					add(true, "[%s:%d-%d] cites a file the diff does not change", ct.Path, ct.Start, ct.End)
				}
				under += c.hunk(ct.Path, ct.Start, ct.End) + "\n"
			}
		}
		if m := reDangling.FindString(citeMarked(s)); m != "" {
			add(false, "%q reads broken once its brackets are removed (%q): the citations are not shown, so the sentence must not use them as words", cut(body, 60), strings.TrimSpace(strings.ReplaceAll(m, "\x01", "[…]")))
		}
		if !heading && len(strings.Fields(body)) >= 6 && len(cites) == 0 {
			add(false, "no citation: %q — end it with the level-1 entries, diff lines or sources it rests on", cut(body, 70))
		}
		for _, m := range reTicked.FindAllStringSubmatch(body, -1) {
			t := strings.TrimSuffix(strings.TrimSpace(m[1]), "()")
			if len(t) < 2 {
				continue
			}
			in := func(t string) bool {
				return strings.Contains(c.diff, t) || strings.Contains(c.sources, t) || strings.Contains(under, t) || strings.Contains(c.fnNames, t)
			}
			// `<time>` names the element <time className=…> opens: its tag is in the code
			if tag := reTagName.FindStringSubmatch(t); tag != nil {
				t = "<" + tag[1]
				if in(t+" ") || in(t+">") || in(t+"/") || in(t+"\n") {
					continue
				}
			}
			if !in(t) {
				add(true, "`%s` is not in the code", m[1])
			}
		}
		// an unreadable citation is reported above; its line numbers are not prose
		prose := reBracket.ReplaceAllStringFunc(strings.ReplaceAll(maskTicks(body), "\x00", " "), func(m string) string {
			if reCiteish.MatchString(m) {
				return " "
			}
			return m
		})
		var cited map[string]bool
		for _, n := range numbersIn(prose) {
			if len(n) == 1 || c.nums[n] {
				continue
			}
			if cited == nil {
				cited = map[string]bool{}
				for _, x := range codeNumbers(under) {
					cited[x] = true
				}
			}
			if !cited[n] {
				add(true, "the number %s is in neither the code nor the authors' words", n)
			}
		}
		// quotes in prose only: a quote mark inside code (`"Hi"`) would pair with one in the text
		for _, q := range quotesIn(strings.ReplaceAll(maskTicks(body), "\x00", "")) {
			if !QuoteOK(q, c.sources) && !QuoteOK(q, c.code) {
				add(true, "the quote %q is not word for word in the sources or the code", cut(q, 50))
			}
		}
	}
	var miss []string
	for _, k := range c.changed {
		if !coverage {
			break
		}
		if !seen[k] {
			miss = append(miss, k)
		}
	}
	if coverage {
		out = append(out, c.fnProblems(text)...)
	}
	if len(miss) > 0 {
		n := len(miss)
		more := ""
		if len(miss) > 40 {
			miss, more = miss[:40], " …"
		}
		add(false, "these changed level-1 entries are cited nowhere: %s%s — cite them in a section or list them under Other changes", strings.Join(miss, ", "), more)
		out[len(out)-1].n = n
	}
	return out
}

// reOverclaim is a word that claims nothing else is there ("creates only doFetch", "returns config.mint directly"):
// a Functions line sits over the function's rows, and a reader takes it as checked, but no check can prove a
// "nothing else". "Only if" and "only when" state a condition and pass.
var (
	reOverclaim = regexp.MustCompile(`(?i)\b(only|directly|just|solely|merely|simply|entirely|exclusively)\b`)
	reOnlyIf    = regexp.MustCompile(`(?i)^only\s+(if|when|while|after|before|once|until|unless)\b|^(?i:not)\s+only$`)
)

// overclaim is the first word of a Functions line that claims nothing else is there, or "".
func overclaim(text string) string {
	if at := overclaimAt(text); at != nil {
		return maskTicks(text)[at[0]:at[1]]
	}
	return ""
}

// overclaimAt is where overclaim's word stands in text, or nil: unclaim takes out that word and no other ("only
// if" earlier in the sentence is a condition, and stays).
func overclaimAt(text string) []int {
	t := maskTicks(text)
	for _, m := range reOverclaim.FindAllStringIndex(t, -1) {
		w := t[m[0]:m[1]]
		rest := t[m[0]:]
		before := strings.Fields(t[:m[0]])
		prev := ""
		if len(before) > 0 {
			prev = before[len(before)-1]
		}
		if reOnlyIf.MatchString(rest) || reOnlyIf.MatchString(prev+" "+w) {
			continue
		}
		return m
	}
	return nil
}

// unclaim takes each overclaiming word out of a sentence ("Only the comment changed." reads "The comment
// changed."): what is left says less, and still holds, where dropping the sentence would leave the one after it
// pointing at nothing ("It now begins: …").
func unclaim(sen string) string {
	for at := overclaimAt(sen); at != nil; at = overclaimAt(sen) {
		w := maskTicks(sen)[at[0]:at[1]]
		head, tail := strings.TrimRight(sen[:at[0]], " "), strings.TrimLeft(sen[at[1]:], " ")
		if strings.TrimSpace(head) == "" && tail != "" && unicode.IsUpper([]rune(w)[0]) {
			r := []rune(tail)
			r[0] = unicode.ToUpper(r[0])
			tail = string(r)
		}
		switch {
		case head == "":
			sen = tail
		case tail == "" || strings.ContainsAny(tail[:1], ".,;:!?)"):
			sen = head + tail
		default:
			sen = head + " " + tail
		}
	}
	return sen
}

// reMeta is a sentence about the summary's inputs rather than the code ("Level 1 also lists aria-pressed, which
// the diff does not show"): the reader never sees level 1 by that name, and such a sentence argues with the rows
// under it.
var reMeta = regexp.MustCompile(`(?i)\blevel[ -]?(1|one|2|two|3|three)\b|\bthe diff\b`)

// reReason is a line that gives a reason: under Functions, only the authors' words may.
var reReason = regexp.MustCompile(`(?i)\b(because|so that|in order to|to avoid|to prevent|to fix|to stop|to ensure|to make sure)\b`)

// fnProblems checks the Functions section: one line for every function with a changed level-1 entry, none for a
// function that does not exist, and a reason only with the source that states it.
func (c *sumCheck) fnProblems(text string) []sumProblem {
	var out []sumProblem
	need, order := map[string]bool{}, []string{}
	for _, k := range c.changed {
		f := k[:strings.Index(k, "#")]
		if !need[f] {
			need[f] = true
			order = append(order, f)
		}
	}
	for _, f := range c.textFns {
		if !need[f] {
			need[f] = true
			order = append(order, f)
		}
	}
	have := map[string]bool{}
	for _, l := range ParseSummary(text).Fns {
		if !need[l.Fn] && !c.isFn(l.Fn) {
			out = append(out, sumProblem{msg: fmt.Sprintf("the Functions line for %s names no function of level 1", l.Fn)})
		}
		have[l.Fn] = true
		if w := overclaim(l.Text); w != "" {
			out = append(out, sumProblem{msg: fmt.Sprintf("the Functions line for %s says %q, which claims nothing else is there; say what the code does and leave out what it does not (line: %s…)", l.Fn, w, cut(l.Text, 60))})
		}
		if reMeta.MatchString(maskTicks(l.Text)) {
			out = append(out, sumProblem{msg: fmt.Sprintf("the Functions line for %s talks of level 1 or the diff; say what the code does, in the function's own terms (line: %s…)", l.Fn, cut(l.Text, 60))})
		}
		if n := len(splitSentences(l.raw)); n > 2 {
			out = append(out, sumProblem{msg: fmt.Sprintf("the Functions line for %s has %d sentences; keep it to one or two, the changes a reader should look for first (line: %s…)", l.Fn, n, cut(l.Text, 60))})
		}
		if reReason.MatchString(l.Text) && !slices.ContainsFunc(l.Cites, func(ct Cite) bool { return ct.Source != "" }) {
			out = append(out, sumProblem{msg: fmt.Sprintf("the Functions line for %s gives a reason without the source that states it: quote the authors' words with [S#], or say only what changed (line: %s…)", l.Fn, cut(l.Text, 60))})
		}
	}
	var miss []string
	for _, f := range order {
		if !have[f] {
			miss = append(miss, f)
		}
	}
	if len(miss) > 0 {
		out = append(out, sumProblem{msg: "these changed functions have no line under \"## Functions\": " + firstNames(miss, 40), n: len(miss)})
	}
	return out
}

// isFn reports whether a function id (F3) has entries in the prompt.
func (c *sumCheck) isFn(f string) bool {
	for k := range c.entries {
		if strings.HasPrefix(k, f+"#") {
			return true
		}
	}
	return false
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// resolvePath turns a cited path that is the end of exactly one changed file's path ("export.ts",
// "commands/export.ts") into that file's path.
func resolvePath(files map[string]bool, p string) string {
	if files[p] {
		return p
	}
	if q := strings.TrimPrefix(strings.TrimPrefix(p, "b/"), "a/"); q != p && files[q] {
		return q // copied from the diff's "+++ b/" line
	}
	found := ""
	for f := range files {
		if strings.HasSuffix(f, "/"+p) {
			if found != "" {
				return p
			}
			found = f
		}
	}
	if found == "" {
		return p
	}
	return found
}

// diffFiles is the set of head paths a unified diff changes: every file in it, also a pure rename, a binary file or
// an empty new file, which have no "+++ b/" line.
func diffFiles(d string) map[string]bool {
	m := map[string]bool{}
	for _, f := range splitFiles(d) {
		m[diffName(f)] = true
	}
	return m
}

// splitFiles cuts a unified diff into one part per file, each starting at its "diff --git" line.
func splitFiles(patch string) []string {
	var files []string
	for i := 0; i < len(patch); {
		j := strings.Index(patch[i+1:], "\ndiff --git ")
		if j < 0 {
			files = append(files, patch[i:])
			break
		}
		files = append(files, patch[i:i+1+j+1])
		i = i + 1 + j + 1
	}
	return files
}

// firstNames joins the first n names and counts the rest ("a, b and 18 more").
func firstNames(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:n], ", ") + fmt.Sprintf(" and %d more", len(names)-n)
}

// fitPatch keeps the whole files of a unified diff that fit in max bytes, in diff order, so one large file (a
// generated spec, a snapshot) never pushes out the files after it. What room is left goes to the first file that
// did not fit, cut at a hunk boundary and named "(cut)"; the other files that did not fit are named.
func fitPatch(patch string, max int) (string, []string) {
	if len(patch) <= max {
		return patch, nil
	}
	files := splitFiles(patch)
	keep := make([]string, len(files))
	used := 0
	// source files get the room first, generated output (a bundle, a snapshot, vendored code) after them; the
	// diff keeps its order
	for _, gen := range []bool{false, true} {
		for i, f := range files {
			if generatedPath(diffName(f)) == gen && used+len(f) <= max {
				keep[i] = f
				used += len(f)
			}
		}
	}
	cutAt := -1
	if room := max - used; room >= min(2000, max/2) {
		// the room left goes to the first source file left out, or to a generated one when no source file is
		first := -1
		for i, f := range files {
			if keep[i] == "" && (first < 0 || generatedPath(diffName(files[first])) && !generatedPath(diffName(f))) {
				first = i
			}
		}
		for i, f := range files {
			if keep[i] != "" || i != first {
				continue
			}
			c := strings.LastIndex(f[:room], "\n@@")
			if c <= 0 || !strings.Contains(f[:c], "\n@@") {
				c = strings.LastIndex(f[:room], "\n")
			}
			if c > 0 {
				keep[i], cutAt = f[:c+1], i
			}
			break
		}
	}
	var b strings.Builder
	var left []string
	for i, f := range files {
		b.WriteString(keep[i])
		switch {
		case i == cutAt:
			left = append(left, diffName(f)+" (cut)")
		case keep[i] == "":
			left = append(left, diffName(f))
		}
	}
	return b.String(), left
}

// generatedPath tells generated or vendored output by its path: build folders, snapshots, minified files.
func generatedPath(p string) bool {
	p = "/" + p
	for _, s := range []string{"/dist/", "/build/", "/out/", "/vendor/", "/__snapshots__/", "/generated/", "/node_modules/"} {
		if strings.Contains(p, s) {
			return true
		}
	}
	return strings.HasSuffix(p, ".min.js") || strings.HasSuffix(p, ".min.css") || strings.HasSuffix(p, ".snap") || strings.HasSuffix(p, ".map")
}

// diffName is the path one file's diff changes (the old path for a deleted file).
func diffName(f string) string {
	for _, l := range strings.Split(f, "\n") {
		if strings.HasPrefix(l, "+++ b/") {
			return strings.TrimRight(strings.TrimPrefix(l, "+++ b/"), "\t")
		}
		if strings.HasPrefix(l, "--- a/") && strings.Contains(f, "+++ /dev/null") {
			return strings.TrimRight(strings.TrimPrefix(l, "--- a/"), "\t")
		}
	}
	for _, l := range strings.Split(f, "\n") {
		if strings.HasPrefix(l, "rename to ") {
			return strings.TrimPrefix(l, "rename to ")
		}
	}
	h := strings.SplitN(f, "\n", 2)[0]
	if k := strings.LastIndex(h, " b/"); k >= 0 {
		return h[k+3:]
	}
	return h
}

// MaxCiteLines and MaxCiteEntries bound one range of a citation ([path:1-5000], [F1#1-50]); the prompt names them.
const (
	MaxCiteLines   = 5000
	MaxCiteEntries = 50
)

// MaxSummaryPrompt is the budget of the whole summary prompt in bytes (well inside the model's context, with room for
// the retry, which adds the first answer); MinSummaryDiff the least room the diff keeps.
const (
	MaxSummaryPrompt = 400_000
	MinSummaryDiff   = 20_000
)

// sourcesText is the authors' words as the prompt shows them.
func sourcesText(sources []Source) string {
	var srcs []string
	for _, s := range sources {
		srcs = append(srcs, s.ID+" "+s.Name+":\n"+s.Text)
	}
	if len(srcs) == 0 {
		return "(none)"
	}
	return strings.Join(srcs, "\n\n")
}

// MaxSummaryDiff caps the diff the summary reads, in bytes.
const MaxSummaryDiff = 150_000

// summaryData is a summary build's data before its call: the functions' ids, the sources, the PR's title.
func (b *Builder) summaryData(funcs []*levels.Data, title string, sources []Source) *Data {
	out := &Data{Version: Version, Kind: KindSummary, Prompts: b.Prompts.Upper, Sources: sources, PR: []Quote{}, Fns: []*Fn{}}
	if title != "" {
		out.PR = append(out.PR, Quote{Src: "PR title", Text: title})
	}
	for i, d := range funcs {
		out.Fns = append(out.Fns, &Fn{ID: "F" + strconv.Itoa(i+1), File: d.File, Fn: d.Fn, Status: d.Status})
	}
	return out
}

// NotAsked is a summary build whose summary was never asked for, with the reason in its misses ("model: not
// asked, …", "diff: …").
func (b *Builder) NotAsked(funcs []*levels.Data, title string, sources []Source, why string) *Data {
	out := b.summaryData(funcs, title, sources)
	out.Misses = []string{why}
	return out
}

// BuildSummary writes the summary above level 1 in one call over the numbered level-1 entries, the diff and the
// authors' sources. The answer is checked (citations exist, names and numbers are in the code, quotes are word for
// word, every changed entry is cited); a failing answer goes back once with its problems, and the one with fewer
// problems is kept.
//
// funcs are the build's functions in output order (F1 is funcs[0]); patch is the unified diff of the change.
func (b *Builder) BuildSummary(funcs []*levels.Data, title, patch string, sources []Source) *Data {
	out := b.summaryData(funcs, title, sources)
	blocks, entries := summaryBlocks(funcs)
	// one budget for the whole prompt: level 1 and the authors' words first fit in MaxSummaryPrompt less the diff's
	// least room, then the diff gets the rest, up to MaxSummaryDiff
	level1, sourceText, changed, noLevels := fitInput(blocks, sourcesText(sources), MaxSummaryPrompt-MinSummaryDiff-len(b.Prompts.Summary))
	room := min(MaxSummaryDiff, max(MinSummaryDiff, MaxSummaryPrompt-len(b.Prompts.Summary)-len(level1)-len(sourceText)))
	read, leftOut := fitPatch(patch, room)
	if len(leftOut) > 0 {
		b.log("summary: the diff is over its %d bytes; left out: %s", room, strings.Join(leftOut, ", "))
		read += "\n(The diff of these changed files did not fit and is left out: " + firstNames(leftOut, 20) + ". Do not describe them beyond what level 1 shows.)\n"
	}
	prompt := fill(b.Prompts.Summary, "{SOURCES}", sourceText, "{LEVEL1}", level1, "{DIFF}", read,
		"{MAXLINES}", strconv.Itoa(MaxCiteLines), "{MAXENTRIES}", strconv.Itoa(MaxCiteEntries))
	chk := newSumCheck(entries, changed, patch, sourceText, b.File)
	for _, d := range funcs {
		chk.fnNames += d.Fn + "\n"
	}
	chk.srcIDs = map[string]bool{}
	for _, s := range sources {
		chk.srcIDs[s.ID] = true
	}
	// a function with an added comment or a changed doc comment needs a line, even when its code did not change
	built := map[string]bool{}
	for _, bl := range blocks {
		built[bl.id] = !slices.Contains(noLevels, bl.id)
	}
	for i, d := range funcs {
		F := "F" + strconv.Itoa(i+1)
		if built[F] && slices.ContainsFunc(sources, func(s Source) bool { return s.Fn == d.File+"\x00"+d.Fn }) {
			chk.textFns = append(chk.textFns, F)
		}
	}
	text, ok := b.askText("summary", prompt, &out.Stats)
	if !ok {
		b.log("summary: the model call failed: %s", text)
		out.Misses = []string{"model: " + text}
		if b.DiffError != "" {
			out.Misses = append(out.Misses, "diff: "+b.DiffError)
		}
		return out
	}
	p1 := append(chk.problems(text), shapeProblems(text)...)
	final, retryFailed, retry := text, "", ""
	if len(p1) > 0 {
		b.log("summary: %d problems, asking again", len(p1))
		retry = prompt + "\n\nYour answer:\n" + text + "\n\nIt has these problems; answer again with the whole corrected text:\n- " + strings.Join(p1[:min(len(p1), 40)], "\n- ")
		t2, ok := b.askText("summary", retry, &out.Stats)
		switch {
		case !ok:
			b.log("summary: the retry failed: %s", t2)
			retryFailed = "model: the retry failed: " + t2
		default:
			// an answer with a theme section beats one without (a summary beats a refusal either way round); then the
			// fewer shape problems; then the fewer other problems
			h1, h2 := hasTheme(text), hasTheme(t2)
			s1, s2 := len(shapeProblems(text)), len(shapeProblems(t2))
			if h2 && !h1 || h2 == h1 && (s2 < s1 || s2 == s1 && chk.weight(t2) <= chk.weight(text)) {
				final = t2
			}
		}
	}
	out.Misses = p1
	// no summary is kept when no answer was one (a refusal, an empty answer), or when the checks dropped every theme
	// of the kept one: the build says why, and the cache forgets both answers, so building again asks again
	noSummary := func(why string) *Data {
		b.log("summary: %s", why)
		b.forget("summary", prompt)
		if retry != "" {
			b.forget("summary", retry)
		}
		out.Summary = nil
		out.Misses = append(out.Misses, "model: "+why)
		if retryFailed != "" {
			out.Misses = append(out.Misses, retryFailed)
		}
		if b.DiffError != "" {
			out.Misses = append(out.Misses, "diff: "+b.DiffError)
		}
		return out
	}
	if !hasTheme(final) {
		return noSummary("no answer was a summary")
	}
	// the answer is parsed once; a sentence that still states a name, number or quote the code does not hold is
	// dropped from it, and a heading that does takes its section, so the reader never
	// sees it as checked
	out.Summary = ParseSummary(final)
	dropped := dropFacts(out.Summary, chk)
	if !out.Summary.hasTheme() {
		return noSummary("the checks dropped every theme of the answer")
	}
	if len(dropped) > 0 {
		b.log("summary: %d sentences dropped: they name code or numbers the change does not hold", len(dropped))
	}
	// the problems are those of the text that is kept (an entry only a dropped sentence cited is now uncited),
	// then each dropped sentence, a failed retry and a diff that could not be read
	kept := out.Summary.markdown()
	left := append(append(chk.problems(kept), shapeProblems(kept)...), dropped...)
	if retryFailed != "" {
		left = append(left, retryFailed)
	}
	if b.DiffError != "" {
		left = append(left, "diff: "+b.DiffError+"; the summary read level 1 only")
	}
	out.Summary.LeftOut, out.Summary.NoLevels = leftOut, noLevels
	out.Summary.Locks = b.Locks
	resolve := func(cs []Cite) {
		for i := range cs {
			cs[i].Path = resolvePath(chk.files, cs[i].Path)
		}
	}
	if out.Summary.Intro != nil {
		resolve(out.Summary.Intro.Cites)
	}
	for _, sec := range out.Summary.Sections {
		resolve(sec.Cites)
		for _, l := range sec.Lines {
			resolve(l.Cites)
		}
	}
	for _, l := range out.Summary.Fns {
		resolve(l.Cites)
	}
	out.Summary.Problems = left
	if out.Summary.Intro != nil {
		out.Intro = out.Summary.Intro.Text
	}
	return out
}

// askText asks for a free-text answer, through the cache; on a failed call it returns the error text and false.
func (b *Builder) askText(kind, prompt string, st *levels.Stats) (string, bool) {
	a, err := b.cachedAsk(kind, prompt, st)
	if err != nil {
		return err.Error(), false
	}
	return a, true
}
