// Package gitx runs git: reading files and diffs, and writing objects and refs.
package gitx

import (
	"bytes"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/prehistoriq/strata/internal/levels"
)

// Repo is a git repository.
type Repo struct{ Dir string }

// Run runs git with args and returns its output.
func (r *Repo) Run(args ...string) (string, error) {
	return r.RunIn("", args...)
}

// RunIn runs git with stdin.
func (r *Repo) RunIn(stdin string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", r.Dir}, args...)...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// Must runs git and panics on failure (for paths where failure is a bug).
func (r *Repo) Must(args ...string) string {
	s, err := r.Run(args...)
	if err != nil {
		panic(err)
	}
	return s
}

// Show is the content of a file at a revision.
func (r *Repo) Show(rev, path string) (string, error) { return r.Run("show", rev+":"+path) }

// RevParse resolves a revision to a commit id.
func (r *Repo) RevParse(rev string) (string, error) {
	s, err := r.Run("rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("unknown revision %s", rev)
	}
	return strings.TrimSpace(s), nil
}

// LineMap is the line map between two versions of a file, from the zero-context histogram diff (white space
// ignored): the hunks, the added and deleted lines, and the head line of each unchanged base line.
type LineMap struct {
	Hunks      []levels.Hunk
	HeadToBase map[int]int
	Added      map[int]bool
	Deleted    map[int]bool
}

var reHunk = regexp.MustCompile(`(?m)^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// LineMap diffs base:oldPath against head:newPath. baseLen is the base file's number of lines.
func (r *Repo) LineMap(base, head, oldPath, newPath string, baseLen int) (*LineMap, error) {
	out, err := r.Run("diff", "-U0", "-w", "--diff-algorithm=histogram", base+":"+oldPath, head+":"+newPath)
	if err != nil {
		return nil, err
	}
	return ParseLineMap(out, baseLen), nil
}

// Change makes unchanged lines (head's, in order) changed ones: a hunk for each run of them.
func (m *LineMap) Change(lines []int) {
	was := len(m.Hunks)
	for _, n := range lines {
		o := m.HeadToBase[n]
		delete(m.HeadToBase, n)
		m.Added[n], m.Deleted[o] = true, true
		if k := len(m.Hunks) - 1; k >= was && m.Hunks[k].Ns+m.Hunks[k].Nc == n && m.Hunks[k].Os+m.Hunks[k].Oc == o {
			m.Hunks[k].Oc++
			m.Hunks[k].Nc++
			continue
		}
		m.Hunks = append(m.Hunks, levels.Hunk{Os: o, Oc: 1, Ns: n, Nc: 1})
	}
	sort.SliceStable(m.Hunks, func(a, b int) bool {
		x, y := m.Hunks[a], m.Hunks[b]
		return x.Os < y.Os || x.Os == y.Os && x.Ns < y.Ns
	})
}

// ParseLineMap reads the hunks of a zero-context diff.
func ParseLineMap(diff string, baseLen int) *LineMap {
	m := &LineMap{HeadToBase: map[int]int{}, Added: map[int]bool{}, Deleted: map[int]bool{}}
	num := func(s string, def int) int {
		if s == "" {
			return def
		}
		n, _ := strconv.Atoi(s)
		return n
	}
	for _, g := range reHunk.FindAllStringSubmatch(diff, -1) {
		m.Hunks = append(m.Hunks, levels.Hunk{Os: num(g[1], 0), Oc: num(g[2], 1), Ns: num(g[3], 0), Nc: num(g[4], 1)})
	}
	o, n := 1, 1
	for _, h := range m.Hunks {
		oStart := h.Os
		if h.Oc == 0 {
			oStart = h.Os + 1
		}
		for o < oStart {
			m.HeadToBase[n] = o
			o++
			n++
		}
		for i := 0; i < h.Oc; i++ {
			m.Deleted[o] = true
			o++
		}
		for i := 0; i < h.Nc; i++ {
			m.Added[n] = true
			n++
		}
	}
	for o <= baseLen {
		m.HeadToBase[n] = o
		o++
		n++
	}
	return m
}
