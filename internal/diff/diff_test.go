package diff

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/levels"
)

func L(indent int, text string, se ...int) *Line {
	s, e := 1, 1
	if len(se) > 0 {
		s, e = se[0], se[0]
	}
	if len(se) > 1 {
		e = se[1]
	}
	return &Line{Indent: indent, Text: text, S: s, E: e, From: -1, To: -1}
}

func ops(es []*Entry) string {
	var b strings.Builder
	for _, e := range es {
		b.WriteString(string(e.Op))
	}
	return b.String()
}

func sorted(s string) string {
	r := strings.Split(s, "")
	sort.Strings(r)
	return strings.Join(r, "")
}

var always = func(h, b *Line) bool { return true }

func TestCodePairing(t *testing.T) {
	d := &levels.Data{Hunks: []levels.Hunk{{Os: 10, Oc: 2, Ns: 20, Nc: 1}}, H2B: levels.IntMap{21: 12, 22: 13}}
	// a removed and a new line in the same hunk pair as a change, however different they read
	e := Diff([]*Line{L(0, "reserve quota, fetch remote", 10, 11)}, []*Line{L(1, "reply = sendRequest(client)", 20)}, false, always, CorrFrom(d))
	if ops(e) != "~" {
		t.Fatal(ops(e))
	}
	// lines whose code does not correspond stay removed and new, even when they read alike
	e = Diff([]*Line{L(0, "log usage cost", 30)}, []*Line{L(0, "log usage cost now", 40)}, false, always, CorrFrom(d))
	if sorted(ops(e)) != "+-" {
		t.Fatal(ops(e))
	}
	// a base line whose code partly survives pairs with the head line holding that code
	e = Diff([]*Line{L(0, "settle reservation, log usage", 12, 13)}, []*Line{L(0, "log request cost", 21, 22)}, false, always, CorrFrom(d))
	if ops(e) != "~" {
		t.Fatal(ops(e))
	}
}

func TestWrapperRemovedByCode(t *testing.T) {
	B := []*Line{L(1, "<div>", 7), L(2, "<NoticeBanner noticeId notice>", 8)}
	H := []*Line{L(1, `<NoticeBanner postId kind="draft" noticeId notice>`, 10, 17)}
	corr := CorrFrom(&levels.Data{Hunks: []levels.Hunk{{Os: 6, Oc: 3, Ns: 10, Nc: 8}}, H2B: levels.IntMap{}})
	e := Diff(B, H, false, always, corr)
	var got [][2]string
	for _, x := range e {
		got = append(got, [2]string{string(x.Op), x.B.Text})
	}
	if !reflect.DeepEqual(got, [][2]string{{"-", "<div>"}, {"~", "<NoticeBanner noticeId notice>"}}) {
		t.Fatal(got)
	}
}

