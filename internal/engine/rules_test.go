package engine

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/diff"
	"github.com/prehistoriq/strata/internal/lang"
	"github.com/prehistoriq/strata/internal/lang/ts"
	"github.com/prehistoriq/strata/internal/levels"
)

func eq(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

func match(t *testing.T, got []string, re string) {
	t.Helper()
	if !regexp.MustCompile(re).MatchString(strings.Join(got, ",")) {
		t.Fatalf("%q does not match %s", got, re)
	}
}

func names(xs ...string) *Names { return NewNames(xs) }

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

func R(from, to int, text string) *Line { return &Line{From: from, To: to, Text: text} }

func TestNameRules(t *testing.T) {
	ctx := &Ctx{Lex: ts.Lexicon, Tag: "head", Changed: map[int]bool{2: true}, OtherNames: names("enabled", "importEnabled", "json"), OtherLits: names(), FnNames: CodeNames(ts.Lexicon, "return json({ enabled, importEnabled, exportEnabled })\nconst cursor = (x + 1) % ROTATION"), FileNames: names()}
	lines := []string{"const cursor = (x + 1) % ROTATION", "return json({ enabled, importEnabled, exportEnabled })"}
	match(t, TokenRules("result = exportByFormat(agents)", ctx, lines, 2, 2, 1), `exportByFormat.*not in the code`)
	eq(t, TokenRules("return json of all flags with exportEnabled", ctx, lines, 2, 2, 1), []string(nil))
	match(t, TokenRules("return json(enabled, sync flags)", ctx, lines, 2, 2, 1), `added exportEnabled`)
	got := CodeLikeNames(ts.Lexicon, "x = fooBar(a) then model.api, MAX_TOKENS <Panel> plain words")
	sort.Strings(got)
	eq(t, got, []string{"MAX_TOKENS", "Panel", "api", "fooBar", "model"})
	eq(t, PlainWords("limits = requestLimits(ROTATION, exportEnabled)", ctx), "limits = request limits of ROTATION, exportEnabled")
	eq(t, PlainWords("return json(enabled)", ctx), "return json(enabled)")
	ls := []*Line{{Text: "return all flags", S: 2, E: 2}}
	EnforceNames(ctx, lines, ls, 1)
	eq(t, ls[0].Text, "return all flags  # +exportEnabled")
	// rows over the same code line get the comment once: the first row holds it, its siblings stay as written
	ls = []*Line{{Text: "<p> \"·\"", S: 2, E: 2}, {Text: "{why(i)}", S: 2, E: 2}, {Text: "<Ago>", S: 2, E: 2}}
	EnforceNames(ctx, lines, ls, 1)
	eq(t, []string{ls[0].Text, ls[1].Text, ls[2].Text}, []string{"<p> \"·\"  # +exportEnabled", "{why(i)}", "<Ago>"})
	eq(t, ls[1].Named && ls[2].Named, true)
	// a sibling that shows the name settles the others
	ls = []*Line{{Text: "<p> \"·\"", S: 2, E: 2}, {Text: "json of exportEnabled", S: 2, E: 2}}
	EnforceNames(ctx, lines, ls, 1)
	eq(t, ls[0].Text, "<p> \"·\"")
	eq(t, LiteralsOf(ts.Lexicon, `kind="draft" path === "/status"`).List, []string{"draft", "/status"})
}

func TestChangedTokens(t *testing.T) {
	lines := []string{"let maxSize = override ? null : UPLOAD_SIZE_CEILING"}
	ctx := &Ctx{Lex: ts.Lexicon, Tag: "head", Changed: map[int]bool{1: true}, OtherNames: names("UPLOAD_SIZE_CEILING", "override", "maxSize"), OtherLits: names(),
		HunkOther: func(int) *Other {
			return &Other{Names: names("maxSize", "UploadConfig"), Lits: names(), Text: `let maxSize: UploadConfig["maxSize"]`}
		}}
	eq(t, ChangedTokens(ctx, lines, 1, 1), []string{"override", "UPLOAD_SIZE_CEILING"})

	// rule 3 scope "moved": a name that only moved between hunks does not count, a new one does
	base, head := []string{"cap = MAX_BATCH_ROWS", "keep()", "old = 1"}, []string{"keep()", "cap = MAX_BATCH_ROWS + NEW_CAP"}
	hunks := []levels.Hunk{{Os: 1, Oc: 1, Ns: 0, Nc: 0}, {Os: 3, Oc: 1, Ns: 2, Nc: 1}}
	text := func(x string, a, n int) string {
		src := base
		if x == "head" {
			src = head
		}
		return strings.Join(src[a-1:a-1+n], "\n")
	}
	rng := map[string][2]int{"base": {1, 3}, "head": {1, 2}}
	mk := func(mode string) *Ctx {
		return &Ctx{Lex: ts.Lexicon, Tag: "head", Changed: map[int]bool{2: true}, OtherNames: CodeNames(ts.Lexicon, strings.Join(base, "\n")), OtherLits: LiteralsOf(ts.Lexicon, strings.Join(base, "\n")), HunkOther: Rule3Other(ts.Lexicon, mode, hunks, text, "head", rng)}
	}
	found := false
	for _, x := range ChangedTokens(mk("hunk"), head, 2, 2) {
		if x == "MAX_BATCH_ROWS" {
			found = true
		}
	}
	if !found {
		t.Fatal("hunk scope")
	}
	eq(t, ChangedTokens(mk("moved"), head, 2, 2), []string{"NEW_CAP"})
	eq(t, ChangedTokens(mk("fn"), head, 2, 2), []string{"NEW_CAP"})

	// a removed modifier counts
	ctx = &Ctx{Lex: ts.Lexicon, Tag: "base", Changed: map[int]bool{1: true}, OtherNames: names(), OtherLits: names(), HunkOther: func(int) *Other {
		return &Other{Names: names("render", "name"), Lits: names(), Text: "async render(name) {"}
	}}
	found = false
	for _, x := range ChangedTokens(ctx, []string{"private async render(name) {"}, 1, 1) {
		if x == "private" {
			found = true
		}
	}
	if !found {
		t.Fatal("modifier")
	}
}

func TestOwnSide(t *testing.T) {
	L := []string{"const { ready, session } = useAuth()", `<div className="x">`, "  <NoticeBanner />", "</div>", "const deadline = Math.min(Date.now() + timeout, requestDeadline)"}
	match(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "auth = useAuth()", L, 1, 1), `assigns "auth"`)
	eq(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "ready, session = useAuth()", L, 1, 1), []string(nil))
	// #301 PullMiddle: latest is the object, now is the ref
	Ref := []string{"const latest = {", "  head: pull.head_sha,", "}", "const now = useRef(latest)", "now.current = latest"}
	match(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "latest = useRef(…)", Ref, 1, 5), `assigns useRef\(…\) to "latest", but the code under it assigns it to "now"`)
	eq(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "now = useRef(latest)", Ref, 1, 5), []string(nil))
	eq(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "latest = {head}", Ref, 1, 5), []string(nil))
	match(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "now keeps the head", L, 1, 1), `says "now", which compares`)
	match(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "now keeps the head", []string{`const s = "now"`}, 1, 1), `says "now", which compares`)
	match(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "<NoticeBanner> without div", L, 2, 4), `compares`)
	match(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "<NoticeBanner> no div", L, 2, 4), `has <div>`)
	eq(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "deadline = min(timeout from now, requestDeadline)", L, 5, 5), []string(nil))
	match(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "deadline = clamp(timeout, requestDeadline)", L, 5, 5), `does not call`)
	R := []string{"    const stream = inner.openStream(url, {", "      onChunk: () => {", "        return chunk", "      },", "    })", "    return stream"}
	match(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "return inner.openStream with capped options:", R, 1, 5), `does not return here`)
	eq(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "return stream", R, 6, 6), []string(nil))
	// an expression-bodied arrow: its one slot is a return, though its code has no "return"
	A := []string{"const size = (h: Headers) => Math.max(0, Number(h.get('content-length')) || 0)"}
	arrow := []*lang.Slot{{ID: "s0", Kind: "return", Depth: 1, S: 1, E: 1}}
	eq(t, OwnSide(&Ctx{Lex: ts.Lexicon, Slots: arrow}, "return content-length header as number", A, 1, 1), []string(nil))
	match(t, OwnSide(&Ctx{Lex: ts.Lexicon}, "return content-length header as number", A, 1, 1), `does not return here`)
}

