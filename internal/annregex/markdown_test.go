package annregex

import (
	"bufio"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func html(subject string) MessageProblem {
	return MessageProblem{CodeMessageHTML, "`message` has HTML, which sb shows as text: '" + subject + "'", subject}
}

func undefined(label string) MessageProblem {
	return MessageProblem{CodeMessageUndefinedLink, "`message` links to '[" + label + "]', which it doesn't define", label}
}

// Messages from the conformance corpus and sb's tests, and the syntax the
// answers hang on, with the problems sb reports for each.
func TestMessagesAsSbReadsThem(t *testing.T) {
	cases := []struct {
		name    string
		message string
		want    []MessageProblem
	}{
		// invalid-markdown.yml: three problems over its two entries.
		{"corpus entry 1", "Read <b>this</b>, not `<i>this</i>` or [this].", []MessageProblem{html("<b>"), html("</b>")}},
		{"corpus entry 2", "See [the guide][guide].", []MessageProblem{undefined("guide")}},
		// sb's tests (crates/tui/src/markdown.rs, the_markdown_problems).
		{
			"sb's mixed example",
			"Text <b>bold</b> and [docs][guide].\n\n<div>\nraw\n</div>\n\nAlso [missing][], not [beta].",
			[]MessageProblem{html("<b>"), html("</b>"), undefined("guide"), html("<div>"), undefined("missing")},
		},
		{
			"sb's clean example",
			"`<b>` in code, [defined][d], [plain](https://example.com), <https://example.com>.\n\n```html\n<div></div>\n```\n\n[d]: https://example.com\n",
			nil,
		},
		{"sb's long HTML", `<p class="` + strings.Repeat("x", 60) + `">`, []MessageProblem{html(`<p class="` + strings.Repeat("x", 30) + "…")}},
		{"forty characters stay whole", `<p class="` + strings.Repeat("x", 28) + `">`, []MessageProblem{html(`<p class="` + strings.Repeat("x", 28) + `">`)}},
		{"a block's first line, trimmed", "  <div>  \nsecond line", []MessageProblem{html("<div>")}},
		{"a comment's first line", "<!-- multi\nline -->", []MessageProblem{html("<!-- multi")}},
		{"one problem per block", "<script>\nx\n</script>", []MessageProblem{html("<script>")}},
		{"inline comment", "text <!-- c --> text", []MessageProblem{html("<!-- c -->")}},
		{"processing instruction", "<?php echo 1; ?>", []MessageProblem{html("<?php echo 1; ?>")}},
		{"unknown tag", "<foo>", []MessageProblem{html("<foo>")}},
		{"not a tag", "a < b > c", nil},
		{"escaped", `\<b>`, nil},
		// Math holds math, not HTML; outside it, HTML is HTML.
		{"inline math", "Inline $x<y>z$ math", nil},
		{"math around a tag", "$<b>$", nil},
		{"display math", "$$<b>$$ and <i>", []MessageProblem{html("<i>")}},
		{"after math", "$a$ <b>", []MessageProblem{html("<b>")}},
		{"spaced dollars aren't math", "$ <b> $", []MessageProblem{html("<b>")}},
		{"escaped dollars aren't math", `\$<b>\$`, []MessageProblem{html("<b>")}},
		{"a math block across lines", "$$\n<div>\n$$", []MessageProblem{html("<div>")}},
		// Code spans and blocks.
		{"code span", "`<b>`", nil},
		{"double-backtick span", "``<b> ` </b>``", nil},
		{"unclosed span", "`unclosed <b>", []MessageProblem{html("<b>")}},
		{"fenced block", "```\n<div>\n```", nil},
		{"tilde fence", "~~~\n<div>\n~~~", nil},
		{"indented block", "    <div>", nil},
		{"indented continuation", "text\n    <div>", []MessageProblem{html("<div>")}},
		{"reference in a span", "`[x][y]`", nil},
		// Autolinks aren't HTML.
		{"autolink", "<https://example.com>", nil},
		{"email autolink", "<user@example.com>", nil},
		{"mailto autolink", "<mailto:a@b.c>", nil},
		{"anchor", `<a href="x">link</a>`, []MessageProblem{html(`<a href="x">`), html("</a>")}},
		// Entities aren't HTML, even when they decode to it.
		{"named entities", "&lt;b&gt;", nil},
		{"decimal entities", "&#60;b&#62;", nil},
		{"hex entities", "&#x3C;div&#x3E;", nil},
		{"an escape as an entity", "&#27;[31m", nil},
		// Reference links: full and collapsed are checked, shortcuts not.
		{"full reference", "[x][missing]", []MessageProblem{undefined("missing")}},
		{"collapsed reference", "[missing][]", []MessageProblem{undefined("missing")}},
		{"shortcut", "[missing]", nil},
		{"each use", "[x][missing] [missing][]", []MessageProblem{undefined("missing"), undefined("missing")}},
		{"case folds", "[x][Guide]\n\n[guide]: /u", nil},
		{"whitespace collapses", "[x][ GUIDE  ]\n\n[guide]: /u", nil},
		{"inner whitespace", "[x][a  b]\n\n[A B]: /u", nil},
		{"a newline in a label", "[x][a\nb]\n\n[a b]: /u", nil},
		{"full case folding", "[x][ß]\n\n[SS]: /u", nil},
		{"capital sharp s", "[x][ẞ]\n\n[ss]: /u", nil},
		{"titlecase", "[x][Ǆ]\n\n[ǆ]: /u", nil},
		{"Greek", "[x][ΑΒΓ]\n\n[αβγ]: /u", nil},
		{"collapsed, defined", "[X][]\n\n[x]: /u", nil},
		{"empty destination counts", "[x][y]\n\n[y]: <>", nil},
		{"label's case kept, whitespace collapsed", "[x][Not  Here]", []MessageProblem{undefined("Not Here")}},
		{"label trimmed, line break collapsed", "[x][ Not\n Here ]", []MessageProblem{undefined("Not Here")}},
		{"escaped bracket", `[x][\]]`, []MessageProblem{undefined(`\]`)}},
		{"chained", "[x][y][z]", []MessageProblem{undefined("y"), undefined("z")}},
		{"a definition is not a use", "[x][y]: /u", []MessageProblem{undefined("y")}},
		{"HTML in a label", "[x][<b>]", []MessageProblem{undefined("<b>"), html("<b>")}},
		{"in order", "<b>[x][y]</b>", []MessageProblem{html("<b>"), undefined("y"), html("</b>")}},
		{"in a table", "|a|b|\n|-|-|\n|`<b>`|[x][y]|", []MessageProblem{undefined("y")}},
		// Image references.
		{"full image reference", "![alt][img]", []MessageProblem{undefined("img")}},
		{"collapsed image reference", "![img][]", []MessageProblem{undefined("img")}},
		{"shortcut image", "![img]", nil},
		{"defined image", "![alt][img]\n\n[img]: /i.png", nil},
		{"image in a link", "[![alt][img]][link]", []MessageProblem{undefined("link"), undefined("img")}},
		// Footnotes are not links: an undefined one is text.
		{"undefined footnote", "Text[^1]", nil},
		{"defined footnote", "Text[^1]\n\n[^1]: note", nil},
		{"footnote as a full label", "[x][^1]", nil},
		{"footnote as a collapsed label", "[^1][]", nil},
		{"HTML in a footnote", "[^1]\n\n[^1]: <b>note</b>", []MessageProblem{html("<b>"), html("</b>")}},
		// The other extensions sb turns on.
		{"front matter", "---\ntitle: <b>\n---\ntext", nil},
		{"after front matter", "---\ntitle: x\n---\n<b>", []MessageProblem{html("<b>")}},
		{"heading", "# <b>H</b>", []MessageProblem{html("<b>"), html("</b>")}},
		{"task", "- [ ] <b>task</b>", []MessageProblem{html("<b>"), html("</b>")}},
		{"definition list", "Term\n: <b>def</b>", []MessageProblem{html("<b>"), html("</b>")}},
		{"strikethrough", "~~<b>~~", []MessageProblem{html("<b>")}},
		{"superscript", "^<b>^", []MessageProblem{html("<b>")}},
		// Sanitising first, as sb's terminal display does: escape sequences
		// go with their payloads, C1 controls become their 7-bit forms or
		// go, a carriage return keeps what follows it, other controls go,
		// and tabs and newlines stay.
		{"SGR inside a tag", "<b\x1b[31m>", []MessageProblem{html("<b>")}},
		{"SGR around", "\x1b[31m<b>\x1b[0m", []MessageProblem{html("<b>")}},
		{"SGR around a link", "\x1b[31m[x][y]\x1b[0m", []MessageProblem{undefined("y")}},
		{"SGR in a label", "[x][y\x1b[1m]\n\n[y]: /u", nil},
		{"OSC ended by BEL", "\x1b]0;title\x07<b>", []MessageProblem{html("<b>")}},
		{"OSC ended by ST", "\x1b]0;title\x1b\\<b>", []MessageProblem{html("<b>")}},
		{"a tag inside an OSC", "\x1b]0;<b>\x07text", nil},
		{"hyperlink", "\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\", nil},
		{"unterminated OSC", "\x1b]0;rest <b> unterminated", nil},
		{"DCS", "\x1bP payload <b> \x1b\\<i>", []MessageProblem{html("<i>")}},
		{"APC", "\x1b_apc <b>\x1b\\<i>", []MessageProblem{html("<i>")}},
		{"PM", "\x1b^pm <b>\x1b\\<i>", []MessageProblem{html("<i>")}},
		{"SOS", "\x1bXsos <b>\x1b\\<i>", []MessageProblem{html("<i>")}},
		{"ESC c", "\x1bc<b>", []MessageProblem{html("<b>")}},
		{"an ESC in a tag", "<\x1bb>", nil},
		{"C1 CSI", "\u009b31m<b>", []MessageProblem{html("<b>")}},
		{"C1 OSC", "\u009d0;t\x07<b>", []MessageProblem{html("<b>")}},
		{"C1 DCS to C1 ST", "\u0090payload\u009c<b>", nil},
		{"other C1 dropped", "\u0085<b>", []MessageProblem{html("<b>")}},
		{"text after CR", "junk\r<b>", []MessageProblem{html("<b>")}},
		{"trailing CR", "<b>\r", []MessageProblem{html("<b>")}},
		{"text before CR overwritten", "<b>\rplain", nil},
		{"CRLF", "\r\n<b>", []MessageProblem{html("<b>")}},
		{"CR then escape", "a\r\x1b[31m<b>", []MessageProblem{html("<b>")}},
		{"tab kept: indented code", "\t<b>", nil},
		{"tab kept: nested list", "- a\n\t- <b>", []MessageProblem{html("<b>")}},
		{"tab inside a line", "x\t<b>", []MessageProblem{html("<b>")}},
		{"newline kept", "<b>\n\t<i>", []MessageProblem{html("<b>")}},
		{"NUL", "\x00<b>", []MessageProblem{html("<b>")}},
		{"DEL in a tag", "<\x7fb>", []MessageProblem{html("<b>")}},
		{"backspace in a tag", "<b\x08>", []MessageProblem{html("<b>")}},
		{"format characters stay", "\u200b<b>\u202e", []MessageProblem{html("<b>")}},
		// Nothing to report.
		{"empty", "", nil},
		{"plain", "Plain text.", nil},
	}
	ctx := context.Background()
	for _, engine := range engines {
		t.Run(engine.name, func(t *testing.T) {
			checker, err := newChecker(ctx, engine.interpretFor)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = checker.Close(ctx) })
			for _, c := range cases {
				got, err := checker.MessageProblems(ctx, c.message)
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				if !slices.Equal(got, c.want) {
					t.Errorf("%s: MessageProblems(%q) = %q, want %q", c.name, c.message, got, c.want)
				}
			}
		})
	}
}