func TestGroups(t *testing.T) {
	// one old line that held several new lines pairs with all of them, none is "+"
	B := []*Line{L(1, "openStream = reserve, stream, settle, return stream", 10, 14)}
	H := []*Line{L(2, "reserve estimateCost(bytes, maxRows), call = ++attempt", 20, 22), L(2, "stream = inner.openStream(maxRows, region)", 23), L(2, "settle reservation, return stream", 24)}
	d := &levels.Data{Hunks: []levels.Hunk{{Os: 11, Oc: 1, Ns: 21, Nc: 1}, {Os: 13, Oc: 1, Ns: 23, Nc: 1}}, H2B: levels.IntMap{20: 10, 22: 12, 24: 14}, P2B: levels.IntMap{21: 11, 23: 13}}
	e := Diff(B, H, false, always, CorrFrom(d))
	if len(e) != 1 || e[0].Op != Changed || len(e[0].Bs) != 1 || len(e[0].Hs) != 3 {
		t.Fatalf("%+v", e)
	}
	// a new line between a group's lines stays in place, inside the group
	B = []*Line{L(0, "if not probe and nothing pending: return idle", 10)}
	H = []*Line{L(0, "pending = false", 20), L(0, "for each queue:", 21), L(1, "pending = rpc(queue)", 22), L(1, "if pending: break", 23), L(0, "if not probe and no pending: return idle", 24)}
	d = &levels.Data{Hunks: []levels.Hunk{{Os: 10, Oc: 1, Ns: 20, Nc: 5}}, H2B: levels.IntMap{}, P2B: levels.IntMap{20: 10, 22: 10, 24: 10}}
	e = Diff(B, H, false, always, CorrFrom(d))
	if len(e) != 1 || len(e[0].Hs) != 5 {
		t.Fatalf("%+v", e)
	}
	for k, h := range e[0].Hs {
		if h != H[k] {
			t.Fatal("order")
		}
	}
	// a member whose own code did not change is context, not a change
	B = []*Line{L(1, "reserve estimateCost(bytes, MAX_BATCH_ROWS), attempt", 10, 12)}
	H = []*Line{L(1, "reserve estimateCost(bytes, maxRows)", 20, 21), L(1, "call = ++attempt", 22)}
	d = &levels.Data{Hunks: []levels.Hunk{{Os: 11, Oc: 1, Ns: 21, Nc: 1}}, H2B: levels.IntMap{20: 10, 22: 12}, P2B: levels.IntMap{21: 11}}
	below := func(h, b *Line) bool {
		return (h != nil && h.S <= 21 && 21 <= h.E) || (b != nil && b.S <= 11 && 11 <= b.E)
	}
	e = Diff(B, H, false, below, CorrFrom(d))
	if len(e) != 1 || !reflect.DeepEqual(e[0].CtxH, map[int]bool{1: true}) || len(e[0].CtxB) != 0 {
		t.Fatalf("%+v", e[0])
	}
	// a guard merged into another line on the new side is a change, not a removal
	B = []*Line{L(0, "if no STORAGE_API_KEY and no options.client: throw", 5, 6), L(0, "resolve region, client, maxSize", 7, 9)}
	H = []*Line{L(0, "regionId, maxSize, deadline, region", 5, 12)}
	d = &levels.Data{Hunks: []levels.Hunk{{Os: 5, Oc: 1, Ns: 5, Nc: 1}}, H2B: levels.IntMap{6: 6, 8: 8}, P2B: levels.IntMap{5: 5}}
	e = Diff(B, H, false, always, CorrFrom(d))
	if len(e) != 1 || e[0].Op != Changed || len(e[0].BsOr()) != 2 || len(e[0].HsOr()) != 1 {
		t.Fatalf("%+v", e)
	}
}

