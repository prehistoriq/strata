package model

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestArgsLean(t *testing.T) {
	a := Args("sonnet", SystemPrompt)
	for _, want := range []string{"--system-prompt", "--setting-sources", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence"} {
		if !slices.Contains(a, want) {
			t.Errorf("no %s in %v", want, a)
		}
	}
	if i := slices.Index(a, "--model"); i < 0 || a[i+1] != "sonnet" {
		t.Errorf("model not passed: %v", a)
	}
	if i := slices.Index(a, "--setting-sources"); a[i+1] != "" {
		t.Errorf("settings are read: %v", a)
	}
	if i := slices.Index(a, "--effort"); i < 0 || a[i+1] != "low" {
		t.Errorf("effort not low: %v", a)
	}
}

// The CLI runs with prompt caching off.
func TestAskNoCache(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"{\\\"result\\\":\\\"$DISABLE_PROMPT_CACHING\\\",\\\"total_cost_usd\\\":0}\"\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DISABLE_PROMPT_CACHING", "0") // Ask must override an inherited value
	a, err := (&Claude{Model: "haiku"}).Ask(context.Background(), Request{Prompt: "x"})
	if err != nil || a.Text != "1" {
		t.Errorf("got %q %v, want caching off", a.Text, err)
	}
}

// An answer the CLI marks as an error is tried again, then returned as an error, never as an answer.
func TestAskErrorAnswer(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "n")
	script := "#!/bin/sh\nn=$(cat " + count + " 2>/dev/null || echo 0); n=$((n+1)); echo $n > " + count + "\n" +
		"if [ \"$n\" -lt \"$OK_AT\" ]; then echo '{\"result\":\"API overloaded\",\"is_error\":true,\"total_cost_usd\":0}'; else echo '{\"result\":\"fine\",\"total_cost_usd\":0.01}'; fi\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := ErrorWait
	ErrorWait = time.Millisecond
	t.Cleanup(func() { ErrorWait = old })
	t.Setenv("OK_AT", "2")
	if a, _, err := NewSession(&Claude{}, nil).Ask("x"); err != nil || a != "fine" {
		t.Errorf("after one error answer: %q %v", a, err)
	}
	os.Remove(count)
	t.Setenv("OK_AT", "9")
	if a, _, err := NewSession(&Claude{}, nil).Ask("x"); err == nil || a != "" || !strings.Contains(err.Error(), "overloaded") {
		t.Errorf("error answers only: %q %v", a, err)
	}
}

// An error that asking again does not change (a prompt over the context) is not asked again.
func TestAskPermanentError(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "n")
	script := "#!/bin/sh\nn=$(cat " + count + " 2>/dev/null || echo 0); echo $((n+1)) > " + count + "\necho '{\"result\":\"Prompt is too long\",\"is_error\":true}'\n"
	os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := ErrorWait
	ErrorWait = time.Millisecond
	t.Cleanup(func() { ErrorWait = old })
	if _, _, err := NewSession(&Claude{}, nil).Ask("x"); err == nil {
		t.Fatal("no error")
	}
	if n, _ := os.ReadFile(count); strings.TrimSpace(string(n)) != "1" {
		t.Errorf("asked %s times", n)
	}
}

// The CLI reports an API error with exit status 1 and its result JSON on stdout: it is tried again like any error
// answer, and its text is the error.
func TestAskErrorExitOne(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "n")
	script := "#!/bin/sh\nn=$(cat " + count + " 2>/dev/null || echo 0); n=$((n+1)); echo $n > " + count + "\n" +
		"if [ \"$n\" -lt 2 ]; then echo '{\"result\":\"API overloaded\",\"is_error\":true}'; echo '[claude-code:api_error]' >&2; exit 1; fi\n" +
		"echo '{\"result\":\"fine\"}'\n"
	os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := ErrorWait
	ErrorWait = time.Millisecond
	t.Cleanup(func() { ErrorWait = old })
	if a, _, err := NewSession(&Claude{}, nil).Ask("x"); err != nil || a != "fine" {
		t.Errorf("after an exit-1 error answer: %q %v", a, err)
	}
}

func TestKeyForModel(t *testing.T) {
	base := Key("v1", "a", "b")
	if got := KeyFor(NewSession(&Claude{Model: "sonnet"}, nil), "v1", "a", "b"); got != base {
		t.Errorf("the default model changed the key: %s != %s", got, base)
	}
	if got := KeyFor(NewSession(&Claude{}, nil), "v1", "a", "b"); got != base {
		t.Errorf("an empty model changed the key: %s != %s", got, base)
	}
	opus := KeyFor(NewSession(&Claude{Model: "opus"}, nil), "v1", "a", "b")
	if opus != Key("v1", "model=opus", "a", "b") {
		t.Error("opus's key changed")
	}
	if or := KeyFor(NewSession(&OpenRouter{Model: "a/b"}, nil), "v1", "a", "b"); or == base || or == opus {
		t.Error("openrouter shares another model's key")
	}
	if haiku := KeyFor(NewSession(&Claude{Model: "haiku"}, nil), "v1", "a", "b"); haiku == opus {
		t.Error("two models share a key")
	}
}

