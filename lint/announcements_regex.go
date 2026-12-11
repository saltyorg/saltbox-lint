package lint

import (
	"context"
	"fmt"
	"sync"

	"github.com/saltyorg/saltbox-lint/internal/annregex"
)

// The announcements checks that need sb's own Rust code (pattern components
// and message Markdown) run it through internal/annregex's process-wide
// checker: one WebAssembly instance per process, started the first time a
// file needs it.

// regexComponents classifies pattern components with annregex.Classify.
var regexComponents = &regexClassifier{}

// regexKnownLimit bounds how many answers a regexClassifier keeps: a
// long-running process forgets them all past it.
const regexKnownLimit = 4096

// regexClassifier keeps the module's answers, which depend only on the
// component, so a recheck and the fix provider's second reading don't ask
// again.
type regexClassifier struct {
	mu    sync.Mutex
	known map[string]patternComponent
}

func (r *regexClassifier) classify(ctx context.Context, component string) (patternComponent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if kind, ok := r.known[component]; ok {
		return kind, nil
	}
	result, err := annregex.Classify(ctx, component)
	if err != nil {
		return patternComponent{}, fmt.Errorf("classify the pattern component %q: %w", component, err)
	}
	kind := patternComponent{regex: result.Kind == annregex.Regex, code: result.Code, reason: result.Detail}
	if r.known == nil || len(r.known) >= regexKnownLimit {
		r.known = map[string]patternComponent{}
	}
	r.known[component] = kind
	return kind, nil
}

// messageProblem is one Markdown problem of an entry's message:
// ANN-E020 or ANN-E021 with sb's wording of it.
type messageProblem struct{ code, text string }

// messageChecker gives a message's Markdown problems, in sb's order. An
// error means it couldn't answer, never that the message is invalid; it
// stops when ctx is done.
type messageChecker func(ctx context.Context, message string) ([]messageProblem, error)

// messageProblems reads messages with sb's own Markdown code through
// internal/annregex. Tests swap it for a double.
var messageProblems messageChecker = annregexMessageProblems

func annregexMessageProblems(ctx context.Context, message string) ([]messageProblem, error) {
	found, err := annregex.MessageProblems(ctx, message)
	if err != nil {
		return nil, fmt.Errorf("check the Markdown of a %d-byte message: %w", len(message), err)
	}
	problems := make([]messageProblem, len(found))
	for i, problem := range found {
		problems[i] = messageProblem{code: problem.Code, text: problem.Detail}
	}
	return problems, nil
}