// Every message of the conformance corpus's Markdown cases (Saltbox
// b2c70e47: invalid-markdown.yml, invalid-markdown-dialect.yml and
// valid-markdown-dialect.yml), as YAML decodes it, with the codes its
// expect list gives that entry, in order.
func TestCorpusMarkdownCases(t *testing.T) {
	const (
		e020 = CodeMessageHTML
		e021 = CodeMessageUndefinedLink
	)
	cases := []struct {
		file, title, message string
		want                 []string
	}{
		{"invalid-markdown.yml", "Inline HTML", "Read <b>this</b>, not `<i>this</i>` or [this].", []string{e020, e020}},
		{"invalid-markdown.yml", "Undefined reference", "See [the guide][guide].", []string{e021}},
		{"invalid-markdown-dialect.yml", "Comment", "Text <!-- a comment --> more.", []string{e020}},
		{"invalid-markdown-dialect.yml", "Processing instruction", "Text <?php echo 1; ?> more.", []string{e020}},
		{"invalid-markdown-dialect.yml", "Declaration", "Text <!DOCTYPE html> more.", []string{e020}},
		{"invalid-markdown-dialect.yml", "CDATA", "Text <![CDATA[ x ]]> more.", []string{e020}},
		{"invalid-markdown-dialect.yml", "Table cell", "| a | b |\n| - | - |\n| <br> | x |\n", []string{e020}},
		{"invalid-markdown-dialect.yml", "Bare URL", "See https://example.com/<b>x</b> here.", []string{e020, e020}},
		{"invalid-markdown-dialect.yml", "Collapsed reference", "See [nowhere][].", []string{e021}},
		{"invalid-markdown-dialect.yml", "Image reference", "Look: ![a picture][pic]", []string{e021}},
		{"valid-markdown-dialect.yml", "Math", "Inline $<b>x</b>$ and display $$<i>y</i>$$.", nil},
		{"valid-markdown-dialect.yml", "Autolinks", "See <https://example.com> and <someone@example.com>.", nil},
		{"valid-markdown-dialect.yml", "Entities", "Write &lt;b&gt; and &#60;i&#62; as text.", nil},
		{"valid-markdown-dialect.yml", "Fenced code", "```\n<div>code</div>\n```\n", nil},
		{"valid-markdown-dialect.yml", "Footnotes", "A note[^n] and another[^missing].\n\n[^n]: The note.\n", nil},
		{
			"valid-markdown-dialect.yml", "Labels",
			"See [the guide][The   Guide], [GUIDE][] and [x][STRASSE].\n\n[the guide]: https://example.com\n[guide]: https://example.com\n[straße]: https://example.com\n",
			nil,
		},
		{"valid-markdown-dialect.yml", "Shortcut", "A [shortcut] alone.", nil},
		{
			"valid-markdown-dialect.yml", "Extensions",
			"> [!NOTE]\n> A note.\n\n- [x] ~~done~~\n- [ ] open\n\n| a | b |\n| - | - |\n| 1 | 2 |\n",
			nil,
		},
	}
	ctx := context.Background()
	for _, engine := range engines {
		t.Run(engine.name, func(t *testing.T) {
			checker, err := newChecker(ctx, engine.interpretFor)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = checker.Close(ctx) })
			for _, c := range cases {
				problems, err := checker.MessageProblems(ctx, c.message)
				if err != nil {
					t.Fatalf("%s %q: %v", c.file, c.title, err)
				}
				var got []string
				for _, problem := range problems {
					got = append(got, problem.Code)
				}
				if !slices.Equal(got, c.want) {
					t.Errorf("%s %q: codes %q (%q), want %q", c.file, c.title, got, problems, c.want)
				}
			}
		})
	}
}

