package model

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// router is an OpenRouter that gives these replies in order, the last one again and again.
func router(t *testing.T, replies ...func(http.ResponseWriter)) (*OpenRouter, *[]*http.Request, *[]map[string]any) {
	t.Helper()
	var reqs []*http.Request
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		n := min(len(reqs), len(replies)-1)
		reqs, bodies = append(reqs, r), append(bodies, b)
		replies[n](w)
	}))
	t.Cleanup(srv.Close)
	return &OpenRouter{Model: "a/b", URL: srv.URL, key: "secret"}, &reqs, &bodies
}

func reply(status int, body string, head ...string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		for i := 0; i+1 < len(head); i += 2 {
			w.Header().Set(head[i], head[i+1])
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}
}

func quick(t *testing.T) {
	old := ErrorWait
	ErrorWait = time.Millisecond
	t.Cleanup(func() { ErrorWait = old })
}

const fine = `{"choices":[{"finish_reason":"stop","message":{"content":"fine"}}],"usage":{"cost":0.25}}`

func TestOpenRouterRequest(t *testing.T) {
	o, reqs, bodies := router(t, reply(200, fine))
	a, err := o.Ask(context.Background(), Request{System: "sys", Prompt: "hello"})
	if err != nil || a.Text != "fine" || a.Cost == nil || *a.Cost != 0.25 {
		t.Fatalf("%+v %v", a, err)
	}
	if got := (*reqs)[0].Header.Get("Authorization"); got != "Bearer secret" {
		t.Errorf("authorization %q", got)
	}
	b, _ := json.Marshal((*bodies)[0])
	want := `{"messages":[{"content":"sys","role":"system"},{"content":"hello","role":"user"}],"model":"a/b","provider":{"data_collection":"deny"}}`
	if string(b) != want {
		t.Errorf("body %s", b)
	}
	for _, h := range []string{"HTTP-Referer", "X-Title", "X-OpenRouter-Title"} {
		if (*reqs)[0].Header.Get(h) != "" {
			t.Errorf("sends %s", h)
		}
	}
}

func TestOpenRouterFailures(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		kind   Kind
	}{
		{"no key", 401, `{"error":{"code":401,"message":"no auth"}}`, Fatal},
		{"no credit", 402, `{"error":{"code":402,"message":"credits"}}`, Fatal},
		{"no such model", 404, `{"error":{"code":404,"message":"no endpoints"}}`, Fatal},
		{"bad model id", 400, `{"error":{"code":400,"message":"x is not a valid model ID"}}`, Fatal},
		{"too long", 400, `{"error":{"code":400,"message":"maximum context length"}}`, Bad},
		{"spent key limit", 403, `{"error":{"code":403,"message":"limit","metadata":{"limit_source":"openrouter_key_limit"}}}`, Fatal},
		{"other metadata", 403, `{"error":{"code":403,"message":"flagged","metadata":["x"]}}`, Bad},
		{"moderation", 403, `{"error":{"code":403,"message":"flagged"}}`, Bad},
		{"rate limit", 429, `{"error":{"code":429,"message":"slow"}}`, Transient},
		{"gateway page", 502, `<html>`, Transient},
		{"error alone in a 200", 200, `{"error":{"code":429,"message":"slow"}}`, Transient},
		{"error code as text in a 200", 200, `{"error":{"code":"401","message":"no auth"}}`, Fatal},
		{"error beside an answer", 200, `{"choices":[{"error":{"code":502,"message":"down"},"finish_reason":"error","message":{"content":"half"}}]}`, Transient},
		{"provider failed, code as a word", 200, `{"error":{"code":"server_error","message":"Provider disconnected"},"choices":[{"finish_reason":"error","message":{"content":"half"}}]}`, Transient},
		{"code as a word alone", 200, `{"error":{"code":"server_error","message":"x"}}`, Bad},
		{"finish_reason error", 200, `{"choices":[{"finish_reason":"error","message":{"content":"half"}}]}`, Transient},
		{"cut off", 200, `{"choices":[{"finish_reason":"length","message":{"content":"half"}}]}`, Bad},
		{"empty", 200, `{"choices":[{"finish_reason":"stop","message":{"content":null}}]}`, Bad},
		{"only reasoning", 200, `{"choices":[{"finish_reason":"stop","message":{"content":"<think>hm</think>"}}]}`, Bad},
		{"no choices", 200, `{}`, Transient},
		{"not JSON", 200, `hello`, Transient},
	} {
		o, _, _ := router(t, reply(c.status, c.body))
		a, err := o.Ask(context.Background(), Request{})
		var e *Error
		if !errors.As(err, &e) || e.Kind != c.kind || a.Text != "" {
			t.Errorf("%s: %+v %v", c.name, a, err)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the error holds the key", c.name)
		}
	}
}

