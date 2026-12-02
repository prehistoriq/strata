// Package model calls the language model and caches its answers.
//
// A provider is one type that implements Model and one entry in providers. Everything else (retries, the time limit,
// the cost, the stop after a fatal error) is Session's, and the same for every provider.
package model

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Asker answers a prompt. Cost is in US dollars. The builders ask through it; Session is the one that calls a Model.
type Asker interface {
	Ask(prompt string) (answer string, cost float64, err error)
}

// Model is one model of one provider.
type Model interface {
	// Ask sends one request once. A failure is an *Error, which says whether asking again can help.
	Ask(ctx context.Context, r Request) (Answer, error)
	// Name is the model as --model selects it; builds record it.
	Name() string
	// Key joins the cache key. It must differ for anything that changes the answers; "" is the default model.
	Key() string
}

// Request is one question: no tools, no conversation.
type Request struct{ System, Prompt string }

// Answer is the model's final text, without its reasoning.
type Answer struct {
	Text string
	Cost *float64 // US dollars; nil when the provider does not say, which is not the same as free
}

// Kind is what a failed call means for the next one.
type Kind int

const (
	Bad       Kind = iota // this prompt failed, and asking it again will not help
	Transient             // ask again later (an overloaded API, a rate limit)
	Fatal                 // every call will fail (no key, no credit, no such model): the build stops
)

// Error is a failed call.
type Error struct {
	Kind  Kind
	After time.Duration // how long the provider asks to wait; 0 when it does not say
	Cost  *float64      // what the failed call cost; nil when the provider does not say
	Began bool          // the model may have worked on it, so without Cost the price is unknown, not zero
	Err   error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// SystemPrompt is short because every instruction is in the message; Claude Code's own system prompt (tens of
// thousands of tokens) only costs time and money on each call.
const SystemPrompt = "You follow the instructions in the message exactly."

// DefaultModel is the model a build uses when --model is not given.
const DefaultModel = "sonnet"

// providers makes a model of each provider from the part of --model after "<provider>:". dir is a folder for
// providers that run a program.
var providers = map[string]func(name, dir string) (Model, error){
	"claude":     func(name, dir string) (Model, error) { return &Claude{Model: name, Dir: dir}, nil },
	"openrouter": func(name, dir string) (Model, error) { return NewOpenRouter(name) },
}

var reProvider = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// Open is the model that --model selects: "<provider>:<model>", split at the first ":", or one of Claude's. A prefix
// that can not be a provider's name is part of a Claude model id (us.anthropic.claude-…-v1:0, arn:aws:bedrock:…).
func Open(spec, dir string) (Model, error) {
	if spec == "" {
		spec = DefaultModel
	}
	p, name, ok := strings.Cut(spec, ":")
	if !ok || p == "arn" || !reProvider.MatchString(p) {
		p, name = "claude", spec
	}
	mk := providers[p]
	if mk == nil {
		return nil, fmt.Errorf("--model %s: no provider %q (there are: %s)", spec, p, strings.Join(slices.Sorted(maps.Keys(providers)), ", "))
	}
	if name == "" {
		return nil, fmt.Errorf("--model %s: no model after %q", spec, p+":")
	}
	return mk(name, dir)
}
