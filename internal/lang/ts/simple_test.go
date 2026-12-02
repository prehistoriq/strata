package ts

import (
	"testing"

	"github.com/prehistoriq/strata/internal/lang"
)

func TestSimplePhrase(t *testing.T) {
	for _, c := range []struct{ kind, code, want string }{
		{"run", "  const loading = useLoading();", "loading = useLoading()"},
		{"run", "const items = s.items ?? [];", "items = s.items ?? []"},
		{"run", "const c = await fetchProfile(u.id, u.token);", "c = fetchProfile(u.id, u.token)"},
		{"return", "return ready;", "return ready"},
		{"run", "let live = true;", "live = true"},
		{"run", "const [open, setOpen] = useState(false);", "[open, setOpen] = useState(false)"},
		{"run", "const here = `${a}/${b}`.toLowerCase();", ""},
		{"run", "const x = ok ? a : b;", ""},
		{"run", "const f = (a) => a + 1;", ""},
		{"run", "const raw = localStorage.getItem(key(user, page), withSomeOtherArgument);", ""},
		{"run", "a = 1; b = 2;", ""},
		{"run", "const x = f() // note", ""},
		{"run", "const n = 1 /* one */", ""},
		{"if", "x", ""},
	} {
		sl := &lang.Slot{Kind: c.kind, Code: c.code, S: 1, E: 1}
		if got := simplePhrase(sl); got != c.want {
			t.Errorf("%q: %q, want %q", c.code, got, c.want)
		}
	}
	if simplePhrase(&lang.Slot{Kind: "run", Code: "x = 1", S: 1, E: 2}) != "" {
		t.Error("a statement over two lines goes to the model")
	}
}
