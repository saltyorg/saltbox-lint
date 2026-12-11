//! How sb reads one component of an announcements pattern (contract
//! announcements.v1.md, "Patterns" and "Limits"): plain, a regex that
//! compiles, or a regex that doesn't (`ANN-C030` to `ANN-C032`); and sb's
//! Markdown checks of a message ([`markdown`]: `ANN-E020`, `ANN-E021`).
//!
//! `parse` and `build` are sb's own (sb-rust
//! `crates/ops/src/announcements/conditions.rs`, `parse`, `build` and
//! `compile`), with the same crates, versions and features, so a component
//! gets sb's answer and sb's reason. Built for wasm32-unknown-unknown, the
//! module exports a small ABI (see [`abi`]); built natively, the same
//! function backs the cross-check against the committed test vectors.

mod display_text;
pub mod markdown;

use regex_syntax::hir::{Hir, HirKind, Look};

/// How deep a component's groups, classes and repetitions may nest
/// (sb's `NEST_LIMIT`; `ANN-C032`).
pub const NEST_LIMIT: u32 = 200;

/// The most a component's anchored regex may compile to (sb's
/// `REGEX_SIZE`; `ANN-C031`).
pub const REGEX_SIZE: usize = 64 * 1024;

/// A component's classification. The values are the ABI's result codes.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[repr(u32)]
pub enum Code {
    /// Parses, Unicode off, to a literal of its own bytes: joined as a name.
    Plain = 0,
    /// A regex that compiles within the limits.
    Regex = 1,
    /// `ANN-C030`: a regex that doesn't parse or compile.
    Invalid = 30,
    /// `ANN-C031`: compiles to more than [`REGEX_SIZE`].
    TooBig = 31,
    /// `ANN-C032`: nests deeper than [`NEST_LIMIT`].
    TooDeep = 32,
}

/// A classification and, for a regex that doesn't compile, sb's one-line
/// reason (empty otherwise).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Outcome {
    pub code: Code,
    pub detail: String,
}

/// `component` parsed alone, Unicode off and bytes allowed, as sb's `parse`.
fn parse(component: &str) -> Result<Hir, (Code, String)> {
    regex_syntax::ParserBuilder::new()
        .unicode(false)
        .utf8(false)
        .nest_limit(NEST_LIMIT)
        .build()
        .parse(component)
        .map_err(|err| match err {
            regex_syntax::Error::Parse(err) => {
                let code = if matches!(
                    err.kind(),
                    regex_syntax::ast::ErrorKind::NestLimitExceeded(_)
                ) {
                    Code::TooDeep
                } else {
                    Code::Invalid
                };
                (code, err.kind().to_string())
            }
            regex_syntax::Error::Translate(err) => (Code::Invalid, err.kind().to_string()),
            other => (Code::Invalid, other.to_string()),
        })
}

/// `hir` anchored at both ends and compiled within [`REGEX_SIZE`], as sb's
/// `build`: the anchors wrap the parsed component, not its text.
fn build(hir: Hir) -> Result<regex::bytes::Regex, regex::Error> {
    let anchored = Hir::concat(vec![Hir::look(Look::Start), hir, Hir::look(Look::End)]);
    regex::bytes::RegexBuilder::new(&anchored.to_string())
        .unicode(false)
        .size_limit(REGEX_SIZE)
        .build()
}

/// `component` classified as sb's `compile` classifies each component.
#[must_use]
pub fn classify(component: &str) -> Outcome {
    let hir = match parse(component) {
        Ok(hir) => hir,
        Err((code, detail)) => return Outcome { code, detail },
    };
    if let HirKind::Literal(literal) = hir.kind()
        && *literal.0 == *component.as_bytes()
    {
        return Outcome {
            code: Code::Plain,
            detail: String::new(),
        };
    }
    match build(hir) {
        Ok(_) => Outcome {
            code: Code::Regex,
            detail: String::new(),
        },
        Err(regex::Error::CompiledTooBig(limit)) => Outcome {
            code: Code::TooBig,
            detail: format!("it compiles to more than the {limit}-byte limit"),
        },
        Err(other) => Outcome {
            code: Code::Invalid,
            detail: other.to_string(),
        },
    }
}

