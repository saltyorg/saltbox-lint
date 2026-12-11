//! The native half of the Markdown cross-check: `markdown::problems`, built
//! for the host, gives exactly the answers recorded in
//! `../testdata/markdown-vectors.txt`, which the Go tests require of the
//! WebAssembly module. `ANNREGEX_MARKDOWN_VECTORS` names another copy of the
//! file; `ANNREGEX_WRITE_VECTORS=1` rewrites it from this build.

use annregex::markdown::{Problem, problems};
use std::collections::HashSet;
use std::fmt::Write as _;

/// Messages the corpus, sb's tests and the brief name, and the syntax each
/// answer hangs on.
const FIXED: &[&str] = &[
    // The conformance corpus (invalid-markdown.yml).
    "Read <b>this</b>, not `<i>this</i>` or [this].",
    "See [the guide][guide].",
    // invalid-markdown-dialect.yml and valid-markdown-dialect.yml.
    "Text <!-- a comment --> more.",
    "Text <?php echo 1; ?> more.",
    "Text <!DOCTYPE html> more.",
    "Text <![CDATA[ x ]]> more.",
    "| a | b |\n| - | - |\n| <br> | x |\n",
    "See https://example.com/<b>x</b> here.",
    "See [nowhere][].",
    "Look: ![a picture][pic]",
    "Inline $<b>x</b>$ and display $$<i>y</i>$$.",
    "See <https://example.com> and <someone@example.com>.",
    "Write &lt;b&gt; and &#60;i&#62; as text.",
    "```\n<div>code</div>\n```\n",
    "A note[^n] and another[^missing].\n\n[^n]: The note.\n",
    "See [the guide][The   Guide], [GUIDE][] and [x][STRASSE].\n\n[the guide]: https://example.com\n[guide]: https://example.com\n[straße]: https://example.com\n",
    "A [shortcut] alone.",
    "> [!NOTE]\n> A note.\n\n- [x] ~~done~~\n- [ ] open\n\n| a | b |\n| - | - |\n| 1 | 2 |\n",
    // sb's tests (`crates/tui/src/markdown.rs`, `the_markdown_problems`).
    "Text <b>bold</b> and [docs][guide].\n\n<div>\nraw\n</div>\n\nAlso [missing][], not [beta].",
    "`<b>` in code, [defined][d], [plain](https://example.com), <https://example.com>.\n\n```html\n<div></div>\n```\n\n[d]: https://example.com\n",
    "<p class=\"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\">",
    "<p class=\"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\">",
    "<p class=\"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\">",
    "  <div>  \nsecond line",
    "",
    "Plain text.",
    // Math: its content is math, not HTML.
    "$<b>$",
    "Inline $x<y>z$ math",
    "$a$ <b>",
    "$$\n<div>\n$$",
    "$$<b>$$ and <i>",
    "$ <b> $",
    "\\$<b>\\$",
    // Code spans and blocks.
    "`<b>`",
    "``<b> ` </b>``",
    "`unclosed <b>",
    "```\n<div>\n```",
    "~~~\n<div>\n~~~",
    "    <div>",
    "text\n    <div>",
    // Autolinks, e-mail autolinks and what is HTML instead.
    "<https://example.com>",
    "<user@example.com>",
    "<mailto:a@b.c>",
    "<ftp://x>",
    "<foo>",
    "<a href=\"x\">link</a>",
    "<foo bar>",
    "< b>",
    "<b",
    "a < b > c",
    "<1b>",
    // Entities and character references.
    "&lt;b&gt;",
    "&#60;b&#62;",
    "&#x3C;div&#x3E;",
    "&amp;",
    "&#27;[31m",
    "&nosuch;",
    // Other HTML.
    "<!-- comment -->",
    "<!-- multi\nline -->",
    "text <!-- c --> text",
    "<?php echo 1; ?>",
    "<![CDATA[x]]>",
    "<!DOCTYPE html>",
    "</div>",
    "<div/>",
    "<script>\nx\n</script>",
    "<pre>\n<b>\n</pre>",
    "> <b>quoted</b>",
    "- <i>item</i>",
    "1. <i>item</i>",
    "**<b>**",
    "\\<b>",
    // Reference links and images.
    "[x][missing]",
    "[missing][]",
    "[missing]",
    "[x][missing] [missing][]",
    "[x][Guide]\n\n[guide]: /u",
    "[x][ GUIDE  ]\n\n[guide]: /u",
    "[x][a  b]\n\n[A B]: /u",
    "[x][a\nb]\n\n[a b]: /u",
    "[x][Not  Here]",
    "[x][ Not\n Here ]",
    "[x][ß]\n\n[SS]: /u",
    "[x][ẞ]\n\n[ss]: /u",
    "[x][Ǆ]\n\n[ǆ]: /u",
    "[x][ΑΒΓ]\n\n[αβγ]: /u",
    "[x][]\n\n[x]: /u",
    "[X][]\n\n[x]: /u",
    "[x][y][z]",
    "[x][y]: /u",
    "[x] [y]",
    "[x](/u)",
    "[x][y]\n\n[y]: <>",
    "[x][\\]]",
    "[x][a]b]",
    "[x][]]",
    "[]",
    "[][]",
    "[x][ ]",
    "![alt][img]",
    "![img][]",
    "![img]",
    "![alt][img]\n\n[img]: /i.png",
    "[![alt][img]][link]",
    "[x][<b>]",
    "[<b>][y]",
    "`[x][y]`",
    "<b>[x][y]</b>",
    // Footnotes.
    "Text[^1]",
    "Text[^1]\n\n[^1]: note",
    "[^1]: definition only",
    "[x][^1]",
    "[^1][]",
    "Text[^a b]",
    "[^1]\n\n[^1]: <b>note</b>",
    // Front matter, headings, tables, task and definition lists.
    "---\ntitle: <b>\n---\ntext",
    "---\ntitle: x\n---\n<b>",
    "# H {#id .class}",
    "# <b>H</b>",
    "Title\n=====\n<i>x</i>",
    "|a|b|\n|-|-|\n|<b>|x|",
    "|a|b|\n|-|-|\n|`<b>`|[x][y]|",
    "- [ ] <b>task</b>",
    "- [x] [y][z]",
    "Term\n: <b>def</b>",
    "~~<b>~~",
    "^<b>^",
    "~<b>~",
    "H~2~O and x^2^",
    // Sanitising: escape sequences, C1, CR, other C0 and DEL dropped; tabs
    // and newlines kept.
    "<b\x1b[31m>",
    "\x1b[31m<b>\x1b[0m",
    "\x1b[31m[x][y]\x1b[0m",
    "\x1b]0;title\x07<b>",
    "\x1b]0;title\x1b\\<b>",
    "\x1b]0;<b>\x07text",
    "\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\",
    "\x1b]0;rest <b> unterminated",
    "\x1bP payload <b> \x1b\\<i>",
    "\x1b_apc <b>\x1b\\<i>",
    "\x1b^pm <b>\x1b\\<i>",
    "\x1bXsos <b>\x1b\\<i>",
    "\x1bc<b>",
    "\x1b(B<b>",
    "\x1b[?25l<b>",
    "\x1b[31\u{e9}m<b>",
    "\x1b[31\x18<b>",
    "\x1b[31\x1a<b>",
    "\x1b]0;\u{201c}\x07<b>",
    "\x1bP\u{201c}<b>\x1b\\<i>",
    "\u{9b}31m<b>",
    "\u{9d}0;t\x07<b>",
    "\u{90}payload\u{9c}<b>",
    "\u{9f}apc\x1b\\<b>",
    "\u{85}<b>",
    "\u{80}<b>\u{9c}",
    "<\u{1b}b>",
    "junk\r<b>",
    "<b>\r",
    "a\r\r",
    "<b>\rplain",
    "a\r\x1b[31m<b>",
    "a\r\x00<b>",
    "\r\n<b>",
    "\t<b>",
    "<b>\n\t<i>",
    "- a\n\t- <b>",
    "x\t<b>",
    "\x00<b>",
    "\x7f<b>",
    "<\x7fb>",
    "<b\x08>",
    "[x\x1b[1m][y]",
    "[x][y\x1b[1m]\n\n[y]: /u",
    "\u{200b}<b>\u{202e}",
];

