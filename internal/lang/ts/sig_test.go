package ts

import "testing"

func TestSigRenamedProp(t *testing.T) {
	// #301 PullMiddle: the caller passes onChoose; setChosen is only the local name
	src := "export function PullMiddle({ runs, chosen, onChoose: setChosen, size = 2 }: P) {\n  return null\n}\n"
	S, err := Parse("a.tsx", src)
	if err != nil {
		t.Fatal(err)
	}
	fn := S.Find("PullMiddle")
	if fn == nil {
		t.Fatal("PullMiddle not found")
	}
	if got, want := S.SigAs(fn, "PullMiddle"), "function PullMiddle({ runs, chosen, onChoose: setChosen, size })"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
