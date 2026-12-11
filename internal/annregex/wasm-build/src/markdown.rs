//! sb's Markdown checks of an announcement's `message` (ANN-E020 HTML,
//! ANN-E021 undefined reference link): `problems`, `snippet`, `sanitized`
//! and `Problem` copied from sb-rust `crates/tui/src/markdown.rs`
//! (GPL-3.0-only, see ../PROVENANCE.md), over pulldown-cmark 0.13.6 with
//! tui-markdown 0.3.12's options, as sb parses it.

use crate::display_text::sanitized_piece;

/// What an announcement's Markdown can't show as its author meant.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Problem {
    /// HTML, a block or inline: its first line, trimmed, cut to 40
    /// characters (`ANN-E020`).
    Html(String),
    /// A reference link (`[text][label]`, `[label][]`) whose label the
    /// message doesn't define: the label (`ANN-E021`).
    UndefinedLink(String),
}

impl std::fmt::Display for Problem {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Html(html) => write!(f, "`message` has HTML, which sb shows as text: '{html}'"),
            Self::UndefinedLink(label) => {
                write!(f, "`message` links to '[{label}]', which it doesn't define")
            }
        }
    }
}

/// sb's `sanitized`: each line split at its tabs, each piece through
/// `DisplayText` with colour off, the tabs and newlines put back.
#[must_use]
pub fn sanitized(message: &str) -> String {
    let mut clean = String::with_capacity(message.len());
    for (index, line) in message.split('\n').enumerate() {
        if index > 0 {
            clean.push('\n');
        }
        for (index, piece) in line.split('\t').enumerate() {
            if index > 0 {
                clean.push('\t');
            }
            clean.push_str(&sanitized_piece(piece));
        }
    }
    clean
}

/// sb's `problems`: the [`Problem`]s of `message`, in its order.
#[must_use]
pub fn problems(message: &str) -> Vec<Problem> {
    use pulldown_cmark::{BrokenLink, Event, LinkType, Options as Parse, Parser, Tag};
    let message = sanitized(message);
    // tui-markdown 0.3.12's options (renderer/mod.rs), as sb's.
    let mut options = Parse::empty();
    for option in [
        Parse::ENABLE_STRIKETHROUGH,
        Parse::ENABLE_TASKLISTS,
        Parse::ENABLE_HEADING_ATTRIBUTES,
        Parse::ENABLE_YAML_STYLE_METADATA_BLOCKS,
        Parse::ENABLE_SUPERSCRIPT,
        Parse::ENABLE_SUBSCRIPT,
        Parse::ENABLE_MATH,
        Parse::ENABLE_FOOTNOTES,
        Parse::ENABLE_DEFINITION_LIST,
        Parse::ENABLE_GFM,
        Parse::ENABLE_TABLES,
    ] {
        options.insert(option);
    }
    let undefined = std::cell::RefCell::new(Vec::new());
    // A shortcut (`[beta]` alone) is prose as often as a link: only
    // `[text][label]` and `[label][]` name a definition the message lacks.
    let callback = |link: BrokenLink<'_>| {
        if matches!(
            link.link_type,
            LinkType::Shortcut | LinkType::ShortcutUnknown
        ) {
            return None;
        }
        undefined.borrow_mut().push((
            link.span.start,
            Problem::UndefinedLink(link.reference.to_string()),
        ));
        None
    };
    let mut found: Vec<(usize, Problem)> = Vec::new();
    for (event, range) in
        Parser::new_with_broken_link_callback(&message, options, Some(callback)).into_offset_iter()
    {
        match event {
            // A block, one problem: its range is the whole block.
            Event::Start(Tag::HtmlBlock) => {
                let block = message.get(range.clone()).unwrap_or_default();
                found.push((range.start, Problem::Html(snippet(block))));
            }
            Event::InlineHtml(html) => found.push((range.start, Problem::Html(snippet(&html)))),
            _ => {}
        }
    }
    found.extend(undefined.into_inner());
    found.sort_by_key(|(at, _)| *at);
    found.into_iter().map(|(_, problem)| problem).collect()
}

/// sb's `snippet`: `html`'s first line, trimmed, cut to 40 characters.
fn snippet(html: &str) -> String {
    let line = html.lines().next().unwrap_or_default().trim();
    let mut cut: String = line.chars().take(40).collect();
    if line.chars().count() > 40 {
        cut.push('…');
    }
    cut
}