func toks(sp []Span) [][]string {
	var out [][]string
	for _, s := range sp {
		out = append(out, s.Toks)
	}
	return out
}

func TestSpans(t *testing.T) {
	base := []string{"quota.reserve(estimateCost(bytes, MAX_BATCH_ROWS))", "return { ...changed, target: REGION }"}
	head := []string{"quota.reserve(estimateCost(bytes, maxRows))", "return { ...changed, target: region }"}
	sp := SpansOf(ts.Lexicon, []levels.Hunk{{Os: 1, Oc: 2, Ns: 1, Nc: 2}}, base, head)
	eq(t, toks(sp.Base), [][]string{{"MAX_BATCH_ROWS"}, {"REGION"}})
	eq(t, toks(sp.Head), [][]string{{"maxRows"}, {"region"}})
	_, m := MissingSpans(ts.Lexicon, sp.Head, "reservation = reserve(estimateCost(bytes, maxRows))", 1, 1)
	eq(t, len(m), 0)
	_, m = MissingSpans(ts.Lexicon, sp.Head, "reservation = quota.reserve(estimateCost(...))", 1, 1)
	eq(t, len(m), 1)
	_, m = MissingSpans(ts.Lexicon, sp.Head, "target: REGION", 2, 2)
	eq(t, len(m), 1)

	// a conditional spread that became a plain field leaves "undefined" on the old side
	sp = SpansOf(ts.Lexicon, []levels.Hunk{{Os: 1, Oc: 3, Ns: 1, Nc: 1}}, []string{"...(settings.maxSize !== undefined", "  ? { maxSize: settings.maxSize }", "  : {}),"}, []string{"maxSize: settings.maxSize,"})
	eq(t, toks(sp.Base), [][]string{{"undefined"}})
	eq(t, len(sp.Head), 0)

	// one statement over several lines is one span, and it needs its key values
	base = []string{"const size = env.UPLOAD_MAX_SIZE?.trim()", `let maxSize: Config["maxSize"]`, `if (size === "none") maxSize = null`}
	head = []string{"const size = env.UPLOAD_MAX_SIZE?.trim()", `let maxSize: Config["maxSize"] = override`, "  ? null", "  : UPLOAD_SIZE_CEILING", `if (size === "none") maxSize = null`}
	sp = SpansOf(ts.Lexicon, []levels.Hunk{{Os: 2, Oc: 1, Ns: 2, Nc: 3}}, base, head)
	eq(t, len(sp.Head), 1)
	eq(t, sp.Head[0].Need, []string{"override", "UPLOAD_SIZE_CEILING"})
	_, m = MissingSpans(ts.Lexicon, sp.Head, "maxSize = parsed size, null if override or none", 2, 4)
	eq(t, len(m), 1)
	_, m = MissingSpans(ts.Lexicon, sp.Head, "maxSize = env size, else null if override, else UPLOAD_SIZE_CEILING", 2, 4)
	eq(t, len(m), 0)

	// a line split in two: what moved to the new line without a pair did not change (PR 299's Commits)
	sp = SpansOf(ts.Lexicon, []levels.Hunk{{Os: 1, Oc: 1, Ns: 1, Nc: 3}}, []string{`{c.sha === head && <span className="p-commit-head">head</span>}`}, []string{"{c.sha === head && (", `  <span className="p-commit-head">head</span>`, ")}"})
	eq(t, len(sp.Base), 0)
	eq(t, len(sp.Head), 0)

	// comments and long strings do not count
	sp = SpansOf(ts.Lexicon, []levels.Hunk{{Os: 1, Oc: 2, Ns: 1, Nc: 2}}, []string{"// old note here", `label="Loading your saved projects now"`}, []string{"// new words there", `label={upload.status === "uploading" ? uploadProgressLabel(upload) : "Loading the projects now"}`})
	eq(t, len(sp.Base), 0)
	eq(t, sp.Head[0].Toks[:3], []string{"upload", "status", "uploading"})
}

