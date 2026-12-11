package lint

import (
	"context"
	"errors"
	"testing"
)

// explain and explain --changed analyze with the command's context, as
// check does: the announcement checks get it, and once it is done the
// explanation stops with its error.
func TestExplainAnalyzesWithItsContext(t *testing.T) {
	type key struct{}
	root := changedFixture(t)
	path := putFile(t, root, announcementsPath, announcementEntryText(""))
	for _, c := range []struct {
		name    string
		explain func(context.Context) error
	}{
		{"explain", func(ctx context.Context) error {
			_, err := Explain(ctx, Options{Root: root, Paths: []string{path}})
			return err
		}},
		{"explain --changed", func(ctx context.Context) error {
			_, err := ExplainChanged(ctx, Options{Root: root, ChangedSince: "HEAD"})
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, true))
			defer cancel()
			calls := 0
			previous := messageProblems
			messageProblems = func(ctx context.Context, _ string) ([]messageProblem, error) {
				calls++
				if ctx.Value(key{}) == nil {
					t.Error("the Markdown check was given another context")
				}
				cancel()
				return nil, nil
			}
			t.Cleanup(func() { messageProblems = previous })
			if err := c.explain(ctx); !errors.Is(err, context.Canceled) || calls != 1 {
				t.Fatalf("error %v after %d calls; want the context's error after one call", err, calls)
			}
		})
	}
}
