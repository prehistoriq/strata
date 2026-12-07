package engine

import (
	"strings"
	"testing"

	"github.com/prehistoriq/strata/internal/lang/ts"
)

func TestInventedCalls(t *testing.T) {
	// #291 emailOf: mail is a value, and the function returns an object; it calls notifySubject and mailHeaders
	code := []string{
		"  const mail = `mailto:${to}`",
		"  return {",
		"    to,",
		"    subject: `[${first.repo.owner}/${first.repo.name}] ${notifySubject(line)}`,",
		"    headers: mailHeaders(offUrl),",
		"  }",
	}
	eq(t, InventedCalls(ts.Lexicon, "return mail(notifySubject, line, html, text)", code), []string{"mail"})
	eq(t, InventedCalls(ts.Lexicon, "return {to, subject: [owner/name] notifySubject(line), headers}", code), []string(nil))
	eq(t, InventedCalls(ts.Lexicon, `return b of v5 (v9), "say(x)"`, code), []string(nil))
	eq(t, InventedCalls(ts.Lexicon, "if (to) return x", code), []string(nil))
	// a component counts as a call, and so does an optional call
	eq(t, InventedCalls(ts.Lexicon, "Ago(i.at), onDone(x)", []string{"<Ago date={i.at} />", "onDone?.(x)"}), []string(nil))
}

func TestInventedKeys(t *testing.T) {
	// #291 discordPersonal: repo is only inside the content string
	code := []string{
		"  return {",
		`    username: "Prehistoriq",`,
		"    content: `<@${discordId}> ${repo} · ${discordText(line)}`,",
		"    allowed_mentions: { parse: [], users: [discordId] },",
		"  }",
	}
	eq(t, InventedKeys(ts.Lexicon, "return {repo, content, allowed_mentions}", code), []string{"repo"})
	eq(t, InventedKeys(ts.Lexicon, "return {username, content: repo · line, allowed_mentions}", code), []string(nil))
	eq(t, InventedKeys(ts.Lexicon, "{ line, url } = lineOf(rows)", []string{"const { line, url } = lineOf(rows)"}), []string(nil))
	eq(t, InventedKeys(ts.Lexicon, "content: ${repo} first", code), []string(nil))
}

func TestDropKey(t *testing.T) {
	eq(t, dropKey("return {repo, content, allowed_mentions}", "repo"), "return {content, allowed_mentions}")
	eq(t, dropKey("return {content, repo, allowed_mentions}", "repo"), "return {content, allowed_mentions}")
	eq(t, dropKey("return {content, repo}", "repo"), "return {content}")
	eq(t, dropKey("return {content, repo: x · y}", "repo"), "return {content}")
	eq(t, dropKey("say ${repo} in {repo, line}", "repo"), "say ${repo} in {line}")
}

func TestOutOfOrder(t *testing.T) {
	// #291 ForYou: the code puts the repository before why(i)
	code := []string{"<span className=\"d-wait-why\">", "  {inboxRepo(i)} · {why(i)} · <Ago date={i.at} />", "</span>"}
	a, b := OutOfOrder(ts.Lexicon, "<span> why(i), inboxRepo(i), <Ago>", code)
	if a != "why" || b != "inboxRepo" {
		t.Errorf("got %q %q", a, b)
	}
	if a, _ := OutOfOrder(ts.Lexicon, "<span> inboxRepo(i) · why(i) · <Ago>", code); a != "" {
		t.Errorf("the code's order failed: %q", a)
	}
	if a, _ := OutOfOrder(ts.Lexicon, "why(i) then inboxRepo(i)", code); a != "" {
		t.Errorf("a row that is no element was checked: %q", a)
	}
}

func TestInventedValues(t *testing.T) {
	// #291 discordPersonal: username is "Prehistoriq"; repo is only inside the content string
	code := []string{
		"  return {",
		`    username: "Prehistoriq",`,
		"    content: `<@${discordId}> ${repo} · ${discordText(line)}`,",
		"    allowed_mentions: { parse: [], users: [discordId] },",
		"  }",
	}
	eq(t, InventedValues(ts.Lexicon, "return {username: repo, content, allowed_mentions}", code), [][2]string{{"username", "repo"}})
	eq(t, InventedValues(ts.Lexicon, `return {username: "Prehistoriq", content: repo · line}`, code), [][2]string(nil))
	eq(t, InventedValues(ts.Lexicon, "return {allowed_mentions: discordId}", code), [][2]string(nil))
	eq(t, InventedValues(ts.Lexicon, "{at: i.at}", []string{"<Ago at={i.at} />", "x = {at: i.at}"}), [][2]string(nil))
	eq(t, dropValue("return {username: repo, content}", "username", "repo"), "return {username, content}")
}

