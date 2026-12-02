package ts

import "testing"

func TestNames(t *testing.T) {
	src := `import { statSync } from "node:fs"
async function refresh(params, clock = Date.now) {
  const fail = (step, e) => summary.errors.push(step)
  try {
    const listed = await remote.listChangesSince(since)
    if (listed.truncated) fail("changes", e)
  } catch (e) {}
  for (const i of queue) {
    if (old) {
      const listed = await client.listItems()
      store(listed)
    }
  }
  let count = 0
  count = 5
  statSync(x)
  clock()
  live.loadUsers()
  return <Plus toggle={({ open, toggle }) => { if (!open) toggle() }} />
}`
	S, err := Parse("a.tsx", src)
	if err != nil {
		t.Fatal(err)
	}
	N := S.Names()
	ref := func(name string, line int) (int, bool) {
		for _, r := range N.Refs {
			if r.Name == name && r.Line == line {
				return r.Decl, true
			}
		}
		return 0, false
	}
	decl := func(name string, line int) int {
		for i, b := range N.Bindings {
			if b.Name == name && b.Line == line {
				return i
			}
		}
		t.Fatalf("no binding %s at %d", name, line)
		return -1
	}
	cases := []struct {
		name     string
		line     int
		declLine int // 0: unresolved
	}{
		{"listed", 6, 5},   // the try block's own listed
		{"listed", 11, 10}, // the inner block's listed, not line 5's
		{"fail", 6, 3},     // the local helper
		{"count", 15, 14},  // a write to the let
		{"statSync", 16, 1},
		{"clock", 17, 2}, // a parameter
		{"toggle", 19, 19},
		{"remote", 5, 0}, // not declared in the file
	}
	for _, c := range cases {
		got, ok := ref(c.name, c.line)
		if !ok {
			t.Errorf("no use of %s at line %d", c.name, c.line)
			continue
		}
		want := -1
		if c.declLine > 0 {
			want = decl(c.name, c.declLine)
		}
		if got != want {
			t.Errorf("%s at %d resolves to %d, want %d", c.name, c.line, got, want)
		}
	}
	b := N.Bindings[decl("fail", 3)]
	if !b.Func || b.Kind != "const" || b.FnS != 2 {
		t.Errorf("fail: %+v", b)
	}
	if b := N.Bindings[decl("clock", 2)]; b.Kind != "param" {
		t.Errorf("clock: %+v", b)
	}
	if b := N.Bindings[decl("statSync", 1)]; b.Module != "node:fs" {
		t.Errorf("statSync: %+v", b)
	}
	found := false
	for _, r := range N.Refs {
		if r.Name == "loadUsers" && r.Member && r.Call {
			found = true
		}
		if r.Name == "count" && r.Line == 15 && !r.Write {
			t.Error("count = 5 is not a write")
		}
	}
	if !found {
		t.Error("live.loadUsers() is not a member call")
	}
}

func TestTypeBindings(t *testing.T) {
	src := `import { x } from "./x"

type LatestPost = {
  id: string
}

export interface PostStore {
  get(): LatestPost
}

export const enum Color {
  Red,
  Blue,
}

export function postStore(): PostStore {
  type Local = number
  return { get: () => ({ id: String(Color.Red) }) }
}`
	S, err := Parse("a.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	N := S.Names()
	cases := []struct {
		name, kind   string
		line, ds, de int
		scopeS       int
	}{
		{"LatestPost", "type", 3, 3, 5, 1},
		{"PostStore", "interface", 7, 7, 9, 1},
		{"Color", "enum", 11, 11, 14, 1},
		{"Local", "type", 17, 17, 17, 16}, // visible in the function's block only
	}
	at := map[string]int{}
	for _, c := range cases {
		i := -1
		for k, b := range N.Bindings {
			if b.Name == c.name {
				i = k
			}
		}
		if i < 0 {
			t.Errorf("no binding %s", c.name)
			continue
		}
		at[c.name] = i
		b := N.Bindings[i]
		if b.Kind != c.kind || b.Line != c.line || b.DS != c.ds || b.DE != c.de || b.S != c.scopeS || b.Func || b.Text != c.name+" " {
			t.Errorf("%s: %+v", c.name, b)
		}
	}
	colors := 0
	for _, r := range N.Refs {
		if r.Name == "Color" {
			colors++
			if r.Decl != at["Color"] {
				t.Errorf("Color.Red resolves to %d, want the enum %d", r.Decl, at["Color"])
			}
		}
		if r.Name == "LatestPost" || r.Name == "PostStore" || r.Name == "Local" {
			t.Errorf("a type use is a ref: %+v", r)
		}
	}
	if colors != 1 {
		t.Errorf("%d uses of Color, want 1 (Color.Red)", colors)
	}
}

func TestTypeDoesNotTakeValueUses(t *testing.T) {
	src := `export type User = { id: string }
export const User = makeUser()
interface Store { n: number }
class Store {}
function f(u: User) { new Store(); return User.parse(u) }`
	S, err := Parse("a.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	N := S.Names()
	seen := map[string]int{}
	for _, r := range N.Refs {
		if r.Name != "User" && r.Name != "Store" {
			continue
		}
		seen[r.Name]++
		if r.Decl < 0 {
			t.Errorf("%s at %d is unresolved", r.Name, r.Line)
			continue
		}
		if b := N.Bindings[r.Decl]; b.Kind != "const" && b.Kind != "class" {
			t.Errorf("%s at %d resolves to the %s on line %d, want the value", r.Name, r.Line, b.Kind, b.Line)
		}
	}
	// "u: User" is a type position, not a use
	if seen["User"] != 1 || seen["Store"] != 1 {
		t.Errorf("uses %v, want one User (User.parse) and one Store (new Store)", seen)
	}
}
