package store

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/gitx"
	"github.com/prehistoriq/strata/internal/levels"
)

// A build written as git objects reads back the same: every line, flag, range and note.
func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	repo := &gitx.Repo{Dir: dir}
	o, err := repo.OpenObjects()
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	files, _ := filepath.Glob("testdata/pseudo-*.json")
	if len(files) == 0 {
		t.Skip("no test data")
	}
	var funcs []*levels.Data
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		d := &levels.Data{}
		if err := json.Unmarshal(raw, d); err != nil {
			t.Fatal(err)
		}
		for _, s := range []*levels.Side{d.Base, d.Head} {
			id, err := o.Blob([]byte(strings.Join(s.Code, "\n")))
			if err != nil {
				t.Fatal(err)
			}
			s.Blob = id
		}
		funcs = append(funcs, d)
	}
	b := &Build{Meta: Meta{Engine: "test", Base: "b", Head: "h", PR: &PRRef{Host: "github.com", Owner: "o", Repo: "r", Number: 7}}, Funcs: funcs}
	commit, err := Write(o, b)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "fsck", "--strict").CombinedOutput(); err != nil {
		t.Fatalf("fsck: %s", out)
	}
	got, err := Read(o, commit)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Funcs) != len(funcs) {
		t.Fatalf("%d functions, want %d", len(got.Funcs), len(funcs))
	}
	byName := map[string]*levels.Data{}
	for _, d := range got.Funcs {
		byName[d.Fn] = d
	}
	for _, want := range funcs {
		d := byName[want.Fn]
		if d == nil {
			t.Fatalf("%s missing", want.Fn)
		}
		for _, side := range []string{"base", "head"} {
			w, g := want.SideOf(side), d.SideOf(side)
			if w.Sig != g.Sig || w.S != g.S || w.E != g.E || !reflect.DeepEqual(w.Code, g.Code) {
				t.Fatalf("%s %s: sig, range or code differ", want.Fn, side)
			}
			for k := 1; k <= 3; k++ {
				a, _ := json.Marshal(w.Levels[k])
				c, _ := json.Marshal(g.Levels[k])
				if string(a) != string(c) {
					t.Fatalf("%s %s level %d differs:\n%s\n%s", want.Fn, side, k, a, c)
				}
			}
		}
		if !reflect.DeepEqual(want.Added, d.Added) || !reflect.DeepEqual(want.H2B, d.H2B) || !reflect.DeepEqual(want.P2B, d.P2B) || !reflect.DeepEqual(want.Hunks, d.Hunks) || want.MovedFrom != d.MovedFrom {
			t.Fatalf("%s: pair data differs", want.Fn)
		}
		if d.PR != "7" {
			t.Fatalf("pr %q", d.PR)
		}
	}
}
