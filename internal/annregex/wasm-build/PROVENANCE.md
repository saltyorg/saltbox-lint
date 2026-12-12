# annregex.wasm provenance

`../annregex.wasm` is built from this directory and nothing else. It answers
two questions for the announcements rules, each with sb's own code over the
crates, versions and features sb's `Cargo.lock` pins:

- How sb reads one component of a `folder_match` or `file_match` pattern
  (contract `announcements.v1.md`, "Patterns" and "Limits"). `src/lib.rs`
  holds sb's own `parse`, `build` and the plain test of `compile` (sb-rust
  `crates/ops/src/announcements/conditions.rs` at `c6690e1d`, a local
  sb-rust commit not yet on GitHub; `origin/main` at `4f29915d` has no
  `conditions.rs`).
- The Markdown problems of a message (`ANN-E020` HTML, `ANN-E021` an
  undefined reference link). `src/markdown.rs` holds sb's `problems`,
  `snippet`, `sanitized` and `Problem` with its wording (sb-rust
  `crates/tui/src/markdown.rs`); `src/display_text.rs` holds the part of
  sb's `DisplayText::from_bytes(bytes, false)` that `sanitized` reaches
  (sb-rust `crates/term-ui/src/text.rs`: `plain`, `seven_bit`, `parse_full`
  and its `Sink`), which drops escape sequences and control characters
  with the same anstyle-parse state machine.

sb-rust is <https://github.com/saltyorg/sb-rust>, licensed GPL-3.0-only (its
workspace `Cargo.toml` and `LICENSE`), as saltbox-lint is. Both Markdown
files are copied from `origin/main` at
`4f29915d37e6003a1ca353e0bf255f31dd632dee`, where they last changed in
`b74934abda8ace410c7c6394c8eca41ec400f2ff` (blobs `5242a047` for
`markdown.rs`, `c672643c` for `text.rs`; `c6690e1d` has the same blobs).
What `display_text.rs` leaves out is unreachable from `sanitized`: colour
(off, so no escape sequence is kept), resumes, and the tab stops and line
breaks of `execute`, since `sanitized` splits each line at its tabs before
calling and puts the tabs and newlines back itself. A differential run of
sb's own `sb_tui::markdown::problems` and `DisplayText::from_bytes` against
this copy, over every message in `../testdata/markdown-vectors.txt` and
200,000 random escape- and control-character pieces, found no difference
(recorded with the release B verification notes, outside the repository).

- annregex.wasm sha256: `3fc83b001d4bb9c460ef0b5526d62f8c3ca5fbb744bef456b33f8a91fc905908`
- annregex.wasm size: 1,134,287 bytes
- Toolchain: Rust 1.100.1 (`rustc 1.100.1 (20ddd0171 2026-11-25)`, commit
  `20ddd01716a87c0fcf06ae4752d85a4abc15bcdf`, LLVM 23.1.5; cargo 1.100.1
  `3acc79c0c`), target `wasm32-unknown-unknown`, edition 2024, as
  `rust-toolchain.toml` pins
- Image: `rust:1.100.1-slim-trixie@sha256:391b75c3f92c9be38199a8c5b93a4e05394f1b33e288aac99f327706f918a578`,
  which must carry the toolchain `rust-toolchain.toml` names: the
  Dockerfile installs that file's toolchain and target and stops if the
  image's Rust differs
- Profile: release, `opt-level = "s"`, fat LTO, one codegen unit,
  `panic = "abort"`, stripped; `--remap-path-prefix` for the build directory
  and `CARGO_HOME`

## Crates

| Crate | Version | crates.io sha256 (Cargo.lock) | License |
| --- | --- | --- | --- |
| regex | 1.13.1 | `f020237b6c8eed93db2e2cb53c00c60a8e1bc73da7d073199a1180401450218d` | MIT OR Apache-2.0 |
| regex-syntax | 0.8.11 | `d6f6ff9a378485b298a5286656da665ba74413d36db0979633275d2e708145d4` | MIT OR Apache-2.0 |
| regex-automata | 0.4.18, patched | `ad8553b9b26413251cbf30e620595c7a41b3887f03da04579c0e6b0d6a06b4b2` | MIT OR Apache-2.0 |
| aho-corasick | 1.1.5 | `c982642fa9e8606056828ee9a8505737230110bb1099153c79efe865c59d12ba` | Unlicense OR MIT |
| memchr | 2.8.3 | `cf8baf1c55e62ffcace7a9f06f4bd9cd3f0c4beb022d3b367256b91b87513d98` | Unlicense OR MIT |
| pulldown-cmark | 0.13.6 | `3db2be46835f013dd3f4fa7f5f7402c537787b54ebb6fe2b94bbdd7e2669bb7b` | MIT |
| unicase | 2.10.0 | `357cc3acc6a036009fd6c973ed009037c732d60d0b4f6c673e9041497482a28f` | MIT OR Apache-2.0 |
| bitflags | 2.13.2 | `3ded4057c258ba199e2d26386d3af3780957ecaee6c4ef4041c6b4b8b97c0b06` | MIT OR Apache-2.0 |
| anstyle-parse | 1.0.0 | `52ce7f38b242319f7cabaa6813055467063ecdc9d355bbb4ce0c68908cd8130e` | MIT OR Apache-2.0 |
| utf8parse | 0.2.2 | `06abde3611657adf66d383f00b093d7faecc7fa57071cce2578660c9f1010821` | Apache-2.0 OR MIT |

