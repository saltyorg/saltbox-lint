//! sb's `DisplayText::from_bytes(bytes, false)` for one tab- and
//! newline-free piece of a message: escape sequences, control characters
//! and C1 dropped, the text after a line's last carriage return kept.
//!
//! Copied from sb-rust `crates/term-ui/src/text.rs` (`plain`, `seven_bit`,
//! `parse_full`, `Sink`; GPL-3.0-only, see ../PROVENANCE.md), with what the
//! announcements check never reaches left out: colour (it is off, so no
//! CSI is kept and `csi_dispatch` keeps the trait's empty default),
//! resumes, and tab stops and line splitting (`markdown::sanitized` splits
//! each line at its tabs before calling, so a piece holds neither a tab
//! nor a newline). Everything else is sb's: the same anstyle-parse 1.0.0
//! state machine, fed the same bytes, with the same callbacks.

use anstyle_parse::{DefaultCharAccumulator, Parser, Perform};

const ESC: u8 = 0x1b;

/// What the parser is given for a non-ASCII character: U+0080, which
/// [`seven_bit`] has already removed from the text, so a print of it is
/// always the stand-in (sb's `STAND_IN`).
const STAND_IN: char = '\u{80}';

/// `piece` as `DisplayText::from_bytes(piece.as_bytes(), false).as_str()`
/// gives it. `piece` holds no tab and no newline.
pub fn sanitized_piece(piece: &str) -> String {
    debug_assert!(!piece.contains(['\t', '\n']), "{piece:?}");
    if let Some(text) = plain(piece.as_bytes()) {
        return text;
    }
    parse_full(piece)
}

/// sb's `plain`: the piece as it is, when it holds no control character
/// (no C0, DEL or C1). The input is already UTF-8 here.
fn plain(bytes: &[u8]) -> Option<String> {
    if bytes.iter().any(|&b| (b < 0x20 && b != b'\n') || b == 0x7f) {
        return None;
    }
    let text = std::str::from_utf8(bytes).ok()?;
    if bytes.contains(&0xc2)
        && bytes
            .windows(2)
            .any(|pair| matches!(pair, [0xc2, 0x80..=0x9f]))
    {
        return None;
    }
    Some(text.to_owned())
}

/// sb's `seven_bit`: the 8-bit C1 forms as their 7-bit `ESC` forms, the
/// rest of C1 dropped.
fn seven_bit(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for c in text.chars() {
        match c {
            '\u{90}' => out.push_str("\x1bP"),
            '\u{98}' => out.push_str("\x1bX"),
            '\u{9b}' => out.push_str("\x1b["),
            '\u{9d}' => out.push_str("\x1b]"),
            '\u{9e}' => out.push_str("\x1b^"),
            '\u{9f}' => out.push_str("\x1b_"),
            '\u{80}'..='\u{9f}' => {}
            c => out.push(c),
        }
    }
    out
}

/// sb's `parse_full`, without resumes and colour.
fn parse_full(piece: &str) -> String {
    let text = seven_bit(piece);
    let mut sink = Sink {
        text: String::with_capacity(text.len()),
        line_start: 0,
        after_cr: false,
        pending: STAND_IN,
    };
    let mut parser = Parser::<DefaultCharAccumulator>::new();
    for c in text.chars() {
        match u8::try_from(c) {
            Ok(byte) if byte.is_ascii() => {
                if byte == ESC {
                    sink.text_follows();
                }
                parser.advance(&mut sink, byte);
            }
            _ => {
                sink.pending = c;
                let mut buf = [0; 4];
                for &byte in STAND_IN.encode_utf8(&mut buf).as_bytes() {
                    parser.advance(&mut sink, byte);
                }
            }
        }
    }
    sink.text
}

/// sb's `Sink`, the fields a colourless, resume-free parse of one line
/// uses.
struct Sink {
    text: String,
    line_start: usize,
    /// A carriage return was seen on this line and nothing since.
    after_cr: bool,
    /// The non-ASCII character the stand-in being parsed stands for.
    pending: char,
}

impl Sink {
    /// Something other than CR or newline follows on this line: after a
    /// CR, the line starts again from here.
    fn text_follows(&mut self) {
        if self.after_cr {
            self.after_cr = false;
            self.text.truncate(self.line_start);
        }
    }
}

impl Perform for Sink {
    fn print(&mut self, c: char) {
        self.text_follows();
        let c = if c == STAND_IN { self.pending } else { c };
        // The ground state prints DEL (0x7F); C1 is gone already.
        if c.is_control() {
            return;
        }
        self.text.push(c);
    }

    fn execute(&mut self, byte: u8) {
        match byte {
            b'\r' => self.after_cr = true,
            // No tab or newline reaches here (see `sanitized_piece`).
            _ => self.text_follows(),
        }
    }
}
