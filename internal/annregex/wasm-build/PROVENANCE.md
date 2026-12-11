# annregex.wasm provenance

`../annregex.wasm` is built from this directory and nothing else. It answers
one question for the announcements rules: how sb reads one component of a
`folder_match` or `file_match` pattern (contract `announcements.v1.md`,
"Patterns" and "Limits"). `src/lib.rs` holds sb's own `parse`, `build` and
the plain test of `compile` (sb-rust `crates/ops/src/announcements/conditions.rs`
at `c6690e1d`), over the crates, versions and features sb's `Cargo.lock`
pins.

- annregex.wasm sha256: `16c890d7bebf81610f1fc27ae75c7f7b49c01380d526cd0fce8d920f1a65d409`
- annregex.wasm size: 935,531 bytes
- Toolchain: Rust 1.100.0 (`rustc 1.100.0 (0ef1bc386 2026-11-09)`, commit
  `0ef1bc386059596dada8fb65b50425aab2ea637a`, LLVM 23.1.5; cargo 1.100.0
  `3acc79c0c`), target `wasm32-unknown-unknown`, edition 2024, as
  `rust-toolchain.toml` pins and sb-rust uses
- Image: `rust:1.100.0-slim-trixie@sha256:24516ae4487ab804e3db145c93f7240e58e225587ab9b7c62ea31a218727bf67`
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

The checksums are the ones sb-rust's `Cargo.lock` has. Features as sb:
regex's defaults (`std`, `perf`, `unicode`), regex-syntax `std` and
`unicode`. They matter beyond speed: `(?u)\w` needs regex-syntax's Unicode
tables, and regex compiles a reverse NFA, which the size limit also bounds,
only with `perf-dfa`. The Rust standard library is the toolchain's
prebuilt `wasm32-unknown-unknown` component. License texts: `licenses/`.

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

`annregex_alloc(len) -> ptr`, `annregex_free(ptr, len)`,
`annregex_classify(ptr, len) -> code` (0 plain, 1 regex, 30, 31, 32 for
`ANN-C030` to `ANN-C032`, 255 not UTF-8), and `annregex_detail_ptr()` /
`annregex_detail_len()` for the last call's reason. No imports.

## Rebuilding

`./build.sh` rebuilds the module in the pinned image and writes
`../annregex.wasm`; `./build.sh --check` rebuilds into a temporary file and
fails unless it equals both the committed module and the sha256 above. It
needs Docker with BuildKit, network access to crates.io and
static.rust-lang.org, and bash, curl, sha256sum, tar and patch on the host.
After a deliberate change: rebuild, update this file, run
`./native-check.sh` and `go test ./internal/annregex`.

`./native-check.sh` builds the same `classify` natively with the pinned
toolchain (rustup) and requires the answers in `../testdata/vectors.txt`,
which the Go tests require of the module, through both wazero's interpreter
and its compiler. `ANNREGEX_WRITE_VECTORS=1 ./native-check.sh` rewrites the
vectors from the native build. The vectors cover the conformance corpus's
components, sb's test cases, syntax edge cases, the nesting limit at 199 to
201 for repetitions, groups and classes, every swept size template around
its first `ANN-C031`, and 1,000 fixed pseudo-random components.
