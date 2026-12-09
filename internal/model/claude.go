package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// pipeWait is how long a child of the CLI may hold its pipes open after the CLI ended, or was killed.
var pipeWait = 5 * time.Second

// Claude runs `claude -p`. It uses the user's own login; no API key is needed.
type Claude struct {
	Model string // sonnet, opus, haiku, or a model id
	Dir   string // the folder the CLI runs in (so no project instructions are read)
}

// Name is the model without a provider: Claude is the default one.
func (c *Claude) Name() string {
	if c.Model == "" {
		return DefaultModel
	}
	return c.Model
}

// Key is empty for the default model (see KeyFor).
func (c *Claude) Key() string {
	if c.Name() == DefaultModel {
		return ""
	}
	return c.Model
}

// Args are the CLI arguments for one call: no tools, no saved session, JSON out, and a lean start: no Claude Code
// system prompt, no settings, MCP servers or slash commands (about 2 s and 30k input tokens less per call).
// Low effort halves Haiku's thinking, which was most of its output and its latency, at the same rule pass rate.
// It applies to every model; only Haiku was measured.
func Args(model, system string) []string {
	return []string{"-p", "--model", model, "--tools", "", "--no-session-persistence", "--output-format", "json",
		"--system-prompt", system, "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
		"--effort", "low"}
}

// noCache turns off prompt caching: every prompt differs, so the cache is written at twice the input price and never read.
const noCache = "DISABLE_PROMPT_CACHING=1"

// claudeFatal are the parts of the CLI's messages (2.1.333) about an error that every call gets: no login or key, no
// credit, a limit of the plan, no such model. claudeBad are those about one prompt.
var (
	claudeFatal = []string{"credit balance", "invalid api key", "disabled organization", "not logged in", "please run /login", "oauth token",
		"issue with the selected model", "usage limit", "spend limit", "session limit", "you've hit your", "you've reached your",
		"out of usage", "out of extra usage", "usage credits", "seat type doesn't include", "usage allocation has been disabled"}
	claudeBad = []string{"prompt is too long", "request too large", "context window limit", "output token maximum", "content filter",
		"safeguards flagged", "can't help with this"}
)

// claudeKind is what an answer the CLI marks as an error means; status is the API's, 0 when the CLI does not say.
func claudeKind(s string, status int) Kind {
	l := strings.ToLower(s)
	has := func(part string) bool { return strings.Contains(l, part) }
	switch {
	case has("not your usage limit"): // a throttle that passes
		return Transient
	case slices.ContainsFunc(claudeBad, has):
		return Bad
	case status == 401, status == 402, status == 404, slices.ContainsFunc(claudeFatal, has):
		return Fatal
	case status == 400, status == 413, status == 422:
		return Bad
	}
	return Transient
}

// Ask sends one request once.
func (c *Claude) Ask(ctx context.Context, r Request) (Answer, error) {
	cmd := exec.CommandContext(ctx, "claude", Args(c.Name(), r.System)...)
	cmd.WaitDelay = pipeWait
	cmd.Env = append(os.Environ(), noCache)
	if c.Dir != "" {
		os.MkdirAll(c.Dir, 0o755)
		cmd.Dir = c.Dir
	}
	cmd.Stdin = strings.NewReader(r.Prompt)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	runErr := cmd.Run()
	if errors.Is(runErr, exec.ErrWaitDelay) {
		runErr = nil // the CLI ended well; only a child of its own held a pipe open
	}
	var j struct {
		Result  any      `json:"result"`
		Cost    *float64 `json:"total_cost_usd"`
		IsError bool     `json:"is_error"`
		Status  int      `json:"api_error_status"`
	}
	jsonErr := json.Unmarshal(out.Bytes(), &j)
	s, ok := j.Result.(string)
	if !ok {
		b, _ := json.Marshal(j.Result)
		s = string(b)
	}
	switch {
	case ctx.Err() != nil:
		return Answer{}, &Error{Kind: Bad, Cost: j.Cost, Began: true, Err: fmt.Errorf("claude: %w", ctx.Err())}
	case jsonErr == nil && j.IsError:
		// also with exit status 1: the CLI reports an API error that way, with its result JSON on stdout
		return Answer{}, &Error{Kind: claudeKind(s, j.Status), Cost: j.Cost, Err: fmt.Errorf("claude: %s", strings.TrimSpace(s))}
	case cmd.ProcessState == nil: // it did not start: no CLI, or not one that runs
		return Answer{}, &Error{Kind: Fatal, Err: fmt.Errorf("claude: %w", runErr)}
	case runErr != nil:
		err := fmt.Errorf("claude: %v: %s", runErr, strings.TrimSpace(errb.String()))
		if strings.Contains(errb.String(), "unknown option") { // a CLI too old for Args: every call gets it, before any API call
			return Answer{}, &Error{Kind: Fatal, Err: err}
		}
		return Answer{}, &Error{Kind: Transient, Cost: j.Cost, Began: true, Err: err}
	case jsonErr != nil:
		return Answer{}, &Error{Kind: Bad, Began: true, Err: fmt.Errorf("claude: answer is not JSON: %v", jsonErr)}
	}
	return Answer{Text: s, Cost: j.Cost}, nil
}
