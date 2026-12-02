package view

import (
	"bytes"
	"testing"

	"github.com/prehistoriq/strata/internal/levels"
)

// A Python line that only moved to another block is a change in the real diff; white space elsewhere is not.
func TestCodeIndentation(t *testing.T) {
	d := &levels.Data{Fn: "f", File: "a.py",
		Base:  &levels.Side{S: 1, E: 4, Code: []string{"def f(a):", "    if a:", "        g()", "    return a"}},
		Head:  &levels.Side{S: 1, E: 4, Code: []string{"def f(a):", "    if a:", "      g()", "        return a"}},
		Added: []int{4}, Deleted: []int{4}}
	var out bytes.Buffer
	Code(&out, d, Colors{})
	want := "### f (a.py)\n def f(a):\n     if a:\n       g()\n-    return a\n+        return a\n"
	if got := out.String(); got != want && got != "### f (a.py)\n def f(a):\n     if a:\n       g()\n+        return a\n-    return a\n" {
		t.Errorf("%q", got)
	}
}

func TestDeltaNoteMoved(t *testing.T) {
	l := func(code string, delta ...string) *levels.Line { return &levels.Line{DeltaCode: code, Delta: delta} }
	for _, c := range []struct {
		b, h *levels.Line
		want string
	}{
		{l("return a"), l("return a"), "moved: return a"},
		{l("return a"), l("return b"), "+ return b"},
		{l("a long line that is cut…"), l("a long line that is cut…"), "a long line that is cut…"},
		{l("", "x"), l("", "y"), "+y, −x"},
	} {
		if got := DeltaNote(c.b, c.h); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}
