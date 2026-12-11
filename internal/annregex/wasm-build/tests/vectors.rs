//! The native half of the cross-check: `classify`, built for the host, gives
//! exactly the answers recorded in `../testdata/vectors.txt`, which the Go
//! tests require of the WebAssembly module. `ANNREGEX_VECTORS` names another
//! copy of the file; `ANNREGEX_WRITE_VECTORS=1` rewrites it from this build.

use annregex::{Code, Outcome, classify};
use std::collections::HashSet;
use std::fmt::Write as _;

/// Components sb's tests, the conformance corpus and the brief name, and
/// syntax each answer hangs on: flags, classes, escapes, bytes and
/// non-ASCII text with Unicode off.
const FIXED: &[&str] = &[
    // The conformance corpus.
    "(a",
    "a)|(?:.*",
    "a{2,1}",
    "\\p{L}+",
    "a[b",
    ".{0,50000}",
    "[a-z0-9._-]{1,255}",
    "sonarr-uhd",
    "sonarr-4k",
    "a",
    "b",
    "a+",
    "a#b&c~d]e}f",
    "café",
    "(delugevpn|qbittorrentvpn)\\d*",
    "backups?",
    ".*\\.txt",
    "a\\.b",
    "{Appdata}",
    "{}",
    "a}b{c",
    "a{2,3}",
    "(?i)config\\.ya?ml",
    // sb's own tests.
    "x+",
    "x.",
    "\\.\\.",
    "(?x)a#c",
    "a|bc",
    "ab|c",
    "bit.*",
    "qbit",
    "\\p{L}",
    // Plain or not.
    "",
    " ",
    "-",
    "#",
    "&",
    "~",
    "]",
    "}",
    ",",
    ":",
    "=",
    "!",
    "<",
    ">",
    "@",
    "%",
    "'",
    "\"",
    "`",
    "a b",
    "a-b_c.d",
    "a-b_c",
    "é",
    "日本",
    "😀",
    "\u{0}",
    "\t",
    "\n",
    "\r",
    "\u{7f}",
    "\u{80}",
    "\u{ff}",
    "\u{fffd}",
    // Escapes and bytes.
    "\\",
    "a\\",
    "\\-",
    "a\\-b",
    "\\#",
    "\\ ",
    "\\.",
    "\\t",
    "\\n",
    "\\x00",
    "\\x41",
    "\\x7F",
    "\\x80",
    "\\xFF",
    "(?u)\\xFF",
    "(?-u:\\xFF)",
    "\\x{e9}",
    "\\x{10FFFF}",
    "\\x{110000}",
    "\\u{e9}",
    "\\u00e9",
    "\\U0001F600",
    "\\Q",
    "\\E",
    "\\K",
    "\\1",
    "\\N",
    "\\R",
    "\\h",
    "\\a",
    "\\e",
    "\\f",
    "\\v",
    "\\0",
    "\\<",
    "\\>",
    "\\b{start}",
    "\\b{end}",
    "\\b{start-half}",
    // Perl and Unicode classes, Unicode off and turned back on.
    "\\w",
    "\\d",
    "\\s",
    "\\W",
    "\\D",
    "\\S",
    "\\b",
    "\\B",
    "\\pL",
    "\\PL",
    "\\p{Greek}",
    "\\p{Any}",
    "(?u)\\w",
    "(?u)\\d+",
    "(?u)\\p{L}",
    "(?u)\\pL+",
    "(?u:\\p{Greek})",
    "(?u)\\b",
    "(?u).",
    "(?u)é",
    "(?u)[é]",
    "(?u)(?i)é",
    "(?i)é",
    "[é]",
    "[^é]",
    "(?i)[é]",
    "[[:alpha:]]",
    "[[:word:]]",
    "[[:^digit:]]",
    "[[:nope:]]",
    "[a-z&&[^aeiou]]",
    "[a-z--b]",
    "[a-z~~b]",
    "[\\d]",
    "[\\w-]",
    "[\\p{L}]",
    // Anchors and assertions.
    "\\A",
    "\\z",
    "^",
    "$",
    "^a$",
    "(?m)^a$",
    "(?R)^a$",
    "(?=a)",
    "(?!a)",
    "(?<=a)",
    "(?<!a)",
    // Flags and groups.
    "(?s).",
    "(?U)a+",
    "(?i)a",
    "(?x) a b",
    "(?x)a #comment",
    "(?x)\\ ",
    "(?i-i)a",
    "(?)",
    "(?z)",
    "(?i",
    "()",
    "(?:)",
    "(?P<n>a)",
    "(?<n>a)",
    "(?P<n>a)(?P<n>b)",
    "(?P<1>a)",
    "(?P<>a)",
    "(?'n'a)",
    // Classes.
    "[]",
    "[^]",
    "[]a]",
    "[^]a]",
    "[a-]",
    "[-a]",
    "[z-a]",
    "[a",
    "[\\x00-\\xFF]",
    "[^\\x00-\\xFF]",
    "[^\\n]",
    ".",
    "(?s:.)",
    // Repetition.
    "*",
    "+a",
    "?",
    "a**",
    "a*?",
    "a+?",
    "a??",
    "a{",
    "a{1",
    "a{1,",
    "a{,3}",
    "a{3}",
    "a{3,}",
    "a{0}",
    "x{0}",
    "{",
    "{1}",
    "a{1000}",
    "a{1001}",
    "a{1000000}",
    "a{4294967295}",
    "a{4294967296}",
    "|",
    "a|",
    "|a",
    "(|)",
    "a||b",
];

