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