/// The WebAssembly ABI. One module instance serves one caller at a time.
///
/// - `annregex_alloc(len) -> ptr` and `annregex_free(ptr, len)` manage
///   input buffers in the module's memory. An input buffer stays the
///   caller's.
/// - `annregex_classify(ptr, len) -> code` classifies the UTF-8 bytes at
///   `ptr` as a pattern component: a [`Code`] value, or [`abi::NOT_UTF8`].
///   The output is the reason (empty but for an invalid regex).
/// - `annregex_markdown(ptr, len) -> count` checks the UTF-8 bytes at `ptr`
///   as a message ([`markdown::problems`]): the number of problems, or
///   [`abi::MARKDOWN_NOT_UTF8`]. The output is each problem in order: its
///   code (20 or 21) as one byte, then its subject (the HTML snippet or the
///   label) as a little-endian `u32` length and its UTF-8 bytes. The caller
///   words it as [`markdown::Problem`]'s `Display` does; the test vectors
///   record that wording.
/// - `annregex_output_ptr()` and `annregex_output_len()` give the output of
///   the last `annregex_classify` or `annregex_markdown` call, valid until
///   the next one.
#[cfg(target_arch = "wasm32")]
pub mod abi {
    use std::cell::RefCell;

    use crate::markdown::Problem;

    /// `annregex_classify`'s result for input that isn't UTF-8.
    pub const NOT_UTF8: u32 = 255;

    /// `annregex_markdown`'s result for input that isn't UTF-8.
    pub const MARKDOWN_NOT_UTF8: u32 = u32::MAX;

    thread_local! {
        static OUTPUT: RefCell<Vec<u8>> = const { RefCell::new(Vec::new()) };
    }

    #[unsafe(no_mangle)]
    pub extern "C" fn annregex_alloc(len: usize) -> *mut u8 {
        let mut buffer = Vec::<u8>::with_capacity(len);
        let ptr = buffer.as_mut_ptr();
        std::mem::forget(buffer);
        ptr
    }

    /// # Safety
    ///
    /// `ptr` and `len` are a buffer from `annregex_alloc`, freed once.
    #[unsafe(no_mangle)]
    pub unsafe extern "C" fn annregex_free(ptr: *mut u8, len: usize) {
        // SAFETY: the caller returns a buffer annregex_alloc made with
        // capacity `len`; no element was initialised as far as Vec knows.
        drop(unsafe { Vec::from_raw_parts(ptr, 0, len) });
    }

    /// The UTF-8 text at `ptr`, or `None`.
    ///
    /// # Safety
    ///
    /// `ptr` and `len` are a live buffer from `annregex_alloc` holding
    /// `len` initialised bytes, or `len` is 0.
    unsafe fn input<'a>(ptr: *const u8, len: usize) -> Option<&'a str> {
        let bytes = if len == 0 {
            &[][..]
        } else {
            // SAFETY: the caller wrote `len` bytes at `ptr` (above).
            unsafe { std::slice::from_raw_parts(ptr, len) }
        };
        std::str::from_utf8(bytes).ok()
    }

    /// # Safety
    ///
    /// As [`input`].
    #[unsafe(no_mangle)]
    pub unsafe extern "C" fn annregex_classify(ptr: *const u8, len: usize) -> u32 {
        OUTPUT.with_borrow_mut(Vec::clear);
        // SAFETY: the caller's guarantee, passed on.
        let Some(component) = (unsafe { input(ptr, len) }) else {
            return NOT_UTF8;
        };
        let outcome = super::classify(component);
        OUTPUT.with_borrow_mut(|output| output.extend_from_slice(outcome.detail.as_bytes()));
        outcome.code as u32
    }

    /// # Safety
    ///
    /// As [`input`].
    ///
    /// # Panics
    ///
    /// Never: on wasm32 every length and count fits a `u32`.
    #[unsafe(no_mangle)]
    pub unsafe extern "C" fn annregex_markdown(ptr: *const u8, len: usize) -> u32 {
        OUTPUT.with_borrow_mut(Vec::clear);
        // SAFETY: the caller's guarantee, passed on.
        let Some(message) = (unsafe { input(ptr, len) }) else {
            return MARKDOWN_NOT_UTF8;
        };
        let problems = crate::markdown::problems(message);
        OUTPUT.with_borrow_mut(|output| {
            for problem in &problems {
                let (code, subject) = match problem {
                    Problem::Html(html) => (20, html),
                    Problem::UndefinedLink(label) => (21, label),
                };
                let size = u32::try_from(subject.len()).expect("wasm32 sizes fit a u32");
                output.push(code);
                output.extend_from_slice(&size.to_le_bytes());
                output.extend_from_slice(subject.as_bytes());
            }
        });
        // Fewer problems than input bytes, so never MARKDOWN_NOT_UTF8.
        u32::try_from(problems.len()).expect("wasm32 sizes fit a u32")
    }

    #[unsafe(no_mangle)]
    pub extern "C" fn annregex_output_ptr() -> *const u8 {
        OUTPUT.with_borrow(Vec::as_ptr)
    }

    #[unsafe(no_mangle)]
    pub extern "C" fn annregex_output_len() -> usize {
        OUTPUT.with_borrow(Vec::len)
    }
}