func TestGroupRows(t *testing.T) {
	b0, b1, b2 := L(0, "store active with id, payload, cursor"), L(0, "size = trimmed env"), L(0, "old step")
	h0, h1, h2 := L(0, "store active with id, payload, cursor, startedAt"), L(0, "store active with cursor, id, payload"), L(0, "new step")
	e := &Entry{Op: Changed, B: b0, H: h0, Bs: []*Line{b0, b1, b2}, Hs: []*Line{h0, h1, h2}, CtxB: map[int]bool{1: true}, CtxH: map[int]bool{0: true}}
	var got [][2]string
	for _, r := range GroupRows(e) {
		l := r.H
		if l == nil {
			l = r.B
		}
		got = append(got, [2]string{r.Mark, l.Text})
	}
	want := [][2]string{{"−", "old step"}, {"≡", h0.Text}, {"•", h1.Text}, {"+", "new step"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// Code added inside an old line leaves no changed old row: the old line shows anyway, so the new row has a
// before (PR 283's Invented: "<PullPage>" gained "signed={pasted}").
func TestGroupRowsShowsTheOldLine(t *testing.T) {
	b0 := L(0, "return <DevFrame> with <PullPage>, then <Links>")
	h0, h1, h2 := L(0, "return:"), L(0, "<DevFrame> with <PullPage signed={pasted}>"), L(0, "<Links>")
	e := &Entry{Op: Changed, B: b0, H: h1, Bs: []*Line{b0}, Hs: []*Line{h0, h1, h2}, CtxB: map[int]bool{0: true}, CtxH: map[int]bool{0: true, 2: true}}
	var got []string
	for _, r := range GroupRows(e) {
		got = append(got, r.Mark)
	}
	if want := []string{"−", "≡", "+", "≡"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("marks %v, want %v", got, want)
	}
}

func TestTextDiff(t *testing.T) {
	cases := []struct {
		b, h  []*Line
		below BelowFn
		want  string
		sort  bool
	}{
		{[]*Line{L(0, "a b")}, []*Line{L(0, "a b")}, nil, " ", false},
		{[]*Line{L(0, "reserve quota for call")}, []*Line{L(0, "reserve quota for request")}, nil, "~", false},
		{[]*Line{L(0, "x"), L(0, "setup options")}, []*Line{L(0, "x"), L(0, "validate env")}, nil, " ~", false},
		{[]*Line{L(0, "x"), L(1, "alpha")}, []*Line{L(0, "x"), L(0, "omega")}, nil, " +-", true},
		{[]*Line{L(0, "a")}, []*Line{L(0, "a")}, always, "•", false},
	}
	for k, c := range cases {
		got := ops(Diff(c.b, c.h, false, c.below, nil))
		if c.sort {
			got = sorted(got)
		}
		if got != c.want {
			t.Errorf("case %d: %q, want %q", k, got, c.want)
		}
	}
	// a new or removed line with no changed code under it is regrouped, not new
	got := ops(Diff([]*Line{L(0, "x"), L(0, "setup a")}, []*Line{L(0, "x"), L(0, "setup a and b"), L(0, "zzz")}, false, func(h, b *Line) bool { return h != nil && h.Text == "setup a and b" }, nil))
	if got != " ~=" {
		t.Fatal(got)
	}
	// a wrapper removed: the inner line pairs one level up, the wrapper is removed
	d := Diff([]*Line{L(1, "if comments.data:"), L(2, "<div>"), L(3, "<NoticeBanner noticeId notice>")}, []*Line{L(1, "if comments.data:"), L(2, "<NoticeBanner postId kind noticeId notice>")}, false, nil, nil)
	var s []string
	for _, e := range d {
		l := e.H
		if l == nil {
			l = e.B
		}
		s = append(s, string(e.Op)+l.Text)
	}
	if !reflect.DeepEqual(s, []string{" if comments.data:", "-<div>", "~<NoticeBanner postId kind noticeId notice>"}) {
		t.Fatal(s)
	}
	// code lines pair only exactly
	c := Diff([]*Line{{Code: true, Text: "a(1)"}}, []*Line{{Code: true, Text: "a(2)"}}, true, nil, nil)
	if sorted(ops(c)) != "+-" {
		t.Fatal(ops(c))
	}
}

// A line split in two: the old "<span> head" row and the new one read the same, so they show once, though the
// new one's code maps to nothing (PR 299's Commits: "{c.sha === head && <span>head</span>}" wrapped).
func TestTwinJoinsItsGroup(t *testing.T) {
	B := []*Line{L(0, "if c.sha === head:", 78), L(1, `<span> "head"`, 78)}
	H := []*Line{L(0, "if c.sha === head:", 79), L(1, `<span> "head"`, 80)}
	d := &levels.Data{Hunks: []levels.Hunk{{Os: 78, Oc: 1, Ns: 79, Nc: 3}}, H2B: levels.IntMap{}, P2B: levels.IntMap{79: 78}}
	e := Diff(B, H, false, always, CorrFrom(d))
	if len(e) != 1 || len(e[0].HsOr()) != 2 {
		t.Fatalf("%s", ops(e))
	}
	var got []string
	for _, r := range GroupRows(e[0]) {
		got = append(got, r.Mark)
	}
	if want := []string{"•", "•"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("marks %v, want %v", got, want)
	}
}