type markdownVector struct {
	line    int
	message string
	// want holds each problem's code, and its Detail and Subject in hex.
	want []MessageProblem
}

func readMarkdownVectors(t *testing.T) []markdownVector {
	t.Helper()
	file, err := os.Open("testdata/markdown-vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	var vectors []markdownVector
	problems := 0
	scanner := bufio.NewScanner(file)
	scanner.Buffer(nil, 1<<20)
	for line := 1; scanner.Scan(); line++ {
		text := scanner.Text()
		if strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Fields(text)
		if len(fields) < 2 {
			t.Fatalf("markdown-vectors.txt:%d: want at least 2 fields, got %q", line, text)
		}
		message, err := unhex(fields[0])
		if err != nil {
			t.Fatalf("markdown-vectors.txt:%d: %v", line, err)
		}
		count, err := strconv.Atoi(fields[1])
		if err != nil || len(fields) != 2+3*count {
			t.Fatalf("markdown-vectors.txt:%d: %d problems in %d fields (%v)", line, count, len(fields), err)
		}
		v := markdownVector{line: line, message: message}
		for i := 2; i < len(fields); i += 3 {
			var code string
			switch fields[i] {
			case "20":
				code = CodeMessageHTML
			case "21":
				code = CodeMessageUndefinedLink
			default:
				t.Fatalf("markdown-vectors.txt:%d: unknown code %s", line, fields[i])
			}
			v.want = append(v.want, MessageProblem{code, fields[i+1], fields[i+2]})
		}
		problems += count
		vectors = append(vectors, v)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(vectors) < 1000 || problems < 500 {
		t.Fatalf("only %d vectors with %d problems", len(vectors), problems)
	}
	return vectors
}

func hexOrDash(text string) string {
	if text == "" {
		return "-"
	}
	return hex.EncodeToString([]byte(text))
}

// The module gives the answers the native build of the same Rust code
// records in testdata/markdown-vectors.txt (wasm-build/native-check.sh),
// with wazero's interpreter and with its compiler, Go's wording included.
func TestModuleGivesTheNativeMarkdownAnswers(t *testing.T) {
	const shards = 4
	vectors := readMarkdownVectors(t)
	ctx := context.Background()
	for _, engine := range engines {
		for shard := range shards {
			t.Run(fmt.Sprintf("%s/%d", engine.name, shard), func(t *testing.T) {
				t.Parallel()
				checker, err := newChecker(ctx, engine.interpretFor)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = checker.Close(ctx) })
				for i, v := range vectors {
					if i%shards != shard {
						continue
					}
					got, err := checker.MessageProblems(ctx, v.message)
					if err != nil {
						t.Fatalf("markdown-vectors.txt:%d: %v", v.line, err)
					}
					recorded := make([]MessageProblem, len(got))
					for i, problem := range got {
						recorded[i] = MessageProblem{problem.Code, hexOrDash(problem.Detail), hexOrDash(problem.Subject)}
					}
					if !slices.Equal(recorded, v.want) {
						t.Errorf("markdown-vectors.txt:%d: MessageProblems(%q) = %q, want (in hex) %q", v.line, v.message, got, v.want)
					}
				}
				pages, ok := checker.engine.inst.module.Memory().Grow(0)
				if !ok || pages > vectorPages {
					t.Errorf("memory is %d pages after the vectors, want at most %d", pages, vectorPages)
				}
			})
		}
	}
}

