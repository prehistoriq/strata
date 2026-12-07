package engine

import (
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
	eq(t, InventedArgs(ts.Lexicon, "return notifySubject(repo, owner), line as mail", code), [][2]string{{"notifySubject", "repo"}, {"notifySubject", "owner"}})
	eq(t, InventedArgs(ts.Lexicon, "subject = repo, then notifySubject(line)", code), [][2]string(nil))
	eq(t, InventedArgs(ts.Lexicon, "line, url = lineOf(rows, the public url)", code), [][2]string(nil))
	eq(t, InventedArgs(ts.Lexicon, "line, url = lineOf(rows)", code), [][2]string(nil))
	eq(t, dropArg("return notifySubject(repo, owner), line", "notifySubject", "repo"), "return notifySubject(owner), line")
	eq(t, dropArg("return notifySubject(owner), line", "notifySubject", "owner"), "return notifySubject(…), line")
}

func TestInventedArgsReceiver(t *testing.T) {
	// #291 emailOf: the lines are joined as a method of the array
	code := []string{"  const text = [", "    headline,", "    facts,", "    `${actOf(first)}: ${url}`,", "  ].join(\"\\n\")"}
	eq(t, InventedArgs(ts.Lexicon, "text = join(headline, facts, act)", code), [][2]string(nil))
	eq(t, InventedArgs(ts.Lexicon, "text = join(headline, owner)", code), [][2]string{{"join", "owner"}})
	eq(t, receiver("x = rows.map((r) => r.id)."), "rows.map((r) => r.id)")
	eq(t, receiver("x = a?."), "a")
	eq(t, receiver("x = f("), "")
	// a camelCase part names its word; a longer word does not
	eq(t, hasRef("actOf(first)", "act"), true)
	eq(t, hasRef("repository", "repo"), false)
}