func TestInventedArgs(t *testing.T) {
	// #291 emailOf: notifySubject is called with line; repo and owner are only in the subject's prefix
	code := []string{
		"  const { line, url } = lineOf(rows, publicUrl)",
		"  return {",
		"    subject: `[${first.repo.owner}/${first.repo.name}] ${notifySubject(line)}`,",
		"  }",
	}
	eq(t, InventedArgs(ts.Lexicon, "return notifySubject(repo, owner), line as mail", code), [][3]string{{"notifySubject", "repo, owner", "line"}})
	eq(t, InventedArgs(ts.Lexicon, "subject = repo, then notifySubject(line)", code), [][3]string(nil))
	eq(t, InventedArgs(ts.Lexicon, "line, url = lineOf(rows, …)", code), [][3]string(nil))
	eq(t, InventedArgs(ts.Lexicon, "line, url = lineOf(…)", code), [][3]string(nil))
	// words may stand for an argument they describe; a left-out one is not the code's call
	eq(t, InventedArgs(ts.Lexicon, "line, url = lineOf(rows, the public url)", code), [][3]string(nil))
	eq(t, InventedArgs(ts.Lexicon, "line, url = lineOf(the public url, rows)", code), [][3]string{{"lineOf", "the public url, rows", "rows, publicUrl"}})
	eq(t, InventedArgs(ts.Lexicon, "line, url = lineOf(rows)", code), [][3]string{{"lineOf", "rows", "rows, publicUrl"}})
	eq(t, elideArgs("return notifySubject(repo, owner), line", "notifySubject", "repo, owner", code), "return notifySubject(…), line")
	eq(t, elideArgs("lineOf(rows)", "lineOf", "rows", code), "lineOf(rows, …)")
}

func TestInventedArgsShape(t *testing.T) {
	// the audit's calls: each shows other arguments than the code passes
	code := []string{
		"  const pasted = usePasted(params.get(\"state\") === \"picture\")",
		"  const now = useRef(latest)",
		"  onAt={(sha) => setGo({ sha })}",
		"  <time>{ago(d, now ?? Date.now(), tz)}</time>",
		"  const run = to && runs.find((r) => r.id === to.run)",
		"  const [signed, setSigned] = useState<Record<string, string>>()",
		"  document.getElementById(`v-${go.sha}`)",
		"  const heart = react('PUT', \"heart\")",
		"  const repo = repoLabel(rows[0]!.repo)",
		"  function request(token: string | null, path?: string): Promise<R> {",
		"  async function graphql(token: string, vars: Record<string, unknown>) {",
	}
	bad := []string{`usePasted("picture")`, "useRef(latest, choose = setChosen)", "setGo(sha)", "ago(d, tz)", "runs.find(to.run)", "useState(signed urls by key)"}
	for _, b := range bad {
		if len(InventedArgs(ts.Lexicon, b, code)) != 1 {
			t.Errorf("%s: want one invented call", b)
		}
	}
	eq(t, elideArgs("x = ago(d, tz)", "ago", "d, tz", code), "x = ago(d, …)")
	good := []string{`usePasted(params.get('state') === 'picture')`, "useRef(latest)", "setGo({sha})", "ago(d, …, tz)", "ago(…)", "runs.find(…)", "useState()", "pasted = usePasted(…)",
		"getElementById(v-go.sha)", "react(PUT, heart)", "repoLabel(rows[0].repo)", "request(token, path)", "graphql(token, vars)"}
	for _, g := range good {
		eq(t, InventedArgs(ts.Lexicon, g, code), [][3]string(nil))
	}
}