func TestMessageCallerErrors(t *testing.T) {
	if _, err := MessageProblems(t.Context(), strings.Repeat("a", MaxMessageBytes+1)); err == nil {
		t.Error("a message past MaxMessageBytes was checked")
	}
	if _, err := MessageProblems(t.Context(), "a\xffb"); err == nil {
		t.Error("a message that isn't UTF-8 was checked")
	}
	if got, err := MessageProblems(t.Context(), "<b>"); err != nil || !slices.Equal(got, []MessageProblem{html("<b>")}) {
		t.Errorf("after the errors: %q, %v", got, err)
	}
}

// The longest messages fit the memory limit, even those that need the most
// memory measured (">", 3,133 pages of memoryLimitPages's 4,096); an instance grown past keepPages is dropped afterwards,
// and the next call gets a fresh one. Compiled only: interpreting a
// megabyte of brackets takes seconds.
func TestHugeMessages(t *testing.T) {
	ctx := context.Background()
	checker, err := newChecker(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = checker.Close(ctx) })
	for _, c := range []struct {
		unit     string
		problems int
		// small is a message that needs little memory: its instance is kept.
		small bool
	}{
		{"[", 0, false},
		{">", 0, false},
		{"a\n", 0, false},
		{"[x][]", MaxMessageBytes / 5, false},
		{"<b>", MaxMessageBytes / 3, false},
		// What 1 MiB of \L escapes in double quotes decodes to.
		{"\u2028", 0, true},
	} {
		message := strings.Repeat(c.unit, MaxMessageBytes/len(c.unit))
		got, err := checker.MessageProblems(ctx, message)
		if err != nil {
			t.Fatalf("%q × %d: %v", c.unit, len(message)/len(c.unit), err)
		}
		if len(got) != c.problems {
			t.Errorf("%q × %d: %d problems, want %d", c.unit, len(message)/len(c.unit), len(got), c.problems)
		}
		if (checker.engine.inst != nil) != c.small {
			t.Errorf("%q × %d: instance kept %v, want %v", c.unit, len(message)/len(c.unit), checker.engine.inst != nil, c.small)
		}
	}
	if got, err := checker.MessageProblems(ctx, "<b>"); err != nil || !slices.Equal(got, []MessageProblem{html("<b>")}) {
		t.Errorf("after the huge messages: %q, %v", got, err)
	}
	if checker.engine.inst == nil {
		t.Error("a small call's instance wasn't kept")
	}
}