func TestOperators(t *testing.T) {
	keeps := func(code, text string) bool {
		for _, o := range ts.Lexicon.Operators(code) {
			if !KeepsOperator(ts.Lexicon, o, text, false) {
				return false
			}
		}
		return true
	}
	eq(t, keeps("if (!input.probe && !pending)", "if input.probe is false and no pending work"), false)
	eq(t, keeps("if (!input.probe && !pending)", "if not input.probe and no pending work"), true)
	eq(t, keeps("...(settings.maxSize !== undefined", "format, maxSize undefined"), false)
	eq(t, keeps("...(settings.maxSize !== undefined", "format, maxSize if defined"), true)
	eq(t, keeps("const exporting = exportEnabled ?? enabled", "store exportEnabled: exporting"), false)
	eq(t, keeps("const exporting = exportEnabled ?? enabled", "exporting = exportEnabled ?? enabled"), true)
	// a name mentioned only as what the line assigns makes no claim about its check
	eq(t, keeps(`if (!user) throw new Error("x")`, "user = users.getUser(team.id, userId)"), true)
	eq(t, keeps(`if (!user) throw new Error("x")`, "if user not found: throw"), true)
	// only changed code lines count
	eq(t, len(DroppedOperators(ts.Lexicon, "probe is false", []string{"if (!probe) return"}, 1, 1, map[int]bool{})), 0)

	base := []string{"const maxSize =", "  options.maxSize !== undefined", "    ? options.maxSize", "    : UPLOAD_SIZE_CEILING[kind]"}
	all := map[int]bool{1: true, 2: true, 3: true, 4: true}
	d := DroppedOperators(ts.Lexicon, "maxSize ?? UPLOAD_SIZE_CEILING", base, 1, 4, all)
	eq(t, len(d), 1)
	eq(t, d[0].Op, "wrong??")
	eq(t, len(DroppedOperators(ts.Lexicon, "maxSize = options.maxSize if defined, else UPLOAD_SIZE_CEILING", base, 1, 4, all)), 0)
	head := []string{"if (!process.env.STORAGE_API_KEY && !options.client)", `  throw new Error("STORAGE_API_KEY is not set")`}
	d = DroppedOperators(ts.Lexicon, "client = retryingClient(), STORAGE_API_KEY", head, 1, 2, map[int]bool{1: true})
	eq(t, len(d), 1)
	eq(t, d[0].Code, "!process.env.STORAGE_API_KEY")
	eq(t, len(DroppedOperators(ts.Lexicon, "throw if no STORAGE_API_KEY and no options.client", head, 1, 2, map[int]bool{1: true})), 0)

	// "!a.b()" gives back the call: the operator is on a
	ops := ts.Lexicon.Operators("if (!a.b()) return")
	eq(t, len(ops), 1)
	eq(t, ops[0].Code, "!a")
}