The checksums are the ones sb-rust's `Cargo.lock` has. Features as sb:
regex's defaults (`std`, `perf`, `unicode`), regex-syntax `std` and
`unicode`. They matter beyond speed: `(?u)\w` needs regex-syntax's Unicode
tables, and regex compiles a reverse NFA, which the size limit also bounds,
only with `perf-dfa`. pulldown-cmark without default features, as sb
declares it: in sb, tui-markdown turns the defaults on, but they add only
the `getopts` command-line binary and the HTML writer
(`pulldown-cmark-escape`), not parsing. The options are tui-markdown
0.3.12's, which sb copies. anstyle-parse with its default `utf8` feature
(utf8parse), as sb. The Rust standard library is the toolchain's prebuilt
`wasm32-unknown-unknown` component. License texts: `licenses/`; sb-rust's
license is saltbox-lint's own `LICENSE`.

### The regex-automata patch

`regex-automata-64bit-state-size.patch` changes one line of
`src/nfa/thompson/builder.rs`: the NFA builder's `memory_usage`, which
`size_limit` is checked against, counts each state as 32 bytes, its size on
64-bit targets, instead of `size_of::<State>()`, which is 16 on wasm32
(regex-automata's own `state_has_small_size` test gives both). sb runs on
64-bit hosts, so this is the count sb's `ANN-C031` uses; a compile-time
assertion keeps it equal to `size_of::<State>()` on 64-bit builds, so the
native cross-check runs the same arithmetic. Unpatched, the wasm32 build let
about twice as much through: `a{2043}` to `a{4090}`, `[a-z]{908}` to
`[a-z]{1636}`, `.{0,545}` to `.{0,908}` compiled, which sb reports as
`ANN-C031`. No other size the limits depend on varies with the pointer
width: transitions and state IDs are fixed-size, and only the NFA
compilers return `CompiledTooBig` (the lazy DFA and one-pass DFA fall back
quietly). `fetch-patched.sh` downloads the crate, checks the crates.io
checksum, applies the patch and checks the patched file's sha256
(`3b4d0be67b6bac4639f7ccd7b476d9b1af34f539fea272165060f5c19e8a478c`); the
lock file therefore lists regex-automata as a path dependency, without a
checksum.

## ABI

`annregex_alloc(len) -> ptr` and `annregex_free(ptr, len)` for input
buffers; `annregex_classify(ptr, len) -> code` (0 plain, 1 regex, 30, 31, 32
for `ANN-C030` to `ANN-C032`, 255 not UTF-8), whose output is the reason;
`annregex_markdown(ptr, len) -> count` (the number of problems, or
`u32::MAX` for not UTF-8), whose output is each problem's code byte (20 or
21) and its subject as a little-endian `u32` length and UTF-8 bytes; and
`annregex_output_ptr()` / `annregex_output_len()` for the last call's
output. The Go side words each problem as sb's `Display` does; the
Markdown vectors record sb's wording, so the Go tests compare the two. No
imports.

## Rebuilding

`./build.sh` rebuilds the module in the pinned image and writes
`../annregex.wasm`; `./build.sh --check` rebuilds into a temporary file and
fails unless it equals both the committed module and the sha256 above. It
needs Docker with BuildKit, network access to crates.io and
static.rust-lang.org, and bash, curl, sha256sum, tar and patch on the host.
After a deliberate change: rebuild, update this file, run
`./native-check.sh` and `go test ./internal/annregex`.

`./native-check.sh` builds the same `classify` and `markdown::problems`
natively with the pinned toolchain (rustup) and requires the answers in
`../testdata/vectors.txt` and `../testdata/markdown-vectors.txt`, which the
Go tests require of the module, through both wazero's interpreter and its
compiler. `ANNREGEX_WRITE_VECTORS=1 ./native-check.sh` rewrites both files
from the native build. The vectors cover the conformance corpus's
components, sb's test cases, syntax edge cases, the nesting limit at 199 to
201 for repetitions, groups and classes, every swept size template around
its first `ANN-C031`, and 1,000 fixed pseudo-random components. The
Markdown vectors cover the corpus's messages, sb's test cases, HTML, math,
code, autolinks, entities, reference labels (case folding, whitespace,
images, footnotes), the other extensions sb turns on, escape sequences, C1,
carriage returns, tabs and other controls, and 1,500 fixed pseudo-random
messages over those fragments.
