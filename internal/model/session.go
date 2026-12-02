package model

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrorTries is how often a request that fails with a Transient error is sent, ErrorWait the pause before the next
// try, doubled each time, and MaxWait the longest pause a provider may ask for. CallTimeout limits one try.
var (
	ErrorTries  = 3
	ErrorWait   = 3 * time.Second
	MaxWait     = time.Minute
	CallTimeout = 10 * time.Minute
)

// Session is the calls of one build to one model: it tries again what can succeed, adds up what was spent, and after
// a Fatal error starts no new call and no new try. It is safe to use from several goroutines.
type Session struct {
	m   Model
	log func(string) // may be nil

	mu       sync.Mutex
	calls    int
	cost     float64
	unpriced bool
	fatal    error
	outage   error
}

// NewSession starts a session with m.
func NewSession(m Model, log func(string)) *Session { return &Session{m: m, log: log} }

// Key is the model's.
func (s *Session) Key() string { return s.m.Key() }

// Ask sends one prompt. A failed call is returned as an error, so it is never taken, or cached, as an answer. The
// cost includes every try.
func (s *Session) Ask(prompt string) (string, float64, error) {
	s.mu.Lock()
	if s.fatal != nil {
		s.mu.Unlock()
		return "", 0, s.fatal
	}
	s.calls++
	s.mu.Unlock()
	total := 0.0
	wait := ErrorWait
	for try := 1; ; try++ {
		a, err := s.once(prompt)
		if err == nil {
			total += s.spend(a.Cost, true)
			return a.Text, total, nil
		}
		var e *Error
		if !errors.As(err, &e) {
			e = &Error{Kind: Bad, Err: err}
		}
		total += s.spend(e.Cost, e.Began)
		long := e.Kind == Transient && e.After > MaxWait // a limit that will refuse every call for a while
		if e.Kind != Transient || long || try >= ErrorTries {
			s.mu.Lock()
			if s.outage == nil && (e.Kind != Bad || errors.Is(err, context.DeadlineExceeded)) {
				s.outage = err
			}
			if s.fatal == nil && (e.Kind == Fatal || long) {
				s.fatal = err
			}
			s.mu.Unlock()
			return "", total, err
		}
		time.Sleep(max(wait, e.After))
		wait *= 2
		if err := s.Fatal(); err != nil { // of another call, meanwhile
			return "", total, err
		}
	}
}

func (s *Session) once(prompt string) (Answer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	return s.m.Ask(ctx, Request{System: SystemPrompt, Prompt: prompt})
}

// spend adds a call's cost. A call the model worked on, without a price, is noted, and said once.
func (s *Session) spend(cost *float64, worked bool) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cost != nil {
		s.cost += *cost
		return *cost
	}
	if worked && !s.unpriced {
		s.unpriced = true
		if s.log != nil {
			s.log("warning: " + s.m.Name() + " did not report what a call cost: the cost is too low, and --max-cost counts only the calls with a cost (--max-calls counts all)")
		}
	}
	return 0
}

// Calls is how many prompts were sent; one that is tried again counts once.
func (s *Session) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// Cost is what was spent, failed calls included, in US dollars.
func (s *Session) Cost() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cost
}

// Unpriced reports whether a call the model worked on came without its price, so Cost is too low.
func (s *Session) Unpriced() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unpriced
}

// Fatal is the error that stopped the session, if any.
func (s *Session) Fatal() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fatal
}

// Outage is the first error that was not about one prompt (a call that took too long is not), if any.
func (s *Session) Outage() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outage
}

// FromAsker is an Asker as a Model with the default model's key (tests give builds an Asker).
func FromAsker(a Asker, name string) Model { return asked{a, name} }

type asked struct {
	a    Asker
	name string
}

func (m asked) Ask(_ context.Context, r Request) (Answer, error) {
	s, cost, err := m.a.Ask(r.Prompt)
	if err != nil {
		var e *Error
		if errors.As(err, &e) {
			return Answer{}, err
		}
		return Answer{}, &Error{Kind: Bad, Cost: &cost, Err: err}
	}
	return Answer{Text: s, Cost: &cost}, nil
}

func (m asked) Name() string { return m.name }
func (m asked) Key() string  { return "" }