/// Templates whose size grows with `N`, swept around the first `N` past
/// the 64 KiB limit.
const SWEPT: &[&str] = &[
    "a{N}",
    "[a-z]{N}",
    "(a|b){N}",
    "(?:ab|cd){N}",
    ".{0,N}",
    "x?{N}",
    "\\d{N}",
    "(?i)a{N}",
    "[^a]{N}",
    "(?s:.){N}",
    "a{N,}",
    "a{1,N}",
    "(?u)\\w{N}",
    "(?u)é{N}",
    "[a-z0-9._-]{1,N}",
];

fn sweep(template: &str, inputs: &mut Vec<String>) {
    let at = |n: usize| template.replace('N', &n.to_string());
    let (mut low, mut high) = (1usize, 1usize << 20);
    while low < high {
        let mid = usize::midpoint(low, high);
        if classify(&at(mid)).code == Code::TooBig {
            high = mid;
        } else {
            low = mid + 1;
        }
    }
    for n in [1, 2, 10, 100] {
        inputs.push(at(n));
    }
    for n in low.saturating_sub(3)..=low + 2 {
        inputs.push(at(n));
    }
}

fn nesting(inputs: &mut Vec<String>) {
    let stars = |n: usize| "*".repeat(n);
    for n in [1, 199, 200, 201, 254] {
        inputs.push(format!("a{}", stars(n)));
    }
    for (open, close) in [("(", ")"), ("(?:", ")"), ("[", "]")] {
        for levels in [1, 50, 100, 127, 199, 200, 201, 250] {
            let inner = format!("{}a{}", open.repeat(levels), close.repeat(levels));
            inputs.push(inner.clone());
            if levels <= 200 {
                inputs.push(format!("{inner}{}", stars(200 - levels)));
                inputs.push(format!("{inner}{}", stars(201 - levels)));
            }
        }
    }
    // Mixed: groups holding repetitions holding groups.
    for depth in [60, 66, 67, 68, 100, 101] {
        inputs.push(format!("{}a{}", "(a*".repeat(depth), ")*".repeat(depth)));
    }
}

/// A fixed pseudo-random sample of short strings over regex syntax.
fn random(inputs: &mut Vec<String>) {
    const ALPHABET: &[&str] = &[
        "a", "b", "z", "0", "9", ".", "*", "+", "?", "(", ")", "[", "]", "{", "}", "|", "^", "$",
        "\\", "-", ",", ":", "#", "&", "~", " ", "é", "P", "p", "d", "w", "s", "x", "u", "Q", "E",
        "i", "U", "<", ">", "=", "!", "_", "1", "2", "{2}", "{1,3}", "(?:", "(?i)", "\\d", "\\.",
        "[a-z]", "\\p{L}", "\\xFF", "(?u)",
    ];
    let mut state: u64 = 0x5a17_b0c5_1ea5_e11d;
    // xorshift64, reduced modulo `below`.
    let mut next = move |below: usize| {
        state ^= state << 13;
        state ^= state >> 7;
        state ^= state << 17;
        let below = u64::try_from(below).expect("a small bound");
        usize::try_from(state % below).expect("below a usize")
    };
    for _ in 0..1000 {
        let pieces = 1 + next(12);
        let text: String = (0..pieces)
            .map(|_| ALPHABET[next(ALPHABET.len())])
            .collect();
        inputs.push(text);
    }
}

fn inputs() -> Vec<String> {
    let mut inputs: Vec<String> = FIXED.iter().map(|s| (*s).to_string()).collect();
    for template in SWEPT {
        sweep(template, &mut inputs);
    }
    nesting(&mut inputs);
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

/// The longest reason recorded whole. Longer ones (a regex error that
/// quotes the printed pattern, Unicode classes and all) are recorded as
/// their first [`SHORT_DETAIL`] bytes, their length and their FNV-1a hash.
const LONG_DETAIL: usize = 256;
const SHORT_DETAIL: usize = 128;

fn fnv1a64(bytes: &[u8]) -> u64 {
    bytes.iter().fold(0xcbf2_9ce4_8422_2325, |hash, byte| {
        (hash ^ u64::from(*byte)).wrapping_mul(0x0000_0100_0000_01b3)
    })
}

fn detail(detail: &str) -> String {
    let bytes = detail.as_bytes();
    if bytes.len() <= LONG_DETAIL {
        return hex(bytes);
    }
    format!(
        "{}~{}~{:016x}",
        hex(&bytes[..SHORT_DETAIL]),
        bytes.len(),
        fnv1a64(bytes)
    )
}

/// One line per input: the result code, the component in lower-case hex,
/// and the reason (see [`detail`]); `-` is empty.
fn render(results: &[(String, Outcome)]) -> String {
    let mut out = String::from(
        "# annregex test vectors: <code> <component hex> <detail>; codes 0 plain, 1 regex,\n\
         # 30 ANN-C030, 31 ANN-C031, 32 ANN-C032. <detail> is hex, or for one over 256 bytes\n\
         # <hex of its first 128 bytes>~<length>~<FNV-1a 64 hex>; - is empty. Written by\n\
         # wasm-build/tests/vectors.rs (ANNREGEX_WRITE_VECTORS=1); see wasm-build/PROVENANCE.md.\n",
    );
    for (input, outcome) in results {
        let _ = writeln!(
            out,
            "{} {} {}",
            outcome.code as u32,
            hex(input.as_bytes()),
            detail(&outcome.detail)
        );
    }
    out
}

#[test]
fn the_native_build_gives_the_recorded_answers() {
    let path = std::env::var("ANNREGEX_VECTORS")
        .unwrap_or_else(|_| format!("{}/../testdata/vectors.txt", env!("CARGO_MANIFEST_DIR")));
    let results: Vec<(String, Outcome)> = inputs()
        .into_iter()
        .map(|input| {
            let outcome = classify(&input);
            (input, outcome)
        })
        .collect();
    let rendered = render(&results);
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