// Errors that every call gets stop the session after one request (texts of CLI 2.1.333).
func TestClaudeFatal(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "n")
	script := "#!/bin/sh\necho x >> " + count + "\necho \"$ANSWER\"\nexit 1\n"
	os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, a := range []string{
		`{"is_error":true,"result":"Not logged in · Please run /login"}`,
		`{"is_error":true,"api_error_status":404,"result":"There's an issue with the selected model (x)."}`,
		`{"is_error":true,"api_error_status":401,"result":"nope"}`,
		`{"is_error":true,"result":"You've hit your session limit · resets 3pm"}`,
		`{"is_error":true,"result":"Claude usage limit reached"}`,
	} {
		os.Remove(count)
		t.Setenv("ANSWER", a)
		s := NewSession(&Claude{}, nil)
		s.Ask("x")
		s.Ask("y")
		if n, _ := os.ReadFile(count); s.Fatal() == nil || strings.Count(string(n), "x") != 1 {
			t.Errorf("%s: fatal %v, asked %q", a, s.Fatal(), n)
		}
	}
	for _, c := range []struct {
		text   string
		status int
		want   Kind
	}{
		{"Overloaded", 529, Transient},
		{"API Error: rate limited", 429, Transient},
		{"API Error: Server is temporarily limiting requests (not your usage limit) · x", 429, Transient},
		{"API Error: Opus's safeguards flagged this message (https://x).", 0, Bad},
		{"API Error: Opus can't help with this. Start a new session to continue.", 0, Bad},
		{"The model has reached its context window limit.", 0, Bad},
		{"You've reached your Opus limit · resets 3pm", 429, Fatal},
		{"You're out of usage credits · resets 3pm", 429, Fatal},
		{"You're out of extra usage", 429, Fatal},
		{"Your org is out of usage · contact your admin", 429, Fatal},
		{"Your seat type doesn't include usage", 429, Fatal},
		{"Your usage allocation has been disabled by your admin", 429, Fatal},
		{"Fable 5 requires usage credits.", 429, Fatal},
		{"Your credit balance is too low", 400, Fatal},
		{"Your ANTHROPIC_API_KEY belongs to a disabled organization", 400, Fatal},
		{"Prompt is too long", 400, Bad},
		{"some invalid request", 400, Bad},
		{"Claude's response exceeded the 32000 output token maximum", 0, Bad},
		{"Output blocked by content filtering policy", 0, Bad},
	} {
		if k := claudeKind(c.text, c.status); k != c.want {
			t.Errorf("%s: %v, want %v", c.text, k, c.want)
		}
	}
}

// Without the CLI, the session stops; a CLI that takes too long is stopped, and its cost is unknown.
func TestClaudeNoCLIAndTimeout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	s := NewSession(&Claude{}, nil)
	if s.Ask("x"); s.Fatal() == nil {
		t.Error("no CLI is not fatal")
	}
	os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/no/such/shell\n"), 0o755)
	s = NewSession(&Claude{}, nil)
	if s.Ask("x"); s.Fatal() == nil || s.Unpriced() {
		t.Errorf("a CLI that does not start: fatal %v, unpriced %v", s.Fatal(), s.Unpriced())
	}
	os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nexec /bin/sleep 5\n"), 0o755)
	old := CallTimeout
	CallTimeout = 50 * time.Millisecond
	t.Cleanup(func() { CallTimeout = old })
	s = NewSession(&Claude{}, nil)
	if _, _, err := s.Ask("x"); !errors.Is(err, context.DeadlineExceeded) || !s.Unpriced() || s.Outage() == nil || s.Calls() != 1 {
		t.Errorf("%v, unpriced %v, outage %v", err, s.Unpriced(), s.Outage())
	}
}

// A child of the CLI that keeps a pipe open does not cost the answer.
func TestClaudeOpenPipe(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nsleep 2 &\necho '{\"result\":\"fine\"}'\n"), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := pipeWait
	pipeWait = 50 * time.Millisecond
	t.Cleanup(func() { pipeWait = old })
	if a, err := (&Claude{}).Ask(context.Background(), Request{}); err != nil || a.Text != "fine" {
		t.Errorf("%q %v", a.Text, err)
	}
}

// A CLI that does not know a flag of Args stops the build at once instead of retrying every prompt.
func TestAskUnknownOption(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"error: unknown option '--effort'\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, err := (&Claude{Model: "haiku"}).Ask(context.Background(), Request{Prompt: "x"})
	var e *Error
	if !errors.As(err, &e) || e.Kind != Fatal || e.Began {
		t.Errorf("got %v, want Fatal before any API call", err)
	}
}
