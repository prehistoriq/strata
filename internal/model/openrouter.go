package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// OpenRouterKey is the environment variable that holds the API key. The key is read from nowhere else.
const OpenRouterKey = "OPENROUTER_API_KEY"

// OpenRouter asks a model through OpenRouter's chat completions API.
type OpenRouter struct {
	Model string // OpenRouter's id, such as qwen/qwen3-coder
	URL   string // the API's own when empty
	key   string
}

// NewOpenRouter is the model with that id; the API key must be set.
func NewOpenRouter(id string) (*OpenRouter, error) {
	key := strings.TrimSpace(os.Getenv(OpenRouterKey))
	if key == "" {
		return nil, fmt.Errorf("--model openrouter:%s needs an API key in %s", id, OpenRouterKey)
	}
	return &OpenRouter{Model: id, key: key}, nil
}

// Name is the model as --model selects it.
func (o *OpenRouter) Name() string { return "openrouter:" + o.Model }

// Key is the name: every request to a model is sent with the same settings.
func (o *OpenRouter) Key() string { return o.Name() }

// orError is OpenRouter's error object: of a request, of a choice, or alone in a 200 response.
type orError struct {
	Code     any             `json:"code"`
	Message  string          `json:"message"`
	Metadata json.RawMessage `json:"metadata"`
}

// limit is the spending limit that refused the request (of the key, the workspace, …), "" when none did.
func (e *orError) limit() string {
	var m struct {
		Source string `json:"limit_source"`
	}
	json.Unmarshal(e.Metadata, &m) // other errors have other metadata
	return m.Source
}

type orResponse struct {
	Error   *orError `json:"error"`
	Choices []struct {
		Error        *orError `json:"error"`
		FinishReason string   `json:"finish_reason"`
		Message      struct {
			Content *string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		Cost    *float64 `json:"cost"`
		BYOK    bool     `json:"is_byok"`
		Details struct {
			Upstream *float64 `json:"upstream_inference_cost"`
		} `json:"cost_details"`
	} `json:"usage"`
}

// cost is what the call cost; with the user's own provider key, OpenRouter's fee and the provider's price.
func (r *orResponse) cost() *float64 {
	if r.Usage.Cost == nil {
		return nil
	}
	c := *r.Usage.Cost
	if r.Usage.BYOK {
		if r.Usage.Details.Upstream == nil {
			return nil // the fee alone is not the price
		}
		c += *r.Usage.Details.Upstream
	}
	return &c
}

// reThink is the reasoning some models write into the answer itself.
var reThink = regexp.MustCompile(`(?s)^\s*<think>.*?</think>\s*`)

// Ask sends one request once. Only providers that do not collect prompts may serve it: the prompts hold the user's
// code.
func (o *OpenRouter) Ask(ctx context.Context, r Request) (Answer, error) {
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	body, _ := json.Marshal(map[string]any{
		"model":    o.Model,
		"messages": []msg{{"system", r.System}, {"user", r.Prompt}},
		"provider": map[string]any{"data_collection": "deny"},
	})
	url := o.URL
	if url == "" {
		url = "https://openrouter.ai/api/v1/chat/completions"
	}
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{WroteRequest: func(w httptrace.WroteRequestInfo) { sent.Store(w.Err == nil) }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), "POST", url, bytes.NewReader(body))
	if err != nil {
		return Answer{}, &Error{Kind: Fatal, Err: fmt.Errorf("openrouter: %w", err)}
	}
	req.Header.Set("Authorization", "Bearer "+o.key)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return Answer{}, orBroken(ctx, err, sent.Load())
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return Answer{}, orBroken(ctx, err, res.StatusCode == 200)
	}
	var j orResponse
	jsonErr := json.Unmarshal(raw, &j)
	retryAfter := res.Header.Get("Retry-After")
	if res.StatusCode != 200 {
		e := &orError{Message: http.StatusText(res.StatusCode)}
		if jsonErr == nil && j.Error != nil {
			e = j.Error
		}
		return Answer{}, orFail(res.StatusCode, e, retryAfter, j.cost())
	}
	// a 200: the model may have worked, so a failure may cost money too
	rejected := func(k Kind, why string) (Answer, error) {
		return Answer{}, &Error{Kind: k, Cost: j.cost(), Began: true, Err: errors.New("openrouter: " + why)}
	}
	if jsonErr != nil {
		return rejected(Transient, "answer is not JSON: "+jsonErr.Error())
	}
	// it can hold an error: alone, or beside a partial answer
	inner := j.Error
	if inner == nil && len(j.Choices) > 0 {
		inner = j.Choices[0].Error
	}
	if inner != nil {
		e := orFail(0, inner, retryAfter, j.cost())
		e.Began = true
		if len(j.Choices) > 0 && j.Choices[0].FinishReason == "error" && e.Kind == Bad && !numeric(inner.Code) {
			e.Kind = Transient // the provider failed during the answer ("server_error"): try again
		}
		return Answer{}, e
	}
	if len(j.Choices) == 0 {
		return rejected(Transient, "no answer")
	}
	c := j.Choices[0]
	switch {
	case c.FinishReason == "error":
		return rejected(Transient, "the provider failed")
	case c.FinishReason == "length":
		return rejected(Bad, "the answer was cut off at the model's output limit")
	case c.FinishReason == "content_filter":
		return rejected(Bad, "a content filter stopped the answer")
	}
	text := ""
	if c.Message.Content != nil {
		text = strings.TrimSpace(reThink.ReplaceAllString(*c.Message.Content, ""))
	}
	if text == "" {
		return rejected(Bad, "empty answer")
	}
	return Answer{Text: text, Cost: j.cost()}, nil
}

// numeric reports an error code that is a number, or a number as text: an HTTP status.
func numeric(code any) bool {
	_, err := strconv.Atoi(fmt.Sprint(code))
	return err == nil
}

// orBroken is a connection that failed, or took longer than ctx allows; began is Error.Began.
func orBroken(ctx context.Context, err error, began bool) *Error {
	if ctx.Err() != nil {
		return &Error{Kind: Bad, Began: began, Err: fmt.Errorf("openrouter: %w", ctx.Err())}
	}
	return &Error{Kind: Transient, Began: began, Err: fmt.Errorf("openrouter: %w", err)}
}

// orFail is OpenRouter's error as an Error. status is the HTTP status, or 0 to read it from the error's code.
func orFail(status int, e *orError, retryAfter string, cost *float64) *Error {
	if status == 0 {
		status, _ = strconv.Atoi(fmt.Sprint(e.Code))
	}
	after := time.Duration(0)
	if n, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && n > 0 {
		after = time.Duration(n) * time.Second
	}
	kind := Bad
	switch {
	case status == 402 && after > 0, status == 408, status == 429, status >= 500:
		kind = Transient
	case status == 401, status == 402, status == 404:
		kind = Fatal // the key, the credit, or no such model (or none whose provider collects nothing)
	case status == 403 && e.limit() != "":
		kind = Fatal // a spent limit; any other 403 is about this prompt (moderation)
	case status == 400 && strings.Contains(strings.ToLower(e.Message), "not a valid model"):
		kind = Fatal
	}
	m := e.Message
	if m == "" {
		m = "error"
	}
	return &Error{Kind: kind, After: after, Cost: cost, Err: fmt.Errorf("openrouter: %s (%d)", m, status)}
}
