package lint

import (
	"context"
	"fmt"
	"sync"

	"github.com/saltyorg/saltbox-lint/internal/annregex"
)

// regexComponents classifies pattern components with sb's own regex code
// (internal/annregex), one module shared by every analysis in the process.
var regexComponents = &regexClassifier{}

// regexKnownLimit bounds how many answers a regexClassifier keeps: a
// long-running process forgets them all past it.
const regexKnownLimit = 4096

// regexClassifier starts the module the first time a component needs it
// and keeps its answers, which depend only on the component, so a
// recheck and the fix provider's second reading don't ask again.
type regexClassifier struct {
	mu      sync.Mutex
	checker *annregex.Checker
	known   map[string]patternComponent
}

func (r *regexClassifier) classify(component string) (patternComponent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if kind, ok := r.known[component]; ok {
		return kind, nil
	}
	// The module's own limits bound a call (its memory, and regex's 64 KiB
	// compile limit), so there is nothing to cancel.
	ctx := context.Background()
	if r.checker == nil {
		checker, err := annregex.NewChecker(ctx)
		if err != nil {
			return patternComponent{}, fmt.Errorf("start the regex checker: %w", err)
		}
		r.checker = checker
	}
	result, err := r.checker.Classify(ctx, component)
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