func TestRepairElidesArgsHoldingAKey(t *testing.T) {
	// #301 PullMiddle: the shown arguments hold "head: pull.head_sha", which once read as a key-value problem, so
	// the arguments the code does not pass stayed on the line
	code := []string{
		"  const latest = {",
		"    head: pull.head_sha,",
		"    choose: setChosen,",
		"  }",
		"  const now = useRef(latest)",
	}
	all := strings.Join(code, "\n")
	S := &side{tag: "head", lines: code, ctx: &Ctx{Lex: ts.Lexicon, Tag: "head", Changed: map[int]bool{}, FnNames: CodeNames(ts.Lexicon, all), FileNames: RawNames(all)}}
	l := &Line{Text: "useRef({head: pull.head_sha, choose: setChosen})", S: 1, E: 5}
	// and the name the ref goes to is the code's, not the object's
	l2 := &Line{Text: "latest = useRef({ runs, …, head: pull.head_sha, choose: setChosen })", S: 1, E: 5}
	(&run{}).repair(S, [3][]*Line{{l, l2}, nil, nil})
	eq(t, l.Text, "useRef(…)")
	eq(t, l2.Text, "now = useRef(…)")
}

func TestFixedAttrValues(t *testing.T) {
	code := []string{"<time", "  className={className ? `k-ago ${className}` : \"k-ago\"}", "  dateTime={d.toISOString()}", ">"}
	eq(t, FixedAttrValues(ts.Lexicon, `<time className="k-ago"> ago(d)`, code), [][3]string{{"className", `"k-ago"`, "className ? `k-ago ${className}` : \"k-ago\""}})
	eq(t, FixedAttrValues(ts.Lexicon, `<time className=["k-ago"]> ago(d)`, code), [][3]string{{"className", `["k-ago"]`, "className ? `k-ago ${className}` : \"k-ago\""}})
	// the value the code writes, as a string or a constant template, is the value shown
	eq(t, len(FixedAttrValues(ts.Lexicon, `<time className="k-ago">`, []string{`<time className="k-ago">`})), 0)
	eq(t, len(FixedAttrValues(ts.Lexicon, `<time className="k-ago">`, []string{"<time className={`k-ago`}>"})), 0)
	// an attribute the code does not write is for other checks
	eq(t, len(FixedAttrValues(ts.Lexicon, `<time title="x">`, code)), 0)
	// #302 PullTop: a word from a string in the value is no value the code gives
	top := []string{"<Top", "  faces={", "    <>", `      {none && <span className="hx-face-none">No one assigned</span>}`, "      {reviewers.map((r) => <Face r={r} />)}", "    </>", "  }", "  note={said || undefined}", "/>"}
	eq(t, FixedAttrValues(ts.Lexicon, "<Top faces=one note=said>", top), [][3]string{{"faces", "one", "<> {none && <span className=\"hx-face-none\">No one assigne…"}})
	eq(t, len(FixedAttrValues(ts.Lexicon, "<Top faces=Face note=said>", top)), 0)
	code = append(code, "{ago(d)}")
	p := honestProblems(ts.Lexicon, `return <time className="k-ago"> ago(d)`, code)
	eq(t, len(p) == 1 && reAttrValProblem.MatchString(p[0]), true)
}

// "uses one" over code that has one only in the text it shows reads as a value named one (ShapeTop, PR 302).
func TestTextOnlyUses(t *testing.T) {
	x := ts.Language.Lexicon()
	code := []string{
		`      faces={`,
		`        {!shape.assignees.length && (`,
		`          <span className="hx-face-none">No one on it</span>`,
		`        )}`,
		`      }`,
	}
	got := TextOnlyUses(x, `<Top faces={uses one, "hx-face-none"}>`, code)
	if len(got) != 1 || got[0] != [2]string{"one", "No one on it"} {
		t.Fatalf("got %v, want one in \"No one on it\"", got)
	}
	if got := TextOnlyUses(x, `<Top faces={uses shape, assignees}>`, code); len(got) != 0 {
		t.Errorf("names the code uses are fine, got %v", got)
	}
	ps := honestProblems(x, `<Top faces={uses one, "hx-face-none"}>`, code)
	r := &run{}
	l := &Line{Text: `<Top faces={uses one, "hx-face-none"}>`}
	for _, p := range ps {
		r.fixOwn(nil, l, p)
	}
	if l.Text != `<Top faces={"No one on it", "hx-face-none"}>` {
		t.Errorf("repaired to %q", l.Text)
	}
}
