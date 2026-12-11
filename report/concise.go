package report

import (
	"fmt"
	"io"
	"strings"

	"github.com/saltyorg/saltbox-lint/lint"
)

// concise preserves the stable, one-diagnostic-per-line machine format.
func concise(w io.Writer, p *lint.Project, ds []Diagnostic) error {
	var b strings.Builder
	columns := sourceIndex{}
	for _, d := range ds {
		pos := d.Range.Start
		pos.Column = columns.utf16Column(p.ReportSource(d.Path), d.Span.Start)
		fmt.Fprintf(&b, "%s:%d:%d: %s [%s] %s\n", concisePath(d.Path), pos.Line, pos.Column, singleLine(d.Severity), singleLine(d.RuleID), singleLine(d.Message))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// singleLine keeps each finding on one terminal-safe line with the same
// control notation as human output; ordinary Unicode remains literal.
func singleLine(s string) string { return escapeControls(s, false, nil) }

// concisePath also doubles backslashes, so a path spelling a literal escape
// such as `\n` stays distinguishable from an escaped control.
func concisePath(s string) string { return escapeControls(s, true, nil) }