func TestOpenRouterFailedCallCost(t *testing.T) {
	o, _, _ := router(t, reply(200, `{"choices":[{"finish_reason":"length","message":{"content":"half"}}],"usage":{"cost":0.5}}`))
	if _, cost, err := NewSession(o, nil).Ask("x"); err == nil || cost != 0.5 {
		t.Errorf("%v %v", cost, err)
	}
}

// A draft in the reasoning is not the answer; "<think>" inside the answer is.
func TestOpenRouterThink(t *testing.T) {
	for in, want := range map[string]string{
		`<think>maybe {\"s1\":\"draft\"}</think>\n{\"s1\":\"final\"}`: `{"s1":"final"}`,
		`{\"s1\":\"render <think>x</think>\"}`:                        `{"s1":"render <think>x</think>"}`,
	} {
		o, _, _ := router(t, reply(200, `{"choices":[{"finish_reason":"stop","message":{"content":"`+in+`"}}]}`))
		if a, err := o.Ask(context.Background(), Request{}); err != nil || a.Text != want {
			t.Errorf("%q %v", a.Text, err)
		}
	}
}

func TestOpenRouterCost(t *testing.T) {
	for usage, want := range map[string]float64{
		`{"cost":0}`: 0,
		`{"cost":0.1,"is_byok":true,"cost_details":{"upstream_inference_cost":2}}`: 2.1,
		`{"cost":0.1,"is_byok":true}`: -1,
		`{}`:                          -1, // unknown
	} {
		o, _, _ := router(t, reply(200, `{"choices":[{"finish_reason":"stop","message":{"content":"x"}}],"usage":`+usage+`}`))
		a, err := o.Ask(context.Background(), Request{})
		got := -1.0
		if a.Cost != nil {
			got = *a.Cost
		}
		if err != nil || got != want {
			t.Errorf("%s: %v %v", usage, got, err)
		}
	}
}

func TestSessionRetries(t *testing.T) {
	quick(t)
	slow := reply(429, `{"error":{"code":429,"message":"slow"}}`)
	o, reqs, _ := router(t, slow, slow, reply(200, fine))
	s := NewSession(o, nil)
	if a, _, err := s.Ask("x"); err != nil || a != "fine" || len(*reqs) != 3 || s.Calls() != 1 {
		t.Errorf("%q %v, %d requests, %d calls", a, err, len(*reqs), s.Calls())
	}
	// a wait longer than MaxWait is not waited for
	o, reqs, _ = router(t, reply(429, `{"error":{"code":429,"message":"daily limit"}}`, "Retry-After", "3600"))
	s = NewSession(o, nil)
	s.Ask("x")
	if _, _, err := s.Ask("y"); err == nil || len(*reqs) != 1 || s.Fatal() == nil {
		t.Errorf("%v, %d requests", err, len(*reqs))
	}
}

func TestSessionStopsAfterFatal(t *testing.T) {
	o, reqs, _ := router(t, reply(401, `{"error":{"code":401,"message":"no auth"}}`))
	s := NewSession(o, nil)
	s.Ask("x")
	if _, _, err := s.Ask("y"); err == nil || len(*reqs) != 1 || s.Fatal() == nil || s.Calls() != 1 {
		t.Errorf("%v, %d requests, %d calls", err, len(*reqs), s.Calls())
	}
}

func TestSessionUnpriced(t *testing.T) {
	var log []string
	o, _, _ := router(t, reply(200, `{"choices":[{"finish_reason":"stop","message":{"content":"x"}}]}`))
	s := NewSession(o, func(l string) { log = append(log, l) })
	s.Ask("x")
	s.Ask("y")
	if !s.Unpriced() || len(log) != 1 || !strings.Contains(log[0], "openrouter:a/b") {
		t.Errorf("%v %q", s.Unpriced(), log)
	}
}

func TestSessionTimeout(t *testing.T) {
	old := CallTimeout
	CallTimeout = 20 * time.Millisecond
	t.Cleanup(func() { CallTimeout = old })
	o, _, _ := router(t, func(w http.ResponseWriter) { time.Sleep(200 * time.Millisecond) })
	s := NewSession(o, nil)
	if _, _, err := s.Ask("x"); !errors.Is(err, context.DeadlineExceeded) || !s.Unpriced() {
		t.Errorf("%v, unpriced %v", err, s.Unpriced())
	}
}