func TestLostWords(t *testing.T) {
	eq(t, LostWords("store enabled, importEnabled, exportEnabled: exporting", "exporting = exportEnabled ?? enabled"), []string{"store", "importEnabled"})
	eq(t, LostWords("store enabled, importEnabled, exportEnabled: exporting  # tag", "store enabled, importEnabled, exportEnabled ?? enabled as exporting"), []string(nil))
}

func TestEllipsis(t *testing.T) {
	ctx := &Ctx{Lex: ts.Lexicon, Tag: "head", Changed: map[int]bool{1: true}, OtherNames: names(), OtherLits: names(), FnNames: names("estimateCost", "maxRows"), FileNames: names()}
	match(t, TokenRules("reserve(estimateCost(...))", ctx, []string{"reserve(estimateCost(bytes, maxRows))"}, 1, 1, 1), `\(\.\.\.\)`)
}

func TestRewriteChecks(t *testing.T) {
	lower := []*Line{L(0, "setup"), L(0, "for x in xs:"), L(1, "a"), L(1, "b"), L(0, "return y")}
	eq(t, Check([]*Line{R(0, 0, ""), R(1, 3, ""), R(4, 4, "")}, lower), []string(nil))
	eq(t, Check([]*Line{R(0, 0, ""), R(1, 1, ""), R(2, 3, ""), R(4, 4, "")}, lower), []string(nil))
	for _, bad := range [][]*Line{{R(0, 0, ""), R(2, 4, "")}, {R(0, 1, ""), R(1, 4, "")}, {R(0, 3, "")}} {
		if len(Check(bad, lower)) == 0 {
			t.Fatal("should fail")
		}
	}
	match(t, Check([]*Line{R(0, 0, ""), R(1, 2, ""), R(3, 4, "")}, lower), `only part of its block`)
	match(t, LineRules([]*Line{R(0, 3, "loop over xs"), R(4, 4, "done")}, lower, 60), `a return must stay visible`)
	eq(t, LineRules([]*Line{R(0, 3, "loop over xs"), R(4, 4, "return y")}, lower, 60), []string(nil))
	match(t, LineRules([]*Line{R(0, 0, "a; b")}, lower, 60), `chains`)
	match(t, LineRules([]*Line{R(0, 0, strings.Repeat("x", 80))}, lower, 60), `characters`)
	f := R(0, 0, "a; b")
	f.Fixed = true
	eq(t, LineRules([]*Line{f}, lower, 60), []string(nil))
}

