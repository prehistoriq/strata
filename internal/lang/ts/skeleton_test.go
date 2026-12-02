package ts

import (
	"reflect"
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/lang"
)

func slotsOf(t *testing.T, src, name, file string) []*lang.Slot {
	t.Helper()
	S, err := Parse(file, src)
	if err != nil {
		t.Fatal(err)
	}
	var fn *lang.Fn
	if name == "" {
		fs := S.Funcs()
		if len(fs) == 0 {
			t.Fatal("no function")
		}
		fn = fs[0]
	} else {
		fn = S.Find(name)
	}
	if fn == nil {
		t.Fatalf("%s not found", name)
	}
	return S.Skeleton(fn, nil)
}

func shape(sl []*lang.Slot) []string {
	var out []string
	for _, s := range sl {
		out = append(out, strings.Repeat("  ", s.Depth-1)+s.Kind)
	}
	return out
}

func rendered(sl []*lang.Slot) []string {
	var out []string
	for _, s := range sl {
		out = append(out, strings.Repeat("  ", s.Depth-1)+lang.Render(s))
	}
	return out
}

func eq(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func TestGuard(t *testing.T) {
	sl := slotsOf(t, "function f(x) {\n  if (!x) throw new Error(\"no x\")\n  return x\n}", "", "test.ts")
	eq(t, shape(sl), []string{"guard", "return"})
	eq(t, sl[0].Exit, "throw")
	eq(t, sl[1].Text, "return x")
	sl = slotsOf(t, "function f(m) {\n  if (m.failed) {\n    if (late()) throw new Error(\"late\")\n    throw new Error(\"failed\")\n  }\n}", "", "test.ts")
	eq(t, shape(sl), []string{"guard"})
	eq(t, []int{sl[0].S, sl[0].E}, []int{2, 5})
}

func TestShapes(t *testing.T) {
	sl := slotsOf(t, "function f(a) {\n  if (a === 1) {\n    one()\n  } else if (a === 2) {\n    two()\n  } else {\n    other()\n  }\n}", "", "test.ts")
	eq(t, shape(sl), []string{"if", "  run", "elseif", "  run", "else", "  run"})
	sl = slotsOf(t, "function f(xs) {\n  for (const x of xs) {\n    try {\n      use(x)\n    } catch {\n      skip(x)\n    }\n  }\n}", "", "test.ts")
	eq(t, shape(sl), []string{"loop", "  try", "    run", "  catch", "    run"})
	sl = slotsOf(t, "function f(inner) {\n  const call = (model, context) => {\n    const a = 1\n    const b = 2\n    const c = 3\n    return a + b + c\n  }\n  return call\n}", "", "test.ts")
	eq(t, shape(sl), []string{"host", "  run", "  return", "return"})
	eq(t, sl[0].Single, true)
	sl = slotsOf(t, "function f(p) {\n  p.then(\n    (v) => {\n      a(v)\n      b(v)\n      c(v)\n      d(v)\n    },\n    (e) => {\n      log(e)\n      x(e)\n      y(e)\n      z(e)\n    },\n  )\n}", "", "test.ts")
	eq(t, shape(sl), []string{"host", "  fnhead", "    run", "  fnhead", "    run"})
	if !strings.Contains(sl[1].Text, "then ok callback(v):") {
		t.Fatal(sl[1].Text)
	}
	sl = slotsOf(t, "function f() {\n  let value: string\n  value = read()\n  return value\n}", "", "test.ts")
	eq(t, shape(sl), []string{"run", "return"})
	eq(t, sl[0].S, 2)
	sl = slotsOf(t, "function f() {\n  a()\n  b()\n\n  c()\n  d()\n  e()\n  g()\n  h()\n}", "", "test.ts")
	var r [][2]int
	for _, s := range sl {
		r = append(r, [2]int{s.S, s.E})
	}
	eq(t, r, [][2]int{{2, 3}, {5, 8}, {9, 9}})
}

func TestRender(t *testing.T) {
	eq(t, lang.Render(&lang.Slot{Kind: "guard", Phrase: "past deadline", HasPhrase: true, Exit: "throw"}), "if past deadline: throw")
	eq(t, lang.Render(&lang.Slot{Kind: "loop", Phrase: "attempt in 1..maxAttempts", HasPhrase: true}), "for attempt in 1..maxAttempts:")
	eq(t, lang.Render(&lang.Slot{Kind: "host", Phrase: "on result", HasPhrase: true, Single: true}), "on result:")
}

func TestOtherShapes(t *testing.T) {
	sl := slotsOf(t, "class Agents {\n  other() { return 1 }\n  async open(id) {\n    if (!id) throw new Error(\"no id\")\n    return id\n  }\n}", "Agents.open", "test.ts")
	eq(t, shape(sl), []string{"guard", "return"})
	sl = slotsOf(t, "export const load = async (id) => {\n  const row = await get(id)\n  if (!row) return null\n  return row\n}", "load", "test.ts")
	eq(t, shape(sl), []string{"run", "guard", "return"})
	eq(t, sl[1].Exit, "return null")
	sl = slotsOf(t, "export const twice = (x) => x * 2", "twice", "test.ts")
	eq(t, shape(sl), []string{"return"})
}

func TestComponent(t *testing.T) {
	src := `function Pane({ post, author }) {
  const [comments] = useComments(post.id)
  if (!post) return <Empty />
  return (
    <>
      <Header post={post} author={author} className="x" />
      {comments.data && <Banner postId={post.id} />}
      {!comments.data ? (
        <Loading label="Loading…" />
      ) : (
        <List>
          {comments.data.rows.map((row) => (
            <Row key={row.id} row={row} />
          ))}
        </List>
      )}
      <Title>Comments</Title>
    </>
  )
}`
	sl := slotsOf(t, src, "Pane", "test.tsx")
	eq(t, sl[1].Exit, "return <Empty>")
	eq(t, rendered(sl)[2:], []string{
		"return:",
		"  <Header post author>",
		"  if comments.data:",
		"    <Banner postId={post.id}>",
		"  if !comments.data:",
		`    <Loading label="Loading…">`,
		"  else:",
		"    <List>",
		"      for each row in comments.data.rows:",
		"        <Row row>",
		`  <Title> "Comments"`,
	})
}

func TestEffect(t *testing.T) {
	src := `function C() {
  useEffect(() => {
    if (done.current) return
    done.current = true
    void (async () => {
      try {
        await sync()
      } catch (e) {
        setError(e)
      }
    })()
  }, [sync])
  return <Full />
}`
	sl := slotsOf(t, src, "C", "test.tsx")
	eq(t, shape(sl), []string{"host", "  guard", "  run", "  host", "    try", "      run", "    catch", "      run", "tail", "jsxreturn", "  jsx"})
	eq(t, lang.Render(sl[8]), "… [sync])")
}

func TestFuncNames(t *testing.T) {
	src := `/** doc */
export async function a(x, { y, z }) { return 1 }
const b = (q) => { return q }
class K { private async m(n) { return n } get g() { return 1 } }
const o = { fetch(req) { return 1 }, run: async () => 2 }
export default { async fetch(r) { return r } }
describe("suite", () => {
  it("works", () => {
    expect(1).toBe(1)
  })
})
app.get("/x", async (c) => {
  return c
})
`
	S, err := Parse("test.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	var names, sigs []string
	for _, f := range S.Funcs() {
		names = append(names, f.Name)
		sigs = append(sigs, f.Sig)
	}
	eq(t, names, []string{"a", "b", "K.m", "K.g", "o.fetch", "o.run", "default.fetch", `describe("suite").it("works")`, `app.get("/x")`})
	eq(t, sigs[0], "async function a(x, { y, z })")
	eq(t, sigs[1], "const b = (q) =>")
	eq(t, sigs[2], "private async method K.m(n)")
	eq(t, S.Find("a").S, 1) // the doc comment belongs to the function
}

// TestRepeatedNames: a name that comes again in one file gets #2, #3, so a file and a name find one function
// everywhere (discovery, the stored build, the JSON ids).
func TestRepeatedNames(t *testing.T) {
	src := `function f() { return 1 }
function f() { return 2 }
class K { get x() { return 1 } set x(v) { } }
describe("s", () => {
  it("works", () => { expect(1).toBe(1) })
  it("works", () => { expect(2).toBe(2) })
})
`
	S, err := Parse("test.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range S.Funcs() {
		names = append(names, f.Name)
	}
	eq(t, names, []string{"f", "f#2", "K.x", "K.x#2", `describe("s").it("works")`, `describe("s").it("works")#2`})
	eq(t, S.Find("f#2").S, 2)
}

func TestLabeledLoop(t *testing.T) {
	sl := slotsOf(t, "function f(xs) {\n  OUTER: for (const x of xs) {\n    if (x) continue OUTER\n    use(x)\n  }\n}", "", "test.ts")
	eq(t, shape(sl), []string{"loop", "  guard", "  run"})
	if !strings.Contains(sl[0].Code, "OUTER") {
		t.Fatal(sl[0].Code)
	}
}

func TestCallbackSig(t *testing.T) {
	S, _ := Parse("t.ts", "describe(\"a.b\", () => {\n  it(\"works\", async (x) => {\n    run(x)\n  })\n  beforeEach(() => {\n    setup()\n  })\n})\n")
	var sigs []string
	for _, f := range S.Funcs() {
		sigs = append(sigs, f.Sig)
	}
	eq(t, sigs, []string{`it("works", async (x) =>`, `beforeEach(() =>`})
}

func TestCurriedTestName(t *testing.T) {
	S, _ := Parse("t.tsx", "describe(\"d\", () => {\n  it.each([\n    [1, 2],\n  ])(\"adds %s\", (a) => {\n    expect(a).toBe(1)\n  })\n})\n")
	eq(t, S.Funcs()[0].Name, `describe("d").it.each(…)("adds %s")`)
}

func TestGuardNamesWhatItReturns(t *testing.T) {
	src := `export async function a(rq, b, res) {
  if (!isObject(b)) return fail(400, "body must be an object of preferences")
  if (res.status === 204) {
    return { status: "204", headers: convertHeaders(res.headers) }
  }
  if (x) return new Response(null, { status: 204, headers: responseInit })
  if (y) return await decodeBase64(requestBody.data, someOtherLongArgument)
  if (z) return
  return 1
}`
	var exits []string
	for _, s := range slotsOf(t, src, "", "a.ts") {
		if s.Kind == "guard" {
			exits = append(exits, s.Exit)
		}
	}
	eq(t, exits, []string{"return fail", "return {status, headers}", "return new Response", "return decodeBase64", "return"})
}