// A Checker compiles the module before a message longer than
// interpretBytes, rather than interpret it, where wazero compiles.
func TestLongMessagesAreCompiled(t *testing.T) {
	ctx := context.Background()
	checker, err := NewChecker(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = checker.Close(ctx) })
	if _, err := checker.MessageProblems(ctx, strings.Repeat("a", interpretBytes)); err != nil {
		t.Fatal(err)
	}
	if checker.engine.native {
		t.Fatal("compiled for a message of interpretBytes")
	}
	if _, err := checker.MessageProblems(ctx, strings.Repeat("a", interpretBytes+1)); err != nil {
		t.Fatal(err)
	}
	if checker.engine.native != nativeCompiler() {
		t.Errorf("after a message longer than interpretBytes, native is %v, want %v", checker.engine.native, nativeCompiler())
	}
}

// The decoder takes the module's output apart exactly, and refuses output
// that doesn't add up.
func TestMarkdownOutputDecoding(t *testing.T) {
	problem := func(code byte, subject string) []byte {
		return append([]byte{code, byte(len(subject)), 0, 0, 0}, subject...)
	}
	two := slices.Concat(problem(20, "<b>"), problem(21, "a…"))
	if got, err := messageProblems(2, two); err != nil || !slices.Equal(got, []MessageProblem{html("<b>"), undefined("a…")}) {
		t.Errorf("two problems: %q, %v", got, err)
	}
	if got, err := messageProblems(0, nil); err != nil || got == nil || len(got) != 0 {
		t.Errorf("none: %#v, %v", got, err)
	}
	for _, bad := range []struct {
		name   string
		count  uint32
		output []byte
	}{
		{"not UTF-8", markdownNotUTF8, nil},
		{"too few problems", 1, two},
		{"too many problems", 3, two},
		{"a count past the output", 1 << 30, two},
		{"cut short", 2, two[:len(two)-1]},
		{"a length past the end", 1, []byte{20, 0xff, 0xff, 0xff, 0xff, 'a'}},
		{"unknown code", 1, problem(22, "x")},
		{"no output", 1, nil},
	} {
		if got, err := messageProblems(bad.count, bad.output); err == nil {
			t.Errorf("%s: decoded %q", bad.name, got)
		}
	}
}

// BenchmarkMessageProblems measures one call for messages like the
// corpus's, once started, and a long one.
func BenchmarkMessageProblems(b *testing.B) {
	ctx := context.Background()
	messages := map[string]string{
		"short": "Read <b>this</b>, not `<i>this</i>` or [this].",
		"clean": "Sonarr's config moved to `/opt/sonarr`. See [the guide][guide].\n\n[guide]: https://docs.saltbox.dev/",
		"4KiB":  strings.Repeat("Some **text** with [a link](https://example.com) and `code`.\n", 64),
	}
	for _, engine := range engines {
		for name, message := range messages {
			b.Run(engine.name+"/"+name, func(b *testing.B) {
				checker, err := newChecker(ctx, engine.interpretFor)
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = checker.Close(ctx) })
				for b.Loop() {
					if _, err := checker.MessageProblems(ctx, message); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