// A refused call is free; one cut off after the model worked, without a price, is not.
func TestSessionUnpricedFailure(t *testing.T) {
	quick(t)
	cut := func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("{"))
	}
	for name, c := range map[string]struct {
		reply func(http.ResponseWriter)
		want  bool
	}{
		"refused":          {reply(403, `{"error":{"code":403,"message":"flagged"}}`), false},
		"cut off":          {reply(200, `{"choices":[{"finish_reason":"length","message":{"content":"half"}}]}`), true},
		"error in a 200":   {reply(200, `{"error":{"code":502,"message":"down"}}`), true},
		"error, partial":   {reply(200, `{"choices":[{"error":{"code":502,"message":"down"},"message":{"content":"half"}}]}`), true},
		"no choices":       {reply(200, `{"choices":[]}`), true},
		"not JSON":         {reply(200, `hello`), true},
		"broken body":      {cut, true},
		"no reply":         {func(http.ResponseWriter) { panic(http.ErrAbortHandler) }, true},
		"no choices, paid": {reply(200, `{"choices":[],"usage":{"cost":0.5}}`), false},
	} {
		o, reqs, _ := router(t, c.reply)
		s := NewSession(o, nil)
		_, cost, _ := s.Ask("x")
		if s.Unpriced() != c.want {
			t.Errorf("%s: unpriced %v", name, s.Unpriced())
		}
		if name == "no choices, paid" && cost != 0.5*float64(len(*reqs)) {
			t.Errorf("%s: cost %v of %d requests", name, cost, len(*reqs))
		}
	}
}

// A connection that fails is tried again; a short Retry-After is waited for; a 402 with one is not fatal.
func TestSessionTriesAgain(t *testing.T) {
	quick(t)
	o := &OpenRouter{Model: "a/b", URL: "http://127.0.0.1:1", key: "secret"}
	s := NewSession(o, nil)
	if _, _, err := s.Ask("x"); err == nil || s.Fatal() != nil || s.Outage() == nil || s.Unpriced() {
		t.Errorf("no connection: %v, fatal %v, outage %v", err, s.Fatal(), s.Outage())
	}
	o, _, _ = router(t, reply(402, `{"error":{"code":402,"message":"in flight"}}`, "Retry-After", "1"), reply(200, fine))
	start := time.Now()
	if a, _, err := NewSession(o, nil).Ask("x"); err != nil || a != "fine" || time.Since(start) < time.Second {
		t.Errorf("402 with Retry-After: %q %v after %v", a, err, time.Since(start))
	}
}

// A call that waits to try again does not, once another call got a fatal error.
func TestSessionFatalWhileWaiting(t *testing.T) {
	old := ErrorWait
	ErrorWait = 50 * time.Millisecond
	t.Cleanup(func() { ErrorWait = old })
	o, reqs, _ := router(t, reply(429, `{"error":{"code":429,"message":"slow"}}`), reply(401, `{"error":{"code":401,"message":"no auth"}}`))
	s := NewSession(o, nil)
	done := make(chan error)
	go func() { _, _, err := s.Ask("x"); done <- err }()
	time.Sleep(10 * time.Millisecond) // x has its 429 and waits
	s.Ask("y")
	if err := <-done; err == nil || !strings.Contains(err.Error(), "no auth") || len(*reqs) != 2 {
		t.Errorf("%v, %d requests", err, len(*reqs))
	}
}

func TestOpen(t *testing.T) {
	t.Setenv(OpenRouterKey, "k")
	for spec, want := range map[string][2]string{ // name, key
		"":                                  {"sonnet", ""},
		"sonnet":                            {"sonnet", ""},
		"claude:sonnet":                     {"sonnet", ""},
		"opus":                              {"opus", "opus"},
		"claude:opus":                       {"opus", "opus"},
		"arn:aws:bedrock:us-east-1:1:x/y":   {"arn:aws:bedrock:us-east-1:1:x/y", "arn:aws:bedrock:us-east-1:1:x/y"},
		"openrouter:qwen/q:free":            {"openrouter:qwen/q:free", "openrouter:qwen/q:free"},
		"us.anthropic.claude-sonnet-x-v1:0": {"us.anthropic.claude-sonnet-x-v1:0", "us.anthropic.claude-sonnet-x-v1:0"},
	} {
		m, err := Open(spec, "")
		if err != nil || m.Name() != want[0] || m.Key() != want[1] {
			t.Errorf("%q: %v %v", spec, m, err)
		}
	}
	for _, spec := range []string{"openruter:x", "openrouter:"} {
		if _, err := Open(spec, ""); err == nil {
			t.Errorf("%q opens", spec)
		}
	}
	t.Setenv(OpenRouterKey, "")
	if _, err := Open("openrouter:a/b", ""); err == nil || !strings.Contains(err.Error(), OpenRouterKey) {
		t.Errorf("without a key: %v", err)
	}
}
