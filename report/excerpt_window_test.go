package report

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	charmansi "github.com/charmbracelet/x/ansi"
	"github.com/saltyorg/saltbox-lint/lint"
)

func renderedExcerpt(t *testing.T, data []byte, start, end int, opts HumanOptions) string {
	t.Helper()
	source, diagnostics := lint.Parse("roles/demo/defaults/main.yml", data)
	if len(diagnostics) != 0 {
		t.Fatalf("parse fixture: %+v", diagnostics)
	}
	project := &lint.Project{Sources: map[string]*lint.Source{source.Path: source}}
	opts.Context = t.Context()
	r, err := newHumanRenderer(&bytes.Buffer{}, project, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	var output strings.Builder
	r.renderExcerpt(&output, location(project, source.Path, lint.Span{Start: start, End: end}))
	return output.String()
}

// A line longer than the limit shows a window of it around the marked place,
// between notes of what it leaves out; a line at the limit shows whole.
func TestExcerptShowsAWindowOfALongLine(t *testing.T) {
	head, tail := "x: '"+strings.Repeat("a", 2000), strings.Repeat("b", 2000)+"'"
	data := []byte("first: 1\n" + head + "TARGET" + tail + "\nlast: 2\n")
	start := bytes.Index(data, []byte("TARGET"))
	focus := len(head)
	shown := head[focus-excerptLineLimit/4:] + "TARGET" + tail[:excerptLineLimit-excerptLineLimit/4-len("TARGET")]
	want := fmt.Sprintf("1 | first: 1\n  | … %d bytes not shown\n2 | %s\n  | %s^^^^^^\n  | … %d bytes not shown\n3 | last: 2\n",
		focus-excerptLineLimit/4, shown, strings.Repeat(" ", excerptLineLimit/4), len(head)+len("TARGET")+len(tail)-(focus+excerptLineLimit-excerptLineLimit/4))
	if got := renderedExcerpt(t, data, start, start+len("TARGET"), HumanOptions{Width: 4000}); got != want {
		t.Fatalf("excerpt:\n%s\nwant:\n%s", got, want)
	}

	// Near the line's end the window ends there; a span running past the
	// window is marked to its end.
	data = []byte("x: '" + strings.Repeat("a", 3000) + "END'\n")
	start = bytes.Index(data, []byte("END"))
	got := renderedExcerpt(t, data, start, len(data)-1, HumanOptions{Width: 4000})
	if wantStart := fmt.Sprintf("  | … %d bytes not shown\n1 | ", len(data)-1-excerptLineLimit); !strings.HasPrefix(got, wantStart) || strings.Count(got, "not shown") != 1 || !strings.HasSuffix(got, "END'\n  | "+strings.Repeat(" ", excerptLineLimit-4)+"^^^^\n2 | \n") {
		t.Fatalf("excerpt at the end:\n%s", got)
	}
	data = []byte("x: '" + strings.Repeat("a", 3000) + "'\n")
	got = renderedExcerpt(t, data, 4, len(data)-1, HumanOptions{Width: 4000})
	if !strings.HasSuffix(got, "  | "+strings.Repeat(" ", 4)+strings.Repeat("^", excerptLineLimit-4)+fmt.Sprintf("\n  | … %d bytes not shown\n2 | \n", len(data)-1-excerptLineLimit)) {
		t.Fatalf("excerpt of a span past the window:\n%s", got)
	}

	// The window doesn't cut a character: it starts at 1001, inside one.
	data = []byte("x: '" + strings.Repeat("é", 1500) + "'\n")
	got = renderedExcerpt(t, data, 1501, 1503, HumanOptions{Width: 4000})
	if !strings.Contains(got, "\n1 | "+strings.Repeat("é", excerptLineLimit/2)+"\n") {
		t.Fatalf("excerpt of two-byte characters:\n%s", got)
	}

	for _, size := range []int{excerptLineLimit, excerptLineLimit + 1} {
		data := []byte("x: '" + strings.Repeat("a", size-5) + "'\n")
		got := renderedExcerpt(t, data, 4, 5, HumanOptions{Width: 4000})
		if cut := strings.Contains(got, "not shown"); cut != (size > excerptLineLimit) {
			t.Fatalf("a %d-byte line: %q", size, got)
		}
	}
}

// Highlighting a window colors each part as it colors it in the whole line,
// and wrapping it wraps the window.
func TestExcerptWindowKeepsHighlightingAndWrapping(t *testing.T) {
	line := "x: [" + strings.Repeat("aaaa, ", 400) + "true, " + strings.Repeat("bbbb, ", 400) + "]"
	data := []byte(line + "\n")
	start := strings.Index(line, "true")
	colored := renderedExcerpt(t, data, start, start+4, HumanOptions{Width: 4000, ColorProfile: ColorTrueColor})
	if plain := renderedExcerpt(t, data, start, start+4, HumanOptions{Width: 4000}); charmansi.Strip(colored) != plain {
		t.Fatalf("colored excerpt's text differs:\n%s\nwant:\n%s", charmansi.Strip(colored), plain)
	}
	whole := renderedExcerpt(t, []byte("x: [aaaa, true, bbbb]\n"), 10, 14, HumanOptions{Width: 4000, ColorProfile: ColorTrueColor})
	for _, word := range []string{"aaaa", "true", "bbbb"} {
		before := func(text string) string {
			i := strings.Index(text, word)
			return text[strings.LastIndex(text[:i], "\x1b"):i]
		}
		if got, want := before(colored), before(whole); got != want {
			t.Errorf("%s is styled %q in the window, %q in the whole line", word, got, want)
		}
	}

	narrow := renderedExcerpt(t, data, start, start+4, HumanOptions{Width: 80})
	rows := strings.Split(strings.TrimSuffix(narrow, "\n"), "\n")
	if len(rows) < 13 || !strings.HasPrefix(rows[0], "  | … ") || !strings.HasPrefix(rows[len(rows)-2], "  | … ") || rows[len(rows)-1] != "2 | " {
		t.Fatalf("narrow excerpt:\n%s", narrow)
	}
	for _, row := range rows {
		if charmansi.StringWidth(row) > 80 {
			t.Fatalf("row wider than 80 columns: %q", row)
		}
	}
	if !strings.Contains(narrow, "true") || strings.Count(narrow, "^^^^") != 1 {
		t.Fatalf("narrow excerpt marks:\n%s", narrow)
	}
}