/// A fixed pseudo-random sample of messages over Markdown, HTML and
/// escape-sequence fragments.
fn random(inputs: &mut Vec<String>) {
    const PIECES: &[&str] = &[
        "<b>",
        "</b>",
        "<div>",
        "<!--",
        "-->",
        "<https://x>",
        "<a@b.c>",
        "<",
        ">",
        "\n",
        "\n\n",
        "`",
        "``",
        "```\n",
        "$",
        "$$",
        "[",
        "]",
        "[x]",
        "[x][y]",
        "[x][]",
        "[]",
        "(",
        ")",
        "![",
        "\\",
        "&lt;",
        "&#60;",
        "&amp;",
        "\x1b",
        "\x1b[",
        "31m",
        "\x1b]",
        "\x07",
        "\x1b\\",
        "\r",
        "\t",
        "\u{9b}",
        "\u{9c}",
        "\u{90}",
        "\u{85}",
        "a",
        "b",
        " ",
        "    ",
        "- ",
        "> ",
        "# ",
        "|",
        "---",
        "^",
        "~",
        "*",
        "_",
        ":",
        "[^1]",
        "[y]: /u",
        "[^1]: n",
        "é",
        "\u{201c}",
        "\x00",
        "\x7f",
    ];
    let mut state: u64 = 0x6d61_726b_646f_776e;
    let mut next = move |below: usize| {
        state ^= state << 13;
        state ^= state >> 7;
        state ^= state << 17;
        let below = u64::try_from(below).expect("a small bound");
        usize::try_from(state % below).expect("below a usize")
    };
    for _ in 0..1500 {
        let pieces = 1 + next(16);
        let text: String = (0..pieces).map(|_| PIECES[next(PIECES.len())]).collect();
        inputs.push(text);
    }
}