// A throw is kept like a return (askGitHub, PR 298: "refused.set(key) if deniedByGitHub(e)" lost the rethrow).
func TestThrowStaysVisible(t *testing.T) {
	lower := []*Line{{From: 0, To: 0, Text: "throw e unless deniedByGitHub(e)"}, {From: 1, To: 1, Text: "refused.set(key, KNOWN_FOR_MS)"}}
	R := func(a, b int, t string) *Line { return &Line{From: a, To: b, Text: t} }
	match(t, LineRules([]*Line{R(0, 1, "refused.set(key, KNOWN_FOR_MS) if deniedByGitHub(e)")}, lower, 60), `a throw must stay visible`)
	eq(t, LineRules([]*Line{R(0, 1, "rethrow unless deniedByGitHub(e), else mark refused")}, lower, 60), []string(nil))
}

func TestFixedFromBase(t *testing.T) {
	bl := []*Line{L(0, "setup"), L(0, "check key"), L(0, "for x in xs:"), L(1, "a"), L(1, "b")}
	bu := []*Line{{From: 0, To: 1, Text: "setup, check key"}, {From: 2, To: 4, Text: "for x: a, b"}}
	show := func(f []Fixed) [][3]any {
		var out [][3]any
		for _, x := range f {
			out = append(out, [3]any{x.Line.From, x.Line.To, x.Line.Text})
		}
		return out
	}
	eq(t, show(FixedFromBase(bl, bl, bu)), [][3]any{{0, 1, "setup, check key"}, {2, 4, "for x: a, b"}})
	hl := []*Line{L(0, "setup"), L(0, "check key or region"), L(0, "for x in xs:"), L(1, "a"), L(1, "b")}
	eq(t, show(FixedFromBase(hl, bl, bu)), [][3]any{{2, 4, "for x: a, b"}})
	hl = []*Line{L(0, "new step"), L(0, "setup"), L(0, "check key"), L(0, "for x in xs:"), L(1, "a"), L(1, "b")}
	got := FixedFromBase(hl, bl, bu)
	eq(t, [][2]int{{got[0].Line.From, got[0].Line.To}, {got[1].Line.From, got[1].Line.To}}, [][2]int{{1, 2}, {3, 5}})
}

