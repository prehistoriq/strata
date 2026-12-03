package gitx

import (
	"os/exec"
	"strings"
	"testing"
)

func TestSetRefFrom(t *testing.T) {
	dir := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "a"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "b"}} {
		cmd := exec.Command("git", a...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	r := &Repo{Dir: dir}
	a, _ := r.RevParse("HEAD~1")
	b, _ := r.RevParse("HEAD")
	if err := r.SetRefFrom("refs/x", a, ""); err != nil {
		t.Fatal(err)
	}
	if err := r.SetRefFrom("refs/x", b, b); err == nil || !strings.Contains(r.Ref("refs/x"), a) {
		t.Errorf("a stale old value moved the ref (err %v)", err)
	}
	if err := r.SetRefFrom("refs/x", b, a); err != nil || r.Ref("refs/x") != b {
		t.Errorf("the current old value did not move the ref: %v", err)
	}
}