fn inputs() -> Vec<String> {
    let mut inputs: Vec<String> = FIXED.iter().map(|s| (*s).to_string()).collect();
    random(&mut inputs);
    let mut seen = HashSet::new();
    inputs.retain(|input| seen.insert(input.clone()));
    inputs
}

fn hex(bytes: &[u8]) -> String {
    if bytes.is_empty() {
        return "-".to_string();
    }
    bytes.iter().fold(String::new(), |mut out, byte| {
        let _ = write!(out, "{byte:02x}");
        out
    })
}

/// One line per message: the message in hex, the number of problems, then
/// each problem's code, sb's wording in hex and its subject in hex.
fn render(inputs: &[String]) -> String {
    let mut out = String::from(
        "# annregex Markdown test vectors: <message hex> <count> then, per problem,\n\
         # <code> <wording hex> <subject hex>; codes 20 ANN-E020, 21 ANN-E021; - is empty.\n\
         # Written by wasm-build/tests/markdown_vectors.rs (ANNREGEX_WRITE_VECTORS=1).\n",
    );
    for input in inputs {
        let found = problems(input);
        let _ = write!(out, "{} {}", hex(input.as_bytes()), found.len());
        for problem in &found {
            let (code, subject) = match problem {
                Problem::Html(html) => (20, html),
                Problem::UndefinedLink(label) => (21, label),
            };
            let _ = write!(
                out,
                " {code} {} {}",
                hex(problem.to_string().as_bytes()),
                hex(subject.as_bytes())
            );
        }
        out.push('\n');
    }
    out
}

#[test]
fn the_native_build_gives_the_recorded_markdown_answers() {
    let path = std::env::var("ANNREGEX_MARKDOWN_VECTORS").unwrap_or_else(|_| {
        format!(
            "{}/../testdata/markdown-vectors.txt",
            env!("CARGO_MANIFEST_DIR")
        )
    });
    let rendered = render(&inputs());
    if std::env::var("ANNREGEX_WRITE_VECTORS").as_deref() == Ok("1") {
        std::fs::write(&path, rendered).expect("write the vectors");
        return;
    }
    let recorded = std::fs::read_to_string(&path).expect("read the vectors");
    for (number, (want, got)) in recorded.lines().zip(rendered.lines()).enumerate() {
        assert_eq!(want, got, "line {}", number + 1);
    }
    assert_eq!(
        recorded.lines().count(),
        rendered.lines().count(),
        "line count"
    );
    assert_eq!(recorded, rendered);
}

/// sb's own examples, with their expected answers (sb-rust
/// `crates/tui/src/markdown.rs`, `the_markdown_problems`).
#[test]
fn sb_examples() {
    assert_eq!(
        problems(
            "Text <b>bold</b> and [docs][guide].\n\n<div>\nraw\n</div>\n\nAlso [missing][], not [beta]."
        ),
        vec![
            Problem::Html("<b>".to_owned()),
            Problem::Html("</b>".to_owned()),
            Problem::UndefinedLink("guide".to_owned()),
            Problem::Html("<div>".to_owned()),
            Problem::UndefinedLink("missing".to_owned()),
        ]
    );
    assert_eq!(
        Problem::Html("<b>".to_owned()).to_string(),
        "`message` has HTML, which sb shows as text: '<b>'"
    );
    assert_eq!(
        Problem::UndefinedLink("guide".to_owned()).to_string(),
        "`message` links to '[guide]', which it doesn't define"
    );
}