func TestAlignWording(t *testing.T) {
	base := []string{"", "const payload = {", "  cursor,", "  tags,", "}", `put("active", { id, payload, startedAt })`}
	head := []string{"", "const payload = {", "  cursor,", "  tags,", "  owners,", "}", `put("active", { id, payload, startedAt })`}
	b := []*Line{L(0, "store active with id, payload, cursor", 2, 6)}
	h := []*Line{L(0, "store active with id, payload, startedAt, owners", 2, 7)}
	below := func(hh, bb *Line) bool { return hh != nil && hh.S <= 5 && 5 <= hh.E }
	d := &levels.Data{Hunks: []levels.Hunk{{Os: 5, Oc: 0, Ns: 5, Nc: 1}}, H2B: levels.IntMap{2: 2, 3: 3, 4: 4, 6: 5, 7: 6}, P2B: levels.IntMap{}}
	done := AlignWording(ts.Lexicon, [][2][]*Line{{b, h}}, d, below, base, head)
	eq(t, b[0].Text, "store active with id, payload, cursor, startedAt")
	eq(t, h[0].Text, "store active with id, payload, cursor, startedAt, owners")
	eq(t, len(done), 2)

	base = []string{"", "await this.queue.TASKS.add({ id, params })", "cursor = (cursor + 1) % 4"}
	head = []string{"", "await this.queue.TASKS.add({ id, params })", "cursor = (cursor + 1) % ROTATION"}
	b = []*Line{L(0, "start task with TASKS.add, advance cursor % 4", 2, 3)}
	h = []*Line{L(0, "start task, advance cursor % ROTATION", 2, 3)}
	d = &levels.Data{Hunks: []levels.Hunk{{Os: 3, Oc: 1, Ns: 3, Nc: 1}}, H2B: levels.IntMap{2: 2}, P2B: levels.IntMap{3: 3}}
	AlignWording(ts.Lexicon, [][2][]*Line{{b, h}}, d, func(hh, bb *Line) bool { return hh != nil }, base, head)
	eq(t, h[0].Text, "start task, advance cursor % ROTATION, TASKS.add")

	// a word in a string is no name both versions hold: the base line does not get "signed"
	base = []string{"", `const note = "seen signed out"`, "<Page", "  note={note}", "/>"}
	head = []string{"", `const note = "seen signed out"`, "<Page", "  note={note}", "  signed={pasted}", "/>"}
	b = []*Line{L(0, "<Page> with note", 2, 5)}
	h = []*Line{L(0, "<Page> with signed, note", 2, 6)}
	d = &levels.Data{Hunks: []levels.Hunk{{Os: 4, Oc: 0, Ns: 5, Nc: 1}}, H2B: levels.IntMap{2: 2, 3: 3, 4: 4, 6: 5}, P2B: levels.IntMap{}}
	AlignWording(ts.Lexicon, [][2][]*Line{{b, h}}, d, func(hh, bb *Line) bool { return hh != nil }, base, head)
	eq(t, b[0].Text, "<Page> with note")

	// an attribute on unchanged code goes where the other side shows it, not at the end
	base = []string{"", "<button", "  aria-pressed={on}", "  onClick={go}>", "  {title}", "</button>"}
	head = []string{"", "<button", "  aria-pressed={on}", "  onClick={go}>", "  {/* why */}", "  {title}", "</button>"}
	b = []*Line{L(0, "<button onClick> title", 2, 6)}
	h = []*Line{L(0, "<button aria-pressed={on} onClick> title", 2, 7)}
	d = &levels.Data{Hunks: []levels.Hunk{{Os: 4, Oc: 0, Ns: 5, Nc: 1}}, H2B: levels.IntMap{2: 2, 3: 3, 4: 4, 6: 5, 7: 6}, P2B: levels.IntMap{}}
	AlignWording(ts.Lexicon, [][2][]*Line{{b, h}}, d, func(hh, bb *Line) bool { return hh != nil }, base, head)
	eq(t, b[0].Text, "<button aria-pressed={on} onClick> title")

	// an attribute both rows already show is not added again
	base = []string{"", "<Link", "  href={i.href}>", "  {says(i)}", "</Link>"}
	head = []string{"", "<Link", "  href={i.href}>", "  {inboxRepo(i)}", "  {says(i)}", "</Link>"}
	b = []*Line{L(0, "<Link href={i.href}> {says(i)}", 2, 5)}
	h = []*Line{L(0, "<Link href={i.href}> inboxRepo(i), {says(i)}", 2, 6)}
	d = &levels.Data{Hunks: []levels.Hunk{{Os: 3, Oc: 0, Ns: 4, Nc: 1}}, H2B: levels.IntMap{2: 2, 3: 3, 5: 4, 6: 5}, P2B: levels.IntMap{}}
	AlignWording(ts.Lexicon, [][2][]*Line{{b, h}}, d, func(hh, bb *Line) bool { return hh != nil }, base, head)
	eq(t, b[0].Text, "<Link href={i.href}> {says(i)}")
	eq(t, h[0].Text, "<Link href={i.href}> inboxRepo(i), {says(i)}")

	// #291 discordPersonal: a key both returns hold stays on the head return, in its place
	base = []string{"", "return {", `  username: "Prehistoriq",`, "  content: `${line}`,", "  allowed_mentions: { parse: [] },", "}"}
	head = []string{"", "return {", `  username: "Prehistoriq",`, "  content: `${repo} ${line}`,", "  allowed_mentions: { parse: [] },", "}"}
	b = []*Line{L(0, "return message {username, content, allowed_mentions}", 2, 6)}
	h = []*Line{L(0, "return {content with repo, allowed_mentions}", 2, 6)}
	d = &levels.Data{Hunks: []levels.Hunk{{Os: 4, Oc: 1, Ns: 4, Nc: 1}}, H2B: levels.IntMap{2: 2, 3: 3, 5: 5, 6: 6}, P2B: levels.IntMap{4: 4}}
	AlignWording(ts.Lexicon, [][2][]*Line{{b, h}}, d, func(hh, bb *Line) bool { return hh != nil }, base, head)
	eq(t, h[0].Text, "return {username, content with repo, allowed_mentions}")

	// #291 emailOf: a value both returns list stays at the end of the head's list
	base = []string{"", "return {", "  to,", "  subject: notifySubject(line),", "  html,", "  text,", "  headers: mailHeaders(offUrl),", "}"}
	head = []string{"", "return {", "  to,", "  subject: `${repo} ${notifySubject(line)}`,", "  html,", "  text,", "  headers: mailHeaders(offUrl),", "}"}
	b = []*Line{L(0, "return to, notifySubject(line), html, text, headers", 2, 8)}
	h = []*Line{L(0, "return to, notifySubject(line) of repo, html, text", 2, 8)}
	d = &levels.Data{Hunks: []levels.Hunk{{Os: 4, Oc: 1, Ns: 4, Nc: 1}}, H2B: levels.IntMap{2: 2, 3: 3, 5: 5, 6: 6, 7: 7, 8: 8}, P2B: levels.IntMap{4: 4}}
	AlignWording(ts.Lexicon, [][2][]*Line{{b, h}}, d, func(hh, bb *Line) bool { return hh != nil }, base, head)
	eq(t, h[0].Text, "return to, notifySubject(line) of repo, html, text, headers")

	// a return the other side does not name it on gets no name added
	b = []*Line{L(0, "build mail with headers", 2, 8)}
	h = []*Line{L(0, "return to, notifySubject(line) of repo, html, text", 2, 8)}
	AlignWording(ts.Lexicon, [][2][]*Line{{b, h}}, d, func(hh, bb *Line) bool { return hh != nil }, base, head)
	eq(t, h[0].Text, "return to, notifySubject(line) of repo, html, text")
	_ = diff.Same
}

// The code inside a template string is code: a name added there is a change a line over it must show.
func TestTemplateNames(t *testing.T) {
	base := "    subject: notifySubject(line),"
	head := "    subject: `[${first.repo.owner}/${first.repo.name}] ${notifySubject(line)}`,"
	ctx := &Ctx{Lex: ts.Lexicon, Tag: "head", Changed: map[int]bool{1: true}, OtherNames: CodeNames(ts.Lexicon, base), OtherLits: names()}
	eq(t, ChangedTokens(ctx, []string{head}, 1, 1), []string{"first", "repo", "owner", "name"})
	if CodeNames(ts.Lexicon, "const s = `${a} // ${bcd}` // ${efg}").Has("efg") {
		t.Errorf("a comment's text is no code")
	}
}

// #298 installationClients: a repair wrote "…" into a head line over unchanged code; it reads as the base line
// does. A line over a deleted base line, or over changed code, keeps its own text.
func TestSameOverSameCode(t *testing.T) {
	b := []*Line{
		{Text: "held = empty map of installationId to pending token", S: 470, E: 473},
		{Text: "init doFetch, tokens, reader", S: 117, E: 124},
		{Text: "if had cached entry for installationId:", S: 493, E: 493},
	}
	h := []*Line{
		{Text: "held = empty map of … to pending token", S: 470, E: 473},
		{Text: "init doFetch, reader = null", S: 119, E: 125},
		{Text: "if had, wait for it:", S: 493, E: 493},
	}
	h2b := map[int]int{470: 470, 471: 471, 472: 472, 473: 473, 119: 117, 120: 118, 121: 119, 122: 120, 123: 122, 124: 123, 125: 124}
	added := map[int]bool{493: true}
	if n := SameOverSameCode([][2][]*Line{{b, h}}, h2b, added); n != 1 {
		t.Errorf("want one line set, got %d", n)
	}
	eq(t, h[0].Text, "held = empty map of installationId to pending token")
	eq(t, h[1].Text, "init doFetch, reader = null")
	eq(t, h[2].Text, "if had, wait for it:")

	// #291 ForYou: three lines over one code line each say a part of it; none takes another's text
	b = []*Line{{Text: `"For you"`, S: 133, E: 133}, {Text: "if count > 0:", S: 133, E: 133}}
	h = []*Line{{Text: `"For you"`, S: 134, E: 134}, {Text: "if count > 0:", S: 134, E: 134}, {Text: "<em> {count}", S: 134, E: 134}}
	if n := SameOverSameCode([][2][]*Line{{b, h}}, map[int]int{134: 133}, map[int]bool{}); n != 0 {
		t.Errorf("want no line set, got %d", n)
	}
	eq(t, h[1].Text, "if count > 0:")
	eq(t, h[2].Text, "<em> {count}")
}
